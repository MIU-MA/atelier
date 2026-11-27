CREATE TABLE approvals (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id), run_id TEXT NOT NULL REFERENCES task_runs(id),
 summary TEXT NOT NULL, status TEXT NOT NULL, created_at INTEGER NOT NULL DEFAULT (unixepoch()), decided_at INTEGER
);
CREATE INDEX approvals_task ON approvals(task_id, status);
