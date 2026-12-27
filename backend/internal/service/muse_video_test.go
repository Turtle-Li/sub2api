//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestParseMuseVideoReferenceImage(t *testing.T) {
	var jpegImage bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpegImage, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil))
	for _, imageURL := range []string{
		"data:image/png;base64," + museTestPNG(t),
		"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpegImage.Bytes()),
		"data:image/webp;base64," + base64.StdEncoding.EncodeToString(museTestWebP(t)),
	} {
		body, err := json.Marshal(map[string]any{"model": MuseVideoModel, "prompt": "Animate the object", "reference_image": imageURL})
		require.NoError(t, err)
		req, err := ParseMuseMediaRequest(MuseVideoCreate, "application/json", body)
		require.NoError(t, err)
		images, err := req.PrepareReferences(t.Context())
		require.NoError(t, err)
		nativeBody, err := json.Marshal(req)
		require.NoError(t, err)
		require.JSONEq(t, `{"model":"muse-video","prompt":"Animate the object","duration":6,"images":["`+imageURL+`"]}`, string(nativeBody))
		info := req.Info()
		info.InputImageURLs = images
		require.Equal(t, VideoBillingResolution720P, info.Resolution)
		moderation := ExtractContentModerationInput(ContentModerationProtocolOpenAIImages, info.ModerationBody())
		require.Equal(t, "Animate the object", moderation.Text)
		require.Equal(t, []string{imageURL}, moderation.Images)
	}
}

func TestParseMuseVideoTextRequestOmitsReferenceImage(t *testing.T) {
	req, err := ParseMuseMediaRequest(MuseVideoCreate, "application/json", []byte(`{"model":"muse-video","prompt":"waves","size":"9:16"}`))
	require.NoError(t, err)
	images, err := req.PrepareReferences(t.Context())
	require.NoError(t, err)
	require.Empty(t, images)
	nativeBody, err := json.Marshal(req)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"muse-video","prompt":"waves","duration":6,"size":"9:16"}`, string(nativeBody))
}

func TestParseMuseVideoRejectsInvalidReferenceImages(t *testing.T) {
	for _, test := range []struct {
		name, field string
		value       any
		message     string
	}{
		{"metadata URL", "reference_image", "http://169.254.169.254/latest/meta-data", "public address"},
		{"local file", "reference_image", "/etc/passwd", "local paths are not supported"},
		{"invalid field type", "reference_image", []string{"first", "second"}, "invalid Muse request fields"},
		{"unsupported field", "last_frame", "second", "invalid Muse request fields"},
		{"unsupported format", "reference_image", "data:image/svg+xml;base64,PHN2Zz4=", "unsupported Muse reference format"},
		{"invalid base64", "reference_image", "data:image/png;base64,@@@=", "valid Base64"},
		{"mismatched MIME", "reference_image", "data:image/jpeg;base64," + museTestPNG(t), "declared image format"},
		{"image mislabeled as audio", "audios", []string{"data:audio/wav;base64," + museTestPNG(t)}, "declared image format"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"model": MuseVideoModel, "prompt": "Animate the object", test.field: test.value})
			require.NoError(t, err)
			req, err := ParseMuseMediaRequest(MuseVideoCreate, "application/json", body)
			if err == nil {
				_, err = req.PrepareReferences(t.Context())
			}
			require.ErrorContains(t, err, test.message)
		})
	}
}

func TestMuseVideoExplicitAccountAndNativeSubmission(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://muse.example/v1", "api_key": "native-test-key",
	}}
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityMuseVideo))
	a.Credentials["model_mapping"] = map[string]any{"muse-video": "muse-video"}
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityMuseVideo))

	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"id":"task_0123456789abcdef0123","status":"queued"}`)}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodPost, "/v1/videos", nil)
	result, receipt, err := svc.ForwardMuseVideo(context.Background(), c, a, MuseVideoCreate, "", []byte(`{"model":"muse-video","prompt":"waves"}`))
	require.NoError(t, err)
	require.Equal(t, "muse_task_0123456789abcdef0123", result.ResponseID)
	require.Equal(t, result.ResponseID, receipt["task_id"])
	require.False(t, w.Flushed)
	require.Empty(t, w.Body.String(), "the handler persists ownership before returning the receipt")
	require.Equal(t, "https://muse.example/v1/videos", upstream.request.URL.String())
	require.Equal(t, "Bearer native-test-key", upstream.request.Header.Get("Authorization"))
}

