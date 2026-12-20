-- Team cloud storage quota base limit (aligned with team concurrency & custom voice limits).
-- Effective team storage quota = 0 if storage_quota_mb = 0 (disabled),
-- otherwise GREATEST(teams.storage_quota_mb, team_principal_membership_tier.media_storage_quota_mb).
-- Default base is 1024 MB (1 GB) and automatically scales up with team cumulative recharge tier.

ALTER TABLE teams
    ADD COLUMN IF NOT EXISTS storage_quota_mb INT NOT NULL DEFAULT 1024
    CHECK (storage_quota_mb BETWEEN 0 AND 1048576);
