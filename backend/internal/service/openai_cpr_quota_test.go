package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const cprTestAdminKey = "admin-0000000000000000000000000000000000000000000000000000000000000001"

func newCPRTestAccount(id int64, baseURL string) *Account {
	return &Account{
		ID:       id,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":  "sk-cpr-trial-abcdef123456",
			"base_url": baseURL + "/v1",
		},
		Extra: map[string]any{},
	}
}

func writeCPREnvelope(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "message": "ok", "data": data})
}

type cprTestServer struct {
	*httptest.Server
	quotaCalls  atomic.Int32
	revealCalls atomic.Int32
}

func newCPRTestServer(t *testing.T, keys []map[string]any, reveal map[string]string, quota map[string]any) *cprTestServer {
	t.Helper()
	return newCPRTestServerWithAccount(t, keys, reveal, map[string]any{"id": "acct_1", "provider": "openai", "quota": quota})
}

func newCPRTestServerWithAccount(t *testing.T, keys []map[string]any, reveal map[string]string, account map[string]any) *cprTestServer {
	t.Helper()
	srv := &cprTestServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/admin/client-keys", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, cprTestAdminKey, r.Header.Get("x-api-key"))
		writeCPREnvelope(w, map[string]any{"items": keys, "nextCursor": nil, "total": len(keys)})
	})
	mux.HandleFunc("/api/admin/client-keys/reveal", func(w http.ResponseWriter, r *http.Request) {
		srv.revealCalls.Add(1)
		id := r.URL.Query().Get("id")
		writeCPREnvelope(w, map[string]any{"id": id, "plaintextKey": reveal[id]})
	})
	mux.HandleFunc("/api/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "grp_1", r.URL.Query().Get("groupId"))
		writeCPREnvelope(w, map[string]any{"items": []map[string]any{{"id": "acct_1", "provider": "openai"}}})
	})
	mux.HandleFunc("/api/admin/accounts/quota", func(w http.ResponseWriter, r *http.Request) {
		srv.quotaCalls.Add(1)
		require.Equal(t, "acct_1", r.URL.Query().Get("accountId"))
		writeCPREnvelope(w, map[string]any{"account": account})
	})
	srv.Server = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func cprTestQuota(refreshedAt string, fiveHourUsed float64, fiveHourReached bool, fiveHourReset, weekReset string) map[string]any {
	return map[string]any{
		"refreshedAt":      refreshedAt,
		"limitReached":     fiveHourReached,
		"rateLimitedUntil": nil,
		"windows": []map[string]any{
			{"key": "codex:18000s", "limitId": "codex", "windowSeconds": 18000, "usedPercent": fiveHourUsed, "limitReached": fiveHourReached, "resetAtDisplay": fiveHourReset},
			{"key": "codex:604800s", "limitId": "codex", "windowSeconds": 604800, "usedPercent": 41.5, "limitReached": false, "resetAtDisplay": weekReset},
			// 其他模型的独立额度不能覆盖主额度。
			{"key": "codex_bengalfox:18000s", "limitId": "codex_bengalfox", "windowSeconds": 18000, "usedPercent": 99.0, "limitReached": true, "resetAtDisplay": fiveHourReset},
		},
	}
}

func resetCPRQuotaState(id int64) {
	cprQuotaSyncThrottle.Delete(id)
	cprQuotaResolveCache.Delete(id)
}

// useCPRQuotaSettings 把全局配置固定在缓存里，测试结束后恢复。
func useCPRQuotaSettings(t *testing.T, baseURL, adminKey string) {
	t.Helper()
	previous := cprQuotaSettingsCache.Load()
	cprQuotaSettingsCache.Store(&cachedCPRQuotaSettings{
		settings:  CPRQuotaSettings{BaseURL: normalizeCPRBaseURL(baseURL), AdminAPIKey: adminKey},
		expiresAt: time.Now().Add(time.Hour),
	})
	t.Cleanup(func() { cprQuotaSettingsCache.Store(previous) })
}

