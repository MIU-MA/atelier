package harness

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

type EventType string

const (
	EventInit              EventType = "init"
	EventThoughtChunk      EventType = "thought_chunk"
	EventMessageChunk      EventType = "message_chunk"
	EventToolCall          EventType = "tool_call"
	EventToolResult        EventType = "tool_result"
	EventPermissionRequest EventType = "permission_request"
	EventError             EventType = "error"
	EventCompleted         EventType = "completed"
)

type AgentEvent struct {
	RunID     string         `json:"run_id,omitempty"`
	Type      EventType      `json:"type"`
	Text      string         `json:"text,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	ToolName  string         `json:"tool_name,omitempty"`
	Payload   map[string]any `json:"payload,omitempty"`
	Timestamp int64          `json:"timestamp"`
}

func NewEvent(kind EventType, text string) AgentEvent {
	if len(text) > 16<<10 {
		text = text[:16<<10]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return AgentEvent{Type: kind, Text: text, Timestamp: time.Now().UnixMilli()}
}

func JSONLines(r io.Reader) *bufio.Scanner {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 8192), 1<<20)
	return s
}

func ParseStream(r io.Reader, provider string, emit func(AgentEvent) error) error {
	scanner := JSONLines(r)
	completed := false
	for scanner.Scan() {
		var line struct {
			Type, Role, Content, Status, Message string
			ThreadID                             string `json:"thread_id"`
			SessionID                            string `json:"session_id"`
			ToolName                             string `json:"tool_name"`
			Item                                 struct{ Type, Text string }
		}
		if len(scanner.Bytes()) == 0 {
			continue
		}
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			return errors.New("invalid stream JSON")
		}
		var e AgentEvent
		switch line.Type {
		case "thread.started", "init":
			e = NewEvent(EventInit, "")
			if provider == "codex" {
				e.SessionID = line.ThreadID
			} else {
				e.SessionID = line.SessionID
			}
		case "item.completed":
			switch line.Item.Type {
			case "agent_message":
				e = NewEvent(EventMessageChunk, line.Item.Text)
			case "reasoning":
				e = NewEvent(EventThoughtChunk, line.Item.Text)
			case "file_change", "command_execution":
				e = NewEvent(EventToolResult, "")
				e.ToolName = line.Item.Type
			}
		case "message":
			if line.Role == "assistant" {
				e = NewEvent(EventMessageChunk, line.Content)
			}
		case "tool_use":
			e = NewEvent(EventToolCall, "")
			e.ToolName = line.ToolName
		case "tool_result":
			e = NewEvent(EventToolResult, "")
		case "turn.failed":
			return errors.New("Codex turn failed")
		case "error":
			e = NewEvent(EventError, "CLI 报告错误或警告")
			message := strings.ToLower(line.Message)
			if strings.Contains(message, "401 unauthorized") || strings.Contains(message, "token has expired") {
				e.Text = "官方 CLI 登录需要检查"
				e.Payload = map[string]any{"code": "auth_expired"}
			}
		case "turn.completed", "result":
			if line.Type == "result" && line.Status != "success" {
				return errors.New("Gemini turn failed")
			}
			completed = true
		}
		if e.Type != "" {
			if err := emit(e); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !completed {
		return errors.New("stream ended before successful completion")
	}
	return nil
}
