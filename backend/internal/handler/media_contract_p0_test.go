//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func buildP0TestWAV(durationSec int, sampleRate uint32) []byte {
	channels := uint16(1)
	bitsPerSample := uint16(16)
	byteRate := sampleRate * uint32(channels) * uint32(bitsPerSample) / 8
	blockAlign := channels * bitsPerSample / 8
	dataSize := byteRate * uint32(durationSec)

	buf := &bytes.Buffer{}
	_, _ = buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	_, _ = buf.WriteString("WAVE")
	_, _ = buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, channels)
	_ = binary.Write(buf, binary.LittleEndian, sampleRate)
	_ = binary.Write(buf, binary.LittleEndian, byteRate)
	_ = binary.Write(buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(buf, binary.LittleEndian, bitsPerSample)
	_, _ = buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataSize)
	_, _ = buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

func TestAudioAssetContent_EmitsSHA256On200AndOmitsOnRange206(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := newHandlerMemAudioStore()
	blobs := newHandlerMemBlobStore()
	svc := service.NewAudioStudioService(store, blobs, nil)
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewAudioStudioHandler(svc, nil, nil, nil, nil, nil, nil, cfg)

	wav := buildP0TestWAV(1, 16000)
	asset, err := svc.SaveCompletedAudio(
		context.Background(),
		42,
		nil,
		service.CanvasAudioKindTTS,
		service.CanvasAudioSourceTTSGenerated,
		"line1",
		wav,
		"audio/wav",
		"qwen-tts",
		"Cherry",
		nil,
		&service.CanvasAudioMetadata{Text: "hello"},
	)
	require.NoError(t, err)
	wantSHA := service.ComputeBytesSHA256(wav)
	require.Equal(t, wantSHA, asset.ContentSHA256)

	router := gin.New()
	router.GET("/assets/:id/content", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
		h.AssetContent(c)
	})

	// 1. Full GET (200 OK) MUST emit X-TTAPI-Content-Sha256.
	reqFull := httptest.NewRequest(http.MethodGet, "/assets/"+asset.ID+"/content", nil)
	recFull := httptest.NewRecorder()
	router.ServeHTTP(recFull, reqFull)
	require.Equal(t, http.StatusOK, recFull.Code)
	require.Equal(t, wantSHA, recFull.Header().Get(service.MediaHeaderContentSHA256))

	// 2. Range GET (206 Partial Content) MUST NOT emit full-object X-TTAPI-Content-Sha256.
	reqRange := httptest.NewRequest(http.MethodGet, "/assets/"+asset.ID+"/content", nil)
	reqRange.Header.Set("Range", "bytes=0-15")
	recRange := httptest.NewRecorder()
	router.ServeHTTP(recRange, reqRange)
	require.Equal(t, http.StatusPartialContent, recRange.Code)
	require.Empty(t, recRange.Header().Get(service.MediaHeaderContentSHA256))
}

