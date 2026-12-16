CREATE TABLE IF NOT EXISTS cli_oauth_device_authorizations (
    device_code_hash VARCHAR(64) PRIMARY KEY,
    user_code_hash VARCHAR(64) NOT NULL UNIQUE,
    client_id VARCHAR(64) NOT NULL,
    resource TEXT NOT NULL,
    device_name VARCHAR(120) NOT NULL DEFAULT '',
    requested_scopes TEXT[] NOT NULL,
    grant_id VARCHAR(43) UNIQUE REFERENCES cli_oauth_grants(id) ON DELETE CASCADE,
    status VARCHAR(16) NOT NULL CHECK (status IN ('pending', 'approved', 'denied', 'consumed')),
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    decided_at TIMESTAMPTZ,
    consumed_at TIMESTAMPTZ,
    poll_interval INTEGER NOT NULL CHECK (poll_interval > 0),
    next_poll_at TIMESTAMPTZ NOT NULL,
    CHECK (
        (status = 'pending' AND grant_id IS NULL AND decided_at IS NULL AND consumed_at IS NULL) OR
        (status = 'denied' AND grant_id IS NULL AND decided_at IS NOT NULL AND consumed_at IS NULL) OR
        (status = 'approved' AND grant_id IS NOT NULL AND decided_at IS NOT NULL AND consumed_at IS NULL) OR
        (status = 'consumed' AND grant_id IS NOT NULL AND decided_at IS NOT NULL AND consumed_at IS NOT NULL)
    )
);
CREATE INDEX IF NOT EXISTS idx_cli_oauth_device_expires ON cli_oauth_device_authorizations(expires_at);
