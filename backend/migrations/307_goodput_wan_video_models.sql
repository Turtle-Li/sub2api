-- Expand GoodPut Wan video duration constraints and video_studio_price_directory
-- to support all GoodPut 50%-discount Wan models:
--   wan/wan3.0-video, wan/wan3.0-video-prime (2-30s)
--   wan/wan2.7-t2v, wan/wan2.7-i2v, wan/wan2.7-r2v (2-15s)

ALTER TABLE goodput_video_jobs
    DROP CONSTRAINT IF EXISTS goodput_video_jobs_seconds_check,
    DROP CONSTRAINT IF EXISTS goodput_video_jobs_billed_seconds_check,
    ADD CONSTRAINT goodput_video_jobs_seconds_check CHECK (
        (model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime') AND seconds BETWEEN 2 AND 30) OR
        (model IN ('wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 2 AND 15) OR
        (model NOT IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime', 'wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 4 AND 15)
    ),
    ADD CONSTRAINT goodput_video_jobs_billed_seconds_check CHECK (
        billed_seconds BETWEEN (
            CASE WHEN model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime', 'wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v')
                 THEN 2 ELSE 4 END
        ) AND seconds
    );

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        (model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime') AND seconds BETWEEN 2 AND 30) OR
        (model IN ('wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 2 AND 15) OR
        (model NOT IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime', 'wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 4 AND 15)
    );

CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN g.deleted_at IS NULL AND g.status = 'active' AND g.platform = 'openai'
        AND g.subscription_type = 'standard' AND g.allow_image_generation
        AND (g.models_list_config->'models') ?| ARRAY[
            'muse-video','minimax/h3','kling-video-v3',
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
FROM (SELECT id, video_studio_directory_card(g) AS card FROM groups AS g) AS src
WHERE card IS NOT NULL
ON CONFLICT (group_id) DO UPDATE SET card = EXCLUDED.card, revision = DEFAULT
WHERE video_studio_price_directory.card IS DISTINCT FROM EXCLUDED.card;
