package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLibraryLocalMediaCacheHeaders(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "content"), 0700))
	h := NewLibraryHandler(service.NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: root}}))
	r := gin.New()
	r.GET("/media/*filepath", h.Media)
	for _, tc := range []struct {
		extensions string
		cache      string
	}{
		{"jpg JPEG png webp avif gif mp4 webm m4a mp3", "private, max-age=300"},
		{"html svg js md json pdf jpg.html unknown", "private, no-store"},
	} {
		for _, ext := range strings.Fields(tc.extensions) {
			t.Run(ext, func(t *testing.T) {
				name := "sample." + ext
				require.NoError(t, os.WriteFile(filepath.Join(root, "content", name), []byte("fixture"), 0600))
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/media/"+name, nil))
				require.Equal(t, http.StatusOK, w.Code)
				require.Equal(t, tc.cache, w.Header().Get("Cache-Control"))
				require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
				require.Contains(t, w.Header().Get("Content-Security-Policy"), "sandbox; default-src 'none'")
				if tc.cache == "private, max-age=300" {
					require.Contains(t, w.Header().Values("Vary"), "Authorization")
				}
			})
		}
	}
}

func TestLibrarySelectLibraryAISearchModel(t *testing.T) {
	for _, tc := range []struct{ ids, defaultID, want string }{
		{"gpt-6.3-astra gpt-5.4-nano gpt-5.4-mini gpt-6.1-terra gpt-6-luna", "gpt-6.3-astra", "gpt-6-luna"},
		{"gpt-6.3-astra gpt-5.4-nano gpt-5.4-mini gpt-6.1-terra", "gpt-6.3-astra", "gpt-6.1-terra"},
		{"gpt-5.4-nano gpt-5.4-mini gpt-5.6-luna", "gpt-5.4-mini", "gpt-5.6-luna"},
		{"gpt-5.4-nano gpt-5.4-mini gpt-6.2-sol", "gpt-6.2-sol", "gpt-5.4-mini"},
		{"gpt-6.3-astra gpt-6.2-sol", "gpt-6.3-astra", "gpt-6.2-sol"},
		{"large text", "TEXT", "text"},
		{"large text", "missing", "large"},
		{"", "missing", ""},
	} {
		w := &service.CanvasDirectorResolvedWallet{DefaultModel: tc.defaultID}
		for _, id := range strings.Fields(tc.ids) {
			w.Models = append(w.Models, service.CanvasDirectorWalletModel{ID: id})
		}
		require.Equal(t, tc.want, SelectLibraryAISearchModel(w).ID)
	}
	require.Empty(t, SelectLibraryAISearchModel(nil).ID)
}

func TestLibraryDirectorFailure(t *testing.T) {
	for _, err := range []error{
		service.ErrInsufficientBalance,
		infraerrors.New(http.StatusPaymentRequired, "PAYMENT_REQUIRED", "private"),
		infraerrors.New(http.StatusForbidden, "INSUFFICIENT_BALANCE", "private"),
		&service.UpstreamFailoverError{StatusCode: http.StatusPaymentRequired},
	} {
		require.Equal(t, "insufficient_balance", libraryDirectorFailure(err))
	}
	require.Equal(t, "ai_failed", libraryDirectorFailure(errors.New("private")))
}

type libraryWalletSettings struct {
	service.SettingRepository
	reads int
}

func (r *libraryWalletSettings) GetValue(_ context.Context, key string) (string, error) {
	if key != "canvas_director_wallet" {
		return "", service.ErrSettingNotFound
	}
	r.reads++
	return `{"enabled":true,"pricing_group_id":6,"account_ids":[11],"default_model":"gpt-6.2-sol","models":["gpt-6.2-sol","gpt-5.4-nano","gpt-6-luna"]}`, nil
}

type libraryWalletUsers struct {
	service.UserRepository
	checks  int
	balance float64
}

func (r *libraryWalletUsers) GetByID(_ context.Context, id int64) (*service.User, error) {
	return &service.User{ID: id, Status: service.StatusActive, Balance: r.balance, BonusBalance: 100}, nil
}

func (r *libraryWalletUsers) GetPermanentBalance(context.Context, int64) (float64, error) {
	r.checks++
	return r.balance, nil
}

type libraryWalletGroups struct{ service.GroupRepository }

func (libraryWalletGroups) GetByID(_ context.Context, id int64) (*service.Group, error) {
	return &service.Group{ID: id, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.3}, nil
}

type libraryWalletAccounts struct{ service.AccountRepository }

func (libraryWalletAccounts) GetByIDs(_ context.Context, ids []int64) ([]*service.Account, error) {
	return []*service.Account{{ID: ids[0], Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "PRIVATE"}}}, nil
}

