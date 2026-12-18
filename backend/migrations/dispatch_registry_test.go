package migrations

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestDispatchRegistryMigration(t *testing.T) {
	raw, err := FS.ReadFile("fork_202612182100_model_dispatch_registry.sql")
	require.NoError(t, err)
	sql := strings.ToLower(string(raw))
	for _, s := range []string{"video_model_registry_models", "video_model_registry_revisions", "video_model_registry_pointer", "process_heartbeats", "dispatch_probe_ledger", "dispatch_leases", "dispatch_idempotency", "spec_snapshot jsonb", "registry_revision text not null default ''", "references video_model_registry_models(model_id) on delete restrict", "pricing_revision bigint not null default 1", "'managed_by','manual'", "'dispatch_writes_enabled','false'", "'dispatch_l1_enabled','false'", "video_studio_directory_card(g groups)"} {
		require.Contains(t, sql, s)
	}
	require.Equal(t, 2, strings.Count(sql, "seconds between 1 and 120"))
	require.NotContains(t, sql, "drop column")
	seed, _, _ := strings.Cut(sql, "on conflict do nothing")
	for _, id := range []string{"seedance-2.5", "seedance-2.5-portrait", "seedance-2.5-flash", "seedance-2.0", "seedance-2.0-fast", "seedance-2.0-mini", "kling-4.5", "kling-4.5-ref"} {
		require.Contains(t, seed, "('"+id+"',")
	}
}
