//go:build integration

package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/ent/paymentinvoicerequest"
	"github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func teamFixtureUser(t *testing.T, db *sql.DB, role string, balance int) (id int64, email string) {
	t.Helper()
	email = uuid.NewString() + "@example.org"
	require.NoError(t, db.QueryRowContext(t.Context(), `INSERT INTO users(email,password_hash,role,balance) VALUES($1,'fixture',$2,$3) RETURNING id`, email, role, balance).Scan(&id))
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			`DELETE FROM content_moderation_logs WHERE user_id=$1`,
			`DELETE FROM usage_logs WHERE user_id=$1`,
			`DELETE FROM wallet_principal_events WHERE user_id=$1`,
			`DELETE FROM payment_invoice_requests WHERE user_id=$1`,
			`DELETE FROM payment_orders WHERE user_id=$1`,
			`DELETE FROM api_keys WHERE user_id=$1`,
			`DELETE FROM users WHERE id=$1`,
		} {
			_, err := db.ExecContext(ctx, q, id)
			require.NoError(t, err, q)
		}
	})
	return
}

func teamFixtureDocument(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	return doc
}

func teamFixtureGroup(t *testing.T, db *sql.DB, group *service.Group) *service.Group {
	t.Helper()
	created := mustCreateGroup(t, integrationEntClient, group)
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			`DELETE FROM usage_logs WHERE group_id=$1`,
			`DELETE FROM api_keys WHERE group_id=$1`,
			`DELETE FROM groups WHERE id=$1`,
		} {
			_, err := db.ExecContext(ctx, q, created.ID)
			require.NoError(t, err, q)
		}
	})
	return created
}

