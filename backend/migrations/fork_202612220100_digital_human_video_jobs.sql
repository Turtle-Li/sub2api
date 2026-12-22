-- Digital human video studio lane: durable wallet reservation ledger, 5-60s duration check,
-- and price directory card projection for the three digital human models.

CREATE TABLE IF NOT EXISTS digital_human_video_jobs (
    id UUID PRIMARY KEY,
    public_id TEXT UNIQUE NOT NULL CHECK (public_id ~ '^dhv_[0-9a-f]{32}$'),
    native_id TEXT,
    user_id BIGINT NOT NULL,
    billing_user_id BIGINT,
    team_id BIGINT,
    api_key_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    account_id BIGINT NOT NULL DEFAULT 0,
    model TEXT NOT NULL CHECK (model IN ('dh-latentsync-lite', 'dh-infinitetalk-fast', 'dh-infinitetalk-pro')),
    tier TEXT NOT NULL CHECK (tier IN ('a1_latentsync', 'b1_infinitetalk_fast', 'b1_infinitetalk_v2v')),
    seconds INT NOT NULL CHECK (seconds BETWEEN 5 AND 60),
    resolution TEXT NOT NULL DEFAULT '480p' CHECK (resolution IN ('480p', '720p', '1080p')),
    size TEXT NOT NULL DEFAULT '480x480',
    crop_mode TEXT NOT NULL DEFAULT '',
    input_kind TEXT NOT NULL DEFAULT 'plate_video' CHECK (input_kind IN ('plate_video', 'portrait_image')),
    hold_amount NUMERIC(20,8) NOT NULL CHECK (hold_amount > 0),
    reference_amount NUMERIC(20,8) NOT NULL CHECK (reference_amount > 0),
    rate_multiplier NUMERIC(20,8) NOT NULL,
    currency TEXT NOT NULL,
    account_rate NUMERIC(20,8) NOT NULL DEFAULT 1,
    account_quota_cost NUMERIC(20,8) NOT NULL DEFAULT 0,
    account_quota_daily BOOL NOT NULL DEFAULT FALSE,
    account_quota_weekly BOOL NOT NULL DEFAULT FALSE,
    account_request_count INT NOT NULL DEFAULT 0,
    state TEXT NOT NULL DEFAULT 'submitting' CHECK (state IN ('submitting', 'pending', 'completed', 'failed', 'review')),
    provider TEXT NOT NULL DEFAULT '',
    billed_sec DOUBLE PRECISION NOT NULL DEFAULT 0,
    estimated_cost_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
    failure_code TEXT NOT NULL DEFAULT '',
    failure_message TEXT NOT NULL DEFAULT '',
    review_reason TEXT NOT NULL DEFAULT '',
    media_object_key TEXT NOT NULL DEFAULT '',
    entry_group_id BIGINT,
    studio_request_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    next_poll_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS digital_human_video_studio_request_idx
    ON digital_human_video_jobs(user_id, studio_request_id)
    WHERE studio_request_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS digital_human_video_user_active_idx
    ON digital_human_video_jobs(user_id, group_id, api_key_id)
    WHERE state IN ('submitting', 'pending', 'review');
CREATE INDEX IF NOT EXISTS digital_human_video_key_active_idx
    ON digital_human_video_jobs(api_key_id)
    WHERE api_key_id > 0 AND state IN ('submitting', 'pending', 'review');

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        (model IN ('dh-latentsync-lite', 'dh-infinitetalk-fast', 'dh-infinitetalk-pro') AND seconds BETWEEN 5 AND 60) OR
        (model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime') AND seconds BETWEEN 2 AND 30) OR
        (model IN ('wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 2 AND 15) OR
        (model IN ('seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash') AND seconds BETWEEN 5 AND 30) OR
        (model IN ('seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini') AND seconds BETWEEN 4 AND 15) OR
        (model IN ('kling-4.5', 'kling-4.5-ref') AND seconds BETWEEN 4 AND 45) OR
        (model = 'muse-video' AND seconds BETWEEN 4 AND 30) OR
        (model NOT IN (
            'dh-latentsync-lite', 'dh-infinitetalk-fast', 'dh-infinitetalk-pro',
            'seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash',
            'seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini',
            'kling-4.5', 'kling-4.5-ref',
            'muse-video',
            'wan/wan3.0-video', 'wan/wan3.0-video-prime',
            'wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v'
        ) AND seconds BETWEEN 4 AND 15)
    );

CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN g.deleted_at IS NULL AND g.status = 'active' AND g.platform = 'openai'
        AND g.subscription_type = 'standard' AND g.allow_image_generation
        AND (g.models_list_config->'models') ?| ARRAY[
            'seedance-2.5','seedance-2.5-portrait','seedance-2.5-flash',
            'seedance-2.0','seedance-2.0-fast','seedance-2.0-mini',
            'kling-4.5','kling-4.5-ref',
            'muse-video','minimax/h3','kling-video-v3',
            'wan/wan3.0-video','wan/wan3.0-video-prime',
            'wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v',
            'dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro'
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
      WHERE (g.models_list_config->'models') ?| ARRAY['dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro']) AS src
WHERE card IS NOT NULL
ON CONFLICT (group_id) DO UPDATE SET card = EXCLUDED.card, revision = DEFAULT
WHERE video_studio_price_directory.card IS DISTINCT FROM EXCLUDED.card;
