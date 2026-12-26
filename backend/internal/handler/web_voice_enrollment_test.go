package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type webVoiceStore struct {
	service.CLIOAuthRepository
	service.VoiceEnrollmentStore
	cliReceiptFault
	key          service.CLIPaidKey
	slot         service.VoiceSlot
	transitions  []string
	insufficient bool
}

func (s *webVoiceStore) ClaimCLI(ctx context.Context, k service.CLIPaidKey, id string) (service.CLIPaidReceipt, bool, error) {
	s.key = k
	return s.cliReceiptFault.ClaimCLI(ctx, k, id)
}
func (s *webVoiceStore) VoiceCounts(context.Context, int64, []int64) (int, map[int64]int, error) {
	return 0, map[int64]int{}, nil
}
func (s *webVoiceStore) TeamVoiceGrantStatus(context.Context, int64) (*service.MemberTeamVoiceStatus, error) {
	return &service.MemberTeamVoiceStatus{InActiveTeam: true, TeamID: 10, TeamRole: "member", TeamMaxVoices: 3}, nil
}
func (s *webVoiceStore) ReserveVoice(_ context.Context, v service.VoiceSlot) (int64, error) {
	s.slot = v
	return 11, nil
}
func (s *webVoiceStore) TransitionVoice(_ context.Context, _ int64, _, _, to, _ string) error {
	s.transitions = append(s.transitions, to)
	return nil
}
func (s *webVoiceStore) CanFundCLI(ctx context.Context, _ int64, _ float64, bonus bool) (bool, error) {
	return !bonus && service.RequiresPermanentMeteredBalance(ctx) && !s.insufficient, nil
}

const webVoicePath = "/api/v1/user/custom-voices"

func webVoiceFixture(t *testing.T) (*gin.Engine, *webVoiceStore, *studioTestUpstream, *libraryWalletCharges) {
	t.Helper()
	gw, settings, users, up, bills := studioWalletFixture(t)
	up.body = `{"output":{"voice":"fixture-clone"}}`
	store := &webVoiceStore{}
	caps := service.NewCreativeCapabilityService(settings, nil, gw.gatewayService, gw.apiKeyService, gw.cfg, nil)
	h := NewCLIOAuthHandler(service.NewCLIOAuthService(store, users), caps, settings, gw.cfg)
	r := studioTestRouter()
	r.Use(middleware.RequestBodyLimit(16<<20, httputil.NewBodyMemoryBudget(64<<20)))
	r.GET(webVoicePath+"/summary", h.UserCustomVoiceSummary)
	r.POST(webVoicePath+"/enroll/quote", h.WebEnroll(gw, true))
	r.POST(webVoicePath, CLIMediaActivityMiddleware(), h.WebEnroll(gw, false))
	return r, store, up, bills
}
func webVoiceForm() map[string]string {
	return map[string]string{"file": "RIFF0000WAVE" + strings.Repeat("x", 40), "target_model": "qwen3-tts-vc", "preferred_name": "旁白", "description": "本人授权录音", "language": "zh", "scope": "personal", "request_id": "abcdefgh", "consent_confirmed": "true"}
}

