package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	infra "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type audioOperation struct {
	store        service.CLIPaidStore
	voices       service.VoiceEnrollmentStore
	audioService *service.AudioStudioService
	key          service.CLIPaidKey
	quote        bool
	user         *service.User
}

func (h *CLIOAuthHandler) audioOperation(c *gin.Context, kind string, quote bool) (audioOperation, bool) {
	var op audioOperation
	p := middleware.GetCLIPrincipal(c)
	q, e := url.ParseQuery(c.Request.URL.RawQuery)
	if e != nil || !validCLIPaidQuery(q) || c.GetHeader("Content-Encoding") != "" {
		response.BadRequest(c, "Invalid query or encoding")
		return op, false
	}
	if p == nil || p.User == nil || p.Grant == nil {
		response.Forbidden(c, "CLI grant required")
		return op, false
	}
	op.user = p.User
	op.quote = quote || q.Get("dry_run") == "true"
	vals := c.Request.Header.Values("Idempotency-Key")
	if !op.quote && (len(vals) != 1 || !validCLIKey(vals[0])) {
		middleware.AbortWithError(c, 400, "IDEMPOTENCY_KEY_REQUIRED", "Supply one 8–128 character visible ASCII key")
		return op, false
	}
	op.store = h.oauth.PaidStore()
	var ok bool
	op.voices, ok = op.store.(service.VoiceEnrollmentStore)
	if !ok || h.settings == nil {
		middleware.AbortWithError(c, 503, "CLI_IDEMPOTENCY_UNAVAILABLE", "No request admitted")
		return op, false
	}
	op.key = service.CLIPaidKey{UserID: p.User.ID, GrantID: p.Grant.ID, Operation: kind, KeyHash: cliHash([]byte(c.GetHeader("Idempotency-Key")))}
	c.Request = c.Request.WithContext(service.WithPermanentMediaFunding(c.Request.Context()))
	return op, true
}
func (o *audioOperation) claim(c *gin.Context, hash, public string) bool {
	if o.quote {
		return true
	}
	o.key.RequestHash = hash
	id := o.key.OperationID()
	setCLIOperationHeader(c, id)
	r, owned, e := o.store.ClaimCLI(c.Request.Context(), o.key, public)
	if e != nil {
		cliPending(c, 503, "CLI_IDEMPOTENCY_UNAVAILABLE", id, "")
		return false
	}
	if owned {
		return true
	}
	if r.RequestHash != hash {
		middleware.AbortWithError(c, 409, "IDEMPOTENCY_CONFLICT", "Request differs")
		return false
	}
	if r.Code >= 200 && r.Code < 600 && json.Valid(r.Body) {
		body := r.Body
		if r.Code >= 200 && r.Code < 300 {
			body = o.projectReplayedAudioBody(c.Request.Context(), body, r.Resource)
		}
		c.Header("X-Idempotency-Replayed", "true")
		c.Data(r.Code, "application/json", body)
	} else {
		cliPending(c, 409, "IDEMPOTENCY_IN_PROGRESS", id, r.Resource)
	}
	return false
}

// projectReplayedAudioBody recomputes dynamic media_ref fetchability on idempotency
// replays so deleted, expired, or unpersisted audio assets never advertise stale
// fetchable=true/fetch_path commitments. Defaults conservatively to fetchable=false.
func (o *audioOperation) projectReplayedAudioBody(ctx context.Context, raw []byte, resource string) []byte {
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

	// Conservatively clear dynamic availability first.
	refMap["fetchable"] = false
	delete(refMap, "fetch_path")

	assetID := strings.TrimSpace(resource)
	if assetID == "" {
		if v, ok := target["audio_asset_id"].(string); ok {
			assetID = strings.TrimSpace(v)
		}
	}
	if assetID == "" {
		if v, ok := target["id"].(string); ok {
			assetID = strings.TrimSpace(v)
		}
	}
	if assetID != "" && service.CanvasID(assetID) && o.audioService != nil && o.user != nil {
		if live, err := o.audioService.PeekAssetForUser(ctx, o.user.ID, assetID); err == nil && live != nil && live.MediaRef != nil {
			if live.MediaRef.Fetchable && strings.TrimSpace(live.MediaRef.FetchPath) != "" {
				refMap["fetchable"] = true
				refMap["fetch_path"] = live.MediaRef.FetchPath
			}
		}
	}
	reencoded, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return reencoded
}

func (o audioOperation) finish(c *gin.Context, state string, status int, data any, resource string, emit bool) {
	o.finishWithLive(c, state, status, data, data, resource, emit)
}

