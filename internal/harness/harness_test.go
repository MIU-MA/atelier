package harness

import (
	"atelier/internal/scheduler"
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeProfileHomesAreInitialized(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"codex", "gemini"} {
		profile := filepath.Join(root, "profile", name)
		policy := filepath.Join(root, "policy", name)
		_, err := New(context.Background(), name, profile, policy, scheduler.New(), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(profile, "."+name))
		if err != nil || !info.IsDir() {
			t.Fatal("missing native CLI home", name, err)
		}
	}
}

func TestStreamAndIncompleteTurn(t *testing.T) {
	var events []AgentEvent
	emit := func(e AgentEvent) error { events = append(events, e); return nil }
	input := `{"type":"thread.started","thread_id":"abc"}
{"type":"item.completed","item":{"type":"agent_message","text":"hello"}}
{"type":"turn.completed"}`
	if err := ParseStream(strings.NewReader(input), "codex", emit); err != nil || len(events) != 2 || events[0].SessionID != "abc" || events[1].Text != "hello" {
		t.Fatal(events, err)
	}
	if err := ParseStream(strings.NewReader(`{"type":"init"}`), "gemini", emit); err == nil {
		t.Fatal("accepted incomplete turn")
	}
}

func TestOnlyOfficialLoginURLs(t *testing.T) {
	for _, value := range []string{"https://auth.openai.com.evil.test/codex/device", "https://auth.openai.com@evil.test/codex/device", "https://auth.openai.com/codex/device?token=secret"} {
		if url, _, _ := authOutput("codex", value+"\nABCDE-ABCD\n"); url != "" {
			t.Fatal("accepted", url)
		}
	}
	if url, code, _ := authOutput("codex", "https://auth.openai.com/codex/device\nABCDE-ABCD\n"); url == "" || code != "ABCDE-ABCD" {
		t.Fatal(url, code)
	}
	if url, _, needs := authOutput("gemini", "https://accounts.google.com/o/oauth2/v2/auth?state=123&redirect_uri=https%3A%2F%2Fcodeassist.google.com%2Fauthcode&response_type=code&code_challenge_method=S256&code_challenge=test\nEnter the authorization code: "); url == "" || !needs {
		t.Fatal(url, needs)
	}
}

func TestPermissionOnlyForWorkspaceEdits(t *testing.T) {
	a := &Adapter{pending: make(map[string]chan PermissionDecision)}
	cwd := "/workspaces/id/work"
	run := func(kind, target string, approve bool) string {
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		raw, _ := json.Marshal(map[string]any{
			"sessionId": "session", "toolCall": map[string]any{"kind": kind, "locations": []any{map[string]string{"path": target}}},
			"options": []any{map[string]string{"kind": "allow_once", "optionId": "ok"}},
		})
		value, err := a.permission(ctx, "session", cwd, path.Dir(cwd), raw, func(e AgentEvent) error {
			if !approve {
				t.Fatal("unexpected approval request")
			}
			return a.RespondPermission(ctx, e.Payload["request_id"].(string), PermissionDecision{Approved: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		output, _ := json.Marshal(value)
		return string(output)
	}
	if !strings.Contains(run("edit", "work/notes.md", true), "selected") {
		t.Fatal("valid edit not approved")
	}
	for _, target := range []string{"/profile/.gemini/settings.json", "../input/change", "../../workspaces/other"} {
		if !strings.Contains(run("edit", target, false), "cancelled") {
			t.Fatal("unsafe edit allowed")
		}
	}
	if !strings.Contains(run("execute", "file", false), "cancelled") {
		t.Fatal("command approved")
	}
}
