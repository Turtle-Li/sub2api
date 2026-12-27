package handler

import (
	"bytes"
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
	dispatched            bool
	confirmedRejected     bool
	uncertain             bool
}

func (s *cliTTSDispatch) markDispatched(c *gin.Context) {
	if s != nil {
		s.dispatched = true
	}
	service.ClearUpstreamRawRejection(c)
}

func (s *cliTTSDispatch) markUncertain() {
	if s != nil {
		s.uncertain = true
		s.confirmedRejected = false
	}
}

// markConfirmedUpstreamRejection records whether a RAW upstream HTTP error proves the request
// was cleanly rejected without execution/billing. Ambiguous statuses (408/499/5xx), empty raw
// error bodies, or non-JSON raw error bodies (even if an adapter wraps them into synthetic JSON)
// are forced into uncertain so the pre-reserved team hold stays frozen for reconciliation.
func (s *cliTTSDispatch) markConfirmedUpstreamRejection(status int, rawBody []byte) {
	if s == nil {
		return
	}
	trimmed := bytes.TrimSpace(rawBody)
	if status >= 400 && status < 500 &&
		status != http.StatusRequestTimeout &&
		status != 499 &&
		len(trimmed) > 0 &&
		json.Valid(trimmed) {
		s.confirmedRejected = true
		return
	}
	s.uncertain = true
	s.confirmedRejected = false
}

