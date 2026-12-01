-- The same positive credits that the existing balance-history panel calls total_recharged.
-- This is a read model, not a payment ledger or a net cash amount.
CREATE OR REPLACE VIEW user_balance_history_totals AS
SELECT used_by AS user_id, SUM(value) AS total_recharged
FROM redeem_codes
WHERE used_by IS NOT NULL AND value > 0 AND type IN ('balance', 'admin_balance')
GROUP BY used_by;

CREATE TABLE IF NOT EXISTS membership_tiers (
    level SMALLINT PRIMARY KEY CHECK (level BETWEEN 0 AND 6),
    required_recharge NUMERIC(20,8) CHECK (required_recharge IS NULL OR (required_recharge > 0 AND level > 0))
);
-- Stable IDs: standard, silver, gold, platinum, diamond, star, king.
-- NULL is unpublished, never a zero-cost upgrade. No prices have been approved.
INSERT INTO membership_tiers (level) VALUES (0), (1), (2), (3), (4), (5), (6)
ON CONFLICT (level) DO NOTHING;

CREATE TABLE IF NOT EXISTS user_membership_overrides (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    level SMALLINT NOT NULL REFERENCES membership_tiers(level),
    assigned_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    reason VARCHAR(200) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Single resolution rule for profile, admin list and its pre-pagination filter.
-- No backfill and no writes to users, including concurrency. A title-only listing
-- does not need a history sum while no thresholds are published.
CREATE OR REPLACE VIEW user_membership_status AS
SELECT user_id, total_recharged, manual_level, automatic_level,
       COALESCE(manual_level, automatic_level) AS level, assignment_reason
FROM (
    SELECT basis.*,
           CASE WHEN EXISTS (SELECT 1 FROM membership_tiers WHERE required_recharge IS NOT NULL)
                THEN COALESCE((SELECT MAX(t.level) FROM membership_tiers t
                               WHERE t.required_recharge <= basis.total_recharged), 0)
                ELSE 0 END AS automatic_level
    FROM (
        SELECT u.id AS user_id, o.level AS manual_level, o.reason AS assignment_reason,
               COALESCE((SELECT h.total_recharged FROM user_balance_history_totals h
                         WHERE h.user_id = u.id), 0) AS total_recharged
        FROM users u LEFT JOIN user_membership_overrides o ON o.user_id = u.id
        WHERE u.deleted_at IS NULL
    ) basis
) resolved;
