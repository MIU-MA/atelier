package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"atelier/internal/harness"
	"atelier/internal/httpx"
	"atelier/internal/notify"
	"atelier/internal/orchestrator"
)

type execution struct {
	Spec  orchestrator.Workflow
	Roles map[string]orchestrator.Role
	State orchestrator.State `json:"-"`
}

func (t *tasks) workflowRecord(ctx context.Context, id string) (execution, error) {
	var e execution
	var spec, state []byte
	err := t.db.QueryRowContext(ctx, "SELECT snapshot_json,state_json FROM workflow_executions WHERE task_id=?", id).Scan(&spec, &state)
	if err == nil {
		err = json.Unmarshal(spec, &e)
	}
	if err == nil {
		err = json.Unmarshal(state, &e.State)
	}
	return e, err
}

func (t *tasks) persistWorkflow(ctx context.Context, task string, e execution) error {
	spec, err := json.Marshal(e)
	if err != nil {
		return err
	}
	state, err := json.Marshal(e.State)
	if err != nil {
		return err
	}
	_, err = t.db.ExecContext(ctx, "UPDATE workflow_executions SET snapshot_json=?,state_json=? WHERE task_id=?", spec, state, task)
	return err
}

func (t *tasks) startWorkflow(w http.ResponseWriter, r *http.Request, task Task) {
	ctx := r.Context()
	if task.Status != "DRAFT" && task.Status != "FAILED" {
		httpx.Error(w, 409, "流程已开始或已结束")
		return
	}
	roles, err := t.roleList(ctx)
	if err != nil {
		httpx.Error(w, 500, "无法读取流程角色")
		return
	}
	e := execution{Roles: roles}
	if task.Mode == "sop" {
		var raw string
		err = t.db.QueryRowContext(ctx, "SELECT dag_yaml FROM workflows WHERE id=?", task.Workflow).Scan(&raw)
		if err == nil {
			e.Spec, err = orchestrator.Parse(raw)
		}
		if err != nil || !hasRoles(e.Spec, roles) {
			httpx.Error(w, 409, "模板或角色已变更")
			return
		}
		e.State.Planned = true
	}
	snapshot, err := json.Marshal(e)
	if err != nil {
		httpx.Error(w, 500, "无法保存流程")
		return
	}
	state, err := json.Marshal(e.State)
	if err != nil {
		httpx.Error(w, 500, "无法保存流程状态")
		return
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, "INSERT INTO workflow_executions(task_id,snapshot_json,state_json) VALUES(?,?,?) ON CONFLICT(task_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,state_json=excluded.state_json", task.ID, snapshot, state)
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE tasks SET status='QUEUED',goal=?,updated_at=unixepoch() WHERE id=?", task.Goal, task.ID)
		}
		if err == nil {
			err = t.log.InTx(ctx, tx, "owner", "workflow.queued", task.ID, httpx.IP(r), map[string]any{"mode": task.Mode})
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		httpx.Error(w, 500, "无法启动流程")
		return
	}
	t.launchWorkflow(task)
	httpx.JSON(w, 202, map[string]string{"task_id": task.ID})
}

// launchWorkflow is called while holding the task registry lock.
func (t *tasks) launchWorkflow(task Task) {
	ctx, cancel := context.WithTimeout(t.ctx, 3*time.Hour)
	t.active[task.ID] = taskRuntime{run: task.ID, cancel: cancel}
	t.workers.Go(func() {
		defer cancel()
		defer func() { t.mu.Lock(); delete(t.active, task.ID); t.mu.Unlock() }()
		status, err := t.executeWorkflow(ctx, task)
		if status == "" {
			return
		}
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if t.ctx.Err() != nil {
			return
		} // Restart resumes the last durable checkpoint.
		if errors.Is(ctx.Err(), context.Canceled) {
			status = "CANCELLED"
		}
		if err = t.workflowStatus(cleanup, task.ID, status, err); err != nil {
			return
		}
		if status == "READY_TO_DELIVER" {
			t.notifiers.Enqueue(cleanup, notify.Message{Event: notify.Completed, Target: task.ID, Title: "Atelier 工作流已准备交付"})
		}
		if status == "FAILED" {
			t.notifiers.Enqueue(cleanup, notify.Message{Event: notify.Failed, Target: task.ID, Title: "Atelier 工作流已停止"})
		}
	})
}

func (t *tasks) workflowStatus(ctx context.Context, task, status string, cause error) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET status=?,updated_at=unixepoch() WHERE id=?", status, task); err != nil {
		return err
	}
	details := map[string]any{"status": status}
	if cause != nil {
		details["reason"] = cause.Error()
	}
	if err = t.log.InTx(ctx, tx, "hub", "workflow.finished", task, "", details); err != nil {
		return err
	}
	return tx.Commit()
}

