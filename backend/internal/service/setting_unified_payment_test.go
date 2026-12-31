package service

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func bindingServiceFixture(t *testing.T) (*SettingService, *panelRateLimitSettingRepo, unifiedpay.StoredIntegration) {
	t.Helper()
	raw := config.UnifiedPaymentConfig{BaseURL: "https://pay.example.com", Environment: "sandbox", AppID: "app.sub2.sandbox", RequestKeyID: "key.sub2.sandbox", OrganizationID: "11111111-1111-4111-8111-111111111111", ProductID: "22222222-2222-4222-8222-222222222222", ReturnURL: "https://sub2.example.com/payment/result", RequestPrivateKeyVaultRef: "vault://secret/data/test#key", VaultAgentSocket: "/run/sub2api-payment-vault/public.sock"}
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	public, ok := key.Public().(ed25519.PublicKey)
	require.True(t, ok)
	stored := unifiedpay.StoredIntegration{Version: 1, BaseURL: raw.BaseURL, SavedAt: time.Now().UTC(), Config: unifiedpay.IntegrationConfig{SchemaVersion: "payment-integration.v1", Environment: unifiedpay.EnvironmentSandbox, OrganizationID: raw.OrganizationID, ProductID: raw.ProductID, AppID: raw.AppID, RequestKeyID: raw.RequestKeyID, PaymentMethods: []string{"alipay", "wechat_pay"}, ReturnURLs: []string{raw.ReturnURL}, WebhookEndpoints: []unifiedpay.IntegrationWebhookEndpoint{{URL: "https://sub2.example.com/api/v1/payment/webhook/unified", SigningKeyID: "webhook.test.key"}}, WebhookSigningKeys: []unifiedpay.IntegrationWebhookKey{{KeyID: "webhook.test.key", Algorithm: "Ed25519", PublicKey: base64.StdEncoding.EncodeToString(public), Status: "active"}}}}
	raw.PaymentMethods = "alipay,wechat_pay"
	raw.WebhookPublicKeysJSON = `{"webhook.test.key":"` + base64.StdEncoding.EncodeToString(public) + `"}`
	repo := &panelRateLimitSettingRepo{values: map[string]string{}}
	return &SettingService{settingRepo: repo, cfg: &config.Config{UnifiedPayment: raw}}, repo, stored
}

func bindingClaim() IdempotencyExecutionClaim {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return IdempotencyExecutionClaim{
		ID:                 1,
		RequestFingerprint: "binding-test-fingerprint",
		LockedUntil:        now.Add(30 * time.Second),
		ExpiresAt:          now.Add(24 * time.Hour),
	}
}

func finalizeBindingMutation(t *testing.T, mutation *UnifiedPaymentBindingMutation) error {
	t.Helper()
	status := mutation.Status()
	body, err := json.Marshal(status)
	require.NoError(t, err)
	claim := bindingClaim()
	return mutation.FinalizeIdempotencySuccess(context.Background(), claim, 200, string(body), claim.ExpiresAt)
}