func createTeamWorkspaceFixture(t *testing.T, db *sql.DB, owner int64) (*TeamWorkspaceRepository, int64, int64) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `UPDATE users SET can_create_team=TRUE WHERE id=$1`, owner)
	require.NoError(t, err)
	r := NewTeamWorkspaceRepository(db, nil, nil)
	raw, err := r.Create(t.Context(), owner, service.TeamCreate{Slug: uuid.NewString(), Name: "Integration"})
	require.NoError(t, err)
	team := int64(teamFixtureDocument(t, raw)["id"].(float64))
	var principal int64
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT principal_user_id FROM teams WHERE id=$1`, team).Scan(&principal))
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			`DELETE FROM team_principals WHERE team_id=$1`,
			`DELETE FROM team_usage_attributions WHERE team_id=$1`,
			`DELETE FROM team_budget_counters WHERE team_id=$1`,
			`DELETE FROM team_budget_alert_outbox WHERE team_id=$1`,
			`DELETE FROM team_wallet_ledger WHERE team_id=$1`,
			`DELETE FROM team_audit_logs WHERE team_id=$1`,
			`DELETE FROM team_payment_orders WHERE team_id=$1`,
			`DELETE FROM team_api_key_bindings WHERE team_id=$1`,
			`DELETE FROM team_invitations WHERE team_id=$1`,
			`DELETE FROM team_projects WHERE team_id=$1`,
			`DELETE FROM team_members WHERE team_id=$1`,
		} {
			_, err := db.ExecContext(ctx, q, team)
			require.NoError(t, err, q)
		}
		for _, q := range []string{
			`DELETE FROM content_moderation_logs WHERE user_id=$1`,
			`DELETE FROM usage_logs WHERE user_id=$1`,
			`DELETE FROM wallet_principal_events WHERE user_id=$1`,
			`DELETE FROM payment_invoice_requests WHERE user_id=$1`,
			`DELETE FROM payment_orders WHERE user_id=$1`,
			`DELETE FROM api_keys WHERE user_id=$1`,
			`DELETE FROM users WHERE id=$1`,
		} {
			_, err := db.ExecContext(ctx, q, principal)
			require.NoError(t, err, q)
		}
	})
	return r, team, principal
}

func TestTeamWorkspaceMembershipGovernanceAndWallet(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	owner, ownerEmail := teamFixtureUser(t, db, "user", 100)
	member, memberEmail := teamFixtureUser(t, db, "user", 10)
	unrelated, _ := teamFixtureUser(t, db, "user", 0)
	admin, adminEmail := teamFixtureUser(t, db, "admin", 0)
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	_, err := r.Get(ctx, team, unrelated, false)
	require.ErrorIs(t, err, service.ErrTeamNotFound)
	_, err = r.List(ctx, owner, false, 0, 30)
	require.NoError(t, err)
	_, err = r.List(ctx, admin, true, 0, 30)
	require.NoError(t, err)
	_, err = r.CreateInvite(ctx, team, owner, service.TeamInviteInput{InviteType: "link", Role: "admin"})
	require.ErrorIs(t, err, service.ErrTeamInvalid)
	in := service.TeamInviteInput{InviteType: "email", TargetEmail: memberEmail}
	raw, err := r.CreateInvite(ctx, team, owner, in)
	require.NoError(t, err)
	token := teamFixtureDocument(t, raw)["token"].(string)
	_, err = r.PreviewInvite(ctx, unrelated, token)
	require.ErrorIs(t, err, service.ErrTeamInviteInvalid)
	_, err = r.AcceptInvite(ctx, unrelated, token)
	require.ErrorIs(t, err, service.ErrTeamInviteInvalid)
	raw, err = r.AcceptInvite(ctx, member, token)
	require.NoError(t, err)
	require.NotContains(t, teamFixtureDocument(t, raw), "monthly_budget_cap")
	_, err = r.Wallet(ctx, team, member, false)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	_, err = r.MutateWallet(ctx, team, member, false, service.TeamWalletMutation{Amount: 1, IdempotencyKey: "member", AcknowledgeNonRefundable: true})
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	_, err = db.ExecContext(ctx, `UPDATE users SET bonus_balance=9 WHERE id=$1`, owner)
	require.NoError(t, err)
	transfer := service.TeamWalletMutation{Amount: 12.34567891, IdempotencyKey: "transfer", AcknowledgeNonRefundable: true}
	const n = 6
	var wg sync.WaitGroup
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Go(func() { _, err := r.MutateWallet(ctx, team, owner, false, transfer); results <- err })
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	transfer.Amount = 2
	_, err = r.MutateWallet(ctx, team, owner, false, transfer)
	require.ErrorIs(t, err, service.ErrTeamIdempotencyConflict)
	var ownerBalance, bonus, teamBalance, teamPaid string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,bonus_balance FROM users WHERE id=$1`, owner).Scan(&ownerBalance, &bonus))
	require.Equal(t, "87.65432109", ownerBalance)
	require.Equal(t, "9.00000000", bonus)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,wallet_available_paid FROM users WHERE id=$1`, principal).Scan(&teamBalance, &teamPaid))
	require.Equal(t, "12.34567891", teamBalance)
	require.Equal(t, "0.00000000", teamPaid)
	_, err = r.MutateWallet(ctx, team, admin, true, service.TeamWalletMutation{Amount: 5, Reason: "receipt", IdempotencyKey: "adj"})
	require.NoError(t, err)
	ledger, err := r.WalletLedger(ctx, team, owner, false, 0, 20)
	require.NoError(t, err)
	require.Len(t, ledger, 2)
	require.ElementsMatch(t, []any{ownerEmail, adminEmail}, []any{
		teamFixtureDocument(t, ledger[0])["actor_email"], teamFixtureDocument(t, ledger[1])["actor_email"],
	})
	var key int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'fixture') RETURNING id`, principal, "sk-"+uuid.NewString()).Scan(&key))
	_, err = db.ExecContext(ctx, `INSERT INTO team_api_key_bindings(api_key_id,team_id,member_user_id,created_by_user_id) VALUES($1,$2,$3,$3)`, key, team, member)
	require.NoError(t, err)
	verifyKey := func(wantBinding, wantKey string) {
		t.Helper()
		var binding, apiKey string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT b.status,k.status FROM team_api_key_bindings b JOIN api_keys k ON k.id=b.api_key_id WHERE k.id=$1`, key).Scan(&binding, &apiKey))
		require.Equal(t, wantBinding, binding)
		require.Equal(t, wantKey, apiKey)
	}
	require.NoError(t, r.SetMemberStatus(ctx, team, owner, member, "suspended"))
	verifyKey("suspended", "disabled")
	require.NoError(t, r.SetMemberStatus(ctx, team, owner, member, "active"))
	verifyKey("active", "active")
	require.NoError(t, r.SetMemberStatus(ctx, team, owner, member, "removed"))
	verifyKey("revoked", "disabled")
	raw, err = r.CreateInvite(ctx, team, owner, in)
	require.NoError(t, err)
	_, err = r.AcceptInvite(ctx, member, teamFixtureDocument(t, raw)["token"].(string))
	require.NoError(t, err)
	verifyKey("revoked", "disabled")
	require.NoError(t, r.SetStatus(ctx, team, admin, true, "suspended"))
	var status string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT status FROM users WHERE id=$1`, principal).Scan(&status))
	require.Equal(t, "disabled", status)
	require.NoError(t, r.SetStatus(ctx, team, admin, true, "active"))
	verifyKey("revoked", "disabled")
	_, err = db.ExecContext(ctx, `UPDATE users SET bonus_balance=1 WHERE id=$1`, principal)
	require.Error(t, err)
}