func (t *tasks) executeWorkflow(ctx context.Context, task Task) (string, error) {
	e, err := t.workflowRecord(ctx, task.ID)
	if err != nil {
		return "FAILED", err
	}
	dir := filepath.Join(t.base, task.ID, "work")
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "FAILED", err
	}
	defer root.Close()
	if err = root.MkdirAll(".atelier", 0700); err != nil {
		return "FAILED", err
	}
	if !e.State.Planned {
		if err = t.planWorkflow(ctx, root, task, &e); err != nil {
			return "FAILED", err
		}
	}
	for e.State.Cursor < len(e.Spec.Steps) {
		if err = ctx.Err(); err != nil {
			return "FAILED", err
		}
		if task.Mode == "dynamic" && e.State.Supervise {
			if err = t.superviseWorkflow(ctx, root, task, &e); err != nil {
				return "FAILED", err
			}
		}
		if e.State.Cursor >= len(e.Spec.Steps) {
			break
		}
		step := e.Spec.Steps[e.State.Cursor]
		if step.Gate() {
			if err = t.pauseWorkflow(ctx, task, &e, step); err != nil {
				return "FAILED", err
			}
			return "", nil
		}
		for _, name := range step.Inputs {
			if _, err = orchestrator.ReadArtifact(root, name); err != nil {
				return "FAILED", fmt.Errorf("input artifact unavailable: %s", name)
			}
		}
		// Remove stale review decisions before rechecking after a fallback.
		if step.OnReject != nil {
			err = root.Remove(step.Outputs[len(step.Outputs)-1])
			if err != nil && !os.IsNotExist(err) {
				return "FAILED", err
			}
			if _, err = t.db.ExecContext(ctx, "UPDATE tasks SET status='VERIFYING' WHERE id=?", task.ID); err != nil {
				return "FAILED", err
			}
		}
		prompt, err := step.Render(task.Goal, e.State.Feedback)
		if err != nil {
			return "FAILED", err
		}
		if err = t.workflowTurn(ctx, task, &e, step.ID, e.Roles[step.Role], prompt, e.Spec.MaxTurns); err != nil {
			return "FAILED", err
		}
		var report []byte
		for _, name := range step.Outputs {
			report, err = orchestrator.ReadArtifact(root, name)
			if err != nil {
				return "FAILED", fmt.Errorf("step %s did not produce %s", step.ID, name)
			}
		}
		passed, feedback := true, ""
		if step.OnReject != nil {
			passed, feedback, err = orchestrator.Review(report)
			if err != nil {
				return "FAILED", err
			}
		}
		if err = e.State.Next(e.Spec, passed, feedback); err != nil {
			return "FAILED", err
		}
		e.State.Supervise = passed && task.Mode == "dynamic"
		if err = t.persistWorkflow(ctx, task.ID, e); err != nil {
			return "FAILED", err
		}
	}
	return "READY_TO_DELIVER", nil
}

func (t *tasks) planner(task Task) orchestrator.Role {
	return orchestrator.Role{ID: orchestrator.PlannerID, Name: "总管", Harness: task.Harness, Permission: "workspace_write", Timeout: 600}
}

func (t *tasks) planWorkflow(ctx context.Context, root *os.Root, task Task, e *execution) error {
	roleIDs := make([]string, 0, len(e.Roles))
	for id := range e.Roles {
		roleIDs = append(roleIDs, id)
	}
	sort.Strings(roleIDs)
	if len(roleIDs) == 0 {
		return errors.New("no worker roles configured")
	}
	message := "作为总管，检查 work 和 ../input。将 JSON 计划写到 .atelier/plan.json。" +
		"格式：{id,name,description,max_total_turns,steps:[{id,role,prompt_template,inputs,outputs,acceptance}]}。" +
		"文件路径均为 .atelier/ 下的相对路径。inputs 只能引用此前步骤输出。" +
		"步骤最多 8，max_total_turns 至少为步骤数的两倍加 1，上限 24。末尾可加 type 为 human_approval 的审批步骤，包含 id 与 message。" +
		"只在计划内使用角色：" + strings.Join(roleIDs, ", ") + "\n用户目标：" + task.Goal
	if err := t.workflowTurn(ctx, task, e, orchestrator.PlannerID, t.planner(task), message, 24); err != nil {
		return err
	}
	raw, err := orchestrator.ReadArtifact(root, orchestrator.PlanPath)
	if err != nil {
		return err
	}
	if err = orchestrator.DecodeJSON(raw, &e.Spec); err != nil {
		return err
	}
	if len(e.Spec.Steps) == 0 || len(e.Spec.Steps) > 8 || e.Spec.MaxTurns > 24 || e.Spec.MaxTurns < e.State.Turns+1 {
		return errors.New("dynamic plan exceeds execution limits")
	}
	if !e.Spec.Steps[len(e.Spec.Steps)-1].Gate() {
		e.Spec.Steps = append(e.Spec.Steps, orchestrator.Step{ID: "delivery-approval", Type: "human_approval", Message: "请审阅动态流程产物并确认是否进入交付。"})
	}
	if err = e.Spec.Validate(); err != nil {
		return err
	}
	if !hasRoles(e.Spec, e.Roles) {
		return errors.New("dynamic plan selected an unknown role")
	}
	e.State.Planned = true
	return t.persistWorkflow(ctx, task.ID, *e)
}

