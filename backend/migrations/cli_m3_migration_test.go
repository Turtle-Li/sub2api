package migrations

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCLIAudioMigration(t *testing.T) {
	b, e := FS.ReadFile("fork_202612100105_audio_studio_voice_enrollment.sql")
	require.NoError(t, e)
	for _, s := range []string{"enrollment_cost NUMERIC(18,6) NOT NULL DEFAULT 0", "enrollment_currency VARCHAR(8) NOT NULL DEFAULT 'USD'", "WHERE enrollment_operation_id IS NOT NULL", "('pending','ready','pending_reconcile')", "idx_audio_wallet_ledger_identity", "deleted_at IS NULL AND upstream_voice_id <> ''"} {
		require.Contains(t, string(b), s)
	}
}
