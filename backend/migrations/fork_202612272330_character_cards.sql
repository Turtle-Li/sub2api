ALTER TABLE digital_assets
    DROP CONSTRAINT IF EXISTS digital_assets_asset_type_check;

ALTER TABLE digital_assets
    ADD CONSTRAINT digital_assets_asset_type_check
    CHECK (asset_type IN ('voice', 'character_turnaround', 'digital_human_plate', 'audio_asset', 'reference_media', 'character_card'));

CREATE INDEX IF NOT EXISTS idx_digital_assets_character_card_handle
    ON digital_assets (LOWER(COALESCE(spec->>'handle', '')))
    WHERE asset_type = 'character_card' AND deleted_at IS NULL;
