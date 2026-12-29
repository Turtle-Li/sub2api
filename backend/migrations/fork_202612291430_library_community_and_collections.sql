CREATE TABLE IF NOT EXISTS library_user_favorites (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    item_id TEXT NOT NULL CHECK (item_id ~ '^((skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}|cskill:(gh|orig)-[a-z0-9]{6,32})$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id, item_id)
);

CREATE TABLE IF NOT EXISTS library_collections (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title VARCHAR(120) NOT NULL,
    description VARCHAR(2000) NOT NULL DEFAULT '',
    visibility TEXT NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'unlisted', 'public')),
    share_code TEXT NOT NULL UNIQUE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_library_collections_user ON library_collections (user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS library_collection_items (
    collection_id BIGINT NOT NULL REFERENCES library_collections(id) ON DELETE CASCADE,
    item_id TEXT NOT NULL CHECK (item_id ~ '^((skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}|cskill:(gh|orig)-[a-z0-9]{6,32})$'),
    note VARCHAR(2000) NOT NULL DEFAULT '',
    position BIGINT NOT NULL,
    PRIMARY KEY (collection_id, item_id)
);

CREATE TABLE IF NOT EXISTS library_community_skills (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    public_id TEXT NOT NULL UNIQUE,
    source_type TEXT NOT NULL CHECK (source_type IN ('github', 'original')),
    title VARCHAR(120) NOT NULL,
    description VARCHAR(2000) NOT NULL DEFAULT '',
    canonical_repo TEXT NOT NULL DEFAULT '',
    canonical_skill_key TEXT NOT NULL DEFAULT '',
    install_cmd TEXT NOT NULL DEFAULT '',
    skill_markdown TEXT NOT NULL DEFAULT '',
    total_attachment_bytes INTEGER NOT NULL DEFAULT 0 CHECK (total_attachment_bytes >= 0 AND total_attachment_bytes <= 5242880),
    status TEXT NOT NULL DEFAULT 'pending_review' CHECK (status IN ('pending_review', 'approved', 'rejected', 'deleted')),
    preview_token TEXT NOT NULL UNIQUE,
    review_note VARCHAR(2000) NOT NULL DEFAULT '',
    revision BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (octet_length(skill_markdown) + total_attachment_bytes <= 5242880),
    CHECK ((source_type = 'github' AND public_id ~ '^cskill:gh-[a-z0-9]{10}$' AND canonical_repo <> ''
        AND skill_markdown = '' AND total_attachment_bytes = 0)
        OR (source_type = 'original' AND public_id ~ '^cskill:orig-[a-z0-9]{10}$' AND canonical_repo = ''
        AND canonical_skill_key = '' AND install_cmd = '' AND skill_markdown <> ''))
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_library_community_skills_active_github_repo
    ON library_community_skills (canonical_repo, canonical_skill_key)
    WHERE source_type = 'github' AND canonical_repo <> '' AND status IN ('pending_review', 'approved');
CREATE INDEX IF NOT EXISTS idx_library_community_skills_user ON library_community_skills (user_id, status, source_type);
CREATE INDEX IF NOT EXISTS idx_library_community_skills_status ON library_community_skills (status, updated_at DESC);

CREATE TABLE IF NOT EXISTS library_community_skill_files (
    id BIGSERIAL PRIMARY KEY,
    skill_id BIGINT NOT NULL REFERENCES library_community_skills(id) ON DELETE CASCADE,
    rel_path VARCHAR(255) NOT NULL,
    content_type TEXT NOT NULL,
    content BYTEA NOT NULL CHECK (octet_length(content) <= 5242880),
    UNIQUE (skill_id, rel_path)
);
