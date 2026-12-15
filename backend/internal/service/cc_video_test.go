package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

func ccTestAccount() *Account {
	return &Account{ID: 17, GroupIDs: []int64{23}, Concurrency: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "dummy"}, Extra: map[string]any{"openai_cc_video_supported": true}}
}
func ccTestCard(model string) (*APIKey, []VideoStudioCatalogueAccount) {
	prices := []float64{.14, .19, 2.8, .19, .23, 4.5, .29, 7.4}
	if model == CCVideoPortraitModel {
		prices = []float64{.25, 2.8, .31, 4.5}
	}
	card := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY}
	for i, s := range ccSKUs[model] {
		card.Intervals = append(card.Intervals, PricingInterval{TierLabel: s.Tier, PerRequestPrice: &prices[i]})
	}
	g := &Group{ID: 23, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{model}}, ModelPricing: []ChannelModelPricing{card}}
	return &APIKey{UserID: 1, ID: 9, GroupID: &g.ID, Group: g}, []VideoStudioCatalogueAccount{{Account: *ccTestAccount(), HasAPIKey: true}}
}
func TestCCVideoAdditionalSKUAdmission(t *testing.T) {
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel} {
		k, accounts := ccTestCard(model)
		a := &accounts[0].Account
		const sku = "cc-sd2.5-t-480"
		a.Credentials["model_mapping"] = map[string]any{sku: sku}
		require.True(t, a.IsModelSupported(model))
		require.True(t, bundleInventoryAccountSupports(a, BundleEndpoint{Scope: "videos"}, model))
		_, ok := ResolveCCVideoPlan(k.Group, model, "832x480", 30, false, 1, accounts)
		require.False(t, ok, "live-only SKU must not participate in static quotes")
	}
}

