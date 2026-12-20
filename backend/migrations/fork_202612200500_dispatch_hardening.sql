-- Preserve the original key and response format for rolling upgrades. Proofs
-- are internal to the site; never return the verification payload to clients.
ALTER TABLE dispatch_idempotency
 ADD COLUMN IF NOT EXISTS site_instance_id text,
 ADD COLUMN IF NOT EXISTS verification jsonb,
 ADD COLUMN IF NOT EXISTS updated_at timestamptz;
UPDATE dispatch_idempotency SET site_instance_id=(SELECT value FROM settings WHERE key='dispatch_site_instance_id')
 WHERE site_instance_id IS NULL AND idempotency_key LIKE 'write:%';
CREATE INDEX IF NOT EXISTS dispatch_publication_result ON dispatch_idempotency
 (site_instance_id, (response_json->>'new_registry_revision_id')) WHERE domain LIKE 'video.cc:%';