func (o audioOperation) finishWithLive(c *gin.Context, state string, status int, storedData, liveData any, resource string, emit bool) {
	storedBytes, _ := json.Marshal(storedData)
	if !o.quote {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
		defer cancel()
		if err := o.store.FinishCLI(ctx, o.key, service.CLIPaidReceipt{State: state, Resource: resource, Code: status, Body: storedBytes}); err != nil {
			if !c.Writer.Written() {
				cliPending(c, 503, "CLI_IDEMPOTENCY_UNAVAILABLE", o.key.OperationID(), resource)
			}
			return
		}
	}
	if emit {
		liveBytes, _ := json.Marshal(liveData)
		c.Data(status, "application/json", liveBytes)
	}
}
func (o audioOperation) reject(c *gin.Context, err error) {
	if errors.Is(err, service.ErrInsufficientBalance) {
		msg := strings.TrimSpace(infra.FromError(err).Message)
		if msg == "" || strings.EqualFold(msg, "insufficient balance") {
			msg = "当前个人可用永久余额不足（本功能仅支持永久余额，不支持赠金），请先充值后再试。"
		}
		err = infra.New(402, "INSUFFICIENT_BALANCE", msg)
	}
	e := infra.FromError(err)
	o.finish(c, "failed", int(e.Code), response.Response{Code: int(e.Code), Reason: e.Reason, Message: e.Message}, "", true)
}
func (o audioOperation) pendingVoice(c *gin.Context, public string) {
	SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
		m.OperationID = o.key.OperationID()
		if public != "" {
			m.ResourceID = public
		}
		m.Status = service.MediaActivityStatusPendingReconcile
	})
	o.finish(c, "pending_reconcile", 503, gin.H{"code": "VOICE_ENROLL_PENDING_RECONCILE", "operation_id": o.key.OperationID(), "voice_public_id": public, "retry_policy": "poll_only"}, public, true)
}

func formatVoiceEnrollmentPriceLabel(price float64, currency string) string {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	if cur == "" {
		cur = "CNY"
	}
	if price <= 0 {
		return fmt.Sprintf("0 %s/个（免费）", cur)
	}
	return fmt.Sprintf("%s %s/个", strconv.FormatFloat(price, 'f', -1, 64), cur)
}

func prependVoiceQuotePriceMessage(billing gin.H, price float64, currency string) gin.H {
	if billing == nil || price <= 0 {
		return billing
	}
	priceLabel := formatVoiceEnrollmentPriceLabel(price, currency)
	msg, _ := billing["message"].(string)
	msg = strings.TrimSpace(msg)
	if msg == "" {
		billing["message"] = fmt.Sprintf("本次创建声纹预计费用 %s。", priceLabel)
		return billing
	}
	if strings.Contains(msg, priceLabel) {
		return billing
	}
	billing["message"] = fmt.Sprintf("本次创建声纹预计费用 %s。%s", priceLabel, msg)
	return billing
}
func (o audioOperation) wallet(c *gin.Context, h *CLIOAuthHandler, gw *OpenAIGatewayHandler, w service.AudioStudioWalletConfig, model string, kind service.MediaStudioKind) (*service.Group, []*service.Account, string, error) {
	ctx := c.Request.Context()
	g, as, err := gw.gatewayService.AudioWalletPool(ctx, gw.apiKeyService, w)
	if err != nil {
		return nil, nil, "", err
	}
	if !o.user.CanBindGroup(g.ID, g.IsExclusive) {
		return nil, nil, "", service.ErrGroupNotAllowed
	}
	snap, err := h.settings.CurrentMediaCatalogueDisplay(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	if snap.Models.Model(kind, model).Disabled {
		return nil, nil, "", service.ErrMediaStudioModelDisabled
	}
	pool := gw.gatewayService.AudioModelPool(ctx, g, as, model, kind)
	return g, pool, snap.Revision, nil
}
func (o audioOperation) fund(c *gin.Context, amount float64, model string) (service.CLITeamBillingDecision, error) {
	ctx := c.Request.Context()
	personal := service.CLITeamBillingDecision{ActorUserID: o.user.ID, BillingUserID: o.user.ID}
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return personal, service.ErrAudioWalletUnavailable
	}
	need := math.Max(amount, 1e-8)
	if teamStore, ok := o.store.(service.CLITeamBillingStore); ok {
		decision, err := service.ResolveCLIBillingDecisionWithModel(ctx, teamStore, o.user.ID, need, false, model)
		if err != nil {
			return personal, err
		}
		c.Request = c.Request.WithContext(service.WithCLIBillingDecision(ctx, decision))
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
			m.TeamID = decision.TeamID
		})
		return decision, nil
	}
	ok, err := o.store.CanFundCLI(ctx, o.user.ID, need, false)
	if err == nil && !ok {
		return personal, service.ErrInsufficientBalance
	}
	return personal, err
}

func (h *CLIOAuthHandler) CLIEnroll(gw *OpenAIGatewayHandler, quote bool) gin.HandlerFunc {
	return h.voiceEnrollment(gw, quote, false)
}

func (h *CLIOAuthHandler) WebEnroll(gw *OpenAIGatewayHandler, quote bool) gin.HandlerFunc {
	return h.voiceEnrollment(gw, quote, true)
}

