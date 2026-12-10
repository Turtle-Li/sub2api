-- NULL follows the tier default; zero explicitly disables enrollment.
ALTER TABLE membership_tiers ADD COLUMN max_custom_voices INTEGER
    CHECK (max_custom_voices BETWEEN 0 AND 20);
