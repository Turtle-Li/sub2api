package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func playgroundHandlerSubject(c *gin.Context) {
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 3})
	c.Next()
}

func TestPlaygroundCatalogFiltersAndPricingDisclosure(t *testing.T) {
	const raw = "sk-test-catalog-1234"
	fallbackID := int64(9)
	group := &service.Group{ID: 1, Platform: service.PlatformAnthropic, Status: service.StatusActive,
		ClaudeCodeOnly: true, FallbackGroupID: &fallbackID, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"claude-sonnet-4-6", "gpt-image-*"}}}
	keyOnly := &service.Group{ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, IsExclusive: true}
	forbidden := &service.Group{ID: 3, Platform: service.PlatformOpenAI, Status: service.StatusActive, IsExclusive: true}
	emptyAfterFilter := &service.Group{ID: 4, Platform: service.PlatformTypeSafe, Status: service.StatusActive}
	price := 0.00003
	source := []service.PlazaGroup{
		{ID: 1, SourceGroup: group, Platform: group.Platform, Models: []service.PlazaModel{
			{Name: "claude-sonnet-4-6", Platform: group.Platform, Pricing: &service.ChannelModelPricing{InputPrice: &price}, OfficialPricing: &service.PlazaOfficialPricing{InputPrice: &price}},
			{Name: "claude-opus-4-6", Platform: group.Platform}, {Name: "gpt-image-2", GPTImage: true},
		}},
		{ID: 2, SourceGroup: keyOnly, Platform: keyOnly.Platform, IsExclusive: true, Models: []service.PlazaModel{
			{Name: "gpt-5.4", Platform: keyOnly.Platform},
		}},
		{ID: 3, SourceGroup: forbidden, IsExclusive: true},
		{ID: 4, SourceGroup: emptyAfterFilter, Platform: emptyAfterFilter.Platform, Models: []service.PlazaModel{
			{Name: "system-one-only", Platform: emptyAfterFilter.Platform},
		}},
	}
	keys := []service.APIKey{
		{ID: 1, GroupID: &keyOnly.ID, Group: keyOnly, Key: raw, Name: raw, Status: service.StatusActive},
		{ID: 2, GroupID: &forbidden.ID, Group: forbidden, Key: service.StudioAgentLedgerPrefix + "test", Status: service.StatusActive},
		{ID: 3, Key: "unbound-key", Status: service.StatusActive},
	}
	for i, models := range [][]string{{service.MuseImageModel}, {service.KlingVideoModel, service.GoodPutH3Model}, {service.KlingVideoModel},
		{service.GoodPutH3Model}, {service.GoodPutWanVideoModel}, {service.HiAPISeedanceMiniModel}, {"gpt-image-2"}} {
		g := &service.Group{ID: int64(50 + i), Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard,
			AllowImageGeneration: true, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: models}}
		source = append(source, service.PlazaGroup{SourceGroup: g, ID: g.ID, Platform: g.Platform, Models: []service.PlazaModel{{Name: "fake-text-model"}}})
		keys = append(keys, service.APIKey{ID: g.ID, GroupID: &g.ID, Group: g, Key: "media-group-key", Status: service.StatusActive})
	}
	for _, showPricing := range []bool{false, true} {
		catalog, choices, _ := buildPlaygroundCatalog(&config.Config{}, source, keys, map[int64]struct{}{}, false, map[int64]bool{1: true}, nil, showPricing, "en")
		require.Len(t, catalog, 2)
		require.Len(t, catalog[0].Models, 1, "both the allowlist and the media filter must apply")
		require.Equal(t, int64(2), catalog[1].ID)
		m := catalog[0].Models[0]
		require.Equal(t, "claude-sonnet-4-6", m.Name)
		require.Equal(t, "anthropic_messages", m.DefaultProtocol)
		require.Equal(t, "anthropic_adaptive", m.Capabilities.ThinkingMode)
		require.True(t, m.Capabilities.ForbidTempAndTopPTogether)
		require.True(t, catalog[0].ClaudeCodeOnly && catalog[0].HasFallbackGroup && catalog[0].HasActiveSubscription)
		require.Equal(t, showPricing, m.Pricing != nil)
		require.Equal(t, showPricing, m.OfficialPricing != nil)
		require.Len(t, choices, 1)
		require.Equal(t, "sk-****1234", choices[0].MaskedKey)
		payload, err := json.Marshal(gin.H{"groups": catalog, "keys": choices})
		require.NoError(t, err)
		require.NotContains(t, string(payload), raw)
		require.NotContains(t, string(payload), `"key":`)
		if !showPricing {
			require.Contains(t, string(payload), `"pricing":null,"official_pricing":null`)
		}
	}
}

