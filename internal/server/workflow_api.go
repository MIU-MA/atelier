package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"atelier/internal/httpx"
	"atelier/internal/orchestrator"
	"gopkg.in/yaml.v3"
)

func (t *tasks) roleList(ctx context.Context) (map[string]orchestrator.Role, error) {
	rows, err := t.db.QueryContext(ctx, "SELECT id,name,harness_id,model,system_prompt,permission_policy,timeout_sec FROM agent_roles ORDER BY id LIMIT 64")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]orchestrator.Role)
	for rows.Next() {
		var v orchestrator.Role
		if err = rows.Scan(&v.ID, &v.Name, &v.Harness, &v.Model, &v.SystemPrompt, &v.Permission, &v.Timeout); err != nil {
			return nil, err
		}
		result[v.ID] = v
	}
	return result, rows.Err()
}

func (t *tasks) rolesAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case "GET":
		roles, err := t.roleList(ctx)
		if err != nil {
			httpx.Error(w, 500, "无法读取角色")
			return
		}
		httpx.JSON(w, 200, roles)
	case "DELETE":
		t.deleteDefinition(w, r, "agent_roles", "role.deleted")
	default:
		var role orchestrator.Role
		if !httpx.Decode(w, r, &role) {
			return
		}
		if role.Validate() != nil || t.adapters[role.Harness] == nil || (r.PathValue("id") != "" && r.PathValue("id") != role.ID) {
			httpx.Error(w, 400, "角色 ID、CLI 或策略无效")
			return
		}
		query := "INSERT INTO agent_roles(id,name,harness_id,model,system_prompt,permission_policy,timeout_sec) VALUES(?,?,?,?,?,?,?)"
		if r.Method == "PUT" {
			query += " ON CONFLICT(id) DO UPDATE SET name=excluded.name,harness_id=excluded.harness_id, model=excluded.model,system_prompt=excluded.system_prompt,permission_policy=excluded.permission_policy,timeout_sec=excluded.timeout_sec,updated_at=unixepoch()"
		}
		err := t.definition(ctx, r, "role.saved", role.ID, query, role.ID, role.Name, role.Harness, role.Model, role.SystemPrompt, role.Permission, role.Timeout)
		if err != nil {
			httpx.Error(w, 409, "无法保存角色")
			return
		}
		httpx.JSON(w, 200, role)
	}
}

type workflowRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	YAML        string `json:"yaml"`
}

func (t *tasks) workflowsAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case "GET":
		rows, err := t.db.QueryContext(ctx, "SELECT id,name,description,dag_yaml FROM workflows ORDER BY updated_at DESC,id LIMIT 64")
		if err != nil {
			httpx.Error(w, 500, "无法读取模板")
			return
		}
		defer rows.Close()
		result := make([]workflowRow, 0)
		for rows.Next() {
			var v workflowRow
			if err = rows.Scan(&v.ID, &v.Name, &v.Description, &v.YAML); err != nil {
				httpx.Error(w, 500, "无法读取模板")
				return
			}
			result = append(result, v)
		}
		if rows.Err() != nil {
			httpx.Error(w, 500, "无法读取模板")
			return
		}
		httpx.JSON(w, 200, result)
	case "DELETE":
		t.deleteDefinition(w, r, "workflows", "workflow.deleted")
	default:
		var v workflowRow
		if !httpx.Decode(w, r, &v) {
			return
		}
		spec, err := orchestrator.Parse(v.YAML)
		if err != nil || (r.PathValue("id") != "" && r.PathValue("id") != spec.ID) {
			httpx.Error(w, 400, "工作流 YAML 或 ID 无效")
			return
		}
		roles, err := t.roleList(ctx)
		if err != nil || !hasRoles(spec, roles) {
			httpx.Error(w, 400, "模板包含未定义角色")
			return
		}
		q := "INSERT INTO workflows(id,name,description,dag_yaml) VALUES(?,?,?,?)"
		if r.Method == "PUT" {
			q += " ON CONFLICT(id) DO UPDATE SET name=excluded.name,description=excluded.description,dag_yaml=excluded.dag_yaml,updated_at=unixepoch()"
		}
		if err = t.definition(ctx, r, "workflow.saved", spec.ID, q, spec.ID, spec.Name, spec.Description, v.YAML); err != nil {
			httpx.Error(w, 409, "无法保存工作流模板")
			return
		}
		httpx.JSON(w, 200, workflowRow{ID: spec.ID, Name: spec.Name, Description: spec.Description, YAML: v.YAML})
	}
}

