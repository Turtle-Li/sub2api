//go:build integration

package repository

import (
	"context"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestMembershipCustomVoicesMigration(t *testing.T) {
	tx := testTx(t)
	_, err := tx.Exec(`CREATE TEMP TABLE membership_tiers (level int PRIMARY KEY); INSERT INTO membership_tiers VALUES (0)`)
	require.NoError(t, err)
	ddl, err := migrations.FS.ReadFile("fork_202612100230_membership_custom_voices.sql")
	require.NoError(t, err)
	_, err = tx.Exec(string(ddl))
	require.NoError(t, err)
	var limit *int
	require.NoError(t, tx.QueryRow(`SELECT max_custom_voices FROM membership_tiers`).Scan(&limit))
	require.Nil(t, limit)
	for _, n := range []int{0, 20, -1, 21} {
		_, err = tx.Exec(`SAVEPOINT test_limit`)
		require.NoError(t, err)
		_, err = tx.Exec(`UPDATE membership_tiers SET max_custom_voices=$1`, n)
		if n < 0 || n > 20 {
			require.ErrorContains(t, err, "check constraint")
		} else {
			require.NoError(t, err)
		}
		_, err = tx.Exec(`ROLLBACK TO test_limit`)
		require.NoError(t, err)
	}
}

func TestMembershipHistoricalCreditsAndAdminAssignments(t *testing.T) {
	ctx := t.Context()
	prefix := uuid.NewString()
	user := func(role string, concurrency int) *dbent.User {
		u, err := integrationEntClient.User.Create().SetEmail(prefix + role + "@example.test").SetPasswordHash("test").
			SetRole(role).SetBalance(17).SetFrozenBalance(2).SetTotalRecharged(123).SetConcurrency(concurrency).Save(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = integrationDB.Exec(`DELETE FROM users WHERE id=$1`, u.ID) })
		u, err = integrationEntClient.User.Get(ctx, u.ID) // compare the original persisted snapshot
		require.NoError(t, err)
		return u
	}
	admin, member := user(service.RoleAdmin, 14), user(service.RoleUser, 3)
	credit := func(id int64, kind string, value float64) {
		r, err := integrationEntClient.RedeemCode.Create().SetCode(uuid.NewString()[:24]).SetType(kind).SetValue(value).
			SetUsedBy(id).SetStatus(service.StatusUsed).Save(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = integrationDB.Exec(`DELETE FROM redeem_codes WHERE id=$1`, r.ID) })
	}
	credit(member.ID, "admin_balance", 500)
	credit(member.ID, "balance", 1000)
	credit(member.ID, "balance", -200)
	credit(member.ID, "admin_balance", 0)
	credit(member.ID, "concurrency", 9)
	credit(member.ID, "subscription", 70)
	store := NewMembershipRepository(integrationDB)
	history := NewRedeemCodeRepository(integrationEntClient)
	for _, u := range []*dbent.User{member, admin} {
		m, err := store.Get(ctx, u.ID)
		require.NoError(t, err)
		total, err := history.SumPositiveBalanceByUser(ctx, u.ID)
		require.NoError(t, err)
		want := 0.0
		wantLevel := 0
		if u == member {
			want = 1500
			wantLevel = 2
		}
		require.Equal(t, want, total)
		require.Equal(t, total, m.TotalRecharged)
		require.Equal(t, wantLevel, m.Level)
		require.Equal(t, wantLevel, m.AutomaticLevel)
		require.Nil(t, m.ManualLevel)
		require.Len(t, m.Tiers, 7)
		require.Nil(t, m.Tiers[0].RequiredRecharge)
	}
	// Self-testing every level, including a manual zero and a downward switch, requires no deposit.
	for _, level := range []int{0, 1, 2, 3, 4, 5, 6, 1} {
		_, err := store.SetOverride(ctx, admin.ID, admin.ID, &level, "self-test")
		require.NoError(t, err)
		m, err := NewMembershipRepository(integrationDB).Get(ctx, admin.ID)
		require.NoError(t, err)
		require.Equal(t, level, m.Level)
		require.Equal(t, &level, m.ManualLevel)
		require.Zero(t, m.TotalRecharged)
	}
	level := 4
	_, err := store.SetOverride(ctx, member.ID, admin.ID, &level, "historical customer")
	require.NoError(t, err)
	credit(member.ID, "admin_balance", 5)
	m, err := store.Get(ctx, member.ID)
	require.NoError(t, err)
	require.Equal(t, 1505.0, m.TotalRecharged)
	require.Equal(t, 4, m.Level)
	var actor int64
	var reason string
	require.NoError(t, integrationDB.QueryRow(`SELECT assigned_by, reason FROM user_membership_overrides WHERE user_id=$1`, member.ID).Scan(&actor, &reason))
	require.Equal(t, admin.ID, actor)
	require.Equal(t, "historical customer", reason)
	list := func(level int, id int64) {
		items, page, err := NewUserRepository(integrationEntClient, integrationDB).ListWithFilters(ctx,
			pagination.PaginationParams{Page: 1, PageSize: 1}, service.UserListFilters{Search: prefix, MembershipLevel: &level, IncludeMembership: true})
		require.NoError(t, err)
		require.EqualValues(t, 1, page.Total)
		require.Len(t, items, 1)
		require.Equal(t, id, items[0].ID)
		require.Equal(t, level, items[0].MembershipLevel)
	}
	list(4, member.ID)
	// Restore is idempotent, including for an account with a high historical total.
	for range 2 {
		m, err = store.SetOverride(ctx, member.ID, admin.ID, nil, "")
		require.NoError(t, err)
		require.Equal(t, 2, m.Level)
		require.Equal(t, &service.MembershipUpgrade{Level: 3, Target: 2000, Remaining: 495}, m.NextUpgrade)
		require.Nil(t, m.ManualLevel)
	}
	list(2, member.ID)
	_, err = store.SetOverride(ctx, admin.ID, admin.ID, nil, "")
	require.NoError(t, err)
	for _, u := range []*dbent.User{member, admin} {
		actual, err := integrationEntClient.User.Get(ctx, u.ID)
		require.NoError(t, err)
		require.Equal(t, u.Concurrency, actual.Concurrency)
		require.Equal(t, u.Role, actual.Role)
		require.Equal(t, u.Balance, actual.Balance)
		require.Equal(t, u.FrozenBalance, actual.FrozenBalance)
		require.Equal(t, u.TotalRecharged, actual.TotalRecharged)
		require.WithinDuration(t, u.UpdatedAt, actual.UpdatedAt, 0)
	}
	_, err = store.Get(ctx, -1)
	require.ErrorIs(t, err, service.ErrUserNotFound)
	_, err = store.SetOverride(ctx, -1, admin.ID, &level, "missing")
	require.ErrorIs(t, err, service.ErrUserNotFound)
	_, err = store.SetOverride(ctx, -1, admin.ID, nil, "")
	require.ErrorIs(t, err, service.ErrUserNotFound)
	_, err = integrationDB.Exec(`UPDATE users SET deleted_at=CURRENT_TIMESTAMP WHERE id=$1`, member.ID)
	require.NoError(t, err)
	_, err = store.SetOverride(ctx, member.ID, admin.ID, &level, "deleted")
	require.ErrorIs(t, err, service.ErrUserNotFound)
}

