package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	canvasOverlayUploadMaxForm = canvasrender.MaxOverlayBytes + (512 << 10)
	canvasExportJSONBodyLimit  = 256 << 10
)

type CanvasExportHandler struct {
	svc *service.CanvasExportService
	cfg *config.Config
}

func NewCanvasExportHandler(svc *service.CanvasExportService, cfg *config.Config) *CanvasExportHandler {
	return &CanvasExportHandler{svc: svc, cfg: cfg}
}

func (h *CanvasExportHandler) requireUser(c *gin.Context) int64 {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return 0
	}
	if h == nil || h.cfg == nil || !h.cfg.Gateway.CreativeCanvasEnabled {
		response.NotFound(c, "画布功能暂未开启")
		return 0
	}
	return subject.UserID
}

func canvasExportErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrCanvasExportDisabled):
		response.Error(c, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, service.ErrCanvasExportBusy):
		response.Error(c, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrCanvasExportNotFound), errors.Is(err, service.ErrCanvasOverlayNotFound), errors.Is(err, service.ErrCanvasNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrCanvasExportInvalid), errors.Is(err, canvasrender.ErrUnsupportedOverlay), errors.Is(err, canvasrender.ErrUnsafeSVG):
		response.BadRequest(c, err.Error())
	case errors.Is(err, canvasrender.ErrOverlayTooLarge):
		response.Error(c, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, service.ErrCanvasExportAssetDenied), errors.Is(err, service.ErrCanvasOverlayLimit):
		response.Error(c, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, service.ErrAudioStorageUnavailable):
		response.Error(c, http.StatusServiceUnavailable, err.Error())
	default:
		response.Error(c, http.StatusInternalServerError, "成片合成服务异常，请稍后重试")
	}
}

// =============================================================================
// Logo / Icon Overlay Endpoints (/api/v1/creative-canvases/overlays*)
// =============================================================================

func (h *CanvasExportHandler) ListOverlays(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	items, err := h.svc.ListOverlays(c.Request.Context(), userID)
	if err != nil {
		canvasExportErr(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *CanvasExportHandler) UploadOverlay(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, canvasOverlayUploadMaxForm)
	if err := c.Request.ParseMultipartForm(4 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			response.Error(c, http.StatusRequestEntityTooLarge, "Logo 贴片不能超过 5MB")
			return
		}
		response.BadRequest(c, "请使用 multipart/form-data 上传 Logo 图片")
		return
	}
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		response.BadRequest(c, "缺少图片文件字段 file")
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, canvasrender.MaxOverlayBytes+1))
	if err != nil {
		response.BadRequest(c, "读取上传文件失败")
		return
	}
	if len(data) > canvasrender.MaxOverlayBytes {
		response.Error(c, http.StatusRequestEntityTooLarge, "Logo 贴片不能超过 5MB")
		return
	}
	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" && header != nil {
		title = strings.TrimSpace(header.Filename)
	}
	asset, err := h.svc.UploadOverlay(c.Request.Context(), userID, title, data)
	if err != nil {
		canvasExportErr(c, err)
		return
	}
	response.Success(c, asset)
}

func (h *CanvasExportHandler) OverlayContent(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	asset, rc, _, ct, err := h.svc.OpenOverlayContent(c.Request.Context(), userID, strings.TrimSpace(c.Param("overlay_id")))
	if err != nil {
		canvasExportErr(c, err)
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("X-Content-Type-Options", "nosniff")
	// Harden SVG delivery against script execution if opened directly in browser.
	if ct == "image/svg+xml" {
		c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	c.Header("Content-Type", ct)
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, asset.ID, asset.CreatedAt, rs)
		return
	}
	data, err := io.ReadAll(io.LimitReader(rc, canvasrender.MaxOverlayBytes+1))
	if err != nil {
		response.Error(c, http.StatusBadGateway, "读取贴片内容失败")
		return
	}
	http.ServeContent(c.Writer, c.Request, asset.ID, asset.CreatedAt, bytes.NewReader(data))
}

func (h *CanvasExportHandler) DeleteOverlay(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	id := strings.TrimSpace(c.Param("overlay_id"))
	if err := h.svc.DeleteOverlay(c.Request.Context(), userID, id); err != nil {
		canvasExportErr(c, err)
		return
	}
	response.Success(c, gin.H{"id": id, "deleted": true})
}

// =============================================================================
// Export Jobs Endpoints (/api/v1/creative-canvases/:id/exports*)
// =============================================================================

func (h *CanvasExportHandler) Capabilities(c *gin.Context) {
	if h.requireUser(c) == 0 {
		return
	}
	enabled := h.svc != nil && h.svc.Enabled()
	mode := "local"
	if h.svc != nil {
		mode = h.svc.RendererMode()
	}
	response.Success(c, gin.H{
		"enabled":            enabled,
		"renderer_mode":      mode,
		"max_clips":          service.CanvasAssemblyMaxClips,
		"max_overlays":       service.CanvasAssemblyMaxOverlays,
		"max_duration_sec":   service.CanvasAssemblyMaxDurationMS / 1000,
		"default_resolution": "720p",
		"preset_bgm_tracks":  h.presetTracks(),
	})
}

func (h *CanvasExportHandler) presetTracks() []service.AudioStudioPresetTrack {
	if h.svc == nil {
		return []service.AudioStudioPresetTrack{}
	}
	return h.svc.PresetBGMTracks()
}

func (h *CanvasExportHandler) CreateExport(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	if !h.svc.Enabled() {
		canvasExportErr(c, service.ErrCanvasExportDisabled)
		return
	}
	var req service.CanvasExportCreateRequest
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, canvasExportJSONBodyLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		response.BadRequest(c, "合成导出配置格式无效")
		return
	}
	job, err := h.svc.SubmitExport(c.Request.Context(), userID, strings.TrimSpace(c.Param("id")), req)
	if err != nil {
		canvasExportErr(c, err)
		return
	}
	response.Success(c, job)
}

func (h *CanvasExportHandler) ListExports(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	items, err := h.svc.ListExports(c.Request.Context(), userID, strings.TrimSpace(c.Param("id")))
	if err != nil {
		canvasExportErr(c, err)
		return
	}
	response.Success(c, gin.H{"items": items, "enabled": h.svc.Enabled(), "renderer_mode": h.svc.RendererMode()})
}

func (h *CanvasExportHandler) GetExport(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	job, err := h.svc.GetExport(c.Request.Context(), userID, strings.TrimSpace(c.Param("id")), strings.TrimSpace(c.Param("export_id")))
	if err != nil {
		canvasExportErr(c, err)
		return
	}
	response.Success(c, job)
}

func (h *CanvasExportHandler) ExportContent(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.svc == nil {
		canvasExportErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	job, rc, _, err := h.svc.OpenExportContent(c.Request.Context(), userID, strings.TrimSpace(c.Param("id")), strings.TrimSpace(c.Param("export_id")))
	if err != nil {
		canvasExportErr(c, err)
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", "video/mp4")
	if c.Query("download") == "1" {
		c.Header("Content-Disposition", `attachment; filename="canvas-export-`+job.ID[:8]+`.mp4"`)
	}
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, job.ID+".mp4", job.UpdatedAt, rs)
		return
	}
	data, err := io.ReadAll(io.LimitReader(rc, service.CanvasExportMaxOutputSize+1))
	if err != nil {
		response.Error(c, http.StatusBadGateway, "读取成片视频失败")
		return
	}
	http.ServeContent(c.Writer, c.Request, job.ID+".mp4", job.UpdatedAt, bytes.NewReader(data))
}
