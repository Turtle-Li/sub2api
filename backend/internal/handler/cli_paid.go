package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	cliQuoteOnly  = "cli_quote_only"
	cliWallet     = "cli_paid_store"
	cliDispatched = "cli_paid_dispatched"
	cliRejected   = "cli_paid_rejected"
	cliPollOnly   = "cli_paid_poll_only"
)

func cliHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func validCLIKey(s string) bool {
	if len(s) < 8 || len(s) > 128 {
		return false
	}
	for i := range len(s) {
		if s[i] < 33 || s[i] > 126 {
			return false
		}
	}
	return true
}

func cliFunding(c *gin.Context, user int64, amount float64, bonus bool, model string) bool {
	v, _ := c.Get(cliWallet)
	store, _ := v.(service.CLIPaidStore)
	if store == nil || amount <= 0 || math.IsInf(amount, 0) || math.IsNaN(amount) {
		middleware.AbortWithError(c, 503, "CLI_QUOTE_UNAVAILABLE", "暂时无法确认本次报价，请稍后重试。")
		return false
	}
	if teamStore, ok := store.(service.CLITeamBillingStore); ok {
		eval := service.EvaluateCLIBilling(c.Request.Context(), teamStore, user, amount, bonus, model)
		if eval.Err != nil {
			abortCLIBillingEval(c, eval)
			return false
		}
		c.Request = c.Request.WithContext(service.WithCLIBillingDecision(c.Request.Context(), eval.Decision))
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
			m.TeamID = eval.Decision.TeamID
		})
		return true
	}
	ok, err := store.CanFundCLI(c.Request.Context(), user, amount, bonus)
	if err != nil {
		middleware.AbortWithError(c, 503, "CLI_FUNDING_UNAVAILABLE", "暂时无法确认账户可用余额，请稍后重试。")
		return false
	}
	if !ok {
		msg := "当前个人可用永久余额不足（本功能仅支持永久余额，不支持赠金），请先充值后再试。"
		if bonus {
			msg = "当前个人可用余额（含赠金）不足，请先充值后再试。"
		}
		middleware.AbortWithError(c, 402, "INSUFFICIENT_BALANCE", msg)
		return false
	}
	return true
}

func cliQuoteStore(c *gin.Context) service.CLIPaidStore {
	v, _ := c.Get(cliWallet)
	store, _ := v.(service.CLIPaidStore)
	return store
}

// CLIVideoJobReader provides pure read-only video job lookup used when replaying
// stored video:create idempotency receipts so expired or deleted videos never
// advertise stale fetchable=true/fetch_path commitments.
type CLIVideoJobReader interface {
	FindVideoStudioJob(ctx context.Context, userID int64, id string) (service.VideoStudioJob, error)
}

// This gate precedes all wallet/policy/dispatch middleware, so an already
// completed receipt does not depend on today's wallet, prices or balance.
func CLIPaidGate(store service.CLIPaidStore, operation string, quoteRoute bool) gin.HandlerFunc {
	return CLIPaidGateWithVideoReader(store, nil, operation, quoteRoute)
}

