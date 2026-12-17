package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	infra "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// This context value is installed only after OAuth admission, durable claim,
// group consent, model policy and wallet-account validation. No client headers.
type cliTTSDispatch struct {
	gw                    *OpenAIGatewayHandler
	key                   *service.APIKey
	account               *service.Account
	op, model, priceModel string
	mapping               service.ChannelMappingResult
	chars                 int
	billed                bool
}

func cliSpeech(c *gin.Context) *cliTTSDispatch {
	v, _ := c.Get("cli_wallet_tts")
	s, _ := v.(*cliTTSDispatch)
	return s
}
func (s *cliTTSDispatch) pick(c *gin.Context, failed map[int64]struct{}, pinned int64, model string) (*service.AccountSelectionResult, error) {
	if pinned > 0 && pinned != s.account.ID {
		return nil, service.ErrVoiceAccountUnavailable
	}
	if _, bad := failed[s.account.ID]; bad {
		return nil, service.ErrVoiceAccountUnavailable
	}
	return s.gw.gatewayService.SelectPinnedAccountForCustomVoice(c.Request.Context(), nil, s.account.ID, model)
}
func (s *cliTTSDispatch) settle(c *gin.Context, a *service.Account, upstream string, units *service.AudioUsage) {
	if a.ID != s.account.ID || s.billed {
		return
	}
	if units == nil {
		units = &service.AudioUsage{Mode: "tts", DurationOrUnits: float64(s.chars) / 1e6}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 20*time.Second)
	defer cancel()
	// Grok returns its endpoint ("tts") rather than a model identifier.
	if a.Platform == service.PlatformGrok {
		upstream = s.priceModel
	}
	s.billed = s.gw.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{AudioWalletOperation: s.op, DisallowBonusBalance: true, ChannelUsageFields: s.mapping.ToUsageFields(s.model, upstream), Result: &service.OpenAIForwardResult{Model: s.model, UpstreamModel: upstream, AudioUsage: units}, User: s.key.User, APIKey: s.key, Account: a, QuotaPlatform: a.Platform, InboundEndpoint: "/api/v1/cli/v1/audio/tts", APIKeyService: s.gw.apiKeyService}) == nil
}

// The existing adapters produce one bounded binary response. Keep it in the
// request only; never persist binary data in a CLI idempotency receipt.
type cliAudioBuffer struct {
	studioBuffer
	ctx context.Context
}

func (w *cliAudioBuffer) Write(p []byte) (int, error) {
	if len(p) > 64<<20-w.buf.Len() || httputil.ReserveRequestBodyMemory(w.ctx, int64(len(p))) != nil {
		w.overflow = true
		return 0, errors.New("audio response budget exceeded")
	}
	return w.buf.Write(p)
}
func (w *cliAudioBuffer) WriteString(p string) (int, error) { return w.Write([]byte(p)) }

func (h *CLIOAuthHandler) CLITTS(gw *OpenAIGatewayHandler, gem *GatewayHandler, quote bool) gin.HandlerFunc {
	return h.CLITTSWithAudio(gw, gem, nil, quote)
}

