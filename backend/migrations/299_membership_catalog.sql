-- Tier policy is descriptive. Do not propagate these values to users or billing.
ALTER TABLE membership_tiers
    ADD COLUMN IF NOT EXISTS display_name VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS benefit_note VARCHAR(160) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS reference_concurrency INTEGER CHECK (reference_concurrency BETWEEN 1 AND 10000);

CREATE TABLE IF NOT EXISTS membership_catalog_state (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0)
);
INSERT INTO membership_catalog_state(singleton) VALUES (TRUE) ON CONFLICT DO NOTHING;