func TestCCVideoBreakpoints(t *testing.T) {
	for _, tc := range []struct {
		model, size    string
		video          bool
		cut            int
		perSec, perReq string
	}{
		{CCVideoModel, "832x480", true, 14, "cc-sd2.5-480", "cc-sd2.5-t2-480"},
		{CCVideoModel, "480x832", false, 20, "cc-sd2.5-nv-480", "cc-sd2.5-t2-480"},
		{CCVideoModel, "1280x720", true, 19, "cc-sd2.5-720", "cc-sd2.5-t-720"},
		{CCVideoModel, "720x720", false, 23, "cc-sd2.5-nv-720", "cc-sd2.5-t-720"},
		{CCVideoModel, "1440x1080", false, 25, "cc-sd2.5-1080", "cc-sd2.5-t-1080"},
		{CCVideoModel, "2520x1080", true, 25, "cc-sd2.5-1080", "cc-sd2.5-t-1080"},
		{CCVideoPortraitModel, "480x480", false, 11, "sd-2.5-d2", "cc-sd2.5-t2-480"},
		{CCVideoPortraitModel, "960x720", false, 14, "sd-2.5-d3", "cc-sd2.5-t-720"},
	} {
		t.Run(tc.perSec+tc.size, func(t *testing.T) {
			k, a := ccTestCard(tc.model)
			for _, seconds := range []int{4, 5, 15, 16, 25, 26, 30, 31, tc.cut, tc.cut + 1} {
				p, ok := ResolveCCVideoPlan(k.Group, tc.model, tc.size, seconds, tc.video, 1.1, a)
				_, err := ParseCCVideoRequest("application/json", []byte(fmt.Sprintf(`{"model":%q,"size":%q,"seconds":%d,"prompt":"waves"}`, tc.model, tc.size, seconds)))
				if seconds < 5 || seconds > 30 {
					require.False(t, ok)
					require.Error(t, err)
					continue
				}
				require.NoError(t, err)
				require.True(t, ok)
				require.Equal(t, seconds, normalizeVideoBillingDurationForModel(tc.model, seconds))
				require.Equal(t, seconds, p.Seconds)
				require.Equal(t, "CNY", p.Currency)
				if seconds <= tc.cut {
					require.Equal(t, tc.perSec, p.UpstreamModel)
					require.Equal(t, "second", p.BillingUnit)
					require.Equal(t, seconds, p.BillingQuantity)
				} else {
					require.Equal(t, tc.perReq, p.UpstreamModel)
					require.Equal(t, "request", p.BillingUnit)
					require.Equal(t, 1, p.BillingQuantity)
				}
				require.InDelta(t, p.UnitPrice*float64(p.BillingQuantity)*1.1, p.FinalAmount, 1e-8)
			}
		})
	}
}
func TestCCVideoCatalogueAndIsolation(t *testing.T) {
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel} {
		k, a := ccTestCard(model)
		m := ccPriceTable(k.Group, model, 1, a).catalogue(k)
		require.Regexp(t, "^[0-9a-f]{64}$", m.QuoteID)
		require.NotEqual(t, m.QuoteID, m.ReferenceVideoQuoteID)
		require.Equal(t, "auto_optimal", m.BillingStrategy)
		require.Equal(t, "cc", m.Provider)
		require.Equal(t, 50, m.MaxReferences)
		require.True(t, m.SupportsCombinedFramesAndReferences)
		require.Equal(t, 30, m.MaxReferenceImages)
		require.Equal(t, 10, m.MaxReferenceAudios)
		require.Equal(t, 10, m.MaxReferenceVideos)
		require.Equal(t, 15000, m.MaxPromptChars)
		require.True(t, m.SupportsFrames)
		require.False(t, m.SupportsSeed)
		require.Equal(t, []string{"image", "audio", "video"}, m.ReferenceKinds)
		require.Len(t, m.Sizes, len(mediaStudioVideoOfficialTiers(model))*6)
		for _, size := range m.Sizes {
			for _, hasVideo := range []bool{true, false} {
				variant := m.ForReferenceVideo(hasVideo)
				require.Len(t, variant.SizeQuotes[size], 26)
				for sec := 5; sec <= 30; sec++ {
					p, ok := ResolveCCVideoPlan(k.Group, model, size, sec, hasVideo, 1, a)
					require.True(t, ok)
					require.Equal(t, p.Resolution, videoStudioOfficialTier(model, size))
					require.Equal(t, p.FinalAmount, variant.SizeQuotes[size][sec])
					if hasVideo && model == CCVideoPortraitModel {
						require.Equal(t, "request", p.BillingUnit)
					}
				}
			}
		}
		data, err := json.Marshal(m)
		require.NoError(t, err)
		require.NotContains(t, string(data), "cc-sd2.5")
		require.NotContains(t, string(data), "route_revision")
		for _, size := range []string{"3840x2160", "480p", "4K"} {
			_, ok := ResolveCCVideoPlan(k.Group, model, size, 5, false, 1, a)
			require.False(t, ok)
		}
	}
	k, a := ccTestCard(CCVideoModel)
	acc := &a[0].Account
	require.False(t, acc.IsModelSupported("gpt-5"))
	require.False(t, supportsOpenAIRequestModel(acc, "gpt-5", false))
	require.False(t, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo))
	require.True(t, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCCVideo))
	acc.Credentials["base_url"] = "https://hi.example.org"
	require.False(t, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCCVideo))
	acc.Credentials["base_url"] = CCVideoOrigin
	delete(acc.Extra, "openai_cc_video_supported")
	require.False(t, acc.supportsCCVideo())
	acc.Credentials["openai_capabilities"] = []any{"cc_video"}
	require.True(t, acc.supportsCCVideo())
	acc.Credentials["model_mapping"] = map[string]any{"cc-sd2.5-nv-480": "flash"}
	_, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 20, false, 1, a)
	require.False(t, ok)
	delete(acc.Credentials, "model_mapping")
	k.Group.ModelPricing[0].Intervals = k.Group.ModelPricing[0].Intervals[:1]
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, false, 1, a)
	require.True(t, ok)
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, true, 1, a)
	require.False(t, ok)
	k.Group.ModelPricing[0].Currency = "USD"
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, false, 1, a)
	require.False(t, ok)
}
func TestCCVideoQuoteBindsRouteAndPrice(t *testing.T) {
	k, a := ccTestCard(CCVideoModel)
	quote := func(rate float64) (CCVideoPlan, string) {
		p, id, ok := ResolveCCVideoQuote(k, CCVideoModel, "832x480", 20, false, rate, a)
		require.True(t, ok)
		return p, id
	}
	p, id := quote(1)
	require.Equal(t, "second", p.BillingUnit)
	require.Equal(t, 2.8, p.FinalAmount)
	_, next := quote(1.02)
	require.NotEqual(t, id, next)
	*k.Group.ModelPricing[0].Intervals[4].PerRequestPrice = .2
	_, next = quote(1)
	require.NotEqual(t, id, next)
	*k.Group.ModelPricing[0].Intervals[4].PerRequestPrice = .23
	a[0].ID++
	_, next = quote(1)
	require.NotEqual(t, id, next)
	a[0].ID--
	a[0].Credentials["model_mapping"] = map[string]any{"cc-sd2.5-t2-480": "cc-sd2.5-t2-480"}
	p2, next := quote(1)
	require.Equal(t, p.FinalAmount, p2.FinalAmount)
	require.Equal(t, "request", p2.BillingUnit)
	require.NotEqual(t, id, next)
}
func TestCCVideoReceiptValidation(t *testing.T) {
	for _, body := range []string{`{"status":"SUCCEEDED"}`, `{"status":"FAILED","object":"https://cdn.example.org/file"}`, `{"status":"RUNNING","task_id":"different"}`, `{"status":"UNKNOWN"}`, `not json`} {
		_, err := decodeCCReceipt(strings.NewReader(body), "job")
		require.ErrorIs(t, err, errCCUnconfirmed)
	}
}

