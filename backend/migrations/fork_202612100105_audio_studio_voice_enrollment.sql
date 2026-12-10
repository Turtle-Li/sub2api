ALTER TABLE user_custom_voices
    ADD COLUMN enrollment_operation_id VARCHAR(128),
    ADD COLUMN enrollment_cost NUMERIC(18,6) NOT NULL DEFAULT 0 CHECK (enrollment_cost >= 0),
    ADD COLUMN enrollment_currency VARCHAR(8) NOT NULL DEFAULT 'USD' CHECK (enrollment_currency IN ('USD','CNY'));

CREATE UNIQUE INDEX idx_voice_enrollment_operation ON user_custom_voices(enrollment_operation_id)
    WHERE enrollment_operation_id IS NOT NULL;
CREATE INDEX idx_voice_user_occupied ON user_custom_voices(user_id,status)
    WHERE deleted_at IS NULL AND status IN ('pending','ready','pending_reconcile');
CREATE INDEX idx_voice_account_occupied ON user_custom_voices(account_id,status)
    WHERE deleted_at IS NULL AND status IN ('pending','ready','pending_reconcile');

-- Pending enrollments have no provider ID yet. Keep the original uniqueness
-- guarantee for every assigned ID, including pre-migration rows.
DROP INDEX idx_user_custom_voices_account_upstream_active;
CREATE UNIQUE INDEX idx_user_custom_voices_account_upstream_active
    ON user_custom_voices(account_id,upstream_voice_id)
    WHERE deleted_at IS NULL AND upstream_voice_id <> '';

CREATE UNIQUE INDEX idx_audio_wallet_ledger_identity ON api_keys(user_id,group_id)
    WHERE deleted_at IS NULL AND key LIKE 'audio-ledger:%';
