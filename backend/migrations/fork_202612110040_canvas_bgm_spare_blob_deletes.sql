-- Persist expired object keys in the same transaction that removes inventory.
-- Failed or interrupted object deletions can be retried without re-exposing stock.
CREATE TABLE IF NOT EXISTS canvas_bgm_spare_blob_deletes (
    id UUID PRIMARY KEY,
    storage_key TEXT NOT NULL UNIQUE,
    queued_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_canvas_bgm_spare_expiry
    ON canvas_bgm_spare_pool (created_at, id) WHERE status = 'available';