type libraryWalletUpstream struct {
	service.HTTPUpstream
	t     *testing.T
	calls int
}

func (u *libraryWalletUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.calls++
	require.EqualValues(u.t, 11, accountID)
	require.Equal(u.t, "/v1/responses", req.URL.Path)
	body, err := io.ReadAll(req.Body)
	require.NoError(u.t, err)
	require.Contains(u.t, string(body), `"model":"gpt-6-luna"`)
	require.Contains(u.t, string(body), `"type":"input_text"`)
	require.Contains(u.t, string(body), `"stream":false`)
	require.Contains(u.t, string(body), "skill:one")
	require.NotContains(u.t, string(body), "PRIVATE")
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"wallet-call"}},
		Body: io.NopCloser(strings.NewReader(`{"id":"resp_PRIVATE","model":"gpt-6-luna","output_text":"{\"picks\":[{\"id\":\"skill:one\",\"reason\":\"适合设计\"}]}","usage":{"input_tokens":1000,"output_tokens":100,"input_tokens_details":{"cached_tokens":200}}}`)),
	}, nil
}

type libraryWalletCharges struct {
	service.UsageBillingRepository
	service.UsageLogRepository
	commands []*service.UsageBillingCommand
	logs     []*service.UsageLog
}

func (r *libraryWalletCharges) Apply(_ context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	r.commands = append(r.commands, cmd)
	return &service.UsageBillingApplyResult{Applied: true}, nil
}

func (r *libraryWalletCharges) Create(_ context.Context, log *service.UsageLog) (bool, error) {
	r.logs = append(r.logs, log)
	return true, nil
}

type libraryWalletLedger struct {
	service.APIKeyRepository
	t     *testing.T
	calls int
}

func (l *libraryWalletLedger) EnsureDirectorLedgerID(ctx context.Context, userID, groupID int64) (int64, error) {
	l.calls++
	require.EqualValues(l.t, 7, userID)
	require.EqualValues(l.t, 6, groupID)
	require.True(l.t, service.RequiresPermanentMeteredBalance(ctx))
	deadline, ok := ctx.Deadline()
	require.True(l.t, ok)
	require.LessOrEqual(l.t, time.Until(deadline), 20*time.Second)
	return 99, nil
}

