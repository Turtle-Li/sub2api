package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type mediaToolsRunner interface {
	ToolAvailability(string) error
	QuotaSnapshot(context.Context, int64) (service.MediaToolsQuota, error)
	Run(context.Context, int64, service.MediaToolsInput) (*service.MediaToolsResult, error)
}

type MediaToolsHandler struct {
	svc                    mediaToolsRunner
	imageLimit, audioLimit int64
}

func NewMediaToolsHandler(svc *service.MediaToolsService, cfg *config.Config) *MediaToolsHandler {
	return &MediaToolsHandler{svc: svc, imageLimit: cfg.MediaTools.MaxImageBytes, audioLimit: cfg.MediaTools.MaxAudioBytes}
}

func (h *MediaToolsHandler) BodyLimit() int64 { return max(2*h.imageLimit, h.audioLimit) + (64 << 10) }

func mediaToolsFailure(c *gin.Context, err error, openAI bool) {
	var e *service.MediaToolsError
	if !errors.As(err, &e) {
		e = service.ErrMediaToolsUnavailable
	}
	if openAI {
		kind := "invalid_request_error"
		if e.Status == 429 {
			kind = "rate_limit_error"
		} else if e.Status >= 500 {
			kind = "server_error"
		}
		c.JSON(e.Status, gin.H{"error": gin.H{"type": kind, "code": e.Code, "message": e.Message}})
		return
	}
	response.ErrorWithDetails(c, e.Status, e.Message, e.Code, nil)
}

func (h *MediaToolsHandler) Quota(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return
	}
	q, err := h.svc.QuotaSnapshot(c.Request.Context(), subject.UserID)
	if err != nil {
		mediaToolsFailure(c, err, false)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, q)
}

func (h *MediaToolsHandler) RemoveBG(c *gin.Context)         { h.process(c, "remove-bg", false) }
func (h *MediaToolsHandler) Upscale(c *gin.Context)          { h.process(c, "upscale", false) }
func (h *MediaToolsHandler) Inpaint(c *gin.Context)          { h.process(c, "inpaint", false) }
func (h *MediaToolsHandler) FaceRestore(c *gin.Context)      { h.process(c, "face-restore", false) }
func (h *MediaToolsHandler) Transcribe(c *gin.Context)       { h.process(c, "transcribe", false) }
func (h *MediaToolsHandler) OpenAITranscribe(c *gin.Context) { h.process(c, "transcribe", true) }

func mediaReadError(err error) error {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return service.ErrMediaToolsFileTooLarge
	}
	return service.ErrMediaToolsInvalidInput
}

// Only the OpenAI granularity array may repeat. Never spill personal files to disk
// or let a query parameter override a multipart model, language or weight.
func (h *MediaToolsHandler) readForm(c *gin.Context, tool string, openAI bool) (map[string][]byte, error) {
	limits := map[string]int64{"image": h.imageLimit}
	switch tool {
	case "upscale":
		limits["scale"] = 1
	case "inpaint":
		limits["mask"] = h.imageLimit
	case "face-restore":
		limits["weight"] = 32
	case "transcribe":
		limits = map[string]int64{"file": h.audioLimit, "language": 16, "word_timestamps": 8}
		if openAI {
			limits["timestamp_granularities[]"] = 7
			limits["model"] = 128
			limits["response_format"] = 32
		} else {
			limits["engine"] = 32
		}
	}
	return readMediaMultipart(c, limits)
}

func readMediaMultipart(c *gin.Context, limits map[string]int64) (map[string][]byte, error) {
	r, err := c.Request.MultipartReader()
	if err != nil {
		return nil, service.ErrMediaToolsInvalidInput
	}
	values := make(map[string][]byte)
	granularities := 0
	for {
		part, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, mediaReadError(err)
		}
		name := part.FormName()
		limit, allowed := limits[name]
		_, duplicate := values[name]
		file := name == "file" || name == "mask" || name == "image"
		if !allowed || duplicate || file != (part.FileName() != "") {
			return nil, service.ErrMediaToolsInvalidInput
		}
		if file && httputil.ReserveRequestBodyMemory(c.Request.Context(), limit) != nil {
			return nil, service.ErrMediaToolsBusy
		}
		data, err := io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil {
			return nil, mediaReadError(err)
		}
		if int64(len(data)) > limit {
			if file {
				return nil, service.ErrMediaToolsFileTooLarge
			}
			return nil, service.ErrMediaToolsInvalidInput
		}
		if name == "timestamp_granularities[]" {
			granularities++
			if granularities > 2 || (string(data) != "word" && string(data) != "segment") {
				return nil, service.ErrMediaToolsInvalidInput
			}
			if string(data) == "word" {
				values["includeWords"] = data
			}
			continue
		}
		values[name] = data
	}
	// Count chunked epilogues against the wire limit before any paid call.
	if _, err = io.Copy(io.Discard, c.Request.Body); err != nil {
		return nil, mediaReadError(err)
	}
	return values, nil
}