func (h *CLIOAuthHandler) voiceEnrollment(gw *OpenAIGatewayHandler, quote, web bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var o audioOperation
		if web {
			c.Header("Cache-Control", "private, no-store")
			subject, ok := middleware.GetAuthSubjectFromContext(c)
			if !ok || subject.UserID <= 0 {
				response.Unauthorized(c, "请先登录")
				return
			}
			if c.Request.URL.RawQuery != "" || c.GetHeader("Content-Encoding") != "" {
				response.BadRequest(c, "不支持查询参数或压缩请求")
				return
			}
			o.quote = quote
			o.key = service.CLIPaidKey{UserID: subject.UserID, Operation: service.WebVoiceEnrollOperation}
		} else {
			var ok bool
			o, ok = h.audioOperation(c, "voice:enroll", quote)
			if !ok {
				return
			}
		}
		v, hash, err := parseVoiceEnrollment(c, o.quote, web)
		if err != nil {
			var size *http.MaxBytesError
			if errors.As(err, &size) {
				middleware.AbortWithError(c, 413, "VOICE_REQUEST_TOO_LARGE", "Enrollment request exceeds 16 MiB")
				return
			}
			if errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
				middleware.AbortWithError(c, 503, "VOICE_UPLOAD_BUSY", "Upload memory budget exhausted")
				return
			}
			middleware.AbortWithError(c, 400, "INVALID_VOICE_SAMPLE", "Supply a supported target_model and a local audio file")
			return
		}
		if web {
			if !quote {
				if !v.Consent {
					middleware.AbortWithError(c, 400, "VOICE_CONSENT_REQUIRED", "请先确认已获得声音样本的合法授权。")
					return
				}
				keys := c.Request.Header.Values("Idempotency-Key")
				key := v.RequestID
				if len(keys) == 1 && (key == "" || key == keys[0]) {
					key = keys[0]
				} else if len(keys) > 0 {
					key = ""
				}
				if !validCLIKey(key) {
					middleware.AbortWithError(c, 400, "IDEMPOTENCY_KEY_REQUIRED", "请提供一致的 Idempotency-Key 或 request_id（8–128 个可见 ASCII 字符）")
					return
				}
				o.key.KeyHash = cliHash([]byte(key))
			}
			if gw == nil || h.settings == nil || h.caps == nil {
				response.ErrorFrom(c, service.ErrAudioWalletUnavailable)
				return
			}
			o.store = h.oauth.PaidStore()
			o.voices, _ = o.store.(service.VoiceEnrollmentStore)
			o.user, err = gw.apiKeyService.GetActiveUserByID(c.Request.Context(), o.key.UserID)
			if err != nil || o.voices == nil || gw.gatewayService == nil {
				response.ErrorFrom(c, service.ErrAudioWalletUnavailable)
				return
			}
			c.Request = c.Request.WithContext(service.WithPermanentMediaFunding(c.Request.Context()))
		}
		public := ""
		if !o.quote {
			public = service.GenerateCustomVoicePublicID()
		}
		if !o.claim(c, hash, public) {
			return
		}
		if !o.quote {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				if model := strings.TrimSpace(v.Model); model != "" {
					m.Model = model
				}
				if public != "" {
					m.ResourceID = public
				}
				if opID := o.key.OperationID(); opID != "" {
					m.OperationID = opID
				}
				if name := strings.TrimSpace(v.Name); name != "" {
					if m.Meta == nil {
						m.Meta = &service.MediaActivityMeta{}
					}
					m.Meta.VoiceName = name
					m.Meta.CustomVoice = true
				}
			})
		}
		ctx := c.Request.Context()
		w, err := h.settings.AudioStudioWalletConfig(ctx)
		if err != nil {
			o.reject(c, err)
			return
		}
		limit, err := h.caps.MaxCustomVoices(ctx, o.user.ID, w)
		if err != nil {
			o.reject(c, err)
			return
		}
		var teamVoiceStatus *service.MemberTeamVoiceStatus
		if lookup, ok := o.voices.(service.TeamVoiceEnrollmentLookup); ok {
			teamVoiceStatus, err = lookup.TeamVoiceGrantStatus(ctx, o.user.ID)
			if err != nil {
				o.reject(c, err)
				return
			}
		}
		requestedScope := v.Scope
		if requestedScope == "" {
			requestedScope = "auto"
		}
		buildTeamQuotaPayload := func() gin.H {
			if teamVoiceStatus == nil || !teamVoiceStatus.InActiveTeam {
				return nil
			}
			teamAvail := teamVoiceStatus.TeamMaxVoices - teamVoiceStatus.TeamUsedVoices - teamVoiceStatus.TeamReservedCount
			if teamAvail < 0 {
				teamAvail = 0
			}
			return gin.H{
				"team_id":            teamVoiceStatus.TeamID,
				"team_name":          teamVoiceStatus.TeamName,
				"role":               teamVoiceStatus.TeamRole,
				"team_base_max":      teamVoiceStatus.TeamBaseMaxVoices,
				"team_max":           teamVoiceStatus.TeamMaxVoices,
				"team_used":          teamVoiceStatus.TeamUsedVoices,
				"team_reserved":      teamVoiceStatus.TeamReservedCount,
				"team_available":     teamAvail,
				"my_approved_grants": teamVoiceStatus.ApprovedRemaining,
				"can_enroll":         teamVoiceStatus.CanEnrollForTeam(),
			}
		}
		useTeamQuota := false
		switch requestedScope {
		case "personal":
			useTeamQuota = false
		case "team":
			useTeamQuota = true
		default:
			useTeamQuota = teamVoiceStatus != nil && teamVoiceStatus.CanEnrollForTeam()
		}
		showQuote := func(used, maxCap int, personalUsed int, scope string, billing gin.H) {
			personalRem := limit - personalUsed
			if personalRem < 0 {
				personalRem = 0
			}
			resp := gin.H{
				"target_model":          v.Model,
				"enrollment_price":      w.VoiceEnrollmentPrice,
				"estimated_cost":        w.VoiceEnrollmentPrice,
				"currency":              w.VoiceEnrollmentCurrency,
				"used_voices":           used,
				"max_voices":            maxCap,
				"requested_scope":       requestedScope,
				"owner_scope":           scope,
				"personal_quota":        gin.H{"max": limit, "used": personalUsed, "remaining": personalRem},
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"dry_run":               true,
			}
			if tq := buildTeamQuotaPayload(); tq != nil {
				resp["team_quota"] = tq
				resp["team_approved_grants"] = teamVoiceStatus.ApprovedRemaining
			}
			if billing != nil {
				resp["billing"] = prependVoiceQuotePriceMessage(billing, w.VoiceEnrollmentPrice, w.VoiceEnrollmentCurrency)
			}
			response.Success(c, resp)
		}
		if requestedScope == "team" && (teamVoiceStatus == nil || !teamVoiceStatus.InActiveTeam) {
			if !o.quote {
				o.reject(c, infra.Forbidden("TEAM_NOT_IN_ACTIVE_TEAM", "当前未加入活跃团队，无法创建团队共享声纹。"))
				return
			}
			personalUsed, _, err := o.voices.VoiceCounts(ctx, o.user.ID, nil)
			if err != nil {
				o.reject(c, err)
				return
			}
			showQuote(0, 0, personalUsed, "team", gin.H{
				"payer":                 "team",
				"sufficient":            false,
				"funding_source":        "permanent_balance_only",
				"fell_back_to_personal": false,
				"insufficient_code":     "TEAM_NOT_IN_ACTIVE_TEAM",
				"message":               "当前未加入活跃团队，无法创建团队共享声纹。",
			})
			return
		}
		if requestedScope == "team" && !teamVoiceStatus.CanEnrollForTeam() {
			if !o.quote {
				if teamVoiceStatus.TeamRole == "owner" || teamVoiceStatus.TeamRole == "admin" {
					o.reject(c, service.ErrTeamVoiceQuotaExhausted)
				} else {
					o.reject(c, service.ErrTeamVoiceApprovalRequired)
				}
				return
			}
			personalUsed, _, err := o.voices.VoiceCounts(ctx, o.user.ID, nil)
			if err != nil {
				o.reject(c, err)
				return
			}
			quotaBilling := gin.H{
				"payer":                 "team",
				"sufficient":            false,
				"funding_source":        "permanent_balance_only",
				"fell_back_to_personal": false,
			}
			if teamVoiceStatus.TeamRole == "owner" || teamVoiceStatus.TeamRole == "admin" {
				quotaBilling["insufficient_code"] = "TEAM_VOICE_QUOTA_EXHAUSTED"
				quotaBilling["message"] = "当前团队共享声纹槽位已满，请在团队工作区删除闲置声纹或向平台申请扩容。"
			} else {
				quotaBilling["insufficient_code"] = "TEAM_VOICE_APPROVAL_REQUIRED"
				quotaBilling["message"] = "当前团队声纹克隆需先由团队管理员审批配额后才能使用团队公账创建。"
			}
			showQuote(teamVoiceStatus.TeamUsedVoices, teamVoiceStatus.TeamMaxVoices, personalUsed, "team", quotaBilling)
			return
		}
		if !useTeamQuota && limit == 0 {
			if !o.quote {
				if requestedScope == "auto" && teamVoiceStatus != nil && teamVoiceStatus.InActiveTeam {
					if teamVoiceStatus.TeamRole == "owner" || teamVoiceStatus.TeamRole == "admin" {
						o.reject(c, service.ErrTeamVoiceQuotaExhausted)
					} else {
						o.reject(c, service.ErrTeamVoiceApprovalRequired)
					}
					return
				}
				o.reject(c, service.ErrVoiceQuota)
				return
			}
			used, _, err := o.voices.VoiceCounts(ctx, o.user.ID, nil)
			if err != nil {
				o.reject(c, err)
				return
			}
			quotaBilling := gin.H{
				"payer":                 "personal",
				"sufficient":            false,
				"funding_source":        "permanent_balance_only",
				"fell_back_to_personal": false,
				"insufficient_code":     "VOICE_QUOTA_EXCEEDED",
				"message":               "当前个人自定义声纹配额为 0（Lv.0 无个人声纹槽位，请升级个人会员等级或使用团队声纹配额）。",
			}
			if requestedScope == "auto" && teamVoiceStatus != nil && teamVoiceStatus.InActiveTeam {
				if teamVoiceStatus.TeamRole == "owner" || teamVoiceStatus.TeamRole == "admin" {
					quotaBilling["payer"] = "team"
					quotaBilling["insufficient_code"] = "TEAM_VOICE_QUOTA_EXHAUSTED"
					quotaBilling["message"] = "当前团队共享声纹槽位已满，请在团队工作区删除闲置声纹或向平台申请扩容。"
				} else {
					quotaBilling["payer"] = "team"
					quotaBilling["insufficient_code"] = "TEAM_VOICE_APPROVAL_REQUIRED"
					quotaBilling["message"] = "当前个人配额为 0，且团队声纹克隆需先由团队管理员审批配额后才能使用团队公账创建。"
				}
			}
			showQuote(used, limit, used, "personal", quotaBilling)
			return
		}
		g, pool, _, err := o.wallet(c, h, gw, w, v.Model, service.MediaStudioVoiceClone)
		if err != nil {
			o.reject(c, err)
			return
		}
		amt, currency, err := gw.gatewayService.EnrollmentSettlement(w)
		var decision service.CLITeamBillingDecision
		var quoteBilling gin.H
		if err == nil {
			if o.quote {
				if useTeamQuota {
					eval, qErr := evaluateCLIQuoteFunding(ctx, o.store, o.user.ID, math.Max(amt, 1e-8), false, v.Model)
					if qErr != nil {
						err = qErr
					} else {
						if requestedScope == "team" && (!eval.Sufficient || !eval.Decision.IsTeam()) {
							eval.Sufficient = false
							if eval.ReasonCode == "" {
								eval.ReasonCode = "TEAM_WALLET_UNAVAILABLE"
							}
							if eval.Decision.FellBackToPersonal || !eval.Decision.IsTeam() {
								eval.UserMessage = "团队钱包当前余额不足或未开启，已指定 scope=team 时不会静默降级到个人钱包。"
							}
						} else if eval.Sufficient && !eval.Decision.IsTeam() {
							useTeamQuota = false
						}
						quoteBilling = buildCLIQuoteBillingPayload(eval, "permanent_balance_only")
					}
				} else {
					// Personal voice quota: strictly evaluate personal permanent balance (never team wallet).
					eval := service.CLIBillingEvaluation{
						Decision:    service.CLITeamBillingDecision{ActorUserID: o.user.ID, BillingUserID: o.user.ID},
						Sufficient:  true,
						UserMessage: "本次使用个人声纹配额，将从个人永久余额扣费，当前余额充足。",
					}
					if amt > 0 {
						okFund, fundErr := o.store.CanFundCLI(ctx, o.user.ID, amt, false)
						if fundErr != nil {
							err = service.ErrAudioWalletUnavailable
						} else if !okFund {
							eval.Sufficient = false
							eval.HTTPStatus = http.StatusPaymentRequired
							eval.ReasonCode = "INSUFFICIENT_BALANCE"
							eval.DetailReason = "personal_insufficient"
							eval.UserMessage = "当前个人可用永久余额不足（个人声纹配额仅支持个人永久余额扣费，不扣团队钱包），请先充值后再试。"
						}
					}
					if err == nil {
						quoteBilling = buildCLIQuoteBillingPayload(eval, "permanent_balance_only")
					}
				}
			} else if useTeamQuota {
				decision, err = o.fund(c, amt, v.Model)
				if err == nil && !decision.IsTeam() {
					if requestedScope == "team" {
						// Explicitly requested team scope must never silently downgrade into a personal voice.
						err = infra.New(http.StatusPaymentRequired, "TEAM_WALLET_UNAVAILABLE", "团队钱包当前余额不足或未开通，已指定创建团队声纹时不会降级为个人声纹。")
					} else {
						// Team wallet fell back to personal wallet; downgrade to personal voice quota so
						// team shared voice slots are never mixed with personal billing.
						useTeamQuota = false
					}
				}
			} else {
				// Personal voice quota: strictly fund from member's own wallet (never debit team wallet for a private voice).
				if amt > 0 {
					okFund, fundErr := o.store.CanFundCLI(ctx, o.user.ID, amt, false)
					if fundErr != nil {
						err = service.ErrAudioWalletUnavailable
					} else if !okFund {
						err = service.ErrInsufficientBalance
					}
				}
				decision = service.CLITeamBillingDecision{ActorUserID: o.user.ID, BillingUserID: o.user.ID}
				c.Request = c.Request.WithContext(service.WithCLIBillingDecision(c.Request.Context(), decision))
			}
		}
		if err != nil {
			o.reject(c, err)
			return
		}
		if !o.quote {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				if cur := strings.TrimSpace(currency); cur != "" {
					m.Currency = cur
				}
				if useTeamQuota && decision.IsTeam() {
					m.TeamID = decision.TeamID
				} else {
					m.TeamID = nil
					if decision.FellBackToPersonal {
						m.PersonalFallback = true
					}
				}
			})
		}
		ctx = c.Request.Context()
		var ids []int64
		for _, a := range pool {
			ids = append(ids, a.ID)
		}
		used, counts, err := o.voices.VoiceCounts(ctx, o.user.ID, ids)
		if err != nil {
			o.reject(c, err)
			return
		}
		if !useTeamQuota && used >= limit {
			if requestedScope == "auto" && teamVoiceStatus != nil && teamVoiceStatus.InActiveTeam {
				if teamVoiceStatus.TeamRole == "owner" || teamVoiceStatus.TeamRole == "admin" {
					o.reject(c, service.ErrTeamVoiceQuotaExhausted)
				} else {
					o.reject(c, service.ErrTeamVoiceApprovalRequired)
				}
				return
			}
			o.reject(c, service.ErrVoiceQuota)
			return
		}
		if !slices.ContainsFunc(ids, func(id int64) bool { return counts[id] < w.AccountVoiceSoftLimit }) {
			o.reject(c, service.ErrVoiceCapacity)
			return
		}
		if o.quote {
			if useTeamQuota {
				showQuote(teamVoiceStatus.TeamUsedVoices, teamVoiceStatus.TeamMaxVoices, used, "team", quoteBilling)
			} else {
				showQuote(used, limit, used, "personal", quoteBilling)
			}
			return
		}
		key, err := gw.apiKeyService.AudioWalletIdentity(ctx, o.user, g)
		if err != nil {
			o.reject(c, err)
			return
		}
		op := o.key.OperationID()
		var teamIDForSlot *int64
		billingUIDForSlot := o.user.ID
		if useTeamQuota && decision.IsTeam() {
			teamIDForSlot = decision.TeamID
			billingUIDForSlot = decision.EffectiveBillingUserID()
			if amt > 0 {
				// ReserveVoice pre-reserves "voice:"+op in cli_team_budget_holds; pass it into
				// the billing decision so BillVoiceEnrollment captures (instead of double-debiting) the hold.
				decision.HoldRef = "voice:" + op
				decision.HoldAmount = amt
				ctx = service.WithCLIBillingDecision(ctx, decision)
				c.Request = c.Request.WithContext(ctx)
			}
			var concSvc *service.ConcurrencyService
			if gw != nil && gw.concurrencyHelper != nil {
				concSvc = gw.concurrencyHelper.concurrencyService
			}
			var billCache *service.BillingCacheService
			if gw != nil {
				billCache = gw.billingCacheService
			}
			releaseTeamGuard, guardErr := service.AcquireCLITeamRequestGuard(ctx, decision, concSvc, billCache)
			if guardErr != nil {
				o.reject(c, guardErr)
				return
			}
			defer releaseTeamGuard()
		}
		aid, err := o.voices.ReserveVoice(ctx, service.VoiceSlot{
			UserID: o.user.ID, BillingUserID: billingUIDForSlot, TeamID: teamIDForSlot, LedgerID: key.ID,
			Wallet: w, MaxCustomVoices: limit, Operation: op, PublicID: public, Model: v.Model,
			Name: v.Name, Language: v.Language, Description: v.Description, EligibleIDs: ids, SettlementCost: amt,
		})
		if err != nil {
			o.reject(c, err)
			return
		}
		if teamIDForSlot != nil && *teamIDForSlot > 0 && amt > 0 {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				hold := amt
				m.HoldAmount = &hold
				if cur := strings.TrimSpace(currency); cur != "" {
					m.Currency = cur
				}
			})
		}
		idx := slices.IndexFunc(pool, func(a *service.Account) bool { return a.ID == aid })
		if idx < 0 {
			o.pendingVoice(c, public)
			return
		}
		a := pool[idx]
		result, status, _, err := gw.gatewayService.EnrollDashScopeVoice(ctx, a, service.DashScopeVoiceEnrollRequest{TargetModel: v.Model, PreferredName: service.BuildDashScopePreferredName(o.user.ID, v.Name), AudioDataURI: v.Sample, Language: v.Language, Text: v.Text})
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if err != nil && status >= 400 && status < 500 && status != 408 {
			markVoiceRejectedMeta := func() {
				SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
					zero := 0.0
					m.ChargedAmount = &zero
					if cur := strings.TrimSpace(currency); cur != "" {
						m.Currency = cur
					}
					if teamIDForSlot != nil && *teamIDForSlot > 0 && amt > 0 {
						m.RefundState = service.MediaActivityRefundFull
					}
					m.Status = service.MediaActivityStatusFailed
				})
			}
			// If CosyVoice created an upstream voice before deployment failed and immediate upstream
			// deletion did not confirm erasure, keep the upstream voice ID in disabled_locally so
			// VoiceUpstreamReaper reclaims the 1000-slot cap while still refunding user grant/hold.
			if errors.Is(err, service.ErrVoiceDeployFailedUpstreamLeaked) && result != nil && result.UpstreamVoiceID != "" {
				if e := o.voices.TransitionVoice(finish, o.user.ID, op, "pending", "disabled_locally", result.UpstreamVoiceID); e == nil {
					markVoiceRejectedMeta()
					o.reject(c, infra.New(422, "VOICE_ENROLL_REJECTED", "Provider rejected enrollment"))
					return
				}
			} else if e := o.voices.TransitionVoice(finish, o.user.ID, op, "pending", "failed", ""); e == nil {
				markVoiceRejectedMeta()
				o.reject(c, infra.New(422, "VOICE_ENROLL_REJECTED", "Provider rejected enrollment"))
				return
			}
		}
		upstream := ""
		if result != nil && result.UpstreamVoiceID != "" {
			upstream = result.UpstreamVoiceID
		}
		if e := o.voices.TransitionVoice(finish, o.user.ID, op, "pending", "pending_reconcile", upstream); e != nil || err != nil || upstream == "" {
			o.pendingVoice(c, public)
			return
		}
		if gw.gatewayService.BillVoiceEnrollment(finish, key, a, op, amt, currency) != nil {
			o.pendingVoice(c, public)
			return
		}
		persistedStatus := "ready"
		var trErr error
		if statusStore, ok := o.voices.(service.VoiceTransitionStatusStore); ok {
			persistedStatus, trErr = statusStore.TransitionVoiceReturningStatus(finish, o.user.ID, op, "pending_reconcile", "ready", upstream)
		} else {
			trErr = o.voices.TransitionVoice(finish, o.user.ID, op, "pending_reconcile", "ready", upstream)
		}
		if trErr != nil {
			o.pendingVoice(c, public)
			return
		}
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
			if model := strings.TrimSpace(v.Model); model != "" {
				m.Model = model
			}
			m.OperationID = op
			m.ResourceID = public
			charged := amt
			m.ChargedAmount = &charged
			if cur := strings.TrimSpace(currency); cur != "" {
				m.Currency = cur
			}
			m.Status = service.MediaActivityStatusSucceeded
			if teamIDForSlot != nil && *teamIDForSlot > 0 {
				tid := *teamIDForSlot
				m.TeamID = &tid
			} else {
				m.TeamID = nil
			}
			if name := strings.TrimSpace(v.Name); name != "" {
				if m.Meta == nil {
					m.Meta = &service.MediaActivityMeta{}
				}
				m.Meta.VoiceName = name
				m.Meta.CustomVoice = true
			}
		})
		ownerScope := "personal"
		data := gin.H{
			"voice_id":            public,
			"public_id":           public,
			"name":                v.Name,
			"target_model":        v.Model,
			"status":              persistedStatus,
			"operation_id":        op,
			"enrollment_cost":     w.VoiceEnrollmentPrice,
			"enrollment_currency": w.VoiceEnrollmentCurrency,
			"owner_scope":         ownerScope,
		}
		if teamIDForSlot != nil && *teamIDForSlot > 0 {
			data["owner_scope"] = "team"
			data["team_id"] = *teamIDForSlot
		}
		respCode := 201
		respMsg := "success"
		if persistedStatus == "disabled_locally" {
			// Team was archived/suspended while enrollment was in-flight: billing settled,
			// local access disabled immediately, upstream slot queued for VoiceUpstreamReaper.
			respCode = 200
			respMsg = "voice enrollment settled, but team is no longer active; voice disabled and queued for upstream cleanup"
			data["team_archived"] = true
			data["upstream_cleanup_pending"] = true
			data["billed"] = true
		}
		o.finish(c, "completed", respCode, response.Response{Message: respMsg, Data: data}, public, true)
	}
}

