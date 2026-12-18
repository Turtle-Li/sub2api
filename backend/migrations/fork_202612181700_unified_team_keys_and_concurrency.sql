SET LOCAL lock_timeout = '5s';

-- 1. Unified API key wallet routing policy (keeps api_keys.user_id owned by the real user).
CREATE TABLE IF NOT EXISTS api_key_wallet_policies (
    api_key_id   BIGINT PRIMARY KEY,
    billing_mode VARCHAR(32) NOT NULL DEFAULT 'personal'
                 CHECK (billing_mode IN ('personal', 'team', 'team_then_personal')),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_api_key_wallet_policies_team_modes
    ON api_key_wallet_policies (billing_mode)
    WHERE billing_mode <> 'personal';

-- 2. Default per-member team concurrency limit is 5 (effective team concurrency resolves
--    max(member_limit, personal_effective_concurrency) when member_limit > 0, or team pool when 0).
ALTER TABLE team_members
    ALTER COLUMN concurrency_limit SET DEFAULT 5;

-- 3. Smoothly raise existing non-archived teams with base concurrency in (0, 50) to 50.
DO $$
DECLARE
    target RECORD;
BEGIN
    PERFORM set_config('sub2api.team_workspace_mutation', 'team_settings', true);
    PERFORM set_config('sub2api.concurrency_event_kind', 'SET', true);
    PERFORM set_config('sub2api.concurrency_event_target', '50', true);

    FOR target IN
        UPDATE users u
        SET concurrency = 50,
            updated_at = NOW()
        FROM teams t
        WHERE t.principal_user_id = u.id
          AND t.status <> 'archived'
          AND t.deleted_at IS NULL
          AND u.concurrency > 0
          AND u.concurrency < 50
        RETURNING u.id AS principal_user_id, t.id AS team_id
    LOOP
        PERFORM enqueue_auth_cache_invalidation(k.key)
        FROM api_keys k
        WHERE k.deleted_at IS NULL
          AND (
              k.user_id = target.principal_user_id
              OR EXISTS (
                  SELECT 1 FROM team_api_key_bindings b
                  WHERE b.api_key_id = k.id AND b.team_id = target.team_id
              )
          );
    END LOOP;

    PERFORM set_config('sub2api.concurrency_event_target', '', true);
    PERFORM set_config('sub2api.concurrency_event_kind', '', true);
    PERFORM set_config('sub2api.team_workspace_mutation', '', true);
END $$;

-- 4. Keep strict immutability for legacy principal-owned team keys while permitting guarded
--    wallet policy transitions for unified user-owned member keys.
CREATE OR REPLACE FUNCTION guard_team_workspace_identity()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    is_unified_member_key BOOLEAN := FALSE;
BEGIN
    IF TG_TABLE_NAME = 'teams' THEN
        IF TG_OP = 'DELETE' THEN
            IF current_setting('sub2api.team_workspace_mutation', true) IS DISTINCT FROM 'team_delete' THEN
                RAISE EXCEPTION 'teams may only be archived' USING ERRCODE = '23514';
            END IF;
            RETURN OLD;
        END IF;
        IF OLD.id IS DISTINCT FROM NEW.id OR OLD.principal_user_id IS DISTINCT FROM NEW.principal_user_id THEN
            RAISE EXCEPTION 'team identity is immutable' USING ERRCODE = '23514';
        END IF;
    ELSE
        IF current_setting('sub2api.team_key_binding_transition', true) = 'unified_wallet'
           AND OLD.key_scope = 'member'
           AND NEW.key_scope = 'member'
           AND OLD.api_key_id = NEW.api_key_id
           AND OLD.member_user_id IS NOT NULL
           AND NEW.member_user_id = OLD.member_user_id THEN
            SELECT EXISTS (
                SELECT 1
                FROM api_keys k
                WHERE k.id = OLD.api_key_id
                  AND k.user_id = OLD.member_user_id
                  AND NOT EXISTS (SELECT 1 FROM team_principals p WHERE p.user_id = k.user_id)
            ) INTO is_unified_member_key;
        END IF;

        IF NOT is_unified_member_key THEN
            IF OLD.api_key_id IS DISTINCT FROM NEW.api_key_id OR OLD.team_id IS DISTINCT FROM NEW.team_id THEN
                RAISE EXCEPTION 'team key identity is immutable' USING ERRCODE = '23514';
            END IF;
            IF OLD.status = 'revoked' AND NEW.status IS DISTINCT FROM OLD.status THEN
                RAISE EXCEPTION 'revoked team keys cannot be restored' USING ERRCODE = '23514';
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

-- 5. Auth cache invalidation triggers for unified key wallet policies and team/member/user changes.
CREATE OR REPLACE FUNCTION enqueue_api_key_wallet_policy_auth_cache_invalidation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    target_key_id BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        target_key_id := OLD.api_key_id;
    ELSE
        target_key_id := NEW.api_key_id;
    END IF;
    PERFORM enqueue_auth_cache_invalidation(k.key)
    FROM api_keys k
    WHERE k.id = target_key_id AND k.deleted_at IS NULL;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_api_key_wallet_policies_auth_cache_invalidate ON api_key_wallet_policies;
CREATE TRIGGER trg_api_key_wallet_policies_auth_cache_invalidate
AFTER INSERT OR UPDATE OR DELETE ON api_key_wallet_policies
FOR EACH ROW EXECUTE FUNCTION enqueue_api_key_wallet_policy_auth_cache_invalidation();

CREATE OR REPLACE FUNCTION enqueue_team_workspace_auth_cache_invalidation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    target RECORD;
BEGIN
    IF TG_TABLE_NAME = 'teams' THEN
        FOR target IN
            SELECT DISTINCT k.key
            FROM api_keys k
            WHERE k.deleted_at IS NULL
              AND (
                  EXISTS (SELECT 1 FROM team_api_key_bindings b WHERE b.api_key_id = k.id AND b.team_id = NEW.id)
                  OR EXISTS (
                      SELECT 1
                      FROM team_members m
                      JOIN api_key_wallet_policies wp ON wp.api_key_id = k.id
                      WHERE m.team_id = NEW.id AND m.user_id = k.user_id AND wp.billing_mode <> 'personal'
                  )
              )
        LOOP
            PERFORM enqueue_auth_cache_invalidation(target.key);
        END LOOP;
    ELSIF TG_TABLE_NAME = 'team_members' THEN
        FOR target IN
            SELECT DISTINCT k.key
            FROM api_keys k
            WHERE k.deleted_at IS NULL
              AND (
                  EXISTS (
                      SELECT 1 FROM team_api_key_bindings b
                      WHERE b.api_key_id = k.id AND b.team_id = NEW.team_id AND b.member_user_id = NEW.user_id
                  )
                  OR (
                      k.user_id = NEW.user_id
                      AND EXISTS (
                          SELECT 1 FROM api_key_wallet_policies wp
                          WHERE wp.api_key_id = k.id AND wp.billing_mode <> 'personal'
                      )
                  )
              )
        LOOP
            PERFORM enqueue_auth_cache_invalidation(target.key);
        END LOOP;
    ELSIF TG_TABLE_NAME = 'team_api_key_bindings' THEN
        IF TG_OP = 'DELETE' THEN
            PERFORM enqueue_auth_cache_invalidation(k.key) FROM api_keys k WHERE k.id = OLD.api_key_id;
            RETURN OLD;
        END IF;
        PERFORM enqueue_auth_cache_invalidation(k.key) FROM api_keys k WHERE k.id = NEW.api_key_id;
    ELSIF TG_TABLE_NAME = 'team_projects' THEN
        FOR target IN SELECT k.key FROM team_api_key_bindings b JOIN api_keys k ON k.id = b.api_key_id
            WHERE b.team_id = NEW.team_id AND k.deleted_at IS NULL
              AND (b.default_project_id = NEW.id OR b.allowed_project_ids @> jsonb_build_array(NEW.id))
        LOOP
            PERFORM enqueue_auth_cache_invalidation(target.key);
        END LOOP;
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION enqueue_team_member_user_auth_cache_invalidation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE'
        AND OLD.status IS NOT DISTINCT FROM NEW.status
        AND OLD.deleted_at IS NOT DISTINCT FROM NEW.deleted_at
        AND OLD.concurrency IS NOT DISTINCT FROM NEW.concurrency
        AND OLD.rpm_limit IS NOT DISTINCT FROM NEW.rpm_limit THEN
        RETURN NEW;
    END IF;
    PERFORM enqueue_auth_cache_invalidation(k.key)
    FROM team_api_key_bindings b JOIN api_keys k ON k.id = b.api_key_id
    WHERE b.member_user_id = OLD.id AND k.deleted_at IS NULL;
    PERFORM enqueue_auth_cache_invalidation(k.key)
    FROM api_keys k
    JOIN api_key_wallet_policies wp ON wp.api_key_id = k.id
    WHERE k.user_id = OLD.id AND k.deleted_at IS NULL AND wp.billing_mode <> 'personal';
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_users_team_member_auth_cache_invalidate ON users;
CREATE TRIGGER trg_users_team_member_auth_cache_invalidate
AFTER UPDATE OF status, deleted_at, concurrency, rpm_limit OR DELETE ON users
FOR EACH ROW EXECUTE FUNCTION enqueue_team_member_user_auth_cache_invalidation();

-- 6. Allow unified user-owned member keys inside virtual_bundle_path_authorized.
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
            JOIN api_keys k ON k.id=b.api_key_id AND (k.user_id=t.principal_user_id OR (b.key_scope='member' AND k.user_id=b.member_user_id))
            JOIN users principal ON principal.id=t.principal_user_id AND principal.status='active' AND principal.deleted_at IS NULL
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
