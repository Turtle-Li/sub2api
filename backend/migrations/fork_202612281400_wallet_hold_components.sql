-- Personal cash holds retain their origin. Bonus buckets remain the authority
-- for expiry and revocation, so bonus snapshots do not enter cash totals.
CREATE TABLE IF NOT EXISTS wallet_hold_components (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    hold_scope VARCHAR(48) NOT NULL,
    hold_key VARCHAR(128) NOT NULL,
    total_amount DECIMAL(20,8) NOT NULL,
    paid_amount DECIMAL(20,8) NOT NULL,
    unpaid_amount DECIMAL(20,8) NOT NULL,
    bonus_amount DECIMAL(20,8) NOT NULL DEFAULT 0,
    state VARCHAR(24) NOT NULL CHECK (state IN ('held', 'captured', 'released')),
    captured_total DECIMAL(20,8) NOT NULL DEFAULT 0,
    captured_paid DECIMAL(20,8) NOT NULL DEFAULT 0,
    captured_unpaid DECIMAL(20,8) NOT NULL DEFAULT 0,
    captured_bonus DECIMAL(20,8) NOT NULL DEFAULT 0,
    released_total DECIMAL(20,8) NOT NULL DEFAULT 0,
    released_paid DECIMAL(20,8) NOT NULL DEFAULT 0,
    released_unpaid DECIMAL(20,8) NOT NULL DEFAULT 0,
    released_bonus DECIMAL(20,8) NOT NULL DEFAULT 0,
    settled_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT wallet_hold_components_scope_key_unique UNIQUE (hold_scope, hold_key),
    CHECK (total_amount >= 0 AND paid_amount >= 0 AND unpaid_amount >= 0 AND bonus_amount >= 0
        AND captured_total >= 0 AND captured_paid >= 0 AND captured_unpaid >= 0 AND captured_bonus >= 0
        AND released_total >= 0 AND released_paid >= 0 AND released_unpaid >= 0 AND released_bonus >= 0),
    CHECK (paid_amount + unpaid_amount = total_amount
        AND captured_paid + captured_unpaid = captured_total
        AND released_paid + released_unpaid = released_total),
    CHECK ((state = 'held'
            AND captured_total = 0 AND captured_paid = 0 AND captured_unpaid = 0 AND captured_bonus = 0
            AND released_total = 0 AND released_paid = 0 AND released_unpaid = 0 AND released_bonus = 0
            AND settled_at IS NULL)
        OR (state IN ('captured', 'released')
            AND captured_total + released_total = total_amount
            AND captured_paid + released_paid = paid_amount
            AND captured_unpaid + released_unpaid = unpaid_amount
            AND captured_bonus + released_bonus = bonus_amount
            AND settled_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS idx_wallet_hold_components_user_state
    ON wallet_hold_components (user_id, state, id);

-- Enable only after every old wallet writer has drained. Settlement always
-- looks up an existing component row, even when new writes are disabled.
CREATE TABLE IF NOT EXISTS wallet_hold_component_rollout (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    enabled_at TIMESTAMPTZ NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO wallet_hold_component_rollout (singleton, enabled)
VALUES (TRUE, FALSE) ON CONFLICT (singleton) DO NOTHING;

CREATE OR REPLACE FUNCTION sub2api_sync_wallet_paid_components()
RETURNS TRIGGER AS $$
DECLARE
    old_available_total NUMERIC := GREATEST(COALESCE(OLD.balance, 0), 0);
    new_available_total NUMERIC := GREATEST(COALESCE(NEW.balance, 0), 0);
    old_frozen_total NUMERIC := GREATEST(COALESCE(OLD.frozen_balance, 0), 0);
    new_frozen_total NUMERIC := GREATEST(COALESCE(NEW.frozen_balance, 0), 0);
    available_delta NUMERIC;
    frozen_delta NUMERIC;
    transfer_amount NUMERIC;
    paid_transfer NUMERIC;
    available_paid NUMERIC := COALESCE(OLD.wallet_available_paid, 0);
    frozen_paid NUMERIC := COALESCE(OLD.wallet_frozen_paid, 0);
    explicit_version BOOLEAN;
    explicit_available BOOLEAN;
    explicit_frozen BOOLEAN;
BEGIN
    explicit_version := NEW.wallet_component_version IS DISTINCT FROM OLD.wallet_component_version;
    explicit_available := NEW.wallet_available_paid IS DISTINCT FROM OLD.wallet_available_paid;
    explicit_frozen := NEW.wallet_frozen_paid IS DISTINCT FROM OLD.wallet_frozen_paid;

    -- Version is a statement-local signal, including transfers with zero paid delta.
    IF NOT (explicit_version OR explicit_available OR explicit_frozen) THEN
        available_delta := new_available_total - old_available_total;
        frozen_delta := new_frozen_total - old_frozen_total;

        IF available_delta < 0 AND frozen_delta > 0 THEN
            transfer_amount := LEAST(-available_delta, frozen_delta);
            paid_transfer := LEAST(available_paid, transfer_amount);
            available_paid := available_paid - paid_transfer;
            frozen_paid := frozen_paid + paid_transfer;
            available_delta := available_delta + transfer_amount;
            frozen_delta := frozen_delta - transfer_amount;
        ELSIF available_delta > 0 AND frozen_delta < 0 THEN
            transfer_amount := LEAST(available_delta, -frozen_delta);
            paid_transfer := LEAST(frozen_paid, transfer_amount);
            frozen_paid := frozen_paid - paid_transfer;
            available_paid := available_paid + paid_transfer;
            available_delta := available_delta - transfer_amount;
            frozen_delta := frozen_delta + transfer_amount;
        END IF;

        IF available_delta < 0 THEN
            available_paid := GREATEST(available_paid + available_delta, 0);
        END IF;
        -- Positive generic credits are gifts/unattributed and do not increase
        -- available_paid.

        IF frozen_delta < 0 THEN
            frozen_paid := GREATEST(frozen_paid + frozen_delta, 0);
        END IF;
        -- Positive generic frozen credit is likewise unattributed.

        NEW.wallet_available_paid := available_paid;
        NEW.wallet_frozen_paid := frozen_paid;
    END IF;

    IF NEW.wallet_available_paid < 0
       OR NEW.wallet_frozen_paid < 0
       OR NEW.wallet_available_paid > new_available_total
       OR NEW.wallet_frozen_paid > new_frozen_total THEN
        RAISE EXCEPTION 'wallet paid component invariant violated for user %', NEW.id;
    END IF;

    IF explicit_version
       OR NEW.balance IS DISTINCT FROM OLD.balance
       OR NEW.frozen_balance IS DISTINCT FROM OLD.frozen_balance
       OR NEW.wallet_available_paid IS DISTINCT FROM OLD.wallet_available_paid
       OR NEW.wallet_frozen_paid IS DISTINCT FROM OLD.wallet_frozen_paid THEN
        NEW.wallet_component_version := OLD.wallet_component_version + 1;
    END IF;
    RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_users_sync_wallet_paid_components ON users;
CREATE TRIGGER trg_users_sync_wallet_paid_components
    BEFORE UPDATE OF balance, frozen_balance, wallet_available_paid, wallet_frozen_paid, wallet_component_version
    ON users
    FOR EACH ROW
    EXECUTE FUNCTION sub2api_sync_wallet_paid_components();
