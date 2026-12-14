//go:build integration

package repository

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func seedOccupiedVoices(t *testing.T, user, account int64, n int) {
	t.Helper()
	_, err := integrationDB.Exec(`INSERT INTO user_custom_voices(public_id,user_id,account_id,provider,platform,upstream_voice_id,status)
		SELECT $1 || i,$2,$3,'dashscope','openai',$1 || i,'ready' FROM generate_series(1,$4::int) AS i`, uuid.NewString(), user, account, n)
	require.NoError(t, err)
}

func TestCLIM3MembershipVoiceLimits(t *testing.T) {
	for _, tc := range []struct {
		level, limit int
		custom       bool
	}{{0, 0, false}, {1, 1, false}, {2, 2, false}, {4, 4, false}, {5, 2, true}, {6, 0, true}} {
		t.Run(fmt.Sprint(tc.level), func(t *testing.T) {
			f := newM3(t)
			store := NewMembershipRepository(integrationDB)
			_, err := store.SetOverride(t.Context(), f.uid, f.uid, &tc.level, "test")
			require.NoError(t, err)
			if tc.custom {
				var before *int
				require.NoError(t, integrationDB.QueryRow(`SELECT max_custom_voices FROM membership_tiers WHERE level=$1`, tc.level).Scan(&before))
				_, err = integrationDB.Exec(`UPDATE membership_tiers SET max_custom_voices=$1 WHERE level=$2`, tc.limit, tc.level)
				require.NoError(t, err)
				t.Cleanup(func() {
					_, err := integrationDB.Exec(`UPDATE membership_tiers SET max_custom_voices=$1 WHERE level=$2`, before, tc.level)
					require.NoError(t, err)
				})
			}
			used := max(0, tc.limit-1)
			if tc.limit == 0 {
				used = 1 // a downgraded member can still see existing usage
			}
			seedOccupiedVoices(t, f.uid, f.aid, used)
			caps := m2Call(f.r, "GET", "/api/v1/cli/v1/capabilities", f.token, "", "")
			require.Equal(t, 200, caps.Code, caps.Body.String())
			require.Equal(t, fmt.Sprint(tc.limit), gjson.Get(caps.Body.String(), "data.modules.voice_clone.max_voices_per_user").Raw)
			q := m2Call(f.r, "POST", "/api/v1/cli/v1/voices/enroll/quote", f.token, "", `{"target_model":"`+m3model+`"}`)
			require.Equal(t, 200, q.Code, q.Body.String())
			require.Equal(t, fmt.Sprint(tc.limit), gjson.Get(q.Body.String(), "data.max_voices").Raw)
			require.EqualValues(t, used, gjson.Get(q.Body.String(), "data.used_voices").Int())
			if tc.limit > 0 {
				ok := f.enroll(t, "allowed-at-boundary")
				require.Equal(t, 201, ok.Code, ok.Body.String())
			}
			denied := f.enroll(t, "denied-at-boundary")
			require.Equal(t, 422, denied.Code, denied.Body.String())
			require.Equal(t, "VOICE_QUOTA_EXCEEDED", gjson.Get(denied.Body.String(), "reason").String())
			require.EqualValues(t, min(1, tc.limit), f.up.calls.Load())
		})
	}
}

func TestCLIM3WalletSlotInventory(t *testing.T) {
	f := newM3(t)
	type snapshot struct {
		Slots   []service.AudioAccountVoiceSlot `json:"account_slots"`
		Summary service.AudioVoiceSlotsSummary  `json:"summary"`
		Counts  map[int64]int                   `json:"account_voice_counts"`
	}
	read := func(method, body string) snapshot {
		t.Helper()
		r := m2Call(f.r, method, "/admin-wallet-test", "", "", body)
		require.Equal(t, 200, r.Code, r.Body.String())
		var v struct{ Data snapshot }
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &v))
		return v.Data
	}
	before := read("GET", "")
	states := map[int64]string{f.aid: "normal"}
	for _, tc := range []struct {
		n      int
		status string
	}{{800, "warning"}, {950, "critical"}, {1000, "full"}} {
		a := mustCreateAccount(t, testEntClient(t), &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://dashscope.aliyuncs.com/compatible-mode/v1"}})
		cleanupCommittedAccount(t, a.ID)
		seedOccupiedVoices(t, f.uid, a.ID, tc.n)
		states[a.ID] = tc.status
		if tc.n == 1000 {
			_, err := integrationDB.Exec(`UPDATE accounts SET status='disabled',schedulable=false WHERE id=$1`, a.ID)
			require.NoError(t, err)
		}
	}
	outside := mustCreateAccount(t, testEntClient(t), &service.Account{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	cleanupCommittedAccount(t, outside.ID)
	check := func(s snapshot, pool bool) {
		t.Helper()
		var prev int64
		var found int
		for _, a := range s.Slots {
			require.Greater(t, a.AccountID, prev)
			prev = a.AccountID
			require.NotEqual(t, outside.ID, a.AccountID)
			require.Equal(t, pool && a.AccountID == f.aid, a.InWalletPool)
			if level, ok := states[a.AccountID]; ok {
				found++
				require.Equal(t, level, a.StatusLevel)
				require.Equal(t, 1000, a.HardLimit)
				require.Equal(t, 800, a.SoftLimit)
				require.NotEmpty(t, a.AccountName)
				require.Equal(t, "openai", a.Platform)
				if level == "full" {
					require.False(t, a.Schedulable)
					require.Equal(t, "disabled", a.Status)
				}
			}
		}
		require.Equal(t, 4, found)
		require.Equal(t, before.Summary.TotalAccounts+3, s.Summary.TotalAccounts)
		require.Equal(t, 1000*len(s.Slots), s.Summary.TotalHardLimit)
		require.Equal(t, before.Summary.TotalUsedSlots+2750, s.Summary.TotalUsedSlots)
		require.Equal(t, before.Summary.WarningAccounts+2, s.Summary.WarningAccounts)
		require.Equal(t, before.Summary.FullAccounts+1, s.Summary.FullAccounts)
		require.Equal(t, 800, s.Summary.SoftLimit)
		if pool {
			require.Equal(t, map[int64]int{f.aid: 0}, s.Counts)
		} else {
			require.Equal(t, map[int64]int{}, s.Counts)
		}
	}
	check(read("GET", ""), true)
	b, err := json.Marshal(map[string]any{"expected": f.w, "config": service.DefaultAudioWallet()})
	require.NoError(t, err)
	check(read("PUT", string(b)), false)
	_, err = integrationDB.Exec(`DELETE FROM settings WHERE key='audio_studio_wallet'`)
	require.NoError(t, err)
	check(read("GET", ""), false)
}
