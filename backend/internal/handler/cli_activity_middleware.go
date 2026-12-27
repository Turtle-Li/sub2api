package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const cliActivityMetaKey = "cli_activity_meta"

// CLIActivityMeta allows handlers to attach rich observability attributes
// (model, resource_id, operation_id, team_id, charged_amount, status override, meta)
// without coupling business logic to activity persistence.
type CLIActivityMeta struct {
	Model            string
	OperationID      string
	ResourceID       string
	TeamID           *int64
	HoldAmount       *float64
	videoQuote       float64
	ChargedAmount    *float64
	RefundState      int16
	Currency         string
	Status           int16
	ErrorCode        string
	ErrorDetail      string
	PersonalFallback bool
	Meta             *service.MediaActivityMeta
}

func SetCLIActivityMeta(c *gin.Context, fn func(*CLIActivityMeta)) {
	if c == nil || fn == nil {
		return
	}
	var m *CLIActivityMeta
	if v, ok := c.Get(cliActivityMetaKey); ok {
		m, _ = v.(*CLIActivityMeta)
	}
	if m == nil {
		m = &CLIActivityMeta{}
		c.Set(cliActivityMetaKey, m)
	}
	fn(m)
}

func getCLIActivityMeta(c *gin.Context) *CLIActivityMeta {
	if c == nil {
		return nil
	}
	v, _ := c.Get(cliActivityMetaKey)
	m, _ := v.(*CLIActivityMeta)
	return m
}

func classifyCLIMediaOperation(method, fullPath string) (op int16, isAsync bool, tracked bool) {
	if method != http.MethodPost {
		return 0, false, false
	}
	switch fullPath {
	case "/api/v1/cli/v1/image/jobs":
		return service.MediaActivityOpImage, true, true
	case "/api/v1/cli/v1/video/jobs":
		return service.MediaActivityOpVideo, true, true
	case "/api/v1/cli/v1/audio/tts":
		return service.MediaActivityOpTTS, false, true
	case "/api/v1/cli/v1/audio/bgm":
		return service.MediaActivityOpBGM, true, true
	case "/api/v1/cli/v1/voices", "/api/v1/user/custom-voices":
		return service.MediaActivityOpVoiceEnroll, false, true
	case "/api/v1/cli/v1/director/run":
		return service.MediaActivityOpDirector, false, true
	default:
		return 0, false, false
	}
}

type cliActivityCaptureWriter struct {
	gin.ResponseWriter
	buf       bytes.Buffer
	status    int
	maxBytes  int
	truncated bool
}

func (w *cliActivityCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *cliActivityCaptureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	ct := strings.ToLower(w.Header().Get("Content-Type"))
	// Only inspect small JSON/text responses; never buffer audio/image/video binary bodies.
	if !w.truncated && (ct == "" || strings.Contains(ct, "json") || strings.Contains(ct, "text")) {
		remain := w.maxBytes - w.buf.Len()
		if remain > 0 {
			if len(p) <= remain {
				_, _ = w.buf.Write(p)
			} else {
				_, _ = w.buf.Write(p[:remain])
				w.truncated = true
			}
		} else {
			w.truncated = true
		}
	}
	return w.ResponseWriter.Write(p)
}

