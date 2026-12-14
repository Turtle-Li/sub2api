//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type videoDirectTestMediaStore struct {
	service.MediaCloudStore
}

type videoDirectTestObjectStore struct {
	signedURL  string
	presignErr error
	openCalls  int
	payload    []byte
}

func (s *videoDirectTestObjectStore) Put(context.Context, string, string, io.Reader, int64) error {
	return nil
}

func (s *videoDirectTestObjectStore) Open(context.Context, string) (io.ReadCloser, int64, string, error) {
	s.openCalls++
	data := s.payload
	if len(data) == 0 {
		data = []byte("ARCHIVED-MP4-BYTES")
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), "video/mp4", nil
}

func (s *videoDirectTestObjectStore) Delete(context.Context, []string) error { return nil }

func (s *videoDirectTestObjectStore) PresignGet(context.Context, string, string, time.Duration) (string, error) {
	if s.presignErr != nil {
		return "", s.presignErr
	}
	return s.signedURL, nil
}

type videoDirectCCLedger struct {
	goodPutVideoTestJobs
	ccJob *service.DurableVideoJob
}

func (l *videoDirectCCLedger) CCVideoJobs() service.CCVideoJobRepository { return l }
func (l *videoDirectCCLedger) FindVideoJob(context.Context, string, int64, int64, int64) (*service.DurableVideoJob, error) {
	return l.ccJob, nil
}
func (*videoDirectCCLedger) ClaimCCCleanup(context.Context) (*service.DurableVideoJob, error) {
	return nil, nil
}
func (*videoDirectCCLedger) FinishCCCleanup(context.Context, string) error { return nil }
func (*videoDirectCCLedger) CCStudioJob(context.Context, int64, string) (service.VideoStudioJob, error) {
	return service.VideoStudioJob{}, errors.New("not found")
}
func (*videoDirectCCLedger) SaveCCDelivery(context.Context, string, string, []byte) error {
	return nil
}
func (*videoDirectCCLedger) ReadCCDelivery(context.Context, string) ([]byte, error) {
	return nil, errors.New("inline delivery unavailable")
}

func TestVideoStudioDirectContentURLAndCLIRedirect(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _, _, _ := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, service.GoodPutH3Model)
	key, repo, _, _ := studioJourney(t, h, service.GoodPutH3Model)

	h.cfg.BatchImage.DeliveryCOSPrefix = "sub2-batch-image/prod/"
	h.cfg.BatchImage.DeliveryCOSBucket = "image-1309919944"
	h.cfg.BatchImage.DeliveryCOSEndpoint = "https://cos.ap-shanghai.myqcloud.com"

	objStore := &videoDirectTestObjectStore{
		signedURL: "https://img.totools.cn/sub2-batch-image/prod/video-studio/u1/job-archived/video.mp4?sign=ok",
		payload:   []byte("FALLBACK-STREAM-MP4"),
	}
	h.gatewayService.SetMediaCloud(service.NewMediaCloudService(&videoDirectTestMediaStore{}, objStore, nil, h.cfg))

	now := time.Now()
	futureExp := now.Add(24 * time.Hour)
	pastExp := now.Add(-1 * time.Hour)

	archivedID := uuid.NewString()
	unarchivedID := uuid.NewString()
	runningID := uuid.NewString()
	expiredID := uuid.NewString()

	repo.rows[archivedID] = service.VideoStudioJob{
		ID:               archivedID,
		UserID:           key.UserID,
		KeyID:            key.ID,
		GroupID:          *key.GroupID,
		Model:            service.GoodPutH3Model,
		Status:           "completed",
		CreatedAt:        now.Add(-5 * time.Minute),
		MediaObjectKey:   "sub2-batch-image/prod/video-studio/u1/job-archived/video.mp4",
		MediaContentType: "video/mp4",
		MediaExpiresAt:   &futureExp,
	}
	repo.rows[unarchivedID] = service.VideoStudioJob{
		ID:        unarchivedID,
		UserID:    key.UserID,
		KeyID:     key.ID,
		GroupID:   *key.GroupID,
		Model:     service.GoodPutH3Model,
		Status:    "completed",
		CreatedAt: now.Add(-5 * time.Minute),
	}
	repo.rows[runningID] = service.VideoStudioJob{
		ID:        runningID,
		UserID:    key.UserID,
		KeyID:     key.ID,
		GroupID:   *key.GroupID,
		Model:     service.GoodPutH3Model,
		Status:    "running",
		CreatedAt: now.Add(-2 * time.Minute),
	}
	repo.rows[expiredID] = service.VideoStudioJob{
		ID:               expiredID,
		UserID:           key.UserID,
		KeyID:            key.ID,
		GroupID:          *key.GroupID,
		Model:            service.GoodPutH3Model,
		Status:           "completed",
		CreatedAt:        now.Add(-48 * time.Hour),
		MediaObjectKey:   "sub2-batch-image/prod/video-studio/u1/job-expired/video.mp4",
		MediaContentType: "video/mp4",
		MediaExpiresAt:   &pastExp,
	}

	router := gin.New()
	authMW := func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: key.UserID, Concurrency: 5})
	}
	bind := h.VideoStudioBind(middleware.OwnedSessionKeyAuth(h.apiKeyService, nil, h.cfg, VideoStudioKeyID))
	router.GET("/api/v1/video-studio/jobs/:id/direct", authMW, h.PrepareVideoStudioRead, bind, h.VideoStudioContentURL)
	router.GET("/api/v1/cli/v1/video/jobs/:id/content", authMW, h.PrepareVideoStudioRead, bind, h.CLIVideoStudioContent)

	doReq := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		router.ServeHTTP(w, req)
		return w
	}

	// 1. VideoStudioContentURL returns signed domestic CDN URL + private headers.
	w := doReq("/api/v1/video-studio/jobs/" + archivedID + "/direct")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	var directRes service.VideoStudioContentURLResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &directRes))
	require.True(t, directRes.Direct)
	require.Equal(t, objStore.signedURL, directRes.URL)
	require.Greater(t, directRes.ExpiresAt, now.Unix())

	// 2. Unarchived job returns direct=false.
	w = doReq("/api/v1/video-studio/jobs/" + unarchivedID + "/direct")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var unarchivedRes service.VideoStudioContentURLResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &unarchivedRes))
	require.False(t, unarchivedRes.Direct)
	require.Empty(t, unarchivedRes.URL)

	// 3. Running -> 409, Expired -> 410.
	require.Equal(t, http.StatusConflict, doReq("/api/v1/video-studio/jobs/"+runningID+"/direct").Code)
	require.Equal(t, http.StatusGone, doReq("/api/v1/video-studio/jobs/"+expiredID+"/direct").Code)

	// 4. CLI content endpoint issues 302 to domestic CDN without calling COS Open.
	w = doReq("/api/v1/cli/v1/video/jobs/" + archivedID + "/content")
	require.Equal(t, http.StatusFound, w.Code, w.Body.String())
	require.Equal(t, objStore.signedURL, w.Header().Get("Location"))
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
	require.Equal(t, 0, objStore.openCalls)

	// 5. When presign fails, CLI falls back smoothly to streaming 200 OK.
	objStore.presignErr = errors.New("temporary sign error")
	w = doReq("/api/v1/cli/v1/video/jobs/" + archivedID + "/content")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "FALLBACK-STREAM-MP4", w.Body.String())
	require.Equal(t, 1, objStore.openCalls)
}

