-- The bearer is an opaque delegated credential, never a panel session. Only
-- its digest is persisted. A distinct existing-format billing identity for
-- each channel keeps async ownership, prices and settlement unchanged.
CREATE TABLE IF NOT EXISTS studio_agent_keys (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('image','video')),
    token_hash TEXT NOT NULL UNIQUE CHECK (length(token_hash)=64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS studio_agent_keys_active_kind ON studio_agent_keys(user_id,kind) WHERE revoked_at IS NULL;
CREATE TABLE IF NOT EXISTS studio_agent_key_routes (
    agent_key_id BIGINT NOT NULL REFERENCES studio_agent_keys(id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    api_key_id BIGINT NOT NULL UNIQUE REFERENCES api_keys(id) ON DELETE CASCADE,
    PRIMARY KEY(agent_key_id,group_id)
);
