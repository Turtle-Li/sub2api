-- Project settled media debits only. Never replay wallet or budget mutations.
DO $$
DECLARE
    video_table text;
    reference_cost text;
BEGIN
    IF to_regclass('public.team_wallet_ledger') IS NOT NULL
       AND to_regclass('public.team_usage_attributions') IS NOT NULL THEN
        WITH debits AS (
            SELECT twl.team_id, twl.actor_user_id, twl.amount, twl.created_at, twl.ref_type,
                   regexp_replace(twl.ref_id, '^[[:space:]]+|[[:space:]]+$', '', 'g') AS ref_id
            FROM team_wallet_ledger twl
            WHERE twl.entry_type = 'usage_debit' AND twl.amount < 0 AND twl.ref_id <> ''
              AND twl.ref_type IN ('cli_batch_image', 'cli_video', 'cli_bgm', 'cli_tts_reconcile', 'cli_voice_reconcile')
        )
        INSERT INTO team_usage_attributions (
            team_id, request_id, api_key_id, member_user_id, billing_mode,
            debited_amount, actual_cost, total_cost, billable_amount, wallet_debited, created_at
        )
        SELECT twl.team_id,
               -- Go counts UTF-8 bytes. A literal backslash must not become a bytea escape.
               CASE WHEN length(twl.ref_type || ':' || twl.ref_id) <= 128
                         AND octet_length(twl.ref_type || ':' || twl.ref_id) <= 128 THEN twl.ref_type || ':' || twl.ref_id
                    WHEN strpos(twl.ref_id, chr(92)) > 0 THEN left(twl.ref_type, 32) || ':' || encode(sha256(convert_to(twl.ref_type || ':' || twl.ref_id, 'UTF8')), 'hex')
                    ELSE left(twl.ref_type, 32) || ':' || encode(sha256((twl.ref_type || ':' || twl.ref_id)::bytea), 'hex') END,
               0, twl.actor_user_id,
               CASE twl.ref_type
                   WHEN 'cli_batch_image' THEN 'image'
                   WHEN 'cli_video' THEN 'video'
                   WHEN 'cli_bgm' THEN 'bgm'
                   WHEN 'cli_tts_reconcile' THEN 'tts'
                   WHEN 'cli_voice_reconcile' THEN 'voice_enrollment'
               END,
               ABS(twl.amount), ABS(twl.amount), ABS(twl.amount), ABS(twl.amount), ABS(twl.amount), twl.created_at
        FROM debits twl WHERE twl.ref_id <> ''
        ON CONFLICT (request_id, api_key_id) DO NOTHING;

        -- Batch IDs (64 characters) and job UUIDs fit the unabridged request namespace.
        IF to_regclass('public.batch_image_jobs') IS NOT NULL THEN
            UPDATE team_usage_attributions a
            SET model = COALESCE(NULLIF(a.model, ''), left(btrim(j.model), 120), ''),
                group_id = COALESCE(a.group_id, NULLIF(j.studio_group_id, 0), NULLIF(j.entry_group_id, 0)),
                platform = COALESCE(NULLIF(a.platform, ''), left(btrim(j.provider), 32), ''),
                image_count = CASE WHEN a.image_count = 0 THEN GREATEST(j.success_count, 0) ELSE a.image_count END
            FROM batch_image_jobs j
            WHERE a.api_key_id = 0 AND a.team_id = j.team_id AND a.request_id = 'cli_batch_image:' || j.batch_id
              AND (a.model = '' OR a.group_id IS NULL OR a.platform = '' OR a.image_count = 0);
        END IF;

        FOREACH video_table IN ARRAY ARRAY['cc_video_jobs', 'goodput_video_jobs', 'workbuddy_video_jobs',
                                            'muse_studio_video_jobs', 'hiapi_video_jobs', 'digital_human_video_jobs'] LOOP
            IF to_regclass('public.' || video_table) IS NULL THEN
                CONTINUE;
            END IF;
            -- Only these two ledgers meter billed seconds against the original quote.
            reference_cost := CASE WHEN video_table IN ('goodput_video_jobs', 'workbuddy_video_jobs') THEN
                'CASE WHEN j.billed_seconds > 0 THEN round(j.reference_amount * j.billed_seconds / j.seconds, 8) ELSE j.reference_amount END'
                ELSE 'j.reference_amount' END;
            EXECUTE format($video$
                UPDATE team_usage_attributions a
                SET model = COALESCE(NULLIF(a.model, ''), left(btrim(j.model), 120), ''),
                    group_id = COALESCE(a.group_id, NULLIF(j.group_id, 0)),
                    total_cost = CASE WHEN a.total_cost = a.debited_amount AND (%1$s) > 0 THEN %1$s ELSE a.total_cost END
                FROM public.%2$I j
                WHERE a.api_key_id = 0 AND a.team_id = j.team_id AND a.request_id = 'cli_video:' || j.id::text
                  AND (a.model = '' OR a.group_id IS NULL OR (a.total_cost = a.debited_amount AND a.total_cost <> (%1$s)))
            $video$, reference_cost, video_table);
        END LOOP;

        IF to_regclass('public.canvas_bgm_jobs') IS NOT NULL THEN
            UPDATE team_usage_attributions a SET group_id = j.group_id
            FROM canvas_bgm_jobs j
            WHERE a.api_key_id = 0 AND a.team_id = j.team_id AND a.request_id = 'cli_bgm:' || j.asset_id::text
              AND a.group_id IS NULL AND j.group_id > 0;

            IF to_regclass('public.canvas_audio_assets') IS NOT NULL THEN
                UPDATE team_usage_attributions a SET model = left(btrim(s.model), 120)
                FROM canvas_bgm_jobs j JOIN canvas_audio_assets s ON s.id = j.asset_id AND s.user_id = j.user_id
                WHERE a.api_key_id = 0 AND a.team_id = j.team_id AND a.request_id = 'cli_bgm:' || j.asset_id::text
                  AND a.model = '' AND s.model <> '';
            END IF;
        END IF;

        IF to_regclass('public.groups') IS NOT NULL THEN
            UPDATE team_usage_attributions a SET platform = left(g.platform, 32)
            FROM groups g
            WHERE a.api_key_id = 0 AND a.group_id = g.id AND a.platform = '' AND g.platform <> ''
              AND split_part(a.request_id, ':', 1) IN ('cli_batch_image', 'cli_video', 'cli_bgm');
        END IF;
    END IF;
END $$;
