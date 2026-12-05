SET LOCAL lock_timeout = '5s';

-- Gate team workspace creation behind an explicit per-user enterprise permission.
-- Site administrators (role = 'admin') remain allowed regardless of this flag.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS can_create_team BOOLEAN NOT NULL DEFAULT FALSE;
