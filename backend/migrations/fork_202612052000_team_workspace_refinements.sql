SET LOCAL lock_timeout = '5s';

-- 1. Teams inherit all active public standard groups by default (matching regular users).
--    Exclusive groups remain gated by user_allowed_groups, and per-group custom multipliers
--    live in user_group_rate_multipliers without restricting public groups.
UPDATE users u
SET restrict_public_groups = FALSE,
    updated_at = NOW()
FROM team_principals p
WHERE p.user_id = u.id
  AND u.restrict_public_groups = TRUE;

-- 2. Allow deleting an empty team inside a guarded team_delete transaction while keeping
--    all ad-hoc DELETEs on teams blocked.
CREATE OR REPLACE FUNCTION guard_team_workspace_identity()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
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
