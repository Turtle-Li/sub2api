//go:build integration

package repository

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Only the upstream generation/file operations are fixtures. Panel JWT, bearer
// auth, route registration, receipts, charges and files are exercised through
// the shipped handlers, with the package's isolated PostgreSQL and Redis.
type agentImageFixture struct {
	service.BatchImageProvider
	name, line string
	posts      int
}

func (p *agentImageFixture) Name() string                          { return p.name }
func (p *agentImageFixture) SupportsAccount(*service.Account) bool { return true }
func (p *agentImageFixture) Submit(_ context.Context, job *service.BatchImageJob, _ *service.Account, _ service.BatchImageInput) (*service.BatchProviderJob, error) {
	p.posts++
	return &service.BatchProviderJob{ProviderJobName: "fixture/" + job.BatchID, RawState: "queued"}, nil
}
func (p *agentImageFixture) Get(context.Context, *service.BatchImageJob, *service.Account) (*service.BatchProviderStatus, error) {
	return &service.BatchProviderStatus{InternalState: service.BatchProviderStateSucceeded, RawState: "succeeded", Done: true}, nil
}
func (p *agentImageFixture) OpenResult(context.Context, *service.BatchImageJob, *service.Account) (io.ReadCloser, string, error) {
	return io.NopCloser(strings.NewReader(p.line)), "application/jsonl", nil
}

type agentVideoFixture struct {
	service.HTTPUpstream
	posts map[string]int
	file  string
}

func (v *agentVideoFixture) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	muse := req.URL.Hostname() == "muse.example"
	kind := "h3"
	if muse {
		kind = "muse"
	}
	const fileName = "0123456789abcdef0123456789abcdef.mp4"
	ctype := "application/json"
	var body string
	switch {
	case req.Method == "GET" && req.URL.Path == "/api/v1/public/models":
		body = `{"models":[{"public_model":"minimax/h3","price":{"mode":"meter","currency":"CNY","per_video_second":"0.09","meter_prices":[{"meter":"video_seconds","unit":"second","price_per_unit":"0.09"}]}}]}`
	case req.Method == "POST" && req.URL.Path == "/v1/videos":
		v.posts[kind]++
		if muse {
			museID := fmt.Sprintf("task_%020x", v.posts[kind])
			body = `{"id":"` + museID + `","status":"queued"}`
		} else {
			vidID := "video_fixture"
			if v.posts[kind] > 1 {
				vidID = fmt.Sprintf("video_fixture_%d", v.posts[kind])
			}
			body = `{"id":"` + vidID + `","status":"queued"}`
		}
	case req.Method == "GET" && strings.HasPrefix(req.URL.Path, "/v1/videos/video_fixture") && !strings.HasSuffix(req.URL.Path, "/content"):
		vidID := strings.TrimPrefix(req.URL.Path, "/v1/videos/")
		body = `{"id":"` + vidID + `","status":"completed","usage":{"duration_seconds":5}}`
	case req.Method == "GET" && strings.HasPrefix(req.URL.Path, "/v1/videos/task_"):
		museID := strings.TrimPrefix(req.URL.Path, "/v1/videos/")
		body = `{"id":"` + museID + `","status":"completed","result":{"filename":"` + fileName + `","bytes":36}}`
	case req.Method == "GET" && ((strings.HasPrefix(req.URL.Path, "/v1/videos/video_fixture") && strings.HasSuffix(req.URL.Path, "/content")) || req.URL.Path == "/v1/media/"+fileName):
		body = v.file
		ctype = "video/mp4"
	default:
		return nil, fmt.Errorf("unexpected fixture request: %s %s", req.Method, req.URL.Path)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {ctype}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
}

