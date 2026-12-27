-- Optional per-product buyer allowlist. NULL or empty means open to all buyers.
-- Existing order snapshots and financial records are unchanged.
ALTER TABLE shop_products ADD COLUMN IF NOT EXISTS allowed_user_ids BIGINT[];
