-- Partitioned activity log table for CLI & Studio media operations (observability only, not a billing ledger).
CREATE TABLE IF NOT EXISTS media_activity_logs (
    id             BIGINT GENERATED ALWAYS AS IDENTITY,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at    TIMESTAMPTZ,
    user_id        BIGINT NOT NULL,
    team_id        BIGINT,
    source         SMALLINT NOT NULL,
    operation      SMALLINT NOT NULL,
    grant_id       VARCHAR(43) NOT NULL DEFAULT '',
    operation_id   VARCHAR(64) NOT NULL DEFAULT '',
    resource_id    VARCHAR(128) NOT NULL DEFAULT '',
    model          VARCHAR(64) NOT NULL DEFAULT '',
    status         SMALLINT NOT NULL,
    http_status    SMALLINT NOT NULL DEFAULT 0,
    error_code     VARCHAR(48) NOT NULL DEFAULT '',
    error_detail   VARCHAR(256) NOT NULL DEFAULT '',
    hold_amount    NUMERIC(20,8),
    charged_amount NUMERIC(20,8),
    currency       VARCHAR(8) NOT NULL DEFAULT '',
    refund_state   SMALLINT NOT NULL DEFAULT 0,
    duration_ms    INT NOT NULL DEFAULT 0,
    repeat_count   INT NOT NULL DEFAULT 1,
    PRIMARY KEY (created_at, id)
) PARTITION BY RANGE (created_at);

-- Minimal necessary indexes (automatically inherited per partition):
-- 1. Primary key (created_at, id) covers global admin timeline cursor pagination.
-- 2. Admin troubleshooting hot path: failures / pending_reconcile / review.
CREATE INDEX IF NOT EXISTS idx_media_activity_failures
    ON media_activity_logs (operation, created_at DESC, id DESC)
    WHERE status IN (3, 4, 5);

-- 3. User-scoped activity timeline cursor pagination.
CREATE INDEX IF NOT EXISTS idx_media_activity_user_time
    ON media_activity_logs (user_id, created_at DESC, id DESC);

-- 4. Terminal state update lookup & tiny partial index for periodic open-row reconciliation.
CREATE INDEX IF NOT EXISTS idx_media_activity_op_lookup
    ON media_activity_logs (operation_id, created_at DESC)
    WHERE operation_id <> '';

CREATE INDEX IF NOT EXISTS idx_media_activity_resource_lookup
    ON media_activity_logs (resource_id, operation, created_at DESC)
    WHERE resource_id <> '';

CREATE INDEX IF NOT EXISTS idx_media_activity_open
    ON media_activity_logs (created_at)
    WHERE status IN (1, 4);

-- Default fallback partition ensures writes never fail even if a monthly partition wasn't pre-created yet.
CREATE TABLE IF NOT EXISTS media_activity_logs_default
    PARTITION OF media_activity_logs DEFAULT;

-- Pre-create current month and next 4 monthly partitions (UTC).
DO $$
DECLARE
    m INT;
    part_start TIMESTAMPTZ;
    part_end   TIMESTAMPTZ;
    part_name  TEXT;
BEGIN
    FOR m IN 0..4 LOOP
        part_start := date_trunc('month', NOW() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' + make_interval(months => m);
        part_end   := part_start + INTERVAL '1 month';
        part_name  := 'media_activity_logs_' || to_char(part_start AT TIME ZONE 'UTC', 'YYYYMM');
        IF to_regclass(part_name) IS NULL THEN
            EXECUTE format(
                'CREATE TABLE IF NOT EXISTS %I PARTITION OF media_activity_logs FOR VALUES FROM (%L) TO (%L)',
                part_name, part_start, part_end
            );
        END IF;
    END LOOP;
END $$;

-- Compact hourly rollup table for fast admin stats across 7d/30d ranges without scanning raw partitions.
CREATE TABLE IF NOT EXISTS media_activity_hourly (
    bucket_hour      TIMESTAMPTZ NOT NULL,
    source           SMALLINT NOT NULL,
    operation        SMALLINT NOT NULL,
    status           SMALLINT NOT NULL,
    error_code       VARCHAR(48) NOT NULL DEFAULT '',
    request_count    BIGINT NOT NULL DEFAULT 0,
    repeat_sum       BIGINT NOT NULL DEFAULT 0,
    charged_sum      NUMERIC(20,8) NOT NULL DEFAULT 0,
    duration_ms_sum  BIGINT NOT NULL DEFAULT 0,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (bucket_hour, source, operation, status, error_code)
);

CREATE INDEX IF NOT EXISTS idx_media_activity_hourly_hour
    ON media_activity_hourly (bucket_hour DESC);