func TestCCVideoRejectionDomains(t *testing.T) {
	for _, status := range []string{`400`, `false`, `"error"`, `"fAiLeD"`, `"INVALID_ARGUMENT"`} {
		body := fmt.Sprintf(`{"status":%s,"error":{"status":"INVALID_ARGUMENT","id":"trace-42","url":"https://docs.example","message":"bad size"}}`, status)
		r, ok := parseCCExplicitRejection(strings.NewReader(body), 400)
		require.True(t, ok, body)
		require.Equal(t, "bad size", r.Reason)
	}
	for _, field := range []string{"task_id", "taskId", "job_id", "jobId", "video_url", "object", "id", "url"} {
		for _, domain := range []string{"data", "result", "task", "job"} {
			body := fmt.Sprintf(`{"status":"FAILED: denied","error":{"message":"denied","%s":[{"%s":"video"}]}}`, domain, field)
			_, ok := parseCCExplicitRejection(strings.NewReader(body), 400)
			require.False(t, ok, body)
			_, err := decodeCCReceipt(strings.NewReader(body), "")
			require.ErrorIs(t, err, errCCUnconfirmed, body)
		}
	}
	for _, text := range []string{"Accepted", "Queued", "Processing", "IN_PROGRESS", "created", "SUCCESS", "check later", "已受理", "排队中", "处理中", "生成中"} {
		for _, pattern := range []string{`invalid: %s`, `{"error":"%s"}`, `{"error":{"message":"denied","code":"%s"}}`, `{"status":"FAILED","error":{"message":"%s"}}`, `{"message":"denied","detail":"%s"}`, `{"msg":"%s"}`, `{"status":"FAILED: %s"}`} {
			body := fmt.Sprintf(pattern, text)
			_, ok := parseCCExplicitRejection(strings.NewReader(body), 429)
			require.False(t, ok, body)
		}
	}
	for _, body := range []string{`please wait`, `something happened`, `{"taskId":"paid","taskId":null,"message":"denied"}`, `{"error":{"message":"denied","data":{"status":"pEnDiNg"}}}`, `{"error":"invalid"} garbage`, `{"error":"denied","extra":[[[[[[[[[0]]]]]]]]]}`} {
		_, ok := parseCCExplicitRejection(strings.NewReader(body), 400)
		require.False(t, ok, body)
	}
}

