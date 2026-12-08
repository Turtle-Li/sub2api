SET LOCAL lock_timeout = '5s';

-- Allow teams to omit slug when created while keeping case-insensitive uniqueness
-- for any non-empty slug among active (non-deleted) teams.
ALTER TABLE teams
    ALTER COLUMN slug SET DEFAULT '';

DROP INDEX IF EXISTS idx_teams_slug_active;
CREATE UNIQUE INDEX IF NOT EXISTS idx_teams_slug_active
    ON teams (LOWER(slug)) WHERE deleted_at IS NULL AND slug <> '';
