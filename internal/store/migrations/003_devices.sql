CREATE TABLE devices (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, os TEXT NOT NULL DEFAULT 'windows',
 ed25519_pub_key BLOB NOT NULL UNIQUE CHECK(length(ed25519_pub_key)=32),
 last_seen_at INTEGER NOT NULL DEFAULT (unixepoch()), revoked_at INTEGER,
 created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE TABLE device_pairing_tokens (
 token_hash BLOB PRIMARY KEY CHECK(length(token_hash)=32), expires_at INTEGER NOT NULL
);
CREATE INDEX device_pairing_expiry ON device_pairing_tokens(expires_at);