func (h *CLIOAuthHandler) CLIDeleteVoice(gw *OpenAIGatewayHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := middleware.GetCLIPrincipal(c)
		store, ok := h.oauth.PaidStore().(service.VoiceEnrollmentStore)
		if !ok || p == nil || gw.customVoiceService == nil {
			response.ErrorFrom(c, service.ErrAudioWalletUnavailable)
			return
		}
		ctx := c.Request.Context()
		v, e := gw.customVoiceService.GetForUser(ctx, p.User.ID, c.Param("voice_id"))
		if errors.Is(e, service.ErrCustomVoiceNotFound) {
			response.NotFound(c, "Voice not found")
			return
		}
		if response.ErrorFrom(c, e) {
			return
		}
		if v.TeamID != nil && *v.TeamID > 0 {
			response.ErrorFrom(c, service.ErrTeamVoiceDeleteForbidden)
			return
		}
		if v.Status != "ready" {
			middleware.AbortWithError(c, 409, "VOICE_ENROLL_PENDING_RECONCILE", "Cannot delete an unsettled voice")
			return
		}
		erased, e := gw.eraseBoundVoice(ctx, v)
		if response.ErrorFrom(c, e) {
			return
		}
		if response.ErrorFrom(c, store.DisableVoice(ctx, p.User.ID, v.PublicID, erased)) {
			return
		}
		status := "disabled_locally"
		if erased {
			status = "deleted"
		}
		response.Success(c, gin.H{"deleted": true, "upstream_erased": erased, "status": status})
	}
}