func TestTeamWorkspaceAuthAndSettlement(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 100)
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	_, err := r.MutateWallet(ctx, team, owner, false, service.TeamWalletMutation{Amount: 25, IdempotencyKey: "fund", AcknowledgeNonRefundable: true})
	require.NoError(t, err)
	repo := NewAPIKeyRepository(integrationEntClient, db)
	credential := "sk-" + uuid.NewString()
	var keyID int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'fixture') RETURNING id`, principal, credential).Scan(&keyID))
	_, err = repo.GetByKeyForAuth(ctx, credential)
	require.ErrorContains(t, err, "binding is missing")
	_, err = db.ExecContext(ctx, `INSERT INTO team_api_key_bindings(api_key_id,team_id,member_user_id,created_by_user_id,daily_budget_cap) VALUES($1,$2,$3,$3,4)`, keyID, team, owner)
	require.NoError(t, err)
	load := func() *service.APIKey {
		t.Helper()
		key, err := repo.GetByKeyForAuth(ctx, credential)
		require.NoError(t, err)
		require.NotNil(t, key.Team)
		return key
	}
	key := load()
	require.True(t, key.Team.IsActive())
	clock := time.Now()
	firstID, secondID := uuid.NewString(), uuid.NewString()
	newCmd := func(requestID string, amount float64) *service.UsageBillingCommand {
		return &service.UsageBillingCommand{RequestID: requestID, APIKeyID: keyID, UserID: principal, Model: "test", BalanceCost: amount,
			TeamBilling: &service.TeamUsageBilling{Policy: *key.Team, At: clock, Platform: "openai", BillingMode: "token", ActualCost: amount, TotalCost: amount}}
	}
	billing := &usageBillingRepository{db: db}
	missing := newCmd(uuid.NewString(), 5)
	missing.TeamBilling = nil
	_, err = billing.Apply(ctx, missing)
	require.ErrorIs(t, err, service.ErrTeamSettlementUnavailable)
	_, err = billing.ApplyBatch(ctx, []*service.UsageBillingCommand{missing})
	require.ErrorIs(t, err, service.ErrTeamSettlementUnavailable)
	first := newCmd(firstID, 1.00000001)
	res, err := billing.Apply(ctx, first)
	require.NoError(t, err)
	require.True(t, res.Applied)
	second := newCmd(secondID, 3.00000002)
	batch, err := billing.ApplyBatch(ctx, []*service.UsageBillingCommand{first, second})
	require.NoError(t, err)
	require.False(t, batch[0].Result.Applied)
	require.True(t, batch[1].Result.Applied)
	var spent string
	var counts, alerts, attributions int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT spent_amount,request_count FROM team_budget_counters WHERE team_id=$1 AND scope_type='api_key' AND period_type='daily'`, team).Scan(&spent, &counts))
	require.Equal(t, "4.00000003", spent)
	require.Equal(t, 2, counts)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_budget_alert_outbox WHERE team_id=$1 AND scope_type='api_key'`, team).Scan(&alerts))
	require.Equal(t, 2, alerts)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_usage_attributions WHERE team_id=$1`, team).Scan(&attributions))
	require.Equal(t, 2, attributions)
	var before, after string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance_before,balance_after FROM team_wallet_ledger WHERE team_id=$1 AND entry_type='usage_debit' ORDER BY id DESC LIMIT 1`, team).Scan(&before, &after))
	require.Equal(t, "23.99999999", before)
	require.Equal(t, "20.99999997", after)
	_, err = db.ExecContext(ctx, `UPDATE users SET status='disabled' WHERE id=$1`, owner)
	require.NoError(t, err)
	require.False(t, load().Team.IsActive())
	_, err = billing.ReserveBatchImageBalance(ctx, &service.BatchImageBalanceHoldCommand{RequestID: uuid.NewString(), APIKeyID: keyID, UserID: principal, HoldAmount: 1})
	require.ErrorIs(t, err, service.ErrTeamEndpointNotSupported)
}

func TestTeamWorkspaceRechargeFulfillmentAndInvoiceOwnership(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 100)
	manager, email := teamFixtureUser(t, db, "user", 20)
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	invite, err := r.CreateInvite(ctx, team, owner, service.TeamInviteInput{InviteType: "email", Role: "admin", TargetEmail: email})
	require.NoError(t, err)
	_, err = r.AcceptInvite(ctx, manager, teamFixtureDocument(t, invite)["token"].(string))
	require.NoError(t, err)
	f := newPaymentFulfillmentRecoveryPostgresFixture(t)
	inviter, _ := teamFixtureUser(t, db, "user", 0)
	affRepo := NewAffiliateRepository(f.client, db)
	settings := service.NewSettingService(&resetCardExternalPGSettings{values: map[string]string{service.SettingKeyAffiliateEnabled: "true", service.SettingKeyAffiliateRebateRate: "20"}}, nil)
	f.affiliate = service.NewAffiliateService(affRepo, settings, nil, nil)
	r.affiliate = f.affiliate
	_, err = affRepo.EnsureUserAffiliate(ctx, inviter)
	require.NoError(t, err)
	_, err = affRepo.EnsureUserAffiliate(ctx, owner)
	require.NoError(t, err)
	bound, err := affRepo.BindInviter(ctx, owner, inviter)
	require.NoError(t, err)
	require.True(t, bound)
	synthetic, err := NewUserRepository(f.client, db).GetByID(ctx, principal)
	require.NoError(t, err)
	order := f.createPaidBalanceOrder(synthetic, 12, service.OrderStatusPaid, time.Now())
	_, err = f.client.PaymentOrder.UpdateOneID(order.ID).SetBonusAmount(2).SetProductSnapshot(map[string]any{
		"schema_version": 2, "credited_amount": 12, "paid_credit_amount": 10, "gift_credit_amount": 2,
		"entitlements": map[string]any{"balance_bonus": 2, "concurrency": 0, "reset_card_count": 0},
	}).Save(ctx)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO team_payment_orders(order_id,team_id,initiated_by_user_id) VALUES($1,$2,$3)`, order.ID, team, manager)
	require.NoError(t, err)
	svc := f.paymentService()
	require.NoError(t, svc.ExecuteBalanceFulfillment(ctx, order.ID))
	require.NoError(t, svc.ExecuteBalanceFulfillment(ctx, order.ID))
	var balanceBefore, balanceAfter, paid, bonus string
	var entries int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*),min(balance_before),max(balance_after) FROM team_wallet_ledger WHERE team_id=$1 AND entry_type='recharge_order'`, team).Scan(&entries, &balanceBefore, &balanceAfter))
	require.Equal(t, 1, entries)
	require.Equal(t, "0.00000000", balanceBefore)
	require.Equal(t, "12.00000000", balanceAfter)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT wallet_available_paid,bonus_balance FROM users WHERE id=$1`, principal).Scan(&paid, &bonus))
	require.Equal(t, "10.00000000", paid)
	require.Equal(t, "0.00000000", bonus)
	require.Equal(t, 1, querySingleInt(t, ctx, f.client, "SELECT COUNT(*) FROM payment_wallet_fundings WHERE payment_order_id=$1 AND user_id=$2", order.ID, principal))
	require.Equal(t, 1, querySingleInt(t, ctx, f.client, "SELECT COUNT(*) FROM user_affiliate_ledger WHERE user_id=$1 AND source_user_id=$2 AND source_team_id=$3 AND source_order_id=$4 AND source_type='team_recharge' AND amount=2 AND settlement_status='frozen'", inviter, owner, team, order.ID))
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	for i := 0; i < 2; i++ {
		_, err = r.MutateWallet(ctx, team, admin, true, service.TeamWalletMutation{Amount: 5, Reason: "adjust", IdempotencyKey: "once"})
		require.NoError(t, err)
		_, err = r.MutateWallet(ctx, team, owner, false, service.TeamWalletMutation{Amount: 5, AcknowledgeNonRefundable: true, IdempotencyKey: "transfer"})
		require.NoError(t, err)
	}
	require.Equal(t, 1, querySingleInt(t, ctx, f.client, "SELECT COUNT(*) FROM user_affiliate_ledger WHERE user_id=$1 AND source_user_id=$2 AND source_team_id=$3 AND source_type='team_admin_adjust' AND amount=1", inviter, owner, team))
	require.Equal(t, 2, querySingleInt(t, ctx, f.client, "SELECT COUNT(*) FROM user_affiliate_ledger WHERE user_id=$1", inviter))
	_, err = svc.VerifyOrderPublic(ctx, order.OutTradeNo)
	require.Equal(t, "NOT_FOUND", errors.Reason(err))
	_, err = svc.GetOrder(ctx, order.ID, manager)
	require.NoError(t, err)
	input := service.CreateInvoiceRequestInput{TitleType: service.InvoiceTitleTypePersonal, Title: "Example", RecipientEmail: email}
	_, err = svc.CreateOrResubmitInvoiceRequest(ctx, order.ID, manager, input)
	require.Equal(t, "TEAM_INVOICE_ENTERPRISE_REQUIRED", errors.Reason(err))
	input.TitleType, input.TaxIdentifier = service.InvoiceTitleTypeEnterprise, "913100001234567890"
	_, err = svc.CreateOrResubmitInvoiceRequest(ctx, order.ID, manager, input)
	require.NoError(t, err)
	invoice, err := f.client.PaymentInvoiceRequest.Query().Where(paymentinvoicerequest.OrderIDEQ(order.ID)).Only(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := f.client.PaymentInvoiceRequest.Delete().Where(paymentinvoicerequest.OrderIDEQ(order.ID)).Exec(context.Background())
		require.NoError(t, err)
	})
	require.Equal(t, principal, invoice.UserID)
	require.NoError(t, r.SetMemberStatus(ctx, team, owner, manager, "removed"))
	_, err = svc.GetOrderInvoiceRequest(ctx, order.ID, manager)
	require.Equal(t, "INVOICE_NOT_FOUND", errors.Reason(err))
	_, err = svc.GetOrderInvoiceRequest(ctx, order.ID, owner)
	require.NoError(t, err)
}

