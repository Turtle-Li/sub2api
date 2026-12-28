package handler

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type cliDirectorRequest struct {
	Characters        []string `json:"characters,omitempty"`
	CharacterRevision string   `json:"character_revision,omitempty"`
	CharacterSlots    []string `json:"character_slots,omitempty"`
	CharacterMode     string   `json:"character_mode,omitempty"`
	NoCharacterPrompt bool     `json:"no_character_prompt,omitempty"`
	Mode              string   `json:"mode"`
	Model             string   `json:"model,omitempty"`
	Prompt            string   `json:"prompt,omitempty"`
	Instruction       string   `json:"instruction,omitempty"`
	Action            string   `json:"action,omitempty"`
	Preset            string   `json:"preset,omitempty"`
	ShotCount         int      `json:"shot_count,omitempty"`
	IncludeNarration  *bool    `json:"include_narration,omitempty"`
	BoardID           string   `json:"board_id,omitempty"`
	NodeID            string   `json:"node_id,omitempty"`
	SourceNodeID      string   `json:"source_node_id,omitempty"`
	SourceEdgeRole    string   `json:"source_edge_role,omitempty"`
	Apply             bool     `json:"apply,omitempty"`
	MaxOutputTokens   int      `json:"max_output_tokens,omitempty"`
}

type cliDirectorOperation struct {
	store service.CLIPaidStore
	key   service.CLIPaidKey
	quote bool
	user  *service.User
	grant *service.CLIOAuthGrant
}

func (h *CLIOAuthHandler) cliDirectorOp(c *gin.Context, quote bool) (cliDirectorOperation, bool) {
	var op cliDirectorOperation
	p := middleware.GetCLIPrincipal(c)
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || !validCLIPaidQuery(q) || c.GetHeader("Content-Encoding") != "" {
		response.BadRequest(c, "Invalid query or encoding")
		return op, false
	}
	if p == nil || p.User == nil || p.Grant == nil {
		response.Forbidden(c, "CLI grant required")
		return op, false
	}
	op.user = p.User
	op.grant = p.Grant
	op.quote = quote || q.Get("dry_run") == "true"

	vals := c.Request.Header.Values("Idempotency-Key")
	if !op.quote && (len(vals) != 1 || !validCLIKey(vals[0])) {
		middleware.AbortWithError(c, http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "Supply one 8–128 character visible ASCII key")
		return op, false
	}
	op.store = h.oauth.PaidStore()
	if h.settings == nil || (!op.quote && op.store == nil) {
		middleware.AbortWithError(c, http.StatusServiceUnavailable, "CLI_IDEMPOTENCY_UNAVAILABLE", "No request admitted")
		return op, false
	}
	op.key = service.CLIPaidKey{
		UserID:    p.User.ID,
		GrantID:   p.Grant.ID,
		Operation: "canvas:director",
		KeyHash:   cliHash([]byte(c.GetHeader("Idempotency-Key"))),
	}
	c.Request = c.Request.WithContext(service.WithPermanentMediaFunding(c.Request.Context()))
	return op, true
}

func (o *cliDirectorOperation) claim(c *gin.Context, hash string) bool {
	if o.quote {
		return true
	}
	o.key.RequestHash = hash
	id := o.key.OperationID()
	setCLIOperationHeader(c, id)
	r, owned, err := o.store.ClaimCLI(c.Request.Context(), o.key, "")
	if err != nil {
		cliPending(c, http.StatusServiceUnavailable, "CLI_IDEMPOTENCY_UNAVAILABLE", id, "")
		return false
	}
	if owned {
		return true
	}
	if r.RequestHash != hash {
		middleware.AbortWithError(c, http.StatusConflict, "IDEMPOTENCY_CONFLICT", "Request differs")
		return false
	}
	if r.Code >= 200 && r.Code < 600 && json.Valid(r.Body) {
		c.Header("X-Idempotency-Replayed", "true")
		c.Data(r.Code, "application/json", r.Body)
	} else {
		cliPending(c, http.StatusConflict, "IDEMPOTENCY_IN_PROGRESS", id, r.Resource)
	}
	return false
}

