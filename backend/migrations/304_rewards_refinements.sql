SET LOCAL lock_timeout = '5s';

ALTER TABLE user_checkin_records
    ADD COLUMN IF NOT EXISTS bonus_extra_items JSONB NOT NULL DEFAULT '[]'::jsonb;

CREATE INDEX IF NOT EXISTS bonus_credit_ledger_created_bucket_idx
    ON bonus_credit_ledger(created_at, bucket_id);

UPDATE reward_system_configs
SET
    config_json = jsonb_set(
        jsonb_set(
            jsonb_set(
                jsonb_set(
                    jsonb_set(
                        jsonb_set(
                            jsonb_set(
                                jsonb_set(
                                    jsonb_set(
                                        jsonb_set(
                                            jsonb_set(
                                                jsonb_set(
                                                    jsonb_set(
                                                        config_json,
                                                        '{anti_abuse,require_captcha}',
                                                        'false'::jsonb,
                                                        true
                                                    ),
                                                    '{anti_abuse,min_challenge_delay_ms}',
                                                    '300'::jsonb,
                                                    true
                                                ),
                                                '{anti_abuse,max_active_bonus_balance}',
                                                CASE
                                                    WHEN COALESCE((config_json->'anti_abuse'->>'max_active_bonus_balance')::numeric, 0) <= 5
                                                        THEN '15.0'::jsonb
                                                    ELSE config_json->'anti_abuse'->'max_active_bonus_balance'
                                                END,
                                                true
                                            ),
                                            '{anti_abuse,daily_global_credit_budget}',
                                            CASE
                                                WHEN COALESCE((config_json->'anti_abuse'->>'daily_global_credit_budget')::numeric, 0) <= 200
                                                    THEN '500.0'::jsonb
                                                ELSE config_json->'anti_abuse'->'daily_global_credit_budget'
                                            END,
                                            true
                                        ),
                                        '{bonus_policy,ledger_retention_days}',
                                        COALESCE(config_json->'bonus_policy'->'ledger_retention_days', '30'::jsonb),
                                        true
                                    ),
                                    '{checkin,min_credit}',
                                    CASE
                                        WHEN COALESCE((config_json->'checkin'->>'min_credit')::numeric, 0) <= 0.1
                                            THEN '0.3'::jsonb
                                        ELSE config_json->'checkin'->'min_credit'
                                    END,
                                    true
                                ),
                                '{checkin,max_credit}',
                                CASE
                                    WHEN COALESCE((config_json->'checkin'->>'max_credit')::numeric, 0) <= 0.2
                                        THEN '1.0'::jsonb
                                    ELSE config_json->'checkin'->'max_credit'
                                END,
                                true
                            ),
                            '{checkin,fixed_credit}',
                            CASE
                                WHEN COALESCE((config_json->'checkin'->>'fixed_credit')::numeric, 0) <= 0.2
                                    THEN '0.5'::jsonb
                                ELSE config_json->'checkin'->'fixed_credit'
                            END,
                            true
                        ),
                        '{checkin,streak_bonus_credit}',
                        CASE
                            WHEN COALESCE((config_json->'checkin'->>'streak_bonus_credit')::numeric, 0) <= 0.25
                                THEN '1.0'::jsonb
                            ELSE config_json->'checkin'->'streak_bonus_credit'
                        END,
                        true
                    ),
                    '{checkin,daily_bonus_mode}',
                    COALESCE(config_json->'checkin'->'daily_bonus_mode', '"random_one"'::jsonb),
                    true
                ),
                '{checkin,daily_bonus_items}',
                COALESCE(
                    config_json->'checkin'->'daily_bonus_items',
                    '[
                        {"id":"checkin_water","name":"灵露补给","type":"water_drops","amount":1,"weight":35,"enabled":true},
                        {"id":"checkin_coins","name":"算力果小袋","type":"farm_coins","amount":15,"weight":30,"enabled":true},
                        {"id":"checkin_shards","name":"图鉴星屑","type":"card_shards","amount":8,"weight":25,"enabled":true},
                        {"id":"checkin_ticket","name":"转盘券","type":"lottery_ticket","amount":1,"weight":10,"enabled":true}
                    ]'::jsonb
                ),
                true
            ),
            '{lottery,prizes}',
            CASE
                WHEN jsonb_typeof(config_json->'lottery'->'prizes') = 'array'
                    AND EXISTS (
                        SELECT 1
                        FROM jsonb_array_elements(config_json->'lottery'->'prizes') AS elem
                        WHERE elem->>'id' = 'bonus_jackpot' AND elem->>'name' = '锦鲤算力大奖'
                    )
                    THEN '[
                        {"id":"bonus_small","name":"微光算力礼","type":"bonus_credit","amount":0.30,"weight":36,"enabled":true},
                        {"id":"bonus_medium","name":"星辰算力礼","type":"bonus_credit","amount":0.60,"weight":22,"enabled":true},
                        {"id":"bonus_large","name":"跃迁算力礼","type":"bonus_credit","amount":1.20,"weight":9,"enabled":true},
                        {"id":"bonus_jackpot","name":"臻享算力礼","type":"bonus_credit","amount":3.00,"weight":3,"enabled":true},
                        {"id":"farm_coins_pack","name":"丰收果篮","type":"farm_coins","amount":120,"weight":15,"enabled":true},
                        {"id":"water_pack","name":"灵露礼盒","type":"water_drops","amount":3,"weight":10,"enabled":true},
                        {"id":"rare_lotus_seed","name":"锦鲤莲珍籽","type":"rare_seed","item_key":"cache_lotus","amount":1,"weight":5,"enabled":true}
                    ]'::jsonb
                ELSE config_json->'lottery'->'prizes'
            END,
            true
        ),
        '{cards,card_assets_base_url}',
        CASE
            WHEN COALESCE(BTRIM(config_json->'cards'->>'card_assets_base_url'), '') = ''
                THEN '"https://static.totools.cn/cards"'::jsonb
            ELSE config_json->'cards'->'card_assets_base_url'
        END,
        true
    ),
    revision = revision + 1,
    updated_at = NOW()