// CLIPaidGateWithVideoReader wraps CLIPaidGate with an optional read-only video job
// reader for live media_ref lifecycle projection on completed video:create replays.
func CLIPaidGateWithVideoReader(store service.CLIPaidStore, videoReader CLIVideoJobReader, operation string, quoteRoute bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		params, err := url.ParseQuery(c.Request.URL.RawQuery)
		if err != nil || !validCLIPaidQuery(params) {
			middleware.AbortWithError(c, 400, "INVALID_QUERY", "Only dry_run=true or false is supported")
			return
		}
		p := middleware.GetCLIPrincipal(c)
		if p == nil || p.User == nil || p.Grant == nil {
			middleware.AbortWithError(c, 403, "CLI_SCOPE_REQUIRED", "CLI grant required")
			return
		}
		if store != nil {
			c.Set(cliWallet, store)
		}
		if operation == "video:create" {
			c.Request = c.Request.WithContext(service.WithPermanentMediaFunding(c.Request.Context()))
		}
		quote := quoteRoute || params.Get("dry_run") == "true"
		c.Set(cliQuoteOnly, quote)
		values := c.Request.Header.Values("Idempotency-Key")
		if !quote && (len(values) != 1 || !validCLIKey(values[0])) {
			middleware.AbortWithError(c, 400, "IDEMPOTENCY_KEY_REQUIRED", "Supply one 8–128 character visible ASCII Idempotency-Key")
			return
		}
		if !quote && store == nil {
			middleware.AbortWithError(c, 503, "CLI_IDEMPOTENCY_UNAVAILABLE", "No payable request admitted")
			return
		}
		if c.ContentType() != "application/json" || c.GetHeader("Content-Encoding") != "" {
			middleware.AbortWithError(c, 415, "INVALID_CONTENT_TYPE", "Expected application/json")
			return
		}
		raw, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
			middleware.AbortWithError(c, 429, "CLI_MEMORY_BUDGET", "Request memory budget exhausted")
			return
		}
		if err != nil {
			middleware.AbortWithError(c, 413, "CLI_BODY_LIMIT", "Cannot read request body")
			return
		}
		if httputil.ReserveRequestBodyMemory(c.Request.Context(), int64(len(raw))*4) != nil {
			middleware.AbortWithError(c, 429, "CLI_MEMORY_BUDGET", "Request memory budget exhausted")
			return
		}
		requestmodel.ResetRequestBody(c.Request, raw)
		var hash, resource string
		switch operation {
		case "video:create":
			q, e := decodeStudioSubmissionMode(raw, quote)
			if e != nil {
				if model := peekModelFieldFromRaw(raw); model != "" {
					SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
						m.Model = model
					})
				}
				if errors.Is(e, errStudioBodyTooLarge) {
					middleware.AbortWithError(c, 413, "CLI_BODY_LIMIT", "Request body exceeds the limit")
					return
				}
				middleware.AbortWithError(c, 400, "INVALID_VIDEO_REQUEST", e.Error())
				return
			}
			videoMeta := buildVideoStudioActivityMeta(q)
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				if q.Model != "" {
					m.Model = q.Model
				}
				if q.ID != "" {
					m.ResourceID = q.ID
				}
				if videoMeta != nil && !videoMeta.IsEmpty() {
					m.Meta = videoMeta
				}
			})
			hash, resource = q.fingerprintForContext(c.Request.Context()), q.ID
		case "image:create":
			var q service.BatchImageSubmitRequest
			if json.Unmarshal(raw, &q) != nil {
				if model := peekModelFieldFromRaw(raw); model != "" {
					SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
						m.Model = model
					})
				}
				middleware.AbortWithError(c, 400, "INVALID_IMAGE_REQUEST", "Invalid image request")
				return
			}
			imgMeta := buildBatchImageActivityMeta(q)
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				if model := strings.TrimSpace(q.Model); model != "" {
					m.Model = model
				}
				if imgMeta != nil && !imgMeta.IsEmpty() {
					m.Meta = imgMeta
				}
			})
			c.Set("cli_image_request", q)
			hash = service.HashBatchImageSubmitRequest(q)
			if ids, _ := c.Request.Context().Value(assetIdentityKey{}).(map[string]string); len(ids) > 0 {
				logical, _ := json.Marshal(ids)
				hash = cliHash(append([]byte(hash), logical...))
			}
		default:
			middleware.AbortWithError(c, 503, "CLI_OPERATION_UNAVAILABLE", "Unsupported payable operation")
			return
		}
		if quote {
			return
		}
		k := service.CLIPaidKey{UserID: p.User.ID, GrantID: p.Grant.ID, Operation: operation, KeyHash: cliHash([]byte(values[0])), RequestHash: hash}
		runClaimedCLIWithVideoReader(c, store, videoReader, k, resource)
	}
}

func runClaimedCLI(c *gin.Context, store service.CLIPaidStore, k service.CLIPaidKey, resource string) {
	runClaimedCLIWithVideoReader(c, store, nil, k, resource)
}

