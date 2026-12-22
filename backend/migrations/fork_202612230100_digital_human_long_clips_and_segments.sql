-- Forward only: never mutate the historical 60-second ledger migration.
ALTER TABLE digital_human_video_jobs
    DROP CONSTRAINT IF EXISTS digital_human_video_jobs_seconds_check,
    ADD CONSTRAINT digital_human_video_jobs_seconds_check CHECK (seconds BETWEEN 5 AND 180),
    ADD COLUMN IF NOT EXISTS is_segmented BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS stitched_stage_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS master_duration_ms INTEGER NOT NULL DEFAULT 0;

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        CASE WHEN model IN ('dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro')
             THEN seconds BETWEEN 1 AND 180 ELSE seconds BETWEEN 1 AND 120 END
    );

CREATE TABLE IF NOT EXISTS digital_human_video_segments (
    parent_job_id UUID NOT NULL REFERENCES digital_human_video_jobs(id),
    seg_index INTEGER NOT NULL CHECK (seg_index >= 0),
    start_ms INTEGER NOT NULL CHECK (start_ms >= 0),
    end_ms INTEGER NOT NULL CHECK (end_ms > start_ms),
    state TEXT NOT NULL DEFAULT 'planned' CHECK (state IN ('planned','submitted','review','failed','generated','staged')),
    provider TEXT NOT NULL DEFAULT '',
    native_id TEXT NOT NULL DEFAULT '',
    staged_output_key TEXT NOT NULL DEFAULT '',
    billed_sec DOUBLE PRECISION NOT NULL DEFAULT 0,
    estimated_cost_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
    failure_code TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (parent_job_id, seg_index)
);
CREATE INDEX IF NOT EXISTS digital_human_video_due_idx
    ON digital_human_video_jobs (state, next_poll_at, updated_at)
    WHERE state IN ('review','pending','submitting');