func TestLibraryMetaWithDirectorAndPermanentBalance(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "_curated")
	require.NoError(t, os.Mkdir(dir, 0700))
	for _, tab := range []string{"index", "skills", "ads", "aso", "playbooks", "directions"} {
		data := `{"items":[]}`
		switch tab {
		case "index":
			data = `{"counts":{},"ai_search":{"available":true,"model":"forged"}}`
		case "skills":
			data = `{"items":[{"id":"skill:one","name":"design"}]}`
		}
		require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog_"+tab+".json"), []byte(data), 0600))
	}
	external := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("unexpected external call")
	}))
	defer external.Close()
	cfg := &config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: root, RecommendAPIURL: external.URL, RecommendAPIKey: "PRIVATE", RecommendModel: "legacy"}}
	svc := service.NewLibraryService(cfg)
	h := NewLibraryHandler(svc)
	cached, err := svc.Meta(t.Context())
	require.NoError(t, err)
	require.Nil(t, cached.AISearch)
	repo := &libraryWalletSettings{}
	settings := service.NewSettingService(repo, cfg)
	users, ledger := &libraryWalletUsers{}, &libraryWalletLedger{t: t}
	billing := service.NewBillingCacheService(nil, users, nil, ledger, nil, nil, cfg, nil)
	defer billing.Stop()
	upstream, charges := &libraryWalletUpstream{t: t}, &libraryWalletCharges{}
	prices := service.NewBillingService(cfg, nil)
	gw := &OpenAIGatewayHandler{
		gatewayService:      service.NewOpenAIGatewayService(libraryWalletAccounts{}, charges, charges, users, nil, nil, nil, cfg, nil, nil, prices, nil, billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil),
		apiKeyService:       service.NewAPIKeyService(ledger, users, libraryWalletGroups{}, nil, nil, nil, cfg),
		billingCacheService: billing,
	}
	request := func(fn gin.HandlerFunc, body string) string {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		method, path := http.MethodGet, "/meta"
		if body != "" {
			method, path = http.MethodPost, "/recommend"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		c.Request = req
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		fn(c)
		require.Same(t, req, c.Request)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.True(t, json.Valid(w.Body.Bytes()))
		require.NotContains(t, w.Body.String(), "PRIVATE")
		return w.Body.String()
	}
	meta := request(h.MetaWithDirector(gw, settings), "")
	require.Contains(t, meta, `"ai_search":{"available":true,"model":"gpt-6-luna","currency":"USD","funding_source":"permanent_balance_only","bonus_balance_allowed":false}`)
	require.Nil(t, cached.AISearch)
	require.Contains(t, request(h.MetaWithDirector(nil, nil), ""), `"ai_search":{"available":true,"model":"legacy","bonus_balance_allowed":false}`)
	require.NotContains(t, request(h.Meta, ""), "ai_search")
	require.Nil(t, cached.AISearch)
	recommend := h.RecommendWithDirector(gw, settings)
	free := request(recommend, `{"idea":"design","use_ai":false}`)
	require.Contains(t, free, `"mode":"smart_match"`)
	require.NotContains(t, free, "actual_cost")
	require.NotContains(t, free, `"filtered"`)
	empty := request(recommend, `{"idea":"design","tab":"skills","has_video":true,"use_ai":true}`)
	require.Contains(t, empty, `"filtered":true`)
	require.Contains(t, empty, `"items":[]`)
	require.NotContains(t, empty, "actual_cost")
	require.Zero(t, upstream.calls)
	require.Empty(t, charges.commands)
	require.Equal(t, 1, repo.reads)
	require.Zero(t, ledger.calls)
	require.Zero(t, users.checks)
	degraded := request(recommend, `{"idea":"design","use_ai":true}`)
	require.Equal(t, 1, ledger.calls)
	require.Equal(t, 1, users.checks)
	require.Contains(t, degraded, `"mode":"smart_match"`)
	require.Contains(t, degraded, `"fallback_reason":"insufficient_balance"`)
	require.Contains(t, degraded, `"billing_note":"账户永久余额不足，已自动切回免费智能匹配"`)
	require.Contains(t, degraded, `"id":"skill:one"`)
	require.Zero(t, upstream.calls)
	require.Empty(t, charges.commands)

	users.balance = 10
	paid := request(recommend, `{"idea":"design","use_ai":true}`)
	require.Equal(t, 1, upstream.calls, paid)
	require.Len(t, charges.commands, 1)
	cmd := charges.commands[0]
	require.True(t, cmd.DisallowBonusBalance)
	require.EqualValues(t, 99, cmd.APIKeyID)
	require.EqualValues(t, 7, cmd.UserID)
	require.Positive(t, cmd.BalanceCost)
	require.Len(t, charges.logs, 1)
	require.Equal(t, "/api/v1/library/recommend", *charges.logs[0].InboundEndpoint)
	var result struct {
		Data service.LibraryRecommendResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(paid), &result))
	require.Equal(t, "ai_rerank", result.Data.Mode)
	require.Equal(t, "gpt-6-luna", result.Data.Model)
	require.Equal(t, "permanent_balance_only", result.Data.FundingSource)
	require.Positive(t, result.Data.ActualCost)
	require.Equal(t, &service.LibraryRecommendUsage{InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 200}, result.Data.Usage)
}

