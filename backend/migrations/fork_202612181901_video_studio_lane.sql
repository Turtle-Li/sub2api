-- Preserve the channel before an upstream receipt exists. Old writers omit it;
-- readers still recognize prior CC jobs by the joined ledger or public receipt.
ALTER TABLE video_studio_jobs ADD COLUMN IF NOT EXISTS lane TEXT NOT NULL DEFAULT '';
