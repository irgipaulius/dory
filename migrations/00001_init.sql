-- +goose Up
CREATE TABLE settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE tokens (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    prefix TEXT NOT NULL,
    secret_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    expires_at TEXT,
    enabled INTEGER NOT NULL DEFAULT 1,
    req_per_min INTEGER NOT NULL DEFAULT 0,
    daily_char_quota INTEGER NOT NULL DEFAULT 0,
    monthly_char_quota INTEGER NOT NULL DEFAULT 0,
    allowed_targets TEXT NOT NULL DEFAULT '',
    allowed_origins TEXT NOT NULL DEFAULT '',
    last_used_at TEXT,
    last_used_country TEXT NOT NULL DEFAULT ''
);

CREATE TABLE cache (
    key TEXT PRIMARY KEY,
    translation TEXT NOT NULL,
    source TEXT NOT NULL,
    target TEXT NOT NULL,
    model_version TEXT NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX idx_cache_expires ON cache(expires_at);

CREATE TABLE request_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ts TEXT NOT NULL,
    token_id TEXT NOT NULL DEFAULT '',
    token_prefix TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    country TEXT NOT NULL DEFAULT '',
    client_hash TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT '',
    target TEXT NOT NULL DEFAULT '',
    chars INTEGER NOT NULL DEFAULT 0,
    cache_hit INTEGER NOT NULL DEFAULT 0,
    status INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    text_in TEXT,
    text_out TEXT,
    text_expires_at TEXT
);
CREATE INDEX idx_log_ts ON request_log(ts);
CREATE INDEX idx_log_token_ts ON request_log(token_id, ts);
CREATE INDEX idx_log_client_ts ON request_log(client_hash, ts);

CREATE TABLE access_requests (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    contact TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending',
    created_at TEXT NOT NULL,
    decided_at TEXT,
    token_id TEXT,
    reveal_nonce TEXT,
    reveal_box TEXT,
    reveal_used INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE login_lockout (
    ip TEXT PRIMARY KEY,
    fails INTEGER NOT NULL DEFAULT 0,
    locked_until TEXT
);

-- +goose Down
DROP TABLE IF EXISTS login_lockout;
DROP TABLE IF EXISTS access_requests;
DROP TABLE IF EXISTS request_log;
DROP TABLE IF EXISTS cache;
DROP TABLE IF EXISTS tokens;
DROP TABLE IF EXISTS settings;