func TestCCVideoExplicitChannelRejection(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"当前分组 default 下对于模型 cc-sd2.5-nv-720 无可用渠道","type":"new_api_error","code":"model_not_found"}}`,
		`{"success":false,"error":{"code":"channel_not_found","message":"Unavailable"}}`,
		`{"code":"model_not_available"}`, `{"message":"模型不存在"}`, `{"detail":"模型未上架"}`,
		`{"error":"模型 cc-sd2.5-nv-720 尚未上架"}`,
		`未找到可用渠道`, `No available channel for requested model`,
	} {
		r, ok := parseCCExplicitRejection(strings.NewReader(body), 503)
		require.True(t, ok, body)
		require.Equal(t, "FAILED", r.Status)
		require.True(t, r.ChannelUnavailable)
		require.NotEmpty(t, r.Reason)
		_, ok = parseCCExplicitRejection(strings.NewReader(body), 502)
		require.False(t, ok)
	}
	for _, body := range []string{
		``, `not found`, `service unavailable`, `{"status":"FAILED"}`, `{"error":"upstream overloaded"}`,
		`<html>no available channel</html>`, `{"error":"no available channel","task_id":"native"}`,
		`{"error":"no available channel","task_id":null}`, `{"error":"no available channel","task_id":"x","task_id":null}`,
		`{"error":{"code":"model_not_found","message":"queued"}}`, `{"message":"无可用渠道","data":[{"job_id":"native"}]}`,
		`{"message":"模型不存在","meta":{"note":"\u0071ueued"}}`, `{"error":"模型不存在","success":true}`,
		`{"error":"模型不存在","error":"模型不存在"}`, `{"message":"无可用渠道"} trailing`, `queued: no available channel`,
		`{"error":"timeout","code":"model_not_found"}`, `{"error":"no available channel","result":{"status":"accepted"}}`,
		`{"prompt":"no available channel","message":"gateway failure"}`, `无可用渠道` + strings.Repeat(" ", ccReceiptLimit),
		`{"error":"无可用渠道","task-id":"native-123"}`, `{"error":"无可用渠道","is_accepted":true}`,
		`{"error":"无可用渠道","timeout":true}`, `{"message":"No available channel for status lookup; submission outcome unknown"}`,
		`{"error":"无可用渠道","extra":{"nested":"ok"}}`,
		`{"error":"无可用渠道","code":"SUBMISSION_OUTCOME_UNKNOWN"}`,
		`{"error":"无可用渠道","code":"RETRY_LATER"}`,
	} {
		_, ok := parseCCExplicitRejection(strings.NewReader(body), 503)
		require.False(t, ok, body[:min(len(body), 100)])
	}
}

func TestCCVideoTrackableReceipts(t *testing.T) {
	for status, want := range map[string]string{"pending": "PENDING", "running": "RUNNING", "QUEUED": "PENDING", "pRoCeSsInG": "RUNNING", "in_progress": "RUNNING", "accepted": "PENDING"} {
		r, err := decodeCCReceipt(strings.NewReader(fmt.Sprintf(`{"status":"%s","task_id":"native"}`, status)), "")
		require.NoError(t, err)
		require.Equal(t, want, r.Status)
		require.Equal(t, "native", r.ID)
	}
	for _, body := range []string{`{"status":"FAILED","video_url":"https://example.org/a"}`, `{"status":"failed: denied","data":{"status":"SUCCEEDED"}}`, `{"status":"FAILED","task_id":"native"}`, `{"status":"FAILED","id":"native","object":"video"}`, `{"status":"FAILED: processing"}`, `{"status":"FAILED","error":{"code":"queued"}}`} {
		_, err := decodeCCReceipt(strings.NewReader(body), "")
		require.ErrorIs(t, err, errCCUnconfirmed, body)
	}
	for _, body := range []string{
		`{"id":"other","object":"video","status":"FAILED"}`,
		`{"task_id":"native","id":"other","status":"RUNNING"}`,
		`{"id":"native","object":"https://cdn.example.org/file.mp4","status":"FAILED"}`,
		`{"id":"native","object":"video","video_url":"https://cdn.example.org/file.mp4","status":"FAILED"}`,
	} {
		_, err := decodeCCReceipt(strings.NewReader(body), "native")
		require.ErrorIs(t, err, errCCUnconfirmed, body)
	}
	for _, body := range []string{
		`{"status":"failed: denied","task_id":"native"}`,
		`{"id":"native","object":"video","status":"FAILED"}`,
		`{"id":"native","object":"video","status":"FAILED: upstream rejected","created_at":1797342225,"model":"cc-sd2.5-480"}`,
	} {
		r, err := decodeCCReceipt(strings.NewReader(body), "native")
		require.NoError(t, err, body)
		require.Equal(t, "FAILED", r.Status)
	}
}

func TestCCVideoDiagnosticRedaction(t *testing.T) {
	b := []byte(`{"error":{"message":"Service unavailable https://private.example/path Bearer fixture-123"},"message":"overloaded","msg":"prompt=private-input","detail":"upstream","code":"503","status":"error","data":{},"result":{},"id":1,"type":"test","state":"error","taskId":"secret","https://private.example":"prompt"}`)
	fields := ccDiagnosticFields(b, nil)
	enc := zapcore.NewMapObjectEncoder()
	for _, field := range fields {
		field.AddTo(enc)
	}
	require.EqualValues(t, len(b), enc.Fields["body_len"])
	require.Len(t, enc.Fields["top_keys"], 10)
	require.Contains(t, enc.Fields["diagnostic"], "Service unavailable")
	for _, secret := range []string{"private", "fixture-123", "Bearer", "https://", "secret"} {
		require.NotContains(t, fmt.Sprint(fields), secret)
	}
	for _, raw := range []string{`Bearer fixture-123`, `token=fixture-123`, `api_key: fixture-123`, `HTTPS://fixture-123`, `https:\/\/fixture-123`, `{"access_token":"fixture-123"}`} {
		require.NotContains(t, sanitizeCCDiagnostic(raw), "fixture-123")
	}
	require.Len(t, []rune(sanitizeCCDiagnostic(strings.Repeat("测", 300))), 200)
}