func TestUnifiedPaymentBindingRestartAndManualFallback(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	ctx := context.Background()
	initial, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.True(t, initial.BootstrapReady)
	require.False(t, initial.Configured)
	require.Equal(t, uint64(0), initial.Revision)

	// A direct StoredIntegration is the pre-revision deployment format.
	encoded, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, unifiedPaymentBindingSetting, string(encoded)))
	saved, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.True(t, saved.PendingRestart)
	require.Equal(t, uint64(0), saved.Revision)

	gateway := s.loadUnifiedPaymentGatewayRuntime(s.cfg)
	require.False(t, gateway.Configured(), "import must preserve explicit disabled runtime switch")
	s.cfg.UnifiedPayment.Enabled = true
	gateway = s.loadUnifiedPaymentGatewayRuntime(s.cfg)
	require.True(t, gateway.PublicReady())
	loaded, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.False(t, loaded.PendingRestart)
	require.True(t, loaded.Configured)
	applied, err := stored.Apply(s.cfg.UnifiedPayment)
	require.NoError(t, err)
	require.Equal(t, "alipay,wechat_pay", applied.PaymentMethods)
	require.Contains(t, applied.WebhookPublicKeysJSON, "webhook.test.key")

	manualMutation, err := s.UseManualUnifiedPayment(ctx, loaded.Revision)
	require.NoError(t, err)
	require.NoError(t, finalizeBindingMutation(t, manualMutation))
	_, err = repo.GetValue(ctx, unifiedPaymentBindingSetting)
	require.ErrorIs(t, err, ErrSettingNotFound, "manual mode must preserve the old binary's deletion fallback")
	revisionRaw, err := repo.GetValue(ctx, unifiedPaymentBindingRevisionSetting)
	require.NoError(t, err)
	var revision persistedUnifiedPaymentBindingRevision
	require.NoError(t, json.Unmarshal([]byte(revisionRaw), &revision))
	require.Equal(t, uint64(1), revision.Revision)
	require.Empty(t, revision.BindingSHA256)
	manual := manualMutation.Status()
	require.False(t, manual.PendingRestart)
	require.Equal(t, uint64(1), gateway.RuntimeStatus().AppliedRevision)
	require.False(t, manual.Configured)
	require.Equal(t, uint64(1), manual.Revision)

	require.Equal(t, "manual", gateway.RuntimeStatus().Source)
	final, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.False(t, final.PendingRestart)
	require.False(t, final.Configured)
	require.Equal(t, uint64(1), final.Revision)
}

func TestUnifiedPaymentBindingWritesLegacyRawValueForOldBinaryRollback(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	ctx := context.Background()

	mutation, err := s.prepareUnifiedPaymentBindingMutation(ctx, 0, &stored)
	require.NoError(t, err)
	require.NoError(t, finalizeBindingMutation(t, mutation))

	// An older deployed binary reads the primary setting directly into
	// StoredIntegration and ignores the separate metadata key. New writes must
	// retain that exact format so a binary rollback stays readable.
	raw, err := repo.GetValue(ctx, unifiedPaymentBindingSetting)
	require.NoError(t, err)
	var oldBinaryStored unifiedpay.StoredIntegration
	require.NoError(t, json.Unmarshal([]byte(raw), &oldBinaryStored))
	applied, err := oldBinaryStored.Apply(s.cfg.UnifiedPayment)
	require.NoError(t, err)
	require.Equal(t, stored.Config.AppID, applied.AppID)
	_, err = repo.GetValue(ctx, unifiedPaymentBindingRevisionSetting)
	require.NoError(t, err)

	manual, err := s.UseManualUnifiedPayment(ctx, mutation.Status().Revision)
	require.NoError(t, err)
	require.NoError(t, finalizeBindingMutation(t, manual))
	_, err = repo.GetValue(ctx, unifiedPaymentBindingSetting)
	require.ErrorIs(t, err, ErrSettingNotFound, "old binary must fall back to deployment config after manual mode")
}

func TestUnifiedPaymentBindingRejectsDetectedLegacyWriterMetadataMismatch(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	ctx := context.Background()

	first, err := s.prepareUnifiedPaymentBindingMutation(ctx, 0, &stored)
	require.NoError(t, err)
	require.NoError(t, finalizeBindingMutation(t, first))
	metadataBefore, err := repo.GetValue(ctx, unifiedPaymentBindingRevisionSetting)
	require.NoError(t, err)

	// Simulate an old process that still writes the historical raw setting but
	// cannot update the new revision key. The service must fail closed instead
	// of silently rebasing the fence onto the uncoordinated write.
	legacyWriterValue := stored
	legacyWriterValue.SavedAt = legacyWriterValue.SavedAt.Add(time.Second)
	legacyRaw, err := json.Marshal(legacyWriterValue)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, unifiedPaymentBindingSetting, string(legacyRaw)))
	_, err = s.GetUnifiedPaymentBindingStatus(ctx)
	require.Error(t, err)
	require.Equal(t, infraerrors.Code(ErrUnifiedPaymentBindingMetadataMismatch), infraerrors.Code(err))
	metadataAfter, readErr := repo.GetValue(ctx, unifiedPaymentBindingRevisionSetting)
	require.NoError(t, readErr)
	require.Equal(t, metadataBefore, metadataAfter, "mismatch detection must not automatically rebase metadata")
}

