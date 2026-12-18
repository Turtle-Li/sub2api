//go:build integration

package repository

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestTeamWorkspaceGatewayBudgetLuaAndScopes(t *testing.T) {
	ctx := t.Context()
	teamID := time.Now().UnixNano()
	billing := &billingCache{rdb: integrationRedis}
	concurrency := &concurrencyCache{rdb: integrationRedis}
	dimensions := []service.TeamBudgetDimension{
		{Scope: "team", ID: teamID, Period: "daily", Key: "2025-01-01", Cap: .3},
		{Scope: "member", ID: 1, Period: "monthly", Key: "2025-01", Cap: 10},
		{Scope: "api_key", ID: 2, Period: "monthly", Key: "2025-01", Cap: 10},
		{Scope: "project", ID: 3, Period: "daily", Key: "2025-01-01", Cap: 10},
	}
	snapshot := make([]service.TeamBudgetCounter, len(dimensions))
	snapshot[0] = service.TeamBudgetCounter{Spent: .1, Generation: 1}
	var wg sync.WaitGroup
	admitted := make(chan string, 20)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := strconv.Itoa(i)
			block, err := billing.AdmitTeamBudget(ctx, teamID, dimensions, snapshot, id, .1)
			if err != nil {
				t.Error(err)
			} else if block == 0 {
				admitted <- id
			} else if block != 1 {
				t.Errorf("blocked dimension = %d", block)
			}
		}()
	}
	wg.Wait()
	close(admitted)
	require.Len(t, admitted, 2, ".1 committed + two .1 leases exactly fill .3")
	inflightKeys, _ := teamBudgetArgs(teamID, dimensions, snapshot, "admit", "", 0)
	for _, key := range inflightKeys[:len(dimensions)] {
		require.EqualValues(t, 2, integrationRedis.ZCard(ctx, key).Val())
	}
	committed := append([]service.TeamBudgetCounter(nil), snapshot...)
	committed[0] = service.TeamBudgetCounter{Spent: .2, Generation: 2}
	first, second := <-admitted, <-admitted
	alive, err := billing.RenewTeamBudget(ctx, teamID, dimensions, first, .1)
	require.NoError(t, err)
	require.True(t, alive)
	alive, err = billing.RenewTeamBudget(ctx, teamID, dimensions, "never-admitted", .1)
	require.NoError(t, err)
	require.False(t, alive)
	require.NoError(t, billing.ReleaseTeamBudget(ctx, teamID, dimensions, committed, first, .1))
	require.NoError(t, billing.ReleaseTeamBudget(ctx, teamID, dimensions, snapshot, second, .1))
	blocked, err := billing.AdmitTeamBudget(ctx, teamID, dimensions, snapshot, "too_much", .11)
	require.NoError(t, err)
	require.Equal(t, 1, blocked, "stale snapshot must not supersede last settlement")
	blocked, err = billing.AdmitTeamBudget(ctx, teamID, dimensions, snapshot, "replacement", .1)
	require.NoError(t, err)
	require.Zero(t, blocked)
	require.NoError(t, billing.ReleaseTeamBudget(ctx, teamID, dimensions, committed, "replacement", .1))

	member := service.TeamRequestScope{Scope: "member", ID: 1, Limit: 1}
	keyA := service.TeamRequestScope{Scope: "api_key", ID: 2, Limit: 1}
	keyB := service.TeamRequestScope{Scope: "api_key", ID: 3, Limit: 1}
	firstScopes, secondScopes := []service.TeamRequestScope{member, keyA}, []service.TeamRequestScope{member, keyB}
	allowed, err := billing.CheckTeamRPM(ctx, teamID, firstScopes)
	require.NoError(t, err)
	require.True(t, allowed)
	allowed, err = billing.CheckTeamRPM(ctx, teamID, secondScopes)
	require.NoError(t, err)
	require.False(t, allowed)
	allowed, err = billing.CheckTeamRPM(ctx, teamID, []service.TeamRequestScope{keyB})
	require.NoError(t, err)
	require.True(t, allowed, "rejection leaves the other scope untouched")
	concurrencyService := service.NewConcurrencyService(concurrency)
	memberID := member.ID
	apiKey := &service.APIKey{ID: keyA.ID, Team: &service.APIKeyTeamSnapshot{TeamID: teamID, MemberUserID: &memberID,
		MemberPersonalConcurrency: 1, Member: service.TeamScopeLimits{ConcurrencyLimit: 1}, Binding: service.TeamScopeLimits{ConcurrencyLimit: 1}}}
	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done, err := concurrencyService.AcquireTeamRequestSlots(requestCtx, apiKey)
	require.NoError(t, err)
	defer done()
	allowed, err = concurrency.AcquireTeamSlots(ctx, teamID, secondScopes, "concurrent")
	require.NoError(t, err)
	require.False(t, allowed)
	allowed, err = concurrency.AcquireTeamSlots(ctx, teamID, []service.TeamRequestScope{keyB}, "only_key_b")
	require.NoError(t, err)
	require.True(t, allowed)
	require.NoError(t, concurrency.ReleaseTeamSlots(ctx, teamID, []service.TeamRequestScope{keyB}, "only_key_b"))
	cancel()
	require.Eventually(t, func() bool {
		return integrationRedis.ZCard(ctx, teamRuntimeKey(teamID, "concurrency", member.Scope, member.ID)).Val() == 0
	}, time.Second, 10*time.Millisecond)
	allowed, err = concurrency.AcquireTeamSlots(ctx, teamID, secondScopes, "after_cancel")
	require.NoError(t, err)
	require.True(t, allowed)
	alive, err = concurrency.RenewTeamSlots(ctx, teamID, secondScopes, "after_cancel")
	require.NoError(t, err)
	require.True(t, alive)
	alive, err = concurrency.RenewTeamSlots(ctx, teamID, secondScopes, "never-admitted")
	require.NoError(t, err)
	require.False(t, alive)
	require.NoError(t, concurrency.ReleaseTeamSlots(ctx, teamID, secondScopes, "after_cancel"))
	require.NoError(t, concurrency.ReleaseTeamSlots(ctx, teamID, secondScopes, "after_cancel"))
}

