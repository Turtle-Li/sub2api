-- AI 客服知识缺口与用户点踩审核表（支持按规范化提问对 pending 记录去重累加 hit_count，驱动后台红点提醒）

CREATE TABLE IF NOT EXISTS support_kb_gaps (
    id BIGSERIAL PRIMARY KEY,
    kb_id VARCHAR(64) NOT NULL DEFAULT 'ttapi',
    gap_type VARCHAR(32) NOT NULL DEFAULT 'unanswered_gap',
    status VARCHAR(24) NOT NULL DEFAULT 'pending',
    normalized_hash VARCHAR(64) NOT NULL,
    user_query TEXT NOT NULL,
    assistant_reply TEXT NOT NULL DEFAULT '',
    feedback_reason VARCHAR(255) NOT NULL DEFAULT '',
    retrieval_source VARCHAR(32) NOT NULL DEFAULT 'local',
    top_score DOUBLE PRECISION NOT NULL DEFAULT 0,
    citations_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    hit_count INTEGER NOT NULL DEFAULT 1,
    suggested_doc_path VARCHAR(255) NOT NULL DEFAULT '',
    suggested_patch TEXT NOT NULL DEFAULT '',
    admin_note TEXT NOT NULL DEFAULT '',
    reviewed_by BIGINT NULL,
    reviewed_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_support_kb_gaps_type CHECK (gap_type IN ('unanswered_gap', 'low_confidence', 'thumbs_down', 'manual')),
    CONSTRAINT chk_support_kb_gaps_status CHECK (status IN ('pending', 'approved', 'resolved', 'ignored'))
);

CREATE INDEX IF NOT EXISTS idx_support_kb_gaps_status_hits
    ON support_kb_gaps (status, hit_count DESC, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_support_kb_gaps_kb_status
    ON support_kb_gaps (kb_id, status, updated_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS uq_support_kb_gaps_pending_dedup
    ON support_kb_gaps (kb_id, normalized_hash)
    WHERE status = 'pending';