func (h *CLIOAuthHandler) CLITTSWithAudio(gw *OpenAIGatewayHandler, gem *GatewayHandler, audio *AudioStudioHandler, quote bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		o, ok := h.audioOperation(c, "audio:tts", quote)
		if !ok {
			return
		}
		if c.ContentType() != "application/json" {
			response.BadRequest(c, "Expected JSON")
			return
		}
		raw, e := httputil.ReadRequestBodyWithPrealloc(c.Request)
		var q struct {
			Model, Voice, Input string
			VoiceID             string  `json:"voice_id"`
			Text                string  `json:"text"`
			Format              string  `json:"response_format"`
			Speed               float64 `json:"speed"`
			Instructions        string  `json:"instructions"`
			BoardID             string  `json:"board_id,omitempty"`
			Title               string  `json:"title,omitempty"`
		}
		if e != nil || json.Unmarshal(raw, &q) != nil || q.Model == "" || !service.IsAudioWalletTTSModel(q.Model) || (q.Input != "" && q.Text != "" && q.Input != q.Text) || (q.VoiceID != "" && q.Voice != "" && q.Voice != q.VoiceID) {
			response.BadRequest(c, "Invalid speech request")
			return
		}
		if q.Input == "" {
			q.Input = q.Text
		}
		q.Input = strings.TrimSpace(q.Input)
		if q.Input == "" {
			response.BadRequest(c, "input required")
			return
		}
		if q.Voice == "" {
			q.Voice = q.VoiceID
		}
		q.BoardID = strings.TrimSpace(q.BoardID)
		q.Title = strings.TrimSpace(q.Title)
		if q.BoardID != "" {
			if !service.CanvasID(q.BoardID) {
				response.BadRequest(c, "Invalid board_id")
				return
			}
			p := middleware.GetCLIPrincipal(c)
			if p == nil || p.Grant == nil || !slices.Contains(p.Grant.Scopes, useraccess.CanvasWrite) {
				middleware.AbortWithError(c, 403, "CLI_SCOPE_REQUIRED", "Saving TTS audio to a canvas requires canvas:write scope")
				return
			}
			if audio == nil || audio.audioService == nil {
				response.Error(c, http.StatusServiceUnavailable, "Canvas audio storage is unavailable")
				return
			}
			if audio.canvasStore != nil {
				if _, err := audio.canvasStore.Get(c.Request.Context(), o.user.ID, q.BoardID); err != nil {
					canvasErr(c, err)
					return
				}
			}
		}
		q.VoiceID, q.Text = "", ""
		canonical, _ := json.Marshal(q)
		if !o.claim(c, cliHash(canonical), "") {
			return
		}
		ctx := c.Request.Context()
		var pinned *service.UserCustomVoice
		if q.Voice != "" {
			if gw.customVoiceService == nil {
				o.reject(c, service.ErrAudioWalletUnavailable)
				return
			}
			v, e := gw.customVoiceService.ResolveVoiceForUserTTS(ctx, o.user.ID, q.Voice)
			if e != nil {
				o.reject(c, e)
				return
			}
			if v.ForeignOwned {
				o.reject(c, infra.NotFound("CUSTOM_VOICE_NOT_FOUND", "Voice not found"))
				return
			}
			pinned = v.Voice
			if e = gw.gatewayService.CheckWalletVoiceBinding(ctx, gw.apiKeyService, pinned); e != nil {
				o.reject(c, e)
				return
			}
		}
		wallet, e := h.settings.AudioStudioWalletConfig(ctx)
		if e != nil {
			o.reject(c, e)
			return
		}
		g, pool, rev, e := o.wallet(c, h, gw, wallet, q.Model, service.MediaStudioAudio)
		if e != nil {
			o.reject(c, e)
			return
		}
		if pinned != nil {
			idx := slices.IndexFunc(pool, func(a *service.Account) bool {
				return a.ID == pinned.AccountID && (pinned.TargetModel == "" || q.Model == pinned.TargetModel || a.GetMappedModel(q.Model) == pinned.TargetModel)
			})
			if idx < 0 {
				o.reject(c, service.ErrVoiceAccountUnavailable)
				return
			}
			pool = pool[idx : idx+1]
		}
		if len(pool) == 0 {
			o.reject(c, service.ErrAudioWalletUnavailable)
			return
		}
		a := pool[0]
		ctx = service.WithResolvedTargetPlatform(ctx, a.Platform)
		c.Request = c.Request.WithContext(ctx)
		mapping, restricted := gw.gatewayService.ResolveChannelMappingAndRestrict(ctx, &g.ID, q.Model)
		if restricted {
			o.reject(c, service.ErrGroupNotAllowed)
			return
		}
		mapped := openAIChannelForwardModel(mapping, q.Model)
		if !a.IsModelSupported(mapped) {
			o.reject(c, service.ErrAudioWalletUnavailable)
			return
		}
		chars := service.CountGenericTTSBillableChars(q.Input)
		rule := "unicode_rune"
		if service.IsDashScopeTTSAccount(a, a.GetMappedModel(mapped)) {
			chars = service.CountQwenTTSBillableChars(q.Input)
			rule = "qwen_han2_no_ssml"
		}
		if a.Platform == service.PlatformGemini && gem == nil {
			o.reject(c, service.ErrAudioWalletUnavailable)
			return
		}
		priceModel := a.GetMappedModel(mapped)
		price, currency, e := gw.gatewayService.AudioCharQuote(ctx, o.user, g, a, q.Model, priceModel, mapping, chars)
		if e == nil {
			price = math.Round(price*1e6) / 1e6
			e = o.fund(ctx, price)
		}
		if e != nil {
			o.reject(c, e)
			return
		}
		if o.quote {
			response.Success(c, gin.H{"model": q.Model, "voice": q.Voice, "estimated_chars": chars, "char_counting_rule": rule, "estimated_max_cost": price, "currency": currency, "pricing_revision": cliHash([]byte(fmt.Sprintf("%s:%d:%s:%s:%s:%.12g", rev, g.ID, q.Model, priceModel, currency, price*1e6/float64(chars)))), "funding_source": "permanent_balance_only", "bonus_balance_allowed": false, "dry_run": true})
			return
		}
		key, e := gw.apiKeyService.AudioWalletIdentity(ctx, o.user, g)
		if e != nil {
			o.reject(c, e)
			return
		}
		middleware.BindVideoStudioWallet(c, key)
		state := &cliTTSDispatch{gw: gw, key: key, account: a, op: o.key.OperationID(), model: q.Model, priceModel: priceModel, mapping: mapping, chars: chars}
		c.Set("cli_wallet_tts", state)
		body := map[string]any{"model": q.Model, "input": q.Input}
		if q.Voice != "" {
			body["voice"] = q.Voice
		}
		if q.Format != "" {
			body["response_format"] = q.Format
		}
		if q.Speed != 0 {
			body["speed"] = q.Speed
		}
		if q.Instructions != "" {
			body["instructions"] = q.Instructions
		}
		if a.Platform == service.PlatformGrok {
			body = map[string]any{"text": q.Input, "voice_id": q.Voice}
		}
		b, _ := json.Marshal(body)
		requestmodel.ResetRequestBody(c.Request, b)
		old := c.Writer
		w := &cliAudioBuffer{studioBuffer: studioBuffer{ResponseWriter: old, header: make(http.Header), status: 200}, ctx: ctx}
		w.header.Set("X-Sub2-Billed-Chars", strconv.Itoa(chars))
		w.header.Set("X-Sub2-Char-Source", "local")
		func() {
			c.Writer = w
			defer func() { c.Writer = old }()
			switch a.Platform {
			case service.PlatformGemini:
				gem.GeminiOpenAIAudioSpeech(c)
			case service.PlatformGrok:
				gw.GrokVoice(c, "tts")
			default:
				gw.AudioSpeech(c)
			}
		}()
		if !state.billed || w.status != 200 || w.overflow || w.buf.Len() == 0 {
			if w.status >= 400 && w.status < 500 && !w.overflow && json.Valid(w.buf.Bytes()) {
				o.finish(c, "failed", w.status, json.RawMessage(w.buf.Bytes()), "", true)
				return
			}
			o.finish(c, "pending_reconcile", 503, cliPendingBody("AUDIO_TTS_PENDING_RECONCILE", state.op, ""), "", true)
			return
		}
		var savedAssetID string
		var assetSaveStatus string
		var assetSaveError string
		if q.BoardID != "" && audio != nil && audio.audioService != nil {
			title := q.Title
			if title == "" {
				runes := []rune(q.Input)
				if len(runes) > 36 {
					title = string(runes[:36]) + "…"
				} else {
					title = q.Input
				}
			}
			boardCopy := q.BoardID
			billingReqID := "cli-tts:" + state.op
			saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			asset, saveErr := audio.audioService.SaveCompletedAudio(
				saveCtx,
				o.user.ID,
				&boardCopy,
				service.CanvasAudioKindTTS,
				service.CanvasAudioSourceTTSGenerated,
				title,
				w.buf.Bytes(),
				w.header.Get("Content-Type"),
				q.Model,
				q.Voice,
				&billingReqID,
				&service.CanvasAudioMetadata{
					Text:         q.Input,
					VoiceID:      q.Voice,
					Model:        q.Model,
					Speed:        q.Speed,
					BillableChar: chars,
				},
			)
			saveCancel()
			if saveErr == nil && asset != nil {
				savedAssetID = asset.ID
				assetSaveStatus = "completed"
			} else {
				assetSaveStatus = "failed"
				if saveErr != nil {
					assetSaveError = saveErr.Error()
				} else {
					assetSaveError = "failed to save canvas audio asset"
				}
			}
		}
		replayData := gin.H{"operation_id": state.op, "status": "completed", "generation_status": "completed", "audio_replayable": false, "billed_chars": w.header.Get("X-Sub2-Billed-Chars")}
		if savedAssetID != "" {
			replayData["audio_asset_id"] = savedAssetID
		}
		if assetSaveStatus != "" {
			replayData["asset_save_status"] = assetSaveStatus
		}
		if assetSaveError != "" {
			replayData["asset_save_error"] = assetSaveError
		}
		o.finish(c, "completed", 200, response.Response{Message: "audio already generated; binary is not replayable", Data: replayData}, savedAssetID, false)
		if c.Writer.Written() {
			return
		}
		setCLITTSHeader(c, "Billed-Chars", w.header.Get("X-Sub2-Billed-Chars"))
		setCLITTSHeader(c, "Char-Source", w.header.Get("X-Sub2-Char-Source"))
		if savedAssetID != "" {
			setCLITTSHeader(c, "Audio-Asset-Id", savedAssetID)
		}
		if assetSaveStatus != "" {
			setCLITTSHeader(c, "Audio-Asset-Status", assetSaveStatus)
		}
		if assetSaveError != "" {
			setCLITTSHeader(c, "Audio-Asset-Error", assetSaveError)
		}
		c.Data(200, w.header.Get("Content-Type"), w.buf.Bytes())
	}
}
