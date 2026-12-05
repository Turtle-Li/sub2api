package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/rewards"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

const (
	userRewards   = "/api/v1/rewards/"
	adminRewards  = "/api/v1/admin/rewards/"
	coreGrant     = "/internal/v1/wallet/bonus-credits/grant"
	cardUsage     = "/ext-internal/v1/cards/usage-events"
	activityStats = "/ext-internal/v1/rewards/admin-activity-stats"
	rewardTestIP  = "203.0.113.41"
)

type rewardMap = map[string]any

type hopTrace struct {
	path, key, service, assertion string
	request, response             []byte
	status                        int
	dropped                       bool
}

type grantGate struct {
	arrived chan hopTrace
	release chan struct{}
}

type rewardHop struct {
	mu                    sync.Mutex
	traces                []hopTrace
	dropAck, timeoutStats bool
	gate                  *grantGate
}

func (h *rewardHop) tracesFor(path string) []hopTrace {
	h.mu.Lock()
	defer h.mu.Unlock()
	var traces []hopTrace
	for _, trace := range h.traces {
		if trace.path == path {
			traces = append(traces, trace)
		}
	}
	return traces
}

func (h *rewardHop) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.traces)
}

func (h *rewardHop) drop(on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dropAck = on
}

func (h *rewardHop) statsTimeout(on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.timeoutStats = on
}

func (h *rewardHop) holdNextGrant() *grantGate {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gate = &grantGate{arrived: make(chan hopTrace, 1), release: make(chan struct{})}
	return h.gate
}

func (h *rewardHop) server(t *testing.T, destination string) *httptest.Server {
	t.Helper()
	// Do not inject X-Forwarded-For, normalize the URI, follow redirects or
	// re-sign. Both subprocesses must authenticate exactly what their peer sent.
	transport := &http.Transport{DisableKeepAlives: true}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, src *http.Request) {
		path := src.URL.Path
		raw, err := io.ReadAll(src.Body)
		if err != nil {
			http.Error(w, "hop read failed", 502)
			return
		}
		trace := hopTrace{path: path, key: src.Header.Get("Idempotency-Key"), service: src.Header.Get("X-Sub2-Service"),
			assertion: src.Header.Get(assertion.Header), request: raw}
		h.mu.Lock()
		timeout, drop := h.timeoutStats && path == activityStats, h.dropAck && path == coreGrant
		var gate *grantGate
		if path == coreGrant && h.gate != nil {
			gate, h.gate = h.gate, nil
		}
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			h.traces = append(h.traces, trace)
			h.mu.Unlock()
		}()
		if timeout {
			select {
			case <-src.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		if gate != nil {
			gate.arrived <- trace
			select {
			case <-gate.release:
			case <-src.Context().Done():
				return
			}
		}
		req, err := http.NewRequestWithContext(src.Context(), src.Method, destination+src.RequestURI, bytes.NewReader(raw))
		if err != nil {
			http.Error(w, "hop request failed", 502)
			return
		}
		req.Header = src.Header.Clone()
		res, err := client.Do(req)
		if err != nil {
			http.Error(w, "hop destination unavailable", 502)
			return
		}
		defer res.Body.Close()
		trace.status = res.StatusCode
		trace.response, err = io.ReadAll(res.Body)
		if err != nil {
			http.Error(w, "hop response failed", 502)
			return
		}
		if drop && res.StatusCode == 200 {
			trace.dropped = true
			// Closing the HTTP connection emits no HTTP status or response bytes.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		for name, values := range res.Header {
			w.Header()[name] = values
		}
		w.WriteHeader(res.StatusCode)
		_, _ = w.Write(trace.response)
	}))
	t.Cleanup(server.Close)
	return server
}

type rewardsE2E struct {
	t                                                   *testing.T
	ctx                                                 context.Context
	client                                              *http.Client
	core, ext                                           *pgxpool.Pool
	coreAddr, extAddr, logs, keys, coreToExt, extToCore string
	coreBin, extBin                                     string
	fromCore, fromExt                                   rewardHop
	tokens                                              map[string]json.RawMessage
}

