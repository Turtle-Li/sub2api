-- Backfill historical team-billed usage_logs and ops_error_logs rows whose user_id
-- was recorded as the virtual team principal (team-principal-{id}@team.sub2api.invalid)
-- instead of the actual invoking member user.
--
-- Billing semantics remain unchanged: team wallet debits stay on teams.principal_user_id
-- and team_wallet_ledger, while usage/error records belong to the invoking human member.
-- Unbound legacy service keys (no member owner) are left untouched.

DO $$
BEGIN
    IF to_regclass('public.usage_logs') IS NOT NULL
       AND to_regclass('public.team_principals') IS NOT NULL
       AND to_regclass('public.team_usage_attributions') IS NOT NULL
       AND to_regclass('public.team_api_key_bindings') IS NOT NULL
       AND to_regclass('public.api_keys') IS NOT NULL
       AND to_regclass('public.users') IS NOT NULL THEN

        WITH resolved AS (
            SELECT
                ul.id AS usage_log_id,
                ul.created_at AS usage_log_created_at,
                COALESCE(
                    CASE
                        WHEN tua.member_user_id IS NOT NULL
                             AND tua.member_user_id <> ul.user_id
                             AND NOT EXISTS (SELECT 1 FROM team_principals tp_m WHERE tp_m.user_id = tua.member_user_id)
                        THEN tua.member_user_id
                    END,
                    CASE
                        WHEN b.member_user_id IS NOT NULL
                             AND b.member_user_id <> ul.user_id
                             AND NOT EXISTS (SELECT 1 FROM team_principals tp_b WHERE tp_b.user_id = b.member_user_id)
                        THEN b.member_user_id
                    END,
                    CASE
                        WHEN k.user_id IS NOT NULL
                             AND k.user_id <> ul.user_id
                             AND NOT EXISTS (SELECT 1 FROM team_principals tp_k WHERE tp_k.user_id = k.user_id)
                        THEN k.user_id
                    END
                ) AS actor_user_id
            FROM usage_logs ul
            JOIN team_principals tp ON tp.user_id = ul.user_id
            LEFT JOIN team_usage_attributions tua
                ON tua.request_id = ul.request_id
               AND tua.api_key_id = ul.api_key_id
            LEFT JOIN team_api_key_bindings b
                ON b.api_key_id = ul.api_key_id
            LEFT JOIN api_keys k
                ON k.id = ul.api_key_id
        )
        UPDATE usage_logs ul
        SET user_id = r.actor_user_id
        FROM resolved r
        JOIN users real_u ON real_u.id = r.actor_user_id
        WHERE ul.id = r.usage_log_id
          AND ul.created_at = r.usage_log_created_at
          AND r.actor_user_id IS NOT NULL
          AND ul.user_id <> r.actor_user_id;
    END IF;

    IF to_regclass('public.ops_error_logs') IS NOT NULL
       AND to_regclass('public.team_principals') IS NOT NULL
       AND to_regclass('public.team_api_key_bindings') IS NOT NULL
       AND to_regclass('public.api_keys') IS NOT NULL
       AND to_regclass('public.users') IS NOT NULL THEN

        WITH resolved_ops AS (
            SELECT
                oel.id AS ops_error_log_id,
                COALESCE(
                    CASE
                        WHEN k.user_id IS NOT NULL
                             AND k.user_id <> oel.user_id
                             AND NOT EXISTS (SELECT 1 FROM team_principals tp_k WHERE tp_k.user_id = k.user_id)
                        THEN k.user_id
                    END,
                    CASE
                        WHEN b.member_user_id IS NOT NULL
                             AND b.member_user_id <> oel.user_id
                             AND NOT EXISTS (SELECT 1 FROM team_principals tp_b WHERE tp_b.user_id = b.member_user_id)
                        THEN b.member_user_id
                    END
                ) AS actor_user_id
            FROM ops_error_logs oel
            JOIN team_principals tp ON tp.user_id = oel.user_id
            LEFT JOIN api_keys k
                ON k.id = oel.api_key_id
            LEFT JOIN team_api_key_bindings b
                ON b.api_key_id = oel.api_key_id
            WHERE oel.api_key_id IS NOT NULL
        )
        UPDATE ops_error_logs oel
        SET user_id = r.actor_user_id
        FROM resolved_ops r
        JOIN users real_u ON real_u.id = r.actor_user_id
        WHERE oel.id = r.ops_error_log_id
          AND r.actor_user_id IS NOT NULL
          AND oel.user_id <> r.actor_user_id;
    END IF;
END $$;
