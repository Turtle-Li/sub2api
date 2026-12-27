package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type studioTestLedger struct{ service.APIKeyRepository }

func (studioTestLedger) EnsureDirectorLedgerID(ctx context.Context, uid, gid int64) (int64, error) {
	if !service.RequiresPermanentMeteredBalance(ctx) || uid != 7 || gid != 6 {
		return 0, service.ErrDirectorWalletUnavailable
	}
	return 99, nil
}
func (studioTestLedger) EnsureAudioLedgerID(ctx context.Context, uid, gid int64) (int64, error) {
	return studioTestLedger{}.EnsureDirectorLedgerID(ctx, uid, gid)
}

type studioTestSettings struct{ service.SettingRepository }

func (studioTestSettings) GetValue(_ context.Context, k string) (string, error) {
	switch k {
	case "canvas_director_wallet":
		return `{"enabled":true,"pricing_group_id":6,"account_ids":[11,12],"default_model":"gpt-6.2-sol","models":["gpt-6.2-sol","gpt-5.4-nano","gpt-6-luna"]}`, nil
	case "audio_studio_wallet":
		return `{"group_id":6,"account_ids":[11],"voice_enrollment_price":0.25}`, nil
	}
	return "", service.ErrSettingNotFound
}

type studioTestAccounts struct{ service.AccountRepository }

func (studioTestAccounts) GetByIDs(_ context.Context, ids []int64) ([]*service.Account, error) {
	var result []*service.Account
	for _, id := range ids {
		credentials := map[string]any{"api_key": "PRIVATE"}
		if len(ids) == 1 {
			credentials["base_url"] = "https://dashscope.aliyuncs.com/compatible-mode/v1"
			credentials["model_mapping"] = map[string]any{"qwen3-tts-vc": "qwen3-tts-vc"}
		}
		result = append(result, &service.Account{ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Credentials: credentials})
	}
	return result, nil
}

type studioTestGroups struct{ service.GroupRepository }

func (studioTestGroups) GetByID(_ context.Context, id int64) (*service.Group, error) {
	return &service.Group{ID: id, Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1}, nil
}

type studioTestUpstream struct {
	service.HTTPUpstream
	calls         int
	status        int
	body, payload string
}

func (s *studioTestUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	s.calls++
	b, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	s.payload = string(b)
	if s.status == 0 {
		return nil, fmt.Errorf("private transport https://private.invalid/PRIVATE")
	}
	return &http.Response{StatusCode: s.status, Header: http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {fmt.Sprintf("studio-%d-%d", id, s.calls)}}, Body: io.NopCloser(strings.NewReader(s.body))}, nil
}

