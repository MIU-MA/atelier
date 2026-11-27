package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"atelier/internal/audit"
	"atelier/internal/auth"
	"atelier/internal/crypto"
	"atelier/internal/device"
	"atelier/internal/filebridge"
	"atelier/internal/harness"
	"atelier/internal/orchestrator"
	"atelier/internal/store"
	"atelier/internal/winfs"
)

type workflowFixture struct {
	fakeHarness
	provider string
	turns    atomic.Int32
}

func (f *workflowFixture) RunTurn(ctx context.Context, req harness.TurnRequest) (<-chan harness.AgentEvent, error) {
	count := f.turns.Add(1)
	write := func(rel, text string) error {
		return os.WriteFile(filepath.Join(req.WorkDir, filepath.FromSlash(rel)), []byte(text), 0600)
	}
	var err error
	switch f.provider {
	case "gemini":
		err = write(".atelier/plan.md", "Plan")
	case "codex":
		if count > 1 && (req.ResumeSessionID != "codex-session" || !strings.Contains(req.Prompt, "revise implementation")) {
			return nil, fmt.Errorf("codex fallback: no session or feedback: %+v", req)
		}
		if _, err = os.ReadFile(filepath.Join(req.WorkDir, ".atelier", "plan.md")); err == nil {
			err = write(".atelier/implementation.md", "Implementation")
		}
		if err == nil {
			err = write("original.txt", "new content")
		}
		if err == nil && count == 1 {
			err = os.Remove(filepath.Join(req.WorkDir, "removed.txt"))
		}
	case "dsh":
		report := `{"passed":true,"issues":[]}`
		if count == 1 {
			report = `{"passed":false,"issues":["revise implementation"]}`
		}
		err = write(".atelier/review.json", report)
	}
	if err != nil {
		return nil, err
	}
	out := make(chan harness.AgentEvent, 3)
	out <- harness.NewEvent(harness.EventInit, "")
	opened := harness.NewEvent(harness.EventInit, "")
	opened.SessionID = f.provider + "-session"
	out <- opened
	out <- harness.NewEvent(harness.EventCompleted, "")
	close(out)
	return out, nil
}

