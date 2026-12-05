-- Allow per-drop seen state on user_card_drop_events so opening individual cards
-- clears their unread indicator without forcing a global mark-all-seen action.
ALTER TABLE user_card_drop_events
    ADD COLUMN IF NOT EXISTS seen_at TIMESTAMPTZ;
