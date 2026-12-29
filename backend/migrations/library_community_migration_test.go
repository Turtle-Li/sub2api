package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLibraryCommunityMigration(t *testing.T) {
	data, err := FS.ReadFile("fork_202612291430_library_community_and_collections.sql")
	require.NoError(t, err)
	sql := string(data)
	for _, table := range []string{"library_user_favorites", "library_collections", "library_collection_items", "library_community_skills", "library_community_skill_files"} {
		require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS "+table+" (")
	}
	for _, statement := range strings.Split(sql, ";") {
		if strings.TrimSpace(statement) != "" {
			require.Contains(t, statement, "IF NOT EXISTS")
		}
	}
	for _, clause := range []string{"UNIQUE INDEX IF NOT EXISTS uq_library_community_skills_active_github_repo", "(canonical_repo, canonical_skill_key)", "WHERE source_type = 'github' AND canonical_repo <> '' AND status IN ('pending_review', 'approved')", "CHECK (total_attachment_bytes >= 0 AND total_attachment_bytes <= 5242880)", "CHECK (octet_length(content) <= 5242880)", "UNIQUE (skill_id, rel_path)", "DEFAULT 'pending_review'", "DEFAULT 'private'", "share_code TEXT NOT NULL UNIQUE", "preview_token TEXT NOT NULL UNIQUE", "ON DELETE CASCADE"} {
		require.Contains(t, sql, clause)
	}
}