func (w *cliActivityCaptureWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// CLIMediaActivityMiddleware captures all CLI paid/media operations (including
// pre-claim 400/402/403/413/415/429 rejections and successful async/sync submits)
// and dispatches them asynchronously to MediaActivityRecorder without blocking.
func CLIMediaActivityMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		recorder := service.GlobalMediaActivityRecorder()
		if recorder == nil {
			c.Next()
			return
		}
		op, isAsync, tracked := classifyCLIMediaOperation(c.Request.Method, c.FullPath())
		if !tracked || strings.EqualFold(c.Query("dry_run"), "true") {
			c.Next()
			return
		}

		// Best-effort lightweight model & non-sensitive config peek from small JSON bodies (never stores prompts).
		peekedModel, entryMeta := peekRequestConfigBestEffort(c, op)

		start := time.Now().UTC()
		cw := &cliActivityCaptureWriter{
			ResponseWriter: c.Writer,
			maxBytes:       4096,
		}
		c.Writer = cw
		c.Next()

		// Skip idempotency replays to avoid duplicating activity rows.
		if strings.EqualFold(c.Writer.Header().Get("X-Idempotency-Replayed"), "true") {
			return
		}

		principal := middleware.GetCLIPrincipal(c)
		var userID int64
		source := service.MediaActivitySourceCLI
		if c.FullPath() == "/api/v1/user/custom-voices" {
			subject, ok := middleware.GetAuthSubjectFromContext(c)
			if !ok || subject.UserID <= 0 {
				return
			}
			userID, source = subject.UserID, service.MediaActivitySourceWebStudio
		} else if principal != nil && principal.User != nil {
			userID = principal.User.ID
		} else {
			return
		}

		httpStatus := cw.status
		if httpStatus == 0 {
			httpStatus = c.Writer.Status()
		}
		meta := getCLIActivityMeta(c)

		parsed := parseCLIActivityResponse(cw.buf.Bytes())
		// Do not log transient 409 IDEMPOTENCY_IN_PROGRESS polling collisions as failures,
		// EXCEPT when the handler explicitly marked this request as pending_reconcile on first dispatch.
		isPendingReconcile := meta != nil && meta.Status == service.MediaActivityStatusPendingReconcile
		if !isPendingReconcile && httpStatus == http.StatusConflict && strings.EqualFold(parsed.errCode, "IDEMPOTENCY_IN_PROGRESS") {
			return
		}

		entry := service.MediaActivityEntry{
			CreatedAt:   start,
			UpdatedAt:   time.Now().UTC(),
			UserID:      userID,
			Source:      source,
			Operation:   op,
			Model:       firstNonEmpty(peekedModel, parsed.model),
			OperationID: firstNonEmpty(parsed.operationID, c.Writer.Header().Get("X-TTAPI-Operation-Id"), c.Writer.Header().Get("X-TTAI-Operation-Id"), c.Writer.Header().Get("X-Sub2-Operation-Id")),
			ResourceID:  parsed.resourceID,
			HTTPStatus:  int16(httpStatus),
			DurationMs:  int32(max(0, time.Since(start).Milliseconds())),
			RepeatCount: 1,
		}
		if source == service.MediaActivitySourceCLI && principal.Grant != nil {
			entry.GrantID = principal.Grant.ID
		}

		if httpStatus >= 200 && httpStatus < 300 {
			if isAsync {
				entry.Status = service.MediaActivityStatusInProgress
			} else {
				entry.Status = service.MediaActivityStatusSucceeded
				fin := time.Now().UTC()
				entry.FinishedAt = &fin
			}
		} else if parsed.retryPolicy == "poll_only" || strings.Contains(strings.ToUpper(parsed.errCode), "PENDING_RECONCILE") {
			entry.Status = service.MediaActivityStatusPendingReconcile
			entry.ErrorCode = parsed.errCode
			entry.ErrorDetail = parsed.errDetail
		} else {
			entry.Status = service.MediaActivityStatusFailed
			fin := time.Now().UTC()
			entry.FinishedAt = &fin
			entry.ErrorCode = parsed.errCode
			entry.ErrorDetail = parsed.errDetail
		}

		if meta != nil {
			if meta.Model != "" {
				entry.Model = meta.Model
			}
			if meta.OperationID != "" {
				entry.OperationID = meta.OperationID
			}
			if meta.ResourceID != "" {
				entry.ResourceID = meta.ResourceID
			}
			if meta.TeamID != nil && *meta.TeamID > 0 {
				entry.TeamID = meta.TeamID
			}
			entry.HoldAmount = meta.HoldAmount
			entry.RefundState = meta.RefundState
			if meta.ChargedAmount != nil {
				entry.ChargedAmount = meta.ChargedAmount
			}
			if meta.Currency != "" {
				entry.Currency = meta.Currency
			}
			if meta.Status > 0 {
				entry.Status = meta.Status
				if (meta.Status == service.MediaActivityStatusSucceeded || meta.Status == service.MediaActivityStatusFailed) && entry.FinishedAt == nil {
					fin := time.Now().UTC()
					entry.FinishedAt = &fin
				}
			}
			if (op == service.MediaActivityOpVideo || op == service.MediaActivityOpDigitalHuman) && entry.HoldAmount == nil && meta.videoQuote > 0 &&
				((httpStatus >= 200 && httpStatus < 300) || entry.Status == service.MediaActivityStatusPendingReconcile) {
				entry.HoldAmount = &meta.videoQuote
			}
			if meta.ErrorCode != "" {
				entry.ErrorCode = meta.ErrorCode
			}
			if meta.ErrorDetail != "" {
				entry.ErrorDetail = meta.ErrorDetail
			}
			if meta.PersonalFallback {
				if entryMeta == nil {
					entryMeta = &service.MediaActivityMeta{}
				}
				entryMeta.PersonalFallback = true
			}
			if meta.Meta != nil && !meta.Meta.IsEmpty() {
				entryMeta = mergeMediaActivityMeta(entryMeta, meta.Meta)
			}
		}

		// Attach live team billing decision from context without modifying individual handlers.
		if decision, ok := service.CLIBillingDecisionFromContext(c.Request.Context()); ok {
			if entry.TeamID == nil && decision.TeamID != nil && *decision.TeamID > 0 {
				entry.TeamID = decision.TeamID
			}
			if entry.TeamName == "" && strings.TrimSpace(decision.TeamName) != "" {
				entry.TeamName = strings.TrimSpace(decision.TeamName)
			}
			if decision.FellBackToPersonal {
				if entryMeta == nil {
					entryMeta = &service.MediaActivityMeta{}
				}
				entryMeta.PersonalFallback = true
			}
		}

		// Prefer authoritative billed character header when emitted by TTS handlers.
		if op == service.MediaActivityOpTTS {
			rawChars := firstNonEmpty(
				strings.TrimSpace(c.Writer.Header().Get("X-TTAPI-Billed-Chars")),
				strings.TrimSpace(c.Writer.Header().Get("X-TTAI-Billed-Chars")),
				strings.TrimSpace(c.Writer.Header().Get("X-Sub2-Billed-Chars")),
			)
			if n, err := strconv.Atoi(rawChars); err == nil && n > 0 {
				if entryMeta == nil {
					entryMeta = &service.MediaActivityMeta{}
				}
				entryMeta.BilledChars = n
			}
		}

		if entryMeta != nil && !entryMeta.IsEmpty() {
			entry.Meta = entryMeta
		}

		recorder.Record(entry)
	}
}

