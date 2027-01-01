ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS source_team_id BIGINT NULL REFERENCES teams(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS source_type VARCHAR(32) NULL,
    ADD COLUMN IF NOT EXISTS settlement_status VARCHAR(24) NOT NULL DEFAULT 'settled',
    ADD COLUMN IF NOT EXISTS settled_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS cancelled_amount DECIMAL(20,8) NOT NULL DEFAULT 0;

UPDATE user_affiliate_ledger SET settlement_status = 'frozen'
 WHERE action = 'accrue' AND frozen_until IS NOT NULL AND settlement_status <> 'cancelled';
UPDATE user_affiliate_ledger SET settlement_status = 'settled', settled_at = COALESCE(settled_at, updated_at, created_at)
 WHERE action = 'accrue' AND frozen_until IS NULL AND settlement_status = 'settled';

-- The locked quota is the idempotency fence. A wallet credit is never paid principal.
DO $$
DECLARE
    item RECORD;
    new_balance users.balance%TYPE;
BEGIN
    FOR item IN
        SELECT ua.user_id, ua.aff_quota, ua.aff_frozen_quota, ua.aff_history_quota
          FROM user_affiliates ua JOIN users u ON u.id = ua.user_id
         WHERE ua.aff_quota > 0 AND u.deleted_at IS NULL
         ORDER BY ua.user_id FOR UPDATE OF u, ua
    LOOP
        PERFORM set_config('sub2api.wallet_event_kind', 'affiliate_auto_credit', true);
        UPDATE users SET balance = balance + item.aff_quota, updated_at = NOW()
         WHERE id = item.user_id RETURNING balance INTO STRICT new_balance;
        UPDATE user_affiliates SET aff_quota = 0, updated_at = NOW() WHERE user_id = item.user_id;
        INSERT INTO user_affiliate_ledger
            (user_id, action, amount, settlement_status, settled_at, balance_after,
             aff_quota_after, aff_frozen_quota_after, aff_history_quota_after)
        VALUES (item.user_id, 'auto_credit', item.aff_quota, 'settled', NOW(), new_balance,
                0, item.aff_frozen_quota, item.aff_history_quota);
    END LOOP;
    PERFORM set_config('sub2api.wallet_event_kind', '', true);
END $$;

CREATE INDEX IF NOT EXISTS idx_ual_frozen_auto_settle
    ON user_affiliate_ledger (frozen_until, user_id)
    WHERE action = 'accrue' AND settlement_status = 'frozen' AND frozen_until IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_ual_source_team_id
    ON user_affiliate_ledger (source_team_id) WHERE source_team_id IS NOT NULL;