func TestTeamWorkspaceKeyGovernanceAndRotation(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	member, email := teamFixtureUser(t, db, "user", 0)
	outsider, _ := teamFixtureUser(t, db, "user", 0)
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	name := "Key for integration"
	group := teamFixtureGroup(t, db, &service.Group{Name: "team-standard-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard})
	input := service.TeamKeyInput{Name: &name, GroupID: &group.ID}
	invite, err := r.CreateInvite(ctx, team, owner, service.TeamInviteInput{InviteType: "email", TargetEmail: email})
	require.NoError(t, err)
	_, err = r.AcceptInvite(ctx, member, teamFixtureDocument(t, invite)["token"].(string))
	require.NoError(t, err)
	_, err = r.WriteKey(ctx, team, member, 0, service.TeamKeyCreate, input)
	require.ErrorIs(t, err, service.ErrTeamForbidden)
	_, err = db.ExecContext(ctx, `UPDATE teams SET max_api_keys=6 WHERE id=$1`, team)
	require.NoError(t, err)
	var issued service.TeamKeyWriteResult
	for range 6 {
		issued, err = r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, input)
		require.NoError(t, err, "team keys are not subject to the personal five-keys-per-group limit")
	}
	require.True(t, service.IsTeamKeyCredential(issued.Key))
	keyID := int64(teamFixtureDocument(t, issued.APIKey)["id"].(float64))
	_, err = r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, input)
	require.ErrorIs(t, err, service.ErrTeamKeyLimit)
	_, err = r.Key(ctx, team, member, keyID)
	require.ErrorIs(t, err, service.ErrTeamNotFound)
	_, err = r.Key(ctx, team, outsider, keyID)
	require.ErrorIs(t, err, service.ErrTeamNotFound)
	listed, err := r.Keys(ctx, team, owner, 0, 50)
	require.NoError(t, err)
	require.Len(t, listed, 6)
	for _, key := range listed {
		require.NotContains(t, string(key), issued.Key)
	}
	rotated, err := r.WriteKey(ctx, team, owner, keyID, service.TeamKeyRotate, service.TeamKeyInput{})
	require.NoError(t, err)
	require.NotEqual(t, issued.Key, rotated.Key)
	require.NotContains(t, string(rotated.APIKey), rotated.Key)
	keys := NewAPIKeyRepository(integrationEntClient, db)
	_, err = keys.GetByKeyForAuth(ctx, issued.Key)
	require.Error(t, err)
	key, err := keys.GetByKeyForAuth(ctx, rotated.Key)
	require.NoError(t, err)
	require.Equal(t, principal, key.UserID)
	require.Equal(t, keyID, key.ID)
	revoked, err := r.WriteKey(ctx, team, owner, keyID, service.TeamKeyRevoke, service.TeamKeyInput{})
	require.NoError(t, err)
	require.Empty(t, revoked.Key)
	require.Equal(t, "disabled", teamFixtureDocument(t, revoked.APIKey)["key_status"])
	_, err = r.WriteKey(ctx, team, owner, keyID, service.TeamKeyRotate, service.TeamKeyInput{})
	require.ErrorIs(t, err, service.ErrTeamConflict)
}

