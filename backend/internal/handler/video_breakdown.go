package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type VideoBreakdownHandler struct {
	svc       *service.VideoBreakdownService
	fileLimit int64
}

func NewVideoBreakdownHandler(s *service.VideoBreakdownService) *VideoBreakdownHandler {
	return &VideoBreakdownHandler{svc: s, fileLimit: s.MaxBytes()}
}
func (h *VideoBreakdownHandler) BodyLimit() int64 { return h.fileLimit + (64 << 10) }

func breakdownUser(c *gin.Context) int64 {
	c.Header("Cache-Control", "private, no-store")
	u, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || u.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return 0
	}
	return u.UserID
}
func breakdownRespond(c *gin.Context, value any, err error) {
	if err == nil {
		response.Success(c, value)
		return
	}
	if errors.Is(err, service.ErrCharacterNotFound) || errors.Is(err, service.ErrCharacterHandleAmbiguous) || errors.Is(err, service.ErrDigitalAssetInvalid) {
		characterResult(c, nil, err)
		return
	}
	var e *service.VideoBreakdownError
	if !errors.As(err, &e) {
		e = service.ErrBreakdownUnavailable
	}
	response.ErrorWithDetails(c, e.Status, e.Message, e.Code, nil)
}
func breakdownDecode(c *gin.Context, v any, optional bool) bool {
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, service.CanvasBodyLimit))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == io.EOF && optional {
		return true
	}
	if err != nil || d.Decode(new(any)) != io.EOF {
		breakdownRespond(c, nil, service.ErrBreakdownInput)
		return false
	}
	return true
}
func (h *VideoBreakdownHandler) Capabilities(c *gin.Context) {
	if uid := breakdownUser(c); uid > 0 {
		response.Success(c, h.svc.CapabilitiesForUser(c.Request.Context(), uid))
	}
}
func (h *VideoBreakdownHandler) Quote(c *gin.Context) {
	uid := breakdownUser(c)
	var q service.VideoBreakdownQuoteRequest
	if uid == 0 || !breakdownDecode(c, &q, false) {
		return
	}
	v, e := h.svc.Quote(c.Request.Context(), uid, q)
	breakdownRespond(c, v, e)
}
func (h *VideoBreakdownHandler) readInput(c *gin.Context) (service.VideoBreakdownInput, error) {
	var in service.VideoBreakdownInput
	r, e := c.Request.MultipartReader()
	if e != nil {
		return in, service.ErrBreakdownInput
	}
	limits := map[string]int64{"file": h.fileLimit, "model": 96, "detector": 16, "idempotency_key": 128, "transcribe": 5}
	for {
		part, e := r.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			return in, e
		}
		name := part.FormName()
		limit, ok := limits[name]
		if !ok || (name == "file") != (part.FileName() != "") {
			return in, service.ErrBreakdownInput
		}
		delete(limits, name)
		if name == "file" && httputil.ReserveRequestBodyMemory(c.Request.Context(), limit) != nil {
			return in, service.ErrBreakdownUnavailable
		}
		data, e := io.ReadAll(io.LimitReader(part, limit+1))
		if e != nil {
			return in, e
		}
		if int64(len(data)) > limit {
			if name == "file" {
				return in, service.ErrBreakdownTooLarge
			}
			return in, service.ErrBreakdownInput
		}
		switch name {
		case "file":
			in.File = data
			in.Filename = part.FileName()
		case "detector":
			in.Detector = string(data)
		case "model":
			in.Model = string(data)
		case "idempotency_key":
			in.IdempotencyKey = string(data)
		case "transcribe":
			v, e := strconv.ParseBool(string(data))
			if e != nil {
				return in, service.ErrBreakdownInput
			}
			in.Transcribe = &v
		}
	}
	if k := c.GetHeader("Idempotency-Key"); k != "" {
		if in.IdempotencyKey != "" && k != in.IdempotencyKey {
			return in, service.ErrBreakdownInput
		}
		in.IdempotencyKey = k
	}
	return in, nil
}
func (h *VideoBreakdownHandler) Submit(c *gin.Context) {
	uid := breakdownUser(c)
	if uid == 0 {
		return
	}
	if !h.svc.Enabled() {
		breakdownRespond(c, nil, service.ErrBreakdownUnavailable)
		return
	}
	in, e := h.readInput(c)
	if e != nil {
		var size *http.MaxBytesError
		var public *service.VideoBreakdownError
		if errors.As(e, &size) {
			e = service.ErrBreakdownTooLarge
		} else if !errors.As(e, &public) {
			e = service.ErrBreakdownInput
		}
		breakdownRespond(c, nil, e)
		return
	}
	j, e := h.svc.SubmitJob(c.Request.Context(), uid, in)
	breakdownRespond(c, j, e)
}
func (h *VideoBreakdownHandler) List(c *gin.Context) {
	if uid := breakdownUser(c); uid > 0 {
		items, e := h.svc.ListJobs(c.Request.Context(), uid)
		breakdownRespond(c, gin.H{"items": items}, e)
	}
}
func (h *VideoBreakdownHandler) Get(c *gin.Context) {
	if uid := breakdownUser(c); uid > 0 {
		j, e := h.svc.GetJob(c.Request.Context(), uid, c.Param("id"))
		breakdownRespond(c, j, e)
	}
}
func (h *VideoBreakdownHandler) Markdown(c *gin.Context) {
	uid := breakdownUser(c)
	if uid == 0 {
		return
	}
	j, e := h.svc.GetJob(c.Request.Context(), uid, c.Param("id"))
	if e != nil {
		breakdownRespond(c, nil, e)
		return
	}
	if j.Status != "completed" {
		response.Error(c, 409, "任务尚未成功完成")
		return
	}
	response.Success(c, gin.H{"video_md": j.VideoMD, "timeline_md": j.TimelineMD, "shot_markdowns": j.ShotMarkdowns})
}
func (h *VideoBreakdownHandler) ClonePlan(c *gin.Context) {
	uid := breakdownUser(c)
	var q service.VideoBreakdownCloneRequest
	if uid == 0 || !breakdownDecode(c, &q, false) {
		return
	}
	if p := middleware.GetCLIPrincipal(c); p != nil {
		q.CLIUser = p.User
	}
	plan, e := h.svc.BuildClonePlan(c.Request.Context(), uid, c.Param("id"), q)
	breakdownRespond(c, plan, e)
}
func (h *VideoBreakdownHandler) ToCanvas(c *gin.Context) {
	uid := breakdownUser(c)
	var q service.VideoBreakdownCanvasRequest
	if uid == 0 || !breakdownDecode(c, &q, true) {
		return
	}
	v, e := h.svc.ToCanvas(c.Request.Context(), uid, c.Param("id"), q)
	for _, known := range []error{service.ErrCanvasNotFound, service.ErrCanvasLimit, service.ErrCanvasConflict, service.ErrCanvasInvalid} {
		if errors.Is(e, known) {
			canvasErr(c, known)
			return
		}
	}
	breakdownRespond(c, v, e)
}