func TestPlaygroundCatalogThinkingFamilies(t *testing.T) {
	for _, tc := range []struct {
		platform, name, mode, protocol string
		levels                         []string
	}{
		{service.PlatformOpenAI, "gpt-5.4", "openai_effort", "openai_responses", nil},
		{service.PlatformAnthropic, "claude-opus-4-5", "anthropic_budget", "anthropic_messages", nil},
		{service.PlatformGemini, "gemini-3.1-pro", "gemini_level", "gemini_native", []string{"low", "medium", "high"}},
		{service.PlatformGemini, "gemini-3-pro-preview", "gemini_level", "gemini_native", []string{"low", "high"}},
		{service.PlatformGemini, "gemini-2.5-pro", "gemini_budget", "gemini_native", nil},
		{service.PlatformDeepseek, "deepseek-reasoner", "deepseek_reasoner", "openai_chat", nil},
		{service.PlatformOpenAI, "gpt-4o", "none", "openai_chat", nil},
	} {
		protocols, def, caps := playgroundModelMetadata(tc.platform, service.PlazaModel{Name: tc.name, Platform: tc.platform})
		require.Contains(t, protocols, tc.protocol)
		require.Equal(t, tc.protocol, def)
		require.Equal(t, tc.mode, caps.ThinkingMode)
		require.Equal(t, tc.levels, caps.SupportedThinkingLevels)
		require.Equal(t, tc.mode != "none", caps.SupportsThinking)
	}
}

type playgroundKeyStoreStub struct {
	group   *service.Group
	list    []service.APIKey
	created int
}

func (s *playgroundKeyStoreStub) PlaygroundBindableGroup(_ context.Context, userID, groupID int64) (*service.Group, error) {
	if userID != 7 || groupID != s.group.ID {
		return nil, service.ErrGroupNotAllowed
	}
	return s.group, nil
}

func (s *playgroundKeyStoreStub) ListPlaygroundKeys(context.Context, int64, service.APIKeyListFilters) ([]service.APIKey, error) {
	return s.list, nil
}

func (s *playgroundKeyStoreStub) Create(_ context.Context, userID int64, req service.CreateAPIKeyRequest) (*service.APIKey, error) {
	s.created++
	key := service.APIKey{ID: int64(100 + s.created), UserID: userID, GroupID: req.GroupID, Status: service.StatusActive,
		Name: req.Name, Key: "sk-test-new-playground-9876"}
	s.list = append(s.list, key)
	return &key, nil
}