func TestMembershipConfiguredThresholdAndOverridePrecedence(t *testing.T) {
	// A sparse admin-authored policy skips all closed tiers.
	ctx := t.Context()
	tx := testTx(t)
	var id int64
	require.NoError(t, tx.QueryRow(`INSERT INTO users(email,password_hash,concurrency) VALUES ($1,'test',2) RETURNING id`, uuid.NewString()+"@example.test").Scan(&id))
	_, err := tx.Exec(`UPDATE membership_tiers SET required_recharge=CASE WHEN level=2 THEN 10.25 END`)
	require.NoError(t, err)
	sqlBytes, err := migrations.FS.ReadFile("298_membership_levels.sql")
	require.NoError(t, err)
	_, err = tx.Exec(string(sqlBytes)) // repeat migration without replacing an approved threshold
	require.NoError(t, err)
	check := func(effective, automatic int) {
		m, err := readMembership(ctx, tx, id)
		require.NoError(t, err)
		require.Equal(t, effective, m.Level)
		require.Equal(t, automatic, m.AutomaticLevel)
		if effective == 0 && automatic == 0 {
			require.Equal(t, &service.MembershipUpgrade{Level: 2, Target: 10.25, Remaining: 0.01}, m.NextUpgrade)
		} else {
			require.Nil(t, m.NextUpgrade)
		}
	}
	for _, v := range []float64{10.24, 0.01} {
		_, err = tx.Exec(`INSERT INTO redeem_codes(code,type,value,used_by) VALUES ($1,'admin_balance',$2,$3)`, uuid.NewString()[:24], v, id)
		require.NoError(t, err)
		if v > 1 {
			check(0, 0)
		} else {
			check(2, 2)
		}
	}
	_, err = tx.Exec(`INSERT INTO user_membership_overrides(user_id,level,assigned_by,reason) VALUES ($1,0,$1,'test')`, id)
	require.NoError(t, err)
	check(0, 2)
	_, err = tx.Exec(`DELETE FROM user_membership_overrides WHERE user_id=$1`, id)
	require.NoError(t, err)
	check(2, 2)
}

