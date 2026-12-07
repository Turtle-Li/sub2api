//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func teamSeatTestValue[T any](value T) *T { return &value }
func teamSeatTestSettings(t *testing.T) {
	s := NewSettingRepository(integrationEntClient)
	for _, key := range []string{service.SettingKeyTeamWorkspaceEnabled, service.SettingKeyTeamSeatSubscriptionEnabled} {
		prior, err := s.GetValue(t.Context(), key)
		require.NoError(t, err)
		require.NoError(t, s.Set(t.Context(), key, "true"))
		t.Cleanup(func() { require.NoError(t, s.Set(context.Background(), key, prior)) })
	}
}
func cleanupTeamSubscriptions(t *testing.T, teamID int64) {
	t.Helper()
	t.Cleanup(func() {
		for _, q := range []string{
			`DELETE FROM team_redeem_codes WHERE used_by_team_id=$1 OR bind_team_id=$1`,
			`DELETE FROM team_subscription_operations WHERE team_id=$1`,
			`DELETE FROM team_subscription_ledger WHERE team_id=$1`,
			`DELETE FROM team_subscription_funding_holds WHERE team_id=$1`,
			`DELETE FROM team_subscription_seats WHERE team_id=$1`,
			`DELETE FROM team_subscription_cycles WHERE team_id=$1`,
		} {
			_, err := integrationDB.Exec(q, teamID)
			require.NoError(t, err, q)
		}
	})
}
func teamSeatTestGrant(seats, cycles int) service.TeamSubscriptionInput {
	return service.TeamSubscriptionInput{SeatCount: &seats, PerSeatQuota: teamSeatTestValue("2"), CycleCount: &cycles, CycleDays: teamSeatTestValue(1), PoolQuota: teamSeatTestValue("1")}
}
func teamSeatTestCycle(t *testing.T, r *TeamWorkspaceRepository, team, admin int64, seatCount, cycleCount int) int64 {
	t.Helper()
	doc, err := r.GrantTeamSubscription(t.Context(), team, admin, service.TeamSubscriptionGrant{TeamSubscriptionInput: teamSeatTestGrant(seatCount, cycleCount),
		Action: service.TeamBillingSeat, Reason: "integration test", IdempotencyKey: uuid.NewString()})
	require.NoError(t, err)
	view := teamFixtureDocument(t, doc)["subscription"].(map[string]any)
	require.Equal(t, "block", view["overage_policy"])
	return int64(view["active_cycle"].(map[string]any)["id"].(float64))
}

