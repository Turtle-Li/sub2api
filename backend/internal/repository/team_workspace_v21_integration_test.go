//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestTeamWorkspaceCreationBillingPolicies(t *testing.T) {
	teamSeatTestSettings(t)
	ctx := t.Context()
	settings := NewSettingRepository(integrationEntClient)
	users := NewUserRepository(integrationEntClient, integrationDB)
	adminService := service.NewAdminService(&config.Config{}, users, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		integrationEntClient, service.NewSettingService(settings, &config.Config{}), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ownerInput := &service.CreateUserInput{Email: uuid.NewString() + "@example.org", Password: "fixture-password",
		Concurrency: 1, CanCreateTeam: true, TeamCreationBillingMode: teamSeatTestValue(service.TeamBillingSeat)}
	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamSeatSubscriptionEnabled, "false"))
	_, err := adminService.CreateUser(ctx, ownerInput)
	require.ErrorIs(t, err, service.ErrTeamSubscriptionDisabled)
	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamSeatSubscriptionEnabled, "true"))
	owner, err := adminService.CreateUser(ctx, ownerInput)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM users WHERE id=$1`, owner.ID)
		require.NoError(t, err)
		var exists bool
		require.NoError(t, integrationDB.QueryRow(`SELECT EXISTS(SELECT 1 FROM user_team_creation_policies WHERE user_id=$1)`, owner.ID).Scan(&exists))
		require.False(t, exists, "the policy cascades on user deletion")
	})
	require.Equal(t, service.TeamBillingSeat, owner.TeamCreationBillingMode)
	defaultUser, _ := teamFixtureUser(t, integrationDB, "user", 0)
	admin, _ := teamFixtureUser(t, integrationDB, "admin", 0)
	_, err = integrationDB.Exec(`UPDATE users SET can_create_team=TRUE WHERE id=$1`, defaultUser)
	require.NoError(t, err)
	loaded, err := users.GetByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, service.TeamBillingSeat, loaded.TeamCreationBillingMode)
	loaded, err = users.GetByID(ctx, defaultUser)
	require.NoError(t, err)
	require.Equal(t, service.TeamBillingBalance, loaded.TeamCreationBillingMode)
	listed, _, err := users.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 30}, service.UserListFilters{Search: owner.Email})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, service.TeamBillingSeat, listed[0].TeamCreationBillingMode)
	updated, err := adminService.UpdateUser(ctx, owner.ID, &service.UpdateUserInput{Username: teamSeatTestValue("owner")})
	require.NoError(t, err)
	require.Equal(t, service.TeamBillingSeat, updated.TeamCreationBillingMode)
	_, err = adminService.UpdateUser(ctx, admin, &service.UpdateUserInput{TeamCreationBillingMode: teamSeatTestValue("invalid")})
	require.ErrorIs(t, err, service.ErrTeamInvalid)
	_, err = adminService.UpdateUser(ctx, admin, &service.UpdateUserInput{TeamCreationBillingMode: teamSeatTestValue(service.TeamBillingSeat)})
	require.NoError(t, err)

	r := NewTeamWorkspaceRepository(integrationDB, nil, nil)
	for _, tc := range []struct {
		name     string
		actor    int64
		expected string
	}{
		{"regular with policy uses seat", owner.ID, service.TeamBillingSeat},
		{"regular without policy uses balance", defaultUser, service.TeamBillingBalance},
		{"admin with policy uses seat", admin, service.TeamBillingSeat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := r.Create(t.Context(), tc.actor, service.TeamCreate{Slug: uuid.NewString(), Name: "Policy test"})
			require.NoError(t, err)
			doc := teamFixtureDocument(t, raw)
			id := int64(doc["id"].(float64))
			t.Cleanup(func() { require.NoError(t, r.Delete(context.Background(), id, tc.actor, false)) })
			require.Equal(t, tc.expected, doc["billing_mode"])
			if tc.expected == service.TeamBillingSeat {
				require.Equal(t, service.TeamOverageBlock, doc["overage_policy"])
				require.Nil(t, doc["subscription_summary"].(map[string]any)["active_cycle_id"])
			}
		})
	}
	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamSeatSubscriptionEnabled, "false"))
	_, err = r.Create(ctx, owner.ID, service.TeamCreate{Slug: uuid.NewString(), Name: "Flag off"})
	require.ErrorIs(t, err, service.ErrTeamSubscriptionDisabled)
	_, err = adminService.UpdateUser(ctx, defaultUser, &service.UpdateUserInput{TeamCreationBillingMode: teamSeatTestValue(service.TeamBillingSeat)})
	require.ErrorIs(t, err, service.ErrTeamSubscriptionDisabled)
	_, err = adminService.UpdateUser(ctx, owner.ID, &service.UpdateUserInput{TeamCreationBillingMode: teamSeatTestValue(service.TeamBillingBalance)})
	require.NoError(t, err)
	loaded, err = users.GetByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, service.TeamBillingBalance, loaded.TeamCreationBillingMode)
}

func TestTeamSubscriptionBillingModeSwitchPreservesInFlightSettlement(t *testing.T) {
	teamSeatTestSettings(t)
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	group := teamFixtureGroup(t, db, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1})
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	cleanupTeamSubscriptions(t, team)
	require.NoError(t, r.SetGroups(ctx, team, admin, []service.TeamGroupGrant{{GroupID: group.ID}}))
	issued, err := r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: teamSeatTestValue("cutover"), GroupID: &group.ID, KeyScope: "member", MemberUserID: &owner})
	require.NoError(t, err)
	keys := NewAPIKeyRepository(integrationEntClient, db).(*apiKeyRepository)
	key, err := keys.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE users SET balance=8 WHERE id=$1`, principal)
	require.NoError(t, err)
	at, err := keys.StampTeamBalanceAdmission(ctx, key)
	require.NoError(t, err)
	newMode := service.TeamBillingModeUpdate{BillingMode: service.TeamBillingSeat, Reason: "activate subscription"}
	oldMode := service.TeamBillingModeUpdate{BillingMode: service.TeamBillingBalance, Reason: "return to wallet"}
	settings := NewSettingRepository(integrationEntClient)
	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamSeatSubscriptionEnabled, "false"))
	_, err = r.SetBillingMode(ctx, team, admin, newMode)
	require.ErrorIs(t, err, service.ErrTeamSubscriptionDisabled)
	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamSeatSubscriptionEnabled, "true"))
	_, err = r.SetBillingMode(ctx, team, owner, newMode)
	require.ErrorIs(t, err, service.ErrTeamNotFound)
	countInvalidations := func() int {
		var count int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM auth_cache_invalidation_outbox WHERE cache_key=encode(sha256(convert_to($1,'UTF8')),'hex')`, issued.Key).Scan(&count))
		return count
	}
	var version int64
	require.NoError(t, db.QueryRow(`SELECT subscription_policy_version FROM teams WHERE id=$1`, team).Scan(&version))
	invalidations := countInvalidations()
	pending, err := r.SetBillingMode(ctx, team, admin, newMode)
	require.NoError(t, err)
	require.Equal(t, service.TeamBillingSeat, teamFixtureDocument(t, pending)["billing_mode"])
	require.Greater(t, countInvalidations(), invalidations)
	billing := NewUsageBillingRepository(integrationEntClient, db)
	walletCmd := &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: key.ID, UserID: principal, BalanceCost: 1,
		TeamBilling: &service.TeamUsageBilling{At: at, Policy: *key.Team, GroupID: &group.ID, ActualCost: 1, TotalCost: 1, BillingMode: "token", BalanceAdmittedAt: at}}
	paid, err := billing.Apply(ctx, walletCmd)
	require.NoError(t, err, "valid balance request can complete with no active cycle yet")
	require.Equal(t, 1.0, paid.TeamSettlement.WalletDebited)
	cycle := teamSeatTestCycle(t, r, team, admin, 1, 2)
	_, err = r.SetBillingMode(ctx, team, admin, oldMode)
	require.ErrorIs(t, err, service.ErrTeamSubscriptionActiveCycleExists)
	seatKey, err := keys.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	token := uuid.NewString()
	require.NoError(t, keys.ReserveTeamSubscriptionFunding(ctx, seatKey, token, 0.5, nil, time.Minute))
	_, err = db.Exec(`UPDATE team_subscription_cycles SET starts_at=NOW()-INTERVAL '2 days',expires_at=NOW()-INTERVAL '1 day' WHERE id=$1`, cycle)
	require.NoError(t, err)
	_, err = r.SetBillingMode(ctx, team, admin, oldMode)
	require.ErrorIs(t, err, service.ErrTeamSubscriptionActiveCycleExists, "a future scheduled cycle also blocks")
	_, err = db.Exec(`UPDATE team_subscription_cycles SET status='revoked' WHERE team_id=$1 AND status='scheduled'`, team)
	require.NoError(t, err)
	_, err = r.SetBillingMode(ctx, team, admin, oldMode)
	require.ErrorIs(t, err, service.ErrTeamSubscriptionInflightHolds)
	require.NoError(t, r.write(ctx, func(tx *sql.Tx) error {
		if _, err := teamSubscriptionLock(ctx, tx, team); err != nil {
			return err
		}
		return expireTeamSubscriptionHolds(ctx, tx, team, time.Now().Add(2*time.Minute))
	}))
	require.NoError(t, settings.Set(ctx, service.SettingKeyTeamSeatSubscriptionEnabled, "false"))
	invalidations = countInvalidations()
	back, err := r.SetBillingMode(ctx, team, admin, oldMode)
	require.NoError(t, err, "switching off seat billing remains available with the feature flag off")
	require.Equal(t, service.TeamBillingBalance, teamFixtureDocument(t, back)["billing_mode"])
	require.Greater(t, countInvalidations(), invalidations)
	var finalVersion int64
	var status string
	require.NoError(t, db.QueryRow(`SELECT t.subscription_policy_version,c.status FROM teams t JOIN team_subscription_cycles c ON c.team_id=t.id WHERE c.id=$1`, cycle).Scan(&finalVersion, &status))
	require.Equal(t, version+2, finalVersion)
	require.Equal(t, "expired", status, "the switch advances elapsed cycle state")
	var actions int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM team_audit_logs WHERE team_id=$1 AND action='team.billing_mode' AND detail->>'reason' IN ($2,$3)`, team, newMode.Reason, oldMode.Reason).Scan(&actions))
	require.Equal(t, 2, actions)

	late := &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: seatKey.ID, UserID: principal, BalanceCost: 0.5,
		TeamBilling: &service.TeamUsageBilling{At: time.Now(), Policy: *seatKey.Team, HoldToken: token, GroupID: &group.ID, ActualCost: 0.5, TotalCost: 0.5, BillingMode: "token"}}
	settled, err := billing.Apply(ctx, late)
	require.NoError(t, err)
	require.Equal(t, 0.5, settled.TeamSettlement.UnfundedAmount)
	require.Zero(t, settled.TeamSettlement.WalletDebited)
	require.Nil(t, settled.NewBalance)
	var heldAmount string
	require.NoError(t, db.QueryRow(`SELECT status,reserved_seat::text FROM team_subscription_funding_holds WHERE hold_token=$1`, token).Scan(&status, &heldAmount))
	require.Equal(t, "settled", status)
	require.Equal(t, "0.00000000", heldAmount)
	key, err = keys.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	stamp, err := keys.StampTeamBalanceAdmission(ctx, key)
	require.NoError(t, err)
	newWallet := &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: key.ID, UserID: principal, BalanceCost: 1,
		TeamBilling: &service.TeamUsageBilling{At: stamp, Policy: *key.Team, GroupID: &group.ID, ActualCost: 1, TotalCost: 1, BillingMode: "token", BalanceAdmittedAt: stamp}}
	settled, err = billing.Apply(ctx, newWallet)
	require.NoError(t, err)
	require.Equal(t, 6.0, *settled.NewBalance)
}

