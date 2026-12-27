package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/google/uuid"
)

const (
	CanvasExportStatusQueued    = "queued"
	CanvasExportStatusRunning   = "running"
	CanvasExportStatusCompleted = "completed"
	CanvasExportStatusFailed    = "failed"
	CanvasExportStatusCanceled  = "canceled"

	CanvasExportMaxVideoBytes = 120 << 20 // 120 MiB safety bound per input clip
	CanvasExportMaxOutputSize = 256 << 20 // 256 MiB max output MP4
	CanvasExportDefaultRetain = 7 * 24 * time.Hour
)

var (
	ErrCanvasExportDisabled    = errors.New("成片合成导出功能暂未开启")
	ErrCanvasExportNotFound    = errors.New("导出任务不存在或不可访问")
	ErrCanvasExportBusy        = errors.New("您已有正在进行的合成导出任务，请等待当前任务完成后再提交")
	ErrCanvasExportInvalid     = errors.New("导出配置无效，请至少选择一个已完成的视频镜头")
	ErrCanvasExportAssetDenied = errors.New("所选视频、配音或 Logo 素材不可用或不属于当前账号")
	ErrCanvasOverlayNotFound   = errors.New("贴片 Logo 不存在或不可访问")
	ErrCanvasOverlayLimit      = errors.New("最多保存 30 个 Logo / 图标素材，请删除旧素材后再上传")
)