func TestCLIVideoStudioContent_EmitsSHA256On302AndDirectArchive(t *testing.T) {
	gin.SetMode(gin.TestMode)
	payload := []byte("ARCHIVED-MP4-BYTES-TEST")
	sha := service.ComputeBytesSHA256(payload)
	now := time.Now().UTC()
	exp := now.Add(24 * time.Hour)
	jobID := uuid.NewString()

	objStore := &videoDirectTestObjectStore{
		signedURL: "https://img.totools.cn/sub2-batch-image/prod/video-studio/u10/" + jobID + "/video.mp4?sign=ok",
		payload:   payload,
	}
	mc := service.NewMediaCloudService(&videoDirectTestMediaStore{}, objStore, nil, &config.Config{BatchImage: config.BatchImageConfig{
		DeliveryCOSBucket: "test-media", DeliveryCOSEndpoint: "https://cos.ap-beijing.myqcloud.com", DeliveryCDNBaseURL: "https://img.totools.cn",
	}})
	gw := &service.OpenAIGatewayService{}
	gw.SetMediaCloud(mc)
	h := &OpenAIGatewayHandler{gatewayService: gw}

	job := service.VideoStudioJob{
		ID:               jobID,
		UserID:           10,
		KeyID:            service.VideoStudioWalletSlot,
		GroupID:          1,
		Model:            service.MuseVideoModel,
		Status:           "completed",
		MediaObjectKey:   "video-studio/u10/" + jobID + "/video.mp4",
		MediaContentType: "video/mp4",
		MediaSizeBytes:   int64(len(payload)),
		MediaSHA256:      strings.ToUpper(sha),
		MediaExpiresAt:   &exp,
		CreatedAt:        now,
	}

	groupID := int64(1)
	walletKey := &service.APIKey{
		ID:      service.VideoStudioWalletSlot,
		UserID:  10,
		GroupID: &groupID,
		User:    &service.User{ID: 10, Status: service.StatusActive},
		Group: &service.Group{
			ID:                   1,
			Platform:             service.PlatformOpenAI,
			Status:               service.StatusActive,
			SubscriptionType:     service.SubscriptionTypeStandard,
			AllowImageGeneration: true,
			ModelAllowlist: service.GroupModelAllowlist{
				Enabled: true,
				Models:  []string{service.MuseVideoModel},
			},
		},
	}

	// 1. 302 redirect path emits X-TTAPI-Content-Sha256 on first hop.
	rec302 := httptest.NewRecorder()
	c302, _ := gin.CreateTestContext(rec302)
	c302.Request = httptest.NewRequest(http.MethodGet, "/api/v1/cli/v1/video/jobs/"+jobID+"/content", nil)
	middleware.BindVideoStudioWallet(c302, walletKey)
	c302.Set(studioPreparedKey, studioDispatch{job: job})
	h.CLIVideoStudioContent(c302)
	require.Equal(t, http.StatusFound, rec302.Code)
	require.Equal(t, sha, rec302.Header().Get(service.MediaHeaderContentSHA256))
	require.Equal(t, objStore.signedURL, rec302.Header().Get("Location"))

	// 2. Direct archive fallback (when presign unavailable) emits X-TTAPI-Content-Sha256 on 200 stream.
	objStore.presignErr = service.ErrMediaCloudUnavailable
	recDirect := httptest.NewRecorder()
	cDirect, _ := gin.CreateTestContext(recDirect)
	cDirect.Request = httptest.NewRequest(http.MethodGet, "/api/v1/cli/v1/video/jobs/"+jobID+"/content", nil)
	middleware.BindVideoStudioWallet(cDirect, walletKey)
	cDirect.Set(studioPreparedKey, studioDispatch{job: job})
	h.CLIVideoStudioContent(cDirect)
	require.Equal(t, http.StatusOK, recDirect.Code)
	require.Equal(t, sha, recDirect.Header().Get(service.MediaHeaderContentSHA256))
	require.Equal(t, payload, recDirect.Body.Bytes())
}