func TestIsCPRQuotaSyncAccount(t *testing.T) {
	useCPRQuotaSettings(t, "http://cpr.local:18080/", cprTestAdminKey)

	account := newCPRTestAccount(1, "http://CPR.local:18080")
	require.True(t, IsCPRQuotaSyncAccount(account))

	other := newCPRTestAccount(2, "https://relay.example.com")
	require.False(t, IsCPRQuotaSyncAccount(other), "管理 Key 不能发给其他上游")

	oauth := newCPRTestAccount(3, "http://cpr.local:18080")
	oauth.Type = AccountTypeOAuth
	require.False(t, IsCPRQuotaSyncAccount(oauth))

	useCPRQuotaSettings(t, "http://cpr.local:18080", "")
	require.False(t, IsCPRQuotaSyncAccount(account))
}

func TestNormalizeCPRBaseURL(t *testing.T) {
	require.Equal(t, "http://172.26.0.217:18080", normalizeCPRBaseURL("http://172.26.0.217:18080/v1/"))
	require.Equal(t, "https://cpr.example.com/gw", normalizeCPRBaseURL(" HTTPS://cpr.example.com/gw/v1 "))
	require.Equal(t, "", normalizeCPRBaseURL("ftp://cpr.example.com"))
	require.Equal(t, "", normalizeCPRBaseURL(""))
}

type cprSettingRepoStub struct {
	SettingRepository
	values map[string]string
}

func (r *cprSettingRepoStub) GetValue(_ context.Context, key string) (string, error) {
	if value, ok := r.values[key]; ok {
		return value, nil
	}
	return "", ErrSettingNotFound
}

func (r *cprSettingRepoStub) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

func TestUpdateCPRQuotaSettingsKeepsKeyWhenOmitted(t *testing.T) {
	previous := cprQuotaSettingsCache.Load()
	t.Cleanup(func() { cprQuotaSettingsCache.Store(previous) })
	svc := NewSettingService(&cprSettingRepoStub{values: map[string]string{}}, nil)

	key := cprTestAdminKey
	saved, err := svc.UpdateCPRQuotaSettings(context.Background(), "http://172.26.0.217:18080/v1", &key)
	require.NoError(t, err)
	require.Equal(t, "http://172.26.0.217:18080", saved.BaseURL)
	require.Equal(t, cprTestAdminKey, saved.AdminAPIKey)

	saved, err = svc.UpdateCPRQuotaSettings(context.Background(), "http://172.26.0.217:18080", nil)
	require.NoError(t, err)
	require.Equal(t, cprTestAdminKey, saved.AdminAPIKey)

	empty := ""
	saved, err = svc.UpdateCPRQuotaSettings(context.Background(), "http://172.26.0.217:18080", &empty)
	require.NoError(t, err)
	require.Empty(t, saved.AdminAPIKey)

	_, err = svc.UpdateCPRQuotaSettings(context.Background(), "not a url", nil)
	require.Error(t, err)
}

func TestBuildCPRQuotaSyncResultMapsWindows(t *testing.T) {
	refreshed := "2026-11-02T12:00:00+08:00"
	now := time.Date(2026, 11, 2, 4, 30, 0, 0, time.UTC) // 12:30 +08:00
	result := buildCPRQuotaSyncResult(cprQuotaFromMap(t, cprTestQuota(refreshed, 63.2, false, "2026-11-02 14:00:00", "2026-11-06 08:00:00")), now)

	require.Nil(t, result.exhaustedUntil)
	require.InDelta(t, 63.2, result.updates["codex_5h_used_percent"], 0.001)
	require.InDelta(t, 41.5, result.updates["codex_7d_used_percent"], 0.001)
	require.Equal(t, 300, result.updates["codex_5h_window_minutes"])
	require.Equal(t, 10080, result.updates["codex_7d_window_minutes"])
	require.Equal(t, "2026-11-02T06:00:00Z", result.updates["codex_5h_reset_at"])
	require.Equal(t, "2026-11-06T00:00:00Z", result.updates["codex_7d_reset_at"])
	require.Equal(t, "2026-11-02T04:00:00Z", result.updates["codex_usage_updated_at"])
}