func newRewardsE2E(t *testing.T) *rewardsE2E {
	t.Helper()
	coreBin, extBin := os.Getenv("SUB2_EXT_E2E_CORE_BINARY"), os.Getenv("SUB2_EXT_E2E_EXT_BINARY")
	if coreBin == "" || extBin == "" {
		if os.Getenv("SUB2_EXT_E2E_REQUIRED") == "1" {
			t.Fatal("run-local.sh did not supply both cross-process binaries")
		}
		t.Skip("cross-process binaries are supplied by integration_test/run-local.sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
	t.Cleanup(cancel)
	h := &rewardsE2E{t: t, ctx: ctx, client: &http.Client{Timeout: 16 * time.Second}, coreBin: coreBin, extBin: extBin,
		coreAddr: unusedAddress(t), extAddr: unusedAddress(t), logs: os.Getenv("SUB2_EXT_E2E_LOG_DIR"), keys: t.TempDir()}
	if h.logs == "" {
		h.logs = t.TempDir()
	}
	require.NotEmpty(t, os.Getenv("SUB2_EXT_E2E_REDIS_ADDR"))
	require.NotEmpty(t, os.Getenv("SUB2_EXT_E2E_CORE_PG_DSN"))
	require.NotEmpty(t, os.Getenv("SUB2_EXT_TEST_PG_DSN"))
	var err error
	h.core, err = pgxpool.New(ctx, os.Getenv("SUB2_EXT_E2E_CORE_PG_DSN"))
	require.NoError(t, err)
	t.Cleanup(h.core.Close)
	h.ext, err = pgxpool.New(ctx, os.Getenv("SUB2_EXT_TEST_PG_DSN"))
	require.NoError(t, err)
	t.Cleanup(h.ext.Close)
	for keyFile, value := range map[string]string{
		"outbound.json": `{"secret":"` + strings.Repeat("ext-outbound-", 3) + `"}`,
		"bridge.json":   `{"secret":"` + strings.Repeat("core-bridge-", 3) + `","scopes":["rewards:proxy"]}`,
		"webhook.json":  `{"secret":"` + strings.Repeat("core-webhook-", 3) + `","scopes":["events:deliver"]}`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(h.keys, keyFile), []byte(value), 0600))
	}
	h.coreToExt = h.fromCore.server(t, "http://"+h.extAddr).URL
	h.extToCore = h.fromExt.server(t, "http://"+h.coreAddr).URL
	return h
}

func (h *rewardsE2E) startCore(t *testing.T, tag, state string) func() {
	t.Helper()
	stop := runProcess(h.t, h.ctx, filepath.Join(h.logs, "rewards-core-"+tag+".log"), h.coreBin,
		[]string{"-test.run=^TestExtBridgeCoreFixtureProcess$", "-test.v"}, map[string]string{
			"PHASE1A_CORE_FIXTURE_DSN":    os.Getenv("SUB2_EXT_E2E_CORE_PG_DSN"),
			"PHASE1A_CORE_FIXTURE_REDIS":  os.Getenv("SUB2_EXT_E2E_REDIS_ADDR"),
			"PHASE1A_CORE_FIXTURE_LISTEN": h.coreAddr, "PHASE1A_CORE_FIXTURE_EXT": h.coreToExt,
			"PHASE1A_CORE_FIXTURE_MODE": "core", "PHASE1B_REWARDS_STATE": state,
			"PHASE1B_WEBHOOK_SECRET": strings.Repeat("core-webhook-", 3), "GIN_MODE": "release",
		})
	waitHTTP(t, h.client, "http://"+h.coreAddr+"/fixture-tokens")
	res := h.call(t, "GET", "/fixture-tokens", "", nil)
	require.Equal(t, 200, res.status, string(res.body))
	require.NoError(t, json.Unmarshal(res.body, &h.tokens))
	return stop
}

func (h *rewardsE2E) startExt(t *testing.T, tag string, paused bool, signal os.Signal) func() {
	t.Helper()
	stop := runProcess(h.t, h.ctx, filepath.Join(h.logs, "rewards-ext-"+tag+".log"), h.extBin, nil, map[string]string{
		"GIN_MODE": "release", "SUB2_EXT_PG_DSN": os.Getenv("SUB2_EXT_TEST_PG_DSN"), "SUB2_EXT_LISTEN_ADDRESS": h.extAddr,
		"SUB2_EXT_CORE_BASE_URL": h.extToCore, "SUB2_EXT_MAINTENANCE_PAUSED": strconv.FormatBool(paused),
		"SUB2_EXT_OUTBOUND_FILE": filepath.Join(h.keys, "outbound.json"), "SUB2_EXT_INBOUND_BRIDGE_FILE": filepath.Join(h.keys, "bridge.json"),
		"SUB2_EXT_INBOUND_WEBHOOK_FILE": filepath.Join(h.keys, "webhook.json"),
	}, signal)
	waitHTTP(t, h.client, "http://"+h.extAddr+"/readyz")
	return stop
}

func (h *rewardsE2E) uid(t *testing.T, name string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, json.Unmarshal(h.tokens[name+"_id"], &id))
	require.Greater(t, id, int64(0))
	return id
}