// UserCustomVoiceSummary handles GET /api/v1/user/custom-voices/summary (JWT auth),
// returning dual-pool (personal + active team) voice quota status and current enrollment pricing.
func (h *CLIOAuthHandler) UserCustomVoiceSummary(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	if h == nil || h.settings == nil || h.caps == nil {
		response.ErrorFrom(c, service.ErrAudioWalletUnavailable)
		return
	}
	ctx := c.Request.Context()
	w, err := h.settings.AudioStudioWalletConfig(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	limit, err := h.caps.MaxCustomVoices(ctx, subject.UserID, w)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	personalUsed := 0
	var teamQuota gin.H
	defaultScope := "personal"
	if h.oauth != nil {
		if store, ok := h.oauth.PaidStore().(service.VoiceEnrollmentStore); ok {
			if cnt, _, cErr := store.VoiceCounts(ctx, subject.UserID, nil); cErr == nil {
				personalUsed = cnt
			}
		}
		if lookup, ok := h.oauth.PaidStore().(service.TeamVoiceEnrollmentLookup); ok {
			if st, tErr := lookup.TeamVoiceGrantStatus(ctx, subject.UserID); tErr == nil && st != nil && st.InActiveTeam {
				avail := st.TeamMaxVoices - st.TeamUsedVoices - st.TeamReservedCount
				if avail < 0 {
					avail = 0
				}
				canEnroll := st.CanEnrollForTeam()
				if canEnroll {
					defaultScope = "team"
				}
				teamQuota = gin.H{
					"team_id":            st.TeamID,
					"team_name":          st.TeamName,
					"role":               st.TeamRole,
					"team_base_max":      st.TeamBaseMaxVoices,
					"team_max":           st.TeamMaxVoices,
					"team_used":          st.TeamUsedVoices,
					"team_reserved":      st.TeamReservedCount,
					"team_available":     avail,
					"my_approved_grants": st.ApprovedRemaining,
					"can_enroll":         canEnroll,
				}
			}
		}
	}
	personalRem := limit - personalUsed
	if personalRem < 0 {
		personalRem = 0
	}
	models, defaultModel := h.caps.WalletVoiceCloneModels(ctx, subject.UserID, w)
	out := gin.H{
		"models":               models,
		"default_model":        defaultModel,
		"currency":             w.VoiceEnrollmentCurrency,
		"enrollment_price":     w.VoiceEnrollmentPrice,
		"enrollment_currency":  w.VoiceEnrollmentCurrency,
		"default_enroll_scope": defaultScope,
		"personal_quota": gin.H{
			"max":       limit,
			"used":      personalUsed,
			"remaining": personalRem,
		},
	}
	if teamQuota != nil {
		out["team_quota"] = teamQuota
	}
	response.Success(c, out)
}

// A false result never claims erasure: the provider might still hold the voice.
func (gw *OpenAIGatewayHandler) eraseBoundVoice(ctx context.Context, v *service.UserCustomVoice) (bool, error) {
	a, e := gw.gatewayService.GetAccountByID(ctx, v.AccountID)
	if e != nil && !errors.Is(e, service.ErrAccountNotFound) {
		return false, e
	}
	erased := false
	if a != nil && a.IsSchedulable() {
		switch v.Provider {
		case service.CustomVoiceProviderDashScope:
			erased = gw.gatewayService.DeleteDashScopeVoice(ctx, a, v.UpstreamVoiceID) == nil
		case service.CustomVoiceProviderGrok:
			erased = gw.gatewayService.DeleteGrokCustomVoice(ctx, a, v.UpstreamVoiceID) == nil
		}
	}
	return erased, nil
}