func TestPlaygroundEnsureKeyIdempotentAndLocked(t *testing.T) {
	d, expired := int64(12), time.Now().Add(-time.Hour)
	store := &playgroundKeyStoreStub{group: &service.Group{ID: d, Platform: service.PlatformOpenAI, Status: service.StatusActive}}
	key := service.APIKey{UserID: 7, GroupID: &d, Status: service.StatusActive, Key: "sk-playground-private-aaaa"}
	badIP, badExpiry, badQuota, agent, foreign := key, key, key, key, key
	badIP.IPWhitelist = []string{"127.0.0.1"}
	badExpiry.ExpiresAt, badQuota.Quota, badQuota.QuotaUsed = &expired, 1, 1
	agent.Key = service.StudioAgentLedgerPrefix + "fixture"
	foreign.UserID = 8
	store.list = []service.APIKey{badIP, badExpiry, badQuota, agent, foreign}
	mini := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })
	g := gin.New()
	g.POST("/keys", playgroundHandlerSubject, playgroundEnsureKey(store, redisClient, &config.Config{}))
	send := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("POST", "/keys", strings.NewReader(body)))
		return w
	}
	const lock = "playground:ensure-key:7:12"
	require.NoError(t, mini.Set(lock, "other-run"))
	require.Equal(t, 409, send(`{"group_id":12}`).Code)
	require.Zero(t, store.created)
	mini.Del(lock)
	for i := range 2 {
		w := send(`{"group_id":12,"name":"Playground group 12"}`)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"id":101`)
		require.Contains(t, w.Body.String(), `"masked_key":"sk-****9876"`)
		require.NotContains(t, w.Body.String(), "sk-test-new-playground")
		require.NotContains(t, w.Body.String(), `"key":`)
		if i == 0 {
			require.Contains(t, w.Body.String(), `"created":true`)
		} else {
			require.Contains(t, w.Body.String(), `"created":false`)
		}
	}
	require.Equal(t, 1, store.created)
	require.Equal(t, 200, send(`{"group_id":12,"force_create":true}`).Code)
	require.Equal(t, 2, store.created)
	store.group.ModelAllowlist = service.GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-2"}}
	require.Equal(t, 403, send(`{"group_id":12}`).Code)
	require.Equal(t, 403, send(`{"group_id":13}`).Code)
}

type playgroundUsageStub func(context.Context, int64, []string) (*service.UsageLog, error)

func (s playgroundUsageStub) GetUserUsageByRequestIDs(ctx context.Context, user int64, ids []string) (*service.UsageLog, error) {
	return s(ctx, user, ids)
}

func TestPlaygroundUsageScopingProjectionAndCache(t *testing.T) {
	const clientID = "550e8400-e29b-41d4-a716-446655440000"
	const responseID = "resp_valid-test_id"
	model, mapped, secret, channel := "claude-sonnet-4-6", "private-upstream-model", "sk-private-no-output", int64(5)
	var exposed bool
	var queries [][]string
	g := gin.New()
	g.GET("/usage/:client_request_id", playgroundHandlerSubject, playgroundUsage(playgroundUsageStub(func(_ context.Context, user int64, ids []string) (*service.UsageLog, error) {
		require.Equal(t, int64(7), user)
		queries = append(queries, ids)
		log := &service.UsageLog{UserID: user, RequestID: ids[len(ids)-1], AccountID: 123, APIKeyID: 12,
			Model: mapped, RequestedModel: model, UpstreamResponseModel: &mapped, ChannelID: &channel,
			APIKey: &service.APIKey{Key: secret}, IPAddress: &secret, UserAgent: &secret, SessionID: &secret,
			InputTokens: 100, CacheReadTokens: 150, CacheCreationTokens: 50,
			InputCost: 0.02, CacheReadCost: 0.01, TotalCost: 0.04, ActualCost: 0.01, RateMultiplier: 0.5}
		if len(ids) == 1 {
			log.UserID = 8 // A foreign row must not be serialized, even if a repo returns it.
		}
		return log, nil
	}), func(_ context.Context, id int64) bool { return id == channel && exposed }))
	send := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "/usage/"+path, nil))
		return w
	}
	for _, invalid := range []string{"invalid", clientID + "?response_id=", clientID + "?response_id=other", clientID + "?response_id=resp_valid&response_id=resp_other"} {
		require.Equal(t, 400, send(invalid).Code)
	}
	require.Empty(t, queries)
	w := send(clientID)
	require.Equal(t, 404, w.Code)
	require.Contains(t, w.Body.String(), "USAGE_PENDING")
	require.Equal(t, []string{"client:" + clientID}, queries[0])
	w = send(strings.ToUpper(clientID) + "?response_id=" + responseID)
	require.Equal(t, 200, w.Code)
	require.Equal(t, []string{"client:" + clientID, responseID}, queries[1])
	for _, disallowed := range []string{"account_id", "ip_address", "user_agent", "session_id", `"api_key"`, "sk-", mapped, "response_model"} {
		require.NotContains(t, w.Body.String(), disallowed)
	}
	var result struct{ Data playgroundUsageDTO }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, 0.5, result.Data.CacheHitRatio)
	require.InDelta(t, 0.005, result.Data.CacheSavingsActual, 1e-10)
	require.Equal(t, model, result.Data.Model)
	require.Equal(t, "USD", result.Data.Currency)
	exposed = true
	require.Contains(t, send(clientID+"?response_id="+responseID).Body.String(), `"response_model":"`+mapped+`"`)
}