func (h *rewardsE2E) request(method, path, identity string, body any) (response, error) {
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return response{}, err
		}
	}
	req, err := http.NewRequestWithContext(h.ctx, method, "http://"+h.coreAddr+path, bytes.NewReader(raw))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "phase1b-real-rewards-fixture")
	req.Header.Set("X-Forwarded-For", rewardTestIP)
	if identity != "" {
		var token string
		if err = json.Unmarshal(h.tokens[identity], &token); err != nil {
			return response{}, err
		}
		if identity == "restricted_admin_key" {
			req.Header.Set("X-Api-Key", token)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	res, err := h.client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer res.Body.Close()
	raw, err = io.ReadAll(res.Body)
	return response{res.StatusCode, res.Header, raw}, err
}

func (h *rewardsE2E) call(t *testing.T, method, path, identity string, body any) response {
	t.Helper()
	res, err := h.request(method, path, identity, body)
	require.NoError(t, err)
	return res
}

func rewardData(t *testing.T, res response) json.RawMessage {
	t.Helper()
	require.Equal(t, 200, res.status, string(res.body))
	var envelope struct{ Data json.RawMessage }
	require.NoError(t, json.Unmarshal(res.body, &envelope))
	require.NotEmpty(t, envelope.Data)
	return envelope.Data
}

func rewardObject(t *testing.T, data []byte) rewardMap {
	t.Helper()
	var out rewardMap
	require.NoError(t, json.Unmarshal(data, &out))
	require.NotNil(t, out)
	return out
}

func rewardError(t *testing.T, res response, status int, code string) {
	t.Helper()
	require.Equal(t, status, res.status, string(res.body))
	if code == "" {
		return
	}
	obj := rewardObject(t, res.body)
	switch nested := obj["error"].(type) {
	case map[string]any:
		require.Equal(t, code, nested["code"], string(res.body))
	default:
		if direct, ok := obj["code"].(string); ok {
			require.Equal(t, code, direct, string(res.body))
		} else {
			require.Equal(t, code, obj["reason"], string(res.body))
		}
	}
}

func (h *rewardsE2E) user(t *testing.T, method, path, who string, body any) rewardMap {
	t.Helper()
	return rewardObject(t, rewardData(t, h.call(t, method, userRewards+path, who, body)))
}

func (h *rewardsE2E) admin(t *testing.T, method, path string, body any) rewardMap {
	t.Helper()
	return rewardObject(t, rewardData(t, h.call(t, method, adminRewards+path, "admin", body)))
}

func scalar[T any](t *testing.T, db *pgxpool.Pool, q string, args ...any) T {
	t.Helper()
	var v T
	require.NoError(t, db.QueryRow(t.Context(), q, args...).Scan(&v))
	return v
}

func writeSQL(t *testing.T, db *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	_, err := db.Exec(t.Context(), q, args...)
	require.NoError(t, err)
}

func waitScalar[T comparable](t *testing.T, db *pgxpool.Pool, want T, q string, args ...any) {
	t.Helper()
	require.Eventually(t, func() bool { var v T; return db.QueryRow(t.Context(), q, args...).Scan(&v) == nil && v == want }, 32*time.Second, 60*time.Millisecond, q)
}

func (h *rewardsE2E) publish(t *testing.T, max float64) rewards.RewardConfigView {
	t.Helper()
	var view rewards.RewardConfigView
	require.NoError(t, json.Unmarshal(rewardData(t, h.call(t, "GET", adminRewards+"config", "admin", nil)), &view))
	c := &view.Config
	c.Enabled, c.CheckinEnabled, c.LotteryEnabled, c.FarmEnabled, c.MinigamesEnabled = true, true, true, true, true
	c.Timezone = "UTC"
	c.Eligibility.MinTotalRecharged = 50
	c.Eligibility.MinMembershipLevel = 1
	c.Eligibility.MatchMode = "or"
	c.AntiAbuse.RequireCaptcha = true
	c.AntiAbuse.MinChallengeDelayMS = 150
	c.AntiAbuse.MaxCheckinsPerIPDaily = 100
	c.AntiAbuse.MaxActiveBonusBalance = max
	c.AntiAbuse.DailyGlobalCreditBudget = 100
	c.Checkin.RewardMode, c.Checkin.FixedCredit, c.Checkin.StreakBonusCredit, c.Checkin.CycleDays = "fixed", .60, .50, 2
	for i := range c.Checkin.LevelMultipliers {
		c.Checkin.LevelMultipliers[i] = 10000
	}
	c.Checkin.StreakBonusLotteryTickets = 2
	c.Checkin.DailyBonusMode = "fixed_all"
	c.Checkin.DailyBonusItems = []rewards.CheckinBonusItem{{ID: "water", Name: "Water", Type: "water_drops", Amount: 2, Enabled: true},
		{ID: "ticket", Name: "Ticket", Type: "lottery_ticket", Amount: 2, Enabled: true}}
	c.Lottery.DailyDrawLimit = 1
	c.Lottery.Prizes = []rewards.RewardPrize{{ID: "credit", Name: "Credit", Type: "bonus_credit", Amount: .30, Weight: 1, Enabled: true}}
	c.Farm.ExchangeItems = []rewards.RewardExchange{{ID: "credit", Name: "Credit", TargetType: "bonus_credit", RewardAmount: .30, CostCoins: 25, WeeklyLimit: 1, Enabled: true}}
	c.Minigames.DailyClaimEnabled = true
	c.Minigames.DailyRewardBonusCredit = .20
	c.Minigames.DailyRewardCoins = 5
	c.Minigames.DailyRewardWaterDrops = 3
	c.Cards.Enabled = true
	c.Cards.Sources.API.Enabled = true
	c.Cards.Sources.API.DailySoftCap = 1
	c.Cards.Sources.API.AfterCapMultiplier = 0
	c.Cards.Sources.API.MaxChance = 1
	for i := range c.Cards.Sources.API.Curve {
		c.Cards.Sources.API.Curve[i].Chance = 1
	}
	c.Cards.Sources.Checkin.Enabled = false
	c.Cards.Sources.Lottery.Enabled = false
	c.Cards.Sources.Minigame.Enabled = false
	c.Cards.Sources.Farm.Enabled = false
	require.NoError(t, json.Unmarshal(rewardData(t, h.call(t, "PUT", adminRewards+"config", "admin", rewardMap{"revision": view.Revision, "config": c})), &view))
	return view
}

func (h *rewardsE2E) proof(t *testing.T, who, action string) rewardMap {
	t.Helper()
	ch := h.user(t, "POST", "challenge", who, rewardMap{"action": action})
	require.NotEmpty(t, ch["challenge_id"])
	time.Sleep(time.Duration(ch["min_delay_ms"].(float64)+25) * time.Millisecond)
	return rewardMap{"challenge_id": ch["challenge_id"], "turnstile_token": "fixture-proof-for-" + rewardTestIP}
}

func (h *rewardsE2E) offer(t *testing.T, who, key string) {
	t.Helper()
	res := h.call(t, "POST", "/fixture-offer-usage", "", rewardMap{"UserID": h.uid(t, who), "Amount": 10, "IdemKey": key, "Detail": "fixture usage"})
	require.Equal(t, 202, res.status, string(res.body))
}

func (h *rewardsE2E) ledger(t *testing.T, uid int64) int64 {
	t.Helper()
	return scalar[int64](t, h.core, `SELECT count(*) FROM bonus_credit_ledger WHERE user_id=$1`, uid)
}

func TestCrossProcessRewardsCutoverAndRollback(t *testing.T) {
	h := newRewardsE2E(t)
	var stopCore, stopExt func()
	var day string
	grant := func(t *testing.T, who string, amount float64, key string) rewardMap {
		return h.admin(t, "POST", "grants", rewardMap{"user_id": h.uid(t, who), "amount": amount, "notes": "fixture " + key, "idempotency_key": key})
	}
	grantTraces := func(t *testing.T, uid int64) []hopTrace {
		t.Helper()
		var matches []hopTrace
		for _, trace := range h.fromExt.tracesFor(coreGrant) {
			var req coreclient.BonusGrantRequest
			require.NoError(t, json.Unmarshal(trace.request, &req))
			if req.UserID == uid {
				matches = append(matches, trace)
			}
		}
		return matches
	}

	if !t.Run("retired_core_fail_closed_and_ext_bootstrap", func(t *testing.T) {
		// Core in retired "core" state fails closed on removed local rewards routes
		// while keeping retained bonus ledger admin routes operational.
		stopCore = h.startCore(t, "retired-core", "core")
		rewardError(t, h.call(t, "GET", userRewards+"overview", "native", nil), 503, "MODULE_MOVED_TO_EXT")
		rewardError(t, h.call(t, "POST", userRewards+"checkin", "native", nil), 503, "MODULE_MOVED_TO_EXT")
		rewardError(t, h.call(t, "GET", adminRewards+"config", "admin", nil), 503, "MODULE_MOVED_TO_EXT")
		rewardError(t, h.call(t, "PUT", adminRewards+"config", "admin", rewardMap{}), 503, "MODULE_MOVED_TO_EXT")
		rewardError(t, h.call(t, "GET", adminRewards+"cards/catalog", "admin", nil), 503, "MODULE_MOVED_TO_EXT")
		coreBuckets := h.admin(t, "GET", "buckets", nil)
		require.Equal(t, float64(0), coreBuckets["total"])
		coreStats := h.admin(t, "GET", "stats", nil)
		require.Equal(t, true, coreStats["ext_degraded"])
		h.offer(t, "native", "retired-core-ignored")
		require.Zero(t, h.fromCore.count(), "retired core state must not forward to Ext")
		require.Zero(t, scalar[int64](t, h.core, `SELECT count(*) FROM user_card_drop_events WHERE idempotency_key='retired-core-ignored'`))
		stopCore()

		stopCore = h.startCore(t, "extension", "ext")
		stopExt = h.startExt(t, "before-kill", false, os.Kill)
		const policy = `SELECT value::jsonb->>'revision' FROM settings WHERE key='ext_rewards_policy_snapshot'`
		cfg := h.publish(t, 8)
		waitScalar(t, h.core, strconv.FormatInt(cfg.Revision, 10), policy)
		uid := h.uid(t, "native")
		checked := h.user(t, "POST", "checkin", "native", h.proof(t, "native", "checkin"))
		day = checked["checkin_date"].(string)
		require.Equal(t, float64(.60), checked["final_credit"])
		h.user(t, "POST", "lottery/draw", "native", nil)
		var crop string
		for _, c := range cfg.Config.Farm.Crops {
			if c.Enabled && !c.RareOnly {
				crop = c.Key
				break
			}
		}
		require.NotEmpty(t, crop)
		writeSQL(t, h.ext, `UPDATE user_reward_wallets SET seed_inventory=jsonb_build_object($2::text,5) WHERE user_id=$1`, uid, crop)
		h.user(t, "POST", "farm/plant", "native", rewardMap{"crop_key": crop, "plot_indexes": []int{0}})
		h.user(t, "POST", "minigames/score", "native", rewardMap{"game_key": "2048", "score": 90000, "meta": rewardMap{"level": 2}})
		proof := h.proof(t, "native", "minigame_claim")
		proof["game_key"], proof["score"] = "2048", 90000
		h.user(t, "POST", "minigames/claim", "native", proof)
		require.Equal(t, int64(1), scalar[int64](t, h.ext, `SELECT count(*) FROM user_checkin_records WHERE user_id=$1 AND status='committed'`, uid))
		require.Zero(t, scalar[int64](t, h.core, `SELECT count(*) FROM user_checkin_records WHERE user_id=$1`, uid))
		require.Zero(t, scalar[int64](t, h.core, `SELECT count(*) FROM reward_activity_logs WHERE user_id=$1`, uid))
		require.Equal(t, int64(3), h.ledger(t, uid))
	}) {
		return
	}

	if !t.Run("ordered_checkin_cap_captcha_and_public_credits", func(t *testing.T) {
		const policy = `SELECT value::jsonb->>'revision' FROM settings WHERE key='ext_rewards_policy_snapshot'`
		captchaBefore := 0
		if existing, ok := rewardObject(t, h.call(t, "GET", "/fixture-captcha", "", nil).body)["verified_client_ips"].([]any); ok {
			captchaBefore = len(existing)
		}
		view := h.publish(t, 1)
		waitScalar(t, h.core, strconv.FormatInt(view.Revision, 10), policy)
		bridge := h.fromCore.tracesFor(adminRewards + "config")
		require.NotEmpty(t, bridge)
		signed, err := assertion.Parse(bridge[len(bridge)-1].assertion)
		require.NoError(t, err)
		require.Equal(t, "admin", signed.Role)
		require.Equal(t, "core-bridge", bridge[len(bridge)-1].service)
		checkin := func(who string, preload float64) (rewardMap, coreclient.BonusGrantResponse) {
			uid := h.uid(t, who)
			grant(t, who, preload, "preload-"+who)
			writeSQL(t, h.ext, `INSERT INTO user_reward_wallets(user_id,current_streak,longest_streak,last_checkin_date) VALUES ($1,1,1,$2::date-1)`, uid, day)
			data := h.user(t, "POST", "checkin", who, h.proof(t, who, "checkin"))
			require.Equal(t, float64(2), data["cycle_day"])
			traces := grantTraces(t, uid)
			require.Len(t, traces, 1)
			require.Equal(t, 200, traces[0].status, string(traces[0].response))
			var req coreclient.BonusGrantRequest
			require.NoError(t, json.Unmarshal(traces[0].request, &req))
			require.Equal(t, "clip", req.CapPolicy)
			require.Len(t, req.Items, 2)
			require.Equal(t, "checkin_daily", req.Items[0].ItemKey)
			require.Equal(t, "checkin_streak", req.Items[1].ItemKey)
			var result coreclient.BonusGrantResponse
			require.NoError(t, json.Unmarshal(traces[0].response, &result))
			require.Len(t, result.Items, 2)
			return data, result
		}
		data, result := checkin("user", .25)
		require.InDelta(t, .60, result.Items[0].Granted, 1e-8)
		require.InDelta(t, .15, result.Items[1].Granted, 1e-8)
		require.False(t, result.Items[0].Clipped)
		require.True(t, result.Items[1].Clipped)
		require.InDelta(t, .75, data["granted"], 1e-8)
		uid := h.uid(t, "user")
		require.Equal(t, int64(3), h.ledger(t, uid))
		require.InDelta(t, 1, scalar[float64](t, h.core, `SELECT granted_amount FROM bonus_balance_buckets WHERE user_id=$1 AND status='active'`, uid), 1e-8)
		require.Equal(t, int64(2), scalar[int64](t, h.core, `SELECT count(*) FROM bonus_credit_ledger WHERE user_id=$1 AND notes LIKE 'sub2-ext-grant-v1:%'`, uid))
		credits := h.user(t, "GET", "credits?event_type=grant", "user", nil)
		require.Equal(t, float64(3), credits["total"])
		notes := map[string]string{}
		for _, row := range credits["items"].([]any) {
			item := row.(map[string]any)
			notes[item["source_type"].(string)] = item["notes"].(string)
		}
		require.Equal(t, "fixture preload-user", notes["admin_grant"])
		require.Contains(t, notes, "checkin_daily")
		require.Contains(t, notes, "checkin_streak")
		for source, note := range notes {
			require.NotContains(t, note, "sub2-ext-grant-v1:", source)
		}
		zero, clipped := checkin("untouched", 1)
		require.Equal(t, float64(0), zero["granted"])
		require.NotEmpty(t, zero["bucket_expires_at"])
		require.Equal(t, clipped.CurrentBucketExpiresAt.Format(time.RFC3339), zero["bucket_expires_at"])
		for _, item := range clipped.Items {
			require.Zero(t, item.Granted)
			require.True(t, item.Clipped)
			require.False(t, item.ExpiresAt.IsZero())
		}
		require.Equal(t, int64(1), h.ledger(t, h.uid(t, "untouched")))
		captcha := rewardObject(t, h.call(t, "GET", "/fixture-captcha", "", nil).body)
		verifiedIPs := captcha["verified_client_ips"].([]any)
		require.Len(t, verifiedIPs, captchaBefore+2)
		require.Equal(t, []any{rewardTestIP, rewardTestIP}, verifiedIPs[captchaBefore:])
		t.Logf("Core ordered grants: daily %.2f, streak %.2f; zero grant retained expiry and CAPTCHA verified %s", result.Items[0].Granted, result.Items[1].Granted, rewardTestIP)
	}) {
		return
	}

	if !t.Run("dropped_200_restart_and_fenced_replay", func(t *testing.T) {
		uid := h.uid(t, "replay")
		h.fromExt.drop(true)
		proof := h.proof(t, "replay", "checkin")
		rewardError(t, h.call(t, "POST", userRewards+"checkin", "replay", proof), 503, "REWARD_PENDING")
		rewardError(t, h.call(t, "POST", userRewards+"checkin", "replay", proof), 409, "CHECKIN_PENDING")
		require.Equal(t, int64(1), h.ledger(t, uid))
		require.Equal(t, "pending", scalar[string](t, h.ext, `SELECT status FROM ext_outbox_jobs WHERE user_id=$1 AND kind='reward_grant'`, uid))
		require.Equal(t, "pending", scalar[string](t, h.ext, `SELECT status FROM user_checkin_records WHERE user_id=$1`, uid))
		require.Zero(t, scalar[int64](t, h.ext, `SELECT COALESCE((SELECT water_drops FROM user_reward_wallets WHERE user_id=$1),0)`, uid))
		first := grantTraces(t, uid)[0]
		require.True(t, first.dropped)
		require.Equal(t, 200, first.status)
		require.Equal(t, fmt.Sprintf("checkin:%d:%s", uid, day), first.key)
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(first.key)))
		const idem = `SELECT id::text||':'||status||':'||updated_at::text FROM idempotency_records WHERE scope='internal:bonus_grant:sub2-ext' AND idempotency_key_hash=$1`
		before := scalar[string](t, h.core, idem, digest)
		require.Contains(t, before, ":succeeded:")
		stopExt() // os.Kill: no graceful drain, no in-memory retry state survives
		h.fromExt.drop(false)
		stopExt = h.startExt(t, "after-kill", false, os.Interrupt)
		waitScalar(t, h.ext, "committed", `SELECT status FROM ext_outbox_jobs WHERE user_id=$1 AND kind='reward_grant'`, uid)
		require.Equal(t, "committed", scalar[string](t, h.ext, `SELECT status FROM user_checkin_records WHERE user_id=$1`, uid))
		require.Equal(t, int64(2), scalar[int64](t, h.ext, `SELECT water_drops FROM user_reward_wallets WHERE user_id=$1`, uid))
		traces := grantTraces(t, uid)
		require.GreaterOrEqual(t, len(traces), 2)
		last := traces[len(traces)-1]
		require.False(t, last.dropped)
		require.Equal(t, 200, last.status)
		require.Equal(t, first.key, last.key)
		require.Equal(t, first.request, last.request)
		require.JSONEq(t, string(first.response), string(last.response))
		require.Equal(t, before, scalar[string](t, h.core, idem, digest))
		require.Equal(t, int64(1), h.ledger(t, uid))
		rewardError(t, h.call(t, "POST", userRewards+"checkin", "replay", proof), 409, "ALREADY_CHECKED_IN")
		t.Log("Core succeeded before ACK loss, replay matched original body/key after SIGKILL, and ledger count stayed one")
	}) {
		return
	}

	if !t.Run("cap_rejection_additive_reversal_with_intervening_updates", func(t *testing.T) {
		uid := h.uid(t, "untouched")
		// Pre-initialize the farm so its genuine 50-coin first-visit bonus is
		// not part of the rejected exchange's coin arithmetic.
		writeSQL(t, h.ext, `INSERT INTO user_farm_plots(user_id,plot_index) VALUES($1,0)`, uid)
		writeSQL(t, h.ext, `UPDATE user_reward_wallets SET lottery_tickets=10,farm_coins=100 WHERE user_id=$1`, uid)
		baseline := h.ledger(t, uid)
		for _, tc := range []struct {
			name, path, asset                 string
			before, deducted, increase, after int64
		}{
			{"lottery_draw", "lottery/draw", "lottery_tickets", 10, 1, 7, 17},
			{"farm_exchange", "farm/exchange", "farm_coins", 100, 25, 11, 111},
		} {
			budget := scalar[float64](t, h.ext, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1::date`, day)
			var body rewardMap
			if tc.name == "farm_exchange" {
				body = h.proof(t, "untouched", "farm_exchange")
				body["item_id"] = "credit"
			}
			gate := h.fromExt.holdNextGrant()
			var release sync.Once
			unblock := func() { release.Do(func() { close(gate.release) }) }
			defer unblock()
			type pendingReply struct {
				res response
				err error
			}
			done := make(chan pendingReply, 1)
			go func() {
				res, err := h.request("POST", userRewards+tc.path, "untouched", body)
				done <- pendingReply{res, err}
			}()
			select {
			case trace := <-gate.arrived:
				var req coreclient.BonusGrantRequest
				require.NoError(t, json.Unmarshal(trace.request, &req))
				require.Equal(t, "reject", req.CapPolicy)
				require.Equal(t, uid, req.UserID)
			case early := <-done:
				t.Fatalf("%s finished before grant: %v %d %s", tc.name, early.err, early.res.status, early.res.body)
			case <-time.After(5 * time.Second):
				t.Fatalf("did not see %s upstream grant", tc.name)
			}
			require.Equal(t, tc.before-tc.deducted, scalar[int64](t, h.ext, `SELECT `+tc.asset+` FROM user_reward_wallets WHERE user_id=$1`, uid))
			require.InDelta(t, budget+.30, scalar[float64](t, h.ext, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1::date`, day), 1e-8)
			// Simulate unrelated credits to the same wallet and budget after Tx1's
			// reservation. A snapshot restore would erase these concurrent deltas.
			writeSQL(t, h.ext, `UPDATE user_reward_wallets SET `+tc.asset+`=`+tc.asset+`+$2 WHERE user_id=$1`, uid, tc.increase)
			writeSQL(t, h.ext, `UPDATE reward_daily_budgets SET issued_credit=issued_credit+.20 WHERE budget_date=$1::date`, day)
			unblock()
			res := <-done
			require.NoError(t, res.err)
			rewardError(t, res.res, 409, "BONUS_BALANCE_CAP_REACHED")
			require.Equal(t, tc.after, scalar[int64](t, h.ext, `SELECT `+tc.asset+` FROM user_reward_wallets WHERE user_id=$1`, uid))
			require.InDelta(t, budget+.20, scalar[float64](t, h.ext, `SELECT issued_credit FROM reward_daily_budgets WHERE budget_date=$1::date`, day), 1e-8)
			require.Equal(t, "compensated", scalar[string](t, h.ext, `SELECT status FROM reward_activity_logs WHERE user_id=$1 AND activity_type=$2`, uid, tc.name))
			require.Equal(t, baseline, h.ledger(t, uid))
			t.Logf("%s: compensated after real Core 409; preserved intervening wallet and budget credits", tc.name)
		}
	}) {
		return
	}

	if !t.Run("admin_split_timeout_fallback_and_card_cap_writeback", func(t *testing.T) {
		const catalog = adminRewards + "cards/catalog"
		deniedBaseline := h.fromCore.count()
		for _, identity := range []string{"restricted_admin_key", "user"} {
			rewardError(t, h.call(t, "GET", catalog, identity, nil), 403, "")
			rewardError(t, h.call(t, "GET", adminRewards+"config", identity, nil), 403, "")
		}
		require.Equal(t, deniedBaseline, h.fromCore.count(), "denied actors never reach Ext")
		cards := h.admin(t, "GET", "cards/catalog", nil)
		require.NotEmpty(t, cards["items"])
		card := cards["items"].([]any)[0].(map[string]any)
		delete(card, "holders")
		card["lore"] = "Cross-process administrator updated this card."
		h.admin(t, "PUT", "cards/catalog/"+card["card_id"].(string), rewardMap{"revision": cards["revision"], "item": card})
		const lore = `SELECT lore FROM reward_card_catalog WHERE card_id=$1`
		require.Equal(t, card["lore"], scalar[string](t, h.ext, lore, card["card_id"]))
		require.NotEqual(t, card["lore"], scalar[string](t, h.core, lore, card["card_id"]))
		before := h.fromCore.count()
		bucket := grant(t, "fresh", .10, "retained-admin-grant")
		require.NotEmpty(t, bucket["id"])
		buckets := h.admin(t, "GET", fmt.Sprintf("buckets?user_id=%d", h.uid(t, "fresh")), nil)
		require.Equal(t, float64(1), buckets["total"])
		revoked := h.admin(t, "POST", fmt.Sprintf("buckets/%d/revoke", int64(bucket["id"].(float64))), rewardMap{"reason": "retained revoke"})
		require.Equal(t, "revoked", revoked["status"])
		require.Equal(t, before, h.fromCore.count())
		live := h.admin(t, "GET", "stats", nil)
		require.Equal(t, false, live["ext_degraded"])
		require.Equal(t, float64(4), live["today_checkin_count"])
		require.Equal(t, float64(1), live["today_lottery_draws"])
		require.Equal(t, float64(0), live["today_farm_exchanges"])
		require.Equal(t, float64(1), live["today_minigame_claims"])
		h.fromCore.statsTimeout(true)
		defer h.fromCore.statsTimeout(false)
		start := time.Now()
		degraded := h.admin(t, "GET", "stats", nil)
		require.GreaterOrEqual(t, time.Since(start), 2500*time.Millisecond)
		require.Equal(t, true, degraded["ext_degraded"])
		for _, wallet := range []string{"active_bonus_pool_total", "active_bonus_user_count", "today_issued_credit"} {
			require.Equal(t, live[wallet], degraded[wallet], wallet)
		}
		// 100% roll on the Core side. The first usage obtains one card;
		// the next hit is refused by the Ext daily cap and writes back the ID.
		uid := h.uid(t, "user")
		h.offer(t, "user", "remote-first")
		waitScalar(t, h.ext, int64(1), `SELECT count(*) FROM user_card_drop_events WHERE user_id=$1 AND source='api_usage'`, uid)
		require.Equal(t, int64(1), scalar[int64](t, h.ext, `SELECT count(*) FROM user_cards WHERE user_id=$1`, uid))
		require.Zero(t, scalar[int64](t, h.core, `SELECT count(*) FROM user_cards WHERE user_id=$1`, uid))
		h.offer(t, "user", "remote-cap-probe")
		require.Eventually(t, func() bool {
			for _, trace := range h.fromCore.tracesFor(cardUsage) {
				if bytes.Contains(trace.response, []byte(fmt.Sprintf(`"capped_user_ids":[%d]`, uid))) {
					return true
				}
			}
			return false
		}, 5*time.Second, 20*time.Millisecond)
		traces := h.fromCore.tracesFor(cardUsage)
		for _, trace := range traces {
			require.Equal(t, "core-webhook", trace.service)
			require.Empty(t, trace.assertion)
			require.Equal(t, 200, trace.status)
		}
		// The ACK has crossed the hop. Let the asynchronous Core sender install
		// that cap, then prove a fresh key never crosses a 100%-chance edge.
		time.Sleep(200 * time.Millisecond)
		h.offer(t, "user", "remote-cache-suppressed")
		require.Never(t, func() bool { return len(h.fromCore.tracesFor(cardUsage)) != len(traces) }, 700*time.Millisecond, 30*time.Millisecond)
		require.Equal(t, int64(1), scalar[int64](t, h.ext, `SELECT count(*) FROM user_card_drop_events WHERE user_id=$1`, uid))
	}) {
		return
	}

	t.Run("frozen_maintenance_and_pending_drain", func(t *testing.T) {
		uid := h.uid(t, "drain")
		h.fromExt.drop(true)
		rewardError(t, h.call(t, "POST", userRewards+"checkin", "drain", h.proof(t, "drain", "checkin")), 503, "REWARD_PENDING")
		stopCore()
		stopCore = h.startCore(t, "freeze-back", "frozen")
		before := h.fromCore.count()
		rewardError(t, h.call(t, "POST", userRewards+"checkin", "fresh", nil), 503, "MAINTENANCE_WINDOW")
		rewardError(t, h.call(t, "PUT", adminRewards+"config", "admin", nil), 503, "MAINTENANCE_WINDOW")
		rewardError(t, h.call(t, "POST", adminRewards+"grants", "admin", nil), 503, "MAINTENANCE_WINDOW")
		rewardError(t, h.call(t, "GET", userRewards+"overview", "fresh", nil), 503, "MODULE_MOVED_TO_EXT")
		rewardError(t, h.call(t, "GET", adminRewards+"config", "admin", nil), 503, "MODULE_MOVED_TO_EXT")
		frozenStats := h.admin(t, "GET", "stats", nil)
		require.Equal(t, true, frozenStats["ext_degraded"])
		h.offer(t, "fresh", "frozen-no-drop")
		metrics := rewardObject(t, h.call(t, "GET", "/fixture-rewards-metrics", "", nil).body)
		require.Equal(t, float64(1), metrics["ext_card_drop_events_dropped_total"].(map[string]any)["frozen"])
		require.Equal(t, before, h.fromCore.count())
		require.Zero(t, scalar[int64](t, h.ext, `SELECT count(*) FROM user_card_drop_events WHERE idempotency_key='frozen-no-drop'`))
		require.Zero(t, scalar[int64](t, h.core, `SELECT count(*) FROM user_card_drop_events WHERE idempotency_key='frozen-no-drop'`))
		h.fromExt.drop(false)
		waitScalar(t, h.ext, "committed", `SELECT status FROM ext_outbox_jobs WHERE user_id=$1 AND kind='reward_grant'`, uid)
		stopExt()
		stopExt = h.startExt(t, "paused-maintenance", true, os.Interrupt)
		stopCore()
		stopCore = h.startCore(t, "extension-paused-ext", "ext")
		rewardError(t, h.call(t, "POST", userRewards+"checkin", "fresh", nil), 503, "MAINTENANCE_WINDOW")
		stopExt()
		stopCore()
	})
}
