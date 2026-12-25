-- Forward only: keep legacy groups, pricing and existing job constraints intact.
ALTER TABLE digital_human_video_jobs
    DROP CONSTRAINT IF EXISTS digital_human_video_jobs_model_check,
    ADD CONSTRAINT digital_human_video_jobs_model_check CHECK (model IN ('dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria')),
    DROP CONSTRAINT IF EXISTS digital_human_video_jobs_tier_check,
    ADD CONSTRAINT digital_human_video_jobs_tier_check CHECK (tier IN ('a1_latentsync','b1_infinitetalk_fast','b1_infinitetalk_v2v','c1_vidu_s3','d1_heygen_avatar6'));

ALTER TABLE video_studio_jobs
    DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
    ADD CONSTRAINT video_studio_jobs_seconds_check CHECK (
        CASE WHEN model IN ('dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria')
             THEN seconds BETWEEN 1 AND 180 ELSE seconds BETWEEN 1 AND 120 END
    );

CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN g.deleted_at IS NULL AND g.status = 'active' AND g.platform = 'openai'
        AND g.subscription_type = 'standard' AND g.allow_image_generation
        AND NOT (
            COALESCE((g.models_list_config->>'enabled')::boolean, false)
            AND g.models_list_config->'models' = '["seedance-2.0-mini"]'::jsonb
        )
        AND ((g.models_list_config->'models') ?| ARRAY[
            'muse-video','minimax/h3','minimax/h3-fast','kling-video-v3','wan/wan3.0-video','wan/wan3.0-video-prime',
            'wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v',
            'dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria']
          OR EXISTS (SELECT 1 FROM video_model_registry_models m WHERE (g.models_list_config->'models') ? m.model_id)
          OR EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(g.models_list_config->'models')='array' THEN g.models_list_config->'models' ELSE '[]' END) x(id)
                     WHERE lower(btrim(x.id)) ~ '^((seedance|kling|vidu|veo|sora|hailuo|luma|runway|pika|pixverse|jimeng|wanx)[-_.]|(wan/|minimax/h))' AND lower(btrim(x.id)) !~ '(^$|[*]|(^|[-_/.:])(t2i|i2i|chat|embedding|tts|whisper|audio)([-_/.:]|$)|(^|[-_/.:])images?($|[-_.:]([0-9]|pro|edit|alpha|gen)))'))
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
      WHERE (g.models_list_config->'models') ?| ARRAY['dh-nova','dh-aria']) AS src
WHERE card IS NOT NULL
ON CONFLICT (group_id) DO UPDATE SET card = EXCLUDED.card, revision = DEFAULT
WHERE video_studio_price_directory.card IS DISTINCT FROM EXCLUDED.card;
