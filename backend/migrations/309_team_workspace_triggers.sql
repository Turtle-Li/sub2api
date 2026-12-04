SET LOCAL lock_timeout = '5s';

CREATE OR REPLACE FUNCTION enqueue_team_workspace_auth_cache_invalidation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    target RECORD;
BEGIN
    IF TG_TABLE_NAME = 'teams' THEN
        FOR target IN SELECT k.key FROM team_api_key_bindings b JOIN api_keys k ON k.id = b.api_key_id
            WHERE b.team_id = NEW.id AND k.deleted_at IS NULL
        LOOP
            PERFORM enqueue_auth_cache_invalidation(target.key);
        END LOOP;
    ELSIF TG_TABLE_NAME = 'team_members' THEN
        FOR target IN SELECT k.key FROM team_api_key_bindings b JOIN api_keys k ON k.id = b.api_key_id
            WHERE b.team_id = NEW.team_id AND b.member_user_id = NEW.user_id AND k.deleted_at IS NULL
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

DROP TRIGGER IF EXISTS trg_teams_auth_cache_invalidate ON teams;
CREATE TRIGGER trg_teams_auth_cache_invalidate
AFTER UPDATE OF status, deleted_at, owner_user_id, billing_timezone, pending_billing_timezone, timezone_effective_at,
    daily_budget_cap, monthly_budget_cap, alert_threshold_pct, low_balance_alert_threshold, allowed_group_ids, allowed_models ON teams
FOR EACH ROW WHEN (
    ROW(OLD.status, OLD.deleted_at, OLD.owner_user_id, OLD.billing_timezone, OLD.pending_billing_timezone, OLD.timezone_effective_at,
        OLD.daily_budget_cap, OLD.monthly_budget_cap, OLD.alert_threshold_pct, OLD.low_balance_alert_threshold, OLD.allowed_group_ids, OLD.allowed_models)
    IS DISTINCT FROM
    ROW(NEW.status, NEW.deleted_at, NEW.owner_user_id, NEW.billing_timezone, NEW.pending_billing_timezone, NEW.timezone_effective_at,
        NEW.daily_budget_cap, NEW.monthly_budget_cap, NEW.alert_threshold_pct, NEW.low_balance_alert_threshold, NEW.allowed_group_ids, NEW.allowed_models)
) EXECUTE FUNCTION enqueue_team_workspace_auth_cache_invalidation();

DROP TRIGGER IF EXISTS trg_team_members_auth_cache_invalidate ON team_members;
CREATE TRIGGER trg_team_members_auth_cache_invalidate
AFTER UPDATE OF status, role, daily_budget_cap, monthly_budget_cap, alert_threshold_pct, concurrency_limit,
    rpm_limit, allowed_group_ids, allowed_models ON team_members
FOR EACH ROW WHEN (
    ROW(OLD.status, OLD.role, OLD.daily_budget_cap, OLD.monthly_budget_cap, OLD.alert_threshold_pct, OLD.concurrency_limit,
        OLD.rpm_limit, OLD.allowed_group_ids, OLD.allowed_models)
    IS DISTINCT FROM
    ROW(NEW.status, NEW.role, NEW.daily_budget_cap, NEW.monthly_budget_cap, NEW.alert_threshold_pct, NEW.concurrency_limit,
        NEW.rpm_limit, NEW.allowed_group_ids, NEW.allowed_models)
) EXECUTE FUNCTION enqueue_team_workspace_auth_cache_invalidation();

DROP TRIGGER IF EXISTS trg_team_key_bindings_auth_cache_invalidate ON team_api_key_bindings;
CREATE TRIGGER trg_team_key_bindings_auth_cache_invalidate
AFTER UPDATE OF status, member_user_id, key_scope, default_project_id, allowed_project_ids, allow_header_project_override,
    daily_budget_cap, monthly_budget_cap, alert_threshold_pct, concurrency_limit, rpm_limit, allowed_models ON team_api_key_bindings
FOR EACH ROW WHEN (
    ROW(OLD.status, OLD.member_user_id, OLD.key_scope, OLD.default_project_id, OLD.allowed_project_ids, OLD.allow_header_project_override,
        OLD.daily_budget_cap, OLD.monthly_budget_cap, OLD.alert_threshold_pct, OLD.concurrency_limit, OLD.rpm_limit, OLD.allowed_models)
    IS DISTINCT FROM
    ROW(NEW.status, NEW.member_user_id, NEW.key_scope, NEW.default_project_id, NEW.allowed_project_ids, NEW.allow_header_project_override,
        NEW.daily_budget_cap, NEW.monthly_budget_cap, NEW.alert_threshold_pct, NEW.concurrency_limit, NEW.rpm_limit, NEW.allowed_models)
) EXECUTE FUNCTION enqueue_team_workspace_auth_cache_invalidation();

DROP TRIGGER IF EXISTS trg_team_key_bindings_auth_cache_delete ON team_api_key_bindings;
CREATE TRIGGER trg_team_key_bindings_auth_cache_delete AFTER DELETE ON team_api_key_bindings
FOR EACH ROW EXECUTE FUNCTION enqueue_team_workspace_auth_cache_invalidation();