func (h *MediaToolsHandler) process(c *gin.Context, tool string, openAI bool) {
	var userID int64
	var key *service.APIKey
	if openAI {
		key, _ = middleware.GetAPIKeyFromContext(c)
		if key != nil {
			userID = key.UserID
		}
	} else if subject, ok := middleware.GetAuthSubjectFromContext(c); ok {
		userID = subject.UserID
	}
	if userID <= 0 {
		response.Unauthorized(c, "请先登录")
		return
	}
	fail := func(err error) { mediaToolsFailure(c, err, openAI) }
	if h == nil || h.svc == nil {
		fail(service.ErrMediaToolsDisabled)
		return
	}
	if err := h.svc.ToolAvailability(tool); err != nil {
		fail(err)
		return
	}
	fields, err := h.readForm(c, tool, openAI)
	if err != nil {
		fail(err)
		return
	}
	in := service.MediaToolsInput{Tool: tool, Image: fields["image"], Mask: fields["mask"], File: fields["file"], Weight: 0.75, Engine: "whisper", Language: "auto"}
	if tool == "upscale" {
		in.Scale = 2
		if b, ok := fields["scale"]; ok {
			if string(b) != "2" && string(b) != "4" {
				fail(service.ErrMediaToolsInvalidInput)
				return
			}
			in.Scale = int(b[0] - '0')
		}
	}
	if b, ok := fields["weight"]; ok {
		in.Weight, err = strconv.ParseFloat(string(b), 64)
		if err != nil {
			fail(service.ErrMediaToolsInvalidInput)
			return
		}
	}
	if b, ok := fields["word_timestamps"]; ok {
		in.WordTimestamps, err = strconv.ParseBool(string(b))
		if err != nil {
			fail(service.ErrMediaToolsInvalidInput)
			return
		}
	}
	if b, ok := fields["engine"]; ok {
		in.Engine = string(b)
	}
	if b, ok := fields["language"]; ok {
		in.Language = string(b)
	}
	format := string(fields["response_format"])
	if openAI {
		in.WordTimestamps = in.WordTimestamps || fields["includeWords"] != nil
		model := string(fields["model"])
		switch model {
		case "", "whisper-turbo-free":
			model = "whisper-turbo-free"
		case "sensevoice-free":
			in.Engine = "sensevoice"
		default:
			fail(&service.MediaToolsError{Status: 400, Code: "media_tools_invalid_input", Message: "仅支持 whisper-turbo-free 和 sensevoice-free"})
			return
		}
		// Also check the effective default when the caller omitted model.
		if (key.Group != nil && !key.Group.ModelAllowlist.Allows(model)) || !key.AllowsTeamModel(model) {
			c.JSON(404, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "model_not_allowed", "message": "当前分组不支持该模型"}})
			return
		}
		switch format {
		case "", "json", "text", "srt", "verbose_json":
		default:
			fail(service.ErrMediaToolsInvalidInput)
			return
		}
	}
	result, err := h.svc.Run(c.Request.Context(), userID, in)
	if err != nil {
		fail(err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Media-Tools-Quota-Remaining", strconv.Itoa(result.Quota.Remaining))
	c.Header("X-Media-Tools-Quota-Limit", strconv.Itoa(result.Quota.Limit))
	if tool != "transcribe" {
		c.Header("Access-Control-Expose-Headers", "X-Media-Tools-Model, X-Media-Tools-Infer-Ms, X-Media-Tools-Output-Size, X-Media-Tools-Faces, X-Media-Tools-Scale, X-Media-Tools-Quota-Remaining, X-Media-Tools-Quota-Limit")
		if tool == "upscale" {
			c.Header("X-Media-Tools-Scale", strconv.Itoa(in.Scale))
		}
		c.Header("X-Media-Tools-Model", result.Model)
		c.Header("X-Media-Tools-Infer-Ms", result.InferMS)
		c.Header("X-Media-Tools-Output-Size", result.OutputSize)
		c.Header("X-Media-Tools-Faces", result.Faces)
		c.Data(200, "image/png", result.PNG)
		return
	}
	t := result.Transcript
	if !openAI {
		response.Success(c, struct {
			service.MediaToolsTranscript
			Quota service.MediaToolsAllowance `json:"quota"`
		}{t, result.Quota})
		return
	}
	switch format {
	case "text":
		c.Data(200, "text/plain; charset=utf-8", []byte(t.Text))
	case "srt":
		c.Data(200, "application/x-subrip; charset=utf-8", []byte(t.SRT))
	case "verbose_json":
		c.JSON(200, gin.H{"task": "transcribe", "language": t.Language, "duration": t.Duration, "text": t.Text, "segments": t.Segments})
	default:
		c.JSON(200, gin.H{"text": t.Text})
	}
}