func TestMembershipUpgradePreservesSmallRemainder(t *testing.T) {
	tx := testTx(t)
	var userID int64
	require.NoError(t, tx.QueryRow(`INSERT INTO users(email,password_hash) VALUES ($1,'test') RETURNING id`, uuid.NewString()+"@example.test").Scan(&userID))
	_, err := tx.Exec(`UPDATE membership_tiers SET required_recharge=CASE WHEN level=6 THEN 1000000000 END`)
	require.NoError(t, err)
	_, err = tx.Exec(`INSERT INTO redeem_codes(code,type,value,used_by) VALUES ($1,'admin_balance',999999999.99999999,$2)`, uuid.NewString()[:24], userID)
	require.NoError(t, err)
	m, err := readMembership(t.Context(), tx, userID)
	require.NoError(t, err)
	require.Zero(t, m.Level)
	require.Equal(t, &service.MembershipUpgrade{Level: 6, Target: 1e9, Remaining: 1e-8}, m.NextUpgrade)
}

func TestMembershipApprovedThresholds(t *testing.T) {
	tx := testTx(t)
	ctx := t.Context()
	var id int64
	require.NoError(t, tx.QueryRow(`INSERT INTO users(email,password_hash,concurrency) VALUES ($1,'test',27) RETURNING id`, uuid.NewString()+"@example.test").Scan(&id))
	thresholds := []int{200, 500, 2000, 5000, 20000, 50000}
	totalCents := 0
	creditTo := func(cents int) *service.Membership {
		t.Helper()
		_, err := tx.Exec(`INSERT INTO redeem_codes(code,type,value,used_by) VALUES ($1,'admin_balance',$2::numeric/100,$3)`, uuid.NewString()[:24], cents-totalCents, id)
		require.NoError(t, err)
		totalCents = cents
		m, err := readMembership(ctx, tx, id)
		require.NoError(t, err)
		require.Equal(t, 27, m.AccountConcurrency)
		return m
	}
	for i, target := range thresholds {
		m := creditTo(target*100 - 1)
		require.Equal(t, i, m.Level)
		require.Equal(t, &service.MembershipUpgrade{Level: i + 1, Target: float64(target), Remaining: 0.01}, m.NextUpgrade)
		m = creditTo(target * 100)
		require.Equal(t, i+1, m.Level)
		if i+1 == len(thresholds) {
			require.Nil(t, m.NextUpgrade)
		} else {
			next := thresholds[i+1]
			require.Equal(t, &service.MembershipUpgrade{Level: i + 2, Target: float64(next), Remaining: float64(next - target)}, m.NextUpgrade)
		}
	}
}

func TestMembershipThresholdSeedPreservesPublishedPolicy(t *testing.T) {
	sqlBytes, err := migrations.FS.ReadFile("300_membership_recharge_thresholds.sql")
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		revision int
		partial  bool
	}{{"pristine", 1, false}, {"published empty", 3, false}, {"partly configured", 1, true}, {"published custom", 4, true}} {
		t.Run(tc.name, func(t *testing.T) {
			tx := testTx(t)
			_, err := tx.Exec(`UPDATE membership_catalog_state SET revision=$1`, tc.revision)
			require.NoError(t, err)
			_, err = tx.Exec(`UPDATE membership_tiers SET required_recharge=CASE WHEN $1 AND level=2 THEN 333 END`, tc.partial)
			require.NoError(t, err)
			_, err = tx.Exec(`UPDATE membership_tiers SET display_name='Custom',reference_concurrency=17 WHERE level=2`)
			require.NoError(t, err)
			want, err := readCatalog(t.Context(), tx)
			require.NoError(t, err)
			if tc.revision == 1 && !tc.partial {
				want.Revision++
				for i, amount := range []float64{200, 500, 2000, 5000, 20000, 50000} {
					want.Tiers[i+1].RequiredRecharge = &amount
				}
			}
			for range 2 {
				_, err = tx.Exec(string(sqlBytes))
				require.NoError(t, err)
				got, err := readCatalog(t.Context(), tx)
				require.NoError(t, err)
				require.Equal(t, want, got)
			}
		})
	}
}

