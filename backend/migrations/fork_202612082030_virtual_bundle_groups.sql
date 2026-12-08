SET LOCAL lock_timeout = '5s';

-- 1. 站点蓝绿门控与嵌套上限配置
INSERT INTO settings (key, value, updated_at)
VALUES
    ('virtual_bundle_groups_enabled', 'false', NOW()),
    ('virtual_bundle_max_depth', '2', NOW())
ON CONFLICT (key) DO NOTHING;

-- 2. 虚拟集合分组主侧表（group_id 关联 groups.id；虚拟组不挂账号、不设价卡）
CREATE TABLE IF NOT EXISTS group_bundles (
    group_id           BIGINT PRIMARY KEY REFERENCES groups(id),
    tier               VARCHAR(16) NOT NULL DEFAULT 'scenario_l2'
                       CHECK (tier IN ('domain_l1', 'scenario_l2')),
    template_code      VARCHAR(64) NOT NULL DEFAULT '',
    state              VARCHAR(16) NOT NULL DEFAULT 'draft'
                       CHECK (state IN ('draft', 'published', 'disabled')),
    published_revision BIGINT NOT NULL DEFAULT 0 CHECK (published_revision >= 0),
    allow_team         BOOLEAN NOT NULL DEFAULT TRUE,
    capabilities_cache JSONB NOT NULL DEFAULT '[]'::jsonb,
    published_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_group_bundles_state
    ON group_bundles (state);

-- 3. 虚拟集合分组路由边（支持草稿编辑 revision=0 与已发布快照 revision=published_revision）
CREATE TABLE IF NOT EXISTS group_bundle_routes (
    id                BIGSERIAL PRIMARY KEY,
    bundle_group_id   BIGINT NOT NULL REFERENCES group_bundles(group_id) ON DELETE CASCADE,
    revision          BIGINT NOT NULL DEFAULT 0 CHECK (revision >= 0),
    slot_key          VARCHAR(64) NOT NULL DEFAULT '',
    capability_domain VARCHAR(24) NOT NULL
                      CHECK (capability_domain IN ('chat', 'image', 'video', 'tts', 'stt', 'bgm')),
    endpoint_scope    VARCHAR(32) NOT NULL DEFAULT 'any'
                      CHECK (endpoint_scope IN (
                          'any', 'responses', 'messages', 'chat_completions', 'embeddings',
                          'gemini', 'images_realtime', 'images_batch', 'videos',
                          'audio_speech', 'audio_transcriptions', 'audio_music'
                      )),
    model_match_type  VARCHAR(16) NOT NULL DEFAULT 'any'
                      CHECK (model_match_type IN ('any', 'exact', 'prefix')),
    model_pattern     VARCHAR(128) NOT NULL DEFAULT '',
    target_group_id   BIGINT NOT NULL REFERENCES groups(id),
    priority          INT NOT NULL DEFAULT 100 CHECK (priority >= 0 AND priority <= 100000),
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (bundle_group_id <> target_group_id)
);

CREATE INDEX IF NOT EXISTS idx_group_bundle_routes_bundle_rev
    ON group_bundle_routes (bundle_group_id, revision, capability_domain, priority, id);
CREATE INDEX IF NOT EXISTS idx_group_bundle_routes_target
    ON group_bundle_routes (target_group_id, revision);

-- 4. API Key 级可选能力裁剪（空/无记录 = 继承集合全部能力）
CREATE TABLE IF NOT EXISTS api_key_capability_scopes (
    api_key_id           BIGINT PRIMARY KEY REFERENCES api_keys(id) ON DELETE CASCADE,
    allowed_capabilities JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 5. 后台可编辑的客户端模型过滤规则表
CREATE TABLE IF NOT EXISTS bundle_client_model_profiles (
    id             BIGSERIAL PRIMARY KEY,
    code           VARCHAR(64) NOT NULL UNIQUE,
    name           VARCHAR(120) NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    is_builtin     BOOLEAN NOT NULL DEFAULT FALSE,
    priority       INT NOT NULL DEFAULT 100 CHECK (priority >= 0 AND priority <= 100000),
    match_rules    JSONB NOT NULL DEFAULT '{}'::jsonb,
    filter_policy  JSONB NOT NULL DEFAULT '{}'::jsonb,
    revision       BIGINT NOT NULL DEFAULT 1,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_bundle_client_profiles_enabled_prio
    ON bundle_client_model_profiles (enabled, priority, id);

-- 预置默认客户端过滤规则（幂等 seed）
INSERT INTO bundle_client_model_profiles
    (code, name, description, enabled, is_builtin, priority, match_rules, filter_policy)
VALUES
(
    'codex',
    'Codex CLI / IDE',
    '自动识别官方 Codex 客户端及 /backend-api/codex/models，仅展示兼容 Responses 协议的对话与编程模型，隐藏媒体模型。',
    TRUE,
    TRUE,
    10,
    '{"paths":["/backend-api/codex/models"],"query_params":[],"user_agent_prefixes":["codex_cli_rs/","codex_vscode/","codex-tui/","codex/"],"originator_values":["codex_cli_rs","codex_vscode"],"header_equals":[]}'::jsonb,
    '{"allowed_capabilities":["chat"],"allowed_protocols":["responses"],"model_include_patterns":[],"model_exclude_patterns":[],"response_format":"codex_manifest"}'::jsonb
),
(
    'claude_code',
    'Claude Code',
    '通过严格 claude-cli UA 识别 Claude Code 客户端，仅展示兼容 Anthropic Messages 协议的对话模型，不误伤普通 Anthropic SDK。',
    TRUE,
    TRUE,
    20,
    '{"paths":[],"query_params":[],"user_agent_prefixes":["claude-cli/"],"originator_values":[],"header_equals":[]}'::jsonb,
    '{"allowed_capabilities":["chat"],"allowed_protocols":["messages"],"model_include_patterns":[],"model_exclude_patterns":[],"response_format":"openai_list"}'::jsonb
),
(
    'cursor_ide',
    'Cursor / 对话 IDE 示例',
    '默认禁用的可扩展规则示例：启用后在 Cursor 中拉取模型仅展示对话模型，不影响通过 Skill 调媒体 API。',
    FALSE,
    TRUE,
    40,
    '{"paths":[],"query_params":[],"user_agent_prefixes":["Cursor/"],"originator_values":[],"header_equals":[]}'::jsonb,
    '{"allowed_capabilities":["chat"],"allowed_protocols":["chat_completions","responses","messages"],"model_include_patterns":[],"model_exclude_patterns":[],"response_format":"openai_list"}'::jsonb
)
ON CONFLICT (code) DO NOTHING;

-- 6. 审计与持久化媒体任务双组归属增量列（保持向后兼容，可空）
ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT;


ALTER TABLE goodput_video_jobs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT;
ALTER TABLE hiapi_video_jobs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT;
ALTER TABLE muse_studio_video_jobs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT;
ALTER TABLE workbuddy_video_jobs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT;

ALTER TABLE batch_image_jobs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT,
    ADD COLUMN IF NOT EXISTS execution_group_id BIGINT;

CREATE OR REPLACE FUNCTION virtual_bundle_declared_capabilities(entry BIGINT, team_only BOOLEAN DEFAULT FALSE)
RETURNS JSONB LANGUAGE sql STABLE AS $$
    WITH RECURSIVE reachable(id, cap, scope, depth, trail) AS (
        SELECT g.id, NULL::VARCHAR, 'any'::VARCHAR, 1, ARRAY[g.id]
        FROM groups g WHERE g.id=entry AND g.status='active' AND g.deleted_at IS NULL
        UNION ALL
        SELECT r.target_group_id, r.capability_domain,
               CASE WHEN p.scope='any' THEN r.endpoint_scope ELSE p.scope END,
               p.depth+1, p.trail || r.target_group_id
        FROM reachable p
        JOIN group_bundles b ON b.group_id=p.id AND b.state='published' AND (NOT team_only OR b.allow_team)
        JOIN group_bundle_routes r ON r.bundle_group_id=b.group_id AND r.revision=b.published_revision AND r.enabled
        JOIN groups g ON g.id=r.target_group_id AND g.status='active' AND g.deleted_at IS NULL AND g.subscription_type='standard'
        WHERE p.depth < COALESCE((SELECT CASE value WHEN '3' THEN 3 ELSE 2 END FROM settings WHERE key='virtual_bundle_max_depth'),2)
          AND (p.cap IS NULL OR p.cap=r.capability_domain)
          AND (p.scope='any' OR r.endpoint_scope='any' OR p.scope=r.endpoint_scope)
          AND NOT r.target_group_id=ANY(p.trail)
    )
    SELECT COALESCE(jsonb_agg(cap ORDER BY cap),'[]'::JSONB) FROM (
        SELECT DISTINCT p.cap FROM reachable p
        WHERE p.cap IS NOT NULL AND p.cap <> 'bgm' AND NOT EXISTS(SELECT FROM group_bundles b WHERE b.group_id=p.id)
    ) caps;
$$;

CREATE OR REPLACE FUNCTION guard_virtual_bundle_key_binding() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE b group_bundles%ROWTYPE;
BEGIN
    IF TG_OP='UPDATE' AND NEW.group_id IS NOT DISTINCT FROM OLD.group_id AND NEW.key=OLD.key
       AND (NEW.status<>'active' OR NEW.status=OLD.status) THEN RETURN NEW; END IF;
    SELECT * INTO b FROM group_bundles WHERE group_id=NEW.group_id FOR SHARE;
    IF FOUND AND (b.state<>'published' OR NOT COALESCE((SELECT value='true' FROM settings WHERE key='virtual_bundle_groups_enabled'),false)
       OR (NEW.key LIKE 'sk-team-%' AND NOT b.allow_team)) THEN
        RAISE EXCEPTION 'Virtual bundle is not available' USING ERRCODE='23514', CONSTRAINT='virtual_bundle_key_binding';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS virtual_bundle_key_binding ON api_keys;
CREATE TRIGGER virtual_bundle_key_binding BEFORE INSERT OR UPDATE OF group_id,key,status ON api_keys
FOR EACH ROW EXECUTE FUNCTION guard_virtual_bundle_key_binding();

CREATE OR REPLACE FUNCTION clear_virtual_bundle_key_scope() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM api_key_capability_scopes WHERE api_key_id=NEW.id;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS virtual_bundle_key_scope_rebind ON api_keys;
CREATE TRIGGER virtual_bundle_key_scope_rebind AFTER UPDATE OF group_id ON api_keys
FOR EACH ROW WHEN (OLD.group_id IS DISTINCT FROM NEW.group_id) EXECUTE FUNCTION clear_virtual_bundle_key_scope();

CREATE OR REPLACE FUNCTION guard_virtual_bundle_key_scope() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE entry BIGINT; team_only BOOLEAN;
BEGIN
    SELECT group_id, key LIKE 'sk-team-%' INTO entry, team_only FROM api_keys WHERE id=NEW.api_key_id FOR NO KEY UPDATE;
    IF jsonb_typeof(NEW.allowed_capabilities)<>'array' OR
       NOT virtual_bundle_declared_capabilities(entry,team_only) @> NEW.allowed_capabilities THEN
        RAISE EXCEPTION 'Capability is not granted by the bundle' USING ERRCODE='23514', CONSTRAINT='virtual_bundle_key_scope';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS virtual_bundle_key_scope ON api_key_capability_scopes;
CREATE TRIGGER virtual_bundle_key_scope BEFORE INSERT OR UPDATE ON api_key_capability_scopes
FOR EACH ROW EXECUTE FUNCTION guard_virtual_bundle_key_scope();

CREATE OR REPLACE FUNCTION guard_virtual_bundle_account_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS(SELECT FROM group_bundles WHERE group_id=NEW.group_id) THEN
        RAISE EXCEPTION 'Accounts cannot be bound directly to a bundle' USING ERRCODE='23514', CONSTRAINT='virtual_bundle_no_accounts';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS virtual_bundle_no_accounts ON account_groups;
CREATE TRIGGER virtual_bundle_no_accounts BEFORE INSERT OR UPDATE OF group_id ON account_groups
FOR EACH ROW EXECUTE FUNCTION guard_virtual_bundle_account_binding();

-- Lock before a subscription-type statement obtains row locks. This keeps
-- standard group updates in the same serialization order as Bundle graph writes.
CREATE OR REPLACE FUNCTION lock_virtual_bundle_group_subscription() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(x'5355423242554e44'::bit(64)::bigint);
    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS virtual_bundle_group_subscription_lock ON groups;
CREATE TRIGGER virtual_bundle_group_subscription_lock BEFORE UPDATE OF subscription_type ON groups
FOR EACH STATEMENT EXECUTE FUNCTION lock_virtual_bundle_group_subscription();

CREATE OR REPLACE FUNCTION guard_virtual_bundle_depth_setting() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.key<>'virtual_bundle_max_depth' OR NEW.value=OLD.value THEN RETURN NEW; END IF;
    PERFORM pg_advisory_xact_lock(x'5355423242554e44'::bit(64)::bigint);
    IF NEW.value NOT IN ('2','3') OR (NEW.value='2' AND EXISTS (
        SELECT FROM group_bundles parent
        JOIN group_bundle_routes edge ON edge.bundle_group_id=parent.group_id AND edge.enabled
            AND edge.revision IN (0,parent.published_revision)
        JOIN group_bundles child ON child.group_id=edge.target_group_id
        JOIN group_bundle_routes child_edge ON child_edge.bundle_group_id=child.group_id AND child_edge.enabled
            AND child_edge.revision IN (0,child.published_revision)
    )) THEN
        RAISE EXCEPTION 'Published or draft Bundle routes exceed the requested depth' USING ERRCODE='23514', CONSTRAINT='virtual_bundle_max_depth';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS virtual_bundle_depth_setting ON settings;
CREATE TRIGGER virtual_bundle_depth_setting BEFORE UPDATE OF value ON settings
FOR EACH ROW WHEN (OLD.key='virtual_bundle_max_depth') EXECUTE FUNCTION guard_virtual_bundle_depth_setting();

CREATE OR REPLACE FUNCTION guard_virtual_bundle_group_edit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.subscription_type<>'standard' AND (EXISTS(SELECT FROM group_bundles WHERE group_id=NEW.id)
       OR EXISTS(SELECT FROM group_bundle_routes r JOIN group_bundles b ON b.group_id=r.bundle_group_id
                 WHERE r.target_group_id=NEW.id AND r.enabled AND r.revision IN (0,b.published_revision))) THEN
        RAISE EXCEPTION 'Subscription groups cannot be used in a bundle' USING ERRCODE='23514', CONSTRAINT='virtual_bundle_no_subscription';
    END IF;
    IF EXISTS(SELECT FROM group_bundles WHERE group_id=NEW.id) AND
       (NEW.platform IS DISTINCT FROM OLD.platform OR NEW.model_pricing IS DISTINCT FROM OLD.model_pricing OR
        NEW.models_list_config IS DISTINCT FROM OLD.models_list_config OR NEW.rate_multiplier IS DISTINCT FROM OLD.rate_multiplier OR
        NEW.fallback_group_id IS DISTINCT FROM OLD.fallback_group_id OR
        NEW.fallback_group_id_on_invalid_request IS DISTINCT FROM OLD.fallback_group_id_on_invalid_request) THEN
        RAISE EXCEPTION 'Bundle pricing, platform and fallback are inherited from its routes' USING ERRCODE='23514', CONSTRAINT='virtual_bundle_inherited_group_config';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS virtual_bundle_group_edit ON groups;
CREATE TRIGGER virtual_bundle_group_edit BEFORE UPDATE ON groups FOR EACH ROW
EXECUTE FUNCTION guard_virtual_bundle_group_edit();

-- Funding uses this exact request-owned chain; a different route or a newer
-- published revision cannot silently authorize an in-flight reservation.
CREATE OR REPLACE FUNCTION virtual_bundle_path_authorized(
    entry_id BIGINT, leaf_id BIGINT, key_id BIGINT, route_ids BIGINT[], revisions BIGINT[],
    capability TEXT, endpoint TEXT, requested_model TEXT, team_only BOOLEAN
) RETURNS BOOLEAN LANGUAGE sql STABLE AS $$
    WITH selected AS (
        SELECT x.pos,r.bundle_group_id,r.target_group_id
        FROM unnest(route_ids,revisions) WITH ORDINALITY AS x(route_id,revision,pos)
        JOIN group_bundle_routes r ON r.id=x.route_id AND r.revision=x.revision AND r.enabled
        JOIN group_bundles b ON b.group_id=r.bundle_group_id AND b.published_revision=r.revision
         AND b.state='published' AND (NOT team_only OR b.allow_team)
        JOIN groups g ON g.id=b.group_id AND g.status='active' AND g.deleted_at IS NULL AND g.subscription_type='standard'
        WHERE r.capability_domain=capability AND r.endpoint_scope IN ('any',endpoint)
         AND (r.model_match_type='any' OR r.model_match_type='exact' AND r.model_pattern=requested_model
              OR r.model_match_type='prefix' AND starts_with(requested_model,r.model_pattern))
    ), connected AS (
        SELECT bundle_group_id,target_group_id,pos,lag(target_group_id,1,entry_id) OVER (ORDER BY pos) AS previous_target
        FROM selected
    )
    SELECT COALESCE((SELECT value='true' FROM settings WHERE key='virtual_bundle_groups_enabled'),false)
      AND cardinality(route_ids)=cardinality(revisions)
      AND cardinality(route_ids) BETWEEN 1 AND COALESCE((SELECT CASE value WHEN '3' THEN 2 ELSE 1 END FROM settings WHERE key='virtual_bundle_max_depth'),1)
      AND (SELECT count(*)=cardinality(route_ids) AND bool_and(bundle_group_id=previous_target) FROM connected)
      AND EXISTS(SELECT FROM selected WHERE pos=cardinality(route_ids) AND target_group_id=leaf_id)
      AND EXISTS(SELECT FROM groups g WHERE g.id=leaf_id AND g.status='active' AND g.deleted_at IS NULL AND g.subscription_type='standard')
      AND NOT EXISTS(SELECT FROM group_bundles WHERE group_id=leaf_id)
      AND EXISTS(SELECT FROM api_keys k WHERE k.id=key_id AND k.group_id=entry_id AND k.deleted_at IS NULL AND k.status='active'
                 AND (k.expires_at IS NULL OR k.expires_at>statement_timestamp()))
      AND (NOT team_only OR (endpoint NOT IN ('images_batch','videos') AND EXISTS (
            SELECT 1 FROM team_api_key_bindings b
            JOIN teams t ON t.id=b.team_id AND t.status='active' AND t.deleted_at IS NULL
            JOIN api_keys k ON k.id=b.api_key_id AND k.user_id=t.principal_user_id
            JOIN users principal ON principal.id=k.user_id AND principal.status='active' AND principal.deleted_at IS NULL
            LEFT JOIN team_members m ON m.team_id=t.id AND m.user_id=b.member_user_id AND m.status='active'
            LEFT JOIN users actor ON actor.id=m.user_id AND actor.status='active' AND actor.deleted_at IS NULL
            WHERE b.api_key_id=key_id AND b.status='active'
              AND (t.allowed_group_ids='[]'::jsonb OR t.allowed_group_ids @> jsonb_build_array(entry_id))
              AND (t.allowed_models='[]'::jsonb OR t.allowed_models ? requested_model)
              AND (b.allowed_models='[]'::jsonb OR b.allowed_models ? requested_model)
              AND (b.key_scope='service' OR (b.key_scope='member' AND actor.id IS NOT NULL
                AND (m.allowed_group_ids='[]'::jsonb OR m.allowed_group_ids @> jsonb_build_array(entry_id))
                AND (m.allowed_models='[]'::jsonb OR m.allowed_models ? requested_model)))
      )))
      AND NOT EXISTS(SELECT FROM api_key_capability_scopes s WHERE s.api_key_id=key_id AND s.allowed_capabilities<>'[]'::jsonb AND NOT s.allowed_capabilities ? capability)
      AND NOT COALESCE((SELECT value::jsonb->capability->lower(btrim(requested_model))->'disabled'='true'::jsonb FROM settings
                        WHERE key='media_studio_model_policy' AND btrim(value)<>'') AND capability IN ('image','video'),false);
$$;