func peekRequestConfigBestEffort(c *gin.Context, op int16) (string, *service.MediaActivityMeta) {
	if c == nil || c.Request == nil || c.Request.Body == nil {
		return "", nil
	}
	if !strings.Contains(strings.ToLower(c.GetHeader("Content-Type")), "application/json") {
		return "", nil
	}
	if c.Request.ContentLength > 64<<10 {
		return "", nil
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 64<<10+1))
	if err != nil {
		return "", nil
	}
	c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), c.Request.Body))
	if len(raw) == 0 || len(raw) > 64<<10 {
		return "", nil
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil || len(payload) == 0 {
		return "", nil
	}
	model := firstNonEmpty(
		jsonMapStr(payload, "model", 96),
		jsonMapStr(payload, "target_model", 96),
	)
	meta := extractMediaActivityMetaFromPayload(op, payload)
	return model, meta
}

func extractMediaActivityMetaFromPayload(op int16, payload map[string]any) *service.MediaActivityMeta {
	if len(payload) == 0 {
		return nil
	}
	m := &service.MediaActivityMeta{}
	hasAnyRef := jsonMapHasNonEmpty(payload, "reference_images", "reference_image", "images", "image_urls", "image_url", "input_image", "image", "first_frame", "first_frame_url", "start_image")

	switch op {
	case service.MediaActivityOpImage:
		if cnt := jsonMapInt(payload, "n", "count", "image_count", "num_images"); cnt > 0 && cnt <= 32 {
			m.ImageCount = cnt
		}
		m.Resolution = firstNonEmpty(
			jsonMapStr(payload, "size", 32),
			jsonMapStr(payload, "resolution", 32),
		)
		m.AspectRatio = jsonMapStr(payload, "aspect_ratio", 16)
		m.HasReferenceImage = hasAnyRef
		m.Mode = jsonMapStr(payload, "mode", 32)
		if m.Mode == "" {
			if hasAnyRef {
				m.Mode = "image_to_image"
			} else if jsonMapHasNonEmpty(payload, "prompt") {
				m.Mode = "text_to_image"
			}
		}
	case service.MediaActivityOpVideo, service.MediaActivityOpDigitalHuman:
		if dur := jsonMapInt(payload, "duration", "seconds", "duration_seconds"); dur > 0 && dur <= 300 {
			m.DurationSec = dur
		}
		m.Resolution = firstNonEmpty(
			jsonMapStr(payload, "resolution", 32),
			jsonMapStr(payload, "size", 32),
		)
		m.AspectRatio = jsonMapStr(payload, "aspect_ratio", 16)
		m.HasReferenceImage = hasAnyRef
		m.Mode = jsonMapStr(payload, "mode", 32)
		if m.Mode == "" {
			hasLastFrame := jsonMapHasNonEmpty(payload, "last_frame", "last_frame_url", "end_frame", "end_image")
			hasExtend := jsonMapHasNonEmpty(payload, "extend_from_job_id", "video_id", "source_video_url")
			switch {
			case hasExtend:
				m.Mode = "extend"
			case hasAnyRef && hasLastFrame:
				m.Mode = "first_last_frame"
			case hasAnyRef:
				m.Mode = "image_to_video"
			case jsonMapHasNonEmpty(payload, "prompt"):
				m.Mode = "text_to_video"
			}
		}
	case service.MediaActivityOpTTS:
		// Only capture character count; never retain prompt/input text.
		if rawText := firstNonEmpty(jsonMapRawStr(payload, "input"), jsonMapRawStr(payload, "text")); rawText != "" {
			if chars := utf8.RuneCountInString(strings.TrimSpace(rawText)); chars > 0 {
				m.BilledChars = chars
			}
		}
		m.VoiceName = firstNonEmpty(
			jsonMapStr(payload, "voice_name", 48),
			jsonMapStr(payload, "voice", 48),
			jsonMapStr(payload, "voice_id", 48),
		)
		if b, ok := jsonMapBool(payload, "custom_voice"); ok && b {
			m.CustomVoice = true
		} else if isLikelyCustomVoiceID(m.VoiceName) {
			m.CustomVoice = true
		}
	case service.MediaActivityOpBGM:
		if inst, ok := jsonMapBool(payload, "instrumental"); ok {
			v := inst
			m.Instrumental = &v
		}
		if dur := jsonMapInt(payload, "duration", "duration_seconds", "seconds"); dur > 0 && dur <= 600 {
			m.DurationSec = dur
		}
		m.Style = firstNonEmpty(
			jsonMapStr(payload, "style", 32),
			jsonMapStr(payload, "genre", 32),
			jsonMapStr(payload, "tags", 32),
		)
	case service.MediaActivityOpVoiceEnroll:
		m.VoiceName = firstNonEmpty(
			jsonMapStr(payload, "name", 48),
			jsonMapStr(payload, "voice_name", 48),
		)
		m.CustomVoice = true
	case service.MediaActivityOpDirector:
		m.Mode = jsonMapStr(payload, "mode", 32)
		m.Style = jsonMapStr(payload, "style", 32)
	}

	if m.IsEmpty() {
		return nil
	}
	return m
}