func TestAudioOperationReplayDynamicLifecycleAndReceiptRedaction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	audioStore := newHandlerMemAudioStore()
	blobs := newHandlerMemBlobStore()
	audioSvc := service.NewAudioStudioService(audioStore, blobs, nil)

	wav := buildP0TestWAV(1, 16000)
	asset, err := audioSvc.SaveCompletedAudio(
		context.Background(),
		42,
		nil,
		service.CanvasAudioKindTTS,
		service.CanvasAudioSourceTTSGenerated,
		"line1",
		wav,
		"audio/wav",
		"qwen-tts",
		"Cherry",
		nil,
		&service.CanvasAudioMetadata{Text: "绝密口播原文不应进通用幂等回执"},
	)
	require.NoError(t, err)
	require.NotNil(t, asset.MediaRef)
	require.True(t, asset.MediaRef.Fetchable)

	paidStore := &cliReceiptFault{}
	op := audioOperation{
		store:        paidStore,
		audioService: audioSvc,
		key:          service.CLIPaidKey{UserID: 42, GrantID: "g1", Operation: "audio:tts", KeyHash: "kh1"},
		user:         &service.User{ID: 42},
	}

	// Claim and persist static receipt (fetchable stripped, no raw text stored in tts_timing).
	recClaim := httptest.NewRecorder()
	cClaim, _ := gin.CreateTestContext(recClaim)
	cClaim.Request = httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/audio/tts", nil)
	require.True(t, op.claim(cClaim, "req-hash-1", ""))

	staticRef := asset.MediaRef.Clone()
	staticRef.Fetchable = false
	staticRef.FetchPath = ""
	replayData := gin.H{
		"operation_id":      op.key.OperationID(),
		"status":            "completed",
		"audio_replayable":  false,
		"audio_asset_id":    asset.ID,
		"content_sha256":    asset.ContentSHA256,
		"media_probe":       asset.MediaProbe,
		"tts_timing":        service.BuildTTSTimingUnavailable("", asset.MediaProbe),
		"media_ref":         staticRef,
		"asset_save_status": "completed",
	}
	op.finish(cClaim, "completed", http.StatusOK, response.Response{Message: "audio already generated; binary is not replayable", Data: replayData}, asset.ID, false)

	// Durable receipt MUST NOT persist fetchable:true or raw spoken text.
	require.NotContains(t, string(paidStore.last.Body), `"fetchable":true`)
	require.NotContains(t, string(paidStore.last.Body), `"fetch_path"`)
	require.NotContains(t, string(paidStore.last.Body), "绝密口播原文不应进通用幂等回执")

	runReplay := func() map[string]any {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/audio/tts", nil)
		require.False(t, op.claim(c, "req-hash-1", ""))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "true", rec.Header().Get("X-Idempotency-Replayed"))
		var env map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
		return env["data"].(map[string]any)
	}

	// 1. While asset is alive: replay dynamically projects fetchable=true + fetch_path.
	liveData := runReplay()
	liveRef := liveData["media_ref"].(map[string]any)
	require.Equal(t, true, liveRef["fetchable"])
	require.Equal(t, "/canvases/audio/assets/"+asset.ID+"/content", liveRef["fetch_path"])
	require.Equal(t, asset.ContentSHA256, liveRef["content_sha256"])

	// 2. After asset expires: replay dynamically projects fetchable=false & omits fetch_path.
	past := time.Now().UTC().Add(-time.Minute)
	audioStore.mu.Lock()
	audioStore.assets[asset.ID].ExpiresAt = &past
	audioStore.mu.Unlock()
	expData := runReplay()
	expRef := expData["media_ref"].(map[string]any)
	require.Equal(t, false, expRef["fetchable"])
	_, hasPath := expRef["fetch_path"]
	require.False(t, hasPath, "expired asset replay must omit fetch_path")
	require.Equal(t, asset.ID, expRef["resource_id"])

	// 3. After asset is deleted: replay dynamically projects fetchable=false & omits fetch_path.
	_, err = audioStore.DeleteForUser(context.Background(), 42, asset.ID)
	require.NoError(t, err)
	delData := runReplay()
	delRef := delData["media_ref"].(map[string]any)
	require.Equal(t, false, delRef["fetchable"])
	_, hasPath = delRef["fetch_path"]
	require.False(t, hasPath, "deleted asset replay must omit fetch_path")
	require.Equal(t, asset.ContentSHA256, delRef["content_sha256"], "immutable digest remains intact")

	// 4. Legacy stored receipt that previously froze fetchable=true is ALSO downgraded after deletion.
	paidStore.last.Body = []byte(`{"code":0,"data":{"audio_asset_id":"` + asset.ID + `","media_ref":{"resource_type":"audio","resource_id":"` + asset.ID + `","fetchable":true,"fetch_path":"/canvases/audio/assets/` + asset.ID + `/content"}}}`)
	legacyData := runReplay()
	legacyRef := legacyData["media_ref"].(map[string]any)
	require.Equal(t, false, legacyRef["fetchable"])
	_, hasPath = legacyRef["fetch_path"]
	require.False(t, hasPath)
}

type stubCLIVideoReader struct {
	job service.VideoStudioJob
	err error
}