func studioWalletFixture(t *testing.T) (*OpenAIGatewayHandler, *service.SettingService, *libraryWalletUsers, *studioTestUpstream, *libraryWalletCharges) {
	t.Helper()
	cfg := &config.Config{RunMode: config.RunModeStandard}
	users := &libraryWalletUsers{balance: 10}
	ledger := studioTestLedger{}
	billing := service.NewBillingCacheService(nil, users, nil, ledger, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	up := &studioTestUpstream{status: 200}
	charges := &libraryWalletCharges{}
	settings := service.NewSettingService(studioTestSettings{}, cfg)
	gw := &OpenAIGatewayHandler{cfg: cfg, apiKeyService: service.NewAPIKeyService(ledger, users, studioTestGroups{}, nil, nil, nil, cfg), billingCacheService: billing,
		gatewayService: service.NewOpenAIGatewayService(studioTestAccounts{}, charges, charges, users, nil, nil, nil, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, billing, up, &service.DeferredService{}, nil, nil, nil, nil, nil, settings, nil)}
	return gw, settings, users, up, charges
}

func studioTestRouter() *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) })
	return r
}
func studioTestJSON(r http.Handler, path, body string) *httptest.ResponseRecorder {
	method := "POST"
	if body == "" {
		method = "GET"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestStudioPromptWallet(t *testing.T) {
	gw, settings, users, up, charges := studioWalletFixture(t)
	r := studioTestRouter()
	budget := httputil.NewBodyMemoryBudget(64 << 20)
	r.GET("/capabilities", gw.StudioPromptCapabilities(settings))
	r.POST("/optimize", middleware.RequestBodyLimit(StudioPromptJSONLimit, budget), gw.StudioPrompt(settings, false))
	r.POST("/describe", middleware.RequestBodyLimit(StudioPromptFormLimit, budget), gw.StudioPrompt(settings, true))
	r.POST("/off", gw.StudioPrompt(nil, false))
	capability := studioTestJSON(r, "/capabilities", "")
	require.Contains(t, capability.Body.String(), `"default_model":"gpt-5.4-nano"`)
	require.Contains(t, capability.Body.String(), `"max_image_bytes":8388608`)
	require.Contains(t, capability.Body.String(), `"bonus_balance_allowed":false`)
	const valid = `{"target":"video","mode":"camera","prompt":"雾中小船","style_hint":"水彩","language":"en"}`
	require.Equal(t, 503, studioTestJSON(r, "/off", valid).Code)
	for _, bad := range []string{valid + `{}`, `{"mode":"style","target":"image","prompt":"abc","stream":true}`, strings.Replace(valid, "camera", "unknown", 1), strings.Replace(valid, "video", "music", 1), strings.Replace(valid, "雾中小船", "  ", 1), strings.Replace(valid, "雾中小船", strings.Repeat("汉", 2001), 1), strings.Replace(valid, "水彩", strings.Repeat("汉", 201), 1), strings.Replace(valid, `"en"`, `"ja"`, 1), `{"model":"not-in-wallet","mode":"style","target":"image","prompt":"abc"}`} {
		require.Equal(t, 400, studioTestJSON(r, "/optimize", bad).Code)
	}
	require.Equal(t, 413, studioTestJSON(r, "/optimize", valid+strings.Repeat(" ", StudioPromptJSONLimit)).Code)
	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewGray(image.Rect(0, 0, 2, 2))))
	for _, fields := range []map[string]string{{}, {"image": toolsPNG}, {"image": img.String(), "detail": "very"}, {"image": img.String(), "language": "auto"}, {"image": img.String(), "image_url": "https://private.invalid"}} {
		require.Equal(t, 400, toolsRequest(t, r, "/describe", fields).Code)
	}
	require.Equal(t, 413, toolsRequest(t, r, "/describe", map[string]string{"image": strings.Repeat("x", studioPromptImageLimit+1)}).Code)
	users.balance = 0
	denied := studioTestJSON(r, "/optimize", valid)
	require.Equal(t, 402, denied.Code, denied.Body.String())
	require.Contains(t, denied.Body.String(), "INSUFFICIENT_BALANCE")
	require.Zero(t, up.calls)
	require.Empty(t, charges.commands)
	users.balance = 10
	up.body = `{"id":"resp_PRIVATE","model":"gpt-5.4-nano","output_text":"{\"prompt\":\"boat in fog\",\"negative_hint\":\"noise\",\"tags\":[\"boat\"]}","usage":{"input_tokens":1000,"output_tokens":100}}`
	got := studioTestJSON(r, "/optimize", valid)
	require.Equal(t, 200, got.Code, got.Body.String())
	require.Contains(t, got.Body.String(), `"negative_hint":"noise"`)
	require.NotContains(t, got.Body.String(), "tags")
	require.NotContains(t, got.Body.String(), "PRIVATE")
	require.Contains(t, up.payload, `"stream":false`)
	require.Contains(t, up.payload, "雾中小船")
	require.Contains(t, up.payload, "English")
	got = toolsRequest(t, r, "/describe", map[string]string{"image": img.String()})
	require.Equal(t, 200, got.Code, got.Body.String())
	require.Contains(t, got.Body.String(), `"tags":["boat"]`)
	require.NotContains(t, got.Body.String(), "negative_hint")
	require.Contains(t, up.payload, "data:image/png;base64,")
	require.Contains(t, up.payload, `"type":"input_image"`)
	require.Len(t, charges.commands, 2)
	for _, cmd := range charges.commands {
		require.True(t, cmd.DisallowBonusBalance)
		require.Positive(t, cmd.BalanceCost)
		require.EqualValues(t, 99, cmd.APIKeyID)
	}
	require.Len(t, charges.logs, 2)
	require.Equal(t, "/api/v1/studio-prompt/describe", *charges.logs[1].InboundEndpoint)
	up.status = 503
	up.body = `{"error":{"message":"https://private.invalid/PRIVATE"}}`
	got = studioTestJSON(r, "/optimize", valid)
	require.Equal(t, 502, got.Code)
	require.NotContains(t, got.Body.String(), "PRIVATE")
	require.Equal(t, 3, up.calls)
	require.Len(t, charges.commands, 2)
	up.status = 200
	up.body = `{"output_text":"PRIVATE","usage":{"input_tokens":10,"output_tokens":2}}`
	got = studioTestJSON(r, "/optimize", valid)
	require.Equal(t, 502, got.Code)
	require.NotContains(t, got.Body.String(), "PRIVATE")
	require.Equal(t, 4, up.calls)
}

func TestStudioPromptModesAndModelPriority(t *testing.T) {
	for _, m := range []string{"enhance", "camera", "style", "translate_en", "concise"} {
		body, err := (studioPromptInput{Prompt: "test", Target: "image", Mode: m}).payload("model")
		require.NoError(t, err)
		require.True(t, json.Valid(body))
		require.Contains(t, string(body), studioPromptModes[m])
		require.NotContains(t, string(body), "input_image")
	}
	w := &service.CanvasDirectorResolvedWallet{DefaultModel: "other"}
	for _, id := range []string{"other", "luna", "mini", "nano"} {
		w.Models = append(w.Models, service.CanvasDirectorWalletModel{ID: id})
		require.Equal(t, id, defaultStudioPromptModel(w))
	}
}

func TestParseStudioPromptJSON(t *testing.T) {
	var out studioPromptResult
	require.True(t, parseStudioPromptJSON(`{"prompt":"cinematic rain","negative_hint":"blur"}`, &out))
	require.Equal(t, "cinematic rain", out.Prompt)
	require.Equal(t, "blur", out.NegativeHint)

	out = studioPromptResult{}
	require.True(t, parseStudioPromptJSON("```json\n{\"prompt\":\"neon alley\",\"tags\":[\"cyberpunk\",\"night\"]}\n```", &out))
	require.Equal(t, "neon alley", out.Prompt)
	require.Equal(t, []string{"cyberpunk", "night"}, out.Tags)

	out = studioPromptResult{}
	require.True(t, parseStudioPromptJSON("Here is the JSON:\n{\"prompt\":\"misty river\"}\nThanks!", &out))
	require.Equal(t, "misty river", out.Prompt)

	for _, invalid := range []string{"", "   ", "plain text without braces", "```json\nnot json\n```", "{broken}"} {
		out = studioPromptResult{}
		require.False(t, parseStudioPromptJSON(invalid, &out), "expected parse failure for %q", invalid)
	}
}
