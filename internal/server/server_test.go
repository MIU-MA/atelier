package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"atelier/internal/audit"
	"atelier/internal/auth"
	"atelier/internal/crypto"
	"atelier/internal/harness"
	"atelier/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/pquerna/otp/totp"
)

type fakeHarness struct{ decisions chan bool }

func (f *fakeHarness) ID() string { return "gemini" }
func (f *fakeHarness) Probe(context.Context) (harness.HarnessStatus, error) {
	return harness.HarnessStatus{}, nil
}
func (f *fakeHarness) StartAuth(context.Context) (harness.AuthChallenge, error) {
	return harness.AuthChallenge{}, nil
}
func (f *fakeHarness) SubmitAuthInput(context.Context, string, string) error { return nil }
func (f *fakeHarness) Cancel(context.Context, string) error                  { return nil }
func (f *fakeHarness) RespondPermission(_ context.Context, _ string, d harness.PermissionDecision) error {
	f.decisions <- d.Approved
	return nil
}
func (f *fakeHarness) RunTurn(ctx context.Context, req harness.TurnRequest) (<-chan harness.AgentEvent, error) {
	out := make(chan harness.AgentEvent, 4)
	out <- harness.AgentEvent{Type: harness.EventInit}
	out <- harness.AgentEvent{Type: harness.EventInit, SessionID: "native-session"}
	out <- harness.AgentEvent{Type: harness.EventPermissionRequest, Text: "work/notes.md", Payload: map[string]any{"request_id": "approval-" + req.RunID}}
	go func() {
		defer close(out)
		select {
		case approved := <-f.decisions:
			if approved {
				out <- harness.AgentEvent{Type: harness.EventMessageChunk, Text: "done"}
				out <- harness.AgentEvent{Type: harness.EventCompleted}
			}
		case <-ctx.Done():
		}
	}()
	return out, nil
}

func TestMVPHTTPWebSocketFlow(t *testing.T) {
	const origin = "https://atelier.example.test"
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	base := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(base, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key := make([]byte, 32)
	vault, _ := crypto.New(key)
	log := audit.New(db, key)
	accounts, err := auth.New(db, vault, log, origin)
	if err != nil {
		t.Fatal(err)
	}
	creds, err := accounts.Provision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(ctx, base, origin, db, accounts, vault, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { stop(); svc.Wait() }()
	svc.tasks.adapters["gemini"] = &fakeHarness{decisions: make(chan bool, 1)}
	server := httptest.NewTLSServer(svc.Handler())
	defer server.Close()
	client := server.Client()
	var cookie *http.Cookie
	send := func(method, path, source string, body io.Reader, headers map[string]string, status int) []byte {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, method, server.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		if source != "" {
			request.Header.Set("Origin", source)
		}
		for k, v := range headers {
			request.Header.Set(k, v)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != status {
			t.Fatalf("%s %s: %d, want %d, %s", method, path, response.StatusCode, status, data)
		}
		for _, c := range response.Cookies() {
			if c.Name == "__Host-atelier-session" {
				cookie = c
			}
		}
		return data
	}
	send("GET", "/", "", nil, nil, 200)
	send("GET", "/manifest.webmanifest", "", nil, nil, 200)
	send("GET", "/api/v1/tasks", "", nil, nil, 401)
	send("POST", "/api/v1/auth/login", "https://other.invalid", nil, nil, 403)
	seed, _ := url.Parse(creds.TOTPURI)
	code, err := totp.GenerateCode(seed.Query().Get("secret"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	login, _ := json.Marshal(map[string]string{"password": creds.Password, "totp": code})
	send("POST", "/api/v1/auth/login", origin, bytes.NewReader(login), nil, 204)
	send("PUT", "/api/v1/system/slots", origin, strings.NewReader(`{"limit":2}`), nil, 200)
	send("PUT", "/api/v1/notifications", origin, strings.NewReader(`{"id":"bark","enabled":false,"events":["task_completed"],"config":{"url":"https://api.day.app/testKey"}}`), nil, 204)
	settings := send("GET", "/api/v1/notifications", "", nil, nil, 200)
	if bytes.Contains(settings, []byte("testKey")) || !bytes.Contains(settings, []byte(`"configured":true`)) {
		t.Fatalf("unsafe or missing notification setting %s", settings)
	}
	var encrypted []byte
	if err := db.QueryRow("SELECT encrypted_config FROM notification_channels WHERE id='bark'").Scan(&encrypted); err != nil || bytes.Contains(encrypted, []byte("testKey")) {
		t.Fatal("unencrypted notification configuration", err)
	}
	var task Task
	response := send("POST", "/api/v1/tasks", origin, strings.NewReader(`{"title":"Workspace smoke","goal":"test","harness":"gemini"}`), nil, 201)
	if err = json.Unmarshal(response, &task); err != nil {
		t.Fatal(err)
	}
	prefix := "/api/v1/tasks/" + task.ID
	input := []byte("workspace input")
	sha := fmt.Sprintf("%x", sha256.Sum256(input))
	send("POST", prefix+"/files/upload?name=test.txt&offset=0&upload=00112233445566778899aabbccddeeff&size=15", origin, bytes.NewReader(input), map[string]string{"X-Chunk-SHA256": sha}, 200)
	data := send("GET", prefix+"/files/download?area=input&path=test.txt", "", nil, nil, 200)
	if !bytes.Equal(data, input) {
		t.Fatal("download modified content")
	}
	partial := send("GET", prefix+"/files/download?area=input&path=test.txt", "", nil, map[string]string{"Range": "bytes=0-3"}, 206)
	if string(partial) != "work" {
		t.Fatalf("download range = %q", partial)
	}
	send("GET", prefix+"/files/download?area=input&path=../master.key", "", nil, nil, 404)
	header := http.Header{"Origin": []string{origin}, "Cookie": []string{cookie.Name + "=" + cookie.Value}}
	url := "wss" + strings.TrimPrefix(server.URL, "https") + "/ws/ui?task=" + task.ID
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client, HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	send("POST", prefix+"/start", origin, strings.NewReader("{}"), nil, 202)
	var request string
	for request == "" {
		var frame liveEvent
		if err = wsjson.Read(ctx, conn, &frame); err != nil {
			t.Fatal(err)
		}
		var event harness.AgentEvent
		if err = json.Unmarshal(frame.Data, &event); err != nil {
			t.Fatal(err)
		}
		if event.Type == harness.EventPermissionRequest {
			request = event.Payload["request_id"].(string)
		}
	}
	send("POST", "/api/v1/approvals/"+request+"/decide", origin, strings.NewReader(`{"approved":true}`), nil, 204)
	send("POST", "/api/v1/approvals/"+request+"/decide", origin, strings.NewReader(`{"approved":true}`), nil, 409)
	for {
		var frame liveEvent
		if err = wsjson.Read(ctx, conn, &frame); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(frame.Data, []byte("COMPLETED")) {
			break
		}
	}
	var session string
	if err = db.QueryRow("SELECT cli_session_id FROM task_runs WHERE task_id=?", task.ID).Scan(&session); err != nil || session != "native-session" {
		t.Fatal("missing session", session, err)
	}
	send("POST", "/api/v1/auth/logout", origin, nil, nil, 204)
	send("GET", prefix, "", nil, nil, 401)
	if err = log.Verify(ctx); err != nil {
		t.Fatal(err)
	}
}