WHERE id = 1;

-- Recalibrate collectible card drop rates from generous test values to scarce bonus cadence
-- (~10-14 wallet credits expected per API/image drop, daily soft cap 3; modest interactive bonus odds).
UPDATE reward_system_configs
SET
    config_json = jsonb_set(
        jsonb_set(
            jsonb_set(
                jsonb_set(
                    jsonb_set(
                        config_json,
                        '{cards,sources,api_usage}',
                        CASE
                            WHEN COALESCE((config_json->'cards'->'sources'->'api_usage'->'curve'->0->>'amount')::numeric, 0) <= 0.005
                                THEN jsonb_set(
                                    jsonb_set(
                                        jsonb_set(
                                            config_json->'cards'->'sources'->'api_usage',
                                            '{curve}',
                                            '[{"amount":0.05,"chance":0.0035},{"amount":0.25,"chance":0.02},{"amount":1.0,"chance":0.085},{"amount":5.0,"chance":0.35}]'::jsonb,
                                            true
                                        ),
                                        '{max_chance}',
                                        '0.4'::jsonb,
                                        true
                                    ),
                                    '{daily_soft_cap}',
                                    '3'::jsonb,
                                    true
                                )
                            ELSE config_json->'cards'->'sources'->'api_usage'
                        END,
                        true
                    ),
                    '{cards,sources,farm_harvest}',
                    CASE
                        WHEN COALESCE((config_json->'cards'->'sources'->'farm_harvest'->>'default_chance')::numeric, 0) >= 0.05
                            THEN jsonb_set(
                                jsonb_set(
                                    jsonb_set(
                                        config_json->'cards'->'sources'->'farm_harvest',
                                        '{crop_chances}',
                                        '{"flash_sprout":0.015,"sonnet_berry":0.03,"opus_melon":0.06,"cache_lotus":0.08}'::jsonb,
                                        true
                                    ),
                                    '{default_chance}',
                                    '0.015'::jsonb,
                                    true
                                ),
                                '{daily_soft_cap}',
                                '1'::jsonb,
                                true
                            )
                        ELSE config_json->'cards'->'sources'->'farm_harvest'
                    END,
                    true
                ),
                '{cards,sources,checkin}',
                CASE
                    WHEN COALESCE((config_json->'cards'->'sources'->'checkin'->>'daily_chance')::numeric, 0) >= 0.1
                        THEN jsonb_set(
                            jsonb_set(
                                config_json->'cards'->'sources'->'checkin',
                                '{daily_chance}',
                                '0.04'::jsonb,
                                true
                            ),
                            '{streak_node_chance}',
                            '0.35'::jsonb,
                            true
                        )
                    ELSE config_json->'cards'->'sources'->'checkin'
                END,
                true
            ),
            '{cards,sources,lottery,chance}',
            CASE
                WHEN COALESCE((config_json->'cards'->'sources'->'lottery'->>'chance')::numeric, 0) >= 0.2
                    THEN '0.08'::jsonb
                ELSE config_json->'cards'->'sources'->'lottery'->'chance'
            END,
            true
        ),
        '{cards,sources,minigame,chance}',
        CASE
            WHEN COALESCE((config_json->'cards'->'sources'->'minigame'->>'chance')::numeric, 0) >= 0.15
                THEN '0.05'::jsonb
            ELSE config_json->'cards'->'sources'->'minigame'->'chance'
        END,
        true
    ),
    revision = revision + 1,
    updated_at = NOW()
WHERE id = 1
  AND config_json ? 'cards';

-- Clear legacy default tier names carrying "会员" or "王者" so clean short titles (普通..至尊) apply.
-- Serialize with admin catalog publication (state first, then tiers). An editor
-- holding the old names must reload, but a no-op must not invalidate a draft.
SELECT revision FROM membership_catalog_state WHERE singleton FOR UPDATE;
WITH cleared AS (
    UPDATE membership_tiers SET display_name = ''
    WHERE display_name IN ('普通会员', '白银会员', '黄金会员', '白金会员', '钻石会员', '星耀会员', '王者会员', '王者', 'King')
    RETURNING level
)
UPDATE membership_catalog_state SET revision = revision + 1
WHERE singleton AND EXISTS (SELECT 1 FROM cleared);
