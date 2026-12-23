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
	openErr    error
	openCalls  int
	payload    []byte
}

func (s *videoDirectTestObjectStore) Put(context.Context, string, string, io.Reader, int64) error {
	return nil
}

func (s *videoDirectTestObjectStore) Open(context.Context, string) (io.ReadCloser, int64, string, error) {
	s.openCalls++
	if s.openErr != nil {
		return nil, 0, "", s.openErr
	}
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
	ccTestDelivery
	ccJob  *service.DurableVideoJob
	inline []byte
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
func (l *videoDirectCCLedger) ReadCCDelivery(context.Context, string) ([]byte, error) {
	if len(l.inline) > 0 {
		return l.inline, nil
	}
	return nil, errors.New("inline delivery unavailable")
}

type dhContentLedger struct {
	service.UsageBillingRepository
	service.DigitalHumanVideoJobRepository
	job service.DigitalHumanVideoJob
}

func (l *dhContentLedger) DigitalHumanVideoJobs() service.DigitalHumanVideoJobRepository { return l }
func (l *dhContentLedger) FindDigitalHumanJob(context.Context, string, int64, int64, int64) (*service.DigitalHumanVideoJob, error) {
	return &l.job, nil
}

type dhBoundArchive struct {
	*studioJourneyRepo
	service.VideoStudioBoundLister
	row service.VideoStudioJob
}

func (s *dhBoundArchive) FindBoundVideoStudioJob(_ context.Context, user, key, group int64, id string) (service.VideoStudioJob, error) {
	if s.row.ID != id || s.row.UserID != user || s.row.KeyID != key || s.row.GroupID != group {
		return service.VideoStudioJob{}, service.ErrVideoStudioNotFound
	}
	return s.row, nil
}

func TestDigitalHumanBoundContent(t *testing.T) {
	cfg := &config.Config{}
	const publicID = "dhv_0123456789abcdef0123456789abcdef"
	groupID := int64(7)
	key := &service.APIKey{ID: 8, UserID: 9, GroupID: &groupID, Group: &service.Group{ID: groupID}}
	ledger := &dhContentLedger{job: service.DigitalHumanVideoJob{DurableVideoJob: service.DurableVideoJob{ID: uuid.NewString(), PublicID: publicID, UserID: key.UserID, APIKeyID: key.ID, GroupID: groupID, State: "pending", Model: service.DigitalHumanModelInfiniteTalkFast}, MediaObjectKey: "test/archive.mp4"}}
	store := &dhBoundArchive{studioJourneyRepo: &studioJourneyRepo{}, row: service.VideoStudioJob{ID: ledger.job.ID, UserID: key.UserID, KeyID: key.ID, GroupID: groupID, Receipt: publicID, Model: ledger.job.Model, Status: "completed", MediaObjectKey: ledger.job.MediaObjectKey}}
	gw := service.NewOpenAIGatewayService(nil, nil, ledger, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	obj := &videoDirectTestObjectStore{}
	gw.SetMediaCloud(service.NewMediaCloudService(&videoDirectTestMediaStore{}, obj, nil, cfg))
	h := &OpenAIGatewayHandler{gatewayService: gw, apiKeyService: service.NewAPIKeyService(store, nil, nil, nil, nil, nil, cfg)}
	get := func(studio bool, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/v1/videos/"+publicID+"/content", nil)
		c.Params = gin.Params{{Key: "request_id", Value: publicID}}
		c.Set(string(middleware.ContextKeyAPIKey), key)
		if studio {
			h.videoStudioContent(c, store.row.Visible(time.Now()), false)
		} else {
			h.DigitalHumanVideoContent(c)
		}
		require.Equal(t, status, w.Code, w.Body.String())
		if status == 200 {
			require.Equal(t, "ARCHIVED-MP4-BYTES", w.Body.String())
		}
	}
	get(false, 409)
	store.row.Status = "failed"
	get(true, 410)
	store.row.Status = "completed"
	ledger.job.State = "completed"
	key.ID++
	get(false, 404)
	key.ID--
	require.Zero(t, obj.openCalls)
	for _, studio := range []bool{false, true} {
		get(studio, 200)
		obj.openErr = context.DeadlineExceeded
		get(studio, 503)
		obj.openErr = service.ErrStudioThumbnailObjectMissing
		get(studio, 410)
		obj.openErr = nil
		past := time.Now().Add(-time.Hour)
		store.row.MediaExpiresAt = &past
		get(studio, 410)
		store.row.MediaExpiresAt = nil
		store.row.MediaObjectKey = ""
		get(studio, 410)
		store.row.MediaObjectKey = ledger.job.MediaObjectKey
	}
}

func TestVideoStudioDirectContentURLAndCLIRedirect(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _, _, _ := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, service.GoodPutH3Model)
	key, repo, _, _ := studioJourney(t, h, service.GoodPutH3Model)

	h.cfg.BatchImage.DeliveryCOSPrefix = "sub2-batch-image/prod/"
	h.cfg.BatchImage.DeliveryCOSBucket = "image-1309919944"
	h.cfg.BatchImage.DeliveryCDNBaseURL = "https://img.totools.cn"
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
	router.GET("/api/v1/video-studio/jobs/:id/content", authMW, h.PrepareVideoStudioRead, bind, h.VideoStudioContent)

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
	for _, state := range []string{"submitting", "queued", "running", "uncertain", "failed"} {
		j := repo.rows[runningID]
		j.Status = state
		j.MediaObjectKey = "private/staged.mp4"
		repo.rows[runningID] = j
		w = doReq("/api/v1/cli/v1/video/jobs/" + runningID + "/content")
		require.Equal(t, 409, w.Code)
		require.Empty(t, w.Header().Get("Location"))
		require.Equal(t, "5", w.Header().Get("Retry-After"))
		var detail map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &detail))
		require.Equal(t, "poll_only", detail["retry_policy"])
		require.Equal(t, runningID, detail["resource_id"])
		require.Equal(t, "video_not_ready", detail["reason"])
		require.Equal(t, 409, doReq("/api/v1/video-studio/jobs/"+runningID+"/content").Code)
		require.Zero(t, objStore.openCalls)
	}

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
	cfg.BatchImage.DeliveryCDNBaseURL = "https://img.totools.cn"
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
	for _, state := range []string{"pending", "review"} {
		ledger.ccJob.State, ledger.ccJob.DeliveryPhase = state, "archived"
		w = httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/videos/"+ccPublicID+"/content?redirect=1", nil))
		require.Equal(t, http.StatusConflict, w.Code)
		require.Empty(t, w.Header().Get("Location"))
		require.Equal(t, "5", w.Header().Get("Retry-After"))
		require.Contains(t, w.Body.String(), "video_not_ready")
		require.Equal(t, 1, objStore.openCalls)
	}

	for _, tc := range []struct {
		state  string
		err    error
		status int
	}{
		{"failed", nil, 410}, {"completed", service.ErrStudioThumbnailObjectMissing, 410}, {"completed", context.DeadlineExceeded, 503},
	} {
		objStore.openErr, ledger.ccJob.State = tc.err, tc.state
		w = httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/videos/"+ccPublicID+"/content", nil))
		require.Equal(t, tc.status, w.Code, w.Body.String())
		require.Empty(t, w.Header().Get("Retry-After"))
	}
	objStore.openErr = nil
	ledger.ccJob.State = "review"
	ledger.ccJob.ReviewReason = "archive_stalled"
	ledger.ccJob.DeliveryPhase = "delivery_failed"
	checkDelayed := func(w *httptest.ResponseRecorder, id string) {
		t.Helper()
		require.Equal(t, 409, w.Code, w.Body.String())
		require.Equal(t, "300", w.Header().Get("Retry-After"))
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, id, body["resource_id"])
		require.Equal(t, "video_delivery_delayed", body["reason"])
		require.Equal(t, "poll_only", body["retry_policy"])
		require.Equal(t, service.CCVideoDelayedMessage, body["message"])
	}
	bearer := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/v1/videos/"+ccPublicID+"/content?redirect=1", nil))
		return w
	}
	checkDelayed(bearer(), ccPublicID)
	ledger.inline = []byte("0000ftypisomwhole-file")
	now := time.Now()
	ledger.ccJob.CreatedAt = now.Add(-29 * time.Hour)
	ledger.ccJob.ArchivedAt = &now
	ledger.ccJob.State = "completed"
	ledger.ccJob.CCDeliveryType = "video/mp4"
	ledger.ccJob.DeliveryPhase = "archived"
	w = bearer()
	require.Equal(t, 200, w.Code)
	require.Equal(t, ledger.inline, w.Body.Bytes())
	h.cfg.Gateway.CCVideoEnabled = true
	k, repo, _, _ := studioJourney(t, h, service.CCVideoModel)
	jid := uuid.NewString()
	ledger.ccJob.APIKeyID = 0
	ledger.ccJob.UserID, ledger.ccJob.GroupID = k.UserID, *k.GroupID
	ledger.ccJob.Model = "seedance-legacy-delisted"
	k.Group.ModelAllowlist = service.GroupModelAllowlist{}
	row := service.VideoStudioJob{ID: jid, UserID: k.UserID, KeyID: 0, GroupID: *k.GroupID, Model: ledger.ccJob.Model, Status: "running", Phase: "delivery_delayed", Receipt: ccPublicID, CreatedAt: ledger.ccJob.CreatedAt}
	wallet := *k
	wallet.ID = 0
	require.True(t, matchesStudioReadGrant(&wallet, row))
	require.False(t, matchesStudioGrant(&wallet, row))
	r := studioResult{status: 200}
	r.payload.ID = ccPublicID
	r.payload.Status = "in_progress"
	state, review := studioReceiptState(row.Model, ccPublicID, r)
	require.Equal(t, "running", state)
	require.False(t, review)
	auth := func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: k.UserID, Concurrency: 5})
	}
	bind := h.VideoStudioBind(middleware.OwnedSessionKeyAuth(h.apiKeyService, nil, h.cfg, VideoStudioKeyID))
	router.GET("/history/:id", auth, h.PrepareVideoStudioRead, bind, h.VideoStudioGet)
	repo.rows[jid] = row
	ledger.ccJob.State, ledger.ccJob.DeliveryPhase = "review", "delivery_failed"
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/history/"+jid, nil))
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "delivery_delayed")
	require.Contains(t, w.Body.String(), "poll_only")
	require.NotContains(t, w.Body.String(), ccPublicID)
	ledger.ccJob.State, ledger.ccJob.DeliveryPhase = "completed", "archived"
	for path, fn := range map[string]gin.HandlerFunc{"/web/": h.VideoStudioContent, "/cli/": h.CLIVideoStudioContent} {
		router.GET(path+":id/content", auth, h.PrepareVideoStudioRead, bind, fn)
		request := func() *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("GET", path+jid+"/content", nil))
			return w
		}
		repo.rows[jid] = row
		checkDelayed(request(), jid)
		done := row
		done.Status = "completed"
		done.Phase = ""
		done.MediaArchivedAt = &now
		paid := 3.0
		done.ChargedAmount = &paid
		repo.rows[jid] = done
		w = request()
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, ledger.inline, w.Body.Bytes())
		ledger.ccJob.CCDeliveryType = "studio"
		require.Equal(t, 410, request().Code)
		ledger.ccJob.CCDeliveryType = "video/mp4"
		done.Status = "failed"
		repo.rows[jid] = done
		require.Equal(t, 410, request().Code)
	}
}