func TestTeamSubscriptionMigrationUTCOverlapAndPrincipalGuard(t *testing.T) {
	owner, _ := teamFixtureUser(t, integrationDB, "user", 0)
	_, team, principal := createTeamWorkspaceFixture(t, integrationDB, owner)
	ctx := t.Context()
	var setting string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='team_seat_subscription_enabled'`).Scan(&setting))
	require.Equal(t, "false", setting)
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `SET LOCAL TIME ZONE 'America/Los_Angeles'`)
	require.NoError(t, err)
	insert := `INSERT INTO team_subscription_cycles(team_id,cycle_no,status,cycle_days,starts_at,expires_at,seat_count,default_seat_quota,source_type)
 VALUES($1,$2,'scheduled',1,$3,$4,1,1,'admin_grant')`
	_, err = tx.ExecContext(ctx, insert, team, 1, "2026-03-08T00:00:00-08:00", "2026-03-09T01:00:00-07:00")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `SAVEPOINT bad_cycle`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, insert, team, 2, "2026-03-08T00:00:00-08:00", "2026-03-09T00:00:00-07:00")
	var pg *pq.Error
	require.ErrorAs(t, err, &pg)
	require.Equal(t, "23514", string(pg.Code))
	_, err = tx.ExecContext(ctx, `ROLLBACK TO bad_cycle`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, insert, team, 2, "2026-03-08T12:00:00Z", "2026-03-09T12:00:00Z")
	require.ErrorAs(t, err, &pg)
	require.Equal(t, "23P01", string(pg.Code))
	_, err = tx.ExecContext(ctx, `ROLLBACK TO bad_cycle`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `UPDATE users SET bonus_balance=1 WHERE id=$1`, principal)
	require.Error(t, err)
}

func TestTeamSubscriptionRedeemCodeDigestAndAtomicWorkspace(t *testing.T) {
	teamSeatTestSettings(t)
	ctx := t.Context()
	db := integrationDB
	actor, _ := teamFixtureUser(t, db, "user", 0)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	r := NewTeamWorkspaceRepository(db, nil, nil)
	input := service.TeamRedeemCodeCreate{TeamSubscriptionInput: teamSeatTestGrant(2, 3), Count: 1, Action: service.TeamBillingSeat,
		AllowCreateTeam: teamSeatTestValue(true), IdempotencyKey: uuid.NewString(), Notes: "private operator note"}
	created, err := r.CreateTeamRedeemCodes(ctx, admin, input)
	require.NoError(t, err)
	item := teamFixtureDocument(t, created)["items"].([]any)[0].(map[string]any)
	code := item["code"].(string)
	id := int64(item["id"].(float64))
	require.Regexp(t, `^TM-(?:[0-9A-F]{8}-){3}[0-9A-F]{8}$`, code)
	var stored string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT code_digest FROM team_redeem_codes WHERE id=$1`, id).Scan(&stored))
	require.Equal(t, teamRedeemDigest(code), stored)
	_, err = r.CreateTeamRedeemCodes(ctx, admin, input)
	require.ErrorIs(t, err, service.ErrTeamIdempotencyConflict)
	page, err := r.ListTeamRedeemCodes(ctx, "unused", service.TeamBillingSeat, item["code_hint"].(string), 1, 20)
	require.NoError(t, err)
	require.NotContains(t, string(page), code)
	require.NotContains(t, string(page), stored)
	preview, err := r.PreviewTeamRedeemCode(ctx, actor, nil, "  "+strings.ToLower(code)+" ")
	require.NoError(t, err)
	require.NotContains(t, string(preview), code)
	require.NotContains(t, string(preview), input.Notes)
	req := service.TeamRedeemCreateTeam{Code: code, TeamCreate: service.TeamCreate{Slug: uuid.NewString(), Name: "Enterprise", Description: "Test enterprise"}, BillingTimezone: "America/Los_Angeles"}
	invalid := req
	invalid.Description = " "
	_, err = r.CreateTeamViaRedeemCode(ctx, actor, invalid)
	require.ErrorIs(t, err, service.ErrTeamInvalid)
	raw, err := r.CreateTeamViaRedeemCode(ctx, actor, req)
	require.NoError(t, err)
	doc := teamFixtureDocument(t, raw)
	team := int64(doc["team"].(map[string]any)["id"].(float64))
	view := doc["subscription"].(map[string]any)
	require.Equal(t, "America/Los_Angeles", doc["team"].(map[string]any)["billing_timezone"])
	require.EqualValues(t, 1, view["my_seat"].(map[string]any)["seat_no"])
	require.Equal(t, "2.00000000", view["my_seat"].(map[string]any)["remaining_amount"])
	require.Len(t, view["scheduled_cycles"], 2)
	replay, err := r.CreateTeamViaRedeemCode(ctx, actor, req)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(replay))
	_, err = r.PatchTeamRedeemCode(ctx, admin, id, service.TeamRedeemCodePatch{Status: teamSeatTestValue("disabled")})
	require.ErrorIs(t, err, service.ErrTeamRedeemUsed)
	require.ErrorIs(t, r.DeleteTeamRedeemCode(ctx, admin, id), service.ErrTeamRedeemUsed)
	var when time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT starts_at FROM team_subscription_cycles WHERE team_id=$1 AND cycle_no=1`, team).Scan(&when))
	require.NoError(t, r.write(ctx, func(tx *sql.Tx) error {
		if _, err := teamSubscriptionLock(ctx, tx, team); err != nil {
			return err
		}
		_, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, team, when.Add(49*time.Hour))
		return err
	}))
	rows, err := teamJSONRows(ctx, db, `SELECT jsonb_build_array(c.cycle_no,c.status,(SELECT COUNT(*) FROM team_subscription_seats s WHERE s.cycle_id=c.id)) FROM team_subscription_cycles c WHERE team_id=$1 ORDER BY cycle_no`, team)
	require.NoError(t, err)
	require.JSONEq(t, `[1,"expired",2]`, string(rows[0]))
	require.JSONEq(t, `[2,"expired",0]`, string(rows[1]))
	require.JSONEq(t, `[3,"active",2]`, string(rows[2]))
	require.NoError(t, func() error {
		_, err := db.ExecContext(ctx, `DELETE FROM team_subscription_ledger WHERE team_id=$1;`, team)
		return err
	}())
	// The repository suite runs in disposable PostgreSQL. Remove the owner
	// membership so its fixture cleanup is compatible with this durable team.
	for _, q := range []string{`DELETE FROM team_subscription_seats WHERE team_id=$1`, `DELETE FROM team_members WHERE team_id=$1`} {
		_, err = db.ExecContext(ctx, q, team)
		require.NoError(t, err)
	}
}

func TestTeamSubscriptionConcurrentSettlementAcrossChurnAndRollover(t *testing.T) {
	teamSeatTestSettings(t)
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	member, _ := teamFixtureUser(t, db, "user", 0)
	replacement, _ := teamFixtureUser(t, db, "user", 0)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	group := teamFixtureGroup(t, db, &service.Group{Name: "seat-sub-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1})
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	cleanupTeamSubscriptions(t, team)
	_, err := db.ExecContext(ctx, `INSERT INTO team_members(team_id,user_id,role) VALUES ($1,$2,'member')`, team, member)
	require.NoError(t, err)
	active := teamSeatTestCycle(t, r, team, admin, 2, 2)
	require.NoError(t, r.SetGroups(ctx, team, admin, []service.TeamGroupGrant{{GroupID: group.ID}}))
	keys := NewAPIKeyRepository(integrationEntClient, db).(*apiKeyRepository)
	issue := func(user int64) *service.APIKey {
		name := "seat-integration"
		k, err := r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &name, GroupID: &group.ID, KeyScope: "member", MemberUserID: &user})
		require.NoError(t, err)
		key, err := keys.GetByKeyForAuth(ctx, k.Key)
		require.NoError(t, err)
		require.True(t, key.IsSeatSubscriptionKey())
		require.NotNil(t, key.Team.ActiveSeat)
		return key
	}
	a, b := issue(owner), issue(member)
	require.NoError(t, keys.CheckTeamSubscriptionFunding(ctx, a))
	before, err := keys.ReadTeamSubscriptionUsage(ctx, a)
	require.NoError(t, err)
	usage := teamFixtureDocument(t, before.(json.RawMessage))
	require.Len(t, usage, 4)
	require.Len(t, usage["seat"], 5)
	require.NotContains(t, usage["seat"], "assigned_user_id")
	bill := NewUsageBillingRepository(integrationEntClient, db)
	makeCmd := func(key *service.APIKey, amount, estimate float64) *service.UsageBillingCommand {
		token := uuid.NewString()
		require.NoError(t, keys.ReserveTeamSubscriptionFunding(ctx, key, token, estimate, nil, time.Hour))
		return &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: key.ID, UserID: principal, BalanceCost: amount,
			TeamBilling: &service.TeamUsageBilling{HoldToken: token, At: time.Now(), Policy: *key.Team, GroupID: &group.ID, ActualCost: amount, TotalCost: amount, BillingMode: "token"}}
	}
	a1, b1 := makeCmd(a, 0.5, 0.4), makeCmd(b, 0.7, 0.5)
	a2, b2 := makeCmd(a, 0.2, 0.2), makeCmd(b, 0.3, 0.2)
	var wg sync.WaitGroup
	for _, batch := range [][]*service.UsageBillingCommand{{a1, b1}, {b2, a2}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := bill.ApplyBatch(ctx, batch)
			if err != nil {
				t.Error(err)
				return
			}
			for i, v := range out {
				require.True(t, v.Result.Applied)
				require.Nil(t, v.Result.NewBalance)
				require.False(t, v.Result.BalanceOverdrafted)
				require.InDelta(t, batch[i].BalanceCost, v.Result.TeamSettlement.SeatDebited, 1e-8)
			}
		}()
	}
	wg.Wait()
	replay, err := bill.Apply(ctx, b1)
	require.NoError(t, err)
	require.False(t, replay.Applied)
	require.Equal(t, 0.7, replay.TeamSettlement.SeatDebited)
	held := makeCmd(b, 0.9, 0.4)
	require.NoError(t, r.SetMemberStatus(ctx, team, owner, member, "removed"))
	invite, err := r.CreateInvite(ctx, team, owner, service.TeamInviteInput{Role: "member", InviteType: "link"})
	require.NoError(t, err)
	_, err = r.AcceptInvite(ctx, replacement, teamFixtureDocument(t, invite)["token"].(string))
	require.NoError(t, err)
	var seatID, assignment int64
	var assigned *int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id,assignment_version,assigned_user_id FROM team_subscription_seats WHERE cycle_id=$1 AND seat_no=2`, active).Scan(&seatID, &assignment, &assigned))
	require.Nil(t, assigned, "the invite must not claim a previously spent slot")
	doc, err := r.AssignTeamSubscriptionSeat(ctx, team, owner, seatID, &replacement, assignment)
	require.NoError(t, err)
	require.Equal(t, "1.00000000", teamFixtureDocument(t, doc)["seat"].(map[string]any)["used_amount"])
	var starts time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT starts_at FROM team_subscription_cycles WHERE id=$1`, active).Scan(&starts))
	require.NoError(t, r.write(ctx, func(tx *sql.Tx) error {
		if _, err := teamSubscriptionLock(ctx, tx, team); err != nil {
			return err
		}
		_, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, team, starts.Add(25*time.Hour))
		return err
	}))
	out, err := bill.Apply(ctx, held)
	require.NoError(t, err)
	require.InDelta(t, 0.4, out.TeamSettlement.SeatDebited, 1e-8)
	require.InDelta(t, 0.5, out.TeamSettlement.UnfundedAmount, 1e-8)
	require.Equal(t, active, *out.TeamSettlement.CycleID)
	require.Nil(t, out.NewBalance)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_wallet_ledger WHERE team_id=$1`, team).Scan(&count))
	require.Zero(t, count)
	var sums [4]string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT SUM(billable_amount)::text,SUM(debited_amount)::text,SUM(wallet_debited)::text,SUM(unfunded_amount)::text
 FROM team_usage_attributions WHERE team_id=$1`, team).Scan(&sums[0], &sums[1], &sums[2], &sums[3]))
	require.Equal(t, [4]string{"2.60000000", "2.10000000", "0.00000000", "0.50000000"}, sums)
}

func TestTeamSubscriptionAdmissionAndAtomicFundingWithDisabledWrites(t *testing.T) {
	teamSeatTestSettings(t)
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	group := teamFixtureGroup(t, db, &service.Group{Name: "seat-funding-" + uuid.NewString(), Platform: service.PlatformGemini, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1})
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	cleanupTeamSubscriptions(t, team)
	cycle := teamSeatTestCycle(t, r, team, admin, 1, 1)
	require.NoError(t, r.SetGroups(ctx, team, admin, []service.TeamGroupGrant{{GroupID: group.ID}}))
	name := "seat-admission"
	issued, err := r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &name, GroupID: &group.ID, KeyScope: "member", MemberUserID: &owner})
	require.NoError(t, err)
	keys := NewAPIKeyRepository(integrationEntClient, db).(*apiKeyRepository)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	billing := service.NewBillingCacheService(NewBillingCache(integrationRedis), nil, nil, keys, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	settings := NewSettingRepository(integrationEntClient)
	auth := service.ProvideAPIKeyService(keys, nil, nil, nil, nil, nil, cfg, nil, billing, nil, service.NewSettingService(settings, cfg))
	key, err := keys.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	key, err = auth.AuthorizeTeamGatewayKey(ctx, key, nil)
	require.NoError(t, err)
	require.Zero(t, key.User.Balance)

	router := gin.New()
	forwarded := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	const googlePath = "/v1beta/models/gemini-2.5-flash:generateContent"
	router.POST("/v1/responses", gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(auth, nil, cfg)), forwarded)
	router.GET("/v1/responses", gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(auth, nil, cfg)), forwarded)
	router.POST("/v1beta/models/*modelAction", middleware.APIKeyAuthGoogle(auth, cfg), forwarded)
	gateway := handler.NewGatewayHandler(nil, nil, nil, nil, nil, nil, billing, nil, auth, nil, nil, nil, nil, cfg, nil)
	router.GET("/v1/usage", gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(auth, nil, cfg)), gateway.Usage)
	call := func(method, path string, codex bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+issued.Key)
		if codex {
			req.Header.Set("User-Agent", "codex_cli_rs/0.145.0")
			req.Header.Set("originator", "codex_cli_rs")
		}
		if method == http.MethodGet && codex {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	for _, path := range []string{"/v1/responses", googlePath} {
		res := call(http.MethodPost, path, false)
		require.Equal(t, http.StatusNoContent, res.Code, res.Body.String())
	}
	require.NoError(t, billing.CheckFundingEligibility(ctx, key.User, key.Group, nil, key))
	require.NoError(t, billing.CheckBillingEligibility(ctx, key.User, key, key.Group, nil, service.PlatformGemini))
	require.NoError(t, billing.CheckTeamFallbackBilling(ctx, key, service.PlatformGemini))
	_, err = billing.ReserveFixedCharge(ctx, key.User, key, key.Group, nil, 0.5)
	require.ErrorIs(t, err, service.ErrTeamEndpointNotSupported)
	preflightHold, err := billing.ReserveGatewayInflight(ctx, key, nil, 2)
	require.NoError(t, err)
	require.NotEmpty(t, preflightHold.TeamFundingToken())
	res := call(http.MethodPost, "/v1/responses", true)
	require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
	require.Equal(t, "USAGE_LIMIT_EXCEEDED", res.Header().Get(openai.CodexBillingErrorCodeHeader))
	require.Equal(t, "TEAM_SEAT_QUOTA_EXCEEDED", res.Header().Get(service.TeamBillingReasonHeader))
	res = call(http.MethodGet, "/v1/responses", true)
	require.Equal(t, http.StatusUpgradeRequired, res.Code, res.Body.String())
	require.Equal(t, "USAGE_LIMIT_EXCEEDED", res.Header().Get(openai.CodexBillingErrorCodeHeader))
	res = call(http.MethodPost, googlePath, false)
	require.Equal(t, http.StatusTooManyRequests, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), "RESOURCE_EXHAUSTED")
	res = call(http.MethodGet, "/v1/usage", false)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	usage := teamFixtureDocument(t, res.Body.Bytes())
	require.Equal(t, "team_budget", usage["mode"])
	require.Contains(t, usage, "remaining")
	sub := usage["subscription"].(map[string]any)
	require.Len(t, sub, 4)
	require.Equal(t, "active", sub["state"])
	seat := sub["seat"].(map[string]any)
	require.Len(t, seat, 5)
	require.Equal(t, "2.00000000", seat["reserved_amount"])
	require.NotContains(t, seat, "assigned_user_id")
	preflightHold.HandlerDone()

	codeDoc, err := r.CreateTeamRedeemCodes(ctx, admin, service.TeamRedeemCodeCreate{Action: service.TeamGrantPool, Count: 1, IdempotencyKey: uuid.NewString(),
		TeamSubscriptionInput: service.TeamSubscriptionInput{PoolQuota: teamSeatTestValue("0.5")}})
	require.NoError(t, err)
	code := teamFixtureDocument(t, codeDoc)["items"].([]any)[0].(map[string]any)["code"].(string)
	_, err = r.RedeemTeamSubscription(ctx, team, owner, code, teamSeatTestValue(cycle+1))
	require.ErrorIs(t, err, service.ErrTeamSubscriptionChanged)
	_, err = r.RedeemTeamSubscription(ctx, team, owner, code, &cycle)
	require.NoError(t, err, "the version mismatch must not burn the code")
	_, err = r.SetTeamSubscriptionPolicy(ctx, team, owner, service.TeamOverageWallet, key.Team.PolicyVersion)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE users SET balance=3,frozen_balance=1 WHERE id=$1`, principal)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `UPDATE teams SET daily_budget_cap=2.5 WHERE id=$1`, team)
	require.NoError(t, err)
	require.Zero(t, key.Team.Team.DailyBudgetCap, "exercise the old cached cap at admission")
	_, err = billing.ReserveGatewayInflight(ctx, key, nil, 4)
	require.Equal(t, "TEAM_DAILY_BUDGET_EXCEEDED", service.TeamBillingReason(err))
	var failedCount int
	var seatReserved, poolReserved string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM team_subscription_funding_holds WHERE cycle_id=$1 AND status='held'),s.reserved_amount::text,c.overage_pool_reserved::text
 FROM team_subscription_cycles c JOIN team_subscription_seats s ON s.cycle_id=c.id WHERE c.id=$1`, cycle).Scan(&failedCount, &seatReserved, &poolReserved))
	require.Zero(t, failedCount)
	require.Equal(t, "0.00000000", seatReserved)
	require.Equal(t, "0.00000000", poolReserved)
	_, err = db.ExecContext(ctx, `UPDATE teams SET daily_budget_cap=0 WHERE id=$1`, team)
	require.NoError(t, err)
	hold, err := billing.ReserveGatewayInflight(ctx, key, nil, 4)
	require.NoError(t, err)
	t.Cleanup(hold.HandlerDone)
	var holdSplit string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT jsonb_build_array(reserved_seat::text,reserved_pool::text,reserved_wallet::text) FROM team_subscription_funding_holds WHERE hold_token=$1`, hold.TeamFundingToken()).Scan(&holdSplit))
	require.JSONEq(t, `["2.00000000","1.50000000","0.50000000"]`, holdSplit)

	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamSeatSubscriptionEnabled, "false"))
	_, err = r.SetTeamSubscriptionPolicy(ctx, team, owner, service.TeamOverageBlock, key.Team.PolicyVersion+1)
	require.ErrorIs(t, err, service.ErrTeamSubscriptionDisabled)
	_, err = r.TeamSubscription(ctx, team, owner, false)
	require.NoError(t, err)
	bill := NewUsageBillingRepository(integrationEntClient, db)
	cmd := &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: key.ID, UserID: principal, BalanceCost: 4.75,
		TeamBilling: &service.TeamUsageBilling{HoldToken: hold.TeamFundingToken(), At: time.Now(), Policy: *key.Team, GroupID: &group.ID, ActualCost: 4.75, TotalCost: 4.75, BillingMode: "token"}}
	result, err := bill.Apply(ctx, cmd)
	require.NoError(t, err)
	require.Equal(t, 4.75, cmd.BalanceCost)
	require.Equal(t, 1.25, result.TeamSettlement.WalletDebited)
	require.Equal(t, 1.75, *result.NewBalance)
}

