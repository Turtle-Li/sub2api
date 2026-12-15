package routes

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type cliV4MemBlobStore struct {
	mu    sync.RWMutex
	blobs map[string]struct {
		ct   string
		data []byte
	}
}

func newCLIV4MemBlobStore() *cliV4MemBlobStore {
	return &cliV4MemBlobStore{
		blobs: make(map[string]struct {
			ct   string
			data []byte
		}),
	}
}

func (s *cliV4MemBlobStore) Put(_ context.Context, key, contentType string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := append([]byte(nil), data...)
	s.blobs[key] = struct {
		ct   string
		data []byte
	}{ct: contentType, data: cp}
	return nil
}

func (s *cliV4MemBlobStore) PutFile(ctx context.Context, key, contentType, localPath string) (int64, error) {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return 0, err
	}
	return int64(len(data)), s.Put(ctx, key, contentType, data)
}

func (s *cliV4MemBlobStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.blobs[key]
	if !ok {
		return nil, 0, "", os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b.data)), int64(len(b.data)), b.ct, nil
}

func (s *cliV4MemBlobStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.blobs, key)
	return nil
}

type cliV4MemAudioStore struct {
	mu    sync.RWMutex
	items map[string]*service.CanvasAudioAsset
}

func (s *cliV4MemAudioStore) Create(_ context.Context, asset *service.CanvasAudioAsset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = make(map[string]*service.CanvasAudioAsset)
	}
	cp := *asset
	s.items[asset.ID] = &cp
	return nil
}

func (s *cliV4MemAudioStore) GetByIDForUser(_ context.Context, userID int64, assetID string) (*service.CanvasAudioAsset, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.items[assetID]
	if !ok || a.UserID != userID {
		return nil, service.ErrAudioAssetNotFound
	}
	cp := *a
	return &cp, nil
}

func (s *cliV4MemAudioStore) GetByBillingRequestID(_ context.Context, userID int64, reqID string) (*service.CanvasAudioAsset, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, a := range s.items {
		if a.UserID == userID && a.BillingRequestID != nil && *a.BillingRequestID == reqID {
			cp := *a
			return &cp, nil
		}
	}
	return nil, nil
}

func (s *cliV4MemAudioStore) ListForUser(_ context.Context, userID int64, filter service.CanvasAudioAssetFilter) ([]*service.CanvasAudioAsset, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*service.CanvasAudioAsset
	for _, a := range s.items {
		if a.UserID != userID {
			continue
		}
		if filter.Kind != "" && a.Kind != filter.Kind {
			continue
		}
		cp := *a
		out = append(out, &cp)
	}
	return out, nil
}

func (s *cliV4MemAudioStore) UpdateStatusAndContent(_ context.Context, asset *service.CanvasAudioAsset) error {
	return s.Create(context.Background(), asset)
}

func (s *cliV4MemAudioStore) DeleteForUser(_ context.Context, userID int64, assetID string) (*service.CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[assetID]
	if !ok || a.UserID != userID {
		return nil, service.ErrAudioAssetNotFound
	}
	delete(s.items, assetID)
	cp := *a
	return &cp, nil
}

type cliV4MemOverlayStore struct {
	mu    sync.RWMutex
	items map[string]*service.CanvasOverlayAsset
}

func (s *cliV4MemOverlayStore) Create(_ context.Context, asset *service.CanvasOverlayAsset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = make(map[string]*service.CanvasOverlayAsset)
	}
	cp := *asset
	s.items[asset.ID] = &cp
	return nil
}

