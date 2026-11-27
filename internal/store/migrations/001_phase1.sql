CREATE TABLE users (
 id INTEGER PRIMARY KEY CHECK (id=1), username TEXT NOT NULL UNIQUE,
 password_hash BLOB NOT NULL, totp_secret_enc BLOB NOT NULL, last_totp_step INTEGER NOT NULL DEFAULT -1,
 created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE TABLE passkeys (
 id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id),
 credential_id BLOB NOT NULL UNIQUE, public_key BLOB NOT NULL, sign_count INTEGER NOT NULL,
 name TEXT NOT NULL, credential_json BLOB NOT NULL, created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE TABLE sessions (
 token_hash BLOB PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id),
 expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_expiry ON sessions(expires_at);
CREATE TABLE audit_logs (
 id INTEGER PRIMARY KEY, actor TEXT NOT NULL, event_type TEXT NOT NULL, target TEXT NOT NULL,
 detail_json TEXT NOT NULL, ip TEXT NOT NULL, created_at INTEGER NOT NULL, mac BLOB NOT NULL
);
CREATE TRIGGER audit_no_update BEFORE UPDATE ON audit_logs BEGIN SELECT RAISE(ABORT,'audit is append-only'); END;
CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit_logs BEGIN SELECT RAISE(ABORT,'audit is append-only'); END;
CREATE TRIGGER audit_no_replace BEFORE INSERT ON audit_logs WHEN EXISTS(SELECT 1 FROM audit_logs WHERE id=NEW.id) BEGIN SELECT RAISE(ABORT,'audit is append-only'); END;
CREATE TABLE settings (name TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE harnesses (id TEXT PRIMARY KEY, encrypted_secrets BLOB NOT NULL);
CREATE TABLE tasks (
 id TEXT PRIMARY KEY, title TEXT NOT NULL, goal TEXT NOT NULL, harness_id TEXT NOT NULL,
 status TEXT NOT NULL, created_at INTEGER NOT NULL DEFAULT (unixepoch()),
 updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE TABLE task_runs (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id), harness_id TEXT NOT NULL,
 cli_session_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, started_at INTEGER, ended_at INTEGER
);
CREATE INDEX task_runs_task ON task_runs(task_id);
CREATE TABLE task_events (
 id INTEGER PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id), run_id TEXT NOT NULL REFERENCES task_runs(id),
 event_json BLOB NOT NULL
);
CREATE INDEX task_events_task ON task_events(task_id,id);
CREATE TABLE notification_channels (
 id TEXT PRIMARY KEY, enabled INTEGER NOT NULL, encrypted_config BLOB NOT NULL, events_json TEXT NOT NULL,
 updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