func (s *stubCLIVideoReader) FindVideoStudioJob(_ context.Context, userID int64, id string) (service.VideoStudioJob, error) {
	if s.err != nil {
		return service.VideoStudioJob{}, s.err
	}
	if s.job.UserID != userID || s.job.ID != id {
		return service.VideoStudioJob{}, service.ErrVideoStudioNotFound
	}
	return s.job, nil
}

func TestCLIPaidGateVideoCreate_DynamicReplayLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now().UTC()
	future := now.Add(24 * time.Hour)
	past := now.Add(-time.Hour)
	videoID := uuid.NewString()
	sha := strings.Repeat("e", 64)

	charged := 1.25
	reader := &stubCLIVideoReader{
		job: service.VideoStudioJob{
			ID:               videoID,
			UserID:           42,
			KeyID:            service.VideoStudioWalletSlot,
			Status:           "completed",
			ChargedAmount:    &charged,
			MediaObjectKey:   "video-studio/u42/" + videoID + "/video.mp4",
			MediaContentType: "video/mp4",
			MediaSizeBytes:   9000,
			MediaSHA256:      sha,
			MediaExpiresAt:   &future,
			CreatedAt:        now,
		},
	}
	paidStore := &cliReceiptFault{}
	dispatchCount := 0

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("cli_oauth_principal", &service.CLIPrincipal{
			User:  &service.User{ID: 42},
			Grant: &service.CLIOAuthGrant{ID: "grant-vid-1"},
		})
		c.Next()
	})
	r.POST("/video/jobs",
		CLIPaidGateWithVideoReader(paidStore, reader, "video:create", false),
		func(c *gin.Context) {
			dispatchCount++
			vis := reader.job.Visible(now)
			response.Success(c, vis)
		},
	)

	callCreate := func() (*httptest.ResponseRecorder, map[string]any) {
		payload := `{"request_id":"` + videoID + `","model":"` + service.MuseVideoModel + `","prompt":"sunset over ocean","seconds":5,"quote_id":"` + strings.Repeat("a", 64) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/video/jobs", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "vid-create-key-12345")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		var env map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
		return rec, env
	}

	// 1. Initial call returns live fetchable=true, while persisted receipt strips dynamic fetchable/fetch_path.
	rec1, env1 := callCreate()
	require.Equal(t, http.StatusOK, rec1.Code)
	require.Equal(t, 1, dispatchCount)
	ref1 := env1["data"].(map[string]any)["media_ref"].(map[string]any)
	require.Equal(t, true, ref1["fetchable"])
	require.Equal(t, "/video/jobs/"+videoID+"/content", ref1["fetch_path"])
	require.NotContains(t, string(paidStore.last.Body), `"fetchable":true`)
	require.NotContains(t, string(paidStore.last.Body), `"fetch_path"`)

	// 2. Replay while video is still active: projects live fetchable=true without re-dispatching.
	rec2, env2 := callCreate()
	require.Equal(t, http.StatusOK, rec2.Code)
	require.Equal(t, "true", rec2.Header().Get("X-Idempotency-Replayed"))
	require.Equal(t, 1, dispatchCount)
	ref2 := env2["data"].(map[string]any)["media_ref"].(map[string]any)
	require.Equal(t, true, ref2["fetchable"])
	require.Equal(t, "/video/jobs/"+videoID+"/content", ref2["fetch_path"])

	// 3. Replay after video expires: dynamically downgrades to fetchable=false & omits fetch_path.
	reader.job.MediaExpiresAt = &past
	rec3, env3 := callCreate()
	require.Equal(t, http.StatusOK, rec3.Code)
	require.Equal(t, 1, dispatchCount)
	ref3 := env3["data"].(map[string]any)["media_ref"].(map[string]any)
	require.Equal(t, false, ref3["fetchable"])
	_, hasPath3 := ref3["fetch_path"]
	require.False(t, hasPath3)
	require.Equal(t, sha, ref3["content_sha256"])

	// 4. Replay after video is deleted: dynamically stays fetchable=false & omits fetch_path.
	reader.job.MediaExpiresAt = &future
	delAt := now
	reader.job.MediaDeletedAt = &delAt
	rec4, env4 := callCreate()
	require.Equal(t, http.StatusOK, rec4.Code)
	require.Equal(t, 1, dispatchCount)
	ref4 := env4["data"].(map[string]any)["media_ref"].(map[string]any)
	require.Equal(t, false, ref4["fetchable"])
	_, hasPath4 := ref4["fetch_path"]
	require.False(t, hasPath4)
}