func (s *cliV4MemOverlayStore) ListForUser(_ context.Context, userID int64, _ int) ([]*service.CanvasOverlayAsset, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*service.CanvasOverlayAsset
	for _, o := range s.items {
		if o.UserID == userID {
			cp := *o
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (s *cliV4MemOverlayStore) GetByIDForUser(_ context.Context, userID int64, id string) (*service.CanvasOverlayAsset, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, ok := s.items[id]
	if !ok || o.UserID != userID {
		return nil, service.ErrCanvasOverlayNotFound
	}
	cp := *o
	return &cp, nil
}

func (s *cliV4MemOverlayStore) DeleteForUser(_ context.Context, userID int64, id string) (*service.CanvasOverlayAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.items[id]
	if !ok || o.UserID != userID {
		return nil, service.ErrCanvasOverlayNotFound
	}
	delete(s.items, id)
	cp := *o
	return &cp, nil
}

type cliV4MemExportStore struct {
	mu    sync.RWMutex
	items map[string]*service.CanvasExportJob
}

func (s *cliV4MemExportStore) Create(_ context.Context, job *service.CanvasExportJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = make(map[string]*service.CanvasExportJob)
	}
	cp := *job
	s.items[job.ID] = &cp
	return nil
}

func (s *cliV4MemExportStore) CountActiveForUser(_ context.Context, userID int64) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, j := range s.items {
		if j.UserID == userID && (j.Status == service.CanvasExportStatusQueued || j.Status == service.CanvasExportStatusRunning) {
			n++
		}
	}
	return n, nil
}

func (s *cliV4MemExportStore) GetByIDForUser(_ context.Context, userID int64, boardID, exportID string) (*service.CanvasExportJob, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	j, ok := s.items[exportID]
	if !ok || j.UserID != userID || j.BoardID != boardID {
		return nil, service.ErrCanvasExportNotFound
	}
	cp := *j
	return &cp, nil
}

func (s *cliV4MemExportStore) ListForBoard(_ context.Context, userID int64, boardID string, _ int) ([]*service.CanvasExportJob, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*service.CanvasExportJob
	for _, j := range s.items {
		if j.UserID == userID && j.BoardID == boardID {
			cp := *j
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (s *cliV4MemExportStore) UpdateProgress(_ context.Context, userID int64, exportID, status string, pct int, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.items[exportID]
	if !ok || j.UserID != userID {
		return service.ErrCanvasExportNotFound
	}
	if j.Status != service.CanvasExportStatusQueued && j.Status != service.CanvasExportStatusRunning {
		return nil
	}
	j.Status = status
	if pct >= 0 {
		j.ProgressPct = pct
	}
	j.ErrorMessage = errMsg
	return nil
}

func (s *cliV4MemExportStore) Complete(_ context.Context, userID int64, exportID, outputKey string, durationMS int, byteSize int64, completedAt, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.items[exportID]
	if !ok || j.UserID != userID || (j.Status != service.CanvasExportStatusQueued && j.Status != service.CanvasExportStatusRunning) {
		return service.ErrCanvasExportNotFound
	}
	j.Status = service.CanvasExportStatusCompleted
	j.ProgressPct = 100
	j.OutputStorageKey = outputKey
	j.DurationMS = durationMS
	j.ByteSize = byteSize
	j.CompletedAt = &completedAt
	j.ExpiresAt = &expiresAt
	return nil
}

type cliV4FakeCanvasStore struct {
	service.CreativeCanvasStore
	board service.CreativeCanvas
	jobs  []service.VideoStudioJob
}

func (s *cliV4FakeCanvasStore) Get(_ context.Context, userID int64, id string) (service.CreativeCanvas, error) {
	if s.board.ID != id || userID != 7 {
		return service.CreativeCanvas{}, service.ErrCanvasNotFound
	}
	return s.board, nil
}

func (s *cliV4FakeCanvasStore) ReadJobs(_ context.Context, userID int64, ids []string) ([]service.VideoStudioJob, error) {
	if userID != 7 {
		return nil, nil
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []service.VideoStudioJob
	for _, j := range s.jobs {
		if want[j.ID] {
			out = append(out, j)
		}
	}
	return out, nil
}

type cliV4FakeRenderer struct{}

func (cliV4FakeRenderer) Mode() string { return "remote" }
func (cliV4FakeRenderer) Render(_ context.Context, workDir string, _ canvasrender.RenderPlan, onProgress func(int)) (canvasrender.RenderResult, error) {
	if onProgress != nil {
		onProgress(60)
	}
	mp4 := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 1, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'}
	outPath := filepath.Join(workDir, "output.mp4")
	if err := os.WriteFile(outPath, mp4, 0o600); err != nil {
		return canvasrender.RenderResult{}, err
	}
	return canvasrender.RenderResult{OutputPath: outPath, DurationMS: 4000, ByteSize: int64(len(mp4))}, nil
}

type cliV4MultiUserAuth struct {
	mu     sync.RWMutex
	userID int64
	scopes []string
}

func (a *cliV4MultiUserAuth) Authenticate(_ context.Context, _ string) (*service.CLIPrincipal, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return &service.CLIPrincipal{
		User:  &service.User{ID: a.userID, Role: service.RoleUser, Email: "creator@example.org"},
		Grant: &service.CLIOAuthGrant{ID: "grant-v4", DeviceName: "cli-v4", Resource: service.CLIResource, Scopes: a.scopes, ExpiresAt: time.Now().Add(time.Hour)},
	}, nil
}

func buildTestWAVBytes() []byte {
	// 0.1s mono 8kHz 16-bit PCM WAV (valid RIFF/WAVE header)
	samples := 800
	dataLen := samples * 2
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataLen))
	_, _ = buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataLen))
	_, _ = buf.WriteString("WAVE")
	_, _ = buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint32(8000))
	_ = binary.Write(buf, binary.LittleEndian, uint32(16000))
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	_, _ = buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataLen))
	_, _ = buf.Write(make([]byte, dataLen))
	return buf.Bytes()
}

func buildTestPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.NRGBA{R: 15, G: 118, B: 110, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func buildMultipartFile(t *testing.T, field, filename string, data []byte, fields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(t, w.WriteField(k, v))
	}
	fw, err := w.CreateFormFile(field, filename)
	require.NoError(t, err)
	_, err = fw.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return &buf, w.FormDataContentType()
}

func newCLICanvasV4Router(t *testing.T, auth *cliV4MultiUserAuth, boardID, videoID string) (*gin.Engine, *service.CanvasExportService) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	cfg.Gateway.CanvasExport.Enabled = true
	cfg.Gateway.CanvasExport.RemoteURL = "https://render.internal.example"
	cfg.Gateway.CanvasExport.RemoteSecret = "top-secret-hmac"

	blobs := newCLIV4MemBlobStore()
	audioSvc := service.NewAudioStudioService(&cliV4MemAudioStore{}, blobs, nil)
	canvasStore := &cliV4FakeCanvasStore{
		board: service.CreativeCanvas{CanvasSummary: service.CanvasSummary{ID: boardID, Title: "CLI V4 测试画布", Revision: 1}},
		jobs:  []service.VideoStudioJob{{ID: videoID, UserID: 7, Status: "completed", CreatedAt: time.Now().UTC()}},
	}
	exportSvc := service.NewCanvasExportService(&cliV4MemOverlayStore{}, &cliV4MemExportStore{}, blobs, canvasStore, audioSvc, nil, cfg)
	exportSvc.SetRenderer(cliV4FakeRenderer{})
	exportSvc.SetVideoFetcher(func(_ context.Context, userID int64, _ service.VideoStudioJob) (io.ReadCloser, error) {
		if userID != 7 {
			return nil, service.ErrCanvasExportNotFound
		}
		return io.NopCloser(bytes.NewReader([]byte("fake-mp4"))), nil
	})

	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(nil, nil, nil, cfg)
	h.AudioStudio = handler.NewAudioStudioHandler(audioSvc, canvasStore, nil, nil, nil, nil, nil, cfg)
	h.CanvasExport = handler.NewCanvasExportHandler(exportSvc, cfg)

	r := gin.New()
	g := r.Group("/cli/v1", middleware.CLIOAuthAuth(auth))
	registerCLIReadRoutes(g, h, nil, nil, nil, cfg)
	registerCLIWriteRoutes(g, h, nil, nil, cfg)
	return r, exportSvc
}