func TestUnifiedPaymentBindingRejectsPoisonedStoredIdentityAndStoreFailure(t *testing.T) {
	for _, field := range []string{"app", "product", "environment", "origin", "return", "webhook", "key"} {
		t.Run(field, func(t *testing.T) {
			s, repo, stored := bindingServiceFixture(t)
			switch field {
			case "app":
				stored.Config.AppID = "app.other.sandbox"
			case "product":
				stored.Config.ProductID = "33333333-3333-4333-8333-333333333333"
			case "environment":
				stored.Config.Environment = unifiedpay.EnvironmentLive
			case "origin":
				stored.BaseURL = "https://evil.example"
			case "return":
				stored.Config.ReturnURLs = []string{"https://evil.example/"}
			case "webhook":
				stored.Config.WebhookEndpoints[0].URL = "https://evil.example/"
			case "key":
				stored.Config.WebhookSigningKeys[0].PublicKey = "not-a-key"
			}
			encoded, _ := json.Marshal(stored)
			require.NoError(t, repo.Set(context.Background(), unifiedPaymentBindingSetting, string(encoded)))
			s.cfg.UnifiedPayment.Enabled = true
			gateway := s.loadUnifiedPaymentGatewayRuntime(s.cfg)
			require.False(t, gateway.PublicReady())
			require.Equal(t, unifiedpay.RuntimeStateUnavailableConfig, gateway.RuntimeStatus().State)
		})
	}
	s, repo, _ := bindingServiceFixture(t)
	repo.getValueErr = errors.New("synthetic storage outage")
	require.False(t, s.loadUnifiedPaymentGatewayRuntime(s.cfg).Configured())
	require.Zero(t, repo.getValueCalls)
	s.cfg.UnifiedPayment.Enabled = true
	gateway := s.loadUnifiedPaymentGatewayRuntime(s.cfg)
	require.False(t, gateway.PublicReady())
	require.Equal(t, unifiedpay.ReasonBindingUnreadable, gateway.RuntimeStatus().Reason)
}

func TestUnifiedPaymentBindingDelayedManualCannotEraseLaterSave(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	ctx := context.Background()
	encoded, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, unifiedPaymentBindingSetting, string(encoded)))

	// This represents an old DELETE that had claimed its idempotency key but
	// had not reached the atomic finalizer before another admin saved a binding.
	oldManual, err := s.UseManualUnifiedPayment(ctx, 0)
	require.NoError(t, err)
	newer := stored
	newer.SavedAt = stored.SavedAt.Add(time.Second)
	laterSave, err := s.prepareUnifiedPaymentBindingMutation(ctx, 0, &newer)
	require.NoError(t, err)
	require.NoError(t, finalizeBindingMutation(t, laterSave))

	err = finalizeBindingMutation(t, oldManual)
	require.Error(t, err)
	require.Equal(t, infraerrors.Code(ErrUnifiedPaymentBindingVersionConflict), infraerrors.Code(err))
	current, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.True(t, current.Configured)
	require.Equal(t, uint64(1), current.Revision)
	require.NotNil(t, current.SavedAt)
	require.True(t, current.SavedAt.Equal(newer.SavedAt))
}

func TestUnifiedPaymentBindingStaleConcurrentSaveCannotOverwriteWinner(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	ctx := context.Background()
	encoded, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, unifiedPaymentBindingSetting, string(encoded)))

	first := stored
	first.SavedAt = stored.SavedAt.Add(time.Second)
	second := stored
	second.SavedAt = stored.SavedAt.Add(2 * time.Second)
	firstSave, err := s.prepareUnifiedPaymentBindingMutation(ctx, 0, &first)
	require.NoError(t, err)
	staleSave, err := s.prepareUnifiedPaymentBindingMutation(ctx, 0, &second)
	require.NoError(t, err)
	require.NoError(t, finalizeBindingMutation(t, firstSave))

	err = finalizeBindingMutation(t, staleSave)
	require.Error(t, err)
	require.Equal(t, infraerrors.Code(ErrUnifiedPaymentBindingVersionConflict), infraerrors.Code(err))
	current, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.True(t, current.Configured)
	require.Equal(t, uint64(1), current.Revision)
	require.NotNil(t, current.SavedAt)
	require.True(t, current.SavedAt.Equal(first.SavedAt))
}