func TestTeamSubscriptionExpiredFundingTailIsCountedOnce(t *testing.T) {
	teamSeatTestSettings(t)
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	group := teamFixtureGroup(t, db, &service.Group{Name: "seat-expiry-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1})
	r, team, _ := createTeamWorkspaceFixture(t, db, owner)
	cleanupTeamSubscriptions(t, team)
	cycle := teamSeatTestCycle(t, r, team, admin, 1, 1)
	require.NoError(t, r.SetGroups(ctx, team, admin, []service.TeamGroupGrant{{GroupID: group.ID}}))
	name := "seat-expiry"
	issued, err := r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &name, GroupID: &group.ID, KeyScope: "member", MemberUserID: &owner})
	require.NoError(t, err)
	keys := NewAPIKeyRepository(integrationEntClient, db).(*apiKeyRepository)
	key, err := keys.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	releasedToken, orphanToken := uuid.NewString(), uuid.NewString()
	require.NoError(t, keys.ReserveTeamSubscriptionFunding(ctx, key, releasedToken, 0.5, nil, time.Hour))
	require.NoError(t, keys.ReserveTeamSubscriptionFunding(ctx, key, orphanToken, 0.5, nil, time.Hour))
	_, err = db.ExecContext(ctx, `WITH past AS (SELECT clock_timestamp()-interval '48 hours' AS starts_at)
 UPDATE team_subscription_cycles c SET starts_at=past.starts_at,expires_at=past.starts_at+interval '24 hours' FROM past WHERE c.id=$1`, cycle)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE team_subscription_funding_holds SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE hold_token=$1`, orphanToken)
	require.NoError(t, err)
	require.NoError(t, keys.ReleaseTeamSubscriptionFunding(ctx, team, releasedToken))
	// Advance after the explicit release; the nominal expiry event must not
	// count that released tail again. The worker then reclaims the orphan.
	require.NoError(t, r.write(ctx, func(tx *sql.Tx) error {
		if _, err := teamSubscriptionLock(ctx, tx, team); err != nil {
			return err
		}
		now, _, err := lockAndAdvanceTeamSubscription(ctx, tx, team)
		if err != nil {
			return err
		}
		return expireTeamSubscriptionHolds(ctx, tx, team, now)
	}))
	var expiry, tails, reserved, orphanState string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT
 (SELECT amount::text FROM team_subscription_ledger WHERE cycle_id=$1 AND entry_type='cycle_expired'),
 (SELECT SUM(amount)::text FROM team_subscription_ledger WHERE cycle_id=$1 AND entry_type='funding_tail_expired'),
 (SELECT reserved_amount::text FROM team_subscription_seats WHERE cycle_id=$1 AND seat_no=1),
 (SELECT status FROM team_subscription_funding_holds WHERE hold_token=$2)`, cycle, orphanToken).Scan(&expiry, &tails, &reserved, &orphanState))
	require.Equal(t, "2.00000000", expiry)
	require.Equal(t, "1.00000000", tails)
	require.Equal(t, "0.00000000", reserved)
	require.Equal(t, "expired", orphanState)
}

