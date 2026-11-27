package harness

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"

	"atelier/internal/harness/acp"
	"atelier/internal/scheduler"
)

type acpInit struct {
	ProtocolVersion   int `json:"protocolVersion"`
	AgentCapabilities struct {
		LoadSession bool `json:"loadSession"`
	} `json:"agentCapabilities"`
	AuthMethods []struct{ ID string } `json:"authMethods"`
}

func initialize(c *acp.Client) (acpInit, error) {
	var info acpInit
	err := c.Call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}, &info)
	if err == nil && info.ProtocolVersion != 1 {
		err = errors.New("unsupported ACP version")
	}
	return info, err
}
func probeACPSession(proc *scheduler.Process) error {
	c := acp.New(JSONLines(proc.Stdout), proc.Stdin)
	if _, err := initialize(c); err != nil {
		return err
	}
	return c.Call("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}}, new(any))
}

func (a *Adapter) runACP(ctx context.Context, work string, p *scheduler.Process, prompt string, req TurnRequest, emit func(AgentEvent) error) error {
	resume := req.ResumeSessionID
	c := acp.New(JSONLines(p.Stdout), p.Stdin)
	info, err := initialize(c)
	if err != nil {
		return err
	}
	cwd := path.Dir(work)
	if req.UseWorkDir {
		cwd = work
	}
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	var session struct {
		ID string `json:"sessionId"`
	}
	if resume != "" {
		if (!info.AgentCapabilities.LoadSession && a.id != "dsh") || !sessionIDPattern.MatchString(resume) {
			return errors.New("ACP session resume unavailable")
		}
		params["sessionId"] = resume
		method := "session/load"
		if a.id == "dsh" {
			method = "session/resume"
		}
		err = c.Call(method, params, new(any))
		session.ID = resume
	} else {
		err = c.Call("session/new", params, &session)
	}
	if err != nil {
		return err
	}
	if !sessionIDPattern.MatchString(session.ID) {
		return errors.New("invalid ACP session ID")
	}
	if apiKeyOnly(a.id) && req.Model != "" {
		if err := c.Call("session/set_config_option", map[string]string{"sessionId": session.ID, "configId": "model", "value": req.Model}, new(any)); err != nil {
			return err
		}
	}
	e := NewEvent(EventInit, "")
	e.SessionID = session.ID
	if err = emit(e); err != nil {
		return err
	}
	c.Notify = func(method string, params json.RawMessage) error {
		if method != "session/update" {
			return nil
		}
		var update struct {
			SessionID string `json:"sessionId"`
			Update    struct {
				Type    string `json:"sessionUpdate"`
				Title   string
				Content struct{ Type, Text string }
			}
		}
		if json.Unmarshal(params, &update) != nil || update.SessionID != session.ID {
			return nil
		}
		switch update.Update.Type {
		case "agent_message_chunk", "agent_thought_chunk":
			if update.Update.Content.Type != "text" {
				return nil
			}
			kind := EventMessageChunk
			if update.Update.Type == "agent_thought_chunk" {
				kind = EventThoughtChunk
			}
			return emit(NewEvent(kind, update.Update.Content.Text))
		case "tool_call":
			return emit(NewEvent(EventToolCall, update.Update.Title))
		case "tool_call_update":
			return emit(NewEvent(EventToolResult, ""))
		}
		return nil
	}
	c.Request = func(method string, params json.RawMessage) (any, error) {
		if method != "session/request_permission" || req.PermissionPolicy == "read_only" || req.PermissionPolicy == "strict" {
			if method == "session/request_permission" {
				return map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}, nil
			}
			return nil, nil
		}
		return a.permission(ctx, session.ID, work, cwd, params, emit)
	}
	var result struct {
		StopReason string `json:"stopReason"`
	}
	err = c.Call("session/prompt", map[string]any{"sessionId": session.ID, "prompt": []any{map[string]string{"type": "text", "text": prompt}}}, &result)
	if err != nil {
		return err
	}
	if result.StopReason != "end_turn" {
		return errors.New("ACP turn did not complete")
	}
	return nil
}
func (a *Adapter) permission(ctx context.Context, session, work, cwd string, raw json.RawMessage, emit func(AgentEvent) error) (any, error) {
	var request struct {
		Session  string `json:"sessionId"`
		ToolCall struct {
			Kind      string
			Locations []struct{ Path string }
			RawInput  struct {
				FilePath string `json:"file_path"`
			}
		}
		Options []struct {
			Kind string
			ID   string `json:"optionId"`
		}
	}
	response := func(outcome, id string) any {
		result := map[string]string{"outcome": outcome}
		if id != "" {
			result["optionId"] = id
		}
		return map[string]any{"outcome": result}
	}
	cancelled := response("cancelled", "")
	if json.Unmarshal(raw, &request) != nil || request.Session != session || request.ToolCall.Kind != "edit" {
		return cancelled, nil
	}
	paths := make([]string, 0, len(request.ToolCall.Locations)+1)
	for _, loc := range request.ToolCall.Locations {
		paths = append(paths, loc.Path)
	}
	if request.ToolCall.RawInput.FilePath != "" {
		paths = append(paths, request.ToolCall.RawInput.FilePath)
	}
	if len(paths) == 0 || len(paths) > 8 {
		return cancelled, nil
	}
	for i, target := range paths {
		if !path.IsAbs(target) {
			target = path.Join(cwd, target)
		}
		target = path.Clean(target)
		output := path.Join(path.Dir(work), "output")
		if !strings.HasPrefix(target, work+"/") && !strings.HasPrefix(target, output+"/") {
			return cancelled, nil
		}
		for _, name := range strings.Split(target, "/") {
			if strings.HasPrefix(name, ".") && name != ".atelier" {
				return cancelled, nil
			}
		}
		paths[i] = target
	}
	var allow, deny string
	for _, option := range request.Options {
		if option.Kind == "allow_once" {
			allow = option.ID
		}
		if option.Kind == "reject_once" {
			deny = option.ID
		}
	}
	if allow == "" {
		return cancelled, nil
	}
	id := randomID()
	answer := make(chan PermissionDecision, 1)
	a.mu.Lock()
	a.pending[id] = answer
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.pending, id); a.mu.Unlock() }()
	e := NewEvent(EventPermissionRequest, strings.Join(paths, "\n"))
	e.Payload = map[string]any{"request_id": id}
	if err := emit(e); err != nil {
		return nil, err
	}
	select {
	case decision := <-answer:
		if decision.Approved {
			return response("selected", allow), nil
		}
		if deny != "" {
			return response("selected", deny), nil
		}
		return cancelled, nil
	case <-ctx.Done():
		return cancelled, ctx.Err()
	}
}