func TestTeamWorkspaceWeightedReportAndCSV(t *testing.T) {
	ctx, db := t.Context(), integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	outsider, _ := teamFixtureUser(t, db, "user", 0)
	r, team, _ := createTeamWorkspaceFixture(t, db, owner)
	now := time.Now().UTC()
	for _, row := range []struct {
		input, read, images int
		mode                string
		debit               int
	}{{9, 1, 0, "token", 2}, {0, 90, 0, "token", 1}, {5, 95, 1, "image", -3}} {
		_, err := db.ExecContext(ctx, `INSERT INTO team_usage_attributions(team_id,request_id,api_key_id,model,billing_mode,input_tokens,cache_read_tokens,image_count,debited_amount,created_at)
		 VALUES($1,$2,CASE WHEN $6::int > 0 THEN 0 ELSE 10 END,' +formula',$3,$4,$5,$6,$7,$8)`, team, uuid.NewString(), row.mode, row.input, row.read, row.images, row.debit, now)
		require.NoError(t, err)
	}
	q := service.TeamReportFilter{Start: now.Add(-time.Hour), End: now.Add(time.Hour), View: "overview"}
	_, err := r.Report(ctx, team, outsider, q)
	require.ErrorIs(t, err, service.ErrTeamNotFound)
	raw, err := r.Report(ctx, team, owner, q)
	require.NoError(t, err)
	report := teamFixtureDocument(t, raw)
	require.InDelta(t, 0.91, report["cache_hit_rate"], 1e-10)
	require.EqualValues(t, 3, report["request_count"])
	q.View, q.Dimension = "breakdown", "model"
	raw, err = r.Report(ctx, team, owner, q)
	require.NoError(t, err)
	items := teamFixtureDocument(t, raw)["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, " +formula", items[0].(map[string]any)["key"])
	q.Dimension = "api_key"
	raw, err = r.Report(ctx, team, owner, q)
	require.NoError(t, err)
	items = teamFixtureDocument(t, raw)["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "10", items[0].(map[string]any)["key"])
	require.Nil(t, items[1].(map[string]any)["key"])

	var output bytes.Buffer
	q.View = "export"
	require.NoError(t, r.ExportReport(ctx, team, owner, q, func() io.Writer { return &output }))
	require.True(t, strings.HasPrefix(output.String(), "\ufeff"))
	records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(output.String(), "\ufeff"))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 4)
	require.Empty(t, records[1][3])
	require.Equal(t, "10", records[2][3])
	require.Contains(t, records[1], "' +formula")
	require.Contains(t, records[1], "-3.00000000", "numeric columns must not be escaped as text")
}

func TestTeamWorkspaceModerationSuspendsOnlyFlaggedKey(t *testing.T) {
	ctx, db := t.Context(), integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 0)
	member, email := teamFixtureUser(t, db, "user", 0)
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	invite, err := r.CreateInvite(ctx, team, owner, service.TeamInviteInput{InviteType: "email", TargetEmail: email})
	require.NoError(t, err)
	_, err = r.AcceptInvite(ctx, member, teamFixtureDocument(t, invite)["token"].(string))
	require.NoError(t, err)
	group := teamFixtureGroup(t, db, &service.Group{Name: "team-moderation-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard})
	createKey := func(name string) int64 {
		t.Helper()
		key, err := r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &name, GroupID: &group.ID, MemberUserID: &member})
		require.NoError(t, err)
		return int64(teamFixtureDocument(t, key.APIKey)["id"].(float64))
	}
	flagged, sibling := createKey("flagged"), createKey("sibling")
	_, err = db.ExecContext(ctx, `INSERT INTO content_moderation_logs(user_id,api_key_id,action,flagged) VALUES($1,$2,'block',TRUE),($1,$3,'block',TRUE)`, principal, flagged, sibling)
	require.NoError(t, err)
	moderation := &contentModerationRepository{db: db}
	n, err := moderation.CountFlaggedByTeamKeySince(ctx, principal, flagged, time.Now().Add(-time.Hour), false)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.NoError(t, r.SetMemberStatus(ctx, team, owner, member, "suspended"))
	changed, err := moderation.SuspendFlaggedTeamKey(ctx, principal, flagged)
	require.NoError(t, err)
	require.True(t, changed)
	require.NoError(t, r.SetMemberStatus(ctx, team, owner, member, "active"))
	for key, want := range map[int64]string{flagged: "disabled", sibling: "active"} {
		var status string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT status FROM api_keys WHERE id=$1`, key).Scan(&status))
		require.Equal(t, want, status)
	}
	var status string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT status FROM users WHERE id=$1`, principal).Scan(&status))
	require.Equal(t, "active", status)
}

