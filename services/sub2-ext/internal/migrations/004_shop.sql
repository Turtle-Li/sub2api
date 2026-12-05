-- Manual shop fulfillment is separate from immutable payment facts. No public
-- products or prices are seeded: the owner publishes the catalog in the panel.
CREATE TABLE shop_products (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(160) NOT NULL,
    category VARCHAR(80) NOT NULL DEFAULT '',
    summary VARCHAR(600) NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    price_fen BIGINT NOT NULL DEFAULT 0 CHECK (price_fen BETWEEN 0 AND 100000000),
    duration_value BIGINT NOT NULL DEFAULT 1 CHECK (duration_value BETWEEN 1 AND 3650),
    duration_unit VARCHAR(10) NOT NULL DEFAULT 'month' CHECK (duration_unit IN ('month','day','year')),
    fulfillment_mode VARCHAR(24) NOT NULL CHECK (fulfillment_mode IN ('session_topup','account_delivery')),
    input_format VARCHAR(16) NOT NULL DEFAULT 'session_json' CHECK (input_format IN ('session_json','text')),
    input_url VARCHAR(2048) NOT NULL DEFAULT '',
    input_instructions TEXT NOT NULL DEFAULT '',
    guide_key VARCHAR(64) NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order BIGINT NOT NULL DEFAULT 0,
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CHECK (NOT enabled OR price_fen > 0)
);
CREATE INDEX shopproduct_enabled_sort_order ON shop_products(enabled,sort_order);

CREATE TABLE shop_fulfillments (
    id BIGSERIAL PRIMARY KEY,
    order_id BIGINT NOT NULL UNIQUE,
    user_id BIGINT NOT NULL,
    product_id BIGINT NOT NULL REFERENCES shop_products(id) ON DELETE RESTRICT,
    product_snapshot JSONB NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'WAITING_PAYMENT' CHECK (status IN ('WAITING_PAYMENT','WAITING_INPUT','QUEUED','PROCESSING','NEEDS_INPUT','COMPLETED','CLOSED')),
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    input_revision BIGINT NOT NULL DEFAULT 0 CHECK (input_revision >= 0),
    input_ciphertext TEXT,
    input_account VARCHAR(320) NOT NULL DEFAULT '',
    input_submitted_at TIMESTAMPTZ,
    delivery_ciphertext TEXT,
    status_note VARCHAR(2000) NOT NULL DEFAULT '',
    processed_by BIGINT,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CHECK (status <> 'COMPLETED' OR (completed_at IS NOT NULL AND input_ciphertext IS NULL))
);
CREATE INDEX shopfulfillment_user_id_created_at ON shop_fulfillments(user_id,created_at);
CREATE INDEX shopfulfillment_status_created_at ON shop_fulfillments(status,created_at);

