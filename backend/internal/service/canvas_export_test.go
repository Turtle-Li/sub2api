package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type memOverlayStore struct {
	mu    sync.Mutex
	items map[string]*CanvasOverlayAsset
}

func newMemOverlayStore() *memOverlayStore {
	return &memOverlayStore{items: make(map[string]*CanvasOverlayAsset)}
}

func (s *memOverlayStore) Create(_ context.Context, a *CanvasOverlayAsset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *a
	s.items[a.ID] = &cp
	return nil
}

func (s *memOverlayStore) ListForUser(_ context.Context, userID int64, _ int) ([]*CanvasOverlayAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*CanvasOverlayAsset, 0)
	for _, a := range s.items {
		if a.UserID == userID {
			cp := *a
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (s *memOverlayStore) GetByIDForUser(_ context.Context, userID int64, id string) (*CanvasOverlayAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[id]
	if !ok || a.UserID != userID {
		return nil, nil
	}
	cp := *a
	return &cp, nil
}

func (s *memOverlayStore) DeleteForUser(_ context.Context, userID int64, id string) (*CanvasOverlayAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.items[id]
	if !ok || a.UserID != userID {
		return nil, nil
	}
	delete(s.items, id)
	cp := *a
	return &cp, nil
}

type memExportStore struct {
	mu   sync.Mutex
	jobs map[string]*CanvasExportJob
}

func newMemExportStore() *memExportStore {
	return &memExportStore{jobs: make(map[string]*CanvasExportJob)}
}

func (s *memExportStore) Create(_ context.Context, j *CanvasExportJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *j
	s.jobs[j.ID] = &cp
	return nil
}

func (s *memExportStore) CountActiveForUser(_ context.Context, userID int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, j := range s.jobs {
		if j.UserID == userID && (j.Status == CanvasExportStatusQueued || j.Status == CanvasExportStatusRunning) {
			n++
		}
	}
	return n, nil
}

func (s *memExportStore) GetByIDForUser(_ context.Context, userID int64, boardID, exportID string) (*CanvasExportJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[exportID]
	if !ok || j.UserID != userID || j.BoardID != boardID {
		return nil, nil
	}
	cp := *j
	return &cp, nil
}

func (s *memExportStore) ListForBoard(_ context.Context, userID int64, boardID string, _ int) ([]*CanvasExportJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*CanvasExportJob, 0)
	for _, j := range s.jobs {
		if j.UserID == userID && j.BoardID == boardID {
			cp := *j
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (s *memExportStore) UpdateProgress(_ context.Context, userID int64, exportID, status string, progressPct int, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j, ok := s.jobs[exportID]; ok && j.UserID == userID && (j.Status == CanvasExportStatusQueued || j.Status == CanvasExportStatusRunning) {
		j.Status = status
		if progressPct >= 0 {
			j.ProgressPct = progressPct
		}
		j.ErrorMessage = errMsg
		j.UpdatedAt = time.Now().UTC()
	}
	return nil
}

func (s *memExportStore) Complete(_ context.Context, userID int64, exportID, outputKey string, durationMS int, byteSize int64, completedAt, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[exportID]
	if !ok || j.UserID != userID || (j.Status != CanvasExportStatusQueued && j.Status != CanvasExportStatusRunning) {
		return ErrCanvasExportNotFound
	}
	j.Status = CanvasExportStatusCompleted
	j.ProgressPct = 100
	j.OutputStorageKey = outputKey
	j.DurationMS = durationMS
	j.ByteSize = byteSize
	j.CompletedAt = &completedAt
	j.ExpiresAt = &expiresAt
	j.UpdatedAt = completedAt
	return nil
}

type memExportBlobStore struct {
	mu    sync.Mutex
	files map[string][]byte
	mimes map[string]string
}

func newMemExportBlobStore() *memExportBlobStore {
	return &memExportBlobStore{files: make(map[string][]byte), mimes: make(map[string]string)}
}

func (b *memExportBlobStore) Put(_ context.Context, key, contentType string, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[key] = append([]byte(nil), data...)
	b.mimes[key] = contentType
	return nil
}

func (b *memExportBlobStore) PutFile(_ context.Context, key, contentType, localPath string) (int64, error) {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return 0, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[key] = data
	b.mimes[key] = contentType
	return int64(len(data)), nil
}

func (b *memExportBlobStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, ok := b.files[key]
	if !ok {
		return nil, 0, "", os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), int64(len(raw)), b.mimes[key], nil
}

func (b *memExportBlobStore) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.files, key)
	delete(b.mimes, key)
	return nil
}

type stubCanvasStoreForExport struct {
	board CreativeCanvas
	owner int64
	jobs  []VideoStudioJob
}

func (s *stubCanvasStoreForExport) List(context.Context, int64) ([]CanvasSummary, error) {
	return nil, nil
}
func (s *stubCanvasStoreForExport) Create(context.Context, int64, CanvasCreate) (CreativeCanvas, error) {
	return s.board, nil
}
func (s *stubCanvasStoreForExport) Duplicate(context.Context, int64, string, string) (CreativeCanvas, error) {
	return s.board, nil
}
func (s *stubCanvasStoreForExport) Get(_ context.Context, u int64, id string) (CreativeCanvas, error) {
	if u != s.owner || id != s.board.ID {
		return CreativeCanvas{}, ErrCanvasNotFound
	}
	return s.board, nil
}
func (s *stubCanvasStoreForExport) Save(context.Context, int64, string, CanvasUpdate) error {
	return nil
}
func (s *stubCanvasStoreForExport) Remove(context.Context, int64, string, int64) error { return nil }
func (s *stubCanvasStoreForExport) Bind(context.Context, int64, string, string, string, int64, int) error {
	return nil
}
func (s *stubCanvasStoreForExport) ResolveImages(context.Context, int64, []CanvasImage) (map[CanvasImage]bool, error) {
	return nil, nil
}
func (s *stubCanvasStoreForExport) ReadJobs(_ context.Context, u int64, ids []string) ([]VideoStudioJob, error) {
	if u != s.owner {
		return nil, nil
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []VideoStudioJob
	for _, j := range s.jobs {
		if want[j.ID] {
			out = append(out, j)
		}
	}
	return out, nil
}

func TestCanvasExportOverlayIsolationAndRemoteHMACFlow(t *testing.T) {
	ctx := context.Background()
	boardID := uuid.NewString()
	videoID := uuid.NewString()
	now := time.Now().UTC()

	// Spin up a mock remote sub2-media-render node enforcing HMAC-SHA256 verification.
	const sharedSecret = "sv-remote-secret-2026"
	var verifiedSpec bool
	remoteNode := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/render", r.URL.Path)
		require.NoError(t, r.ParseMultipartForm(16<<20))
		specBytes := []byte(r.FormValue("spec"))
		require.Positive(t, r.ContentLength)
		ok := canvasrender.VerifyPayload(
			sharedSecret,
			r.Header.Get(canvasrender.HeaderTimestamp),
			r.Header.Get(canvasrender.HeaderSignature),
			specBytes,
			time.Now(),
		)
		require.True(t, ok, "remote renderer must receive valid HMAC signature")
		verifiedSpec = true
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set(canvasrender.HeaderDurationMS, "4200")
		_, _ = w.Write([]byte("FAKE-MP4-BYTES-FROM-SILICON-VALLEY"))
	}))
	defer remoteNode.Close()

	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	cfg.Gateway.CanvasExport = config.CanvasExportConfig{
		Enabled:      true,
		Mode:         "remote",
		RemoteURL:    remoteNode.URL,
		RemoteSecret: sharedSecret,
	}

	overlays := newMemOverlayStore()
	exports := newMemExportStore()
	blobs := newMemExportBlobStore()
	cStore := &stubCanvasStoreForExport{
		owner: 101,
		board: CreativeCanvas{CanvasSummary: CanvasSummary{ID: boardID, Title: "夜景短片"}},
		jobs: []VideoStudioJob{
			{ID: videoID, UserID: 101, Status: "completed", CreatedAt: now},
		},
	}

	svc := NewCanvasExportService(overlays, exports, blobs, cStore, nil, nil, cfg)
	require.Equal(t, "remote", svc.RendererMode())
	svc.SetVideoFetcher(func(_ context.Context, _ int64, _ VideoStudioJob) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader([]byte("RAW-CLIP-MP4"))), nil
	})

	// Upload PNG overlay for user 101 & verify cross-tenant isolation.
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	img.Set(0, 0, color.NRGBA{R: 10, G: 200, B: 180, A: 255})
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, img))
	ov, err := svc.UploadOverlay(ctx, 101, "品牌 Logo", pngBuf.Bytes())
	require.NoError(t, err)
	require.Equal(t, "image/png", ov.MimeType)

	// User 202 cannot read or delete user 101's overlay.
	_, _, _, _, err = svc.OpenOverlayContent(ctx, 202, ov.ID)
	require.ErrorIs(t, err, ErrCanvasOverlayNotFound)
	require.ErrorIs(t, svc.DeleteOverlay(ctx, 202, ov.ID), ErrCanvasOverlayNotFound)

	// Submit export using remote Silicon Valley renderer.
	job, err := svc.SubmitExport(ctx, 101, boardID, CanvasExportCreateRequest{
		Assembly: CanvasAssemblySpec{
			AspectRatio: "16:9",
			Resolution:  "720p",
			Clips:       []CanvasAssemblyClip{{VideoID: videoID, Enabled: true, VideoVolume: 1}},
			BGM:         &CanvasAssemblyBGM{PresetID: "cinematic-horizon", Volume: 0.25, Loop: true},
			Overlays:    []CanvasAssemblyOverlay{{OverlayID: ov.ID, Position: "top-right", ScalePct: 12, Opacity: 0.9, Timing: "all"}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "remote", job.RendererMode)

	// Poll until async worker finishes.
	var finalJob *CanvasExportJob
	require.Eventually(t, func() bool {
		j, gErr := svc.GetExport(ctx, 101, boardID, job.ID)
		if gErr != nil || j == nil {
			return false
		}
		finalJob = j
		return j.Status == CanvasExportStatusCompleted || j.Status == CanvasExportStatusFailed
	}, 5*time.Second, 30*time.Millisecond)

	require.Equal(t, CanvasExportStatusCompleted, finalJob.Status, finalJob.ErrorMessage)
	require.True(t, verifiedSpec)
	require.Equal(t, 4200, finalJob.DurationMS)

	// Owner can open MP4 content; foreign user gets NotFound.
	_, rc, size, err := svc.OpenExportContent(ctx, 101, boardID, job.ID)
	require.NoError(t, err)
	content, err := io.ReadAll(rc)
	_ = rc.Close()
	require.NoError(t, err)
	require.Equal(t, int64(len(content)), size)
	require.Equal(t, "FAKE-MP4-BYTES-FROM-SILICON-VALLEY", string(content))

	_, _, _, err = svc.OpenExportContent(ctx, 202, boardID, job.ID)
	require.ErrorIs(t, err, ErrCanvasExportNotFound)
}

func TestCanvasExportRemoteUploadLimitBeforeRequest(t *testing.T) {
	var calls atomic.Int32
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected upload", http.StatusBadRequest)
	}))
	defer node.Close()
	dir := t.TempDir()
	var plan canvasrender.RenderPlan
	for _, name := range []string{"first.mp4", "second.mp4", "third.mp4"} {
		filename := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(filename, nil, 0600))
		require.NoError(t, os.Truncate(filename, 90<<20))
		plan.Clips = append(plan.Clips, canvasrender.RenderClip{VideoFile: name})
	}
	renderer := &RemoteCanvasExportRenderer{BaseURL: node.URL, Secret: "test"}
	for _, lastSize := range []int64{90 << 20, (76 << 20) - 1} {
		require.NoError(t, os.Truncate(filepath.Join(dir, "third.mp4"), lastSize))
		_, err := renderer.Render(context.Background(), dir, plan, nil)
		require.ErrorContains(t, err, "256 MiB")
		require.Zero(t, calls.Load())
	}
}