func shouldReleaseCLITTSHold(state *cliTTSDispatch, w *cliAudioBuffer) bool {
	if state == nil || w == nil {
		return false
	}
	return !state.billed &&
		!state.uncertain &&
		(!state.dispatched || state.confirmedRejected) &&
		w.status >= 400 && w.status < 500 &&
		w.status != http.StatusRequestTimeout &&
		w.status != 499 &&
		!w.overflow && json.Valid(w.buf.Bytes())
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
		if audio != nil {
			o.audioService = audio.audioService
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
		if e != nil {
			o.reject(c, e)
			return
		}
		price = math.Round(price*1e6) / 1e6
		if o.quote {
			eval, qErr := evaluateCLIQuoteFunding(ctx, o.store, o.user.ID, math.Max(price, 1e-8), false, q.Model)
			if qErr != nil {
				o.reject(c, qErr)
				return
			}
			response.Success(c, characterQuote(c, gin.H{
				"model":                 q.Model,
				"voice":                 q.Voice,
				"estimated_chars":       chars,
				"char_counting_rule":    rule,
				"estimated_max_cost":    price,
				"currency":              currency,
				"pricing_revision":      cliHash([]byte(fmt.Sprintf("%s:%d:%s:%s:%s:%.12g", rev, g.ID, q.Model, priceModel, currency, price*1e6/float64(chars)))),
				"funding_source":        "permanent_balance_only",
				"bonus_balance_allowed": false,
				"dry_run":               true,
				"billing":               buildCLIQuoteBillingPayload(eval, "permanent_balance_only"),
			}))
			return
		}
		decision, e := o.fund(c, price, q.Model)
		if e != nil {
			o.reject(c, e)
			return
		}
		ctx = c.Request.Context()
		if decision.IsTeam() {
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
		var ttsHoldStore service.CLITeamHoldStore
		var ttsHoldRef string
		var ttsHoldAmount float64
		var ttsHoldReserved bool
		if decision.IsTeam() && price > 0 {
			if hs, ok := o.store.(service.CLITeamHoldStore); ok {
				ttsHoldRef = "tts:" + o.key.OperationID()
				ttsHoldAmount = price
				if holdErr := hs.ReserveCLITeamHold(ctx, *decision.TeamID, decision.EffectiveBillingUserID(), o.user.ID, ttsHoldRef, ttsHoldAmount, q.Model); holdErr != nil {
					o.reject(c, holdErr)
					return
				}
				ttsHoldStore = hs
				ttsHoldReserved = true
				decision.HoldRef = ttsHoldRef
				decision.HoldAmount = ttsHoldAmount
				ctx = service.WithCLIBillingDecision(ctx, decision)
				c.Request = c.Request.WithContext(ctx)
			}
		}
		var state *cliTTSDispatch
		var w *cliAudioBuffer
		// Explicit settlement state gate: ONLY release the pre-reserved team hold when we have
		// authoritative proof that the request was never sent upstream OR upstream explicitly
		// rejected it with a clean 4xx error. All pending_reconcile / uncertain / panic paths
		// MUST keep the hold frozen for persistent/admin reconciliation.
		releaseTTSHoldOnExit := false
		defer func() {
			if !ttsHoldReserved || ttsHoldStore == nil || !releaseTTSHoldOnExit {
				return
			}
			if state != nil && state.billed {
				return
			}
			relCtx, relCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer relCancel()
			if relErr := ttsHoldStore.ReleaseCLITeamHold(relCtx, *decision.TeamID, decision.EffectiveBillingUserID(), o.user.ID, ttsHoldRef, ttsHoldAmount); relErr != nil {
				fmt.Printf("[WARN] cli tts team hold release failed; queued for reconciler hold_ref=%s team_id=%d err=%v\n", ttsHoldRef, *decision.TeamID, relErr)
			}
		}()
		key, e := gw.apiKeyService.AudioWalletIdentity(ctx, o.user, g)
		if e != nil {
			// Request was never dispatched to upstream; safe to release pre-reserved team hold.
			releaseTTSHoldOnExit = true
			o.reject(c, e)
			return
		}
		middleware.BindVideoStudioWallet(c, key)
		state = &cliTTSDispatch{gw: gw, key: key, account: a, op: o.key.OperationID(), model: q.Model, priceModel: priceModel, mapping: mapping, chars: chars}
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
		w = &cliAudioBuffer{studioBuffer: studioBuffer{ResponseWriter: old, header: make(http.Header), status: 200}, ctx: ctx}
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
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				m.Model = q.Model
				m.OperationID = state.op
				m.Currency = currency
				if w.status == 200 && !state.billed {
					m.Status = service.MediaActivityStatusReview
					m.ErrorCode = "TTS_BILLING_UNCONFIRMED"
				}
			})
			if shouldReleaseCLITTSHold(state, w) {
				// Confirmed pre-dispatch or clean non-timeout upstream 4xx rejection without billing
				// -> mark explicit failure and release hold.
				releaseTTSHoldOnExit = true
				o.finish(c, "failed", w.status, json.RawMessage(w.buf.Bytes()), "", true)
				return
			}
			// Uncertain / 408 / empty-upstream-body / 5xx / overflow / unconfirmed-billing path: keep hold frozen!
			o.finish(c, "pending_reconcile", 503, cliPendingBody("AUDIO_TTS_PENDING_RECONCILE", state.op, ""), "", true)
			return
		}
		audioBytes := w.buf.Bytes()
		probeMime := w.header.Get("Content-Type")
		if sniffed, _, ok := service.SniffAudioMIME(audioBytes, probeMime); ok {
			probeMime = sniffed
		}
		audioSHA256, audioProbe, audioFallbackDur := service.ProbeAudioMedia(ctx, audioBytes, probeMime)

		var savedAssetID string
		var savedAsset *service.CanvasAudioAsset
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
			asset, saveErr := audio.audioService.SaveCompletedAudioWithProbe(
				saveCtx,
				o.user.ID,
				&boardCopy,
				service.CanvasAudioKindTTS,
				service.CanvasAudioSourceTTSGenerated,
				title,
				audioBytes,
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
				audioSHA256,
				audioProbe,
				audioFallbackDur,
			)
			saveCancel()
			if saveErr == nil && asset != nil {
				savedAsset = asset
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
		replayData := gin.H{
			"operation_id":      state.op,
			"status":            "completed",
			"generation_status": "completed",
			"audio_replayable":  false,
			"billed_chars":      w.header.Get("X-Sub2-Billed-Chars"),
			"content_sha256":    audioSHA256,
			"byte_size":         len(audioBytes),
			"media_probe":       audioProbe,
			"tts_timing":        service.BuildTTSTimingUnavailable("", audioProbe),
		}
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
			m.Model = q.Model
			m.OperationID = state.op
			if savedAssetID != "" {
				m.ResourceID = savedAssetID
			}
			charged := price
			m.ChargedAmount = &charged
			m.Currency = currency
			m.Status = service.MediaActivityStatusSucceeded
		})
		// Never freeze dynamic fetchable=true/fetch_path into durable idempotency receipts.
		// Replays recompute live availability from current ownership and retention state.
		if savedAssetID != "" {
			replayData["audio_asset_id"] = savedAssetID
			var staticRef *service.MediaAssetRef
			if savedAsset != nil && savedAsset.MediaRef != nil {
				staticRef = savedAsset.MediaRef.Clone()
			} else {
				staticRef = &service.MediaAssetRef{
					ResourceType:  service.MediaResourceTypeAudio,
					ResourceID:    savedAssetID,
					TakeID:        savedAssetID,
					ContentSHA256: audioSHA256,
					ByteSize:      int64(len(audioBytes)),
					MimeType:      probeMime,
				}
			}
			staticRef.Fetchable = false
			staticRef.FetchPath = ""
			replayData["media_ref"] = staticRef
		} else {
			replayData["media_ref"] = &service.MediaAssetRef{
				ResourceType:  service.MediaResourceTypeAudio,
				ResourceID:    state.op,
				TakeID:        state.op,
				ContentSHA256: audioSHA256,
				ByteSize:      int64(len(audioBytes)),
				MimeType:      probeMime,
				Fetchable:     false,
			}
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
		if audioSHA256 != "" {
			setCLITTSHeader(c, "Content-Sha256", audioSHA256)
		}
		if audioProbe != nil {
			setCLITTSHeader(c, "Audio-Measured", strconv.FormatBool(audioProbe.Measured))
			if audioProbe.Measured {
				// Keep stream-level audio duration strictly separate from container duration
				// so clients never mistake container duration for a measured audio stream duration.
				if audioProbe.ActualAudioDurationMS > 0 {
					setCLITTSHeader(c, "Audio-Duration-Ms", strconv.FormatInt(audioProbe.ActualAudioDurationMS, 10))
				}
				if audioProbe.ActualDurationMS > 0 {
					setCLITTSHeader(c, "Container-Duration-Ms", strconv.FormatInt(audioProbe.ActualDurationMS, 10))
				}
				if audioProbe.AudioSampleRate > 0 {
					setCLITTSHeader(c, "Audio-Sample-Rate", strconv.Itoa(audioProbe.AudioSampleRate))
				}
				if audioProbe.AudioChannels > 0 {
					setCLITTSHeader(c, "Audio-Channels", strconv.Itoa(audioProbe.AudioChannels))
				}
			}
		}
		setCLITTSHeader(c, "Timing-Source", service.TTSTimingSourceUnavailable)
		if savedAssetID != "" {
			setCLITTSHeader(c, "Audio-Asset-Id", savedAssetID)
		}
		if assetSaveStatus != "" {
			setCLITTSHeader(c, "Audio-Asset-Status", assetSaveStatus)
		}
		if assetSaveError != "" {
			setCLITTSHeader(c, "Audio-Asset-Error", assetSaveError)
		}
		c.Data(200, w.header.Get("Content-Type"), audioBytes)
	}
}
