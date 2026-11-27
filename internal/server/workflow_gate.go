package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"atelier/internal/httpx"
	"atelier/internal/notify"
	"atelier/internal/orchestrator"
)

func (t *tasks) pauseWorkflow(ctx context.Context, task Task, e *execution, step orchestrator.Step) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	e.State.Gate = step.ID
	state, err := json.Marshal(e.State)
	if err != nil {
		return err
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	run, approval := id(), id()
	if _, err = tx.ExecContext(ctx, "INSERT INTO task_runs(id,task_id,step_id,harness_id,status,started_at) VALUES(?,?,?,?,'WAITING_APPROVAL',unixepoch())", run, task.ID, step.ID, task.Harness); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO approvals(id,task_id,run_id,summary,status,kind) VALUES(?,?,?,?,'PENDING','WORKFLOW')", approval, task.ID, run, step.Message); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE workflow_executions SET state_json=? WHERE task_id=?", state, task.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status='WAITING_APPROVAL',updated_at=unixepoch() WHERE id=?", task.ID); err != nil {
		return err
	}
	if err = t.log.InTx(ctx, tx, "hub", "workflow.approval_requested", approval, "", map[string]any{"task": task.ID, "step": step.ID}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	t.notifiers.Enqueue(ctx, notify.Message{Event: notify.Approval, Target: task.ID, Title: "Atelier 工作流等待确认"})
	return nil
}

// decideWorkflowGate is called with the task registry locked.
func (t *tasks) decideWorkflowGate(w http.ResponseWriter, r *http.Request, approved bool) bool {
	ctx := r.Context()
	req := r.PathValue("id")
	var taskID, run string
	err := t.db.QueryRowContext(ctx, "SELECT task_id,run_id FROM approvals WHERE id=? AND kind='WORKFLOW' AND status='PENDING'", req).Scan(&taskID, &run)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		httpx.Error(w, 500, "无法读取审批")
		return true
	}
	if _, active := t.active[taskID]; active {
		httpx.Error(w, 409, "流程正在释放上一步槽位，请重试")
		return true
	}
	task, err := t.record(ctx, taskID)
	if err != nil || task.Status != "WAITING_APPROVAL" {
		httpx.Error(w, 409, "流程已结束")
		return true
	}
	e, err := t.workflowRecord(ctx, taskID)
	if err != nil {
		httpx.Error(w, 500, "无法读取流程状态")
		return true
	}
	status, decision, runState := "CANCELLED", "DENIED", "CANCELLED"
	if approved {
		if err = e.State.Approve(e.Spec, true); err != nil {
			httpx.Error(w, 409, "审批节点已变更")
			return true
		}
		status, decision, runState = "QUEUED", "APPROVED", "COMPLETED"
	} else {
		e.State.Gate = ""
	}
	raw, err := json.Marshal(e.State)
	if err != nil {
		httpx.Error(w, 500, "无法保存审批")
		return true
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, "UPDATE approvals SET status=?,decided_at=unixepoch() WHERE id=? AND status='PENDING'", decision, req)
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE tasks SET status=?,updated_at=unixepoch() WHERE id=?", status, taskID)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE workflow_executions SET state_json=? WHERE task_id=?", raw, taskID)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE task_runs SET status=?,ended_at=unixepoch() WHERE id=?", runState, run)
		}
		if err == nil {
			err = t.log.InTx(ctx, tx, "owner", "workflow.approval_decided", req, httpx.IP(r), map[string]any{"approved": approved})
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		httpx.Error(w, 500, "无法保存审批")
		return true
	}
	if approved {
		t.launchWorkflow(task)
	}
	w.WriteHeader(204)
	return true
}

func (t *tasks) recoverWorkflows(ctx context.Context) error {
	rows, err := t.db.QueryContext(ctx, "SELECT t.id FROM tasks t JOIN workflow_executions e ON e.task_id=t.id WHERE t.status IN ('QUEUED','RUNNING','VERIFYING') OR (t.status='WAITING_APPROVAL' AND NOT EXISTS(SELECT 1 FROM approvals a WHERE a.task_id=t.id AND a.kind='WORKFLOW' AND a.status='PENDING'))")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var task string
		if err = rows.Scan(&task); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, task)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, id := range ids {
		task, err := t.record(ctx, id)
		if err != nil {
			return err
		}
		t.launchWorkflow(task)
	}
	return nil
}