func (o cliDirectorOperation) finish(c *gin.Context, state string, status int, data any, resource string) {
	b, _ := json.Marshal(data)
	if !o.quote && o.store != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
		defer cancel()
		if err := o.store.FinishCLI(ctx, o.key, service.CLIPaidReceipt{State: state, Resource: resource, Code: status, Body: b}); err != nil {
			if !c.Writer.Written() {
				cliPending(c, http.StatusServiceUnavailable, "CLI_IDEMPOTENCY_UNAVAILABLE", o.key.OperationID(), resource)
			}
			return
		}
	}
	if !c.Writer.Written() {
		c.Data(status, "application/json", b)
	}
}

func (o cliDirectorOperation) reject(c *gin.Context, err error) {
	if errors.Is(err, service.ErrInsufficientBalance) {
		msg := strings.TrimSpace(infraerrors.FromError(err).Message)
		if msg == "" || strings.EqualFold(msg, "insufficient balance") {
			msg = "当前个人可用永久余额不足（AI 导演仅支持永久余额扣费，不支持赠金/体验金），请先充值后再试。"
		}
		err = infraerrors.New(http.StatusPaymentRequired, "INSUFFICIENT_BALANCE", msg)
	}
	ae := infraerrors.FromError(err)
	status := int(ae.Code)
	if status < 400 || status >= 600 {
		status = http.StatusBadGateway
	}
	o.finish(c, "failed", status, response.Response{Code: status, Reason: ae.Reason, Message: ae.Message}, "")
}

// CLIDirectorCapabilities returns the live AI Director model directory, synced
// pricing, modes, presets, and agent usage hints for CLI discovery.
func (h *CLIOAuthHandler) CLIDirectorCapabilities(gw *OpenAIGatewayHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := middleware.GetCLIPrincipal(c)
		if p == nil || p.User == nil {
			response.Forbidden(c, "CLI grant required")
			return
		}
		ctx := c.Request.Context()
		if h.caps != nil {
			out, err := h.caps.ForUserWithOptions(ctx, p.User, service.CapabilityQueryOptions{Modules: []string{"director"}})
			if err == nil {
				if mods, ok := out["modules"].(map[string]any); ok {
					if dirMod, ok := mods["director"].(map[string]any); ok {
						response.Success(c, dirMod)
						return
					}
				}
			}
		}
		if h.settings == nil || gw == nil || gw.gatewayService == nil || gw.apiKeyService == nil {
			response.ErrorFrom(c, service.ErrDirectorWalletUnavailable)
			return
		}
		wCfg, err := h.settings.CanvasDirectorWalletConfig(ctx)
		if response.ErrorFrom(c, err) {
			return
		}
		wallet, err := gw.gatewayService.ResolveDirectorWallet(ctx, gw.apiKeyService, wCfg, p.User)
		if err != nil {
			response.Success(c, gin.H{
				"enabled":               false,
				"delegable":             false,
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"modes":                 []string{service.CanvasDirectorModeStoryboard, service.CanvasDirectorModeScriptBreakdown, service.CanvasDirectorModeOptimize, service.CanvasDirectorModeAssistant},
				"presets":               service.DirectorPresets(),
				"polish_actions":        service.DirectorPolishActions(),
				"models":                []any{},
			})
			return
		}
		response.Success(c, gin.H{
			"enabled":               true,
			"delegable":             true,
			"default_model":         wallet.DefaultModel,
			"rate_multiplier":       wallet.EffectiveRateMultiplier,
			"currency":              wallet.Currency,
			"funding_source":        "permanent_balance_only",
			"bonus_balance_allowed": false,
			"modes":                 []string{service.CanvasDirectorModeStoryboard, service.CanvasDirectorModeScriptBreakdown, service.CanvasDirectorModeOptimize, service.CanvasDirectorModeAssistant},
			"presets":               service.DirectorPresets(),
			"polish_actions":        service.DirectorPolishActions(),
			"max_shots":             service.CanvasStoryboardMaxShots,
			"min_shots":             service.CanvasStoryboardMinShots,
			"max_anchors":           service.CanvasStoryboardMaxAnchors,
			"models":                wallet.Models,
		})
	}
}