func TestBuildCPRQuotaSyncResultExhausted(t *testing.T) {
	now := time.Date(2026, 11, 2, 4, 30, 0, 0, time.UTC)
	result := buildCPRQuotaSyncResult(cprQuotaFromMap(t, cprTestQuota("2026-11-02T12:00:00+08:00", 100, true, "2026-11-02 14:00:00", "—")), now)

	require.NotNil(t, result.exhaustedUntil)
	require.True(t, result.exhaustedUntil.Equal(time.Date(2026, 11, 2, 6, 0, 0, 0, time.UTC)))
	_, hasWeekReset := result.updates["codex_7d_reset_at"]
	require.False(t, hasWeekReset)
}

func TestSyncCPRQuotaSnapshotResolvesByAPIKey(t *testing.T) {
	keys := []map[string]any{
		{"id": "key_other", "prefix": "sk-other00", "groups": []map[string]any{{"id": "grp_x"}}},
		{"id": "key_1", "prefix": "sk-cpr-tri", "groups": []map[string]any{{"id": "grp_1"}}},
	}
	srv := newCPRTestServer(t, keys, nil, cprTestQuota(time.Now().Format(time.RFC3339), 12, false, "—", "—"))
	useCPRQuotaSettings(t, srv.URL, cprTestAdminKey)
	account := newCPRTestAccount(9101, srv.URL)
	resetCPRQuotaState(account.ID)
	t.Cleanup(func() { resetCPRQuotaState(account.ID) })

	result, err := syncCPRQuotaSnapshot(context.Background(), nil, account, false)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "acct_1", account.Extra[cprQuotaResolvedAccountIDExtra])
	require.Equal(t, "", account.Extra[cprQuotaLastErrorExtra])
	require.InDelta(t, 12.0, account.Extra["codex_5h_used_percent"], 0.001)
	require.Equal(t, int32(0), srv.revealCalls.Load())

	// 节流：30 秒内非强制同步不再请求。
	result, err = syncCPRQuotaSnapshot(context.Background(), nil, account, false)
	require.NoError(t, err)
	require.Nil(t, result)
	require.Equal(t, int32(1), srv.quotaCalls.Load())

	_, err = syncCPRQuotaSnapshot(context.Background(), nil, account, true)
	require.NoError(t, err)
	require.Equal(t, int32(2), srv.quotaCalls.Load())
}

func TestSyncCPRQuotaSnapshotDisambiguatesPrefixByReveal(t *testing.T) {
	keys := []map[string]any{
		{"id": "key_a", "prefix": "sk-cpr-tri", "groups": []map[string]any{{"id": "grp_x"}}},
		{"id": "key_b", "prefix": "sk-cpr-tri", "groups": []map[string]any{{"id": "grp_1"}}},
	}
	reveal := map[string]string{"key_a": "sk-cpr-trial-someone-else", "key_b": "sk-cpr-trial-abcdef123456"}
	srv := newCPRTestServer(t, keys, reveal, cprTestQuota(time.Now().Format(time.RFC3339), 5, false, "—", "—"))
	useCPRQuotaSettings(t, srv.URL, cprTestAdminKey)
	account := newCPRTestAccount(9102, srv.URL)
	resetCPRQuotaState(account.ID)
	t.Cleanup(func() { resetCPRQuotaState(account.ID) })

	_, err := syncCPRQuotaSnapshot(context.Background(), nil, account, true)
	require.NoError(t, err)
	require.Equal(t, "acct_1", account.Extra[cprQuotaResolvedAccountIDExtra])
	require.Equal(t, int32(2), srv.revealCalls.Load())
}

func TestSyncCPRQuotaSnapshotRecordsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 40101, "message": "invalid admin api key", "data": nil})
	}))
	t.Cleanup(srv.Close)
	useCPRQuotaSettings(t, srv.URL, cprTestAdminKey)
	account := newCPRTestAccount(9103, srv.URL)
	account.Extra["codex_5h_used_percent"] = 30.0
	resetCPRQuotaState(account.ID)
	t.Cleanup(func() { resetCPRQuotaState(account.ID) })

	result, err := syncCPRQuotaSnapshot(context.Background(), nil, account, true)
	require.Error(t, err)
	require.Nil(t, result)
	require.Contains(t, account.Extra[cprQuotaLastErrorExtra], "invalid admin api key")
	// 失败时保留旧快照。
	require.Equal(t, 30.0, account.Extra["codex_5h_used_percent"])
	require.False(t, cprQuotaSnapshotStale(account, time.Now()))
}

