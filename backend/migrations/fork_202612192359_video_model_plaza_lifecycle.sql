ALTER TABLE video_model_registry_models
  ADD COLUMN IF NOT EXISTS replacement_model text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS delisted_at timestamptz,
  ADD COLUMN IF NOT EXISTS plaza_notice_until timestamptz;

ALTER TABLE cc_video_jobs
  DROP CONSTRAINT IF EXISTS cc_video_jobs_resolution_model_check,
  ADD CONSTRAINT cc_video_jobs_resolution_model_check CHECK(currency='CNY' AND resolution IN ('480p','720p','1080p','4k'));