func (t *tasks) superviseWorkflow(ctx context.Context, root *os.Root, task Task, e *execution) error {
	last := e.State.Cursor - 1
	if last < 0 || last >= len(e.Spec.Steps) {
		return errors.New("invalid supervision checkpoint")
	}
	step := e.Spec.Steps[last]
	if err := root.Remove(orchestrator.DecisionPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	prompt := "复核步骤 " + step.ID + " 的产物 " + strings.Join(step.Outputs, ", ") + "。" +
		"检视 .atelier/plan.json 与实际产物后，在 .atelier/decision.json 写入 JSON {action,feedback}，" +
		"action 可选 continue（执行下一步）、retry（返工本步）或 finish（仅最后一步之后进入审批）。" +
		"若返工，feedback 描述缺陷。任务目标：" + task.Goal
	if err := t.workflowTurn(ctx, task, e, orchestrator.SupervisorID, t.planner(task), prompt, e.Spec.MaxTurns); err != nil {
		return err
	}
	data, err := orchestrator.ReadArtifact(root, orchestrator.DecisionPath)
	if err != nil {
		return err
	}
	var decision struct{ Action, Feedback string }
	if err = orchestrator.DecodeJSON(data, &decision); err != nil {
		return err
	}
	if len(decision.Feedback) > 4000 {
		return errors.New("supervisor feedback exceeds limit")
	}
	switch decision.Action {
	case "continue":
		e.State.Feedback = ""
	case "finish":
		if e.State.Cursor < len(e.Spec.Steps) && !e.Spec.Steps[e.State.Cursor].Gate() {
			return errors.New("supervisor cannot skip planned work")
		}
	case "retry":
		if e.State.Retries == nil {
			e.State.Retries = map[string]int{}
		}
		key := "supervisor/" + step.ID
		if e.State.Retries[key] >= 2 {
			return orchestrator.ErrRetries
		}
		e.State.Retries[key]++
		e.State.Cursor = last
		e.State.Feedback = decision.Feedback
	default:
		return errors.New("invalid supervisor decision")
	}
	e.State.Supervise = false
	return t.persistWorkflow(ctx, task.ID, *e)
}

func (t *tasks) workflowTurn(ctx context.Context, task Task, e *execution, step string, role orchestrator.Role, prompt string, limit int) error {
	if err := e.State.Admit(limit); err != nil {
		return err
	}
	if err := t.persistWorkflow(ctx, task.ID, *e); err != nil {
		return err
	}
	run := id()
	var resume string
	// The planner and supervisor share their own session, independent of workers.
	err := t.db.QueryRowContext(ctx, "SELECT cli_session_id FROM task_runs WHERE task_id=? AND role_id=? AND harness_id=? AND cli_session_id<>'' AND step_id IN (?,?) ORDER BY rowid DESC LIMIT 1", task.ID, role.ID, role.Harness, step, orchestrator.PlannerID).Scan(&resume)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = t.db.ExecContext(ctx, "INSERT INTO task_runs(id,task_id,step_id,role_id,harness_id,status) VALUES(?,?,?,?,?,'QUEUED')", run, task.ID, step, role.ID, role.Harness); err != nil {
		return err
	}
	t.mu.Lock()
	current := t.active[task.ID]
	current.run = run
	t.active[task.ID] = current
	t.mu.Unlock()
	task.Harness = role.Harness
	adapter := t.adapters[role.Harness]
	if adapter == nil {
		return errors.New("role harness is unavailable")
	}
	req := harness.TurnRequest{RunID: run, WorkDir: filepath.Join(t.base, task.ID, "work"), Prompt: prompt, ResumeSessionID: resume, TimeoutSec: role.Timeout, Model: role.Model, SystemPrompt: role.SystemPrompt, PermissionPolicy: role.Permission, UseWorkDir: true}
	turn, cancel := context.WithCancel(ctx)
	defer cancel()
	events, err := adapter.RunTurn(turn, req)
	complete := false
	if err == nil {
		count := 0
		for event := range events {
			count++
			if count > maxRunEvents || err != nil {
				cancel()
				continue
			}
			if event.Type == harness.EventCompleted {
				complete = true
				continue
			}
			if err = t.event(turn, task, run, event); err != nil {
				cancel()
			}
		}
	}
	if err == nil && !complete {
		err = errors.New("harness step did not complete")
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	status := "COMPLETED"
	if err != nil {
		status = "FAILED"
	}
	if endErr := t.finishStep(cleanup, task.ID, run, step, status); endErr != nil && err == nil {
		err = endErr
	}
	return err
}

func (t *tasks) finishStep(ctx context.Context, task, run, step, status string) error {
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
	event := harness.NewEvent(harness.EventCompleted, "")
	event.Payload = map[string]any{"step_id": step, "status": status}
	if err = insertEvent(ctx, tx, task, run, event); err != nil {
		return err
	}
	if err = t.log.InTx(ctx, tx, "hub", "workflow.step_finished", run, "", map[string]any{"step": step, "status": status}); err != nil {
		return err
	}
	return tx.Commit()
}