func cprQuotaFromMap(t *testing.T, raw map[string]any) cprAdminQuota {
	t.Helper()
	encoded, err := json.Marshal(raw)
	require.NoError(t, err)
	var quota cprAdminQuota
	require.NoError(t, json.Unmarshal(encoded, &quota))
	return quota
}

func TestAccountUsageService_GetUsageForCPRAPIKeyAccount(t *testing.T) {
	keys := []map[string]any{{"id": "key_1", "prefix": "sk-cpr-tri", "groups": []map[string]any{{"id": "grp_1"}}}}
	refreshed := time.Now().Add(-2 * time.Minute).Truncate(time.Second)
	resetAt := refreshed.Add(3 * time.Hour).In(time.FixedZone("CST", 8*3600))
	srv := newCPRTestServer(t, keys, nil, cprTestQuota(refreshed.In(time.FixedZone("CST", 8*3600)).Format(time.RFC3339), 77, false, resetAt.Format("2006-01-02 15:04:05"), "—"))
	useCPRQuotaSettings(t, srv.URL, cprTestAdminKey)
	account := newCPRTestAccount(9104, srv.URL)
	resetCPRQuotaState(account.ID)
	t.Cleanup(func() { resetCPRQuotaState(account.ID) })

	repo := &accountUsageCodexProbeRepo{updateExtraCh: make(chan map[string]any, 4), rateLimitCh: make(chan time.Time, 1)}
	svc := &AccountUsageService{accountRepo: repo}
	usage, err := svc.getUsageForAccount(context.Background(), account, false)
	require.NoError(t, err)
	require.NotNil(t, usage.FiveHour)
	require.InDelta(t, 77.0, usage.FiveHour.Utilization, 0.001)
	require.NotNil(t, usage.FiveHour.ResetsAt)
	require.True(t, usage.FiveHour.ResetsAt.Equal(resetAt), "resets_at=%v want %v", usage.FiveHour.ResetsAt, resetAt)

	select {
	case updates := <-repo.updateExtraCh:
		require.Equal(t, "acct_1", updates[cprQuotaResolvedAccountIDExtra])
	case <-time.After(2 * time.Second):
		t.Fatal("cpr 快照未写入 extra")
	}
}

func TestRateLimitService_Handle429_CPRPoolExhaustedFallsBackTo60sCooldown(t *testing.T) {
	keys := []map[string]any{{"id": "key_1", "prefix": "sk-cpr-tri", "groups": []map[string]any{{"id": "grp_1"}}}}
	refreshed := time.Now().Add(-1 * time.Minute).Truncate(time.Second)
	srv := newCPRTestServer(t, keys, nil, cprTestQuota(refreshed.In(time.FixedZone("CST", 8*3600)).Format(time.RFC3339), 50, false, "—", "—"))
	useCPRQuotaSettings(t, srv.URL, cprTestAdminKey)
	account := newCPRTestAccount(9105, srv.URL)
	resetCPRQuotaState(account.ID)
	t.Cleanup(func() { resetCPRQuotaState(account.ID) })

	repo := &accountUsageCodexProbeRepo{updateExtraCh: make(chan map[string]any, 4), rateLimitCh: make(chan time.Time, 1)}
	rlSvc := &RateLimitService{accountRepo: repo}
	body := []byte(`{"type":"error","error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"No eligible gateway account has quota for this request."}}`)

	before := time.Now()
	rlSvc.handle429(context.Background(), account, nil, body)

	select {
	case resetAt := <-repo.rateLimitCh:
		require.GreaterOrEqual(t, resetAt.Sub(before), 55*time.Second, "CPR pool exhaustion must cool down at least 60s even when snapshot is not exhausted")
	case <-time.After(2 * time.Second):
		t.Fatal("expected SetRateLimited to be called for CPR pool exhaustion")
	}

	require.True(t, isCPRPoolQuotaExhaustedBody(body))
	require.False(t, isCPRPoolQuotaExhaustedBody([]byte(`{"type":"response.output_text.delta","delta":"No eligible gateway account has quota"}`)), "non-error payload text must not match CPR pool exhaustion")
}

func cprBoolPtr(v bool) *bool { return &v }

func cprStrPtr(v string) *string { return &v }

