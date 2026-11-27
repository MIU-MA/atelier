CREATE TABLE agent_roles (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, harness_id TEXT NOT NULL, model TEXT NOT NULL DEFAULT '',
 system_prompt TEXT NOT NULL DEFAULT '', permission_policy TEXT NOT NULL, timeout_sec INTEGER NOT NULL,
 updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE TABLE workflows (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL, dag_yaml TEXT NOT NULL,
 source_task_id TEXT REFERENCES tasks(id), created_at INTEGER NOT NULL DEFAULT (unixepoch()),
 updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
ALTER TABLE tasks ADD COLUMN mode TEXT NOT NULL DEFAULT 'single';
ALTER TABLE tasks ADD COLUMN workflow_id TEXT REFERENCES workflows(id) ON DELETE SET NULL;
ALTER TABLE task_runs ADD COLUMN step_id TEXT NOT NULL DEFAULT '';
ALTER TABLE task_runs ADD COLUMN role_id TEXT NOT NULL DEFAULT '';
ALTER TABLE approvals ADD COLUMN kind TEXT NOT NULL DEFAULT 'CLI';
CREATE TABLE workflow_executions (
 task_id TEXT PRIMARY KEY REFERENCES tasks(id), snapshot_json BLOB NOT NULL, state_json BLOB NOT NULL
);
INSERT INTO agent_roles(id,name,harness_id,permission_policy,timeout_sec) VALUES
 ('architect','架构规划','gemini','workspace_write',600),
 ('coder','代码实现','codex','workspace_write',1200),
 ('reviewer','异构审查','dsh','workspace_write',600);
INSERT INTO workflows(id,name,description,dag_yaml) VALUES (
 'hetero-dev-loop','异构研发接力','Gemini 规划 → Codex 实现 → DeepSeek 审查 → 人工确认',
 'id: hetero-dev-loop
name: 异构研发接力
description: Gemini 规划 → Codex 实现 → DeepSeek 审查 → 人工确认
max_total_turns: 8
steps:
  - id: plan
    role: architect
    prompt_template: "阅读工作区和 input，规划目标 {{.TaskGoal}}，写入 .atelier/plan.md。"
    outputs: [".atelier/plan.md"]
  - id: implement
    role: coder
    prompt_template: "按计划完成需求 {{.TaskGoal}}，将变更说明写入 .atelier/implementation.md。审查反馈：{{.Feedback}}"
    inputs: [".atelier/plan.md"]
    outputs: [".atelier/implementation.md"]
  - id: review
    role: reviewer
    prompt_template: "审查实现和计划，把 passed 布尔值与 issues 字符串数组写入 .atelier/review.json。"
    inputs: [".atelier/plan.md", ".atelier/implementation.md"]
    outputs: [".atelier/review.json"]
    on_reject:
      goto: implement
      max_retries: 2
  - id: deliver_gate
    type: human_approval
    message: "请审阅变更与交接产物，确认是否进入交付。"
');