func runClaimedCLIWithVideoReader(c *gin.Context, store service.CLIPaidStore, videoReader CLIVideoJobReader, k service.CLIPaidKey, resource string) {
	opID := k.OperationID()
	rec, owned, err := store.ClaimCLI(c.Request.Context(), k, resource)
	if err != nil {
		middleware.AbortWithError(c, 503, "CLI_IDEMPOTENCY_UNAVAILABLE", "Claim unavailable; do not change key")
		return
	}
	if !owned {
		if rec.RequestHash != k.RequestHash {
			middleware.AbortWithError(c, 409, "IDEMPOTENCY_CONFLICT", "Key already used with different parameters")
			return
		}
		if rec.State == "pending_reconcile" && rec.Resource != "" {
			rec = reconcilePendingCLI(c.Request.Context(), store, k, rec)
		}
		switch rec.State {
		case "completed", "failed":
			if rec.Code >= 200 && rec.Code < 600 && json.Valid(rec.Body) {
				body := rec.Body
				if k.Operation == "video:create" && rec.State == "completed" && rec.Code >= 200 && rec.Code < 300 {
					body = projectReplayedVideoBody(c.Request.Context(), videoReader, k.UserID, body, rec.Resource)
				}
				c.Header("X-Idempotency-Replayed", "true")
				c.Data(rec.Code, "application/json", body)
				c.Abort()
				return
			}
		case "in_progress", "pending_reconcile":
			cliPending(c, 409, "IDEMPOTENCY_IN_PROGRESS", opID, rec.Resource)
			return
		}
		middleware.AbortWithError(c, 503, "CLI_IDEMPOTENCY_UNAVAILABLE", "Unusable stored receipt")
		return
	}
	if k.Operation == "image:create" {
		c.Request.Header.Set("Idempotency-Key", opID)
	}
	old := c.Writer
	w := &studioBuffer{ResponseWriter: old, header: old.Header().Clone(), status: 200}
	func() {
		c.Writer = w
		defer func() { c.Writer = old }()
		c.Next()
	}()
	rec = cliDispatchReceipt(c, w, k, resource)
	storedRec := rec
	if k.Operation == "video:create" && rec.State == "completed" && rec.Code >= 200 && rec.Code < 300 {
		storedRec.Body = stripDynamicMediaRef(rec.Body)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
	defer cancel()
	if err = store.FinishCLI(ctx, k, storedRec); err != nil {
		cliPending(c, 503, "CLI_IDEMPOTENCY_UNAVAILABLE", opID, rec.Resource)
		return
	}
	if delay := w.Header().Get("Retry-After"); delay != "" && rec.Code == w.status {
		c.Header("Retry-After", delay)
	}
	c.Data(rec.Code, "application/json", rec.Body)
	c.Abort()
}

// stripDynamicMediaRef clears dynamic fetchable/fetch_path fields before persisting
// a durable idempotency receipt.
func stripDynamicMediaRef(raw []byte) []byte {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return raw
	}
	target := root
	if dataMap, ok := root["data"].(map[string]any); ok && dataMap != nil {
		target = dataMap
	}
	refMap, ok := target["media_ref"].(map[string]any)
	if !ok || refMap == nil {
		return raw
	}
	refMap["fetchable"] = false
	delete(refMap, "fetch_path")
	out, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return out
}

