-- Grant expiry cascades by grant_id alone, outside the user-led primary key.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_cli_idempotency_grant
    ON cli_idempotency_keys (grant_id);
