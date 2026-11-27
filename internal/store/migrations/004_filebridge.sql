ALTER TABLE tasks ADD COLUMN source_device_id TEXT REFERENCES devices(id);
ALTER TABLE tasks ADD COLUMN source_local_path TEXT NOT NULL DEFAULT '';
CREATE TABLE file_transfers (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES tasks(id),
 device_id TEXT NOT NULL REFERENCES devices(id),
 direction TEXT NOT NULL CHECK(direction IN ('UP','DOWN')),
 delivery_mode TEXT NOT NULL DEFAULT '',
 target_path TEXT NOT NULL DEFAULT '',
 manifest_json BLOB NOT NULL,
 chunk_bitmap BLOB,
 status TEXT NOT NULL CHECK(status IN ('UPLOADING','PENDING_DEVICE','COMPLETED','FAILED')),
 error_msg TEXT NOT NULL DEFAULT '',
 created_at INTEGER NOT NULL DEFAULT (unixepoch()),
 updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX transfers_device ON file_transfers(device_id,direction,status,created_at);
CREATE INDEX transfers_task ON file_transfers(task_id,direction,status);