func TestTeamWorkspaceLedgerIncludesWalletRefundEvents(t *testing.T) {
	ctx, db := t.Context(), integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 12)
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	_, err := r.MutateWallet(ctx, team, owner, false, service.TeamWalletMutation{Amount: 12, IdempotencyKey: "fund", AcknowledgeNonRefundable: true})
	require.NoError(t, err)
	for _, event := range []struct {
		kind              string
		available, frozen int
	}{{"refund_reserve", -5, 5}, {"refund_release", 2, -2}, {"refund_capture", 0, -3}} {
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.wallet_event_kind',$1,true)`, event.kind)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `UPDATE users SET balance=balance+$2,frozen_balance=frozen_balance+$3 WHERE id=$1`, principal, event.available, event.frozen)
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
	}
	rows, err := r.WalletLedger(ctx, team, owner, false, 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 4)
	for i, want := range []struct {
		kind, source string
		amount       int
	}{{"refund_capture", "wallet_principal_events", -3}, {"refund_release", "wallet_principal_events", 2},
		{"refund_reserve", "wallet_principal_events", -5}, {"personal_transfer_in", "team_wallet_ledger", 12}} {
		row := teamFixtureDocument(t, rows[i])
		require.Equal(t, want.kind, row["entry_type"])
		require.Equal(t, want.source, row["source"])
		require.EqualValues(t, want.amount, row["amount"])
	}
}

func TestTeamWorkspaceSettlementLockOrderAcrossWriters(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 25)
	r, team, principal := createTeamWorkspaceFixture(t, db, owner)
	_, err := r.MutateWallet(ctx, team, owner, false, service.TeamWalletMutation{Amount: 10, IdempotencyKey: "starting-credit", AcknowledgeNonRefundable: true})
	require.NoError(t, err)
	group := teamFixtureGroup(t, db, &service.Group{Name: "team-lock-order-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard})
	name := "cross-writer regression"
	issued, err := r.WriteKey(ctx, team, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &name, GroupID: &group.ID})
	require.NoError(t, err)
	key, err := NewAPIKeyRepository(integrationEntClient, db).GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	f := newPaymentFulfillmentRecoveryPostgresFixture(t)
	synthetic, err := NewUserRepository(f.client, db).GetByID(ctx, principal)
	require.NoError(t, err)
	order := f.createPaidBalanceOrder(synthetic, 4, service.OrderStatusPaid, time.Now())
	_, err = f.client.PaymentOrder.UpdateOneID(order.ID).SetProductSnapshot(map[string]any{
		"schema_version": 2, "credited_amount": 4, "paid_credit_amount": 4, "gift_credit_amount": 0,
		"entitlements": map[string]any{"balance_bonus": 0, "concurrency": 0, "reset_card_count": 0},
	}).Save(ctx)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO team_payment_orders(order_id,team_id,initiated_by_user_id) VALUES($1,$2,$3)`, order.ID, team, owner)
	require.NoError(t, err)
	svc, billing := f.paymentService(), &usageBillingRepository{db: db}
	now := time.Now()
	makeCmd := func() *service.UsageBillingCommand {
		return &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: key.ID, UserID: principal, Model: "lock-regression", BalanceCost: 1,
			TeamBilling: &service.TeamUsageBilling{Policy: *key.Team, At: now, Platform: "openai", BillingMode: "token", TotalCost: 1, ActualCost: 1}}
	}
	cmds := []*service.UsageBillingCommand{makeCmd(), makeCmd()}
	cases := []struct {
		name string
		run  func() error
	}{
		{"transfer", func() error {
			_, err := r.MutateWallet(ctx, team, owner, false, service.TeamWalletMutation{Amount: 3, IdempotencyKey: "concurrent-transfer", AcknowledgeNonRefundable: true})
			return err
		}},
		{"fulfillment", func() error { return svc.ExecuteBalanceFulfillment(ctx, order.ID) }},
		{"update settings", func() error {
			concurrency := 4
			_, err := r.Update(ctx, team, owner, service.TeamUpdate{Concurrency: &concurrency, MaxAPIKeys: &concurrency, AllowedModels: []string{"approved-model"}})
			return err
		}},
		{"settle batch", func() error { _, err := billing.ApplyBatch(ctx, cmds); return err }},
		{"revoke already-admitted key", func() error {
			_, err := r.WriteKey(ctx, team, owner, key.ID, service.TeamKeyRevoke, service.TeamKeyInput{})
			return err
		}},
	}
	start, results := make(chan struct{}), make(chan struct {
		name string
		err  error
	}, len(cases))
	for _, tc := range cases {
		go func() {
			<-start
			results <- struct {
				name string
				err  error
			}{tc.name, tc.run()}
		}()
	}
	close(start)
	for range cases {
		result := <-results
		require.NoError(t, result.err, result.name)
	}
	var doc json.RawMessage
	require.NoError(t, db.QueryRowContext(ctx, `SELECT jsonb_build_object('balance',u.balance,'bonus',u.bonus_balance,'concurrency',u.concurrency,'models',t.allowed_models) FROM teams t JOIN users u ON u.id=t.principal_user_id WHERE t.id=$1`, team).Scan(&doc))
	view := teamFixtureDocument(t, doc)
	require.EqualValues(t, 15, view["balance"])
	require.Zero(t, view["bonus"])
	require.EqualValues(t, 4, view["concurrency"])
	require.Equal(t, []any{"approved-model"}, view["models"])
	var broken, total int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE prior_after<>balance_before OR balance_before+amount<>balance_after),COUNT(*) FROM (SELECT *,LAG(balance_after,1,0) OVER (ORDER BY id) AS prior_after FROM team_wallet_ledger WHERE team_id=$1) ordered`, team).Scan(&broken, &total))
	require.Zero(t, broken)
	require.Equal(t, 4, total)
}

