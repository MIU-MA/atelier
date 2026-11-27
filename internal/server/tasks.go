package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"atelier/internal/audit"
	"atelier/internal/harness"
	"atelier/internal/httpx"
	"atelier/internal/notify"
)

const maxRunEvents = 2000

type Task struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Goal     string `json:"goal"`
	Harness  string `json:"harness"`
	Mode     string `json:"mode"`
	Workflow string `json:"workflow_id,omitempty"`
	Status   string `json:"status"`
	Updated  int64  `json:"updated_at"`
}

type taskRuntime struct {
	run    string
	cancel context.CancelFunc
}

type tasks struct {
	db        *sql.DB
	log       *audit.Log
	notifiers *notify.Center
	base      string
	ctx       context.Context
	adapters  map[string]harness.HarnessAdapter
	mu        sync.Mutex
	active    map[string]taskRuntime
	fileUsers map[string]int
	workers   sync.WaitGroup
}

func id() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (t *tasks) record(ctx context.Context, id string) (Task, error) {
	var task Task
	err := t.db.QueryRowContext(ctx, "SELECT id,title,goal,harness_id,status,updated_at,mode,coalesce(workflow_id,'') FROM tasks WHERE id=?", id).Scan(&task.ID, &task.Title, &task.Goal, &task.Harness, &task.Status, &task.Updated, &task.Mode, &task.Workflow)
	return task, err
}
func (t *tasks) list(w http.ResponseWriter, r *http.Request) {
	rows, err := t.db.QueryContext(r.Context(), "SELECT id,title,goal,harness_id,status,updated_at,mode,coalesce(workflow_id,'') FROM tasks ORDER BY updated_at DESC,rowid DESC LIMIT 50")
	if err != nil {
		httpx.Error(w, 500, "无法读取任务")
		return
	}
	defer rows.Close()
	result := make([]Task, 0)
	for rows.Next() {
		var task Task
		if err := rows.Scan(&task.ID, &task.Title, &task.Goal, &task.Harness, &task.Status, &task.Updated, &task.Mode, &task.Workflow); err != nil {
			httpx.Error(w, 500, "无法读取任务")
			return
		}
		result = append(result, task)
	}
	if rows.Err() != nil {
		httpx.Error(w, 500, "无法读取任务")
		return
	}
	httpx.JSON(w, 200, result)
}
func (t *tasks) get(w http.ResponseWriter, r *http.Request) {
	task, err := t.record(r.Context(), r.PathValue("id"))
	if err != nil {
		httpx.Error(w, 404, "任务不存在")
		return
	}
	httpx.JSON(w, 200, task)
}
func (t *tasks) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title, Goal, Harness, Mode string
		Workflow                   string `json:"workflow_id"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	if len(req.Title) == 0 || len(req.Title) > 180 || len(req.Goal) == 0 || len(req.Goal) > 16000 || t.adapters[req.Harness] == nil {
		httpx.Error(w, 400, "请填写任务名称、任务指令并选择 CLI")
		return
	}
	ctx := r.Context()
	if req.Mode == "" {
		req.Mode = "single"
	}
	if req.Mode != "single" && req.Mode != "dynamic" && req.Mode != "sop" || (req.Mode == "sop") != (req.Workflow != "") {
		httpx.Error(w, 400, "请选择执行模式与模板")
		return
	}
	if req.Workflow != "" {
		var exists int
		if t.db.QueryRowContext(ctx, "SELECT count(*) FROM workflows WHERE id=?", req.Workflow).Scan(&exists) != nil || exists != 1 {
			httpx.Error(w, 400, "模板不存在")
			return
		}
	}
	task := Task{ID: id(), Title: req.Title, Goal: req.Goal, Harness: req.Harness, Mode: req.Mode, Workflow: req.Workflow, Status: "DRAFT", Updated: time.Now().Unix()}
	path := filepath.Join(t.base, task.ID)
	if err := os.Mkdir(path, 0700); err != nil {
		httpx.Error(w, 500, "无法创建独立的任务工作区")
		return
	}
	commit := false
	defer func() {
		if !commit {
			_ = os.RemoveAll(path)
		}
	}()
	for _, folder := range []string{"input", "work", "output", "staging"} {
		if err := os.MkdirAll(filepath.Join(path, folder), 0700); err != nil {
			httpx.Error(w, 500, "无法创建工作区")
			return
		}
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, "INSERT INTO tasks(id,title,goal,harness_id,status,mode,workflow_id) VALUES(?,?,?,?,?,?,nullif(?,''))", task.ID, task.Title, task.Goal, task.Harness, task.Status, task.Mode, task.Workflow)
		if err == nil {
			err = t.log.InTx(ctx, tx, "owner", "task.created", task.ID, httpx.IP(r), map[string]any{"harness": task.Harness})
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		httpx.Error(w, 500, "无法创建任务")
		return
	}
	commit = true
	httpx.JSON(w, 201, task)
}
func (t *tasks) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Prompt string
		Resume bool
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	if len(req.Prompt) > 16000 {
		httpx.Error(w, 400, "任务指令过长")
		return
	}
	ctx := r.Context()
	task, err := t.record(ctx, r.PathValue("id"))
	if err != nil {
		httpx.Error(w, 404, "任务不存在")
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx.Err() != nil || len(t.active) >= 16 || t.fileUsers[task.ID] > 0 {
		httpx.Error(w, 409, "任务队列已满或工作区正在传输")
		return
	}
	if _, ok := t.active[task.ID]; ok {
		httpx.Error(w, 409, "任务已有执行")
		return
	}
	task, err = t.record(ctx, task.ID)
	if err != nil {
		httpx.Error(w, 404, "任务不存在")
		return
	}
	if req.Prompt != "" {
		task.Goal = req.Prompt
	}
	var pendingUploads int
	if err = t.db.QueryRowContext(ctx, "SELECT count(*) FROM file_transfers WHERE task_id=? AND direction='UP' AND status='UPLOADING'", task.ID).Scan(&pendingUploads); err != nil || pendingUploads > 0 {
		httpx.Error(w, 409, "设备输入仍在传输，请完成后再运行")
		return
	}
	if task.Mode != "single" {
		t.startWorkflow(w, r, task)
		return
	}
	if task.Status == "DELIVERING" {
		httpx.Error(w, 409, "文件正在交付")
		return
	}
	if task.Status != "DRAFT" && req.Prompt == "" {
		httpx.Error(w, 400, "继续任务需要新的指令")
		return
	}
	var resume string
	if req.Resume {
		err = t.db.QueryRowContext(ctx, "SELECT cli_session_id FROM task_runs WHERE task_id=? AND cli_session_id<>'' ORDER BY rowid DESC LIMIT 1", task.ID).Scan(&resume)
		if err != nil {
			httpx.Error(w, 409, "任务没有可恢复的 CLI 会话")
			return
		}
	}
	run := id()
	tx, err := t.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, "INSERT INTO task_runs(id,task_id,harness_id,status) VALUES(?,?,?,'QUEUED')", run, task.ID, task.Harness)
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE tasks SET status='QUEUED',goal=?,updated_at=unixepoch() WHERE id=?", task.Goal, task.ID)
		}
		if err == nil {
			err = t.log.InTx(ctx, tx, "owner", "run.queued", run, httpx.IP(r), map[string]any{"task": task.ID, "resume": req.Resume})
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		httpx.Error(w, 500, "无法排队")
		return
	}
	runCtx, cancel := context.WithTimeout(t.ctx, 45*time.Minute)
	t.active[task.ID] = taskRuntime{run: run, cancel: cancel}
	t.workers.Go(func() { t.execute(runCtx, cancel, task, run, resume) })
	httpx.JSON(w, 202, map[string]string{"run_id": run})
}
func (t *tasks) execute(ctx context.Context, cancel context.CancelFunc, task Task, run, resume string) {
	defer cancel()
	defer func() { t.mu.Lock(); delete(t.active, task.ID); t.mu.Unlock() }()
	a := t.adapters[task.Harness]
	request := harness.TurnRequest{RunID: run, WorkDir: filepath.Join(t.base, task.ID, "work"), Prompt: task.Goal, ResumeSessionID: resume, TimeoutSec: 1200}
	events, err := a.RunTurn(ctx, request)
	status := "FAILED"
	count := 0
	writeFailed := false
	if err == nil {
		for event := range events {
			count++
			if count > maxRunEvents {
				cancel()
				continue
			}
			if event.Type == harness.EventCompleted {
				status = "COMPLETED"
				continue
			}
			if err := t.event(ctx, task, run, event); err != nil {
				if ctx.Err() == nil {
					writeFailed = true
				}
				cancel()
				continue
			}
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) && count <= maxRunEvents && !writeFailed {
		status = "CANCELLED"
	}
	cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := t.finish(cleanup, task, run, status); err != nil {
		return
	}
	switch status {
	case "COMPLETED":
		t.notifiers.Enqueue(cleanup, notify.Message{Event: notify.Completed, Target: task.ID, Title: "Atelier 任务已完成"})
	case "FAILED":
		t.notifiers.Enqueue(cleanup, notify.Message{Event: notify.Failed, Target: task.ID, Title: "Atelier 任务执行失败"})
	}
}
func (t *tasks) event(ctx context.Context, task Task, run string, event harness.AgentEvent) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if event.Type == harness.EventInit {
		if _, err = tx.ExecContext(ctx, "UPDATE task_runs SET status='RUNNING',started_at=coalesce(started_at,unixepoch()),cli_session_id=CASE WHEN ?='' THEN cli_session_id ELSE ? END WHERE id=?", event.SessionID, event.SessionID, run); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status=CASE WHEN status='VERIFYING' THEN status ELSE 'RUNNING' END,updated_at=unixepoch() WHERE id=?", task.ID); err != nil {
			return err
		}
		if event.SessionID == "" {
			if err = t.log.InTx(ctx, tx, "hub", "run.started", run, "", map[string]any{"harness": task.Harness}); err != nil {
				return err
			}
		}
	}
	if event.Type == harness.EventPermissionRequest {
		request := event.Payload["request_id"]
		if _, err = tx.ExecContext(ctx, "INSERT INTO approvals(id,task_id,run_id,summary,status) VALUES(?,?,?,?,'PENDING')", request, task.ID, run, event.Text); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status='WAITING_APPROVAL',updated_at=unixepoch() WHERE id=?", task.ID); err != nil {
			return err
		}
		if err = t.log.InTx(ctx, tx, "hub", "approval.requested", request.(string), "", map[string]any{"task": task.ID}); err != nil {
			return err
		}
	}
	if err = insertEvent(ctx, tx, task.ID, run, event); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if event.Type == harness.EventPermissionRequest {
		t.notifiers.Enqueue(ctx, notify.Message{Event: notify.Approval, Target: task.ID, Title: "Atelier 有文件编辑请求等待审批"})
	}
	if event.Type == harness.EventError && event.Payload["code"] == "auth_expired" {
		t.notifiers.Enqueue(ctx, notify.Message{Event: notify.AuthExpired, Target: task.Harness, Title: "Atelier 官方 CLI 登录需要检查"})
	}
	return nil
}
func insertEvent(ctx context.Context, tx *sql.Tx, task, run string, e harness.AgentEvent) error {
	e.RunID = run
	frame, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO task_events(task_id,run_id,event_json) VALUES(?,?,?)", task, run, frame)
	return err
}
func (t *tasks) finish(ctx context.Context, task Task, run, status string) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE approvals SET status='EXPIRED',decided_at=unixepoch() WHERE run_id=? AND status='PENDING'", run); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE task_runs SET status=?,ended_at=unixepoch() WHERE id=?", status, run); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status=?,updated_at=unixepoch() WHERE id=?", status, task.ID); err != nil {
		return err
	}
	done := harness.NewEvent(harness.EventCompleted, "")
	done.Payload = map[string]any{"status": status}
	if err = insertEvent(ctx, tx, task.ID, run, done); err != nil {
		return err
	}
	if err = t.log.InTx(ctx, tx, "hub", "run.finished", run, "", map[string]any{"status": status}); err != nil {
		return err
	}
	return tx.Commit()
}
func (t *tasks) cancel(w http.ResponseWriter, r *http.Request) {
	t.mu.Lock()
	defer t.mu.Unlock()
	state, ok := t.active[r.PathValue("id")]
	if !ok {
		httpx.Error(w, 409, "任务未在运行")
		return
	}
	if err := t.log.Append(r.Context(), "owner", "run.cancel_requested", state.run, httpx.IP(r), nil); err != nil {
		httpx.Error(w, 500, "无法记录取消操作")
		return
	}
	state.cancel()
	w.WriteHeader(204)
}
func (t *tasks) approve(w http.ResponseWriter, r *http.Request) {
	var decision harness.PermissionDecision
	if !httpx.Decode(w, r, &decision) {
		return
	}
	ctx := r.Context()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.decideWorkflowGate(w, r, decision.Approved) {
		return
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		httpx.Error(w, 500, "审批失败")
		return
	}
	defer tx.Rollback()
	request := r.PathValue("id")
	var taskID, run, provider string
	err = tx.QueryRowContext(ctx, `SELECT a.task_id,a.run_id,r.harness_id FROM approvals a JOIN task_runs r ON a.run_id=r.id WHERE a.id=? AND a.status='PENDING'`, request).Scan(&taskID, &run, &provider)
	if err != nil {
		httpx.Error(w, 409, "审批已处理或已过期")
		return
	}
	active, ok := t.active[taskID]
	if !ok || active.run != run {
		httpx.Error(w, 409, "该任务已停止")
		return
	}
	status := "DENIED"
	if decision.Approved {
		status = "APPROVED"
	}
	if _, err = tx.ExecContext(ctx, "UPDATE approvals SET status=?,decided_at=unixepoch() WHERE id=?", status, request); err == nil {
		_, err = tx.ExecContext(ctx, "UPDATE tasks SET status='RUNNING',updated_at=unixepoch() WHERE id=?", taskID)
	}
	if err == nil {
		err = t.log.InTx(ctx, tx, "owner", "approval.decided", request, httpx.IP(r), map[string]any{"approved": decision.Approved})
	}
	if err == nil {
		event := harness.NewEvent(harness.EventToolResult, "")
		event.Payload = map[string]any{"request_id": request, "status": status}
		err = insertEvent(ctx, tx, taskID, run, event)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		httpx.Error(w, 500, "无法保存审批")
		return
	}
	if err = t.adapters[provider].RespondPermission(ctx, request, decision); err != nil {
		httpx.Error(w, 409, "审批已记录，但执行进程已停止等待")
		return
	}
	w.WriteHeader(204)
}
func (t *tasks) approvals(w http.ResponseWriter, r *http.Request) {
	rows, err := t.db.QueryContext(r.Context(), "SELECT id,task_id,summary,kind FROM approvals WHERE status='PENDING' ORDER BY created_at LIMIT 25")
	if err != nil {
		httpx.Error(w, 500, "无法读取审批")
		return
	}
	defer rows.Close()
	result := make([]map[string]string, 0)
	for rows.Next() {
		var id, task, summary, kind string
		if err = rows.Scan(&id, &task, &summary, &kind); err != nil {
			httpx.Error(w, 500, "无法读取审批")
			return
		}
		result = append(result, map[string]string{"id": id, "task_id": task, "summary": summary, "kind": kind})
	}
	if rows.Err() != nil {
		httpx.Error(w, 500, "无法读取审批")
		return
	}
	httpx.JSON(w, 200, result)
}
func (t *tasks) recover(ctx context.Context) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE task_runs SET status='FAILED',ended_at=unixepoch() WHERE status IN ('RUNNING','QUEUED')")
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status='FAILED',updated_at=unixepoch() WHERE status IN ('RUNNING','QUEUED','WAITING_APPROVAL') AND mode='single'"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE approvals SET status='EXPIRED',decided_at=unixepoch() WHERE status='PENDING' AND kind='CLI'"); err != nil {
			return err
		}
		if err = t.log.InTx(ctx, tx, "hub", "run.recovered", "hub", "", map[string]any{"interrupted": n}); err != nil {
			return err
		}
	}
	return tx.Commit()
}
