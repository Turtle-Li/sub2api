ALTER TABLE cli_oauth_credentials
    ADD COLUMN IF NOT EXISTS refresh_attempt_hash VARCHAR(64),
    ADD COLUMN IF NOT EXISTS recovery_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS parent_refresh_hash VARCHAR(64);

CREATE INDEX IF NOT EXISTS idx_cli_oauth_credentials_parent
    ON cli_oauth_credentials(grant_id, parent_refresh_hash)
    WHERE parent_refresh_hash IS NOT NULL;