func TestTeamSubscriptionFirstActivationHonorsOnlyPriorBalanceAdmissions(t *testing.T) {
	teamSeatTestSettings(t)
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	group := teamFixtureGroup(t, db, &service.Group{Name: "seat-cutover-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1})
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	cleanupTeamSubscriptions(t, team)
	require.NoError(t, r.SetGroups(ctx, team, admin, []service.TeamGroupGrant{{GroupID: group.ID}}))
	name := "seat-cutover"
	issued, err := r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &name, GroupID: &group.ID, KeyScope: "member", MemberUserID: &owner})
	require.NoError(t, err)
	keys := NewAPIKeyRepository(integrationEntClient, db).(*apiKeyRepository)
	key, err := keys.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	require.Equal(t, service.TeamBillingBalance, key.Team.BillingMode)
	_, err = db.ExecContext(ctx, `UPDATE users SET balance=2,frozen_balance=1 WHERE id=$1`, principal)
	require.NoError(t, err)
	at, err := keys.StampTeamBalanceAdmission(ctx, key)
	require.NoError(t, err)
	cycle := teamSeatTestCycle(t, r, team, admin, 1, 1)
	_, err = keys.StampTeamBalanceAdmission(ctx, key)
	require.ErrorIs(t, err, sql.ErrNoRows, "a stale auth snapshot may not admit new wallet-only requests")
	billing := NewUsageBillingRepository(integrationEntClient, db)
	cmd := &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: key.ID, UserID: principal, BalanceCost: 1.5,
		TeamBilling: &service.TeamUsageBilling{At: at, Policy: *key.Team, GroupID: &group.ID, ActualCost: 1.5, TotalCost: 1.5, BillingMode: "token"}}
	_, err = billing.Apply(ctx, cmd)
	require.ErrorIs(t, err, service.ErrTeamSettlementUnavailable, "cached wallet mode is not proof of admission")
	cmd.TeamBilling.BalanceAdmittedAt = at
	paid, err := billing.Apply(ctx, cmd)
	require.NoError(t, err)
	require.Equal(t, 1.0, paid.TeamSettlement.WalletDebited)
	require.Equal(t, 0.5, paid.TeamSettlement.UnfundedAmount)
	var used string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT used_amount::text FROM team_subscription_seats WHERE cycle_id=$1 AND seat_no=1`, cycle).Scan(&used))
	require.Equal(t, "0.00000000", used)
}