func TestWebVoiceQuoteAndValidation(t *testing.T) {
	r, store, up, bills := webVoiceFixture(t)
	got := studioTestJSON(r, webVoicePath+"/summary", "")
	require.Equal(t, 200, got.Code)
	require.Contains(t, got.Body.String(), `"default_model":"qwen3-tts-vc"`)
	require.Contains(t, got.Body.String(), `"models":["qwen3-tts-vc"]`)
	require.Contains(t, got.Body.String(), `"currency":"USD"`)
	quote := webVoicePath + "/enroll/quote"
	got = studioTestJSON(r, quote, `{"target_model":"qwen3-tts-vc","scope":"auto"}`)
	require.Equal(t, 200, got.Code, got.Body.String())
	for _, field := range []string{`"dry_run":true`, `"enrollment_price":0.25`, `"estimated_cost":0.25`, `"funding_source":"permanent_balance_only"`, `"bonus_balance_allowed":false`, `"billing":`, `"personal_quota":`, `"team_quota":`, `"owner_scope":"personal"`} {
		require.Contains(t, got.Body.String(), field)
	}
	got = toolsRequest(t, r, quote, map[string]string{"target_model": "qwen3-tts-vc", "scope": "team"})
	require.Equal(t, 200, got.Code)
	require.Contains(t, got.Body.String(), "TEAM_VOICE_APPROVAL_REQUIRED")
	for field, value := range map[string]string{"consent_confirmed": "TRUE", "request_id": "bad key!", "scope": "all", "file": "invalid", "name": "duplicate", "target_model": "arbitrary"} {
		form := webVoiceForm()
		form[field] = value
		got = toolsRequest(t, r, webVoicePath, form)
		require.Equal(t, 400, got.Code, field)
		if field == "consent_confirmed" {
			require.Contains(t, got.Body.String(), "合法授权")
		}
	}
	form := webVoiceForm()
	delete(form, "request_id")
	require.Equal(t, 400, toolsRequest(t, r, webVoicePath, form).Code)
	require.Zero(t, store.calls)
	require.Zero(t, up.calls)
	require.Empty(t, bills.commands)
}

func TestWebVoiceSingleSettlementAndActivity(t *testing.T) {
	r, store, up, bills := webVoiceFixture(t)
	repo := &captureMediaActivityRepo{}
	rec := service.NewMediaActivityRecorder(repo)
	t.Cleanup(func() { service.SetGlobalMediaActivityRecorder(nil) })
	form := webVoiceForm()
	got := toolsRequest(t, r, webVoicePath, form)
	require.Equal(t, 201, got.Code, got.Body.String())
	require.NotContains(t, got.Body.String(), "fixture-clone")
	require.Equal(t, service.WebVoiceEnrollOperation, store.key.Operation)
	require.Empty(t, store.key.GrantID)
	require.EqualValues(t, 7, store.slot.UserID)
	require.Equal(t, "本人授权录音", store.slot.Description)
	require.Equal(t, "旁白", store.slot.Name)
	require.Equal(t, []string{"pending_reconcile", "ready"}, store.transitions)
	delete(form, "request_id")
	withKey := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		req.Header.Set("Idempotency-Key", "abcdefgh")
		r.ServeHTTP(w, req)
	})
	replay := toolsRequest(t, withKey, webVoicePath, form)
	require.Equal(t, "true", replay.Header().Get("X-Idempotency-Replayed"))
	require.JSONEq(t, got.Body.String(), replay.Body.String())
	require.Equal(t, 1, up.calls)
	require.Len(t, bills.commands, 1)
	require.True(t, bills.commands[0].DisallowBonusBalance)
	require.Positive(t, bills.commands[0].BalanceCost)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.NoError(t, rec.Stop(ctx))
	service.SetGlobalMediaActivityRecorder(nil)
	require.Len(t, repo.inserts, 1)
	entry := repo.inserts[0]
	require.Equal(t, service.MediaActivitySourceWebStudio, entry.Source)
	require.Empty(t, entry.GrantID)
	require.Equal(t, service.MediaActivityOpVoiceEnroll, entry.Operation)
	require.Equal(t, store.slot.PublicID, entry.ResourceID)
	require.Equal(t, store.key.OperationID(), entry.OperationID)
	form["description"] = "changed"
	require.Equal(t, 409, toolsRequest(t, withKey, webVoicePath, form).Code)
	require.Equal(t, 1, up.calls)
}

func TestWebVoiceUncertainAndDenied(t *testing.T) {
	for _, status := range []int{402, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			r, store, up, bills := webVoiceFixture(t)
			store.insufficient = status == 402
			up.status = 0
			for range 2 {
				got := toolsRequest(t, r, webVoicePath, webVoiceForm())
				require.Equal(t, status, got.Code, got.Body.String())
				require.NotContains(t, got.Body.String(), "PRIVATE")
				if status == 503 {
					require.Contains(t, got.Body.String(), "poll_only")
				}
			}
			require.Empty(t, bills.commands)
			if status == 503 {
				require.Equal(t, 1, up.calls)
				require.Equal(t, []string{"pending_reconcile"}, store.transitions)
			} else {
				require.Zero(t, up.calls)
			}
		})
	}
}