func TestCCVideoRequestEnvelopes(t *testing.T) {
	const media = `[{"type":"first_frame","url":"https://cdn.example.org/f"},{"type":"last_frame","url":"https://cdn.example.org/l"},{"type":"reference_image","url":"https://cdn.example.org/i"},{"type":"reference_audio","url":"http://cdn.example.org/a"},{"type":"reference_video","url":"https://cdn.example.org/v"}]`
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel} {
		var want *CCVideoRequest
		for _, fields := range []string{
			`"prompt":"pan","size":"720x1280","seconds":8,"media":` + media,
			`"input":{"prompt":"pan","media":` + media + `},"parameters":{"duration":8,"resolution":"720p","ratio":"9:16"}`,
			`"input":{"prompt":"pan","media":` + media + `},"parameters":{"seconds":8,"aspect_ratio":"9:16","size":"720x1280"}`,
			`"prompt":"pan","duration":8,"seconds":8,"aspect_ratio":"9:16","first_frame_url":"https://cdn.example.org/f","end_frame_url":"https://cdn.example.org/l","images":["https://cdn.example.org/i"],"reference_voice":"http://cdn.example.org/a","videoUrls":["https://cdn.example.org/v"]`,
		} {
			r, err := ParseCCVideoRequest("application/json; charset=utf-8", []byte(fmt.Sprintf(`{"model":%q,"quote_id":"revision",%s}`, model, fields)))
			require.NoError(t, err, fields)
			if want == nil {
				want = r
			}
			require.Equal(t, want, r)
			require.True(t, r.Media.HasVideo())
			require.Equal(t, "reference_voice", r.Media[3].Type)
			require.Equal(t, "revision", r.QuoteID)
			require.Equal(t, "9:16", r.Info().AspectRatio)
			require.Len(t, r.Info().InputImageURLs, 3)
		}
	}
	for _, group := range ccMediaAliases {
		for _, alias := range group.names {
			prefix := ""
			if group.role == "last_frame" {
				prefix = `"first_frame":"https://cdn.example.org/start",`
			}
			for _, value := range []string{`"https://cdn.example.org/x"`, `["https://cdn.example.org/x"]`} {
				body := fmt.Sprintf(`{"model":"seedance-2.5","prompt":"p","duration":5,%s%q:%s}`, prefix, alias, value)
				r, err := ParseCCVideoRequest("application/json", []byte(body))
				if group.limit == 1 && value[0] == '[' {
					require.Error(t, err)
					continue
				}
				require.NoError(t, err, alias)
				require.Equal(t, group.role, r.Media[len(r.Media)-1].Type)
				require.Equal(t, "1280x720", r.Size)
			}
		}
	}
}