func TestCLIPaidGateVideoCreate_ReconciledReceiptWithoutMediaRefProjectsLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now().UTC()
	future := now.Add(24 * time.Hour)
	past := now.Add(-time.Hour)
	videoID := uuid.NewString()
	sha := strings.Repeat("c", 64)
	charged := 1.50

	reader := &stubCLIVideoReader{
		job: service.VideoStudioJob{
			ID:               videoID,
			UserID:           42,
			KeyID:            service.VideoStudioWalletSlot,
			Status:           "completed",
			ChargedAmount:    &charged,
			MediaObjectKey:   "video-studio/u42/" + videoID + "/video.mp4",
			MediaContentType: "video/mp4",
			MediaSizeBytes:   12345,
			MediaSHA256:      sha,
			MediaExpiresAt:   &future,
			CreatedAt:        now,
		},
	}

	// Simulate pending_reconcile -> reconcilePendingCLI -> completed (receipt body has NO media_ref).
	reconcileStore := &cliReconcileStore{
		status: "completed",
	}
	reconcileStore.calls = 1
	payload := `{"request_id":"` + videoID + `","model":"` + service.MuseVideoModel + `","prompt":"sunset over ocean","seconds":5,"quote_id":"` + strings.Repeat("a", 64) + `"}`
	q, err := decodeStudioSubmissionMode([]byte(payload), false)
	require.NoError(t, err)
	reconcileStore.last = service.CLIPaidReceipt{
		State:       "pending_reconcile",
		RequestHash: q.fingerprint(),
		Resource:    videoID,
		Code:        http.StatusConflict,
	}

	dispatchCount := 0
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("cli_oauth_principal", &service.CLIPrincipal{
			User:  &service.User{ID: 42},
			Grant: &service.CLIOAuthGrant{ID: "grant-vid-rec"},
		})
		c.Next()
	})
	r.POST("/video/jobs",
		CLIPaidGateWithVideoReader(reconcileStore, reader, "video:create", false),
		func(c *gin.Context) {
			dispatchCount++
			c.JSON(http.StatusInternalServerError, gin.H{"error": "must not re-dispatch"})
		},
	)

	callReplay := func() map[string]any {
		req := httptest.NewRequest(http.MethodPost, "/video/jobs", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "vid-reconcile-key-123")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "true", rec.Header().Get("X-Idempotency-Replayed"))
		var env map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
		return env["data"].(map[string]any)
	}

	// 1. Reconcile promotes pending_reconcile -> completed and dynamically synthesizes live media_ref.
	d1 := callReplay()
	require.Equal(t, 0, dispatchCount)
	ref1 := d1["media_ref"].(map[string]any)
	require.Equal(t, true, ref1["fetchable"])
	require.Equal(t, "/video/jobs/"+videoID+"/content", ref1["fetch_path"])
	require.Equal(t, sha, ref1["content_sha256"])

	// 2. Subsequent replay after expiration downgrades fetchable=false & omits fetch_path.
	reader.job.MediaExpiresAt = &past
	d2 := callReplay()
	require.Equal(t, 0, dispatchCount)
	ref2 := d2["media_ref"].(map[string]any)
	require.Equal(t, false, ref2["fetchable"])
	_, hasPath2 := ref2["fetch_path"]
	require.False(t, hasPath2)

	// 3. Subsequent replay after deletion stays fetchable=false & omits fetch_path.
	reader.job.MediaExpiresAt = &future
	delAt := now
	reader.job.MediaDeletedAt = &delAt
	d3 := callReplay()
	require.Equal(t, 0, dispatchCount)
	ref3 := d3["media_ref"].(map[string]any)
	require.Equal(t, false, ref3["fetchable"])
	_, hasPath3 := ref3["fetch_path"]
	require.False(t, hasPath3)
}