func TestUnifiedPaymentBindingMutationRequiresAtomicCommitRepository(t *testing.T) {
	s, repo, _ := bindingServiceFixture(t)
	// The normal fake supports atomic commits; remove that capability with a
	// minimal SettingRepository wrapper to prove the service fails before any
	// remote bind can be attempted.
	s.settingRepo = bindingReadOnlySettingRepository{SettingRepository: repo}
	_, err := s.UseManualUnifiedPayment(context.Background(), 0)
	require.Error(t, err)
	require.Equal(t, infraerrors.Code(ErrUnifiedPaymentBindingAtomicCommitUnavailable), infraerrors.Code(err))
}

type bindingReadOnlySettingRepository struct{ SettingRepository }

func TestUnifiedPaymentBindingStatusExposesMultipleReturnURLs(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	ctx := context.Background()

	// Manual mode combines primary ReturnURL and configured AllowedReturnURLs.
	s.cfg.UnifiedPayment.AllowedReturnURLs = "https://new.example.com/payment/result, https://sub2.example.com/payment/result"
	manualStatus, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{
		"https://sub2.example.com/payment/result",
		"https://new.example.com/payment/result",
	}, manualStatus.ReturnURLs)

	// Synced StoredIntegration exposes the authoritative central return_urls list.
	stored.Config.ReturnURLs = []string{
		"https://brand.example.com/payment/result",
		"https://sub2.example.com/payment/result",
	}
	encoded, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, unifiedPaymentBindingSetting, string(encoded)))

	syncedStatus, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.True(t, syncedStatus.Configured)
	require.Equal(t, stored.Config.ReturnURLs, syncedStatus.ReturnURLs)
}

func TestUnifiedPaymentBindingCommitAndReplayConverge(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	s.cfg.UnifiedPayment.Enabled = true
	ctx := context.Background()
	g := s.loadUnifiedPaymentGatewayRuntime(s.cfg)
	require.True(t, g.PublicReady())
	stored.Config.ReturnURLs = append(stored.Config.ReturnURLs, "https://second.example.com/payment/result")
	stored.Config.PaymentMethods = []string{"wechat_pay"}
	m, err := s.prepareUnifiedPaymentBindingMutation(ctx, 0, &stored)
	require.NoError(t, err)
	require.False(t, g.AllowsReturnURL(stored.Config.ReturnURLs[1]))
	stale, err := s.prepareUnifiedPaymentBindingMutation(ctx, 0, nil)
	require.NoError(t, err)
	require.NoError(t, finalizeBindingMutation(t, m))
	require.False(t, m.Status().PendingRestart)
	require.Equal(t, stored.Config.ReturnURLs, m.Status().ReturnURLs)
	require.True(t, g.AllowsReturnURL(stored.Config.ReturnURLs[1]))
	require.Equal(t, []string{"wxpay"}, g.OwnedPaymentTypes())
	require.ErrorIs(t, finalizeBindingMutation(t, stale), ErrUnifiedPaymentBindingVersionConflict)
	require.Equal(t, uint64(1), g.RuntimeStatus().AppliedRevision)

	// Simulate commit followed by a failed DB reread, then a replay status GET.
	changed := stored
	changed.Config.PaymentMethods = []string{"alipay"}
	m, err = s.prepareUnifiedPaymentBindingMutation(ctx, 1, &changed)
	require.NoError(t, err)
	repo.getValueErr = errors.New("read unavailable")
	require.NoError(t, finalizeBindingMutation(t, m))
	require.True(t, m.Status().PendingRestart)
	require.Equal(t, unifiedpay.ReasonBindingUnreadable, m.Status().RuntimeReason)
	require.Equal(t, []string{"wxpay"}, g.OwnedPaymentTypes())
	repo.getValueErr = nil
	status, err := s.GetUnifiedPaymentBindingStatus(ctx)
	require.NoError(t, err)
	require.False(t, status.PendingRestart)
	require.Equal(t, uint64(2), g.RuntimeStatus().AppliedRevision)
	require.Equal(t, []string{"alipay"}, g.OwnedPaymentTypes())
	require.Equal(t, []string{"webhook.test.key"}, status.WebhookKeyIDs)

	require.NoError(t, repo.Set(ctx, unifiedPaymentBindingRevisionSetting, "{}"))
	_, err = s.GetUnifiedPaymentBindingStatus(ctx)
	require.ErrorIs(t, err, ErrUnifiedPaymentBindingMetadataMismatch)
	enabled, probe := s.UnifiedPaymentReadiness(ctx)
	require.True(t, enabled)
	require.Equal(t, unifiedpay.RuntimeStateBindingMetadataMismatch, probe.State)
	require.True(t, g.PublicReady())
	require.True(t, g.AllowsReturnURL(stored.Config.ReturnURLs[1]))
	g = s.loadUnifiedPaymentGatewayRuntime(s.cfg)
	require.False(t, g.PublicReady(), "no environment fallback during startup")
	require.Equal(t, unifiedpay.RuntimeStateBindingMetadataMismatch, g.RuntimeStatus().State)
}