func TestCCVideoContentOptInRedirectAndDefaultStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{CCVideoEnabled: true, CCVideoGroupID: 24},
	}
	cfg.BatchImage.DeliveryCOSPrefix = "sub2-batch-image/prod/"
	cfg.BatchImage.DeliveryCOSBucket = "image-1309919944"
	cfg.BatchImage.DeliveryCOSEndpoint = "https://cos.ap-shanghai.myqcloud.com"

	objStore := &videoDirectTestObjectStore{
		signedURL: "https://img.totools.cn/sub2-batch-image/prod/video-studio/cc/ccv_0123456789abcdef0123456789abcdef/video.mp4?sign=cc",
		payload:   []byte("CC-DIRECT-STREAM-MP4"),
	}
	ccPublicID := "ccv_0123456789abcdef0123456789abcdef"
	groupID := int64(24)
	ledger := &videoDirectCCLedger{
		ccJob: &service.DurableVideoJob{
			ID:             "cc-job-1",
			PublicID:       ccPublicID,
			UserID:         7,
			APIKeyID:       11,
			GroupID:        groupID,
			Model:          service.CCVideoModel,
			State:          "completed",
			CCDeliveryType: "cos",
			CreatedAt:      time.Now(),
		},
	}
	gw := service.NewOpenAIGatewayService(nil, nil, ledger, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	gw.SetMediaCloud(service.NewMediaCloudService(&videoDirectTestMediaStore{}, objStore, nil, cfg))

	h := &OpenAIGatewayHandler{gatewayService: gw, cfg: cfg}
	key := &service.APIKey{
		ID:      11,
		UserID:  7,
		GroupID: &groupID,
		Group: &service.Group{
			ID:                   groupID,
			Platform:             service.PlatformOpenAI,
			AllowImageGeneration: true,
			ModelAllowlist:       service.GroupModelAllowlist{Enabled: true, Models: []string{service.CCVideoModel}},
		},
	}

	router := gin.New()
	router.GET("/v1/videos/:request_id/content", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), key)
		h.CCVideoContent(c)
	})

	// Opt-in redirect=1 returns 302 to domestic CDN without reading COS bytes on AWS.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/videos/"+ccPublicID+"/content?redirect=1", nil))
	require.Equal(t, http.StatusFound, w.Code, w.Body.String())
	require.Equal(t, objStore.signedURL, w.Header().Get("Location"))
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
	require.Equal(t, 0, objStore.openCalls)

	// Default without redirect preserves 200 streaming compatibility.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/videos/"+ccPublicID+"/content", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "CC-DIRECT-STREAM-MP4", w.Body.String())
	require.Equal(t, 1, objStore.openCalls)
}