// projectReplayedVideoBody recomputes live media_ref availability on completed
// video:create replays using pure read-only job lookup (never polling upstream,
// archiving, or settling). Synthesizes a conservative stable media_ref when a
// reconciled or legacy completed receipt omitted it, defaulting to fetchable=false.
func projectReplayedVideoBody(ctx context.Context, reader CLIVideoJobReader, userID int64, raw []byte, resource string) []byte {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return raw
	}
	target := root
	if dataMap, ok := root["data"].(map[string]any); ok && dataMap != nil {
		target = dataMap
	}
	videoID := strings.TrimSpace(resource)
	if videoID == "" {
		if v, ok := target["id"].(string); ok {
			videoID = strings.TrimSpace(v)
		}
	}
	refMap, ok := target["media_ref"].(map[string]any)
	if !ok || refMap == nil {
		if videoID == "" {
			return raw
		}
		refMap = map[string]any{
			"resource_type": service.MediaResourceTypeVideo,
			"resource_id":   videoID,
			"take_id":       videoID,
			"fetchable":     false,
		}
		target["media_ref"] = refMap
	}
	refMap["fetchable"] = false
	delete(refMap, "fetch_path")

	if videoID != "" && reader != nil && userID > 0 {
		if job, err := reader.FindVideoStudioJob(ctx, userID, videoID); err == nil &&
			job.ID == videoID &&
			job.UserID == userID &&
			job.KeyID == service.VideoStudioWalletSlot {
			vis := job.Visible(time.Now().UTC())
			if vis.MediaRef != nil {
				if vis.MediaRef.ContentSHA256 != "" && refMap["content_sha256"] == nil {
					refMap["content_sha256"] = vis.MediaRef.ContentSHA256
				}
				if vis.MediaRef.ByteSize > 0 && refMap["byte_size"] == nil {
					refMap["byte_size"] = vis.MediaRef.ByteSize
				}
				if vis.MediaRef.MimeType != "" && refMap["mime_type"] == nil {
					refMap["mime_type"] = vis.MediaRef.MimeType
				}
				if vis.MediaRef.Fetchable && strings.TrimSpace(vis.MediaRef.FetchPath) != "" {
					refMap["fetchable"] = true
					refMap["fetch_path"] = vis.MediaRef.FetchPath
				}
			}
		}
	}
	out, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return out
}

func cliKnownResourceStatus(status string) bool {
	switch status {
	case "queued", "running", "completed", "processing_results", "settling", "failed", "cancelled", "expired", "output_deleted":
		return true
	}
	return false
}

func reconcilePendingCLI(ctx context.Context, store service.CLIPaidStore, k service.CLIPaidKey, pending service.CLIPaidReceipt) service.CLIPaidReceipt {
	reader, ok := store.(service.CLIResourceStatusReader)
	if !ok || (k.Operation != "video:create" && k.Operation != "image:create") {
		return pending
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, review, err := reader.CLIResourceStatus(ctx, k, pending.Resource)
	if err != nil || review || !cliKnownResourceStatus(status) {
		return pending
	}
	// As on the initial dispatch, "completed" means a known creation receipt,
	// not a successful render. Even failed jobs are polled by their original ID.
	body := gin.H{"id": pending.Resource, "status": status}
	if k.Operation == "video:create" {
		body = gin.H{"code": 0, "message": "success", "data": body}
	}
	body["operation_id"] = k.OperationID()
	body["retry_policy"] = "poll_resource"
	body["resource_id"] = pending.Resource
	rec := service.CLIPaidReceipt{RequestHash: k.RequestHash, Resource: pending.Resource, State: "completed", Code: http.StatusOK}
	rec.Body, err = json.Marshal(body)
	if err != nil {
		return pending
	}
	if applied, err := store.ReconcileCLI(ctx, k, rec); err != nil || !applied {
		// Never present our local snapshot as the winner of a concurrent CAS.
		return pending
	}
	return rec
}

func cliDispatchReceipt(c *gin.Context, w *studioBuffer, k service.CLIPaidKey, resource string) service.CLIPaidReceipt {
	opID := k.OperationID()
	var body map[string]json.RawMessage
	decodeErr := json.Unmarshal(w.buf.Bytes(), &body)
	rec := service.CLIPaidReceipt{State: "pending_reconcile", Resource: resource, Code: w.status}
	if !w.overflow && decodeErr == nil && body != nil {
		if w.status >= 200 && w.status < 300 {
			var job struct {
				ID, Status string
				Review     bool `json:"billing_review"`
			}
			src := w.buf.Bytes()
			if k.Operation == "video:create" {
				src = body["data"]
			}
			if json.Unmarshal(src, &job) == nil && job.ID != "" {
				rec.Resource = job.ID
				if !job.Review && cliKnownResourceStatus(job.Status) {
					rec.State = "completed"
				}
			}
		} else if !c.GetBool(cliPollOnly) && (!c.GetBool(cliDispatched) || c.GetBool(cliRejected)) {
			rec.State = "failed"
		}
	}
	if rec.State == "pending_reconcile" {
		if rec.Resource == "" {
			rec.Resource = c.GetString("cli_batch_id")
		}
		rec.Code = 409
		body = cliPendingBody("IDEMPOTENCY_IN_PROGRESS", opID, rec.Resource)
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
			m.OperationID = opID
			m.ResourceID = rec.Resource
			m.Status = service.MediaActivityStatusPendingReconcile
			m.ErrorCode = "PENDING_RECONCILE"
		})
	} else {
		policy := "poll_resource"
		if rec.State == "failed" {
			policy = "fix_then_new_key"
		}
		if len(body["retry_policy"]) == 0 {
			body["retry_policy"], _ = json.Marshal(policy)
		}
		body["operation_id"], _ = json.Marshal(opID)
	}
	rec.Body, _ = json.Marshal(body)
	return rec
}
func validCLIPaidQuery(params url.Values) bool {
	if len(params) == 0 {
		return true
	}
	values := params["dry_run"]
	return len(params) == 1 && len(values) == 1 && (values[0] == "true" || values[0] == "false")
}
func cliPendingBody(code, op, id string) map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	for k, v := range map[string]string{"code": code, "operation_id": op, "resource_id": id, "retry_policy": "poll_only"} {
		m[k], _ = json.Marshal(v)
	}
	return m
}
func cliPending(c *gin.Context, status int, code, op, id string) {
	c.AbortWithStatusJSON(status, cliPendingBody(code, op, id))
}