func mergeMediaActivityMeta(base, override *service.MediaActivityMeta) *service.MediaActivityMeta {
	if base == nil {
		cp := *override
		return &cp
	}
	if override == nil {
		return base
	}
	out := *base
	if override.ImageCount > 0 {
		out.ImageCount = override.ImageCount
	}
	if override.Resolution != "" {
		out.Resolution = override.Resolution
	}
	if override.AspectRatio != "" {
		out.AspectRatio = override.AspectRatio
	}
	if override.HasReferenceImage {
		out.HasReferenceImage = true
	}
	if override.Mode != "" {
		out.Mode = override.Mode
	}
	if override.DurationSec > 0 {
		out.DurationSec = override.DurationSec
	}
	if override.BilledChars > 0 {
		out.BilledChars = override.BilledChars
	}
	if override.VoiceName != "" {
		out.VoiceName = override.VoiceName
	}
	if override.CustomVoice {
		out.CustomVoice = true
	}
	if override.Instrumental != nil {
		v := *override.Instrumental
		out.Instrumental = &v
	}
	if override.Style != "" {
		out.Style = override.Style
	}
	if override.PersonalFallback {
		out.PersonalFallback = true
	}
	return &out
}

func isLikelyCustomVoiceID(voice string) bool {
	v := strings.ToLower(strings.TrimSpace(voice))
	if v == "" {
		return false
	}
	return strings.HasPrefix(v, "cv_") ||
		strings.HasPrefix(v, "custom_") ||
		strings.HasPrefix(v, "clone_") ||
		strings.HasPrefix(v, "vc_")
}