func hasRoles(w orchestrator.Workflow, roles map[string]orchestrator.Role) bool {
	for _, s := range w.Steps {
		if !s.Gate() && roles[s.Role].ID == "" {
			return false
		}
	}
	return true
}

func (t *tasks) definition(ctx context.Context, r *http.Request, event, target, query string, args ...any) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	n, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if count, err := n.RowsAffected(); err != nil || count != 1 {
		return errors.New("definition not found")
	}
	if err = t.log.InTx(ctx, tx, "owner", event, target, httpx.IP(r), nil); err != nil {
		return err
	}
	return tx.Commit()
}
func (t *tasks) deleteDefinition(w http.ResponseWriter, r *http.Request, table, event string) {
	target := r.PathValue("id")
	if !orchestrator.ValidID(target) {
		httpx.Error(w, 400, "ID 无效")
		return
	}
	if err := t.definition(r.Context(), r, event, target, "DELETE FROM "+table+" WHERE id=?", target); err != nil {
		httpx.Error(w, 409, "记录不可删除")
		return
	}
	w.WriteHeader(204)
}

func (t *tasks) saveWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID, Name string }
	if !httpx.Decode(w, r, &req) {
		return
	}
	task, err := t.record(r.Context(), r.PathValue("id"))
	if err != nil || (task.Status != "READY_TO_DELIVER" && task.Status != "COMPLETED") {
		httpx.Error(w, 409, "只可固化已通过的流程")
		return
	}
	e, err := t.workflowRecord(r.Context(), task.ID)
	if err != nil || !e.State.Planned || e.State.Cursor != len(e.Spec.Steps) {
		httpx.Error(w, 409, "没有可固化的执行轨迹")
		return
	}
	spec := e.Spec
	spec.ID = req.ID
	spec.Name = req.Name
	if err = spec.Validate(); err != nil {
		httpx.Error(w, 400, "模板名称或 ID 无效")
		return
	}
	raw, err := yaml.Marshal(spec)
	if err == nil {
		err = t.definition(r.Context(), r, "workflow.saved_from_task", spec.ID, "INSERT INTO workflows(id,name,description,dag_yaml,source_task_id) VALUES(?,?,?,?,?)", spec.ID, spec.Name, spec.Description, string(raw), task.ID)
	}
	if err != nil {
		httpx.Error(w, 409, "无法固化流程")
		return
	}
	httpx.JSON(w, 201, workflowRow{ID: spec.ID, Name: spec.Name, Description: spec.Description, YAML: string(raw)})
}

type timelineRun struct {
	ID      string        `json:"id"`
	Step    string        `json:"step_id"`
	Role    string        `json:"role_id"`
	Harness string        `json:"harness_id"`
	Status  string        `json:"status"`
	Session string        `json:"cli_session_id,omitempty"`
	Started sql.NullInt64 `json:"-"`
}

func (t *tasks) timeline(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := t.db.QueryContext(ctx, "SELECT id,step_id,role_id,harness_id,status,cli_session_id,started_at FROM task_runs WHERE task_id=? ORDER BY rowid DESC LIMIT 100", r.PathValue("id"))
	if err != nil {
		httpx.Error(w, 500, "无法读取接力时间线")
		return
	}
	defer rows.Close()
	result := make([]timelineRun, 0)
	for rows.Next() {
		var row timelineRun
		if rows.Scan(&row.ID, &row.Step, &row.Role, &row.Harness, &row.Status, &row.Session, &row.Started) != nil {
			httpx.Error(w, 500, "无法读取接力时间线")
			return
		}
		result = append(result, row)
	}
	if rows.Err() != nil {
		httpx.Error(w, 500, "无法读取接力时间线")
		return
	}
	httpx.JSON(w, 200, result)
}