func libraryRequest(cfg config.LibraryConfig, path string) *httptest.ResponseRecorder {
	h := NewLibraryHandler(service.NewLibraryService(&config.Config{Library: cfg}))
	r := gin.New()
	r.GET("/meta", h.Meta)
	r.GET("/preview", h.PublicPreview)
	r.GET("/items", h.ListItems)
	r.GET("/items/:id", h.GetItem)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestLibraryPreviewDisabled(t *testing.T) {
	w := libraryRequest(config.LibraryConfig{}, "/preview?page=2")
	require.Equal(t, http.StatusOK, w.Code)
	require.Empty(t, w.Header().Get("Cache-Control"))
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	require.JSONEq(t, `{"enabled":false,"counts":{},"tabs":{}}`, string(envelope.Data))
}

func TestLibraryRecommendValidationAndLimit(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "_curated"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "_curated", "catalog_ads.json"), []byte(`{"items":[]}`), 0600))
	h := NewLibraryHandler(service.NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: dir}}))
	post := func(uid int64, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/recommend", strings.NewReader(body))
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: uid})
		h.Recommend(c)
		return w
	}
	require.Equal(t, http.StatusUnauthorized, post(0, `{}`).Code)
	require.Equal(t, http.StatusBadRequest, post(1, `{`).Code)
	for _, idea := range []string{"", " 一 ", strings.Repeat("人", 401)} {
		w := post(1, `{"idea":"`+idea+`"}`)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Contains(t, w.Body.String(), "INVALID_LIBRARY_IDEA")
	}
	w := post(1, `{"idea":"广告","tab":"../other"}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "INVALID_LIBRARY_TAB")
	const valid = `{"idea":"广告","tab":"ads"}`
	require.Equal(t, http.StatusOK, post(1, `{"idea":"`+strings.Repeat("人", 400)+`","tab":"ads"}`).Code)
	for range 11 {
		require.Equal(t, http.StatusOK, post(1, valid).Code)
	}
	require.Equal(t, http.StatusTooManyRequests, post(1, valid).Code)
	require.Equal(t, http.StatusOK, post(2, valid).Code)
}

func TestLibraryQueryAndFacetCounts(t *testing.T) {
	root := t.TempDir()
	cfg := config.LibraryConfig{Enabled: true, LocalDir: root}
	dir := filepath.Join(root, "_curated")
	require.NoError(t, os.Mkdir(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog_index.json"), []byte(`{"counts":{}}`), 0600))
	for _, tab := range []string{"ads", "aso", "playbooks", "directions"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog_"+tab+".json"), []byte(`{"items":[]}`), 0600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog_skills.json"), []byte(`{"items":[
		{"id":"skill:a","platform":"web","track":"demo","tone":"warm","stars":1,"has_ab_video":true},
		{"id":"skill:b","platform":"web","track":"demo","tone":"warm","stars":2,"media":{"loop":"b.mp4"}},
		{"id":"skill:c","platform":"web","track":"demo","tone":"warm","stars":3},
		{"id":"skill:d","platform":"app","track":"demo","tone":"warm","stars":4,"has_ab_video":true},
		{"id":"skill:e","platform":"web","track":"intro","tone":"warm","stars":5,"has_ab_video":true},
		{"id":"skill:f","platform":"web","track":"demo","tone":"cool","stars":6,"has_ab_video":true}
	]}`), 0600))
	for _, tc := range []struct {
		video string
		total int
		first string
	}{{"1", 2, "skill:b"}, {"true", 2, "skill:b"}, {"0", 3, "skill:c"}} {
		w := libraryRequest(cfg, "/items?platform=web&track=demo&tone=warm&sort=stars&page_size=1&has_video="+tc.video)
		require.Equal(t, http.StatusOK, w.Code)
		var result struct {
			Data service.LibraryPage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, tc.total, result.Data.Total)
		require.True(t, result.Data.HasMore)
		require.Len(t, result.Data.Items, 1)
		require.Equal(t, tc.first, result.Data.Items[0]["id"])
	}
	w := libraryRequest(cfg, "/meta")
	require.Equal(t, http.StatusOK, w.Code)
	var result struct {
		Data struct {
			Facets      map[string]map[string][]string       `json:"facets"`
			FacetCounts map[string]map[string]map[string]int `json:"facet_counts"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, []string{"web", "app"}, result.Data.Facets["skills"]["platforms"])
	require.Equal(t, map[string]int{"web": 5, "app": 1}, result.Data.FacetCounts["skills"]["platforms"])
}

func TestLibraryDisabled(t *testing.T) {
	w := libraryRequest(config.LibraryConfig{}, "/meta")
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"enabled":false,"counts":{}}}`, w.Body.String())
	w = libraryRequest(config.LibraryConfig{}, "/items")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"items":[]`)
	require.Contains(t, w.Body.String(), `"enabled":false`)
	w = libraryRequest(config.LibraryConfig{}, "/items/skill:test")
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), "LIBRARY_DISABLED")
}

func TestLibraryFiltersAndErrors(t *testing.T) {
	root := t.TempDir()
	cfg := config.LibraryConfig{Enabled: true, LocalDir: root, MediaBaseURL: "https://example.org/assets/"}
	require.NoError(t, os.Mkdir(filepath.Join(root, "_curated"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "_curated", "catalog_skills.json"), []byte(`{"items":[{"id":"skill:one","has_ab_image":true,"media":{"thumb":"a.png"}},{"id":"skill:two"}]}`), 0600))
	w := libraryRequest(cfg, "/items?ab_only=true&page_size=500")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"page_size":100`)
	require.Contains(t, w.Body.String(), `"total":1`)
	require.Contains(t, w.Body.String(), "https://example.org/assets/a.png")
	for _, tc := range []struct {
		path   string
		code   int
		reason string
	}{
		{"/items?tab=../bad", 400, "INVALID_LIBRARY_TAB"},
		{"/items/invalid", 400, "INVALID_LIBRARY_ID"},
		{"/items/skill:missing", 404, "LIBRARY_ITEM_NOT_FOUND"},
		{"/items/ad:missing", 503, "LIBRARY_UNAVAILABLE"},
	} {
		w = libraryRequest(cfg, tc.path)
		require.Equal(t, tc.code, w.Code)
		require.Contains(t, w.Body.String(), tc.reason)
		require.NotContains(t, w.Body.String(), root)
	}
}