func TestTeamWorkspaceGroupRateFactorPrecedence(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	member, _ := teamFixtureUser(t, db, "user", 0)
	newGroup := func(rate float64) *service.Group {
		return teamFixtureGroup(t, db, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: rate})
	}
	override := newGroup(2)
	factorOnly := newGroup(1.2345)
	_, team, principal := createTeamWorkspaceFixture(t, db, owner)
	rates := NewUserGroupRateRepository(db).(*userGroupRateRepository)
	r := ProvideTeamWorkspaceRepository(db, nil, nil, rates, nil)
	_, err := db.Exec(`INSERT INTO team_members(team_id,user_id,role) VALUES($1,$2,'member')`, team, member)
	require.NoError(t, err)
	grants := []service.TeamGroupGrant{{GroupID: override.ID, RateMultiplier: teamSeatTestValue(0.9)}}
	require.ErrorIs(t, r.SetGroupPolicy(ctx, team, admin, service.TeamGroupPolicyUpdate{Groups: grants, GroupRateFactor: teamSeatTestValue(0.00009)}), service.ErrTeamInvalid)
	require.ErrorIs(t, r.SetGroupPolicy(ctx, team, admin, service.TeamGroupPolicyUpdate{Groups: grants, GroupRateFactor: teamSeatTestValue(1000000.0)}), service.ErrTeamInvalid)
	require.NoError(t, r.SetGroupPolicy(ctx, team, admin, service.TeamGroupPolicyUpdate{Groups: grants, GroupRateFactor: teamSeatTestValue(0.812345)}))
	require.Equal(t, uint64(1), rates.UserGroupRateRevision(principal))
	require.Zero(t, rates.UserGroupRateRevision(owner))
	checkRate := func(groupID int64, expected float64) {
		got, err := rates.GetByUserAndGroup(ctx, principal, groupID)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.InDelta(t, expected, *got, 1e-9)
	}
	checkRate(override.ID, 0.9)
	checkRate(factorOnly.ID, 1.00284)
	future := newGroup(2)
	checkRate(future.ID, 1.62469)
	personal, err := rates.GetByUserAndGroup(ctx, owner, future.ID)
	require.NoError(t, err)
	require.Nil(t, personal, "non-team users still fall back to their group default")
	for _, actor := range []int64{owner, admin, member} {
		raw, err := r.Get(ctx, team, actor, actor == admin)
		require.NoError(t, err)
		doc := teamFixtureDocument(t, raw)
		if actor == member {
			require.NotContains(t, doc, "group_rate_factor")
		} else {
			require.Equal(t, 0.812345, doc["group_rate_factor"])
		}
	}
	available, err := r.AvailableGroups(ctx, team, owner)
	require.NoError(t, err)
	byID := make(map[int64]map[string]any, len(available))
	for _, item := range available {
		view := teamFixtureDocument(t, item)
		byID[int64(view["id"].(float64))] = view
	}
	require.Equal(t, 0.812345, byID[override.ID]["team_group_rate_factor"])
	require.Equal(t, 0.9, byID[override.ID]["effective_rate_multiplier"])
	require.Equal(t, 1.00284, byID[factorOnly.ID]["effective_rate_multiplier"])
	require.NoError(t, r.SetGroups(ctx, team, admin, grants))
	checkRate(factorOnly.ID, 1.00284)
	require.NoError(t, r.SetGroupPolicy(ctx, team, admin, service.TeamGroupPolicyUpdate{Groups: grants, GroupRateFactor: teamSeatTestValue(-1.0), ClearGroupRateFactor: true}))
	checkRate(factorOnly.ID, 1.2345)
	checkRate(override.ID, 0.9)
	var audit json.RawMessage
	require.NoError(t, db.QueryRow(`SELECT detail FROM team_audit_logs WHERE team_id=$1 AND action='team.allowed_groups' ORDER BY id DESC LIMIT 1`, team).Scan(&audit))
	require.Contains(t, teamFixtureDocument(t, audit), "group_rate_factor")
	require.Nil(t, teamFixtureDocument(t, audit)["group_rate_factor"])
}