func TestCCVideoInvalidEnvelopes(t *testing.T) {
	for _, fields := range []string{
		`"seconds":6`, `"duration":6`, `"duration":null`, `"MODEL":"seedance-2.5"`, `"seed":1`, `"Prompt":"x"`,
		`"resolution":"1080p"`, `"resolution":"4k"`, `"ratio":"1:1","aspect_ratio":"9:16"`, `"ratio":"5:4"`,
		`"size":"832x480","resolution":"720p"`, `"size":"832x480","ratio":"1:1"`, `"size":"1920x1080"`,
		`"first_frame":[]`, `"last_frame":"https://cdn.example.org/l"`, `"audio":true`, `"video":[null]`, `"images":null`,
		`"media":[],"videos":[]`, `"images":"https://cdn.example.org/i","image":"https://cdn.example.org/other"`,
		`"media":[{"type":"reference_video","url":"https://cdn.example.org/x","other":1}]`,
		`"media":[{"Type":"reference_video","url":"https://cdn.example.org/x"}]`,
		`"media":[{"type":"reference_video","url":"https://cdn.example.org/x","url":"https://cdn.example.org/y"}]`,
		`"media":[{"type":"other","url":"https://cdn.example.org/x"}]`,
		`"media":[{"type":"first_frame","url":"https://cdn.example.org/x"},{"type":"first_frame","url":"https://cdn.example.org/y"}]`,
		`"reference_audio":"data:video/mp4;base64,MDAwMGZ0eXBpc29tdGVzdA=="`, `"reference_image":"data:image/png;base64,eA=="`,
	} {
		_, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5-portrait","prompt":"p","seconds":5,`+fields+`}`))
		require.Error(t, err, fields)
	}
	for _, fields := range []string{
		`"input":{"prompt":"x","seed":2},"parameters":{"duration":5}`,
		`"input":{"prompt":"x"},"parameters":{"duration":5,"other":1}`,
		`"input":{"prompt":"x"},"parameters":{"duration":5,"seconds":6}`,
		`"prompt":"p","input":{"prompt":"x"},"parameters":{"duration":5}`,
		`"input":{"prompt":"x","media":[]},"parameters":{"duration":5},"video":"https://cdn.example.org/v"`,
		`"input":{"prompt":"x"},"parameters":{"duration":5},"seconds":6`,
	} {
		_, err := ParseCCVideoRequest("application/json", []byte(`{"model":"seedance-2.5",`+fields+`}`))
		require.Error(t, err, fields)
	}
	for _, value := range []string{"http://127.0.0.1", "http://10.0.0.1/a", "http://169.254.169.254/", "http://[::1]", "http://[::ffff:192.168.1.1]", "http://localhost./", "http://127.1", "http://2130706433", "http://0x7f000001", "https://user@public.example.org", "ftp://public.example.org/x", "file:///local", "https://public.example.org/#frag"} {
		_, err := ParseCCVideoRequest("application/json", []byte(fmt.Sprintf(`{"model":"seedance-2.5","seconds":5,"prompt":"x","video":%q}`, value)))
		require.Error(t, err, value)
	}
}

func TestCCVideoRequestLimits(t *testing.T) {
	video := make([]byte, (8<<20)+1)
	copy(video, "0000ftypisom")
	for _, n := range []int{8 << 20, len(video)} {
		media := CCMediaList{{Type: "reference_video", URL: "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(video[:n])}}
		require.Equal(t, n == 8<<20, media.Validate() == nil)
	}
	for _, model := range []string{CCVideoModel, CCVideoPortraitModel} {
		check := func(media CCMediaList, prompt string) error {
			b, err := json.Marshal(CCVideoRequest{Model: model, Prompt: prompt, Seconds: 5, Media: media})
			require.NoError(t, err)
			_, err = ParseCCVideoRequest("application/json", b)
			return err
		}
		var all CCMediaList
		for role, limit := range map[string]int{"first_frame": 1, "last_frame": 1, "reference_image": 30, "reference_voice": 10, "reference_video": 10} {
			var part CCMediaList
			item := CCVideoMedia{Type: role, URL: "https://cdn.example.org/asset"}
			for range limit {
				part = append(part, item)
			}
			all = append(all, part...)
			if role == "reference_voice" {
				item.Type = "reference_audio"
			}
			if role == "last_frame" {
				part = append(part, CCVideoMedia{Type: "first_frame", URL: item.URL})
			}
			require.NoError(t, check(part, "x"))
			require.Error(t, check(append(part, item), "x"), role)
		}
		require.Len(t, all, 52)
		for _, ch := range []string{"镜", "🎬"} {
			require.NoError(t, check(all, strings.Repeat(ch, 15000)))
			require.Error(t, check(nil, strings.Repeat(ch, 15001)))
		}
	}
	_, err := ParseCCVideoRequest("application/json", append([]byte(`{"model":"seedance-2.5","prompt":"x","seconds":5}`), bytes.Repeat([]byte{' '}, 24<<20)...))
	require.Error(t, err)
}