func TestBuildCPRQuotaSyncResultForAccount_CreditsContinuation(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 21, 50, 0, time.UTC) // 08:21:50 +08:00
	refreshed := "2026-12-17T08:21:48+08:00"
	expectedWeekReset := time.Date(2026, 12, 21, 22, 28, 45, 0, time.UTC) // 2026-12-22 06:28:45 +08:00

	makeBaseAccount := func(status string, autoUse *bool, quotaLimitReached bool, credits *cprAdminQuotaCredits) cprAdminAccount {
		limitID := "codex"
		weekSeconds := int64(604800)
		weekUsed := 100.0
		return cprAdminAccount{
			ID:                  "acct_1",
			Provider:            "openai",
			Status:              status,
			AutoUseQuotaCredits: autoUse,
			Quota: cprAdminQuota{
				RefreshedAt:  &refreshed,
				LimitReached: quotaLimitReached,
				Windows: []cprAdminQuotaWindow{
					{
						Key:            "codex:604800s",
						LimitID:        &limitID,
						WindowSeconds:  &weekSeconds,
						UsedPercent:    &weekUsed,
						LimitReached:   true,
						ResetAtDisplay: "2026-12-22 06:28:45",
					},
				},
				Credits: credits,
			},
		}
	}

	tests := []struct {
		name            string
		account         cprAdminAccount
		expectExhausted bool
	}{
		{
			name: "auto_use_enabled_with_positive_credits_allows_continuation",
			account: makeBaseAccount("normal", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("62295.6797800000"),
			}),
			expectExhausted: false,
		},
		{
			name: "auto_use_enabled_with_unlimited_credits_allows_continuation",
			account: makeBaseAccount("normal", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				Unlimited: true,
			}),
			expectExhausted: false,
		},
		{
			name: "auto_use_enabled_with_hidden_balance_allows_continuation",
			account: makeBaseAccount("normal", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    nil,
			}),
			expectExhausted: false,
		},
		{
			name: "auto_use_disabled_still_marks_exhausted_even_with_credits",
			account: makeBaseAccount("normal", cprBoolPtr(false), false, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("62295.6797800000"),
			}),
			expectExhausted: true,
		},
		{
			name: "authoritative_quota_limit_reached_still_marks_exhausted",
			account: makeBaseAccount("normal", cprBoolPtr(true), true, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("62295.6797800000"),
			}),
			expectExhausted: true,
		},
		{
			name: "authoritative_status_quota_exhausted_still_marks_exhausted",
			account: makeBaseAccount("quota_exhausted", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("62295.6797800000"),
			}),
			expectExhausted: true,
		},
		{
			name: "overage_limit_reached_marks_exhausted",
			account: makeBaseAccount("normal", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				HasCredits:          true,
				Balance:             cprStrPtr("62295.6797800000"),
				OverageLimitReached: true,
			}),
			expectExhausted: true,
		},
		{
			name: "zero_credit_balance_marks_exhausted",
			account: makeBaseAccount("normal", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("0.00"),
			}),
			expectExhausted: true,
		},
		{
			name: "invalid_credit_balance_fails_closed",
			account: makeBaseAccount("normal", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("not-a-number"),
			}),
			expectExhausted: true,
		},
		{
			name: "no_credits_marks_exhausted",
			account: makeBaseAccount("normal", cprBoolPtr(true), false, &cprAdminQuotaCredits{
				HasCredits: false,
				Balance:    cprStrPtr("0"),
			}),
			expectExhausted: true,
		},
		{
			name: "omitted_auto_use_trusts_non_exhausted_cpr_with_credits",
			account: makeBaseAccount("normal", nil, false, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("100"),
			}),
			expectExhausted: false,
		},
		{
			name: "omitted_auto_use_still_locks_when_cpr_limit_reached",
			account: makeBaseAccount("quota_exhausted", nil, true, &cprAdminQuotaCredits{
				HasCredits: true,
				Balance:    cprStrPtr("100"),
			}),
			expectExhausted: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := buildCPRQuotaSyncResultForAccount(tc.account, now)
			require.InDelta(t, 100.0, result.updates["codex_7d_used_percent"], 0.001, "display snapshot must still update")
			require.Equal(t, expectedWeekReset.Format(time.RFC3339), result.updates["codex_7d_reset_at"])
			if tc.expectExhausted {
				require.NotNil(t, result.exhaustedUntil)
				require.True(t, result.exhaustedUntil.Equal(expectedWeekReset))
			} else {
				require.Nil(t, result.exhaustedUntil)
			}
		})
	}
}