type CanvasOverlayAsset struct {
	ID         string    `json:"id"`
	UserID     int64     `json:"-"`
	Title      string    `json:"title"`
	MimeType   string    `json:"mime_type"`
	Width      int       `json:"width"`
	Height     int       `json:"height"`
	ByteSize   int64     `json:"byte_size"`
	StorageKey string    `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
}

type CanvasExportJob struct {
	ID               string              `json:"id"`
	UserID           int64               `json:"-"`
	BoardID          string              `json:"board_id"`
	Status           string              `json:"status"`
	ProgressPct      int                 `json:"progress_pct"`
	Title            string              `json:"title"`
	AspectRatio      string              `json:"aspect_ratio"`
	Resolution       string              `json:"resolution"`
	RendererMode     string              `json:"renderer_mode"`
	SpecSnapshot     *CanvasAssemblySpec `json:"spec_snapshot,omitempty"`
	DurationMS       int                 `json:"duration_ms"`
	ByteSize         int64               `json:"byte_size"`
	OutputStorageKey string              `json:"-"`
	ErrorMessage     string              `json:"error_message,omitempty"`
	CreatedAt        time.Time           `json:"created_at"`
	UpdatedAt        time.Time           `json:"updated_at"`
	CompletedAt      *time.Time          `json:"completed_at,omitempty"`
	ExpiresAt        *time.Time          `json:"expires_at,omitempty"`
}

type CanvasOverlayStore interface {
	Create(ctx context.Context, asset *CanvasOverlayAsset) error
	ListForUser(ctx context.Context, userID int64, limit int) ([]*CanvasOverlayAsset, error)
	GetByIDForUser(ctx context.Context, userID int64, id string) (*CanvasOverlayAsset, error)
	DeleteForUser(ctx context.Context, userID int64, id string) (*CanvasOverlayAsset, error)
}

type CanvasExportStore interface {
	Create(ctx context.Context, job *CanvasExportJob) error
	CountActiveForUser(ctx context.Context, userID int64) (int, error)
	GetByIDForUser(ctx context.Context, userID int64, boardID, exportID string) (*CanvasExportJob, error)
	ListForBoard(ctx context.Context, userID int64, boardID string, limit int) ([]*CanvasExportJob, error)
	UpdateProgress(ctx context.Context, userID int64, exportID, status string, progressPct int, errMsg string) error
	Complete(ctx context.Context, userID int64, exportID, outputKey string, durationMS int, byteSize int64, completedAt, expiresAt time.Time) error
}

// CanvasExportBlobStore shares the same object/local binary abstraction as CanvasAudioBlobStore.
type CanvasExportBlobStore interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	PutFile(ctx context.Context, key, contentType, localPath string) (int64, error)
	Open(ctx context.Context, key string) (io.ReadCloser, int64, string, error)
	Delete(ctx context.Context, key string) error
}

// CanvasExportVideoFetcher reads a user-owned completed VideoStudioJob video stream.
type CanvasExportVideoFetcher func(ctx context.Context, userID int64, job VideoStudioJob) (io.ReadCloser, error)

// CanvasExportRenderer abstracts local FFmpeg vs remote dedicated render node execution.
type CanvasExportRenderer interface {
	Mode() string
	Render(ctx context.Context, workDir string, plan canvasrender.RenderPlan, onProgress func(int)) (canvasrender.RenderResult, error)
}

type LocalCanvasExportRenderer struct {
	Threads  int
	FontPath string
	Timeout  time.Duration
}

func (r *LocalCanvasExportRenderer) Mode() string { return "local" }

func (r *LocalCanvasExportRenderer) Render(ctx context.Context, workDir string, plan canvasrender.RenderPlan, onProgress func(int)) (canvasrender.RenderResult, error) {
	return canvasrender.Execute(ctx, workDir, plan, canvasrender.ExecuteOptions{
		Threads:     r.Threads,
		FontPath:    r.FontPath,
		Timeout:     r.Timeout,
		ProgressLog: onProgress,
	})
}

var errCanvasUploadTooLarge = fmt.Errorf("导出素材和渲染参数总大小超过 %d MiB 上限，请减少片段或压缩素材后重试", canvasrender.MaxRemoteUploadBytes>>20)

// RemoteCanvasExportRenderer pushes the staged inputs + HMAC-signed RenderPlan to an isolated
// sub2-media-render container (e.g. Silicon Valley 2C4G) and streams back the rendered MP4.
type RemoteCanvasExportRenderer struct {
	BaseURL    string
	Secret     string
	Timeout    time.Duration
	HTTPClient *http.Client
}

func (r *RemoteCanvasExportRenderer) Mode() string { return "remote" }

func (r *RemoteCanvasExportRenderer) Render(ctx context.Context, workDir string, plan canvasrender.RenderPlan, onProgress func(int)) (canvasrender.RenderResult, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(r.BaseURL), "/") + "/render"
	if strings.TrimSpace(r.BaseURL) == "" || strings.TrimSpace(r.Secret) == "" {
		return canvasrender.RenderResult{}, errors.New("remote media-render url or secret is not configured")
	}
	specBytes, err := json.Marshal(plan)
	if err != nil {
		return canvasrender.RenderResult{}, err
	}
	referencedFiles := collectPlanFiles(plan)

	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout+20*time.Second)
	defer cancel()

	// Stream multipart payload via io.Pipe so large video inputs don't double-buffer in RAM on Core.
	// Build the HTTP request BEFORE spawning the writer goroutine so malformed URLs never leak the pipe.
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	defer func() {
		_ = pr.Close()
		_ = pw.Close()
	}()
	overhead, err := canvasrender.RemoteMultipartOverhead(mw.Boundary(), referencedFiles)
	if err != nil {
		return canvasrender.RenderResult{}, err
	}
	total := overhead + int64(len(specBytes))
	for _, rel := range referencedFiles {
		info, err := os.Stat(filepath.Join(workDir, rel))
		if err != nil {
			return canvasrender.RenderResult{}, err
		}
		if info.Size() > canvasrender.MaxRemoteUploadBytes-total {
			return canvasrender.RenderResult{}, errCanvasUploadTooLarge
		}
		total += info.Size()
	}
	if total > canvasrender.MaxRemoteUploadBytes {
		return canvasrender.RenderResult{}, errCanvasUploadTooLarge
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, pr)
	if err != nil {
		return canvasrender.RenderResult{}, err
	}
	req.ContentLength = total
	req.Header.Set("Content-Type", mw.FormDataContentType())
	ts, sig := canvasrender.SignPayload(r.Secret, time.Now(), specBytes)
	req.Header.Set(canvasrender.HeaderTimestamp, ts)
	req.Header.Set(canvasrender.HeaderSignature, sig)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		if wErr := mw.WriteField("spec", string(specBytes)); wErr != nil {
			_ = pw.CloseWithError(wErr)
			return
		}
		for _, rel := range referencedFiles {
			f, openErr := os.Open(filepath.Join(workDir, rel))
			if openErr != nil {
				_ = pw.CloseWithError(openErr)
				return
			}
			part, partErr := mw.CreateFormFile("file", rel)
			if partErr != nil {
				_ = f.Close()
				_ = pw.CloseWithError(partErr)
				return
			}
			_, copyErr := io.Copy(part, f)
			_ = f.Close()
			if copyErr != nil {
				_ = pw.CloseWithError(copyErr)
				return
			}
		}
		if closeErr := mw.Close(); closeErr != nil {
			_ = pw.CloseWithError(closeErr)
			return
		}
		_ = pw.Close()
	}()
	defer func() {
		_ = pr.Close()
		<-writerDone
	}()

	if onProgress != nil {
		onProgress(35)
	}
	client := r.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: timeout + 25*time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return canvasrender.RenderResult{}, fmt.Errorf("remote media-render request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(errBody))
		if msg == "" {
			msg = fmt.Sprintf("remote renderer returned HTTP %d", resp.StatusCode)
		}
		return canvasrender.RenderResult{}, errors.New(msg)
	}

	if onProgress != nil {
		onProgress(85)
	}
	outPath := filepath.Join(workDir, "output.mp4")
	outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return canvasrender.RenderResult{}, err
	}
	written, copyErr := io.Copy(outFile, io.LimitReader(resp.Body, CanvasExportMaxOutputSize+1))
	closeErr := outFile.Close()
	if copyErr != nil || closeErr != nil {
		return canvasrender.RenderResult{}, fmt.Errorf("save remote mp4: %w", errors.Join(copyErr, closeErr))
	}
	if written == 0 || written > CanvasExportMaxOutputSize {
		return canvasrender.RenderResult{}, errors.New("remote renderer returned invalid mp4 size")
	}
	durationMS, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get(canvasrender.HeaderDurationMS)))
	if onProgress != nil {
		onProgress(95)
	}
	return canvasrender.RenderResult{
		OutputPath: outPath,
		DurationMS: durationMS,
		ByteSize:   written,
	}, nil
}

func collectPlanFiles(plan canvasrender.RenderPlan) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(name string) {
		n := strings.TrimSpace(name)
		if n == "" {
			return
		}
		if _, ok := seen[n]; ok {
			return
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	for _, c := range plan.Clips {
		add(c.VideoFile)
		add(c.VoiceoverFile)
	}
	if plan.BGM != nil {
		add(plan.BGM.AudioFile)
	}
	for _, ov := range plan.Overlays {
		add(ov.ImageFile)
	}
	if plan.OutroCard != nil && plan.OutroCard.Enabled {
		add(plan.OutroCard.ImageFile)
	}
	return out
}

type CanvasExportService struct {
	overlays     CanvasOverlayStore
	exports      CanvasExportStore
	blobs        CanvasExportBlobStore
	canvasStore  CreativeCanvasStore
	audioService *AudioStudioService
	openAI       *OpenAIGatewayService
	cfg          *config.Config

	mu           sync.RWMutex
	renderer     CanvasExportRenderer
	videoFetcher CanvasExportVideoFetcher
	sem          chan struct{}
}

func NewCanvasExportService(
	overlays CanvasOverlayStore,
	exports CanvasExportStore,
	blobs CanvasExportBlobStore,
	canvasStore CreativeCanvasStore,
	audioService *AudioStudioService,
	openAI *OpenAIGatewayService,
	cfg *config.Config,
) *CanvasExportService {
	maxConc := 1
	timeout := 180 * time.Second
	fontPath := ""
	mode := "auto"
	remoteURL := ""
	remoteSecret := ""
	if cfg != nil {
		ec := cfg.Gateway.CanvasExport
		if ec.MaxConcurrency > 0 && ec.MaxConcurrency <= 4 {
			maxConc = ec.MaxConcurrency
		}
		if ec.TimeoutSeconds > 0 {
			timeout = time.Duration(ec.TimeoutSeconds) * time.Second
		}
		fontPath = ec.FontPath
		mode = strings.ToLower(strings.TrimSpace(ec.Mode))
		remoteURL = strings.TrimSpace(ec.RemoteURL)
		remoteSecret = strings.TrimSpace(ec.RemoteSecret)
	}
	var renderer CanvasExportRenderer
	if mode == "remote" || (mode != "local" && remoteURL != "") {
		renderer = &RemoteCanvasExportRenderer{
			BaseURL: remoteURL,
			Secret:  remoteSecret,
			Timeout: timeout,
		}
	} else {
		renderer = &LocalCanvasExportRenderer{
			Threads:  2,
			FontPath: fontPath,
			Timeout:  timeout,
		}
	}
	return &CanvasExportService{
		overlays:     overlays,
		exports:      exports,
		blobs:        blobs,
		canvasStore:  canvasStore,
		audioService: audioService,
		openAI:       openAI,
		cfg:          cfg,
		renderer:     renderer,
		sem:          make(chan struct{}, maxConc),
	}
}

func (s *CanvasExportService) SetRenderer(r CanvasExportRenderer) {
	if s == nil || r == nil {
		return
	}
	s.mu.Lock()
	s.renderer = r
	s.mu.Unlock()
}

func (s *CanvasExportService) SetVideoFetcher(fn CanvasExportVideoFetcher) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.videoFetcher = fn
	s.mu.Unlock()
}

func (s *CanvasExportService) RendererMode() string {
	if s == nil {
		return "local"
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.renderer == nil {
		return "local"
	}
	return s.renderer.Mode()
}

func (s *CanvasExportService) Enabled() bool {
	if s == nil || s.cfg == nil {
		return false
	}
	if !s.cfg.Gateway.CreativeCanvasEnabled {
		return false
	}
	// If CanvasExport.Enabled is explicitly set, honor it; otherwise allow when creative canvas is enabled
	// and either a remote URL is configured or local mode is permitted.
	return s.cfg.Gateway.CanvasExport.Enabled || s.cfg.Gateway.CanvasExport.RemoteURL != ""
}

func (s *CanvasExportService) PresetBGMTracks() []AudioStudioPresetTrack {
	out := make([]AudioStudioPresetTrack, 0, len(canvasrender.BuiltinPresetBGMs))
	for _, p := range canvasrender.BuiltinPresetBGMs {
		out = append(out, AudioStudioPresetTrack{
			ID:         p.ID,
			Title:      p.Title,
			Mood:       p.Mood,
			DurationMS: p.DurationMS,
			PreviewURL: "/api/v1/audio-studio/presets/" + p.ID + "/content",
		})
	}
	return out
}

func (s *CanvasExportService) LoadPresetBGM(presetID string) ([]byte, string, canvasrender.PresetBGMInfo, bool) {
	dir := ""
	if s != nil && s.cfg != nil {
		dir = s.cfg.Gateway.CanvasExport.PresetBGMDir
	}
	return canvasrender.LoadPresetBGMBytes(dir, presetID)
}

// =============================================================================
// Overlay CRUD (Logo / Icon assets)
// =============================================================================

func (s *CanvasExportService) UploadOverlay(ctx context.Context, userID int64, title string, data []byte) (*CanvasOverlayAsset, error) {
	if s == nil || s.overlays == nil || s.blobs == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 || len(data) == 0 {
		return nil, ErrCanvasExportInvalid
	}
	existing, err := s.overlays.ListForUser(ctx, userID, 31)
	if err != nil {
		return nil, err
	}
	if len(existing) >= 30 {
		return nil, ErrCanvasOverlayLimit
	}
	inspected, err := canvasrender.InspectOverlayImage(data)
	if err != nil {
		return nil, err
	}
	assetID := uuid.NewString()
	key := path.Join("canvas-overlays", strconv.FormatInt(userID, 10), assetID+"."+inspected.Ext)
	if err := s.blobs.Put(ctx, key, inspected.MimeType, data); err != nil {
		return nil, err
	}
	cleanTitle := sanitizeAudioTitle(title, "upload")
	if len([]rune(cleanTitle)) > 120 {
		cleanTitle = string([]rune(cleanTitle)[:120])
	}
	asset := &CanvasOverlayAsset{
		ID:         assetID,
		UserID:     userID,
		Title:      cleanTitle,
		MimeType:   inspected.MimeType,
		Width:      inspected.Width,
		Height:     inspected.Height,
		ByteSize:   int64(len(data)),
		StorageKey: key,
		CreatedAt:  time.Now().UTC(),
	}
	if err := s.overlays.Create(ctx, asset); err != nil {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
		return nil, err
	}
	return asset, nil
}

func (s *CanvasExportService) ListOverlays(ctx context.Context, userID int64) ([]*CanvasOverlayAsset, error) {
	if s == nil || s.overlays == nil {
		return nil, ErrAudioStorageUnavailable
	}
	return s.overlays.ListForUser(ctx, userID, 50)
}

func (s *CanvasExportService) OpenOverlayContent(ctx context.Context, userID int64, overlayID string) (*CanvasOverlayAsset, io.ReadCloser, int64, string, error) {
	if s == nil || s.overlays == nil || s.blobs == nil {
		return nil, nil, 0, "", ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(overlayID) {
		return nil, nil, 0, "", ErrCanvasOverlayNotFound
	}
	asset, err := s.overlays.GetByIDForUser(ctx, userID, overlayID)
	if err != nil {
		return nil, nil, 0, "", err
	}
	if asset == nil {
		return nil, nil, 0, "", ErrCanvasOverlayNotFound
	}
	rc, size, ct, err := s.blobs.Open(ctx, asset.StorageKey)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, 0, "", ErrCanvasOverlayNotFound
		}
		return nil, nil, 0, "", err
	}
	if ct == "" {
		ct = asset.MimeType
	}
	if size <= 0 {
		size = asset.ByteSize
	}
	return asset, rc, size, ct, nil
}

func (s *CanvasExportService) DeleteOverlay(ctx context.Context, userID int64, overlayID string) error {
	if s == nil || s.overlays == nil {
		return ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(overlayID) {
		return ErrCanvasOverlayNotFound
	}
	deleted, err := s.overlays.DeleteForUser(ctx, userID, overlayID)
	if err != nil {
		return err
	}
	if deleted == nil {
		return ErrCanvasOverlayNotFound
	}
	if s.blobs != nil && deleted.StorageKey != "" {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), deleted.StorageKey)
	}
	return nil
}

// =============================================================================
// Export Job Submission & Async Worker Execution
// =============================================================================

type CanvasExportCreateRequest struct {
	Title    string             `json:"title,omitempty"`
	Assembly CanvasAssemblySpec `json:"assembly"`
}

func (s *CanvasExportService) SubmitExport(ctx context.Context, userID int64, boardID string, req CanvasExportCreateRequest) (*CanvasExportJob, error) {
	if s == nil || s.exports == nil || s.blobs == nil || s.canvasStore == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(boardID) {
		return nil, ErrCanvasNotFound
	}
	if err := req.Assembly.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrCanvasExportInvalid, err.Error())
	}

	// Verify board ownership.
	board, err := s.canvasStore.Get(ctx, userID, boardID)
	if err != nil {
		return nil, err
	}

	// Enforce per-user active export limit = 1 (also reaps expired leases in repo).
	active, err := s.exports.CountActiveForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, ErrCanvasExportBusy
	}

	// Collect enabled clips and verify every referenced video/audio/overlay belongs to userID.
	enabledClips := make([]CanvasAssemblyClip, 0, len(req.Assembly.Clips))
	videoIDs := make([]string, 0, len(req.Assembly.Clips))
	var climaxShot *int
	for i, clip := range req.Assembly.Clips {
		if !clip.Enabled {
			continue
		}
		vid := strings.TrimSpace(clip.VideoID)
		if vid == "" {
			vid = strings.TrimSpace(clip.TakeID)
		}
		if !CanvasID(vid) {
			return nil, fmt.Errorf("%w: assembly.clips[%d] 缺少合法的 video_id 或 take_id UUID", ErrCanvasExportInvalid, i)
		}
		clip.VideoID = vid
		if req.Assembly.ClimaxShotIndex != nil && i == *req.Assembly.ClimaxShotIndex {
			index := len(enabledClips)
			climaxShot = &index
		}
		enabledClips = append(enabledClips, clip)
		videoIDs = append(videoIDs, vid)
	}
	if len(enabledClips) == 0 || len(enabledClips) > CanvasAssemblyMaxClips {
		return nil, ErrCanvasExportInvalid
	}

	if req.Assembly.AlignClimax {
		switch {
		case climaxShot == nil:
			return nil, fmt.Errorf("%w: 开启 align_climax 时 climax_shot_index 必须指向已启用的镜头", ErrCanvasExportInvalid)
		case req.Assembly.BGM == nil || req.Assembly.BGM.AudioID == "" || req.Assembly.BGM.PresetID != "":
			return nil, fmt.Errorf("%w: 开启 align_climax 时必须使用带能量分析的自有 BGM audio_id（不支持 preset_id）", ErrCanvasExportInvalid)
		case req.Assembly.BGM.StartOffsetMS != 0:
			return nil, fmt.Errorf("%w: align_climax 与显式 bgm.start_offset_ms 不能同时设置", ErrCanvasExportInvalid)
		}
	}
	ownedJobs, err := s.canvasStore.ReadJobs(ctx, userID, videoIDs)
	if err != nil {
		return nil, err
	}
	jobMap := make(map[string]VideoStudioJob, len(ownedJobs))
	now := time.Now().UTC()
	for _, j := range ownedJobs {
		vis := j.Visible(now)
		if vis.Status == "completed" {
			jobMap[j.ID] = j
		}
	}
	for _, vid := range videoIDs {
		if _, ok := jobMap[vid]; !ok {
			return nil, ErrCanvasExportAssetDenied
		}
	}

	// Verify voiceover audio IDs & custom BGM audio ID belong to userID and are not expired.
	for _, clip := range enabledClips {
		if clip.VoiceoverAudioID != "" {
			if s.audioService == nil {
				return nil, ErrCanvasExportAssetDenied
			}
			a, aErr := s.audioService.GetAssetForUser(ctx, userID, clip.VoiceoverAudioID)
			if aErr != nil || a == nil || a.Status != CanvasAudioStatusCompleted || (a.ExpiresAt != nil && now.After(*a.ExpiresAt)) {
				return nil, ErrCanvasExportAssetDenied
			}
		}
	}
	if req.Assembly.BGM != nil {
		if req.Assembly.BGM.AudioID != "" {
			if s.audioService == nil {
				return nil, ErrCanvasExportAssetDenied
			}
			a, aErr := s.audioService.GetAssetForUser(ctx, userID, req.Assembly.BGM.AudioID)
			if aErr != nil || a == nil || a.Status != CanvasAudioStatusCompleted || (a.ExpiresAt != nil && now.After(*a.ExpiresAt)) {
				return nil, ErrCanvasExportAssetDenied
			}
			if req.Assembly.AlignClimax && !hasBGMEnergy(a.Metadata) {
				return nil, fmt.Errorf("%w: 所选 BGM 缺少能量曲线分析数据，无法开启 align_climax", ErrCanvasExportInvalid)
			}
		} else if req.Assembly.BGM.PresetID != "" {
			if _, ok := canvasrender.FindPresetBGM(req.Assembly.BGM.PresetID); !ok {
				return nil, fmt.Errorf("%w: 内置 BGM preset_id %q 不存在", ErrCanvasExportInvalid, req.Assembly.BGM.PresetID)
			}
		}
	}

	// Verify overlay IDs belong to userID.
	overlayMap := make(map[string]*CanvasOverlayAsset)
	checkOverlay := func(ovID string) error {
		if ovID == "" {
			return nil
		}
		if _, cached := overlayMap[ovID]; cached {
			return nil
		}
		if s.overlays == nil {
			return ErrCanvasExportAssetDenied
		}
		ov, ovErr := s.overlays.GetByIDForUser(ctx, userID, ovID)
		if ovErr != nil || ov == nil {
			return ErrCanvasExportAssetDenied
		}
		overlayMap[ovID] = ov
		return nil
	}
	for _, ov := range req.Assembly.Overlays {
		if err := checkOverlay(ov.OverlayID); err != nil {
			return nil, err
		}
	}
	if req.Assembly.OutroCard != nil && req.Assembly.OutroCard.Enabled && req.Assembly.OutroCard.OverlayID != "" {
		if err := checkOverlay(req.Assembly.OutroCard.OverlayID); err != nil {
			return nil, err
		}
	}

	specSnap := req.Assembly
	specSnap.Clips = enabledClips
	specSnap.ClimaxShotIndex = climaxShot
	if specSnap.AspectRatio == "" {
		specSnap.AspectRatio = "16:9"
	}
	if specSnap.Resolution == "" {
		specSnap.Resolution = "720p"
	}
	if specSnap.FitMode == "" {
		specSnap.FitMode = "cover"
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = board.Title + " · 成片导出"
	}
	title = sanitizeAudioTitle(title, "upload")

	job := &CanvasExportJob{
		ID:           uuid.NewString(),
		UserID:       userID,
		BoardID:      boardID,
		Status:       CanvasExportStatusQueued,
		ProgressPct:  5,
		Title:        title,
		AspectRatio:  specSnap.AspectRatio,
		Resolution:   specSnap.Resolution,
		RendererMode: s.RendererMode(),
		SpecSnapshot: &specSnap,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.exports.Create(ctx, job); err != nil {
		return nil, err
	}

	// Launch bounded async worker.
	go s.runExportJob(job, jobMap, overlayMap)
	return job, nil
}

type canvasExportLeaseRenewer interface {
	RenewLease(ctx context.Context, userID int64, exportID string) error
}

func (s *CanvasExportService) runExportJob(
	job *CanvasExportJob,
	videoJobs map[string]VideoStudioJob,
	overlayAssets map[string]*CanvasOverlayAsset,
) {
	// Keep the DB lease renewed while waiting for the semaphore or rendering so peer
	// blue/green instances never mistake a live export for an orphaned zombie.
	// Heartbeat ONLY renews lease_expires_at (never mutates status) and is stopped
	// synchronously before any terminal state write.
	hbCtx, hbCancel := context.WithCancel(context.Background())
	hbDone := make(chan struct{})
	var stopOnce sync.Once
	stopHeartbeat := func() {
		stopOnce.Do(func() {
			hbCancel()
			<-hbDone
		})
	}
	if renewer, ok := s.exports.(canvasExportLeaseRenewer); ok {
		go func() {
			defer close(hbDone)
			ticker := time.NewTicker(60 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-hbCtx.Done():
					return
				case <-ticker.C:
					pingCtx, pingCancel := context.WithTimeout(hbCtx, 5*time.Second)
					_ = renewer.RenewLease(pingCtx, job.UserID, job.ID)
					pingCancel()
				}
			}
		}()
	} else {
		close(hbDone)
	}
	defer stopHeartbeat()

	s.sem <- struct{}{}
	defer func() { <-s.sem }()

	timeout := 180 * time.Second
	retain := CanvasExportDefaultRetain
	if s.cfg != nil {
		if s.cfg.Gateway.CanvasExport.TimeoutSeconds > 0 {
			timeout = time.Duration(s.cfg.Gateway.CanvasExport.TimeoutSeconds) * time.Second
		}
		if s.cfg.Gateway.CanvasExport.RetentionDays > 0 {
			retain = time.Duration(s.cfg.Gateway.CanvasExport.RetentionDays) * 24 * time.Hour
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout+60*time.Second)
	defer cancel()

	fail := func(msg string) {
		stopHeartbeat()
		_ = s.exports.UpdateProgress(context.Background(), job.UserID, job.ID, CanvasExportStatusFailed, 0, msg)
	}
	_ = s.exports.UpdateProgress(ctx, job.UserID, job.ID, CanvasExportStatusRunning, 12, "")

	workDir, err := os.MkdirTemp("", "sub2-canvas-export-*")
	if err != nil {
		fail("无法创建临时工作目录")
		return
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	spec := job.SpecSnapshot
	plan := canvasrender.RenderPlan{
		JobID:       job.ID,
		AspectRatio: spec.AspectRatio,
		Resolution:  spec.Resolution,
		FitMode:     spec.FitMode,
		Clips:       make([]canvasrender.RenderClip, 0, len(spec.Clips)),
	}

	// 1. Stage video clips & per-clip TTS voiceovers.
	for i, clip := range spec.Clips {
		vJob := videoJobs[clip.VideoID]
		vFileName := fmt.Sprintf("clip_%d.mp4", i)
		if err := s.stageVideoClip(ctx, job.UserID, vJob, filepath.Join(workDir, vFileName)); err != nil {
			fail(fmt.Sprintf("第 %d 镜视频读取失败：%v", i+1, err))
			return
		}
		rc := canvasrender.RenderClip{
			VideoFile:       vFileName,
			TrimStartMS:     clip.TrimStartMS,
			TrimEndMS:       clip.TrimEndMS,
			VideoVolume:     clip.VideoVolume,
			Transition:      clip.Transition,
			TransitionMS:    clip.TransitionMS,
			VoiceoverVolume: clip.VoiceoverVolume,
		}
		if clip.VoiceoverAudioID != "" {
			voName := fmt.Sprintf("vo_%d.audio", i)
			if err := s.stageAudioAsset(ctx, job.UserID, clip.VoiceoverAudioID, filepath.Join(workDir, voName)); err != nil {
				fail(fmt.Sprintf("第 %d 镜配音读取失败：%v", i+1, err))
				return
			}
			rc.VoiceoverFile = voName
		}
		plan.Clips = append(plan.Clips, rc)
	}

	_ = s.exports.UpdateProgress(ctx, job.UserID, job.ID, CanvasExportStatusRunning, 25, "")

	// 2. Stage BGM (user audio_id or built-in preset_id).
	if spec.BGM != nil && (spec.BGM.AudioID != "" || spec.BGM.PresetID != "") {
		bgmName := "bgm.audio"
		var alignment *canvasrender.RenderBGMAlignment
		if spec.BGM.AudioID != "" {
			if spec.AlignClimax && spec.ClimaxShotIndex != nil {
				a, err := s.audioService.GetAssetForUser(ctx, job.UserID, spec.BGM.AudioID)
				if err != nil || a == nil || !hasBGMEnergy(a.Metadata) {
					fail("BGM 高潮点不可用")
					return
				}
				alignment = &canvasrender.RenderBGMAlignment{ClimaxShotIndex: *spec.ClimaxShotIndex, AudioClimaxMS: a.Metadata.ClimaxMS, EnergyCurve: a.Metadata.EnergyCurve}
			}
			if err := s.stageAudioAsset(ctx, job.UserID, spec.BGM.AudioID, filepath.Join(workDir, bgmName)); err != nil {
				fail("BGM 音频读取失败：" + err.Error())
				return
			}
		} else {
			bgmBytes, _, _, ok := s.LoadPresetBGM(spec.BGM.PresetID)
			if !ok {
				fail("内置 BGM 曲目不存在")
				return
			}
			bgmName = "bgm.wav"
			if err := os.WriteFile(filepath.Join(workDir, bgmName), bgmBytes, 0o600); err != nil {
				fail("写入内置 BGM 失败")
				return
			}
		}
		plan.BGM = &canvasrender.RenderBGM{
			StartOffsetMS: spec.BGM.StartOffsetMS,
			Alignment:     alignment,
			AudioFile:     bgmName,
			Volume:        spec.BGM.Volume,
			FadeInMS:      spec.BGM.FadeInMS,
			FadeOutMS:     spec.BGM.FadeOutMS,
			Loop:          spec.BGM.Loop,
			Ducking:       spec.BGM.Ducking,
		}
	}

	// 3. Stage Subtitles.
	if spec.Subtitles != nil && spec.Subtitles.Enabled && len(spec.Subtitles.Cues) > 0 {
		cues := make([]canvasrender.RenderSubtitleCue, 0, len(spec.Subtitles.Cues))
		for _, c := range spec.Subtitles.Cues {
			cues = append(cues, canvasrender.RenderSubtitleCue{StartMS: c.StartMS, EndMS: c.EndMS, Text: c.Text})
		}
		plan.Subtitles = &canvasrender.RenderSubtitles{
			Enabled: true,
			Style:   spec.Subtitles.Style,
			Cues:    cues,
		}
	}

	// 4. Stage Overlays & Outro Card Logo.
	stagedOverlays := make(map[string]string)
	stageOverlay := func(ovID string) (string, error) {
		if existing, ok := stagedOverlays[ovID]; ok {
			return existing, nil
		}
		ov := overlayAssets[ovID]
		if ov == nil {
			return "", ErrCanvasOverlayNotFound
		}
		ext := "png"
		switch ov.MimeType {
		case "image/webp":
			ext = "webp"
		case "image/jpeg":
			ext = "jpg"
		case "image/svg+xml":
			ext = "svg"
		}
		fname := fmt.Sprintf("overlay_%d.%s", len(stagedOverlays), ext)
		rc, _, _, err := s.blobs.Open(ctx, ov.StorageKey)
		if err != nil {
			return "", err
		}
		defer func() { _ = rc.Close() }()
		dst, err := os.OpenFile(filepath.Join(workDir, fname), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return "", err
		}
		_, copyErr := io.Copy(dst, io.LimitReader(rc, canvasrender.MaxOverlayBytes+1))
		closeErr := dst.Close()
		if copyErr != nil || closeErr != nil {
			return "", errors.Join(copyErr, closeErr)
		}
		stagedOverlays[ovID] = fname
		return fname, nil
	}

	for _, ov := range spec.Overlays {
		fname, err := stageOverlay(ov.OverlayID)
		if err != nil {
			fail("Logo 贴片读取失败：" + err.Error())
			return
		}
		plan.Overlays = append(plan.Overlays, canvasrender.RenderOverlay{
			ImageFile:  fname,
			Position:   ov.Position,
			MarginPct:  ov.MarginPct,
			ScalePct:   ov.ScalePct,
			Opacity:    ov.Opacity,
			Timing:     ov.Timing,
			StartMS:    ov.StartMS,
			EndMS:      ov.EndMS,
			DurationMS: ov.DurationMS,
		})
	}
	if spec.OutroCard != nil && spec.OutroCard.Enabled {
		outro := &canvasrender.RenderOutroCard{
			Enabled:    true,
			Title:      spec.OutroCard.Title,
			Subtitle:   spec.OutroCard.Subtitle,
			DurationMS: spec.OutroCard.DurationMS,
			BgColor:    spec.OutroCard.BgColor,
		}
		if spec.OutroCard.OverlayID != "" {
			fname, err := stageOverlay(spec.OutroCard.OverlayID)
			if err != nil {
				fail("片尾 Logo 读取失败：" + err.Error())
				return
			}
			outro.ImageFile = fname
		}
		plan.OutroCard = outro
	}

	// 5. Execute render via pluggable Remote (Silicon Valley) or Local renderer.
	s.mu.RLock()
	renderer := s.renderer
	s.mu.RUnlock()
	if renderer == nil {
		fail("渲染引擎未配置")
		return
	}

	res, err := renderer.Render(ctx, workDir, plan, func(pct int) {
		if pct > 25 && pct < 95 {
			_ = s.exports.UpdateProgress(ctx, job.UserID, job.ID, CanvasExportStatusRunning, pct, "")
		}
	})
	if err != nil {
		fail("合成渲染失败：" + err.Error())
		return
	}
	if res.ByteSize <= 0 || res.ByteSize > CanvasExportMaxOutputSize {
		fail(fmt.Sprintf("成片体积异常（%d 字节，上限 %d MiB）", res.ByteSize, CanvasExportMaxOutputSize>>20))
		return
	}

	// 6. Persist final MP4 to private blob store & mark job completed.
	outputKey := path.Join("canvas-exports", strconv.FormatInt(job.UserID, 10), job.ID+".mp4")
	size, err := s.blobs.PutFile(ctx, outputKey, "video/mp4", res.OutputPath)
	if err != nil {
		fail("保存成片失败：" + err.Error())
		return
	}
	if size <= 0 {
		size = res.ByteSize
	}
	completedAt := time.Now().UTC()
	expiresAt := completedAt.Add(retain)
	stopHeartbeat()
	if err := s.exports.Complete(ctx, job.UserID, job.ID, outputKey, res.DurationMS, size, completedAt, expiresAt); err != nil {
		// Only delete the uploaded MP4 when we know the DB row does not reference it.
		// On an ambiguous DB error (e.g. lost COMMIT ACK), re-check first and leave the
		// object intact if the re-check also fails, avoiding a completed row with a missing blob.
		if errors.Is(err, ErrCanvasExportNotFound) {
			_ = s.blobs.Delete(context.WithoutCancel(ctx), outputKey)
			fail("更新导出状态失败")
			return
		}
		lookupCtx, lookupCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		existing, lookupErr := s.exports.GetByIDForUser(lookupCtx, job.UserID, job.BoardID, job.ID)
		lookupCancel()
		if lookupErr == nil && existing != nil && existing.Status == CanvasExportStatusCompleted && existing.OutputStorageKey == outputKey {
			return
		}
		if lookupErr == nil && (existing == nil || existing.OutputStorageKey != outputKey) {
			_ = s.blobs.Delete(context.WithoutCancel(ctx), outputKey)
		}
		fail("更新导出状态失败")
	}
}

func (s *CanvasExportService) stageVideoClip(ctx context.Context, userID int64, vJob VideoStudioJob, dstPath string) error {
	var rc io.ReadCloser
	var err error
	s.mu.RLock()
	customFetcher := s.videoFetcher
	s.mu.RUnlock()

	if customFetcher != nil {
		rc, err = customFetcher(ctx, userID, vJob)
	} else if s.openAI != nil && vJob.MediaObjectKey != "" && vJob.MediaDeletedAt == nil && s.openAI.MediaCloudArchiveEnabled() {
		rc, _, _, err = s.openAI.OpenArchivedVideoStudioContent(ctx, vJob)
	} else {
		return errors.New("视频成片尚未完成归档或暂无可用读取通道，请稍后重试")
	}
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(rc, CanvasExportMaxVideoBytes+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		return errors.Join(copyErr, closeErr)
	}
	if n == 0 || n > CanvasExportMaxVideoBytes {
		return errors.New("视频文件大小超出限制")
	}
	return nil
}

func (s *CanvasExportService) stageAudioAsset(ctx context.Context, userID int64, audioID, dstPath string) error {
	if s.audioService == nil {
		return ErrAudioStorageUnavailable
	}
	_, rc, _, _, err := s.audioService.OpenAssetContent(ctx, userID, audioID)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, io.LimitReader(rc, AudioStudioMaxGeneratedBytes+1))
	closeErr := f.Close()
	return errors.Join(copyErr, closeErr)
}

func (s *CanvasExportService) ListExports(ctx context.Context, userID int64, boardID string) ([]*CanvasExportJob, error) {
	if s == nil || s.exports == nil || s.canvasStore == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(boardID) {
		return nil, ErrCanvasNotFound
	}
	if _, err := s.canvasStore.Get(ctx, userID, boardID); err != nil {
		return nil, err
	}
	return s.exports.ListForBoard(ctx, userID, boardID, 20)
}

func (s *CanvasExportService) GetExport(ctx context.Context, userID int64, boardID, exportID string) (*CanvasExportJob, error) {
	if s == nil || s.exports == nil {
		return nil, ErrAudioStorageUnavailable
	}
	if userID <= 0 || !CanvasID(boardID) || !CanvasID(exportID) {
		return nil, ErrCanvasExportNotFound
	}
	job, err := s.exports.GetByIDForUser(ctx, userID, boardID, exportID)
	if err != nil {
		return nil, err
	}
	if job == nil {
		return nil, ErrCanvasExportNotFound
	}
	return job, nil
}

func (s *CanvasExportService) OpenExportContent(ctx context.Context, userID int64, boardID, exportID string) (*CanvasExportJob, io.ReadCloser, int64, error) {
	if s == nil || s.exports == nil || s.blobs == nil {
		return nil, nil, 0, ErrAudioStorageUnavailable
	}
	job, err := s.GetExport(ctx, userID, boardID, exportID)
	if err != nil {
		return nil, nil, 0, err
	}
	if job.Status != CanvasExportStatusCompleted || strings.TrimSpace(job.OutputStorageKey) == "" {
		return nil, nil, 0, ErrCanvasExportNotFound
	}
	if job.ExpiresAt != nil && time.Now().UTC().After(*job.ExpiresAt) {
		return nil, nil, 0, ErrCanvasExportNotFound
	}
	rc, size, _, err := s.blobs.Open(ctx, job.OutputStorageKey)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, 0, ErrCanvasExportNotFound
		}
		return nil, nil, 0, err
	}
	if size <= 0 {
		size = job.ByteSize
	}
	return job, rc, size, nil
}

var _ = bytes.NewReader