DROP TRIGGER IF EXISTS trg_team_projects_auth_cache_invalidate ON team_projects;
CREATE TRIGGER trg_team_projects_auth_cache_invalidate
AFTER UPDATE OF status, code, cost_center, daily_budget_cap, monthly_budget_cap, alert_threshold_pct ON team_projects
FOR EACH ROW WHEN (
    ROW(OLD.status, OLD.code, OLD.cost_center, OLD.daily_budget_cap, OLD.monthly_budget_cap, OLD.alert_threshold_pct)
    IS DISTINCT FROM
    ROW(NEW.status, NEW.code, NEW.cost_center, NEW.daily_budget_cap, NEW.monthly_budget_cap, NEW.alert_threshold_pct)
) EXECUTE FUNCTION enqueue_team_workspace_auth_cache_invalidation();

CREATE OR REPLACE FUNCTION enqueue_team_member_user_auth_cache_invalidation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.status IS NOT DISTINCT FROM NEW.status
        AND OLD.deleted_at IS NOT DISTINCT FROM NEW.deleted_at THEN
        RETURN NEW;
    END IF;
    PERFORM enqueue_auth_cache_invalidation(k.key)
    FROM team_api_key_bindings b JOIN api_keys k ON k.id = b.api_key_id
    WHERE b.member_user_id = OLD.id AND k.deleted_at IS NULL;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;

-- TG_OP is only visible in a trigger function, not in a trigger WHEN expression.
DROP TRIGGER IF EXISTS trg_users_team_member_auth_cache_invalidate ON users;
CREATE TRIGGER trg_users_team_member_auth_cache_invalidate
AFTER UPDATE OF status, deleted_at OR DELETE ON users
FOR EACH ROW EXECUTE FUNCTION enqueue_team_member_user_auth_cache_invalidation();

CREATE OR REPLACE FUNCTION guard_team_workspace_identity()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'teams' THEN
        IF TG_OP = 'DELETE' THEN
            RAISE EXCEPTION 'teams may only be archived' USING ERRCODE = '23514';
        END IF;
        IF OLD.id IS DISTINCT FROM NEW.id OR OLD.principal_user_id IS DISTINCT FROM NEW.principal_user_id THEN
            RAISE EXCEPTION 'team identity is immutable' USING ERRCODE = '23514';
        END IF;
    ELSE
        IF OLD.api_key_id IS DISTINCT FROM NEW.api_key_id OR OLD.team_id IS DISTINCT FROM NEW.team_id THEN
            RAISE EXCEPTION 'team key identity is immutable' USING ERRCODE = '23514';
        END IF;
        IF OLD.status = 'revoked' AND NEW.status IS DISTINCT FROM OLD.status THEN
            RAISE EXCEPTION 'revoked team keys cannot be restored' USING ERRCODE = '23514';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_teams_guard_identity ON teams;
CREATE TRIGGER trg_teams_guard_identity BEFORE UPDATE OF id, principal_user_id OR DELETE ON teams
FOR EACH ROW EXECUTE FUNCTION guard_team_workspace_identity();

DROP TRIGGER IF EXISTS trg_team_key_bindings_guard_identity ON team_api_key_bindings;
CREATE TRIGGER trg_team_key_bindings_guard_identity BEFORE UPDATE OF api_key_id, team_id, status ON team_api_key_bindings
FOR EACH ROW EXECUTE FUNCTION guard_team_workspace_identity();

CREATE OR REPLACE FUNCTION guard_team_principal_user()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM team_principals p WHERE p.user_id = OLD.id) THEN
        IF TG_OP = 'DELETE' THEN
            RETURN OLD;
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'team principal is protected' USING ERRCODE = '23514', CONSTRAINT = 'team_principal_protected';
    END IF;
    IF NEW.bonus_balance <> 0 OR NEW.email IS DISTINCT FROM OLD.email OR NEW.id IS DISTINCT FROM OLD.id
        OR NEW.role IS DISTINCT FROM OLD.role OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at
        OR NEW.password_hash IS DISTINCT FROM OLD.password_hash OR NEW.balance_notify_enabled THEN
        RAISE EXCEPTION 'team principal is protected' USING ERRCODE = '23514', CONSTRAINT = 'team_principal_protected';
    END IF;
    IF ROW(OLD.status, OLD.concurrency, OLD.rpm_limit) IS DISTINCT FROM ROW(NEW.status, NEW.concurrency, NEW.rpm_limit)
        AND current_setting('sub2api.team_workspace_mutation', true) IS DISTINCT FROM 'team_settings' THEN
        RAISE EXCEPTION 'team principal limits require a team settings transaction'
            USING ERRCODE = '23514', CONSTRAINT = 'team_principal_protected';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_guard_team_principal_user ON users;
CREATE TRIGGER trg_guard_team_principal_user BEFORE UPDATE OF id, status, concurrency, rpm_limit, bonus_balance,
    email, role, password_hash, deleted_at, balance_notify_enabled OR DELETE ON users
FOR EACH ROW EXECUTE FUNCTION guard_team_principal_user();