func TestMuseVideoStatusExposesOnlyPublicDownload(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{
		"id":"task_0123456789abcdef0123","status":"completed","progress":100,
		"account":"internal","prompt":"secret prompt",
		"url":"http://private.example/v1/media/0123456789abcdef0123456789abcdef.mp4",
		"result":{"filename":"0123456789abcdef0123456789abcdef.mp4"}
	}`)}
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://muse.example", "api_key": "native-test-key",
		"model_mapping": map[string]any{"muse-video": "muse-video"},
	}}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodGet, "/v1/videos/muse_task_0123456789abcdef0123", nil)
	result, _, err := svc.ForwardMuseVideo(context.Background(), c, a, MuseVideoStatus, "muse_task_0123456789abcdef0123", nil)
	require.NoError(t, err)
	require.Equal(t, 1, result.VideoCount)
	require.Contains(t, w.Body.String(), "/v1/videos/muse_task_0123456789abcdef0123/content")
	require.NotContains(t, w.Body.String(), "private.example")
	require.NotContains(t, w.Body.String(), "secret prompt")
	require.NotContains(t, w.Body.String(), "internal")
}

func TestMuseVideoTerminalFailureIsSanitized(t *testing.T) {
	const nativeID = "task_0123456789abcdef0123"
	const id = "muse_" + nativeID
	for _, tc := range []struct {
		name, status string
		detail       any
		reason       string
	}{
		{"no new output", "failed", "等待生成超时，未出现新的生成结果", "output_timeout"},
		{"other failure", "failed", "private-test-detail after timeout", ""},
		{"structured unknown failure", "failed", map[string]string{"message": "private-test-detail"}, ""},
		{"pending is not a failure", "processing", "等待生成超时，未出现新的生成结果", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"id": nativeID, "kind": "video", "status": tc.status, "error": tc.detail, "prompt": "private-test-prompt"})
			require.NoError(t, err)
			svc := &OpenAIGatewayService{httpUpstream: &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(string(body))}}
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://muse.example", "api_key": "test", "model_mapping": map[string]any{MuseVideoModel: MuseVideoModel}}}
			c, w := grokMediaContentTestContext(http.MethodGet, "/v1/videos/"+id, nil)
			result, receipt, err := svc.ForwardMuseVideo(t.Context(), c, account, MuseVideoStatus, id, nil)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, w.Code)
			require.Zero(t, result.VideoCount)
			require.NotContains(t, w.Body.String(), "private-test-")
			require.NotContains(t, w.Body.String(), "等待生成超时")
			internal, err := json.Marshal(receipt)
			require.NoError(t, err)
			require.JSONEq(t, w.Body.String(), string(internal))
			var safe struct {
				Error *struct{ Code, Reason, Message string }
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &safe))
			if tc.status != "failed" {
				require.Nil(t, safe.Error)
				return
			}
			require.NotNil(t, safe.Error)
			require.Equal(t, "generation_failed", safe.Error.Code)
			require.Equal(t, tc.reason, safe.Error.Reason)
			require.NotEmpty(t, safe.Error.Message)
		})
	}
}

type museFailureEventStore struct{ goodPutReconcileStore }

func (s *museFailureEventStore) MuseStudioVideoJobs() DurableVideoJobRepository { return s }

func TestMuseStudioTerminalFailureLoggedOnceAfterSettlement(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	for _, tc := range []struct{ reason, want string }{{"output_timeout", "output_timeout"}, {"private-test-detail", "generation_failed"}} {
		log.Reset()
		job := &DurableVideoJob{ID: "hold", PublicID: "muse_task_0123456789abcdef0123", State: "pending", StudioRequestID: "studio-order"}
		store := &museFailureEventStore{goodPutReconcileStore{job: job}}
		svc := &OpenAIGatewayService{usageBillingRepo: store}
		svc.ObserveMuseStudioJob(t.Context(), job, gin.H{"id": job.PublicID, "status": "processing"})
		svc.ObserveMuseStudioJob(t.Context(), job, gin.H{"id": "muse_task_1123456789abcdef0123", "status": "failed"})
		require.Empty(t, store.states)
		require.Empty(t, log.String())
		receipt := gin.H{"id": job.PublicID, "status": "failed", "error": gin.H{"reason": tc.reason, "message": "private-test-detail"}}
		svc.ObserveMuseStudioJob(t.Context(), job, receipt)
		svc.ObserveMuseStudioJob(t.Context(), job, receipt)
		require.Equal(t, []string{"failed"}, store.states)
		var event map[string]any
		require.NoError(t, json.Unmarshal(log.Bytes(), &event)) // exactly one event despite two terminal reads
		require.Equal(t, "muse_studio.generation_failed", event["msg"])
		require.Equal(t, job.StudioRequestID, event["studio_request_id"])
		require.Equal(t, tc.want, event["reason"])
		require.NotContains(t, log.String(), "private-test-detail")
	}
}

func TestMuseVideoDownloadUsesOnlyBoundOriginAndSendsNoCredential(t *testing.T) {
	const file = "0123456789abcdef0123456789abcdef.mp4"
	const payload = "\x00\x00\x00\x18ftypmp42example"
	upstream := &grokMediaContentUpstreamStub{responses: []*http.Response{
		grokMediaContentStatusResponse(`{"id":"task_0123456789abcdef0123","status":"completed","url":"https://untrusted.example/video.mp4","result":{"filename":"` + file + `"}}`),
		{StatusCode: http.StatusOK, ContentLength: int64(len(payload)), Body: io.NopCloser(strings.NewReader(payload))},
	}}
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://muse.example/v1", "api_key": "native-test-key",
		"model_mapping": map[string]any{"muse-video": "muse-video"},
	}}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodGet, "/v1/videos/muse_task_0123456789abcdef0123/content", nil)
	result, _, err := svc.ForwardMuseVideo(t.Context(), c, a, MuseVideoContent, "muse_task_0123456789abcdef0123", nil)
	require.NoError(t, err)
	require.Equal(t, 1, result.VideoCount)
	require.Equal(t, payload, w.Body.String())
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "https://muse.example/v1/media/"+file, upstream.requests[1].URL.String())
	require.Empty(t, upstream.requests[1].Header.Get("Authorization"))
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
}

func TestMuseWalletPricesWithZeroTextTokensAndFiveSecondVideo(t *testing.T) {
	billing := NewBillingService(&config.Config{}, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: "CNY", USDToCNYRate: 6.75})
	const groupID = 27
	textPrice := 0.005
	group := &Group{
		ID: groupID, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard,
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"muse-spark"},
			Currency: PricingCurrencyUSD, BillingMode: BillingModePerRequest, PerRequestPrice: &textPrice,
		}},
		VideoModelPrices: map[string]map[string]float64{MuseVideoModel: {VideoBillingResolution720P: 0.06}},
	}
	key := &APIKey{Group: group}
	svc := &OpenAIGatewayService{billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
	text, err := svc.calculateOpenAIRecordUsageTokenCost(t.Context(), key, "muse-spark", 0.5, time.Time{}, UsageTokens{}, 0, false, "", "", nil, false)
	require.NoError(t, err)
	finalizeUsageCurrency(text, key, false)
	require.Equal(t, "CNY", costCurrency(text))
	require.InDelta(t, 0.0025, text.ActualCost, 1e-10)

	video := svc.calculateOpenAIVideoCost(t.Context(), MuseVideoModel, key, &OpenAIForwardResult{
		VideoCount: 1, VideoDurationSeconds: 5, VideoResolution: VideoBillingResolution720P,
	}, 0.5)
	finalizeUsageCurrency(video, key, false)
	require.Equal(t, "CNY", costCurrency(video))
	require.InDelta(t, 0.15, video.ActualCost, 1e-10)
}