func TestWorkflowApprovalAndOfflineWindowsDelivery(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 25*time.Second)
	defer stop()
	base := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(base, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	keys := make([]byte, 32)
	v, _ := crypto.New(keys)
	log := audit.New(db, keys)
	accounts, err := auth.New(db, v, log, "https://atelier.test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, base, "https://atelier.test", db, accounts, v, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { stop(); s.Wait() }()
	for _, provider := range []string{"gemini", "codex", "dsh"} {
		s.tasks.adapters[provider] = &workflowFixture{provider: provider}
	}

	request := func(handler http.HandlerFunc, method, path, id, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	created := request(s.tasks.create, "POST", "/tasks", "", `{"title":"pipeline","goal":"acceptance","harness":"gemini","mode":"sop","workflow_id":"hetero-dev-loop"}`, 201)
	var task Task
	if err = json.Unmarshal(created.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "project")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"original.txt", "removed.txt"} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte("baseline"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := winfs.Open([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	cas, err := filebridge.NewCAS(filepath.Join(base, "device-blocks"))
	if err != nil {
		t.Fatal(err)
	}
	agent := &filebridge.Agent{FS: files, CAS: cas, Limit: filebridge.MaxFile}
	socket := httptest.NewServer(http.HandlerFunc(s.devices.WebSocket))
	defer socket.Close()
	url := "ws" + strings.TrimPrefix(socket.URL, "http")
	key, err := device.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := s.devices.Token(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = device.Dial(ctx, url, key, device.Pair, "fixture", token); err != nil {
		t.Fatal(err)
	}
	uploader, owner, err := device.Dial(ctx, url, key, device.Push, "", "")
	if err != nil {
		t.Fatal(err)
	}
	go uploader.Serve(nil)
	if err = agent.Upload(ctx, uploader, filebridge.Pull{Task: task.ID, Location: filebridge.Location{Root: 0, Path: "."}}); err != nil {
		uploader.Close()
		t.Fatal(err)
	}
	uploader.Close()

	waitFor := func(status string) {
		t.Helper()
		timer := time.NewTicker(30 * time.Millisecond)
		defer timer.Stop()
		for {
			got, err := s.tasks.record(ctx, task.ID)
			s.tasks.mu.Lock()
			_, working := s.tasks.active[task.ID]
			s.tasks.mu.Unlock()
			if err == nil && got.Status == status && !working {
				return
			}
			if err == nil && got.Status == "FAILED" {
				logs, _ := log.Recent(ctx)
				for _, e := range logs {
					t.Logf("%+v", e)
				}
				t.Fatalf("expected %s, workflow failed", status)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("expected %s, got %s (%v)", status, got.Status, err)
			case <-timer.C:
			}
		}
	}
	request(s.tasks.start, "POST", "/tasks/start", task.ID, `{}`, 202)
	waitFor("WAITING_APPROVAL")
	var approval string
	if err = db.QueryRow("SELECT id FROM approvals WHERE task_id=? AND kind='WORKFLOW' AND status='PENDING'", task.ID).Scan(&approval); err != nil {
		t.Fatal(err)
	}
	request(s.tasks.approve, "POST", "/approvals/decide", approval, `{"approved":true}`, 204)
	waitFor("READY_TO_DELIVER")
	d, err := s.diff(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Project) != 2 || d.SourceDevice != owner {
		t.Fatalf("diff: %+v", d)
	}
	raw, _ := json.Marshal(map[string]string{"mode": "B", "device_id": owner, "token": d.Token})
	request(s.deliver, "POST", "/files/deliver", task.ID, string(raw), 202)
	waitFor("DELIVERING")
	peer, _, err := device.Dial(ctx, url, key, device.Run, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	go peer.Serve(func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		return agent.Handler(ctx, peer, method, raw)
	})
	waitFor("COMPLETED")
	content, err := os.ReadFile(filepath.Join(dir, "original.txt"))
	if err != nil || string(content) != "new content" {
		t.Fatalf("project file: %q %v", content, err)
	}
	for _, name := range []string{"removed.txt", ".atelier-trash"} {
		_, err = os.Stat(filepath.Join(dir, name))
		if name == "removed.txt" && !os.IsNotExist(err) || name == ".atelier-trash" && err != nil {
			t.Fatalf("local path %s: %v", name, err)
		}
	}
	backups, err := filepath.Glob(filepath.Join(dir, ".atelier-backup", "*", "original.txt"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups %v: %v", backups, err)
	}
	old, err := os.ReadFile(backups[0])
	if err != nil || string(old) != "baseline" {
		t.Fatalf("backup %q: %v", old, err)
	}
}

type scriptedHarness struct {
	fakeHarness
	turn func(harness.TurnRequest) error
}

func (f *scriptedHarness) RunTurn(_ context.Context, req harness.TurnRequest) (<-chan harness.AgentEvent, error) {
	if err := f.turn(req); err != nil {
		return nil, err
	}
	out := make(chan harness.AgentEvent, 2)
	init := harness.NewEvent(harness.EventInit, "")
	init.SessionID = "scripted-session"
	out <- init
	out <- harness.NewEvent(harness.EventCompleted, "")
	close(out)
	return out, nil
}

func TestDynamicPlanCanBeSavedAsWorkflow(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	base := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(base, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key := make([]byte, 32)
	v, _ := crypto.New(key)
	log := audit.New(db, key)
	accounts, err := auth.New(db, v, log, "https://atelier.test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, base, "https://atelier.test", db, accounts, v, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { stop(); s.Wait() }()
	write := func(req harness.TurnRequest, name, body string) error {
		if !req.UseWorkDir {
			return fmt.Errorf("missing workflow cwd")
		}
		return os.WriteFile(filepath.Join(req.WorkDir, ".atelier", name), []byte(body), 0600)
	}
	s.tasks.adapters["gemini"] = &scriptedHarness{turn: func(req harness.TurnRequest) error {
		if strings.Contains(req.Prompt, "将 JSON 计划写到") {
			return write(req, "plan.json", `{"id":"dynamic-test","name":"Dynamic","max_total_turns":5,"steps":[{"id":"worker","role":"coder","prompt_template":"Produce {{.TaskGoal}}","outputs":[".atelier/result.md"]}]}`)
		}
		if req.ResumeSessionID != "scripted-session" {
			return fmt.Errorf("planner session not resumed")
		}
		return write(req, "decision.json", `{"action":"finish","feedback":""}`)
	}}
	s.tasks.adapters["codex"] = &scriptedHarness{turn: func(req harness.TurnRequest) error { return write(req, "result.md", req.Prompt) }}
	call := func(handler http.HandlerFunc, id, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(ctx)
		req.SetPathValue("id", id)
		res := httptest.NewRecorder()
		handler(res, req)
		if res.Code != status {
			t.Fatalf("got %d want %d: %s", res.Code, status, res.Body.String())
		}
		return res.Body.Bytes()
	}
	var task Task
	if err := json.Unmarshal(call(s.tasks.create, "", `{"title":"Dynamic","goal":"deliver","harness":"gemini","mode":"dynamic"}`, 201), &task); err != nil {
		t.Fatal(err)
	}
	call(s.tasks.start, task.ID, "{}", 202)
	wait := func(status string) {
		t.Helper()
		timer := time.NewTicker(30 * time.Millisecond)
		defer timer.Stop()
		for {
			found, err := s.tasks.record(ctx, task.ID)
			s.tasks.mu.Lock()
			_, active := s.tasks.active[task.ID]
			s.tasks.mu.Unlock()
			if err == nil && found.Status == status && !active {
				return
			}
			if found.Status == "FAILED" {
				t.Fatalf("dynamic workflow failed before %s", status)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("dynamic workflow stalled at %s", found.Status)
			case <-timer.C:
			}
		}
	}
	wait("WAITING_APPROVAL")
	var approval string
	if err = db.QueryRow("SELECT id FROM approvals WHERE task_id=? AND kind='WORKFLOW'", task.ID).Scan(&approval); err != nil {
		t.Fatal(err)
	}
	call(s.tasks.approve, approval, `{"approved":true}`, 204)
	wait("READY_TO_DELIVER")
	var saved workflowRow
	if err = json.Unmarshal(call(s.tasks.saveWorkflow, task.ID, `{"id":"saved","name":"Reusable"}`, 201), &saved); err != nil {
		t.Fatal(err)
	}
	spec, err := orchestrator.Parse(saved.YAML)
	if err != nil || len(spec.Steps) != 2 || !spec.Steps[1].Gate() {
		t.Fatalf("saved workflow: %+v %v", spec, err)
	}
}