CREATE TABLE shop_notifications (
    id BIGSERIAL PRIMARY KEY,
    order_id BIGINT NOT NULL,
    event VARCHAR(32) NOT NULL CHECK (event IN ('paid','input_received','request_input','complete')),
    revision BIGINT NOT NULL,
    channel VARCHAR(16) NOT NULL CHECK (channel IN ('email','feishu')),
    status VARCHAR(16) NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','SENDING','SENT','FAILED')),
    attempts BIGINT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    claim_token VARCHAR(36) NOT NULL DEFAULT '',
    claimed_at TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    error_kind VARCHAR(48) NOT NULL DEFAULT '',
    sent_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (order_id,event,revision,channel)
);
CREATE INDEX shopnotification_status_next_attempt_at ON shop_notifications(status,next_attempt_at);
-- Expand only. No automatic product is seeded or enabled by migration.
ALTER TABLE shop_products ADD COLUMN payment_actions JSONB;
CREATE TABLE shop_order_actions (
    id BIGSERIAL PRIMARY KEY,
    order_id BIGINT NOT NULL UNIQUE,
    action_key VARCHAR(48) NOT NULL UNIQUE,
    -- Text preserves the exact immutable bytes used by the snapshot hash.
    snapshot TEXT NOT NULL,
    snapshot_hash VARCHAR(64) NOT NULL,
    deadline_at TIMESTAMPTZ NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','RUNNING','SUCCEEDED','REVIEW_REQUIRED','CANCELLED','COMPENSATING','REVOKED')),
    attempts BIGINT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    claim_revision BIGINT NOT NULL DEFAULT 0 CHECK (claim_revision >= 0),
    lease_until TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    error_kind VARCHAR(48) NOT NULL DEFAULT '',
    compensation_reason VARCHAR(32) NOT NULL DEFAULT '',
    receipt_ref VARCHAR(160) NOT NULL DEFAULT '',
    result_kind VARCHAR(16) NOT NULL DEFAULT 'none' CHECK (result_kind IN ('none','text')),
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX shoporderaction_status_next_attempt_at ON shop_order_actions(status,next_attempt_at);
CREATE INDEX shoporderaction_status_lease_until ON shop_order_actions(status,lease_until);
ALTER TABLE shop_notifications DROP CONSTRAINT shop_notifications_event_check;
ALTER TABLE shop_notifications ADD CONSTRAINT shop_notifications_event_check
    CHECK (event IN ('paid','input_received','request_input','complete','action_review'));
-- Catalog-only addition. Purchased order snapshots remain immutable.
ALTER TABLE shop_products ADD COLUMN IF NOT EXISTS sku_config JSONB;
-- Optional presentation settings for future manual account-delivery purchases.
-- Existing order snapshots, delivery ciphertext and financial records are unchanged.
ALTER TABLE shop_products ADD COLUMN IF NOT EXISTS delivery_config JSONB;

CREATE TABLE ext_shop_checkout_intents (
    out_trade_no TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    payment_type VARCHAR(32) NOT NULL,
    product_id BIGINT NOT NULL,
    product_revision INT NOT NULL,
    sku_selection JSONB NOT NULL DEFAULT '{}'::jsonb,
    daypass_selection JSONB,
    price_fen BIGINT NOT NULL CHECK (price_fen > 0),
    product_snapshot JSONB NOT NULL,
    bound_order_id BIGINT UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE ext_shop_payment_mirror (
    order_id BIGINT PRIMARY KEY,
    out_trade_no VARCHAR(64) NOT NULL,
    user_id BIGINT NOT NULL,
    user_email VARCHAR(255) NOT NULL DEFAULT '',
    user_name VARCHAR(255) NOT NULL DEFAULT '',
    payment_type VARCHAR(32) NOT NULL DEFAULT '',
    status VARCHAR(32) NOT NULL,
    pay_amount DOUBLE PRECISION NOT NULL,
    paid_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ,
    financial_review_held BOOLEAN NOT NULL DEFAULT FALSE,
    order_created_at TIMESTAMPTZ NOT NULL,
    order_updated_at TIMESTAMPTZ NOT NULL,
    synced_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX ext_shop_payment_status_updated ON ext_shop_payment_mirror(status, order_updated_at DESC);
CREATE TABLE ext_shop_sync_state (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK(singleton),
    last_updated_at TIMESTAMPTZ,
    last_order_id BIGINT NOT NULL DEFAULT 0,
    frontend_url TEXT NOT NULL DEFAULT ''
);
INSERT INTO ext_shop_sync_state(singleton) VALUES(TRUE);

-- Crash-safe completion receipt request; delivery is encrypted before it is staged.
ALTER TABLE ext_shop_payment_mirror ADD COLUMN pending_completion JSONB;
CREATE INDEX ext_shop_pending_completion ON ext_shop_payment_mirror(order_id) WHERE pending_completion IS NOT NULL;

-- Only in-flight notification requests; this is removed atomically with SENT.
ALTER TABLE ext_shop_payment_mirror ADD COLUMN notification_payloads JSONB NOT NULL DEFAULT '{}'::jsonb;