// CLIDirector handles POST /api/v1/cli/v1/director/quote (quote=true) and
// POST /api/v1/cli/v1/director/run (quote=false).
func (h *CLIOAuthHandler) CLIDirector(gw *OpenAIGatewayHandler, canvas *CreativeCanvasHandler, quote bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		op, ok := h.cliDirectorOp(c, quote)
		if !ok {
			return
		}
		if h.cfg == nil || !h.cfg.Gateway.CreativeCanvasEnabled || gw == nil || gw.gatewayService == nil || gw.apiKeyService == nil {
			middleware.AbortWithError(c, http.StatusServiceUnavailable, "DIRECTOR_WALLET_UNAVAILABLE", "AI Director internal wallet is unavailable")
			return
		}
		raw, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil || len(raw) == 0 {
			response.BadRequest(c, "Expected JSON body")
			return
		}
		var req cliDirectorRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			response.BadRequest(c, "Invalid JSON body")
			return
		}
		mode, modeOK := service.NormalizeCanvasDirectorMode(req.Mode)
		if !modeOK {
			response.BadRequest(c, "mode must be one of storyboard, script_breakdown, optimize, assistant")
			return
		}
		req.Mode = mode
		req.BoardID = strings.TrimSpace(req.BoardID)
		req.NodeID = strings.TrimSpace(req.NodeID)
		req.SourceNodeID = strings.TrimSpace(req.SourceNodeID)
		req.SourceEdgeRole = strings.TrimSpace(req.SourceEdgeRole)

		if req.Apply {
			if mode != service.CanvasDirectorModeStoryboard {
				response.BadRequest(c, "apply=true is only supported in storyboard mode")
				return
			}
			if req.BoardID == "" {
				response.BadRequest(c, "board_id is required when apply=true")
				return
			}
			if !slices.Contains(op.grant.Scopes, useraccess.CanvasWrite) {
				middleware.AbortWithError(c, http.StatusForbidden, "CLI_SCOPE_REQUIRED", "Missing required CLI scope: "+useraccess.CanvasWrite)
				return
			}
		}
		if req.BoardID != "" && !slices.Contains(op.grant.Scopes, useraccess.CanvasRead) && !slices.Contains(op.grant.Scopes, useraccess.CanvasWrite) {
			middleware.AbortWithError(c, http.StatusForbidden, "CLI_SCOPE_REQUIRED", "Missing required CLI scope: "+useraccess.CanvasRead)
			return
		}
		if req.MaxOutputTokens < 0 || req.MaxOutputTokens > 16000 {
			response.BadRequest(c, "max_output_tokens must be between 0 and 16000")
			return
		}

		ctx := c.Request.Context()
		var board *service.CreativeCanvas
		if req.BoardID != "" {
			if canvas == nil || canvas.store == nil {
				middleware.AbortWithError(c, http.StatusServiceUnavailable, "CANVAS_UNAVAILABLE", "Creative Canvas is unavailable")
				return
			}
			loaded, bErr := canvas.store.Get(ctx, op.user.ID, req.BoardID)
			if bErr != nil {
				canvasErr(c, bErr)
				return
			}
			board = &loaded
		}

		sysPrompt, userPrompt, pErr := service.BuildDirectorPrompt(service.CanvasDirectorRunInput{
			Mode:             mode,
			Prompt:           req.Prompt,
			Instruction:      req.Instruction,
			Action:           req.Action,
			Preset:           req.Preset,
			ShotCount:        req.ShotCount,
			IncludeNarration: req.IncludeNarration,
			NodeID:           req.NodeID,
			SourceNodeID:     req.SourceNodeID,
			SourceEdgeRole:   req.SourceEdgeRole,
		}, board)
		if pErr != nil {
			response.BadRequest(c, pErr.Error())
			return
		}

		if !req.NoCharacterPrompt {
			userPrompt += characterDirectorData(characterPlan(c))
		}
		reqHash := cliHash(raw)
		if !op.claim(c, reqHash) {
			return
		}

		wCfg, err := h.settings.CanvasDirectorWalletConfig(ctx)
		if err != nil {
			op.reject(c, err)
			return
		}
		wallet, err := gw.gatewayService.ResolveDirectorWallet(ctx, gw.apiKeyService, wCfg, op.user)
		if err != nil {
			op.reject(c, err)
			return
		}
		selectedModel, modelOK := wallet.FindModel(req.Model)
		if !modelOK {
			op.reject(c, service.ErrDirectorModelNotSupported)
			return
		}

		maxOut := req.MaxOutputTokens
		if maxOut <= 0 {
			maxOut = service.DirectorMaxOutputTokensForMode(mode)
		}
		quoteResult, err := gw.gatewayService.EstimateDirectorQuote(wallet, selectedModel.ID, mode, sysPrompt, userPrompt, maxOut)
		if err != nil {
			op.reject(c, err)
			return
		}

		if op.quote {
			payload := gin.H{
				"dry_run":                     true,
				"mode":                        quoteResult.Mode,
				"model":                       quoteResult.Model,
				"default_model":               wallet.DefaultModel,
				"rate_multiplier":             quoteResult.RateMultiplier,
				"estimated_input_tokens":      quoteResult.EstimatedInputTokens,
				"estimated_min_output_tokens": quoteResult.EstimatedMinOutputTokens,
				"estimated_max_output_tokens": quoteResult.EstimatedMaxOutputTokens,
				"estimated_min_cost":          quoteResult.EstimatedMinCost,
				"estimated_max_cost":          quoteResult.EstimatedMaxCost,
				"currency":                    quoteResult.Currency,
				"funding_source":              "permanent_balance_only",
				"bonus_balance_allowed":       false,
				"board_id":                    req.BoardID,
				"apply":                       req.Apply,
			}
			if op.store != nil {
				minNeed := math.Max(quoteResult.EstimatedMinCost, 1e-8)
				eval, qErr := evaluateCLIQuoteFunding(ctx, op.store, op.user.ID, minNeed, false, selectedModel.ID)
				if qErr != nil {
					op.reject(c, qErr)
					return
				}
				payload["billing"] = buildCLIQuoteBillingPayload(eval, "permanent_balance_only")
			}
			response.Success(c, characterQuote(c, payload))
			return
		}

		// Permanent balance preflight with team-first priority (allowBonus = false).
		if op.store != nil {
			minNeed := math.Max(quoteResult.EstimatedMinCost, 1e-8)
			if teamStore, ok := op.store.(service.CLITeamBillingStore); ok {
				eval := service.EvaluateCLIBilling(ctx, teamStore, op.user.ID, minNeed, false, selectedModel.ID)
				if eval.Err != nil {
					op.reject(c, eval.Err)
					return
				}
				c.Request = c.Request.WithContext(service.WithCLIBillingDecision(ctx, eval.Decision))
				SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
					m.TeamID = eval.Decision.TeamID
				})
				ctx = c.Request.Context()
			} else {
				canFund, fundErr := op.store.CanFundCLI(ctx, op.user.ID, minNeed, false)
				if fundErr != nil {
					op.reject(c, fundErr)
					return
				}
				if !canFund {
					op.reject(c, service.ErrInsufficientBalance)
					return
				}
			}
		}

		upstreamReq := map[string]any{
			"model":        selectedModel.ID,
			"instructions": sysPrompt,
			"input": []map[string]any{
				{
					"role": "user",
					"content": []map[string]any{
						{"type": "input_text", "text": userPrompt},
					},
				},
			},
			"max_output_tokens": maxOut,
			"stream":            false,
		}
		upstreamBody, err := json.Marshal(upstreamReq)
		if err != nil {
			op.reject(c, err)
			return
		}

		execRes, execErr := gw.executeDirectorWalletResponses(
			c,
			wallet,
			op.user,
			selectedModel.ID,
			upstreamBody,
			"/api/v1/cli/v1/director/run",
			false,
		)
		if execErr != nil {
			op.reject(c, execErr)
			return
		}
		if execRes.BillingErr != nil {
			// The upstream call already completed. Keep the result replayable.
			logger.LegacyPrintf("handler.cli_director", "usage settlement failed: user_id=%d account_id=%d reason=%s error_type=%T",
				op.user.ID, execRes.Account.ID, infraerrors.Reason(execRes.BillingErr), execRes.BillingErr)
		}

		text, responseID, parseTextErr := service.ExtractOpenAIResponsesText(execRes.Body)
		if parseTextErr != nil {
			op.reject(c, infraerrors.New(http.StatusBadGateway, "DIRECTOR_EMPTY_OUTPUT", parseTextErr.Error()))
			return
		}
		if responseID == "" && execRes.ForwardResult != nil {
			responseID = execRes.ForwardResult.RequestID
		}

		usageMap := gin.H{
			"input_tokens":      0,
			"output_tokens":     0,
			"cache_read_tokens": 0,
		}
		if execRes.ForwardResult != nil {
			usageMap["input_tokens"] = execRes.ForwardResult.Usage.InputTokens
			usageMap["output_tokens"] = execRes.ForwardResult.Usage.OutputTokens
			usageMap["cache_read_tokens"] = execRes.ForwardResult.Usage.CacheReadInputTokens
		}

		resultPayload := gin.H{
			"mode":                  mode,
			"model":                 selectedModel.ID,
			"response_id":           responseID,
			"usage":                 usageMap,
			"actual_cost":           execRes.ActualCost,
			"rate_multiplier":       wallet.EffectiveRateMultiplier,
			"currency":              wallet.Currency,
			"funding_source":        "permanent_balance_only",
			"bonus_balance_allowed": false,
		}

		resourceID := responseID
		switch mode {
		case service.CanvasDirectorModeStoryboard:
			revision := int64(1)
			if board != nil && board.Revision > 0 {
				revision = board.Revision
			}
			parsed, bpErr := service.ParseDirectorStoryboardBlueprint(text, service.DirectorStoryboardParseOptions{
				Revision:       revision,
				SourceNodeID:   req.SourceNodeID,
				SourceEdgeRole: req.SourceEdgeRole,
			})
			if bpErr != nil {
				op.reject(c, infraerrors.New(http.StatusBadGateway, "DIRECTOR_INVALID_BLUEPRINT", bpErr.Error()))
				return
			}
			parsed.StoryboardRequest.AttachCharacters(characterPlan(c))
			resultPayload["blueprint"] = parsed.Blueprint
			resultPayload["storyboard_request"] = parsed.StoryboardRequest
			resultPayload["applied"] = false

			if req.Apply && board != nil && canvas != nil {
				latest, gErr := canvas.store.Get(ctx, op.user.ID, req.BoardID)
				if gErr != nil {
					op.reject(c, gErr)
					return
				}
				applyReq := parsed.StoryboardRequest
				applyReq.Revision = latest.Revision
				compiled, cErr := applyReq.Compile(latest.Document)
				if cErr != nil {
					op.reject(c, infraerrors.BadRequest("CANVAS_STORYBOARD_INVALID", cErr.Error()))
					return
				}
				saved, ok := canvas.saveCanvasDirectorEditForBoard(c, op.user.ID, req.BoardID, latest, compiled.Document, compiled.Lineage)
				if !ok {
					// saveCanvasDirectorEditForBoard already wrote an error response.
					return
				}
				resultPayload["applied"] = true
				resultPayload["board_id"] = req.BoardID
				resultPayload["canvas"] = saved
				resultPayload["created"] = compiled.Created
				resourceID = req.BoardID
			}
		case service.CanvasDirectorModeScriptBreakdown:
			breakdown, parseErr := service.ParseDirectorScriptBreakdown(text)
			if parseErr != nil {
				op.reject(c, infraerrors.New(http.StatusBadGateway, "DIRECTOR_INVALID_BREAKDOWN", parseErr.Error()))
				return
			}
			resultPayload["breakdown"] = breakdown
		case service.CanvasDirectorModeOptimize:
			opt := service.ParseDirectorOptimizeOutput(text)
			resultPayload["output"] = opt
			resultPayload["optimized_prompt"] = opt.OptimizedPrompt
		case service.CanvasDirectorModeAssistant:
			resultPayload["reply"] = strings.TrimSpace(text)
		}

		op.finish(c, "succeeded", http.StatusOK, response.Response{Code: 0, Message: "success", Data: resultPayload}, resourceID)
	}
}
