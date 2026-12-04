CREATE TABLE reward_daily_budgets (
    budget_date DATE PRIMARY KEY,
    issued_credit NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (issued_credit >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE reward_checkin_networks (
    checkin_date DATE NOT NULL,
    network CIDR NOT NULL,
    checkins INT NOT NULL CHECK (checkins > 0),
    PRIMARY KEY (checkin_date, network)
);

CREATE TABLE reward_system_configs (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    revision BIGINT NOT NULL DEFAULT 1,
    config_json JSONB NOT NULL,
    updated_by BIGINT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE user_checkin_records (
    status VARCHAR(24) NOT NULL DEFAULT 'committed' CHECK (status IN ('pending', 'committed', 'compensated')),
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    checkin_date DATE NOT NULL,
    cycle_day SMALLINT NOT NULL CHECK (cycle_day BETWEEN 1 AND 31),
    streak_count INT NOT NULL,
    membership_level SMALLINT NOT NULL,
    multiplier_bps INT NOT NULL,
    base_credit NUMERIC(20,8) NOT NULL,
    final_credit NUMERIC(20,8) NOT NULL,
    streak_bonus_credit NUMERIC(20,8) NOT NULL DEFAULT 0,
    bucket_key VARCHAR(16) NOT NULL,
    bonus_lottery_tickets INT NOT NULL DEFAULT 0,
    bonus_water_drops INT NOT NULL DEFAULT 0,
    bonus_extra_items JSONB NOT NULL DEFAULT '[]'::jsonb,
    used_makeup_protection BOOLEAN NOT NULL DEFAULT FALSE,
    client_ip INET,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(user_id, checkin_date)
);
CREATE INDEX user_checkin_records_ip_idx ON user_checkin_records(checkin_date, client_ip);

CREATE TABLE user_reward_wallets (
    user_id BIGINT PRIMARY KEY,
    lottery_tickets INT NOT NULL DEFAULT 0 CHECK (lottery_tickets >= 0),
    farm_coins BIGINT NOT NULL DEFAULT 0 CHECK (farm_coins >= 0),
    water_drops INT NOT NULL DEFAULT 0 CHECK (water_drops >= 0),
    seed_inventory JSONB NOT NULL DEFAULT '{}'::jsonb,
    current_streak INT NOT NULL DEFAULT 0,
    longest_streak INT NOT NULL DEFAULT 0,
    total_checkins INT NOT NULL DEFAULT 0,
    last_checkin_date DATE,
    makeup_used_month VARCHAR(7) NOT NULL DEFAULT '',
    makeup_used_count INT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE user_farm_plots (
    user_id BIGINT NOT NULL,
    plot_index SMALLINT NOT NULL CHECK (plot_index BETWEEN 0 AND 15),
    crop_key VARCHAR(32) NOT NULL DEFAULT '',
    planted_at TIMESTAMPTZ,
    mature_at TIMESTAMPTZ,
    watered BOOLEAN NOT NULL DEFAULT FALSE,
    pest_active BOOLEAN NOT NULL DEFAULT FALSE,
    pest_cleared_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, plot_index)
);
CREATE TABLE user_minigame_records (
    user_id BIGINT NOT NULL,
    game_key VARCHAR(32) NOT NULL CHECK (game_key IN ('turtle_run','2048','minesweeper')),
    best_score INT NOT NULL DEFAULT 0,
    best_meta JSONB NOT NULL DEFAULT '{}'::jsonb,
    play_count INT NOT NULL DEFAULT 0,
    last_play_new_record BOOLEAN NOT NULL DEFAULT FALSE,
    last_played_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, game_key)
);
CREATE TABLE reward_activity_logs (
    status VARCHAR(24) NOT NULL DEFAULT 'committed' CHECK (status IN ('pending', 'committed', 'compensated')),
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    activity_type VARCHAR(32) NOT NULL,
    activity_date DATE NOT NULL,
    ref_key VARCHAR(64) NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX reward_activity_logs_user_idx ON reward_activity_logs(user_id, activity_type, activity_date);
CREATE INDEX reward_activity_logs_date_idx ON reward_activity_logs(activity_date, activity_type);
CREATE UNIQUE INDEX reward_activity_logs_daily_minigame_idx ON reward_activity_logs(user_id, activity_date) WHERE activity_type = 'minigame_claim' AND status IN ('pending', 'committed');

INSERT INTO reward_system_configs(id, config_json) VALUES (1, $seed$
{
  "enabled": true,
  "checkin_enabled": true,
  "lottery_enabled": true,
  "farm_enabled": true,
  "minigames_enabled": true,
  "timezone": "Asia/Shanghai",
  "eligibility": {
    "min_total_recharged": 50,
    "min_membership_level": 1,
    "match_mode": "or"
  },
  "anti_abuse": {
    "require_captcha": true,
    "min_challenge_delay_ms": 800,
    "max_checkins_per_ip_daily": 3,
    "max_active_bonus_balance": 5.0,
    "daily_global_credit_budget": 200.0
  },
  "bonus_policy": {
    "expire_weeks_after_bucket": 1
  },
  "checkin": {
    "reward_mode": "random_range",
    "fixed_credit": 0.1,
    "min_credit": 0.05,
    "max_credit": 0.15,
    "cycle_days": 7,
    "streak_bonus_credit": 0.2,
    "streak_bonus_lottery_tickets": 1,
    "daily_water_drops": 1,
    "level_multipliers_bps": [10000, 11500, 13000, 15000, 17500, 20000, 25000],
    "monthly_makeup_protection_by_level": [0, 0, 1, 1, 2, 2, 3]
  },
  "lottery": {
    "daily_draw_limit": 10,
    "prizes": [
      { "id": "bonus_small", "name": "小额算力包", "type": "bonus_credit", "amount": 0.15, "weight": 38, "enabled": true },
      { "id": "bonus_medium", "name": "中额算力包", "type": "bonus_credit", "amount": 0.35, "weight": 22, "enabled": true },
      { "id": "bonus_large", "name": "高额算力盲盒", "type": "bonus_credit", "amount": 0.80, "weight": 8, "enabled": true },
      { "id": "bonus_jackpot", "name": "锦鲤算力大奖", "type": "bonus_credit", "amount": 2.00, "weight": 2, "enabled": true },
      { "id": "farm_coins_pack", "name": "丰收算力果", "type": "farm_coins", "amount": 120, "weight": 15, "enabled": true },
      { "id": "water_pack", "name": "加速露水礼盒", "type": "water_drops", "amount": 3, "weight": 10, "enabled": true },
      { "id": "rare_lotus_seed", "name": "Cache 锦鲤莲种子", "type": "rare_seed", "item_key": "cache_lotus", "amount": 1, "weight": 5, "enabled": true }
    ]
  },
  "farm": {
    "plots_by_level": [4, 5, 6, 7, 8, 9, 12],
    "water_speedup_percent": 20,
    "daily_pest_clear_limit": 5,
    "pest_clear_coins": 5,
    "crops": [
      { "key": "flash_sprout", "name": "Flash 嫩芽", "seed_cost": 10, "grow_minutes": 120, "harvest_coins": 22, "rare_only": false, "enabled": true },
      { "key": "sonnet_berry", "name": "Sonnet 浆果", "seed_cost": 25, "grow_minutes": 480, "harvest_coins": 81, "rare_only": false, "enabled": true },
      { "key": "opus_melon", "name": "Opus 金瓜", "seed_cost": 55, "grow_minutes": 1440, "harvest_coins": 247, "rare_only": false, "enabled": true },
      { "key": "cache_lotus", "name": "Cache 锦鲤莲", "seed_cost": 0, "grow_minutes": 720, "harvest_coins": 280, "bonus_lottery_tickets": 1, "rare_only": true, "enabled": true }
    ],
    "exchange_items": [
      { "id": "ex_credit_020", "name": "$0.20 限时算力额度", "target_type": "bonus_credit", "cost_coins": 200, "reward_amount": 0.20, "weekly_limit": 3, "enabled": true },
      { "id": "ex_credit_050", "name": "$0.50 限时算力额度", "target_type": "bonus_credit", "cost_coins": 480, "reward_amount": 0.50, "weekly_limit": 2, "enabled": true },
      { "id": "ex_lottery_ticket", "name": "盲盒抽奖券 ×1", "target_type": "lottery_ticket", "cost_coins": 160, "reward_amount": 1, "weekly_limit": 3, "enabled": true },
      { "id": "ex_water_drop", "name": "加速露水 ×2", "target_type": "water_drops", "cost_coins": 30, "reward_amount": 2, "weekly_limit": 10, "enabled": true }
    ]
  },
  "minigames": {
    "daily_claim_enabled": true,
    "daily_reward_coins": 40,
    "daily_reward_water_drops": 1,
    "daily_reward_bonus_credit": 0.0,
    "thresholds": {
      "turtle_run": 300,
      "2048": 256,
      "minesweeper": 1
    }
  }
}
$seed$::jsonb) ON CONFLICT (id) DO NOTHING;

-- Card collection. User writers lock the card wallet, never the billing wallet.
-- Card collection: passive drops are written asynchronously, outside billing transactions.
-- Lock protocol (all card writers): user_card_wallets FOR UPDATE -> user_cards (card_id ASC) -> user_card_drop_events.
-- No card writer ever locks users rows.

CREATE TABLE IF NOT EXISTS reward_card_catalog (
    card_id       VARCHAR(48)  PRIMARY KEY CHECK (card_id ~ '^[a-z0-9_]{3,48}$'),
    series_key    VARCHAR(32)  NOT NULL CHECK (series_key ~ '^[a-z0-9_]{2,32}$'),
    code          VARCHAR(16)  NOT NULL UNIQUE,                       -- 'P-01'
    name          VARCHAR(64)  NOT NULL CHECK (length(btrim(name)) > 0),
    rarity        VARCHAR(16)  NOT NULL CHECK (rarity IN ('common','rare','epic','legendary','mythic')),
    lore          VARCHAR(500) NOT NULL DEFAULT '',
    sources       TEXT[]       NOT NULL DEFAULT '{}'
                  CHECK (sources <@ ARRAY['api_usage','image_usage','farm_harvest','checkin','lottery','minigame']::text[]),
    image_key     VARCHAR(96)  NOT NULL CHECK (image_key ~ '^[a-z0-9_/-]{3,96}$'),
    image_version INT          NOT NULL DEFAULT 1 CHECK (image_version BETWEEN 1 AND 1000000),
    popout_mode   VARCHAR(16)  NOT NULL DEFAULT 'none' CHECK (popout_mode IN ('none','top','right')),
    has_popout    BOOLEAN      NOT NULL DEFAULT FALSE,
    sort_order    INT          NOT NULL DEFAULT 0,
    enabled       BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CHECK (has_popout OR popout_mode = 'none')
);
CREATE INDEX IF NOT EXISTS reward_card_catalog_series_idx ON reward_card_catalog(series_key, sort_order);

CREATE TABLE IF NOT EXISTS user_card_wallets (
    user_id             BIGINT      PRIMARY KEY,
    shards              BIGINT      NOT NULL DEFAULT 0 CHECK (shards >= 0),
    unopened_packs      INT         NOT NULL DEFAULT 0 CHECK (unopened_packs >= 0),  -- 仅管理员/活动赠送包，见 §9
    last_seen_drop_id   BIGINT      NOT NULL DEFAULT 0 CHECK (last_seen_drop_id >= 0),
    daily_drop_date     DATE,                                                         -- 下面两个计数器共用的日期
    daily_api_drops     SMALLINT    NOT NULL DEFAULT 0 CHECK (daily_api_drops >= 0),  -- api_usage + image_usage
    daily_farm_drops    SMALLINT    NOT NULL DEFAULT 0 CHECK (daily_farm_drops >= 0),
    events_since_prune  SMALLINT    NOT NULL DEFAULT 0 CHECK (events_since_prune >= 0),
    showcase_card_ids   VARCHAR(48)[] NOT NULL DEFAULT '{}' CHECK (cardinality(showcase_card_ids) <= 3),
    version             BIGINT      NOT NULL DEFAULT 0,                                -- 每次变更 +1，用于 ETag/调试
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
) WITH (fillfactor = 90);

CREATE TABLE IF NOT EXISTS user_cards (
    user_id             BIGINT      NOT NULL,
    card_id             VARCHAR(48) NOT NULL REFERENCES reward_card_catalog(card_id) ON UPDATE RESTRICT ON DELETE RESTRICT,
    count               INT         NOT NULL CHECK (count >= 1),            -- 当前持有张数（含本体）
    total_obtained      INT         NOT NULL CHECK (total_obtained >= count), -- 累计获得次数（卡背纪念）
    is_holo             BOOLEAN     NOT NULL DEFAULT FALSE,
    holo_obtained_at    TIMESTAMPTZ,
    first_obtained_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    first_source        VARCHAR(24) NOT NULL,
    first_source_detail VARCHAR(64) NOT NULL DEFAULT '',
    last_obtained_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, card_id),
    CHECK (is_holo = (holo_obtained_at IS NOT NULL))
) WITH (fillfactor = 90);
CREATE INDEX IF NOT EXISTS user_cards_card_idx ON user_cards(card_id);   -- 管理端持有统计 + 改稀有度前的 "是否有人持有" 检查

CREATE TABLE IF NOT EXISTS user_card_drop_events (
    id              BIGSERIAL   PRIMARY KEY,
    user_id         BIGINT      NOT NULL,
    card_id         VARCHAR(48) NOT NULL REFERENCES reward_card_catalog(card_id),
    source          VARCHAR(24) NOT NULL CHECK (source IN (
                        'api_usage','image_usage','farm_harvest','checkin','lottery','minigame',
                        'pack_all','pack_series','pack_premium','pack_gift','admin_grant')),
    source_detail   VARCHAR(64) NOT NULL DEFAULT '',   -- 模型名 / crop_key / game_key / series_key / 'day_7'
    is_new          BOOLEAN     NOT NULL,              -- 首次获得本体
    is_holo         BOOLEAN     NOT NULL,              -- 本次产出为闪卡
    is_new_holo     BOOLEAN     NOT NULL,              -- 本次解锁该卡闪卡（含 is_new && is_holo）
    is_duplicate    BOOLEAN     NOT NULL,              -- 既非新本体也非新闪
    shards_awarded  INT         NOT NULL DEFAULT 0 CHECK (shards_awarded >= 0), -- 超过 max_copies_per_card 自动拆解所得
    idempotency_key VARCHAR(128) NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (NOT (is_new AND is_duplicate)),
    CHECK (NOT (is_new_holo AND is_duplicate))
);
CREATE INDEX IF NOT EXISTS user_card_drop_events_user_idx ON user_card_drop_events(user_id, id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS user_card_drop_events_idem_idx ON user_card_drop_events(user_id, idempotency_key);
CREATE INDEX IF NOT EXISTS user_card_drop_events_created_brin ON user_card_drop_events USING BRIN (created_at);

-- Preserve durable request receipts independently of the bounded drop feed.
CREATE UNIQUE INDEX IF NOT EXISTS reward_activity_logs_card_request_idx
    ON reward_activity_logs(user_id, activity_type, ref_key)
    WHERE activity_type IN ('card_pack_open','card_admin_grant');

UPDATE reward_system_configs
SET config_json = config_json || jsonb_build_object('cards', $cards$
{"enabled":true,"card_assets_base_url":"","holo_chance":0.03,"max_copies_per_card":20,"recent_drops_limit":20,"drop_event_retention":100,"rarity_weights":{"common":58,"rare":26,"epic":11,"legendary":4.2,"mythic":0.8},"salvage_shards":{"common":10,"rare":25,"epic":60,"legendary":180,"mythic":500},"holo_upgrade_shards":{"common":100,"rare":250,"epic":600,"legendary":1500,"mythic":4000},"packs":{"max_open_quantity":10,"all":{"enabled":true,"cost_shards":120},"series":{"enabled":true,"cost_shards":180},"premium":{"enabled":true,"cost_shards":600,"rarity_weights":{"epic":72,"legendary":23,"mythic":5}}},"series":[{"key":"protocol_chronicles","name":"协议与状态码","code_prefix":"P","sort_order":10,"enabled":true},{"key":"neural_pantheon","name":"算力圣殿","code_prefix":"N","sort_order":20,"enabled":true},{"key":"midnight_coder","name":"深夜码农物语","code_prefix":"D","sort_order":30,"enabled":true},{"key":"compute_meadow","name":"算力农庄秘境","code_prefix":"F","sort_order":40,"enabled":true},{"key":"arcade_relics","name":"摸鱼街机与龟壳圣物","code_prefix":"A","sort_order":50,"enabled":true}],"sources":{"api_usage":{"enabled":true,"curve":[{"amount":0.001,"chance":0.002},{"amount":0.1,"chance":0.012},{"amount":1.0,"chance":0.035},{"amount":10.0,"chance":0.06}],"max_chance":0.06,"image_multiplier":1.0,"daily_soft_cap":6,"after_cap_multiplier":0,"series_weights":{"protocol_chronicles":32,"neural_pantheon":32,"midnight_coder":26,"compute_meadow":4,"arcade_relics":6}},"farm_harvest":{"enabled":true,"crop_chances":{"flash_sprout":0.08,"sonnet_berry":0.18,"opus_melon":0.35,"cache_lotus":0.4},"default_chance":0.08,"daily_soft_cap":8,"after_cap_multiplier":0,"series_weights":{"protocol_chronicles":6,"neural_pantheon":6,"midnight_coder":6,"compute_meadow":76,"arcade_relics":6}},"checkin":{"enabled":true,"daily_chance":0.15,"streak_node_chance":1.0,"series_weights":{"protocol_chronicles":8,"neural_pantheon":8,"midnight_coder":50,"compute_meadow":4,"arcade_relics":30}},"lottery":{"enabled":true,"chance":0.25,"series_weights":{"protocol_chronicles":6,"neural_pantheon":6,"midnight_coder":20,"compute_meadow":8,"arcade_relics":60}},"minigame":{"enabled":true,"chance":0.2,"series_weights":{"protocol_chronicles":6,"neural_pantheon":6,"midnight_coder":10,"compute_meadow":8,"arcade_relics":70}}}}
$cards$::jsonb), revision=revision+1, updated_at=NOW()
WHERE id=1 AND NOT (config_json ? 'cards');

INSERT INTO reward_card_catalog
    (card_id,series_key,code,name,rarity,lore,sources,image_key,sort_order,has_popout,popout_mode)
VALUES
    ('proto_200_slime', 'protocol_chronicles', 'P-01', '200 OK 信使史莱姆', 'common', '一切顺利时的温柔回应，它路过的地方连延迟曲线都变得平直。', '{api_usage,image_usage}', 'proto_200_slime', 101, FALSE, 'none'),
    ('proto_304_sprite', 'protocol_chronicles', 'P-02', '304 缓存精灵', 'common', '无需重复搬运，它总能在一瞬之间把昨日的星光原封奉还。', '{api_usage,image_usage}', 'proto_304_sprite', 102, FALSE, 'none'),
    ('proto_204_droplet', 'protocol_chronicles', 'P-03', '204 静默水滴妖', 'common', '成功已经完成，无需多言；真正的优雅从不夹带多余字节。', '{api_usage,image_usage}', 'proto_204_droplet', 103, FALSE, 'none'),
    ('proto_100_spark', 'protocol_chronicles', 'P-04', '100 继续火绒小灵', 'common', '听见前奏便点亮绿灯，示意整列车队大胆向前奔涌。', '{api_usage,image_usage}', 'proto_100_spark', 104, FALSE, 'none'),
    ('proto_206_courier', 'protocol_chronicles', 'P-05', '206 分片快递雀', 'common', '再庞大的星海画卷，也能被它拆成轻巧羽翼一程一程稳稳送达。', '{api_usage,image_usage}', 'proto_206_courier', 105, FALSE, 'none'),
    ('proto_301_fox', 'protocol_chronicles', 'P-06', '301 重定向路标狐', 'rare', '旧址已成往事，跟着狐尾指引，永不会在失效链接中迷航。', '{api_usage,image_usage}', 'proto_301_fox', 106, FALSE, 'none'),
    ('proto_418_teapot', 'protocol_chronicles', 'P-07', '418 茶壶炼金师', 'rare', '请别试图用它煮咖啡——协议白纸黑字写着，它生来只为沏一壶好茶。', '{api_usage,image_usage}', 'proto_418_teapot', 107, FALSE, 'none'),
    ('proto_408_owl', 'protocol_chronicles', 'P-08', '408 超时沙漏鸮', 'rare', '沙粒落尽的那一刻，它便合上羽翼，礼貌地请旅人稍后再试。', '{api_usage,image_usage}', 'proto_408_owl', 108, FALSE, 'none'),
    ('proto_404_ghost', 'protocol_chronicles', 'P-09', '404 迷途星幽灵', 'rare', '它并不是有意躲藏，只是你寻找的那颗星，恰好搬去了别的星系。', '{api_usage,image_usage}', 'proto_404_ghost', 109, FALSE, 'none'),
    ('proto_429_knight', 'protocol_chronicles', 'P-10', '429 限流红灯骑士', 'epic', '前方算力洪峰过载！待红光散去，她才会为你放行下一轮冲锋。', '{api_usage,image_usage}', 'proto_429_knight', 110, FALSE, 'none'),
    ('proto_502_watcher', 'protocol_chronicles', 'P-11', '502 网关裂隙守望者', 'epic', '当远方节点陷入沉睡，他独自守在裂隙前，为迷途报文点亮返航灯。', '{api_usage,image_usage}', 'proto_502_watcher', 111, FALSE, 'none'),
    ('proto_403_warden', 'protocol_chronicles', 'P-12', '403 禁域圣印典狱官', 'epic', '没有对应密钥的旅人止步于此，她的结界连一缕幽灵流量也无法穿透。', '{api_usage,image_usage}', 'proto_403_warden', 112, FALSE, 'none'),
    ('proto_101_archangel', 'protocol_chronicles', 'P-13', '101 协议跃迁大天使', 'legendary', '从单向问答跃迁为实时共鸣，圣光落处，一切流式响应如呼吸般自由。', '{api_usage,image_usage}', 'proto_101_archangel', 113, FALSE, 'none'),
    ('proto_quic_valkyrie', 'protocol_chronicles', 'P-14', 'HTTP/3 极速光翼女武神', 'legendary', '越过冗余寒暄，以零延迟直抵彼岸——她就是风与光的本身。', '{api_usage,image_usage}', 'proto_quic_valkyrie', 114, FALSE, 'none'),
    ('proto_genesis_router', 'protocol_chronicles', 'P-15', '原初万脉星门主宰', 'mythic', '所有请求与回响的起点与终点，万亿数据包在他的凝望下各归其道、永不迷失。', '{api_usage,image_usage}', 'proto_genesis_router', 115, TRUE, 'top'),
    ('neural_token_imp', 'neural_pantheon', 'N-01', 'Token 切分小妖', 'common', '任何宏伟史诗在它眼里，都只是几百枚排列整齐的闪光积木。', '{api_usage,image_usage}', 'neural_token_imp', 201, FALSE, 'none'),
    ('neural_prompt_scribe', 'neural_pantheon', 'N-02', 'Prompt 符文书童', 'common', '一句清晰咒语胜过千次试错，它是离奇迹最近的小小书记官。', '{api_usage,image_usage}', 'neural_prompt_scribe', 202, FALSE, 'none'),
    ('neural_embed_butterfly', 'neural_pantheon', 'N-03', '向量棱镜蝶', 'common', '词与词的距离在这里化作星图，语义相近的灵魂终会在高维重逢。', '{api_usage,image_usage}', 'neural_embed_butterfly', 203, FALSE, 'none'),
    ('neural_dropout_cat', 'neural_pantheon', 'N-04', 'Dropout 隐身小狸猫', 'common', '偶尔闭上一只眼，反而能看清整片森林的轮廓——防过拟合的小秘密。', '{api_usage,image_usage}', 'neural_dropout_cat', 204, FALSE, 'none'),
    ('neural_softmax_scale', 'neural_pantheon', 'N-05', 'Softmax 概率天平灵', 'common', '在千百个候选灵感之间轻轻一倾，将最契合心意的答案推向台前。', '{api_usage,image_usage}', 'neural_softmax_scale', 205, FALSE, 'none'),
    ('neural_kv_librarian', 'neural_pantheon', 'N-06', 'KV 记忆图书官', 'rare', '千万字前文过目不忘，只要缓存未清，她永远记得你的第一句叮嘱。', '{api_usage,image_usage}', 'neural_kv_librarian', 206, FALSE, 'none'),
    ('neural_temp_cat', 'neural_pantheon', 'N-07', '温度控火魔导猫', 'rare', '调至 0.0 如刀锋精准，拉满 1.0 则天马行空——秩序与灵感仅在一念之间。', '{api_usage,image_usage}', 'neural_temp_cat', 207, FALSE, 'none'),
    ('neural_rag_archer', 'neural_pantheon', 'N-08', 'RAG 检索光箭游侠', 'rare', '无需凭空臆想，她总能在毫秒间从万卷文献中精准摘下最可靠的那一页。', '{api_usage,image_usage}', 'neural_rag_archer', 208, FALSE, 'none'),
    ('neural_quant_alchemist', 'neural_pantheon', 'N-09', '量化压缩熔炉匠', 'rare', '褪去冗余重量，只留最纯粹的锋芒，让巨兽也能轻盈起舞。', '{api_usage,image_usage}', 'neural_quant_alchemist', 209, FALSE, 'none'),
    ('neural_flash_valkyrie', 'neural_pantheon', 'N-10', 'Flash Attention 守护者', 'epic', '在显存的方寸之间翩然起舞，将平方级重负化作电光火石的瞬息洞察。', '{api_usage,image_usage}', 'neural_flash_valkyrie', 210, FALSE, 'none'),
    ('neural_lora_blade', 'neural_pantheon', 'N-11', 'LoRA 轻装微调剑士', 'epic', '无需重铸整座山岳，只需几克精钢轻甲，便能让巨龙习得全新剑术。', '{api_usage,image_usage}', 'neural_lora_blade', 211, FALSE, 'none'),
    ('neural_cot_sage', 'neural_pantheon', 'N-12', '思维链推演大贤者', 'epic', '越过直觉的迷雾，他将每一次深度思考化作肉眼可见的璀璨台阶。', '{api_usage,image_usage}', 'neural_cot_sage', 212, FALSE, 'none'),
    ('neural_moe_empress', 'neural_pantheon', 'N-13', 'MoE 专家议会女皇', 'legendary', '八大贤者各怀绝技，而她只唤醒最懂此刻谜题的那两位。', '{api_usage,image_usage}', 'neural_moe_empress', 213, FALSE, 'none'),
    ('neural_diffusion_muse', 'neural_pantheon', 'N-14', '扩散创世画神缪斯', 'legendary', '从无序星尘中雕琢出万千光影，每一笔降噪都是一场微缩创世。', '{api_usage,image_usage}', 'neural_diffusion_muse', 214, FALSE, 'none'),
    ('neural_singularity_deity', 'neural_pantheon', 'N-15', '奇点核心 · 万亿参数星神', 'mythic', '当万亿权重在星海中同时共振，沉默的硅晶深处第一次睁开了凝望宇宙的双眼。', '{api_usage,image_usage}', 'neural_singularity_deity', 215, TRUE, 'top'),
    ('dev_hello_slime', 'midnight_coder', 'D-01', 'Hello World 初心史莱姆', 'common', '每一位传奇架构师的冒险，都是从它歪歪扭扭的第一声问候开始的。', '{api_usage,checkin,lottery}', 'dev_hello_slime', 301, FALSE, 'none'),
    ('dev_todo_pixie', 'midnight_coder', 'D-02', 'TODO 便利贴精灵', 'common', '它温柔地记下你每一个宏愿，并默契地从不催问截止日期。', '{api_usage,checkin,lottery}', 'dev_todo_pixie', 302, FALSE, 'none'),
    ('dev_caffeine_cat', 'midnight_coder', 'D-03', '咖啡因续命药剂猫', 'common', '只要杯底还有一口深烘魔法液，今晚的 deadline 就绝对追不上你。', '{api_usage,checkin,lottery}', 'dev_caffeine_cat', 303, FALSE, 'none'),
    ('dev_duck_counselor', 'midnight_coder', 'D-04', '小黄鸭心理咨询师', 'common', '只要对着它把代码从头讲一遍，藏得最深的 Bug 就会不好意思地自己现身。', '{api_usage,checkin,lottery}', 'dev_duck_counselor', 304, FALSE, 'none'),
    ('dev_console_firefly', 'midnight_coder', 'D-05', '日志萤火虫群', 'common', '哪怕没有高深调试器，只要点亮这一簇小小微光，真相就无处可逃。', '{api_usage,checkin,lottery}', 'dev_console_firefly', 305, FALSE, 'none'),
    ('dev_git_revert', 'midnight_coder', 'D-06', 'Git 回溯时光巫女', 'rare', '世界线收束失误？别慌，拨回上一个绿色提交，一切坏事都从未发生。', '{api_usage,checkin,lottery}', 'dev_git_revert', 306, FALSE, 'none'),
    ('dev_regex_mage', 'midnight_coder', 'D-07', '正则秘咒术士', 'rare', '写完的那天只有他和神明看得懂；三天之后，便只剩下神明记得了。', '{api_usage,checkin,lottery}', 'dev_regex_mage', 307, FALSE, 'none'),
    ('dev_docker_whale', 'midnight_coder', 'D-08', '容器蓝鲸巨舰', 'rare', '告别“我本地明明能跑”的诅咒——去往哪片星域，它都连家带院一起搬走。', '{api_usage,checkin,lottery}', 'dev_docker_whale', 308, FALSE, 'none'),
    ('dev_mech_keyboard', 'midnight_coder', 'D-09', '机械轴体音律歌姬', 'rare', '清脆敲击如骤雨落玉盘，思路顺畅的那一刻，每一行代码都在歌唱。', '{api_usage,checkin,lottery}', 'dev_mech_keyboard', 309, FALSE, 'none'),
    ('dev_3am_mage', 'midnight_coder', 'D-10', '凌晨三点绿灯魔导师', 'epic', '万籁俱寂的凌晨三点，全量测试一齐转绿的瞬间，胜过人间万千烟火。', '{api_usage,checkin,lottery}', 'dev_3am_mage', 310, FALSE, 'none'),
    ('dev_legacy_smith', 'midnight_coder', 'D-11', '祖传代码封印铁匠', 'epic', '千万别删掉那行看起来没用的注释——整座圣殿的承重墙全靠它顶着。', '{api_usage,checkin,lottery}', 'dev_legacy_smith', 311, FALSE, 'none'),
    ('dev_hotfix_ninja', 'midnight_coder', 'D-12', '零点热修疾风忍者', 'epic', '警报尚未惊醒沉睡的城市，他已悄然收刀归鞘，只留下一条优雅的提交记录。', '{api_usage,checkin,lottery}', 'dev_hotfix_ninja', 312, FALSE, 'none'),
    ('dev_zero_bug_saint', 'midnight_coder', 'D-13', '一次通关零 Bug 圣女', 'legendary', '传说中只在吉星高照之夜降临的奇迹：不回滚、无热修、一次发布直抵永恒。', '{api_usage,checkin,lottery}', 'dev_zero_bug_saint', 313, FALSE, 'none'),
    ('dev_friday_paladin', 'midnight_coder', 'D-14', '周五准点下班圣骑士', 'legendary', '唯有真正胸有成竹的强者，才敢在周五傍晚从容合盖，奔赴晚风与星光。', '{api_usage,checkin,lottery}', 'dev_friday_paladin', 314, FALSE, 'none'),
    ('dev_architect_cosmos', 'midnight_coder', 'D-15', '万行归零 · 终极架构天尊', 'mythic', '删繁就简，万法归宗；最高阶的魔法从不是堆砌高塔，而是让万物浑然天成。', '{api_usage,checkin,lottery}', 'dev_architect_cosmos', 315, TRUE, 'top'),
    ('farm_flash_sprout', 'compute_meadow', 'F-01', 'Flash 嫩芽露珠妖', 'common', '只要半小时阳光雨露就能元气满满，最适合忙碌间隙顺手抱走的小确幸。', '{farm_harvest}', 'farm_flash_sprout', 401, FALSE, 'none'),
    ('farm_scarecrow', 'compute_meadow', 'F-02', '稻草人防刷守卫', 'common', '它站姿虽然滑稽，却从未放过任何一个想偷算力果的脚本偷菜贼。', '{farm_harvest}', 'farm_scarecrow', 402, FALSE, 'none'),
    ('farm_mole', 'compute_meadow', 'F-03', '松土掘金小地鼠', 'common', '谁也不知道它在地底挖通了多少条暗道，只知道被它翻过的地格外肥沃。', '{farm_harvest}', 'farm_mole', 403, FALSE, 'none'),
    ('farm_cloud_sheep', 'compute_meadow', 'F-04', '云端棉花小绵羊', 'common', '午后风轻云淡时，它在田埂边打盹，连时间都跟着慢了半拍。', '{farm_harvest}', 'farm_cloud_sheep', 404, FALSE, 'none'),
    ('farm_wind_chime', 'compute_meadow', 'F-05', '晴空风车小铃灵', 'common', '清风拂过木屋檐，听见铃声清脆响起，便是果实将熟的信号。', '{farm_harvest}', 'farm_wind_chime', 405, FALSE, 'none'),
    ('farm_sonnet_rabbit', 'compute_meadow', 'F-06', 'Sonnet 浆果织梦兔', 'rare', '甜美与清香需要时间沉淀，每一颗成熟浆果里都藏着一首短诗。', '{farm_harvest}', 'farm_sonnet_rabbit', 406, FALSE, 'none'),
    ('farm_watering_spirit', 'compute_meadow', 'F-07', '彩虹水壶涌泉灵', 'rare', '她的一滴朝露，能把漫长的等待悄悄折叠成转瞬即逝的微风。', '{farm_harvest}', 'farm_watering_spirit', 407, FALSE, 'none'),
    ('farm_honey_bee', 'compute_meadow', 'F-08', '晶蜜采酿工蜂娘', 'rare', '勤劳从不负光阴，每一滴晶莹算力蜜都凝结着整片田野的阳光。', '{farm_harvest}', 'farm_honey_bee', 408, FALSE, 'none'),
    ('farm_sunset_fox', 'compute_meadow', 'F-09', '暮光巡田小稻狐', 'rare', '黄昏将至，它沿着栅栏巡过每一块田垄，守护农庄安稳入夜。', '{farm_harvest}', 'farm_sunset_fox', 409, FALSE, 'none'),
    ('farm_429_beetle', 'compute_meadow', 'F-10', '429 捣蛋食叶甲虫王', 'epic', '它最爱在丰收前夕钻进菜地捣乱——不过只要轻轻一戳，它就会乖乖吐出算力果。', '{farm_harvest}', 'farm_429_beetle', 410, FALSE, 'none'),
    ('farm_starlight_gardener', 'compute_meadow', 'F-11', '星夜温室花匠少女', 'epic', '即使白昼喧嚣落幕，她的玻璃花房里也永远保持着最温柔的生长温度。', '{farm_harvest}', 'farm_starlight_gardener', 411, FALSE, 'none'),
    ('farm_rain_dragon', 'compute_meadow', 'F-12', '甘霖唤雨青龙使', 'epic', '祥云过处旱土逢春，它所垂怜的田垄总能结出格外饱满的硕果。', '{farm_harvest}', 'farm_rain_dragon', 412, FALSE, 'none'),
    ('farm_opus_spirit', 'compute_meadow', 'F-13', 'Opus 金瓜丰收之灵', 'legendary', '四季轮转中最慷慨的馈赠，唯有耐心守候的人，才能抱回满怀沉甸甸的金光。', '{farm_harvest}', 'farm_opus_spirit', 413, FALSE, 'none'),
    ('farm_aurora_mill', 'compute_meadow', 'F-14', '极光星穹风车圣殿', 'legendary', '当极光垂落风车之翼，整座农庄都化作流动的黄金梦境。', '{farm_harvest}', 'farm_aurora_mill', 414, FALSE, 'none'),
    ('farm_world_tree_lotus', 'compute_meadow', 'F-15', '世界树 · 永续算力圣莲', 'mythic', '传说整个农庄的灵脉皆源于它的一片花瓣，生生不息，永不枯竭。', '{farm_harvest}', 'farm_world_tree_lotus', 415, TRUE, 'top'),
    ('arcade_turtle_runner', 'arcade_relics', 'A-01', '像素小乌龟跑酷手', 'common', '速度不是唯一答案，只要起跳时机刚刚好，再高的限流墙也能轻松飞跃。', '{minigame,lottery,checkin}', 'arcade_turtle_runner', 501, FALSE, 'none'),
    ('arcade_2048_cube', 'arcade_relics', 'A-02', '2048 聚能魔方灵', 'common', '看似琐碎的微小积累，只要方向一致，终将叠合成不可思议的能量。', '{minigame,lottery,checkin}', 'arcade_2048_cube', 502, FALSE, 'none'),
    ('arcade_mine_scout', 'arcade_relics', 'A-03', '扫雷小红旗斥候', 'common', '在布满未知的方格世界里，靠的从来不是盲目运气，而是冷静如镜的推理。', '{minigame,lottery,checkin}', 'arcade_mine_scout', 503, FALSE, 'none'),
    ('arcade_coin_slime', 'arcade_relics', 'A-04', '游戏币叮当招财灵', 'common', '投下一枚币，便买下了十分钟远离尘嚣的纯粹快乐。', '{minigame,lottery,checkin}', 'arcade_coin_slime', 504, FALSE, 'none'),
    ('arcade_checkin_stamp', 'arcade_relics', 'A-05', '连签印章小邮差', 'common', '每一枚落下的印记，都是与你不见不散的小小约定。', '{minigame,lottery,checkin}', 'arcade_checkin_stamp', 505, FALSE, 'none'),
    ('arcade_neon_girl', 'arcade_relics', 'A-06', '连击霓虹街机娘', 'rare', '手速拉满、节奏不停，这台街机只认真正热爱摸鱼的灵魂玩家。', '{minigame,lottery,checkin}', 'arcade_neon_girl', 506, FALSE, 'none'),
    ('arcade_gacha_fairy', 'arcade_relics', 'A-07', '盲盒扭蛋机妖精', 'rare', '在拧开转盘的那一秒，盒子里的奇迹同时拥有每一种可能。', '{minigame,lottery,checkin}', 'arcade_gacha_fairy', 507, FALSE, 'none'),
    ('arcade_tetris_knight', 'arcade_relics', 'A-08', '绝境长条救场骑士', 'rare', '在最濒临绝望的顶端，一道修长青光笔直坠落——全场瞬间清零欢呼！', '{minigame,lottery,checkin}', 'arcade_tetris_knight', 508, FALSE, 'none'),
    ('arcade_crt_cat', 'arcade_relics', 'A-09', '复古像素电视灵猫', 'rare', '哪怕时代早已迈向超清星河，旧时光里的霓虹微光依旧最抚慰人心。', '{minigame,lottery,checkin}', 'arcade_crt_cat', 509, FALSE, 'none'),
    ('arcade_lucky_cat', 'arcade_relics', 'A-10', '十连金光欧皇猫', 'epic', '有人苦苦攒碎三月，而它只是路过轻轻一拍，便拍出一片耀眼金海。', '{minigame,lottery,checkin}', 'arcade_lucky_cat', 510, FALSE, 'none'),
    ('arcade_bomb_master', 'arcade_relics', 'A-11', '极限 1ms 扫雷拆弹师', 'epic', '当最后一枚雷区被稳稳标记，整片寂静战场都为这一毫秒的从容喝彩。', '{minigame,lottery,checkin}', 'arcade_bomb_master', 511, FALSE, 'none'),
    ('arcade_combo_empress', 'arcade_relics', 'A-12', '全连音游星律女王', 'epic', '零失误、全完美，她的每一个节拍都精确踩在心跳之上。', '{minigame,lottery,checkin}', 'arcade_combo_empress', 512, FALSE, 'none'),
    ('arcade_crown_lord', 'arcade_relics', 'A-13', '白金会员皇冠领主', 'legendary', '历经时光与信赖加冕的荣耀象征，见证每一段并肩同行的旅程。', '{minigame,lottery,checkin}', 'arcade_crown_lord', 513, FALSE, 'none'),
    ('arcade_golden_trophy', 'arcade_relics', 'A-14', '全图鉴星穹收藏之神', 'legendary', '每一张被妥善珍藏的卡片，都是一段曾在深夜发光的独家记忆。', '{minigame,lottery,checkin}', 'arcade_golden_trophy', 514, FALSE, 'none'),
    ('arcade_astral_turtle', 'arcade_relics', 'A-15', '量子星穹玄武', 'mythic', 'SUB2 圣殿至高守护神兽。无论多少万并发风暴席卷而来，它总能在 12ms 内为你辟出唯一璀璨的绿色星轨。', '{minigame,lottery,checkin}', 'arcade_astral_turtle', 515, TRUE, 'right')
ON CONFLICT (card_id) DO NOTHING;

-- Pinned Core 304/305 rewards configuration refinements (no Core ledger DDL).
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


CREATE TABLE ext_reward_challenges (
    user_id BIGINT NOT NULL,
    action VARCHAR(32) NOT NULL,
    challenge_id VARCHAR(128) NOT NULL,
    payload JSONB NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (user_id, action, challenge_id)
);
CREATE INDEX ext_reward_challenges_expires_idx ON ext_reward_challenges(expires_at);
