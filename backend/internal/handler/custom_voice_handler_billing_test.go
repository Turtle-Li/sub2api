package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type apiVoiceTestSlots struct {
	service.VoiceEnrollmentStore
	slot  service.VoiceSlot
	state string
	full  bool
}

func (v *apiVoiceTestSlots) ReserveVoice(_ context.Context, slot service.VoiceSlot) (int64, error) {
	v.slot = slot
	if v.full {
		return 0, service.ErrVoiceCapacity
	}
	v.state = "pending"
	return slot.EligibleIDs[0], nil
}

func (v *apiVoiceTestSlots) TransitionVoice(_ context.Context, uid int64, op, from, to, upstream string) error {
	if uid != v.slot.UserID || op != v.slot.Operation || from != v.state || upstream != "upstream-voice" {
		return errors.New("invalid reservation transition")
	}
	v.state = to
	return nil
}

type apiVoiceTestCharges struct {
	libraryWalletCharges
	fail        bool
	beforeApply func(*service.UsageBillingCommand)
}

func (b *apiVoiceTestCharges) Apply(ctx context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	b.beforeApply(cmd)
	if b.fail {
		return nil, errors.New("billing unavailable")
	}
	return b.libraryWalletCharges.Apply(ctx, cmd)
}

func TestCustomVoiceAPIKeySettlementAndCapacity(t *testing.T) {
	for _, scenario := range []string{"dashscope", "dashscope billing failure", "capacity", "grok", "grok billing failure"} {
		t.Run(scenario, func(t *testing.T) {
			cfg := &config.Config{RunMode: config.RunModeStandard}
			groupID := int64(51)
			account := &service.Account{ID: 265, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive,
				Schedulable: true, Concurrency: 10, GroupIDs: []int64{groupID},
				Credentials: map[string]any{"base_url": "https://maas.qianwenaiapi.com/compatible-mode/v1", "api_key": "test-only",
					"model_mapping": map[string]any{"qwen-audio-3.1-tts-plus": "qwen-audio-3.1-tts-plus"}}}
			accounts := &customVoiceAccountRepoStub{accounts: map[int64]*service.Account{account.ID: account}}
			repo := newCustomVoiceHandlerRepoStub()
			slots := &apiVoiceTestSlots{full: scenario == "capacity"}
			charges := &apiVoiceTestCharges{fail: strings.HasSuffix(scenario, "failure")}
			grok := strings.HasPrefix(scenario, "grok")
			calls, bills := 0, 0
			charges.beforeApply = func(cmd *service.UsageBillingCommand) {
				bills++
				require.Empty(t, repo.records)
				require.True(t, strings.HasPrefix(cmd.RequestID, "apikey_voice:cv_"))
				require.True(t, cmd.DisallowBonusBalance)
				if !grok {
					require.Equal(t, "pending_reconcile", slots.state)
					require.Equal(t, slots.slot.Operation, cmd.RequestID)
				}
			}
			upstream := customVoiceHTTPStub{handler: func(req *http.Request) (*http.Response, error) {
				body, _ := io.ReadAll(req.Body)
				if !strings.Contains(string(body), "query_voice") {
					calls++
				}
				require.Equal(t, "pending", slots.state)
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"output":{"voice_id":"upstream-voice","status":"OK"}}`))}, nil
			}}
			users := &customVoiceUserRepoStub{}
			cache := service.NewBillingCacheService(nil, users, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(cache.Stop)
			settings := service.NewSettingService(studioTestSettings{}, cfg)
			gw := service.NewOpenAIGatewayService(accounts, charges, charges, users, nil, nil, nil, cfg, nil, nil,
				service.NewBillingService(cfg, nil), nil, cache, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, settings, nil)
			h := NewOpenAIGatewayHandler(gw, service.NewConcurrencyService(&customVoiceConcurrencyCacheStub{}), cache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			h.SetCustomVoiceService(service.NewCustomVoiceService(repo))
			caps := service.NewCreativeCapabilityService(settings, nil, gw, h.apiKeyService, cfg, nil)
			caps.SetVoiceStore(slots)
			h.SetVoiceQuotaResolver((&CLIOAuthHandler{caps: caps, settings: settings}).MaxCustomVoicesForUser)
			key := &service.APIKey{ID: 11, UserID: 101, GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformComposite, SubscriptionType: service.SubscriptionTypeStandard},
				User: &service.User{ID: 101, Balance: 100, Status: service.StatusActive}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/custom-voices", strings.NewReader(`{"model":"qwen-audio-3.1-tts-plus","name":"Test","audio":"data:audio/wav;base64,UklGRiQAAABXQVZFZm10IBAAAAABAAEAESsAACJWAAACABAAZGF0YQAAAAA="}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(string(middleware.ContextKeyAPIKey), key)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 101, Concurrency: 5})
			if grok {
				voice := &service.UserCustomVoice{PublicID: service.GenerateCustomVoicePublicID(), UserID: key.UserID, AccountID: account.ID,
					Provider: service.CustomVoiceProviderGrok, Status: "pending_reconcile", UpstreamVoiceID: "upstream-voice"}
				h.finishAPIKeyVoice(c, key, account, voice, nil, 0.25, "USD")
				require.Len(t, repo.records, 1)
				slots.state = repo.records[0].Status
				if charges.fail {
					_, err := h.customVoiceService.ResolveVoiceForUserTTS(t.Context(), key.UserID, voice.PublicID)
					require.ErrorIs(t, err, service.ErrVoiceAccountUnavailable)
				}
			} else {
				h.CustomVoicesCreate(c)
				require.Equal(t, []int64{265}, slots.slot.EligibleIDs, rec.Body.String())
				require.Equal(t, 1, slots.slot.MaxCustomVoices)
				require.Equal(t, groupID, slots.slot.Wallet.GroupID)
				require.Positive(t, slots.slot.Wallet.AccountVoiceSoftLimit)
				require.LessOrEqual(t, slots.slot.Wallet.AccountVoiceSoftLimit, service.VoiceAccountHardLimit)
				if slots.full {
					require.Equal(t, http.StatusServiceUnavailable, rec.Code)
					require.Zero(t, calls)
					require.Zero(t, bills)
					return
				}
				require.Equal(t, 1, calls)
				require.Empty(t, repo.records)
			}
			require.Equal(t, 1, bills, rec.Body.String())
			if charges.fail {
				require.Equal(t, http.StatusServiceUnavailable, rec.Code)
				require.Equal(t, "pending_reconcile", slots.state)
				require.NotContains(t, rec.Body.String(), "upstream-voice")
			} else {
				require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
				require.Equal(t, "ready", slots.state)
				require.Contains(t, rec.Body.String(), `"status":"ready"`)
			}
		})
	}
}
