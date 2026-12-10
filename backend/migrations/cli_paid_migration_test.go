package migrations

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCLIPaidMigration(t *testing.T) {
	b, e := FS.ReadFile("fork_202612100035_cli_idempotency.sql")
	require.NoError(t, e)
	for _, part := range []string{"PRIMARY KEY (user_id, grant_id, operation, key_hash)", "response_body JSONB", "'pending_reconcile'", "REFERENCES users(id) ON DELETE CASCADE", "idx_cli_idempotency_expiry"} {
		require.Contains(t, string(b), part)
	}
}