func TestTeamWorkspaceGatewayAttributionAndDisplay(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	owner, email := teamFixtureUser(t, db, "user", 100)
	r, teamID, principal := createTeamWorkspaceFixture(t, db, owner)
	_, err := db.ExecContext(ctx, `UPDATE users SET username='fixture-team-owner' WHERE id=$1`, owner)
	require.NoError(t, err)
	profile := &service.TeamInvoiceProfile{TitleType: "company", Title: "Private invoice title", RecipientEmail: "billing@example.org"}
	teamDoc, err := r.Update(ctx, teamID, owner, service.TeamUpdate{InvoiceProfile: profile})
	require.NoError(t, err)
	require.Equal(t, profile.Title, teamFixtureDocument(t, teamDoc)["invoice_profile"].(map[string]any)["title"])
	_, err = r.MutateWallet(ctx, teamID, owner, false, service.TeamWalletMutation{Amount: 20, IdempotencyKey: "fund", AcknowledgeNonRefundable: true})
	require.NoError(t, err)
	code, name, center := "Actual.Project", "Actual Project", "canonical-center"
	project, err := r.WriteProject(ctx, teamID, owner, 0, service.TeamProjectInput{Code: &code, Name: &name, CostCenter: &center}, false)
	require.NoError(t, err)
	projectID := int64(teamFixtureDocument(t, project)["id"].(float64))
	group := mustCreateGroup(t, integrationEntClient, &service.Group{Name: "team-gateway-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1})
	t.Cleanup(func() {
		ctx := context.Background()
		_, err := db.ExecContext(ctx, `DELETE FROM usage_logs WHERE group_id=$1`, group.ID)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `DELETE FROM api_keys WHERE group_id=$1`, group.ID)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `DELETE FROM groups WHERE id=$1`, group.ID)
		require.NoError(t, err)
	})
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	require.NoError(t, r.SetGroups(ctx, teamID, admin, []service.TeamGroupGrant{{GroupID: group.ID}}))
	allow := true
	issued, err := r.WriteKey(ctx, teamID, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &name, GroupID: &group.ID, AllowedProjectIDs: []int64{projectID}, AllowHeaderProjectOverride: &allow})
	require.NoError(t, err)
	keyRepo := NewAPIKeyRepository(integrationEntClient, db)
	key, err := keyRepo.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	settings := NewSettingRepository(integrationEntClient)
	prior, _ := settings.GetValue(ctx, service.SettingKeyTeamWorkspaceEnabled)
	t.Cleanup(func() { _ = settings.Set(context.Background(), service.SettingKeyTeamWorkspaceEnabled, prior) })
	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamWorkspaceEnabled, "true"))
	cfg := &config.Config{RunMode: config.RunModeStandard}
	keys := service.ProvideAPIKeyService(keyRepo, nil, nil, nil, nil, nil, cfg, nil, nil, nil, service.NewSettingService(settings, cfg))
	resolved, err := keys.AuthorizeTeamGatewayKey(ctx, key, []string{code})
	require.NoError(t, err)
	_, err = keys.AuthorizeTeamGatewayKey(ctx, key, []string{"missing"})
	require.ErrorIs(t, err, service.ErrInvalidTeamProject)
	account := mustCreateAccount(t, integrationEntClient, &service.Account{
		Name: "team-openai-" + uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
	})
	t.Cleanup(func() {
		ctx := context.Background()
		_, err := db.ExecContext(ctx, `DELETE FROM usage_logs WHERE account_id=$1`, account.ID)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, account.ID)
		require.NoError(t, err)
	})
	billingRepo := NewUsageBillingRepository(integrationEntClient, db)
	gateway := service.NewOpenAIGatewayService(nil, nil, billingRepo, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil), nil, nil, nil, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	requestID := uuid.NewString()
	// Usage workers do not carry gateway request context. The admitted Key is the
	// only source of attribution and must survive all the way through settlement.
	require.NoError(t, gateway.RecordUsage(context.Background(), &service.OpenAIRecordUsageInput{
		Result: &service.OpenAIForwardResult{RequestID: requestID, Model: "gpt-5.4", Usage: service.OpenAIUsage{InputTokens: 5000, OutputTokens: 7500}},
		APIKey: resolved, User: resolved.User, Account: account, InboundEndpoint: "/v1/responses",
	}))
	var actualCenter string
	var actualCost float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT cost_center,actual_cost FROM team_usage_attributions WHERE request_id=$1 AND project_id=$2 AND api_key_id=$3`, requestID, projectID, key.ID).Scan(&actualCenter, &actualCost))
	require.Equal(t, center, actualCenter)
	require.InDelta(t, .125, actualCost, 1e-8)
	var principalBalance float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1`, principal).Scan(&principalBalance))
	require.InDelta(t, 20-actualCost, principalBalance, 1e-8)
	teamDoc, err = r.Get(ctx, teamID, owner, false)
	require.NoError(t, err)
	members, err := r.Members(ctx, teamID, owner, 0, 50)
	require.NoError(t, err)
	require.Len(t, members, 1)
	memberDoc := teamFixtureDocument(t, members[0])
	require.Equal(t, email, memberDoc["email"])
	require.Equal(t, "fixture-team-owner", memberDoc["username"])
	keyDoc, err := r.Key(ctx, teamID, owner, key.ID)
	require.NoError(t, err)
	projects, err := r.Projects(ctx, teamID, owner, 0, 50)
	require.NoError(t, err)
	require.Len(t, projects, 1)
	for _, doc := range []map[string]any{teamFixtureDocument(t, teamDoc), memberDoc, teamFixtureDocument(t, keyDoc), teamFixtureDocument(t, projects[0])} {
		require.Equal(t, actualCost, doc["daily_spent"])
		require.Equal(t, actualCost, doc["monthly_spent"])
	}
	_, err = db.ExecContext(ctx, `UPDATE users SET status='disabled' WHERE id=$1`, owner)
	require.NoError(t, err)
	_, err = keys.ReloadTeamGatewayKey(ctx, resolved)
	require.ErrorIs(t, err, service.ErrTeamGatewayPolicy)
}