func TestRateLimitService_Handle429_CPRCreditsContinuationProtectsAgainstTransient429LongLock(t *testing.T) {
	keys := []map[string]any{{"id": "key_1", "prefix": "sk-cpr-tri", "groups": []map[string]any{{"id": "grp_1"}}}}
	cst := time.FixedZone("CST", 8*3600)
	refreshed := time.Now().Add(-10 * time.Second).In(cst)
	weekReset := time.Now().Add(5 * 24 * time.Hour).In(cst)

	cprAccount := map[string]any{
		"id":                  "acct_1",
		"provider":            "openai",
		"status":              "normal",
		"autoUseQuotaCredits": true,
		"quota": map[string]any{
			"refreshedAt":      refreshed.Format(time.RFC3339),
			"limitReached":     false,
			"rateLimitedUntil": nil,
			"windows": []map[string]any{
				{
					"key":            "codex:604800s",
					"limitId":        "codex",
					"windowSeconds":  604800,
					"usedPercent":    100.0,
					"limitReached":   true,
					"resetAtDisplay": weekReset.Format("2006-01-02 15:04:05"),
				},
			},
			"credits": map[string]any{
				"hasCredits": true,
				"unlimited":  false,
				"balance":    "62295.6797800000",
			},
		},
	}

	srv := newCPRTestServerWithAccount(t, keys, nil, cprAccount)
	useCPRQuotaSettings(t, srv.URL, cprTestAdminKey)

	t.Run("transient concurrency_queue_timeout uses short fallback cooldown instead of 5d lock", func(t *testing.T) {
		account := newCPRTestAccount(9106, srv.URL)
		resetCPRQuotaState(account.ID)
		t.Cleanup(func() { resetCPRQuotaState(account.ID) })

		repo := &accountUsageCodexProbeRepo{updateExtraCh: make(chan map[string]any, 4), rateLimitCh: make(chan time.Time, 1)}
		rlSvc := &RateLimitService{accountRepo: repo}
		queueTimeoutBody := []byte(`{"response":{"error":{"code":"concurrency_queue_timeout","message":"The request timed out in the gateway queue.","type":"rate_limit_error"},"status":"failed"},"type":"response.failed"}`)

		before := time.Now()
		rlSvc.handle429(context.Background(), account, nil, queueTimeoutBody)

		select {
		case resetAt := <-repo.rateLimitCh:
			cooldown := resetAt.Sub(before)
			require.Less(t, cooldown, time.Minute, "must NOT lock account until 5-day weekly reset while continuing on credits")
		case <-time.After(2 * time.Second):
			t.Fatal("expected fallback short cooldown SetRateLimited call")
		}
		require.InDelta(t, 100.0, account.Extra["codex_7d_used_percent"], 0.001)
	})

	t.Run("pool exhausted body still triggers 60s safety cooldown even if snapshot lags", func(t *testing.T) {
		account := newCPRTestAccount(9107, srv.URL)
		resetCPRQuotaState(account.ID)
		t.Cleanup(func() { resetCPRQuotaState(account.ID) })

		repo := &accountUsageCodexProbeRepo{updateExtraCh: make(chan map[string]any, 4), rateLimitCh: make(chan time.Time, 1)}
		rlSvc := &RateLimitService{accountRepo: repo}
		exhaustedBody := []byte(`{"error":{"code":"usage_limit_reached","message":"No eligible gateway account has quota for this request.","type":"usage_limit_reached"}}`)

		before := time.Now()
		rlSvc.handle429(context.Background(), account, nil, exhaustedBody)

		select {
		case resetAt := <-repo.rateLimitCh:
			cooldown := resetAt.Sub(before)
			require.GreaterOrEqual(t, cooldown, 55*time.Second)
			require.Less(t, cooldown, 2*time.Minute)
		case <-time.After(2 * time.Second):
			t.Fatal("expected 60s cpr_pool_exhausted cooldown")
		}
	})
}