func TestStudioAgentHTTPPanelToAssetsAndRecordedCharges(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.JWT.Secret = uuid.NewString()
	cfg.JWT.ExpireHour = 1
	cfg.BatchImage.Enabled = true
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.MaxBodySize = 8 << 20
	cfg.Server.MaxRequestBodySize = 8 << 20
	user := mustCreateUser(t, client, &service.User{Balance: 20})
	require.Equal(t, service.RoleUser, user.Role)
	userRepo := NewUserRepository(client, integrationDB)
	groups := NewGroupRepository(client, integrationDB)
	accounts := NewAccountRepository(client, integrationDB, nil)
	store := NewAPIKeyRepository(client, integrationDB)
	keys := service.NewAPIKeyService(store, userRepo, groups, NewUserSubscriptionRepository(client), nil, nil, cfg)
	ledger := NewUsageBillingRepository(client, integrationDB)
	usage := NewUsageLogRepository(client, integrationDB)
	testSQL := func(q string, args ...any) {
		t.Helper()
		_, e := integrationDB.ExecContext(ctx, q, args...)
		require.NoError(t, e)
	}
	const imageID = "gpt-image-2.6-flare"
	const gemID = "gemini-3-pro-image-preview"
	accountOf := map[int64]int64{}
	group := func(platform, model, host string) int64 {
		// Production's standard public image/Muse/H3 channels do not require a
		// private allowlist grant. The independent rotation test covers private groups.
		g := mustCreateGroup(t, client, &service.Group{Name: "agent-http-" + uuid.NewString(), Platform: platform, IsExclusive: false, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{model}}})
		creds := map[string]any{"api_key": "unroutable-test-fixture", "base_url": host, "model_mapping": map[string]any{model: model}}
		a := mustCreateAccount(t, client, &service.Account{Name: "agent-http-" + uuid.NewString(), Platform: platform, Type: service.AccountTypeAPIKey, Credentials: creds, Concurrency: 5})
		mustBindAccountToGroup(t, client, a.ID, g.ID, 1)
		accountOf[g.ID] = a.ID
		testSQL(`UPDATE groups SET allow_image_generation=true,allow_batch_image_generation=true,image_price_1k=0.2,batch_image_discount_multiplier=1,batch_image_hold_multiplier=1,video_price_720p=0.15 WHERE id=$1`, g.ID)
		return g.ID
	}
	img := group(service.PlatformOpenAI, imageID, "https://openai.example/v1")
	gem := group(service.PlatformGemini, gemID, "https://gemini.example")
	muse := group(service.PlatformOpenAI, service.MuseVideoModel, "https://muse.example/v1")
	h3 := group(service.PlatformOpenAI, service.GoodPutH3Model, "https://api.goodputai.cn/v1")
	wan := mustCreateGroup(t, client, &service.Group{Name: "agent-http-" + uuid.NewString(), Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.GoodPutWanVideoModel}}}).ID
	mustBindAccountToGroup(t, client, accountOf[h3], wan, 1)
	testSQL(`UPDATE accounts SET credentials=jsonb_set(credentials,'{model_mapping}',$2::jsonb) WHERE id=$1`, accountOf[h3], `{"minimax/h3":"minimax/h3","minimax/h3-fast":"minimax/h3-fast","wan/wan3.0-video":"wan/wan3.0-video"}`)
	testSQL(`UPDATE groups SET allow_image_generation=true,video_model_prices=$2::jsonb WHERE id=$1`, wan, `{"wan/wan3.0-video":{"480p":0.33,"720p":0.67,"1080p":1.33}}`)
	kling := group(service.PlatformOpenAI, service.KlingVideoModel, testWorkBuddyRelayOrigin)
	testSQL(`UPDATE accounts SET credentials=jsonb_set(credentials,'{model_mapping}',$2::jsonb) WHERE id=$1`, accountOf[kling], `{"kling-video-v3":"cn:kling-video-v3"}`)
	testSQL(`UPDATE groups SET model_pricing=$2::jsonb WHERE id=$1`, kling, `[{"platform":"openai","models":["kling-video-v3"],"billing_mode":"video","currency":"USD","per_request_price":0.36,"intervals":[]}]`)
	var privateGrants int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM user_allowed_groups WHERE user_id=$1`, user.ID).Scan(&privateGrants))
	require.Zero(t, privateGrants)
	cfg.Gateway.VideoStudioMuseGroupID = muse
	cfg.Gateway.VideoStudioH3GroupID = h3
	cfg.Gateway.GoodPutVideoPublicGroupID = h3
	cfg.Gateway.GoodPutVideoWanEnabled, cfg.Gateway.GoodPutVideoWanGroupID = true, wan
	cfg.Gateway.WorkBuddyVideoKlingEnabled, cfg.Gateway.VideoStudioKlingGroupID = true, kling
	cfg.Gateway.WorkBuddyVideoBaseURL = testWorkBuddyRelayOrigin
	gp := service.NewBillingService(cfg, nil)
	mp := service.NewModelPricingResolver(nil, gp)
	realPrice := &service.BatchImageModelPricingResolver{Resolver: mp}
	batch := NewBatchImageRepository(integrationDB, nil)
	q := NewBatchImageQueue(integrationRedis, cfg)
	var pixel bytes.Buffer
	require.NoError(t, png.Encode(&pixel, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	line := `{"key":"shot-01","response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + base64.StdEncoding.EncodeToString(pixel.Bytes()) + `"}}]}}]}}` + "\n"
	open := &agentImageFixture{name: service.BatchImageProviderOpenAI, line: line}
	google := &agentImageFixture{name: service.BatchImageProviderGeminiAPI, line: line}
	registry := service.NewBatchImageProviderRegistry(open, google)
	bs := service.NewBatchImagePublicService(batch, accounts, groups, nil, q, realPrice, ledger, nil, cfg)
	bs.ProviderRegistry = registry
	resolver := &service.BatchImageAccountRepositoryResolver{Repo: accounts}
	dl := &service.BatchImageDownloadService{Repo: batch, ProviderRegistry: registry, AccountResolver: resolver, Config: cfg}
	proc := &service.BatchImageProviderProcessor{Repo: batch, ProviderRegistry: registry, AccountResolver: resolver, BillingRepo: ledger}
	settlement := &service.BatchImageSettlementService{Repo: batch, BillingRepo: ledger, Pricing: realPrice, UsageLogRepo: usage, Config: cfg}
	video := &agentVideoFixture{posts: map[string]int{}, file: "\x00\x00\x00\x18ftypisom" + strings.Repeat("x", 24)}
	con := service.NewConcurrencyService(NewConcurrencyCache(integrationRedis, 1, 10))
	bc := service.NewBillingCacheService(nil, userRepo, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(bc.Stop)
	gw := service.NewOpenAIGatewayService(accounts, usage, ledger, userRepo, nil, nil, NewGatewayCache(integrationRedis), cfg, nil, con, gp, nil, bc, video, service.NewDeferredService(accounts, nil, 0), nil, nil, mp, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	h := &handler.Handlers{APIKey: handler.NewAPIKeyHandler(keys), BatchImage: handler.NewBatchImageHandler(bs, dl, nil), OpenAIGateway: handler.NewOpenAIGatewayHandler(gw, con, bc, keys, nil, nil, nil, nil, cfg)}
	auth := service.NewAuthService(client, userRepo, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	jwt, e := auth.GenerateToken(ctx, user)
	require.NoError(t, e)
	r := gin.New()
	routes.RegisterUserRoutes(r.Group("/api/v1"), h, middleware.NewJWTAuthMiddleware(auth, service.NewUserService(userRepo, nil, nil, nil), nil, nil), func(c *gin.Context) { c.Next() }, nil, nil, keys, nil, cfg)
	policy := service.NewSettingService(NewSettingRepository(client), cfg)
	routes.RegisterGatewayRoutes(r, h, func(c *gin.Context) { c.AbortWithStatus(401) }, keys, nil, nil, policy, nil, cfg)
	setPaused := func(t *testing.T, kind service.MediaStudioKind, model string, paused bool) {
		t.Helper()
		prior, e := policy.MediaStudioPolicy(ctx)
		require.NoError(t, e)
		_, e = policy.UpdateMediaStudioPolicy(ctx, service.MediaStudioPolicyChange{ExpectedRevision: prior.Revision, Kind: kind, Model: model, Policy: service.MediaStudioModelPolicy{Disabled: paused, OfficialPrices: map[string]service.MediaStudioOfficialPrice{}}})
		require.NoError(t, e)
	}
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	forTest := func(t *testing.T) func(string, string, string, any, int, ...int64) []byte {
		return func(method, path, token string, payload any, status int, panelKey ...int64) []byte {
			t.Helper()
			var b []byte
			if payload != nil {
				var err error
				b, err = json.Marshal(payload)
				require.NoError(t, err)
			}
			req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			if len(panelKey) == 1 {
				req.Header.Set("X-API-Key-ID", strconv.FormatInt(panelKey[0], 10))
			}
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			if method == "POST" && strings.HasPrefix(path, "/v1/media/image/") {
				req.Header.Set("Idempotency-Key", "one-fixture-request")
			}
			res, err := srv.Client().Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			out, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			require.Equalf(t, status, res.StatusCode, "%s %s: %s", method, path, gjson.GetBytes(out, "message").String()+gjson.GetBytes(out, "error.message").String())
			return out
		}
	}
	request := forTest(t)
	type issued struct {
		token string
		id    int64
	}
	issue := func(kind string, ids ...int64) issued {
		t.Helper()
		base := "/api/v1/studio-agent/" + kind
		request("GET", base+"/settings", "", nil, 401)
		settings := request("GET", base+"/settings", jwt, nil, 200)
		for _, id := range ids {
			require.True(t, gjson.GetBytes(settings, fmt.Sprintf(`data.channels.#(id==%d)`, id)).Exists())
		}
		response := request("POST", base+"/keys", jwt, map[string]any{"group_ids": ids}, 200)
		v := issued{gjson.GetBytes(response, "data.token").String(), gjson.GetBytes(response, "data.id").Int()}
		require.True(t, strings.HasPrefix(v.token, "stm1."+kind+"."))
		require.False(t, bytes.Contains(request("GET", base+"/settings", jwt, nil, 200), []byte(v.token)))
		dirs := request("GET", "/v1/media/"+kind+"/channels", v.token, nil, 200)
		require.Len(t, gjson.GetBytes(dirs, "data").Array(), len(ids))
		return v
	}
	ip := issue("image", img, gem)
	vp := issue("video", muse, h3, wan, kling)
	var imageJob, videoJob string
	base := func(kind string, id int64) string { return fmt.Sprintf("/v1/media/%s/channels/%d", kind, id) }
	t.Run("public video quotes on the panel and self-issued key", func(t *testing.T) {
		read := forTest(t)
		panel := read("GET", "/api/v1/video-studio/models", jwt, nil, 200)
		for _, m := range []struct {
			id      string
			group   int64
			amounts map[string]float64
		}{
			{service.GoodPutWanVideoModel, wan, map[string]float64{"size_quotes.832x480.5": 1.65, "size_quotes.1280x720.5": 3.35, "size_quotes.1920x1080.5": 6.65}},
			{service.KlingVideoModel, kling, map[string]float64{"quotes.5": 1.80}},
		} {
			channel := read("GET", base("video", m.group)+"/models", vp.token, nil, 200)
			require.Len(t, gjson.GetBytes(channel, "data.items").Array(), 1)
			for _, body := range [][]byte{panel, channel} {
				model := gjson.GetBytes(body, `data.items.#(id=="`+m.id+`")`)
				require.NotEmpty(t, model.Get("quote_id").String(), m.id)
				for path, amount := range m.amounts {
					require.InDelta(t, amount, model.Get(path).Float(), 0.000001, "%s %s", m.id, path)
				}
			}
		}
	})
	request("GET", "/v1/media/image/channels", vp.token, nil, 401)
	request("GET", base("video", img)+"/usage", vp.token, nil, 401)
	for _, s := range []struct {
		group    int64
		model    string
		provider *agentImageFixture
	}{{img, imageID, open}, {gem, gemID, google}} {
		t.Run(s.model, func(t *testing.T) {
			request := forTest(t)
			p := base("image", s.group)
			cat := request("GET", p+"/models", ip.token, nil, 200)
			require.True(t, gjson.GetBytes(cat, `data.#(id=="`+s.model+`")`).Exists(), "catalog: %s", cat)
			require.Empty(t, gjson.GetBytes(request("GET", p+"/usage", ip.token, nil, 200), "data.items").Array())
			body := map[string]any{"model": s.model, "provider": s.provider.name, "image_size": "1K", "aspect_ratio": "1:1", "items": []any{map[string]any{"custom_id": "shot-01", "prompt": "offline cube", "output_count": 1}}}
			if s.group == img {
				body["model"] = "gpt-image-2.6-sunburst"
				request("POST", p+"/jobs", ip.token, body, 404)
				require.Zero(t, s.provider.posts)
				body["model"] = s.model
				setPaused(t, service.MediaStudioImage, s.model, true)
				require.False(t, gjson.GetBytes(request("GET", p+"/models", ip.token, nil, 200), `data.#(id=="`+s.model+`")`).Exists())
				request("POST", p+"/jobs", ip.token, body, 403)
				require.Zero(t, s.provider.posts)
				setPaused(t, service.MediaStudioImage, s.model, false)
			}
			row := request("POST", p+"/jobs", ip.token, body, 200)
			id := gjson.GetBytes(row, "id").String()
			require.NotEmpty(t, id)
			if s.group == img {
				imageJob = id
			}
			require.Equal(t, id, gjson.GetBytes(request("POST", p+"/jobs", ip.token, body, 200), "id").String())
			require.Equal(t, 1, s.provider.posts)
			_, err := proc.Process(ctx, id)
			require.NoError(t, err)
			_, err = settlement.Settle(ctx, id)
			require.NoError(t, err)
			_, err = settlement.Settle(ctx, id)
			require.NoError(t, err)
			require.Equal(t, "completed", gjson.GetBytes(request("GET", p+"/jobs/"+id, ip.token, nil, 200), "status").String())
			require.Equal(t, pixel.Bytes(), request("GET", p+"/jobs/"+id+"/items/shot-01/content", ip.token, nil, 200))
			require.Contains(t, string(request("GET", p+"/jobs", ip.token, nil, 200)), id)
			require.Contains(t, string(request("GET", p+"/jobs/"+id+"/items", ip.token, nil, 200)), "shot-01")
			require.Equal(t, 1, s.provider.posts)
			charges := request("GET", p+"/usage", ip.token, nil, 200)
			require.Len(t, gjson.GetBytes(charges, "data.items").Array(), 1)
			require.Equal(t, s.model, gjson.GetBytes(charges, "data.items.0.model").String())
			require.EqualValues(t, 1, gjson.GetBytes(charges, "data.items.0.requests").Int())
			require.Equal(t, .2, gjson.GetBytes(charges, "data.items.0.charged_amount").Float())
			require.False(t, gjson.GetBytes(charges, "balance").Exists())
			// The same job and price must reappear in the owner's web history,
			// without offering its ledger identity as a new panel submission route.
			panelKeys := request("GET", "/api/v1/image-studio/keys", jwt, nil, 200)
			entry := gjson.GetBytes(panelKeys, fmt.Sprintf("data.items.#(group_id==%d)", s.group))
			require.True(t, entry.Get("has_history").Bool())
			keyID := entry.Get("id").Int()
			web := "/api/v1/image-studio/batches"
			require.Contains(t, string(request("GET", web, jwt, nil, 200, keyID)), id)
			detail := request("GET", web+"/"+id, jwt, nil, 200, keyID)
			require.Equal(t, .2, gjson.GetBytes(detail, "actual_cost").Float())
			require.Equal(t, pixel.Bytes(), request("GET", web+"/"+id+"/items/shot-01/content", jwt, nil, 200, keyID))
			require.False(t, entry.Get("can_generate").Bool())
		})
	}
	t.Run("blocked H3 text combination never reserves or dispatches", func(t *testing.T) {
		type walletState struct {
			balance, frozen                   float64
			orders, goodput, workbuddy, usage int
		}
		snapshot := func() (state walletState) {
			t.Helper()
			err := integrationDB.QueryRowContext(ctx, `SELECT u.balance, u.frozen_balance,
			 (SELECT count(*) FROM video_studio_jobs WHERE user_id=u.id),
			 (SELECT count(*) FROM goodput_video_jobs WHERE user_id=u.id),
			 (SELECT count(*) FROM workbuddy_video_jobs WHERE user_id=u.id),
			 (SELECT count(*) FROM usage_logs WHERE user_id=u.id) FROM users u WHERE u.id=$1`, user.ID).
				Scan(&state.balance, &state.frozen, &state.orders, &state.goodput, &state.workbuddy, &state.usage)
			require.NoError(t, err)
			return state
		}
		before, posts := snapshot(), video.posts["h3"]
		request := forTest(t)
		for _, route := range []struct{ path, token string }{{"/api/v1/video-studio", jwt}, {base("video", h3), vp.token}} {
			models := request("GET", route.path+"/models", route.token, nil, 200)
			quote := gjson.GetBytes(models, `data.items.#(id=="minimax/h3").quote_id`).String()
			require.NotEmpty(t, quote)
			response := request("POST", route.path+"/jobs", route.token, map[string]any{
				"request_id": uuid.NewString(), "model": service.GoodPutH3Model, "quote_id": quote,
				"prompt": "offline cube", "seconds": 4, "size": "1344x768",
			}, 400)
			require.Contains(t, gjson.GetBytes(response, "message").String(), "4 秒")
			require.Equal(t, posts, video.posts["h3"])
			require.Equal(t, before, snapshot())
		}
	})
	for _, s := range []struct {
		group, other    int64
		model, provider string
	}{{h3, muse, service.GoodPutH3Model, "h3"}, {muse, h3, service.MuseVideoModel, "muse"}} {
		t.Run(s.model, func(t *testing.T) {
			request := forTest(t)
			p := base("video", s.group)
			cat := request("GET", p+"/models", vp.token, nil, 200)
			m := gjson.GetBytes(cat, `data.items.#(id=="`+s.model+`")`)
			require.True(t, m.Exists(), "catalog: %s", cat)
			quote := m.Get("quote_id").String()
			require.NotEmpty(t, quote)
			id := uuid.NewString()
			if s.group == h3 {
				videoJob = id
			}
			body := map[string]any{"request_id": id, "model": s.model, "quote_id": quote, "prompt": "offline cube"}
			secs := int(m.Get("default_seconds").Int())
			if s.group == h3 {
				secs = 5
				body["seconds"] = 5
				body["size"] = "1344x768"
				setPaused(t, service.MediaStudioVideo, s.model, true)
				require.False(t, gjson.GetBytes(request("GET", p+"/models", vp.token, nil, 200), `data.items.#(id=="`+s.model+`")`).Exists())
				request("POST", p+"/jobs", vp.token, body, 403)
				setPaused(t, service.MediaStudioVideo, s.model, false)
			}
			price := m.Get("quotes." + strconv.Itoa(secs)).Float()
			require.Positive(t, price)
			out := request("POST", p+"/jobs", vp.token, body, 202)
			require.Equal(t, id, gjson.GetBytes(out, "data.id").String())
			if s.group == h3 {
				// H3 must settle even if the caller never polls the task or reads its file.
				require.Eventually(t, func() bool {
					var n int
					err := integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM usage_logs WHERE user_id=$1 AND group_id=$2 AND model=$3`, user.ID, h3, s.model).Scan(&n)
					return err == nil && n == 1
				}, 15*time.Second, 200*time.Millisecond)
			}
			request("POST", p+"/jobs", vp.token, body, 200)
			request("GET", p+"/jobs", vp.token, nil, 200)
			request("GET", base("video", s.other)+"/jobs/"+id, vp.token, nil, 404)
			request("GET", p+"/jobs/"+id, vp.token, nil, 200)
			require.Equal(t, video.file, string(request("GET", p+"/jobs/"+id+"/content", vp.token, nil, 200)))
			require.Equal(t, 1, video.posts[s.provider])
			charges := request("GET", p+"/usage", vp.token, nil, 200)
			require.EqualValues(t, 1, gjson.GetBytes(charges, "data.items.0.requests").Int())
			require.Equal(t, price, gjson.GetBytes(charges, "data.items.0.charged_amount").Float())
			require.Equal(t, s.model, gjson.GetBytes(charges, "data.items.0.model").String())
			require.Len(t, gjson.GetBytes(charges, "data.items").Array(), 1)
			records := request("GET", p+"/jobs", vp.token, nil, 200)
			require.Equal(t, price, gjson.GetBytes(records, "data.items.0.charged_amount").Float())
			web := "/api/v1/video-studio/jobs"
			fromList := gjson.GetBytes(request("GET", web, jwt, nil, 200), `data.items.#(id=="`+id+`")`)
			require.True(t, fromList.Exists())
			require.Equal(t, price, fromList.Get("charged_amount").Float())
			detail := gjson.GetBytes(request("GET", web+"/"+id, jwt, nil, 200), "data")
			require.Equal(t, price, detail.Get("charged_amount").Float())
			require.Equal(t, gjson.GetBytes(charges, "data.items.0.currency").String(), detail.Get("charged_currency").String())
			require.Equal(t, video.file, string(request("GET", web+"/"+id+"/content", jwt, nil, 200)))
			canvasJobs, err := NewCreativeCanvasRepository(integrationDB).ReadJobs(ctx, user.ID, []string{id})
			require.NoError(t, err)
			require.Len(t, canvasJobs, 1)
			require.NotNil(t, canvasJobs[0].ChargedAmount)
			require.Equal(t, price, *canvasJobs[0].ChargedAmount)
		})
	}
	t.Run("posted charges are channel-, owner-, currency- and time-scoped", func(t *testing.T) {
		request := forTest(t)
		k, e := keys.ResolveStudioAgentBinding(ctx, "image", ip.token, img)
		require.NoError(t, e)
		second, e := keys.ResolveStudioAgentBinding(ctx, "image", ip.token, gem)
		require.NoError(t, e)
		var currency string
		var account int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT currency,account_id FROM usage_logs WHERE api_key_id=$1`, k.ID).Scan(&currency, &account))
		anotherCurrency := "CNY"
		if currency == anotherCurrency {
			anotherCurrency = "USD"
		}
		other := mustCreateUser(t, client, &service.User{})
		now := time.Now()
		logCharge := func(owner, key int64, group *int64, unit string, when time.Time, cost float64) {
			t.Helper()
			_, e := client.UsageLog.Create().SetUserID(owner).SetAPIKeyID(key).SetAccountID(account).SetNillableGroupID(group).
				SetRequestID(uuid.NewString()).SetModel(imageID).SetCurrency(unit).SetActualCost(cost).SetCreatedAt(when).Save(ctx)
			require.NoError(t, e)
		}
		logCharge(user.ID, k.ID, nil, anotherCurrency, now, .3)
		logCharge(user.ID, k.ID, &img, currency, now.Add(-31*24*time.Hour), 50)
		logCharge(other.ID, k.ID, &img, currency, now, 51)
		logCharge(user.ID, second.ID, &gem, currency, now, 52)
		logCharge(user.ID, k.ID, &gem, currency, now, 53)
		body := request("GET", base("image", img)+"/usage", ip.token, nil, 200)
		items := gjson.GetBytes(body, "data.items")
		require.Len(t, items.Array(), 2)
		for unit, want := range map[string]float64{currency: .2, anotherCurrency: .3} {
			sum := items.Get(`#(currency=="` + unit + `")`)
			require.EqualValues(t, 1, sum.Get("requests").Int())
			require.Equal(t, want, sum.Get("charged_amount").Float())
		}
	})
	t.Run("settled files stay readable with no wallet balance", func(t *testing.T) {
		request := forTest(t)
		testSQL(`UPDATE users SET balance=0 WHERE id=$1`, user.ID)
		require.Equal(t, pixel.Bytes(), request("GET", base("image", img)+"/jobs/"+imageJob+"/items/shot-01/content", ip.token, nil, 200))
		require.Equal(t, video.file, string(request("GET", base("video", h3)+"/jobs/"+videoJob+"/content", vp.token, nil, 200)))
		require.Equal(t, 1, open.posts)
		require.Equal(t, 1, video.posts["h3"])
	})
	t.Run("regular API keys work directly on /v1/media/image and /v1/media/video without channel id", func(t *testing.T) {
		request := forTest(t)
		testSQL(`UPDATE users SET balance=20 WHERE id=$1`, user.ID)
		mkKey := func(groupID int64) string {
			t.Helper()
			raw := "sk-plain-" + strings.ReplaceAll(uuid.NewString(), "-", "")
			gid := groupID
			k := &service.APIKey{UserID: user.ID, GroupID: &gid, Key: raw, Name: "plain-" + strconv.FormatInt(groupID, 10), Status: service.StatusActive}
			require.NoError(t, store.Create(ctx, k))
			return raw
		}
		plainImgKey := mkKey(img)
		plainH3Key := mkKey(h3)
		plainMuseKey := mkKey(muse)
		plainWanKey := mkKey(wan)

		// Wrong media kind is rejected (image-only key on video, video-only key on image).
		request("GET", "/v1/media/video/models", plainImgKey, nil, 401)
		request("GET", "/v1/media/image/models", plainWanKey, nil, 401)

		// /channels returns the key's single bound group for compatibility.
		imgCh := request("GET", "/v1/media/image/channels", plainImgKey, nil, 200)
		require.Len(t, gjson.GetBytes(imgCh, "data").Array(), 1)
		require.EqualValues(t, img, gjson.GetBytes(imgCh, "data.0.id").Int())

		// Direct image submit + settle + usage.
		cat := request("GET", "/v1/media/image/models", plainImgKey, nil, 200)
		require.True(t, gjson.GetBytes(cat, `data.#(id=="`+imageID+`")`).Exists())
		imgRow := request("POST", "/v1/media/image/jobs", plainImgKey, map[string]any{
			"model": imageID, "provider": open.name, "image_size": "1K", "aspect_ratio": "1:1",
			"items": []any{map[string]any{"custom_id": "shot-01", "prompt": "plain key cube", "output_count": 1}},
		}, 200)
		plainImgJobID := gjson.GetBytes(imgRow, "id").String()
		require.NotEmpty(t, plainImgJobID)
		_, err := proc.Process(ctx, plainImgJobID)
		require.NoError(t, err)
		_, err = settlement.Settle(ctx, plainImgJobID)
		require.NoError(t, err)
		require.Equal(t, pixel.Bytes(), request("GET", "/v1/media/image/jobs/"+plainImgJobID+"/items/shot-01/content", plainImgKey, nil, 200))
		imgUsage := request("GET", "/v1/media/image/usage", plainImgKey, nil, 200)
		require.Len(t, gjson.GetBytes(imgUsage, "data.items").Array(), 1)
		require.Equal(t, .2, gjson.GetBytes(imgUsage, "data.items.0.charged_amount").Float())

		// Direct video submit (Muse public group + H3) + status + content + usage.
		for _, vc := range []struct {
			key, model string
			seconds    int
			size       string
		}{
			{plainH3Key, service.GoodPutH3Model, 5, "1344x768"},
			{plainMuseKey, service.MuseVideoModel, 0, ""},
		} {
			vcat := request("GET", "/v1/media/video/models", vc.key, nil, 200)
			vm := gjson.GetBytes(vcat, `data.items.#(id=="`+vc.model+`")`)
			require.True(t, vm.Exists(), "video catalog: %s", vcat)
			vbody := map[string]any{
				"request_id": uuid.NewString(), "model": vc.model,
				"quote_id": vm.Get("quote_id").String(), "prompt": "plain video cube",
			}
			if vc.seconds > 0 {
				vbody["seconds"] = vc.seconds
			}
			if vc.size != "" {
				vbody["size"] = vc.size
			}
			vout := request("POST", "/v1/media/video/jobs", vc.key, vbody, 202)
			vid := gjson.GetBytes(vout, "data.id").String()
			require.NotEmpty(t, vid)
			request("GET", "/v1/media/video/jobs/"+vid, vc.key, nil, 200)
			if vc.model == service.GoodPutH3Model {
				require.Eventually(t, func() bool {
					vusage := request("GET", "/v1/media/video/usage", vc.key, nil, 200)
					return len(gjson.GetBytes(vusage, "data.items").Array()) == 1
				}, 15*time.Second, 200*time.Millisecond)
			}
			require.Equal(t, video.file, string(request("GET", "/v1/media/video/jobs/"+vid+"/content", vc.key, nil, 200)))
			vlist := request("GET", "/v1/media/video/jobs?status=current", vc.key, nil, 200)
			require.True(t, gjson.GetBytes(vlist, `data.items.#(id=="`+vid+`")`).Exists())
			require.Greater(t, gjson.GetBytes(vlist, `data.items.#(id=="`+vid+`").charged_amount`).Float(), 0.0)
			vusage := request("GET", "/v1/media/video/usage", vc.key, nil, 200)
			require.Len(t, gjson.GetBytes(vusage, "data.items").Array(), 1)
			require.Equal(t, vc.model, gjson.GetBytes(vusage, "data.items.0.model").String())
		}
	})
	request("DELETE", fmt.Sprintf("/api/v1/studio-agent/image/keys/%d", ip.id), jwt, nil, 200)
	request("GET", "/v1/media/image/channels", ip.token, nil, 401)
	request("GET", "/v1/media/video/channels", vp.token, nil, 200)
}