func CLIDispatch(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetBool(cliQuoteOnly) {
			middleware.AbortWithError(c, 503, "CLI_QUOTE_UNAVAILABLE", "Dry run cannot dispatch")
			return
		}
		c.Set(cliDispatched, true)
		next(c)
	}
}

func (h *BatchImageHandler) CLIImagePreflight(c *gin.Context) {
	wallet, ok := batchImageStudioWalletContext(c)
	p := middleware.GetCLIPrincipal(c)
	if !ok || p == nil || !service.CanDelegateStudioGroup(h.service.Config, "image", p.User, wallet.group) {
		middleware.AbortWithError(c, 403, "CLI_GROUP_NOT_DELEGABLE", "Image wallet group is not delegable")
		return
	}
	v, _ := c.Get("cli_image_request")
	q, ok := v.(service.BatchImageSubmitRequest)
	if !ok {
		middleware.AbortWithError(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid image request payload")
		return
	}
	model := strings.TrimSpace(q.Model)
	policy, err := loadMediaStudioPolicy(c)
	if err != nil {
		middleware.AbortWithError(c, 503, "MEDIA_STUDIO_POLICY_UNAVAILABLE", "Cannot read image policy")
		return
	}
	if policy.Model(service.MediaStudioImage, model).Disabled {
		batchImageError(c, service.ErrMediaStudioModelDisabled)
		c.Abort()
		return
	}
	price, n, err := h.service.CLIImageQuote(c.Request.Context(), wallet.owner, q)
	if err != nil {
		batchImageError(c, err)
		c.Abort()
		return
	}
	cost := max(price.EstimatedCost, price.HoldAmount)
	if c.GetBool(cliQuoteOnly) {
		eval, qErr := evaluateCLIQuoteFunding(c.Request.Context(), cliQuoteStore(c), p.User.ID, cost, true, model)
		if qErr != nil {
			middleware.AbortWithError(c, http.StatusServiceUnavailable, "CLI_FUNDING_UNAVAILABLE", qErr.Error())
			return
		}
		revision, _ := json.Marshal(price)
		response.Success(c, characterQuote(c, gin.H{
			"model":                 model,
			"expected_output_count": n,
			"estimated_max_cost":    cost,
			"currency":              price.Currency,
			"pricing_revision":      cliHash(revision),
			"funding_source":        "balance_or_bonus",
			"bonus_balance_allowed": true,
			"dry_run":               true,
			"billing":               buildCLIQuoteBillingPayload(eval, "balance_or_bonus"),
		}))
		c.Abort()
		return
	}
	if !cliFunding(c, p.User.ID, cost, true, model) {
		return
	}
	hold := cost
	SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
		if model != "" {
			m.Model = model
		}
		if hold > 0 {
			m.HoldAmount = &hold
		}
		if price.Currency != "" {
			m.Currency = price.Currency
		}
	})
}

