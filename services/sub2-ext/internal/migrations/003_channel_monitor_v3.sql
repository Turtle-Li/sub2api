-- Channel monitor V3: an admin-curated status page over the passive V2
-- aggregates of real user requests. Components only map groups to rows on the
-- page; V3 sends no requests and stores no facts of its own.

CREATE TABLE IF NOT EXISTS channel_monitor_v3_categories (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(64) NOT NULL,
    description VARCHAR(500) NOT NULL DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS channel_monitor_v3_components (
    id BIGSERIAL PRIMARY KEY,
    category_id BIGINT REFERENCES channel_monitor_v3_categories(id) ON DELETE SET NULL,
    name VARCHAR(100) NOT NULL,
    description VARCHAR(500) NOT NULL DEFAULT '',
    group_id BIGINT NOT NULL,
    -- Empty means every model requested in the group.
    model VARCHAR(100) NOT NULL DEFAULT '',
    -- 0 inherits channel_monitor_v3_config.degraded_ttft_ms.
    degraded_ttft_ms INTEGER NOT NULL DEFAULT 0
        CHECK (degraded_ttft_ms = 0 OR degraded_ttft_ms BETWEEN 1000 AND 120000),
    show_multiplier BOOLEAN NOT NULL DEFAULT TRUE,
    visibility VARCHAR(16) NOT NULL DEFAULT 'group' CHECK (visibility IN ('group', 'public')),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_channel_monitor_v3_components_order
    ON channel_monitor_v3_components (category_id, sort_order, id);

CREATE TABLE IF NOT EXISTS channel_monitor_v3_config (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    version INTEGER NOT NULL DEFAULT 1,
    interval_minutes INTEGER NOT NULL DEFAULT 5 CHECK (interval_minutes IN (1, 2, 3, 5, 10, 15, 30, 60)),
    cells INTEGER NOT NULL DEFAULT 90 CHECK (cells BETWEEN 30 AND 120),
    availability_range VARCHAR(8) NOT NULL DEFAULT '7d' CHECK (availability_range IN ('24h', '7d', '30d')),
    down_error_rate NUMERIC(5, 4) NOT NULL DEFAULT 0.2 CHECK (down_error_rate > 0 AND down_error_rate <= 1),
    degraded_error_rate NUMERIC(5, 4) NOT NULL DEFAULT 0.05 CHECK (degraded_error_rate > 0 AND degraded_error_rate <= 1),
    degraded_ttft_ms INTEGER NOT NULL DEFAULT 10000 CHECK (degraded_ttft_ms BETWEEN 1000 AND 120000),
    min_requests INTEGER NOT NULL DEFAULT 1 CHECK (min_requests BETWEEN 1 AND 1000),
    -- Errors a user caused do not count against a channel (same defaults as V2).
    ignored_error_categories TEXT[] NOT NULL DEFAULT ARRAY[
        'authentication', 'client_cancelled', 'content_policy', 'context_limit',
        'group_access', 'model_unsupported', 'not_found', 'quota_or_balance'
    ]::TEXT[],
    featured_component_id BIGINT REFERENCES channel_monitor_v3_components(id) ON DELETE SET NULL,
    footer_note VARCHAR(500) NOT NULL DEFAULT '',
    updated_by BIGINT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO channel_monitor_v3_config (id) VALUES (1)
ON CONFLICT (id) DO NOTHING;

COMMENT ON TABLE channel_monitor_v3_components IS
    'V3 status-page rows; health comes from channel_monitor_v2_* passive facts of the group.';

ALTER TABLE channel_monitor_v3_config ADD COLUMN IF NOT EXISTS public_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE channel_monitor_v3_config
    ADD COLUMN IF NOT EXISTS group_probe JSONB NOT NULL DEFAULT '{"enabled":false,"groups":[]}';

-- Core-owned facts, desensitized probe observations and catalog metadata.
CREATE TABLE ext_monitor_v3_sync_state (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    mode TEXT NOT NULL DEFAULT '',
    v3_active BOOLEAN NOT NULL DEFAULT FALSE,
    data_through TIMESTAMPTZ,
    facts_watermark TIMESTAMPTZ,
    facts_cursor TEXT NOT NULL DEFAULT '',
    probe_after_id BIGINT NOT NULL DEFAULT 0,
    group_after_id BIGINT NOT NULL DEFAULT 0,
    group_sweep BIGINT NOT NULL DEFAULT 0,
    initial_sync_complete BOOLEAN NOT NULL DEFAULT FALSE,
    last_synced_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO ext_monitor_v3_sync_state (id) VALUES (1);
CREATE TABLE ext_monitor_v3_v2_metrics (
    group_id BIGINT NOT NULL, model TEXT NOT NULL, slot TIMESTAMPTZ NOT NULL,
    success BIGINT NOT NULL, errors BIGINT NOT NULL, openai_faults BIGINT NOT NULL,
    openai_coverage_missing BOOLEAN NOT NULL, input_tokens BIGINT NOT NULL,
    cache_creation_tokens BIGINT NOT NULL, cache_read_tokens BIGINT NOT NULL,
    PRIMARY KEY (group_id, model, slot)
);
CREATE TABLE ext_monitor_v3_v2_errors (
    group_id BIGINT NOT NULL, model TEXT NOT NULL, slot TIMESTAMPTZ NOT NULL,
    category TEXT NOT NULL, errors BIGINT NOT NULL, PRIMARY KEY (group_id, model, slot, category)
);
CREATE TABLE ext_monitor_v3_v2_latency (
    group_id BIGINT NOT NULL, model TEXT NOT NULL, slot TIMESTAMPTZ NOT NULL,
    upper_bound_ms BIGINT NOT NULL, count BIGINT NOT NULL, PRIMARY KEY (group_id, model, slot, upper_bound_ms)
);
CREATE TABLE ext_monitor_v3_request_cache (
    group_id BIGINT NOT NULL, hour_start TIMESTAMPTZ NOT NULL, requests BIGINT NOT NULL,
    input_tokens BIGINT NOT NULL, cache_creation_tokens BIGINT NOT NULL, cache_read_tokens BIGINT NOT NULL,
    PRIMARY KEY (group_id, hour_start)
);
CREATE TABLE ext_monitor_v3_group_probes (
    id BIGINT PRIMARY KEY, group_id BIGINT NOT NULL, model TEXT NOT NULL, slot TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ NOT NULL, outcome TEXT NOT NULL CHECK (outcome IN ('success','failure','cancelled')),
    latency_ms BIGINT NOT NULL, ttft_ms BIGINT, cache_input_tokens BIGINT, cache_read_tokens BIGINT,
    input_tokens BIGINT NOT NULL, output_tokens BIGINT NOT NULL, attempt_count INTEGER,
    missing_usage_attempts INTEGER NOT NULL, probe_metrics_version INTEGER NOT NULL
);
CREATE TABLE ext_monitor_v3_groups (
    id BIGINT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL, platform TEXT NOT NULL,
    rate_multiplier DOUBLE PRECISION NOT NULL, is_exclusive BOOLEAN NOT NULL, status TEXT NOT NULL,
    i18n JSONB NOT NULL, model_allowlist JSONB NOT NULL, probe_supported BOOLEAN NOT NULL,
    pool_fingerprint TEXT NOT NULL, pool_quota_state TEXT NOT NULL, pool_quota_resets_at TIMESTAMPTZ,
    pool_quota_observed_at TIMESTAMPTZ, updated_at TIMESTAMPTZ NOT NULL
);
-- Durable deduplicated union of IDs from this (possibly partial) metadata sweep.
CREATE TABLE ext_monitor_v3_group_sweep_seen (id BIGINT PRIMARY KEY);
CREATE INDEX ext_monitor_v3_v2_metrics_slot_idx ON ext_monitor_v3_v2_metrics (slot);
CREATE INDEX ext_monitor_v3_v2_errors_slot_idx ON ext_monitor_v3_v2_errors (slot);
CREATE INDEX ext_monitor_v3_v2_latency_slot_idx ON ext_monitor_v3_v2_latency (slot);
CREATE INDEX ext_monitor_v3_probe_group_slot_idx ON ext_monitor_v3_group_probes (group_id, slot);
CREATE INDEX ext_monitor_v3_probe_slot_idx ON ext_monitor_v3_group_probes (slot);
CREATE INDEX ext_monitor_v3_request_cache_hour_idx ON ext_monitor_v3_request_cache (hour_start);
