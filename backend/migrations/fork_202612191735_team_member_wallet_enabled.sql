SET LOCAL lock_timeout = '5s';

-- 1. Member-level switch controlling whether a team member is allowed to bill the team wallet.
--    Existing members and team owners default to TRUE; administrators may disable per member
--    or opt out when creating new invitations.
ALTER TABLE team_members
    ADD COLUMN IF NOT EXISTS wallet_enabled BOOLEAN NOT NULL DEFAULT TRUE;

ALTER TABLE team_invitations
    ADD COLUMN IF NOT EXISTS default_wallet_enabled BOOLEAN NOT NULL DEFAULT TRUE;

-- 2. Include wallet_enabled in team_members auth-cache invalidation trigger so toggling
--    member wallet permission immediately invalidates cached gateway auth snapshots with
--    zero extra DB/Redis lookups on the request hot path.
DROP TRIGGER IF EXISTS trg_team_members_auth_cache_invalidate ON team_members;
CREATE TRIGGER trg_team_members_auth_cache_invalidate
AFTER UPDATE OF status, role, wallet_enabled, daily_budget_cap, monthly_budget_cap, alert_threshold_pct, concurrency_limit,
    rpm_limit, allowed_group_ids, allowed_models ON team_members
FOR EACH ROW WHEN (
    ROW(OLD.status, OLD.role, OLD.wallet_enabled, OLD.daily_budget_cap, OLD.monthly_budget_cap, OLD.alert_threshold_pct, OLD.concurrency_limit,
        OLD.rpm_limit, OLD.allowed_group_ids, OLD.allowed_models)
    IS DISTINCT FROM
    ROW(NEW.status, NEW.role, NEW.wallet_enabled, NEW.daily_budget_cap, NEW.monthly_budget_cap, NEW.alert_threshold_pct, NEW.concurrency_limit,
        NEW.rpm_limit, NEW.allowed_group_ids, NEW.allowed_models)
) EXECUTE FUNCTION enqueue_team_workspace_auth_cache_invalidation();