func TestMembershipLegacyNameCleanupPreservesPublishedTierPolicy(t *testing.T) {
	ctx := t.Context()
	tx := testTx(t)
	_, err := tx.ExecContext(ctx, `UPDATE membership_tiers SET display_name = CASE level
		WHEN 1 THEN '白银会员' WHEN 6 THEN 'King' ELSE '定制会员' END, benefit_note='保留此权益'`)
	require.NoError(t, err)
	want, err := readCatalog(ctx, tx)
	require.NoError(t, err)
	want.Tiers[1].DisplayName = ""
	want.Tiers[6].DisplayName = ""
	want.Revision++
	ddl, err := migrations.FS.ReadFile("304_rewards_refinements.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = tx.ExecContext(ctx, string(ddl))
		require.NoError(t, err)
		got, err := readCatalog(ctx, tx)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestMembershipCatalogPublishAndConcurrentEditors(t *testing.T) {
	ctx := t.Context()
	store := NewMembershipRepository(integrationDB)
	before, err := store.Catalog(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx := context.Background()
		c, err := store.Catalog(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		before.Revision = c.Revision
		_, err = store.PublishCatalog(ctx, *before)
		if err != nil {
			t.Error(err)
		}
	})
	user, err := integrationEntClient.User.Create().SetEmail(uuid.NewString() + "@example.test").SetPasswordHash("test").SetConcurrency(2).SetBalance(11).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = integrationDB.Exec(`DELETE FROM users WHERE id=$1`, user.ID) })
	credit, err := integrationEntClient.RedeemCode.Create().SetCode(uuid.NewString()[:24]).SetUsedBy(user.ID).SetType("admin_balance").SetValue(48.25).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = integrationDB.Exec(`DELETE FROM redeem_codes WHERE id=$1`, credit.ID) })
	draft, err := store.Catalog(ctx)
	require.NoError(t, err)
	threshold, limit := 48.25, 12
	draft.Tiers[1].RequiredRecharge = nil
	draft.Tiers[2] = service.MembershipTier{Level: 2, DisplayName: "测试金卡", RequiredRecharge: &threshold, ReferenceConcurrency: &limit, BenefitNote: "Fixture note"}
	voices := 0
	draft.Tiers[2].MaxCustomVoices = &voices
	// Two operators both opened the same revision. Exactly one whole draft wins.
	gate, results := make(chan struct{}), make(chan error, 2)
	for range 2 {
		go func() { <-gate; _, err := store.PublishCatalog(ctx, *draft); results <- err }()
	}
	close(gate)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, service.ErrMembershipCatalogConflict)
	saved, err := store.Catalog(ctx)
	require.NoError(t, err)
	require.Equal(t, draft.Revision+1, saved.Revision)
	require.Equal(t, draft.Tiers, saved.Tiers)
	m, err := store.Get(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, 2, m.Level)
	require.Equal(t, 2, m.AccountConcurrency)
	require.Equal(t, 12, m.EffectiveConcurrency)
	require.Equal(t, 48.25, m.TotalRecharged)
	require.Equal(t, saved.Tiers, m.Tiers)
	manual := 0
	_, err = store.SetOverride(ctx, user.ID, user.ID, &manual, "test")
	require.NoError(t, err)
	lo := 10.0
	saved.Tiers[1].RequiredRecharge = &lo
	_, err = store.PublishCatalog(ctx, *saved)
	require.NoError(t, err)
	m, err = store.Get(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, 0, m.Level)
	require.Equal(t, 2, m.AutomaticLevel)
	require.Equal(t, 2, m.AccountConcurrency)
	require.Equal(t, 2, m.EffectiveConcurrency)
	u, err := integrationEntClient.User.Get(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, 11.0, u.Balance)
	require.Equal(t, 2, u.Concurrency)
}
