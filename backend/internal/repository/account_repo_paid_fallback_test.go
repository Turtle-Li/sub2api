package repository

import (
	"fmt"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountRepoOrdinaryPaidFallbackCandidatesMatchFullRows(t *testing.T) {
	_, client := newAPIKeyRepoSQLite(t)
	assertPaidFallbackCandidateProjection(t, client)
}

func assertPaidFallbackCandidateProjection(t *testing.T, client *dbent.Client) {
	t.Helper()
	ctx := t.Context()
	r := &accountRepository{client: client}
	g, err := client.Group.Create().SetName("fallback-test").Save(ctx)
	require.NoError(t, err)
	other, err := client.Group.Create().SetName("unrelated").Save(ctx)
	require.NoError(t, err)
	for i, tc := range []struct {
		status      string
		schedulable bool
		extra       map[string]any
	}{
		{service.StatusActive, true, nil},
		{service.StatusError, false, map[string]any{"paid_fallback": false}},
		{service.StatusError, true, nil},
		{service.StatusActive, false, nil},
		{"disabled", true, nil},
		{service.StatusActive, true, map[string]any{"paid_fallback": true}},
		{service.StatusActive, true, map[string]any{"paid_fallback": nil}},
		{service.StatusError, true, map[string]any{"paid_fallback": "false"}},
		{service.StatusActive, true, map[string]any{"paid_fallback": 0}},
		{service.StatusActive, true, map[string]any{"paid_fallback": []any{}}},
		{service.StatusActive, true, map[string]any{"paid_fallback": map[string]any{}}},
	} {
		a, err := client.Account.Create().SetName(fmt.Sprintf("account-%d", i)).SetPlatform(service.PlatformOpenAI).
			SetType(service.AccountTypeAPIKey).SetStatus(tc.status).SetSchedulable(tc.schedulable).
			SetCredentials(map[string]any{"model_mapping": map[string]any{"m": "up"}}).SetExtra(normalizeJSONMap(tc.extra)).Save(ctx)
		require.NoError(t, err)
		for _, gid := range []int64{g.ID, other.ID} {
			_, err = client.AccountGroup.Create().SetGroupID(gid).SetAccountID(a.ID).Save(ctx)
			require.NoError(t, err)
		}
	}
	full, err := r.ListAllWithFilters(ctx, "", "", "", "", g.ID, "")
	require.NoError(t, err)
	expected := []int64{}
	for i := range full {
		a := &full[i]
		if (a.Status == service.StatusError || (a.Status == service.StatusActive && a.Schedulable)) && !a.IsPaidFallback() {
			expected = append(expected, a.ID)
		}
	}
	require.Len(t, expected, 3)
	light, err := r.ListOrdinaryPaidFallbackCandidatesByGroup(ctx, g.ID)
	require.NoError(t, err)
	var ids []int64
	for i := range light {
		a := &light[i]
		ids = append(ids, a.ID)
		require.Equal(t, []int64{g.ID}, a.GroupIDs)
		require.Empty(t, a.Groups)
		require.Empty(t, a.AccountGroups)
		require.Nil(t, a.Proxy)
		require.Empty(t, a.Name)
		require.Equal(t, "up", a.GetMappedModel("m"))
	}
	require.ElementsMatch(t, expected, ids)
}