func jsonMapRawStr(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func jsonMapStr(m map[string]any, key string, maxLen int) string {
	s := strings.TrimSpace(jsonMapRawStr(m, key))
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if maxLen > 0 && len(runes) > maxLen {
		return string(runes[:maxLen])
	}
	return s
}

func jsonMapInt(m map[string]any, keys ...string) int {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			if t > 0 {
				return int(t)
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func jsonMapBool(m map[string]any, key string) (bool, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	if b, ok := v.(bool); ok {
		return b, true
	}
	return false, false
}

func jsonMapHasNonEmpty(m map[string]any, keys ...string) bool {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				return true
			}
		case []any:
			if len(t) > 0 {
				return true
			}
		case map[string]any:
			if len(t) > 0 {
				return true
			}
		}
	}
	return false
}

type parsedCLIResp struct {
	operationID string
	resourceID  string
	model       string
	retryPolicy string
	errCode     string
	errDetail   string
}

func parseCLIActivityResponse(body []byte) parsedCLIResp {
	var out parsedCLIResp
	if len(body) == 0 {
		return out
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return out
	}
	asStr := func(v any) string {
		s, _ := v.(string)
		return strings.TrimSpace(s)
	}
	out.operationID = asStr(m["operation_id"])
	out.resourceID = firstNonEmpty(asStr(m["resource_id"]), asStr(m["id"]), asStr(m["batch_id"]), asStr(m["voice_public_id"]))
	out.model = asStr(m["model"])
	out.retryPolicy = asStr(m["retry_policy"])
	out.errCode = firstNonEmpty(asStr(m["reason"]), asStr(m["code"]))
	out.errDetail = firstNonEmpty(asStr(m["message"]), asStr(m["detail"]))

	if data, ok := m["data"].(map[string]any); ok {
		if out.resourceID == "" {
			out.resourceID = firstNonEmpty(asStr(data["id"]), asStr(data["asset_id"]), asStr(data["batch_id"]), asStr(data["voice_id"]))
		}
		if out.operationID == "" {
			out.operationID = asStr(data["operation_id"])
		}
		if out.model == "" {
			out.model = firstNonEmpty(asStr(data["model"]), asStr(data["target_model"]))
		}
	}
	if len(out.model) > 96 {
		out.model = out.model[:96]
	}
	if errObj, ok := m["error"].(map[string]any); ok {
		out.errCode = firstNonEmpty(asStr(errObj["code"]), asStr(errObj["type"]), out.errCode)
		out.errDetail = firstNonEmpty(asStr(errObj["message"]), out.errDetail)
	}
	return out
}
