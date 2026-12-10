CREATE TABLE IF NOT EXISTS cli_idempotency_keys (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    grant_id VARCHAR(43) NOT NULL REFERENCES cli_oauth_grants(id) ON DELETE CASCADE,
    operation VARCHAR(48) NOT NULL,
    key_hash VARCHAR(64) NOT NULL,
    request_hash VARCHAR(64) NOT NULL,
    status VARCHAR(24) NOT NULL CHECK (status IN ('in_progress','completed','failed','pending_reconcile')),
    resource_id VARCHAR(128) NOT NULL DEFAULT '',
    response_status INT NOT NULL DEFAULT 0,
    response_body JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL DEFAULT (NOW() + INTERVAL '24 hours'),
    PRIMARY KEY (user_id, grant_id, operation, key_hash)
);
CREATE INDEX IF NOT EXISTS idx_cli_idempotency_expiry ON cli_idempotency_keys(expires_at);
