//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPanelRowsProjectAtDatabaseBoundary(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	r := newAccountRepositoryWithSQL(client, tx, nil)
	p := pagination.PaginationParams{Page: 1, PageSize: 1, SortBy: "name", SortOrder: "desc"}
	a := mustCreateAccount(t, client, &service.Account{Name: "panel-test-Z", Platform: "openai", Credentials: map[string]any{"access_token": "test-secret", "plan_type": "plus", "model_mapping": map[string]any{"private": "detail"}}, Extra: map[string]any{"privacy_mode": "on"}})
	mustCreateAccount(t, client, &service.Account{Name: "panel-test-A", Platform: "openai"})
	mustCreateAccount(t, client, &service.Account{Name: "panel-test-X", Platform: "gemini"})
	f := service.AccountListFilter{Search: "panel-test-", Platform: "openai", Panel: &service.AccountPanelRead{}}
	read := func(filter service.AccountListFilter) (service.Account, int) {
		rows, page, err := r.ListWithAccountFilterLite(ctx, p, filter)
		require.NoError(t, err)
		require.EqualValues(t, 2, page.Total)
		require.Len(t, rows, 1)
		require.Equal(t, a.ID, rows[0].ID)
		b, err := json.Marshal(rows[0].Extra)
		require.NoError(t, err)
		return rows[0], len(b)
	}
	row, before := read(f)
	require.Equal(t, map[string]any{"plan_type": "plus"}, row.Credentials)
	a.Extra["upstream_model_metadata"] = strings.Repeat("metadata", 65536)
	a.Extra["future_private_field"] = "private"
	require.NoError(t, client.Account.UpdateOneID(a.ID).SetExtra(a.Extra).Exec(ctx))
	row, after := read(f)
	require.Equal(t, before, after)
	require.Equal(t, map[string]any{"privacy_mode": "on"}, row.Extra)
	f.Panel = nil
	legacy, legacyBytes := read(f)
	require.Contains(t, legacy.Credentials, "access_token")
	require.Greater(t, legacyBytes, 500000)
	f.Panel = &service.AccountPanelRead{IDs: []int64{a.ID}}
	inputs, _, err := r.ListWithAccountFilterLite(ctx, p, f)
	require.NoError(t, err)
	require.Len(t, inputs, 1)
	require.Equal(t, a.ID, inputs[0].ID)
	require.Empty(t, inputs[0].Extra)
	require.Empty(t, inputs[0].Credentials)
	t.Logf("extra JSON after DB projection: %d -> %d bytes; legacy: %d bytes", before, after, legacyBytes)
	encodeRow := func(acc *service.Account) []byte {
		b, err := json.Marshal(dto.AccountListItemFromAccount(dto.AccountFromServiceShallow(acc)))
		require.NoError(t, err)
		return b
	}
	compact, full := encodeRow(&row), encodeRow(&legacy)
	require.Less(t, len(compact), 4096)
	require.Greater(t, len(full)-len(compact), 500000)
	t.Logf("uncompressed list DTO: %d bytes projected; %d legacy", len(compact), len(full))

	a.Extra["paid_fallback"] = nil // presence, except explicit false, is the established rule
	a.Extra["load_code_assist"] = map[string]any{"paidTier": map[string]any{"id": "pro", "detail": "private"}, "currentTier": map[string]any{"id": "free"}, "ineligibleTiers": []string{"private"}}
	a.Credentials["api_base_urls"] = map[string]any{"chat_completions": "https://example.test", "private": "not-for-list"}
	require.NoError(t, client.Account.UpdateOneID(a.ID).SetExtra(a.Extra).SetCredentials(a.Credentials).Exec(ctx))
	f.Panel = &service.AccountPanelRead{}
	row, _ = read(f)
	require.Equal(t, true, row.Extra["paid_fallback"])
	require.Equal(t, map[string]any{"paidTier": map[string]any{"id": "pro"}, "currentTier": map[string]any{"id": "free"}, "has_ineligible_tiers": true}, row.Extra["load_code_assist"])
	require.Equal(t, map[string]any{"chat_completions": "https://example.test"}, row.Credentials["api_base_urls"])
	require.NotContains(t, string(encodeRow(&row)), "private")
	f.Panel = &service.AccountPanelRead{IDs: []int64{a.ID}, ParentDisplay: true}
	parents, _, err := r.ListWithAccountFilterLite(ctx, p, f)
	require.NoError(t, err)
	require.Len(t, parents, 1)
	require.Equal(t, map[string]any{"plan_type": "plus"}, parents[0].Credentials)
	require.Equal(t, map[string]any{"privacy_mode": "on"}, parents[0].Extra)
}
