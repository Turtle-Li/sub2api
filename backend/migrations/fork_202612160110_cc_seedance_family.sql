-- Expand CC Seedance family constraints and directory projection to cover
-- seedance-2.5, seedance-2.5-portrait, seedance-2.5-flash (5-30s) and
-- seedance-2.0, seedance-2.0-fast, seedance-2.0-mini (4-15s), while keeping
-- single-model HiAPI seedance-2.0-mini exclusive groups isolated.

DO $$
DECLARE
    con_name TEXT;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'cc_video_jobs'::regclass
          AND c.contype = 'c'
          AND (
              c.conname IN ('cc_video_jobs_seconds_check', 'cc_video_jobs_model_check', 'cc_video_jobs_resolution_model_check')
              OR pg_get_constraintdef(c.oid) LIKE '%seedance-2.5-portrait%'
              OR pg_get_constraintdef(c.oid) LIKE '%seconds >= 5%'
          )
    LOOP
        EXECUTE format('ALTER TABLE cc_video_jobs DROP CONSTRAINT %I', con_name);
    END LOOP;
END $$;

ALTER TABLE cc_video_jobs
    ADD CONSTRAINT cc_video_jobs_model_check CHECK (
        currency = 'CNY' AND model IN (
            'seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash',
            'seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini'
        )
    ),
    ADD CONSTRAINT cc_video_jobs_seconds_check CHECK (
        (model IN ('seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash') AND seconds BETWEEN 5 AND 30) OR
        (model IN ('seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini') AND seconds BETWEEN 4 AND 15)
    ),
    ADD CONSTRAINT cc_video_jobs_resolution_model_check CHECK (
        (model = 'seedance-2.5' AND resolution IN ('480p', '720p', '1080p')) OR
        (model IN ('seedance-2.5-portrait', 'seedance-2.5-flash', 'seedance-2.0-mini') AND resolution IN ('480p', '720p')) OR
        (model IN ('seedance-2.0', 'seedance-2.0-fast') AND resolution = '720p')
    );

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        (model IN ('wan/wan3.0-video', 'wan/wan3.0-video-prime') AND seconds BETWEEN 2 AND 30) OR
        (model IN ('wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v') AND seconds BETWEEN 2 AND 15) OR
        (model IN ('seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash') AND seconds BETWEEN 5 AND 30) OR
        (model IN ('seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini') AND seconds BETWEEN 4 AND 15) OR
        (model NOT IN (
            'seedance-2.5', 'seedance-2.5-portrait', 'seedance-2.5-flash',
            'seedance-2.0', 'seedance-2.0-fast', 'seedance-2.0-mini',
            'wan/wan3.0-video', 'wan/wan3.0-video-prime',
            'wan/wan2.7-t2v', 'wan/wan2.7-i2v', 'wan/wan2.7-r2v'
        ) AND seconds BETWEEN 4 AND 15)
    );

CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN g.deleted_at IS NULL AND g.status = 'active' AND g.platform = 'openai'
        AND g.subscription_type = 'standard' AND g.allow_image_generation
        AND NOT (
            COALESCE((g.models_list_config->>'enabled')::boolean, false)
            AND g.models_list_config->'models' = '["seedance-2.0-mini"]'::jsonb
        )
        AND (g.models_list_config->'models') ?| ARRAY[
            'seedance-2.5','seedance-2.5-portrait','seedance-2.5-flash',
            'seedance-2.0','seedance-2.0-fast','seedance-2.0-mini',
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
FROM (SELECT id, video_studio_directory_card(g) AS card FROM groups AS g
      WHERE (g.models_list_config->'models') ?| ARRAY[
          'seedance-2.5','seedance-2.5-portrait','seedance-2.5-flash',
          'seedance-2.0','seedance-2.0-fast','seedance-2.0-mini'
      ]) AS src
WHERE card IS NOT NULL
ON CONFLICT (group_id) DO UPDATE SET card = EXCLUDED.card, revision = DEFAULT
WHERE video_studio_price_directory.card IS DISTINCT FROM EXCLUDED.card;