func TestCLICanvasV4ScopeMatrixAndNoRouteConflict(t *testing.T) {
	boardID := uuid.NewString()
	auth := &cliV4MultiUserAuth{userID: 7}
	r, _ := newCLICanvasV4Router(t, auth, boardID, uuid.NewString())

	v4Routes := []struct {
		method string
		path   string
		scope  string
	}{
		{"GET", "/cli/v1/canvases/export-capabilities", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/overlays", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/overlays/" + uuid.NewString() + "/content", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/" + boardID + "/exports", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/" + boardID + "/exports/" + uuid.NewString(), useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/" + boardID + "/exports/" + uuid.NewString() + "/content", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/audio/catalog", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/audio/assets", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/audio/assets/" + uuid.NewString(), useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/audio/assets/" + uuid.NewString() + "/content", useraccess.CanvasRead},
		{"GET", "/cli/v1/canvases/audio/presets/neon-cyber/content", useraccess.CanvasRead},
		{"POST", "/cli/v1/canvases/overlays", useraccess.CanvasWrite},
		{"POST", "/cli/v1/canvases/" + boardID + "/exports", useraccess.CanvasWrite},
		{"POST", "/cli/v1/canvases/audio/assets", useraccess.CanvasWrite},
		{"POST", "/cli/v1/audio/bgm/quote", useraccess.AudioBGM},
		{"POST", "/cli/v1/audio/bgm", useraccess.AudioBGM},
		{"DELETE", "/cli/v1/canvases/overlays/" + uuid.NewString(), useraccess.CanvasDelete},
		{"DELETE", "/cli/v1/canvases/audio/assets/" + uuid.NewString(), useraccess.CanvasDelete},
	}

	for _, tc := range v4Routes {
		// Unauthenticated or non-CLI tokens must be rejected with 401
		reqNoAuth := httptest.NewRequest(tc.method, tc.path, nil)
		reqNoAuth.Header.Set("Authorization", "Bearer web.jwt.token")
		wNoAuth := httptest.NewRecorder()
		r.ServeHTTP(wNoAuth, reqNoAuth)
		require.Equal(t, http.StatusUnauthorized, wNoAuth.Code, tc.method+" "+tc.path)

		// Every scope other than tc.scope must be rejected with 403 CLI_SCOPE_REQUIRED
		for _, scope := range useraccess.SupportedScopes() {
			if scope == tc.scope {
				continue
			}
			auth.mu.Lock()
			auth.scopes = []string{scope}
			auth.mu.Unlock()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Authorization", "Bearer s2cli_at_test")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusForbidden, w.Code, "%s %s with scope %s", tc.method, tc.path, scope)
			require.Contains(t, w.Body.String(), "CLI_SCOPE_REQUIRED")
		}
	}
}

func TestCLICanvasV4AssetsOverlaysAndExportFlow(t *testing.T) {
	boardID := uuid.NewString()
	videoID := uuid.NewString()
	auth := &cliV4MultiUserAuth{
		userID: 7,
		scopes: []string{useraccess.CanvasRead, useraccess.CanvasWrite, useraccess.CanvasDelete},
	}
	r, _ := newCLICanvasV4Router(t, auth, boardID, videoID)

	doReq := func(method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		req.Header.Set("Authorization", "Bearer s2cli_at_flow")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Export capabilities & builtin BGM preset download
	w := doReq("GET", "/cli/v1/canvases/export-capabilities", nil, "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Contains(t, w.Body.String(), `"renderer_mode":"remote"`)
	require.Contains(t, w.Body.String(), `"neon-cyber"`)

	w = doReq("GET", "/cli/v1/canvases/audio/presets/neon-cyber/content", nil, "")
	require.Equal(t, http.StatusOK, w.Code)
	require.True(t, bytes.HasPrefix(w.Body.Bytes(), []byte("RIFF")))

	// 2. Upload audio asset (e.g., CLI TTS result or local voiceover/BGM) & cross-tenant isolation
	audioBody, audioCT := buildMultipartFile(t, "file", "voiceover.wav", buildTestWAVBytes(), map[string]string{
		"kind":  "upload",
		"title": "镜1配音",
	})
	w = doReq("POST", "/cli/v1/canvases/audio/assets", audioBody, audioCT)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var audioResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &audioResp))
	require.NotEmpty(t, audioResp.Data.ID)

	w = doReq("GET", "/cli/v1/canvases/audio/assets/"+audioResp.Data.ID+"/content", nil, "")
	require.Equal(t, http.StatusOK, w.Code)
	require.True(t, bytes.HasPrefix(w.Body.Bytes(), []byte("RIFF")))

	// Switch to user 8 -> cannot read or delete user 7's audio asset
	auth.mu.Lock()
	auth.userID = 8
	auth.mu.Unlock()
	w = doReq("GET", "/cli/v1/canvases/audio/assets/"+audioResp.Data.ID, nil, "")
	require.Equal(t, http.StatusNotFound, w.Code)
	w = doReq("DELETE", "/cli/v1/canvases/audio/assets/"+audioResp.Data.ID, nil, "")
	require.Equal(t, http.StatusNotFound, w.Code)
	auth.mu.Lock()
	auth.userID = 7
	auth.mu.Unlock()

	// 3. Upload PNG logo overlay & fetch content
	ovBody, ovCT := buildMultipartFile(t, "file", "brand-logo.png", buildTestPNGBytes(t), map[string]string{"title": "品牌角标"})
	w = doReq("POST", "/cli/v1/canvases/overlays", ovBody, ovCT)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var ovResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &ovResp))
	require.NotEmpty(t, ovResp.Data.ID)

	w = doReq("GET", "/cli/v1/canvases/overlays/"+ovResp.Data.ID+"/content", nil, "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "image/png", w.Header().Get("Content-Type"))

	// 4. Submit async assembly export combining video + TTS audio_id + preset BGM + Logo overlay
	exportPayload := map[string]any{
		"title": "CLI 自动化成片",
		"assembly": map[string]any{
			"aspect_ratio": "9:16",
			"resolution":   "720p",
			"fit_mode":     "cover",
			"clips": []map[string]any{
				{
					"node_id":            uuid.NewString(),
					"video_id":           videoID,
					"enabled":            true,
					"video_volume":       0.3,
					"voiceover_audio_id": audioResp.Data.ID,
					"voiceover_volume":   1.0,
				},
			},
			"bgm": map[string]any{
				"preset_id": "neon-cyber",
				"volume":    0.25,
				"loop":      true,
				"ducking":   true,
			},
			"overlays": []map[string]any{
				{
					"overlay_id": ovResp.Data.ID,
					"position":   "top-right",
					"scale_pct":  12,
					"opacity":    0.9,
					"timing":     "all",
				},
			},
		},
	}
	rawExport, err := json.Marshal(exportPayload)
	require.NoError(t, err)
	w = doReq("POST", "/cli/v1/canvases/"+boardID+"/exports", bytes.NewReader(rawExport), "application/json")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var expResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &expResp))
	require.NotEmpty(t, expResp.Data.ID)

	// Wait briefly for async goroutine using fake renderer to finish and download final MP4
	var completed bool
	for i := 0; i < 40; i++ {
		w = doReq("GET", "/cli/v1/canvases/"+boardID+"/exports/"+expResp.Data.ID, nil, "")
		require.Equal(t, http.StatusOK, w.Code)
		if strings.Contains(w.Body.String(), `"status":"completed"`) {
			completed = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	require.True(t, completed, "expected CLI export job to reach completed state")

	w = doReq("GET", "/cli/v1/canvases/"+boardID+"/exports/"+expResp.Data.ID+"/content", nil, "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "video/mp4", w.Header().Get("Content-Type"))
	require.Contains(t, w.Body.String(), "ftypisom")

	// Cross-tenant access to completed export is blocked with 404
	auth.mu.Lock()
	auth.userID = 8
	auth.mu.Unlock()
	w = doReq("GET", "/cli/v1/canvases/"+boardID+"/exports/"+expResp.Data.ID+"/content", nil, "")
	require.Equal(t, http.StatusNotFound, w.Code)
}