func peekModelFieldFromRaw(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var head struct {
		Model       string `json:"model"`
		TargetModel string `json:"target_model"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return ""
	}
	model := firstNonEmpty(strings.TrimSpace(head.Model), strings.TrimSpace(head.TargetModel))
	if len(model) > 96 {
		model = model[:96]
	}
	return model
}

func buildVideoStudioActivityMeta(q studioSubmission) *service.MediaActivityMeta {
	m := &service.MediaActivityMeta{}
	if q.Seconds > 0 && q.Seconds <= 300 {
		m.DurationSec = q.Seconds
	}
	m.Resolution = firstNonEmpty(strings.TrimSpace(q.Resolution), strings.TrimSpace(q.Size))
	if len(m.Resolution) > 32 {
		m.Resolution = m.Resolution[:32]
	}
	hasFirst := strings.TrimSpace(q.First) != ""
	hasLast := strings.TrimSpace(q.Last) != ""
	hasRefImg := hasFirst
	hasRefVideo := false
	for _, ref := range q.References {
		switch studioMediaKind(ref) {
		case "video":
			hasRefVideo = true
		case "image":
			hasRefImg = true
		}
	}
	for _, item := range q.Media {
		switch item.Type {
		case "first_frame":
			hasFirst = true
			hasRefImg = true
		case "last_frame":
			hasLast = true
		case "reference_image":
			hasRefImg = true
		case "reference_video":
			hasRefVideo = true
		}
	}
	m.HasReferenceImage = hasRefImg
	switch strings.ToLower(strings.TrimSpace(q.VideoMode)) {
	case "extend":
		m.Mode = "extend"
	case "edit":
		m.Mode = "edit"
	default:
		switch {
		case hasFirst && hasLast:
			m.Mode = "first_last_frame"
		case hasRefImg || hasRefVideo || len(q.References) > 0 || len(q.Media) > 0:
			m.Mode = "image_to_video"
		case strings.TrimSpace(q.Prompt) != "":
			m.Mode = "text_to_video"
		}
	}
	if m.IsEmpty() {
		return nil
	}
	return m
}

func buildBatchImageActivityMeta(q service.BatchImageSubmitRequest) *service.MediaActivityMeta {
	m := &service.MediaActivityMeta{}
	totalImages := 0
	hasRef := len(q.SharedReferenceImages) > 0
	hasPrompt := false
	for _, item := range q.Items {
		cnt := item.OutputCount
		if cnt <= 0 {
			cnt = 1
		}
		totalImages += cnt
		if len(item.ReferenceImages) > 0 {
			hasRef = true
		}
		if strings.TrimSpace(item.Prompt) != "" {
			hasPrompt = true
		}
	}
	if totalImages > 0 && totalImages <= 1000 {
		m.ImageCount = totalImages
	}
	m.Resolution = strings.TrimSpace(q.ImageSize)
	if len(m.Resolution) > 32 {
		m.Resolution = m.Resolution[:32]
	}
	m.AspectRatio = strings.TrimSpace(q.AspectRatio)
	if len(m.AspectRatio) > 16 {
		m.AspectRatio = m.AspectRatio[:16]
	}
	m.HasReferenceImage = hasRef
	if hasRef {
		m.Mode = "image_to_image"
	} else if hasPrompt {
		m.Mode = "text_to_image"
	}
	if m.IsEmpty() {
		return nil
	}
	return m
}