func TestUnifiedPaymentBindingRejectsInvalidManualBeforeCommit(t *testing.T) {
	for _, invalid := range []func(*config.UnifiedPaymentConfig){
		func(c *config.UnifiedPaymentConfig) { c.PaymentMethods = "other" },
		func(c *config.UnifiedPaymentConfig) {
			c.AllowedReturnURLs = "https://ok.example.com/payment/result,invalid"
		},
		func(c *config.UnifiedPaymentConfig) { c.WebhookPublicKeysJSON = `{}` },
	} {
		s, repo, stored := bindingServiceFixture(t)
		s.cfg.UnifiedPayment.Enabled = true
		invalid(&s.cfg.UnifiedPayment)
		raw, err := json.Marshal(stored)
		require.NoError(t, err)
		require.NoError(t, repo.Set(t.Context(), unifiedPaymentBindingSetting, string(raw)))
		g := s.loadUnifiedPaymentGatewayRuntime(s.cfg)
		require.True(t, g.PublicReady())
		_, err = s.UseManualUnifiedPayment(t.Context(), 0)
		require.ErrorIs(t, err, unifiedpay.ErrInvalidConfiguration)
		require.Equal(t, string(raw), repo.values[unifiedPaymentBindingSetting])
		require.Equal(t, "binding", g.RuntimeStatus().Source)
	}
}

type unifiedTestRoundTrip func(*http.Request) (*http.Response, error)

func (f unifiedTestRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type unifiedCountingInbox struct {
	UnifiedWebhookInboxStore
	claims atomic.Int32
}

func (i *unifiedCountingInbox) Claim(context.Context, UnifiedWebhookInboxRecord, time.Duration) (string, error) {
	i.claims.Add(1)
	return UnifiedWebhookClaimDuplicate, nil
}

func TestUnifiedWebhookRefreshDBOnlyRateLimitAndClockWindow(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	s.cfg.UnifiedPayment.Enabled = true
	s.unifiedPaymentBase = s.cfg.UnifiedPayment
	var requests, loads atomic.Int32
	now := time.Now().Truncate(time.Second)
	g := unifiedpay.NewRuntime(s.cfg, unifiedpay.RuntimeOptions{Clock: func() time.Time { return now }, Loader: func(context.Context) (ed25519.PrivateKey, error) {
		loads.Add(1)
		return nil, errors.New("synthetic")
	}, HTTPClient: &http.Client{Transport: unifiedTestRoundTrip(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return nil, errors.New("unexpected request")
	})}})
	s.unifiedPaymentRuntime = g
	inbox := &unifiedCountingInbox{}
	svc := &PaymentService{refreshUnifiedPaymentKeys: s.RefreshUnifiedPaymentKeysFromDB}
	svc.SetUnifiedPayment(g, inbox)
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	body := []byte("{}")
	eventID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	h := http.Header{"Content-Type": {"application/json"}}
	h.Set(unifiedpay.HeaderWebhookEventID, eventID)
	sign := func(id string, ts int64) {
		h.Set(unifiedpay.HeaderWebhookKeyID, id)
		h.Set(unifiedpay.HeaderWebhookTimestamp, strconv.FormatInt(ts, 10))
		h.Set(unifiedpay.HeaderWebhookSignature, base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(unifiedpay.WebhookSignaturePayload(id, ts, eventID, body)))))
	}
	sign("webhook.test.key", now.Unix()-301)
	err := svc.HandleUnifiedPaymentWebhook(t.Context(), h, body)
	require.ErrorIs(t, err, ErrUnifiedWebhookRetryable)
	require.ErrorIs(t, err, unifiedpay.ErrWebhookTimestampWindow)
	require.Zero(t, repo.getValueCalls)
	require.ErrorIs(t, svc.HandleUnifiedPaymentWebhook(t.Context(), h, []byte("bad")), ErrUnifiedWebhookInvalid)
	require.Zero(t, repo.getValueCalls)
	rotated := stored.Config.WebhookSigningKeys[0]
	rotated.KeyID = "webhook.rotated"
	stored.Config.WebhookSigningKeys = append(stored.Config.WebhookSigningKeys, rotated)
	encoded, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NoError(t, repo.Set(t.Context(), unifiedPaymentBindingSetting, string(encoded)))
	sign("webhook.unknown", now.Unix())
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			err := svc.HandleUnifiedPaymentWebhook(t.Context(), h, body)
			if !errors.Is(err, ErrUnifiedWebhookRetryable) || !errors.Is(err, unifiedpay.ErrWebhookUnknownKeyID) {
				t.Errorf("unknown key: %v", err)
			}
		})
	}
	wg.Wait()
	require.Equal(t, 2, repo.getValueCalls, "one DB binding and metadata pair")
	require.Contains(t, g.RuntimeStatus().WebhookKeyIDs, "webhook.rotated")
	require.Zero(t, inbox.claims.Load())
	require.Zero(t, loads.Load())
	require.Zero(t, requests.Load())
}

