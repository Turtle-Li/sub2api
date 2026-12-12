-- Independent CC reservation ledger. No pricing, accounts or grants are provisioned here.
CREATE TABLE IF NOT EXISTS cc_video_jobs (
    id UUID PRIMARY KEY,
    public_id TEXT UNIQUE,
    native_id TEXT,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    account_id BIGINT NOT NULL,
    model TEXT NOT NULL,
    seconds INT NOT NULL CHECK (seconds BETWEEN 5 AND 30),
    hold_amount NUMERIC(20,8) NOT NULL CHECK (hold_amount > 0),
    reference_amount NUMERIC(20,8) NOT NULL CHECK (reference_amount > 0),
    rate_multiplier NUMERIC(20,8) NOT NULL,
    currency TEXT NOT NULL,
    account_rate NUMERIC(20,8) NOT NULL,
    account_quota_cost NUMERIC(20,8) NOT NULL,
    account_quota_daily BOOL NOT NULL,
    account_quota_weekly BOOL NOT NULL,
    account_request_count INT NOT NULL,
    state TEXT NOT NULL DEFAULT 'submitting' CHECK (state IN ('submitting', 'pending', 'completed', 'failed', 'review')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    next_poll_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    entry_group_id BIGINT,
    studio_request_id UUID,
    upstream_model TEXT NOT NULL,
    billing_unit TEXT NOT NULL CHECK (billing_unit IN ('second','request')),
    billing_quantity INTEGER NOT NULL CHECK (billing_quantity = CASE billing_unit WHEN 'request' THEN 1 ELSE seconds END),
    unit_price NUMERIC(20,8) NOT NULL CHECK (unit_price>0),
    quote_id TEXT NOT NULL CHECK (quote_id ~ '^[0-9a-f]{64}$'),
    route_revision TEXT NOT NULL,
    price_revision TEXT NOT NULL,
    resolution TEXT NOT NULL CHECK (resolution IN ('480p','720p','1080p')),
    aspect_ratio TEXT NOT NULL CHECK (aspect_ratio IN ('16:9','9:16','1:1','4:3','3:4','21:9')),
    material_class TEXT NOT NULL CHECK (material_class IN ('nv','av')),
    origin TEXT NOT NULL CHECK (origin='https://api.meaicc.com'),
    review_reason TEXT NOT NULL DEFAULT '',
    input_count INTEGER NOT NULL DEFAULT 0 CHECK (input_count BETWEEN 0 AND 10),
    archived_at TIMESTAMPTZ,
    delivery_type TEXT,
    -- Only text-only installations without COS need this short-lived fallback.
    delivery_bytes BYTEA CHECK (octet_length(delivery_bytes)<=100000000),
    cleanup_at TIMESTAMPTZ,
    CHECK (currency='CNY' AND model IN ('seedance-2.5','seedance-2.5-portrait')),
    CHECK (model <> 'seedance-2.5-portrait' OR resolution <> '1080p'),
    CHECK (public_id IS NOT NULL AND public_id ~ '^ccv_[0-9a-f]{32}$'),
    CHECK (state NOT IN ('pending','completed') OR native_id IS NOT NULL)
);
CREATE UNIQUE INDEX cc_video_native_idx ON cc_video_jobs(account_id,native_id) WHERE native_id IS NOT NULL;
CREATE UNIQUE INDEX cc_video_studio_request_idx ON cc_video_jobs(user_id,studio_request_id) WHERE studio_request_id IS NOT NULL;
CREATE UNIQUE INDEX cc_video_key_pending_idx ON cc_video_jobs(api_key_id) WHERE api_key_id>0 AND state IN ('submitting','pending','review');
CREATE INDEX cc_video_due_idx ON cc_video_jobs(next_poll_at,id) WHERE state IN ('submitting','pending') OR (state='completed' AND archived_at IS NULL);
CREATE INDEX cc_video_cleanup_idx ON cc_video_jobs(cleanup_at) WHERE cleanup_at IS NOT NULL;

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        (model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime') AND seconds BETWEEN 2 AND 30) OR
        (model IN ('wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 2 AND 15) OR
        (model IN ('seedance-2.5','seedance-2.5-portrait') AND seconds BETWEEN 5 AND 30) OR
        (model NOT IN ('seedance-2.5','seedance-2.5-portrait','wan/wan3.0-video', 'wan/wan3.0-video-prime', 'wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 4 AND 15)
    );

CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN g.deleted_at IS NULL AND g.status = 'active' AND g.platform = 'openai'
        AND g.subscription_type = 'standard' AND g.allow_image_generation
        AND (g.models_list_config->'models') ?| ARRAY[
            'seedance-2.5','seedance-2.5-portrait','muse-video','minimax/h3','kling-video-v3',
            'wan/wan3.0-video','wan/wan3.0-video-prime',
            'wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v'
        ]
    THEN jsonb_build_object(
        'id',g.id,'sort_order',g.sort_order,'is_exclusive',g.is_exclusive,
        'status',g.status,'platform',g.platform,'subscription_type',g.subscription_type,
        'allow_image_generation',g.allow_image_generation,'model_allowlist',g.models_list_config,
        'rate_multiplier',g.rate_multiplier,'video_rate_independent',g.video_rate_independent,
        'video_rate_multiplier',g.video_rate_multiplier,'video_price_480p',g.video_price_480p,
        'video_price_720p',g.video_price_720p,'video_price_1080p',g.video_price_1080p,
        'video_model_prices',g.video_model_prices,'model_pricing',g.model_pricing,
        'long_context_pricing_enabled',g.long_context_pricing_enabled)
    END
$$;

INSERT INTO video_studio_price_directory(group_id, card)
SELECT id, card
FROM (SELECT id, video_studio_directory_card(g) AS card FROM groups AS g
      WHERE (g.models_list_config->'models') ?| ARRAY['seedance-2.5','seedance-2.5-portrait']) AS src
WHERE card IS NOT NULL
ON CONFLICT (group_id) DO UPDATE SET card = EXCLUDED.card, revision = DEFAULT
WHERE video_studio_price_directory.card IS DISTINCT FROM EXCLUDED.card;
