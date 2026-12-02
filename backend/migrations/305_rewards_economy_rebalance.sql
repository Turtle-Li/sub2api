SET LOCAL lock_timeout = '5s';

-- Rebalance rewards economy toward stronger daily check-in perception (0.20-0.50),
-- restrained membership check-in multipliers (1.00x-1.50x), lower wheel/farm expected payout,
-- tighter weekly free lottery tickets, and parity between farm credit vs ticket exchange rates.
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
                                    config_json,
                                    '{anti_abuse,max_active_bonus_balance}',
                                    '8.0'::jsonb,
                                    true
                                ),
                                '{checkin,min_credit}',
                                '0.2'::jsonb,
                                true
                            ),
                            '{checkin,max_credit}',
                            '0.5'::jsonb,
                            true
                        ),
                        '{checkin,fixed_credit}',
                        '0.35'::jsonb,
                        true
                    ),
                    '{checkin,streak_bonus_credit}',
                    '0.4'::jsonb,
                    true
                ),
                '{checkin,level_multipliers_bps}',
                '[10000,10500,11000,11800,12800,13800,15000]'::jsonb,
                true
            ),
            '{lottery,prizes}',
            '[
                {"id":"bonus_small","name":"微光算力礼","type":"bonus_credit","amount":0.15,"weight":38,"enabled":true},
                {"id":"bonus_medium","name":"星辰算力礼","type":"bonus_credit","amount":0.30,"weight":22,"enabled":true},
                {"id":"bonus_large","name":"跃迁算力礼","type":"bonus_credit","amount":0.60,"weight":8,"enabled":true},
                {"id":"bonus_jackpot","name":"臻享算力礼","type":"bonus_credit","amount":1.50,"weight":2,"enabled":true},
                {"id":"farm_coins_pack","name":"丰收果篮","type":"farm_coins","amount":120,"weight":15,"enabled":true},
                {"id":"water_pack","name":"灵露礼盒","type":"water_drops","amount":3,"weight":10,"enabled":true},
                {"id":"rare_lotus_seed","name":"锦鲤莲珍籽","type":"rare_seed","item_key":"cache_lotus","amount":1,"weight":5,"enabled":true}
            ]'::jsonb,
            true
        ),
        '{farm,exchange_items}',
        '[
            {"id":"ex_credit_020","name":"$0.20 限时算力额度","target_type":"bonus_credit","cost_coins":400,"reward_amount":0.20,"weekly_limit":2,"enabled":true},
            {"id":"ex_credit_050","name":"$0.50 限时算力额度","target_type":"bonus_credit","cost_coins":950,"reward_amount":0.50,"weekly_limit":1,"enabled":true},
            {"id":"ex_lottery_ticket","name":"盲盒抽奖券 ×1","target_type":"lottery_ticket","cost_coins":420,"reward_amount":1,"weekly_limit":1,"enabled":true},
            {"id":"ex_water_drop","name":"加速露水 ×2","target_type":"water_drops","cost_coins":40,"reward_amount":2,"weekly_limit":10,"enabled":true}
        ]'::jsonb,
        true
    ),
    revision = revision + 1,
    updated_at = NOW()
WHERE id = 1;