func TestUnifiedPaymentReadinessReconcilesBeforeLoadingSigner(t *testing.T) {
	s, repo, stored := bindingServiceFixture(t)
	s.cfg.UnifiedPayment.Enabled = true
	s.unifiedPaymentBase = s.cfg.UnifiedPayment
	var loads atomic.Int32
	g := unifiedpay.NewRuntime(s.cfg, unifiedpay.RuntimeOptions{DeferPublicConfig: true, Loader: func(context.Context) (ed25519.PrivateKey, error) {
		loads.Add(1)
		return ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)), nil
	}})
	s.unifiedPaymentRuntime = g
	repo.getValueErr = errors.New("temporarily down")
	enabled, status := s.UnifiedPaymentReadiness(t.Context())
	require.True(t, enabled)
	require.Equal(t, unifiedpay.ReasonBindingUnreadable, status.Reason)
	require.Zero(t, loads.Load())
	require.False(t, g.PublicReady())

	// Recovery via a cold webhook only reloads the verifier. The original
	// attempt must still be retried, since it was never verified.
	repo.getValueErr = nil
	svc := &PaymentService{refreshUnifiedPaymentKeys: s.RefreshUnifiedPaymentKeysFromDB}
	inbox := &unifiedCountingInbox{}
	svc.SetUnifiedPayment(g, inbox)
	require.ErrorIs(t, svc.HandleUnifiedPaymentWebhook(t.Context(), nil, nil), ErrUnifiedWebhookRetryable)
	require.True(t, g.PublicReady())
	require.Zero(t, loads.Load())
	require.Zero(t, inbox.claims.Load())

	stored.Config.PaymentMethods = []string{"wechat_pay"}
	next, err := nextUnifiedPaymentBindingRecord(unifiedPaymentBindingRecord{}, &stored)
	require.NoError(t, err)
	require.NoError(t, repo.Set(t.Context(), unifiedPaymentBindingSetting, next.Raw))
	require.NoError(t, repo.Set(t.Context(), unifiedPaymentBindingRevisionSetting, next.RevisionRaw))
	for range 2 {
		enabled, status = s.UnifiedPaymentReadiness(t.Context())
		require.True(t, enabled)
		require.Equal(t, unifiedpay.RuntimeStateReady, status.State)
		require.True(t, status.RequestClientReady)
		require.Equal(t, []string{"wxpay"}, status.PaymentMethods)
		require.Equal(t, next.Digest, status.AppliedDigest)
	}
	require.Equal(t, int32(1), loads.Load())
}