func TestTeamWorkspacePublicGroupsArchivedListAndEmptyDelete(t *testing.T) {
	ctx := t.Context()
	db := integrationDB
	owner, _ := teamFixtureUser(t, db, "user", 100)
	admin, _ := teamFixtureUser(t, db, "admin", 0)
	r := NewTeamWorkspaceRepository(db, nil, nil)

	pubA := mustCreateGroup(t, integrationEntClient, &service.Group{
		Name: "team-pub-a-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive,
		SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1.0, IsExclusive: false,
	})
	pubB := mustCreateGroup(t, integrationEntClient, &service.Group{
		Name: "team-pub-b-" + uuid.NewString(), Platform: service.PlatformAnthropic, Status: service.StatusActive,
		SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1.5, IsExclusive: false,
	})
	excl := mustCreateGroup(t, integrationEntClient, &service.Group{
		Name: "team-excl-" + uuid.NewString(), Platform: service.PlatformOpenAI, Status: service.StatusActive,
		SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 2.0, IsExclusive: true,
	})
	t.Cleanup(func() {
		bg := context.Background()
		for _, gid := range []int64{pubA.ID, pubB.ID, excl.ID} {
			_, _ = db.ExecContext(bg, `DELETE FROM api_keys WHERE group_id=$1`, gid)
			_, _ = db.ExecContext(bg, `DELETE FROM user_allowed_groups WHERE group_id=$1`, gid)
			_, _ = db.ExecContext(bg, `DELETE FROM user_group_rate_multipliers WHERE group_id=$1`, gid)
			_, _ = db.ExecContext(bg, `DELETE FROM groups WHERE id=$1`, gid)
		}
	})

	// 0. Regular users cannot create teams until explicitly granted can_create_team.
	slug := "empty-" + uuid.NewString()[:8]
	_, err := r.Create(ctx, owner, service.TeamCreate{Slug: slug, Name: "Blocked Team"})
	require.ErrorIs(t, err, service.ErrTeamCreatePermissionRequired)
	_, err = db.ExecContext(ctx, `UPDATE users SET can_create_team=TRUE WHERE id=$1`, owner)
	require.NoError(t, err)

	// 1. Newly created team opens all public standard groups by default with unlimited budgets and can_delete=true.
	createdDoc, err := r.Create(ctx, owner, service.TeamCreate{Slug: slug, Name: "Empty Team"})
	require.NoError(t, err)
	created := teamFixtureDocument(t, createdDoc)
	teamID := int64(created["id"].(float64))
	require.Equal(t, true, created["can_delete"])
	require.EqualValues(t, 0, created["daily_budget_cap"])
	require.EqualValues(t, 0, created["monthly_budget_cap"])

	var principalID int64
	var restrictPublic bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT t.principal_user_id, u.restrict_public_groups FROM teams t JOIN users u ON u.id=t.principal_user_id WHERE t.id=$1`, teamID).Scan(&principalID, &restrictPublic))
	require.False(t, restrictPublic)

	// AvailableGroups exposes public groups but not ungranted exclusive groups.
	groupDocs, err := r.AvailableGroups(ctx, teamID, owner)
	require.NoError(t, err)
	groupIDs := make(map[int64]map[string]any, len(groupDocs))
	for _, raw := range groupDocs {
		doc := teamFixtureDocument(t, raw)
		groupIDs[int64(doc["id"].(float64))] = doc
	}
	require.Contains(t, groupIDs, pubA.ID)
	require.Contains(t, groupIDs, pubB.ID)
	require.NotContains(t, groupIDs, excl.ID)

	// Owner can immediately issue a key on pubB without any admin group setup, and auth allows binding it.
	keyName := "pub-key"
	issued, err := r.WriteKey(ctx, teamID, owner, 0, service.TeamKeyCreate, service.TeamKeyInput{Name: &keyName, GroupID: &pubB.ID})
	require.NoError(t, err)
	keyRepo := NewAPIKeyRepository(integrationEntClient, db)
	authKey, err := keyRepo.GetByKeyForAuth(ctx, issued.Key)
	require.NoError(t, err)
	require.True(t, authKey.User.CanBindGroup(pubB.ID, false))
	require.False(t, authKey.User.CanBindGroup(excl.ID, true))

	// Active key makes team non-empty for deletion.
	require.ErrorIs(t, r.Delete(ctx, teamID, owner, false), service.ErrTeamDeleteNotEmpty)

	// 2. Admin sets a custom multiplier on pubA and grants excl: pubB MUST remain accessible!
	customRate := 0.5
	require.NoError(t, r.SetGroups(ctx, teamID, admin, []service.TeamGroupGrant{
		{GroupID: pubA.ID, RateMultiplier: &customRate},
		{GroupID: excl.ID},
	}))
	detailDoc, err := r.Get(ctx, teamID, admin, true)
	require.NoError(t, err)
	detail := teamFixtureDocument(t, detailDoc)
	require.Empty(t, detail["allowed_group_ids"])
	require.Equal(t, []any{float64(excl.ID)}, detail["exclusive_group_ids"])
	rates := detail["group_rate_multipliers"].(map[string]any)
	require.EqualValues(t, 0.5, rates[fmt.Sprintf("%d", pubA.ID)])

	groupDocs, err = r.AvailableGroups(ctx, teamID, owner)
	require.NoError(t, err)
	groupIDs = make(map[int64]map[string]any, len(groupDocs))
	for _, raw := range groupDocs {
		doc := teamFixtureDocument(t, raw)
		groupIDs[int64(doc["id"].(float64))] = doc
	}
	require.Contains(t, groupIDs, pubA.ID)
	require.EqualValues(t, 0.5, groupIDs[pubA.ID]["effective_rate_multiplier"])
	require.Contains(t, groupIDs, pubB.ID)
	require.Contains(t, groupIDs, excl.ID)

	// Revoking the unused key restores empty-team eligibility.
	keyID := int64(teamFixtureDocument(t, issued.APIKey)["id"].(float64))
	_, err = r.WriteKey(ctx, teamID, owner, keyID, service.TeamKeyRevoke, service.TeamKeyInput{})
	require.NoError(t, err)

	// 3. Archiving hides the team from user workspace List while keeping it visible in admin List.
	require.NoError(t, r.SetStatus(ctx, teamID, owner, false, "archived"))
	userRows, err := r.List(ctx, owner, false, 0, 50)
	require.NoError(t, err)
	for _, raw := range userRows {
		require.NotEqual(t, teamID, int64(teamFixtureDocument(t, raw)["id"].(float64)))
	}
	adminRows, err := r.List(ctx, admin, true, 0, 100)
	require.NoError(t, err)
	foundInAdmin := false
	for _, raw := range adminRows {
		doc := teamFixtureDocument(t, raw)
		if int64(doc["id"].(float64)) == teamID {
			foundInAdmin = true
			require.Equal(t, true, doc["can_delete"])
		}
	}
	require.True(t, foundInAdmin)

	// 4. Archived empty team can be deleted cleanly, freeing its slug and deleting its principal user.
	require.NoError(t, r.Delete(ctx, teamID, admin, true))
	var teamCount, principalCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM teams WHERE id=$1`, teamID).Scan(&teamCount))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id=$1`, principalID).Scan(&principalCount))
	require.Zero(t, teamCount)
	require.Zero(t, principalCount)

	// Slug is immediately reusable; and a non-empty team with balance cannot be deleted.
	recreatedDoc, err := r.Create(ctx, owner, service.TeamCreate{Slug: slug, Name: "Recreated Team"})
	require.NoError(t, err)
	recreatedID := int64(teamFixtureDocument(t, recreatedDoc)["id"].(float64))
	var recreatedPrincipal int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT principal_user_id FROM teams WHERE id=$1`, recreatedID).Scan(&recreatedPrincipal))
	t.Cleanup(func() {
		bg := context.Background()
		tx, err := db.BeginTx(bg, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(bg, `SELECT set_config('sub2api.team_workspace_mutation','team_delete',true)`)
		require.NoError(t, err)
		for _, q := range []string{
			`DELETE FROM team_principals WHERE team_id=$1`,
			`DELETE FROM team_usage_attributions WHERE team_id=$1`,
			`DELETE FROM team_budget_counters WHERE team_id=$1`,
			`DELETE FROM team_budget_alert_outbox WHERE team_id=$1`,
			`DELETE FROM team_wallet_ledger WHERE team_id=$1`,
			`DELETE FROM team_audit_logs WHERE team_id=$1`,
			`DELETE FROM team_payment_orders WHERE team_id=$1`,
			`DELETE FROM team_api_key_bindings WHERE team_id=$1`,
			`DELETE FROM team_invitations WHERE team_id=$1`,
			`DELETE FROM team_projects WHERE team_id=$1`,
			`DELETE FROM team_members WHERE team_id=$1`,
			`DELETE FROM teams WHERE id=$1`,
		} {
			_, err = tx.ExecContext(bg, q, recreatedID)
			require.NoError(t, err, q)
		}
		for _, q := range []string{
			`DELETE FROM wallet_principal_events WHERE user_id=$1`,
			`DELETE FROM api_keys WHERE user_id=$1`,
			`DELETE FROM users WHERE id=$1`,
		} {
			_, err = tx.ExecContext(bg, q, recreatedPrincipal)
			require.NoError(t, err, q)
		}
		require.NoError(t, tx.Commit())
	})
	_, err = r.MutateWallet(ctx, recreatedID, owner, false, service.TeamWalletMutation{Amount: 5, IdempotencyKey: "non-empty-fund", AcknowledgeNonRefundable: true})
	require.NoError(t, err)
	require.ErrorIs(t, r.Delete(ctx, recreatedID, owner, false), service.ErrTeamDeleteNotEmpty)
	require.ErrorIs(t, r.Delete(ctx, recreatedID, admin, true), service.ErrTeamDeleteNotEmpty)
}
