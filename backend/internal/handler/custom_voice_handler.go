package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// SetCustomVoiceService wires persistent multi-tenant custom voice management
// onto OpenAIGatewayHandler without changing legacy test constructor signatures.
func (h *OpenAIGatewayHandler) SetCustomVoiceService(svc *service.CustomVoiceService) {
	if h != nil {
		h.customVoiceService = svc
	}
}

// SetVoiceQuotaResolver wires membership-backed custom voice quota enforcement
// onto API-key voice enrollment endpoints without altering Wire provider signatures.
func (h *OpenAIGatewayHandler) SetVoiceQuotaResolver(fn func(ctx context.Context, userID int64) (int, error)) {
	if h != nil {
		h.voiceQuotaResolver = fn
	}
}

type parsedCustomVoiceCreateInput struct {
	TargetModel   string
	ProviderHint  string
	PreferredName string
	Description   string
	Language      string
	Text          string
	AudioDataURI  string
	RawBody       []byte
	ContentType   string
	IsMultipart   bool
}

func parseCustomVoiceCreateRequest(c *gin.Context) (*parsedCustomVoiceCreateInput, error) {
	ct := strings.TrimSpace(c.GetHeader("Content-Type"))
	lowerCT := strings.ToLower(ct)

	if strings.HasPrefix(lowerCT, "multipart/form-data") {
		if err := c.Request.ParseMultipartForm(service.CustomVoiceMaxAudioBytes + (2 << 20)); err != nil {
			return nil, fmt.Errorf("%w: invalid multipart form: %v", service.ErrCustomVoiceInvalidRequest, err)
		}
		var (
			audioBytes []byte
			audioMIME  string
		)
		for _, field := range []string{"file", "audio", "sample"} {
			fh, err := c.FormFile(field)
			if err != nil || fh == nil {
				continue
			}
			f, openErr := fh.Open()
			if openErr != nil {
				return nil, fmt.Errorf("%w: failed to open uploaded audio file", service.ErrCustomVoiceInvalidRequest)
			}
			limited, readErr := io.ReadAll(io.LimitReader(f, service.CustomVoiceMaxAudioBytes+1))
			_ = f.Close()
			if readErr != nil {
				return nil, fmt.Errorf("%w: failed to read uploaded audio file", service.ErrCustomVoiceInvalidRequest)
			}
			if len(limited) > service.CustomVoiceMaxAudioBytes {
				return nil, fmt.Errorf("%w: audio file exceeds %d MB limit", service.ErrCustomVoiceInvalidRequest, service.CustomVoiceMaxAudioBytes>>20)
			}
			audioBytes = limited
			audioMIME = fh.Header.Get("Content-Type")
			break
		}
		audioURI := ""
		if len(audioBytes) > 0 {
			u, err := service.EncodeCustomVoiceAudioBytes(audioBytes, audioMIME)
			if err != nil {
				return nil, err
			}
			audioURI = u
		} else if audioText := firstNonEmptyTrimmed(c.PostForm("audio"), c.PostForm("audio_base64"), c.PostForm("audio_url")); audioText != "" {
			u, err := service.NormalizeCustomVoiceAudioDataURI(audioText, c.PostForm("mime_type"))
			if err != nil {
				return nil, err
			}
			audioURI = u
		}
		return &parsedCustomVoiceCreateInput{
			TargetModel:   firstNonEmptyTrimmed(c.PostForm("target_model"), c.PostForm("model")),
			ProviderHint:  strings.ToLower(strings.TrimSpace(c.PostForm("provider"))),
			PreferredName: firstNonEmptyTrimmed(c.PostForm("name"), c.PostForm("preferred_name"), c.PostForm("display_name")),
			Description:   strings.TrimSpace(c.PostForm("description")),
			Language:      strings.TrimSpace(c.PostForm("language")),
			Text:          strings.TrimSpace(c.PostForm("text")),
			AudioDataURI:  audioURI,
			ContentType:   ct,
			IsMultipart:   true,
		}, nil
	}

	rawBody, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		return nil, err
	}
	if len(rawBody) == 0 || !gjson.ValidBytes(rawBody) {
		return nil, fmt.Errorf("%w: request body must be a valid JSON object", service.ErrCustomVoiceInvalidRequest)
	}
	targetModel := firstNonEmptyTrimmed(
		gjson.GetBytes(rawBody, "target_model").String(),
		gjson.GetBytes(rawBody, "model").String(),
		gjson.GetBytes(rawBody, "input.target_model").String(),
	)
	preferredName := firstNonEmptyTrimmed(
		gjson.GetBytes(rawBody, "name").String(),
		gjson.GetBytes(rawBody, "preferred_name").String(),
		gjson.GetBytes(rawBody, "display_name").String(),
		gjson.GetBytes(rawBody, "input.preferred_name").String(),
	)
	description := firstNonEmptyTrimmed(
		gjson.GetBytes(rawBody, "description").String(),
	)
	language := firstNonEmptyTrimmed(
		gjson.GetBytes(rawBody, "language").String(),
		gjson.GetBytes(rawBody, "input.language").String(),
	)
	text := firstNonEmptyTrimmed(
		gjson.GetBytes(rawBody, "text").String(),
		gjson.GetBytes(rawBody, "input.text").String(),
	)
	providerHint := strings.ToLower(strings.TrimSpace(gjson.GetBytes(rawBody, "provider").String()))
	mimeType := firstNonEmptyTrimmed(
		gjson.GetBytes(rawBody, "mime_type").String(),
		gjson.GetBytes(rawBody, "audio_mime_type").String(),
	)

	audioCandidate := firstNonEmptyTrimmed(
		gjson.GetBytes(rawBody, "audio.data").String(),
		gjson.GetBytes(rawBody, "input.audio.data").String(),
		gjson.GetBytes(rawBody, "audio_base64").String(),
		gjson.GetBytes(rawBody, "audio_data").String(),
		gjson.GetBytes(rawBody, "audio_url").String(),
	)
	if audioCandidate == "" {
		if audioField := gjson.GetBytes(rawBody, "audio"); audioField.Type == gjson.String {
			audioCandidate = strings.TrimSpace(audioField.String())
		} else if inputAudio := gjson.GetBytes(rawBody, "input.audio"); inputAudio.Type == gjson.String {
			audioCandidate = strings.TrimSpace(inputAudio.String())
		}
	}

	audioURI := ""
	if audioCandidate != "" {
		u, normErr := service.NormalizeCustomVoiceAudioDataURI(audioCandidate, mimeType)
		if normErr != nil {
			return nil, normErr
		}
		audioURI = u
	}

	return &parsedCustomVoiceCreateInput{
		TargetModel:   targetModel,
		ProviderHint:  providerHint,
		PreferredName: preferredName,
		Description:   description,
		Language:      language,
		Text:          text,
		AudioDataURI:  audioURI,
		RawBody:       rawBody,
		ContentType:   ct,
		IsMultipart:   false,
	}, nil
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// resolveCustomVoiceTargetPlatform determines the target platform ("openai" or
// "grok") for custom voice creation, supporting both direct groups and
// composite TTS groups.
func (h *OpenAIGatewayHandler) resolveCustomVoiceTargetPlatform(c *gin.Context, apiKey *service.APIKey, targetModel, providerHint string) (string, string) {
	if resolved, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context()); ok && resolved != "" {
		resolvedModel := targetModel
		if um, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok && strings.TrimSpace(um) != "" {
			resolvedModel = strings.TrimSpace(um)
		}
		return resolved, resolvedModel
	}
	if apiKey == nil || apiKey.Group == nil {
		return "", targetModel
	}
	if apiKey.Group.Platform != service.PlatformComposite {
		return apiKey.Group.Platform, targetModel
	}

	if providerHint == service.CustomVoiceProviderGrok {
		return service.PlatformGrok, targetModel
	}
	if providerHint == service.CustomVoiceProviderDashScope {
		return service.PlatformOpenAI, targetModel
	}

	if h.compositeResolver != nil && strings.TrimSpace(targetModel) != "" {
		if decision, err := h.compositeResolver.Resolve(c.Request.Context(), apiKey.Group.ID, targetModel, "any"); err == nil && decision.Matched {
			if decision.TargetPlatform != "" {
				um := targetModel
				if strings.TrimSpace(decision.UpstreamModel) != "" {
					um = strings.TrimSpace(decision.UpstreamModel)
				}
				return decision.TargetPlatform, um
			}
			for _, candidate := range decision.CandidatePlatforms {
				if candidate == service.PlatformOpenAI || candidate == service.PlatformGrok {
					return candidate, targetModel
				}
			}
		}
	}

	if service.IsDashScopeQwenTTSModel(targetModel) {
		return service.PlatformOpenAI, targetModel
	}
	return "", targetModel
}

// CustomVoicesCreate handles POST /v1/custom-voices and POST /custom-voices.
// It enrolls a cloned voice on the selected upstream provider account and
// persists ownership bound to both user_id (user account) and account_id
// (upstream provider account) for strict multi-tenant isolation.
func (h *OpenAIGatewayHandler) CustomVoicesCreate(c *gin.Context) {
	c.Request = c.Request.WithContext(service.WithPermanentMediaFunding(c.Request.Context()))
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	authSubject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || authSubject.UserID <= 0 {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid user context")
		return
	}

	// Preserve legacy unit tests that instantiate OpenAIGatewayHandler without CustomVoiceService.
	if h.customVoiceService == nil {
		if effectiveAPIKeyPlatform(c, apiKey) == service.PlatformGrok {
			h.GrokVoice(c, "custom-voices")
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Custom voice storage is not configured")
		return
	}
	if !h.ensureResponsesDependencies(c, nil) {
		return
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
		return
	}

	admission, qErr := service.ResolveAPIKeyVoiceAdmission(c.Request.Context(), authSubject.UserID, h.voiceQuotaResolver)
	if qErr != nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Failed to verify custom voice quota")
		return
	}
	if admission.Limit == 0 {
		h.errorResponse(c, http.StatusUnprocessableEntity, "voice_quota_exceeded", "Active voice quota exceeded: upgrade membership tier to enroll custom voices")
		return
	}

	parsed, err := parseCustomVoiceCreateRequest(c)
	if err != nil {
		if errors.Is(err, service.ErrCustomVoiceInvalidRequest) {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		reqLog := requestLogger(c, "handler.openai_gateway.custom_voices")
		if handleRequestBodyReadError(c, reqLog, err) {
			return
		}
		status, msg := requestBodyReadFailure(reqLog, c.Request, err)
		h.errorResponse(c, status, "invalid_request_error", msg)
		return
	}

	targetPlatform, resolvedModel := h.resolveCustomVoiceTargetPlatform(c, apiKey, parsed.TargetModel, parsed.ProviderHint)
	if targetPlatform == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "target_model (or model) is required to select a custom voice provider in this composite group")
		return
	}

	// DashScope's transaction counts occupied personal slots under the user
	// lock. Keep the legacy check for Grok and minimal resolver wiring only.
	if admission.Limit > 0 && (targetPlatform == service.PlatformGrok || admission.Store == nil) {
		existing, listErr := h.customVoiceService.ListForUser(c.Request.Context(), authSubject.UserID, service.CustomVoiceListFilter{Limit: service.CustomVoiceMaxLimit})
		if listErr != nil {
			h.errorResponse(c, http.StatusInternalServerError, "api_error", "Failed to verify existing custom voices")
			return
		}
		owned := 0
		for _, item := range existing {
			if item != nil && item.UserID == authSubject.UserID {
				owned++
			}
		}
		if owned >= admission.Limit {
			h.errorResponse(c, http.StatusUnprocessableEntity, "voice_quota_exceeded", "Active voice quota exceeded")
			return
		}
	}

	enrollmentSettlementCost, enrollmentSettlementCurrency, configuredPrice, configuredCurrency, chargeErr := h.gatewayService.ResolveVoiceEnrollmentCharge(c.Request.Context())
	if chargeErr != nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Failed to resolve custom voice enrollment pricing")
		return
	}
	if enrollmentSettlementCost > 0 && apiKey.User != nil {
		// Custom voice enrollment requires permanent balance only (bonus balance is disallowed).
		if apiKey.User.Balance < enrollmentSettlementCost {
			h.errorResponse(c, http.StatusPaymentRequired, "insufficient_balance", fmt.Sprintf("永久余额不足，创建自定义声纹需支付 %.4g %s（不支持赠金抵扣）", configuredPrice, configuredCurrency))
			return
		}
	}

	if targetPlatform == service.PlatformGrok {
		h.createGrokIsolatedCustomVoice(c, apiKey, authSubject.UserID, parsed, enrollmentSettlementCost, enrollmentSettlementCurrency, configuredPrice, configuredCurrency)
		return
	}
	if targetPlatform != service.PlatformOpenAI {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "Custom voice cloning is not supported for this platform")
		return
	}

	h.createDashScopeIsolatedCustomVoice(c, apiKey, authSubject.UserID, resolvedModel, parsed, admission, enrollmentSettlementCost, enrollmentSettlementCurrency, configuredPrice, configuredCurrency)
}

func (h *OpenAIGatewayHandler) createDashScopeIsolatedCustomVoice(
	c *gin.Context,
	apiKey *service.APIKey,
	userID int64,
	targetModel string,
	parsed *parsedCustomVoiceCreateInput,
	admission service.APIKeyVoiceAdmission,
	settlementCost float64,
	settlementCurrency string,
	configuredPrice float64,
	configuredCurrency string,
) {
	if strings.TrimSpace(parsed.AudioDataURI) == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "audio sample (base64 data URI, URL, or multipart file) is required")
		return
	}
	if strings.TrimSpace(targetModel) == "" {
		targetModel = "qwen-audio-3.1-tts-plus"
	}
	displayName := strings.TrimSpace(parsed.PreferredName)
	if displayName == "" {
		displayName = "custom_voice"
	}

	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, targetModel)
	selectModel := targetModel
	if channelMapping.Mapped && strings.TrimSpace(channelMapping.MappedModel) != "" {
		selectModel = strings.TrimSpace(channelMapping.MappedModel)
	}

	reqLog := requestLogger(c, "handler.openai_gateway.custom_voices",
		zap.Int64("user_id", userID),
		zap.String("target_model", selectModel),
	)

	failed := make(map[int64]struct{})
	var selectedAccount *service.Account
	publicID := service.GenerateCustomVoicePublicID()
	operation := "apikey_voice:" + publicID
	var enrollRes *service.DashScopeVoiceEnrollResult
	var lastStatus int
	var lastBody []byte
	var lastErr error

	for attempts := 0; attempts < 4; attempts++ {
		selection, _, selErr := h.gatewayService.SelectAccountWithSchedulerForCapability(
			c.Request.Context(),
			apiKey.GroupID,
			"",
			"",
			selectModel,
			failed,
			service.OpenAIUpstreamTransportHTTPSSE,
			service.OpenAIEndpointCapabilityChatCompletions,
			false,
			false,
			false,
			service.PlatformOpenAI,
		)
		if selErr != nil || selection == nil || selection.Account == nil {
			break
		}
		account := selection.Account
		if !service.IsDashScopeTTSAccount(account, selectModel) {
			if selection.Acquired && selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			failed[account.ID] = struct{}{}
			continue
		}
		var started bool
		release, slotStatus := h.acquireResponsesAccountSlot(c, apiKey.GroupID, "", selection, false, &started, reqLog)
		if slotStatus != openAISlotAcquireOK {
			failed[account.ID] = struct{}{}
			continue
		}

		if admission.Store != nil {
			wallet := service.AudioStudioWalletConfig{
				AccountVoiceSoftLimit: admission.AccountLimit, VoiceEnrollmentPrice: configuredPrice,
				VoiceEnrollmentCurrency: configuredCurrency,
			}
			if wallet.VoiceEnrollmentCurrency == "" {
				wallet.VoiceEnrollmentCurrency = "USD"
			}
			if apiKey.GroupID != nil {
				wallet.GroupID = *apiKey.GroupID
			}
			reserved, reserveErr := admission.Store.ReserveVoice(c.Request.Context(), service.VoiceSlot{
				UserID: userID, LedgerID: apiKey.ID, MaxCustomVoices: admission.Limit,
				PublicID: publicID, Operation: operation, Wallet: wallet, SettlementCost: settlementCost,
				EligibleIDs: []int64{account.ID}, Model: selectModel, Name: displayName,
				Language: parsed.Language, Description: parsed.Description,
			})
			if reserveErr != nil || reserved != account.ID {
				release()
				switch {
				case errors.Is(reserveErr, service.ErrVoiceCapacity):
					// No provider request has started. Another eligible account may have space.
					failed[account.ID] = struct{}{}
					continue
				case errors.Is(reserveErr, service.ErrVoiceQuota):
					h.errorResponse(c, http.StatusUnprocessableEntity, "voice_quota_exceeded", "Active voice quota exceeded")
				case errors.Is(reserveErr, service.ErrVoiceRate):
					h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Too many voice enrollment requests")
				case errors.Is(reserveErr, service.ErrInsufficientBalance):
					h.errorResponse(c, http.StatusPaymentRequired, "insufficient_balance", "Insufficient permanent balance")
				default:
					reqLog.Error("custom_voices.reservation_failed", zap.String("operation", operation), zap.Error(reserveErr))
					h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Voice reservation unavailable")
				}
				return
			}
		}

		res, status, respBody, err := func() (*service.DashScopeVoiceEnrollResult, int, []byte, error) {
			defer release()
			return h.gatewayService.EnrollDashScopeVoice(c.Request.Context(), account, service.DashScopeVoiceEnrollRequest{
				TargetModel:   selectModel,
				PreferredName: service.BuildDashScopePreferredName(userID, displayName),
				AudioDataURI:  parsed.AudioDataURI,
				Language:      parsed.Language,
				Text:          parsed.Text,
			})
		}()
		if err == nil && res != nil {
			selectedAccount = account
			enrollRes = res
			break
		}
		if admission.Store != nil {
			// Keep an uncertain submission occupied. Only a definite rejection
			// or a known leaked deployment may release the user's reservation.
			state, upstream := "pending_reconcile", ""
			if res != nil {
				upstream = res.UpstreamVoiceID
			}
			if errors.Is(err, service.ErrVoiceDeployFailedUpstreamLeaked) && upstream != "" {
				state = "disabled_locally"
			} else if status >= 400 && status < 500 && status != http.StatusRequestTimeout && upstream == "" {
				state = "failed"
			}
			finish, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 10*time.Second)
			transitionErr := admission.Store.TransitionVoice(finish, userID, operation, "pending", state, upstream)
			cancel()
			if transitionErr != nil || state == "pending_reconcile" {
				reqLog.Error("custom_voices.enrollment_requires_reconciliation", zap.String("operation", operation), zap.Int64("account_id", account.ID), zap.Error(transitionErr))
			}
			h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Voice enrollment could not be confirmed")
			return
		}
		// If CosyVoice created an upstream voice before deployment failed and immediate upstream
		// deletion could not be confirmed, persist a disabled_locally record so VoiceUpstreamReaper
		// reclaims the 1000-slot upstream quota and keeps local slot accounting accurate.
		if errors.Is(err, service.ErrVoiceDeployFailedUpstreamLeaked) && res != nil && strings.TrimSpace(res.UpstreamVoiceID) != "" && h.customVoiceService != nil {
			apiKeyID := apiKey.ID
			var groupID *int64
			if apiKey.GroupID != nil && *apiKey.GroupID > 0 {
				g := *apiKey.GroupID
				groupID = &g
			}
			leakRec := &service.UserCustomVoice{
				PublicID:        service.GenerateCustomVoicePublicID(),
				UserID:          userID,
				APIKeyID:        &apiKeyID,
				GroupID:         groupID,
				AccountID:       account.ID,
				Provider:        service.CustomVoiceProviderDashScope,
				Platform:        account.Platform,
				TargetModel:     res.TargetModel,
				PreferredName:   displayName,
				Description:     parsed.Description,
				Language:        parsed.Language,
				UpstreamVoiceID: res.UpstreamVoiceID,
				Status:          "disabled_locally",
				Metadata: map[string]any{
					"upstream_request_id": res.RequestID,
					"cleanup_reason":      "deploy_failed_upstream_leaked",
				},
			}
			saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 10*time.Second)
			if persistErr := h.customVoiceService.CreateRecord(saveCtx, leakRec); persistErr != nil {
				reqLog.Error("custom_voices.persist_leaked_cleanup_failed",
					zap.Int64("account_id", account.ID),
					zap.String("upstream_voice_id", res.UpstreamVoiceID),
					zap.Error(persistErr),
				)
			}
			saveCancel()
		}
		lastStatus = status
		lastBody = respBody
		lastErr = err
		// Creation may have succeeded despite a lost response. Never submit it again.
		break
	}

	if selectedAccount == nil || enrollRes == nil {
		if lastErr != nil {
			status := lastStatus
			if status < 400 || status > 599 {
				status = http.StatusBadGateway
			}
			msg := lastErr.Error()
			if len(lastBody) > 0 && gjson.ValidBytes(lastBody) {
				if m := firstNonEmptyTrimmed(gjson.GetBytes(lastBody, "message").String(), gjson.GetBytes(lastBody, "error.message").String()); m != "" {
					msg = m
				}
			}
			h.errorResponse(c, status, "upstream_error", msg)
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "No available DashScope TTS account supports voice cloning for this model")
		return
	}

	apiKeyID := apiKey.ID
	var groupID *int64
	if apiKey.GroupID != nil && *apiKey.GroupID > 0 {
		g := *apiKey.GroupID
		groupID = &g
	}
	record := &service.UserCustomVoice{
		PublicID:           publicID,
		UserID:             userID,
		APIKeyID:           &apiKeyID,
		GroupID:            groupID,
		AccountID:          selectedAccount.ID,
		Provider:           service.CustomVoiceProviderDashScope,
		Platform:           selectedAccount.Platform,
		TargetModel:        enrollRes.TargetModel,
		PreferredName:      displayName,
		Description:        parsed.Description,
		Language:           parsed.Language,
		UpstreamVoiceID:    enrollRes.UpstreamVoiceID,
		Status:             "pending_reconcile",
		EnrollmentCost:     configuredPrice,
		EnrollmentCurrency: configuredCurrency,
		Metadata: map[string]any{
			"upstream_request_id": enrollRes.RequestID,
		},
	}
	h.finishAPIKeyVoice(c, apiKey, selectedAccount, record, admission.Store, settlementCost, settlementCurrency)
}

// finishAPIKeyVoice publishes only a settled voice. Once the provider has
// accepted the request, a lost client connection must not interrupt settlement.
func (h *OpenAIGatewayHandler) finishAPIKeyVoice(c *gin.Context, key *service.APIKey, account *service.Account, voice *service.UserCustomVoice, store service.VoiceEnrollmentStore, cost float64, currency string) {
	ctx := context.WithoutCancel(c.Request.Context())
	op := "apikey_voice:" + voice.PublicID
	log := requestLogger(c, "handler.openai_gateway.custom_voices", zap.String("operation", op),
		zap.Int64("user_id", voice.UserID), zap.Int64("account_id", account.ID),
		zap.String("provider", voice.Provider), zap.Float64("amount", cost), zap.String("currency", currency))
	reconcile := func(stage string, err error) {
		log.Error("custom_voices.enrollment_requires_reconciliation", zap.String("stage", stage), zap.Error(err))
		h.errorResponse(c, http.StatusServiceUnavailable, "voice_enrollment_unsettled", "Voice enrollment requires reconciliation")
	}
	if store != nil {
		save, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := store.TransitionVoice(save, voice.UserID, op, "pending", "pending_reconcile", voice.UpstreamVoiceID)
		cancel()
		if err != nil {
			reconcile("save_receipt", err)
			return
		}
	}
	if cost > 0 {
		bill, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := h.gatewayService.BillVoiceEnrollment(bill, key, account, op, cost, currency)
		cancel()
		if err != nil {
			// Grok and legacy wiring have no reservation row. Preserve the ID
			// for reconciliation, since a failed ACK may follow a real debit.
			if store == nil {
				voice.Status = "pending_reconcile"
				save, cancel := context.WithTimeout(ctx, 10*time.Second)
				if saveErr := h.customVoiceService.CreateRecord(save, voice); saveErr != nil {
					log.Error("custom_voices.pending_receipt_failed", zap.Error(saveErr))
				}
				cancel()
			}
			reconcile("billing", err)
			return
		}
	}

	save, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if store != nil {
		status := "ready"
		var err error
		if returning, ok := store.(service.VoiceTransitionStatusStore); ok {
			status, err = returning.TransitionVoiceReturningStatus(save, voice.UserID, op, "pending_reconcile", "ready", voice.UpstreamVoiceID)
		} else {
			err = store.TransitionVoice(save, voice.UserID, op, "pending_reconcile", "ready", voice.UpstreamVoiceID)
		}
		if err != nil || status != "ready" {
			reconcile("activate", err)
			return
		}
		voice.VoiceID, voice.Status = voice.PublicID, status
		voice.OwnerScope, voice.WalletEnrollment = "personal", true
		// The reservation owns both timestamps. A readback failure after
		// activation must not invite a second paid enrollment.
		if stored, readErr := h.customVoiceService.GetForUser(save, voice.UserID, voice.PublicID); readErr == nil && stored != nil {
			voice.CreatedAt, voice.UpdatedAt = stored.CreatedAt, stored.UpdatedAt
		}
	} else {
		voice.Status = "ready"
		if err := h.customVoiceService.CreateRecord(save, voice); err != nil {
			if cost > 0 {
				// Never delete a paid voice after an ambiguous database commit.
				reconcile("save_paid_voice", err)
				return
			}
			h.cleanupUnsavedVoice(ctx, account, voice, log)
			log.Error("custom_voices.persist_failed", zap.Error(err))
			h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to save custom voice profile")
			return
		}
	}
	c.JSON(http.StatusCreated, voice)
}

func (h *OpenAIGatewayHandler) cleanupUnsavedVoice(ctx context.Context, account *service.Account, voice *service.UserCustomVoice, log *zap.Logger) {
	del, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if voice.Provider == service.CustomVoiceProviderGrok {
		_ = h.gatewayService.DeleteGrokCustomVoice(del, account, voice.UpstreamVoiceID)
		return
	}
	if err := h.gatewayService.DeleteDashScopeVoice(del, account, voice.UpstreamVoiceID); err != nil {
		// A deletion timeout must not consume the tombstone write budget.
		save, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		tombstone := *voice
		tombstone.PublicID = service.GenerateCustomVoicePublicID()
		tombstone.Status = "disabled_locally"
		tombstone.Metadata = map[string]any{"cleanup_reason": "persist_failed_cleanup_unconfirmed"}
		if saveErr := h.customVoiceService.CreateRecord(save, &tombstone); saveErr != nil {
			log.Error("custom_voices.persist_and_cleanup_failed", zap.Error(err), zap.NamedError("fallback_persist_err", saveErr))
		}
	}
}

func (h *OpenAIGatewayHandler) createGrokIsolatedCustomVoice(
	c *gin.Context,
	apiKey *service.APIKey,
	userID int64,
	parsed *parsedCustomVoiceCreateInput,
	settlementCost float64,
	settlementCurrency string,
	configuredPrice float64,
	configuredCurrency string,
) {
	if len(parsed.RawBody) == 0 {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "JSON request body is required for Grok custom voices")
		return
	}
	reqLog := requestLogger(c, "handler.openai_gateway.custom_voices.grok", zap.Int64("user_id", userID))
	failed := make(map[int64]struct{})
	var (
		selectedAccount *service.Account
		upstreamStatus  int
		upstreamBody    []byte
		lastErr         error
	)

	for attempts := 0; attempts < 4; attempts++ {
		selection, _, selErr := h.gatewayService.SelectAccountWithSchedulerForCapability(
			c.Request.Context(),
			apiKey.GroupID,
			"",
			"",
			"grok-4.5",
			failed,
			service.OpenAIUpstreamTransportHTTPSSE,
			service.OpenAIEndpointCapabilityChatCompletions,
			false,
			false,
			false,
			service.PlatformGrok,
		)
		if selErr != nil || selection == nil || selection.Account == nil {
			break
		}
		account := selection.Account
		var started bool
		release, slotStatus := h.acquireResponsesAccountSlot(c, apiKey.GroupID, "", selection, false, &started, reqLog)
		if slotStatus != openAISlotAcquireOK {
			failed[account.ID] = struct{}{}
			continue
		}
		status, body, err := func() (int, []byte, error) {
			defer release()
			return h.gatewayService.CreateGrokCustomVoice(c.Request.Context(), account, parsed.RawBody, parsed.ContentType)
		}()
		upstreamStatus = status
		upstreamBody = body
		lastErr = err
		if err == nil && status >= 200 && status < 300 {
			selectedAccount = account
			break
		}
		// No replay after a potentially committed upstream creation.
		break
	}

	if selectedAccount == nil {
		if upstreamStatus >= 400 && len(upstreamBody) > 0 && gjson.ValidBytes(upstreamBody) {
			c.Data(upstreamStatus, "application/json", upstreamBody)
			return
		}
		msg := "No available Grok accounts"
		if lastErr != nil {
			msg = lastErr.Error()
		}
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", msg)
		return
	}

	upstreamVoiceID := firstNonEmptyTrimmed(
		gjson.GetBytes(upstreamBody, "voice_id").String(),
		gjson.GetBytes(upstreamBody, "id").String(),
		gjson.GetBytes(upstreamBody, "voice.id").String(),
	)
	if upstreamVoiceID == "" {
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Upstream Grok response missing voice_id")
		return
	}

	displayName := firstNonEmptyTrimmed(
		parsed.PreferredName,
		gjson.GetBytes(upstreamBody, "name").String(),
		"custom_voice",
	)
	apiKeyID := apiKey.ID
	var groupID *int64
	if apiKey.GroupID != nil && *apiKey.GroupID > 0 {
		g := *apiKey.GroupID
		groupID = &g
	}
	record := &service.UserCustomVoice{
		PublicID:           service.GenerateCustomVoicePublicID(),
		UserID:             userID,
		APIKeyID:           &apiKeyID,
		GroupID:            groupID,
		AccountID:          selectedAccount.ID,
		Provider:           service.CustomVoiceProviderGrok,
		Platform:           service.PlatformGrok,
		TargetModel:        parsed.TargetModel,
		PreferredName:      displayName,
		Description:        parsed.Description,
		Language:           parsed.Language,
		UpstreamVoiceID:    upstreamVoiceID,
		Status:             "pending_reconcile",
		EnrollmentCost:     configuredPrice,
		EnrollmentCurrency: configuredCurrency,
	}
	h.finishAPIKeyVoice(c, apiKey, selectedAccount, record, nil, settlementCost, settlementCurrency)
}

// CustomVoicesList handles GET /v1/custom-voices and GET /custom-voices.
// Results are strictly scoped to the authenticated user account.
func (h *OpenAIGatewayHandler) CustomVoicesList(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	authSubject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || authSubject.UserID <= 0 {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid user context")
		return
	}
	if h.customVoiceService == nil {
		if effectiveAPIKeyPlatform(c, apiKey) == service.PlatformGrok {
			h.GrokVoice(c, "custom-voices")
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Custom voice storage is not configured")
		return
	}

	filter := parseCustomVoiceListFilter(c)
	voices, err := h.customVoiceService.ListForUser(c.Request.Context(), authSubject.UserID, filter)
	if err != nil {
		h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to list custom voices")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"object": "list",
		"data":   voices,
		"voices": voices,
	})
}

// CustomVoicesGet handles GET /v1/custom-voices/:voice_id.
func (h *OpenAIGatewayHandler) CustomVoicesGet(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	authSubject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || authSubject.UserID <= 0 {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid user context")
		return
	}
	if h.customVoiceService == nil {
		if effectiveAPIKeyPlatform(c, apiKey) == service.PlatformGrok {
			h.GrokVoice(c, "custom-voices/"+c.Param("voice_id"))
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Custom voice storage is not configured")
		return
	}

	voice, err := h.customVoiceService.GetForUser(c.Request.Context(), authSubject.UserID, c.Param("voice_id"))
	if err != nil {
		if errors.Is(err, service.ErrCustomVoiceNotFound) {
			h.errorResponse(c, http.StatusNotFound, "not_found_error", "Custom voice not found")
			return
		}
		h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to load custom voice")
		return
	}
	c.JSON(http.StatusOK, voice)
}

// CustomVoicesUpdate handles PATCH /v1/custom-voices/:voice_id.
func (h *OpenAIGatewayHandler) CustomVoicesUpdate(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	authSubject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || authSubject.UserID <= 0 {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid user context")
		return
	}
	if h.customVoiceService == nil {
		if effectiveAPIKeyPlatform(c, apiKey) == service.PlatformGrok {
			h.GrokVoice(c, "custom-voices/"+c.Param("voice_id"))
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Custom voice storage is not configured")
		return
	}

	rawBody, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil || len(rawBody) == 0 || !gjson.ValidBytes(rawBody) {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body must be a valid JSON object")
		return
	}
	name := firstNonEmptyTrimmed(gjson.GetBytes(rawBody, "name").String(), gjson.GetBytes(rawBody, "preferred_name").String())
	desc := strings.TrimSpace(gjson.GetBytes(rawBody, "description").String())

	voice, err := h.customVoiceService.GetForUser(c.Request.Context(), authSubject.UserID, c.Param("voice_id"))
	if err != nil {
		if errors.Is(err, service.ErrCustomVoiceNotFound) {
			h.errorResponse(c, http.StatusNotFound, "not_found_error", "Custom voice not found")
			return
		}
		h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to load custom voice")
		return
	}
	// Separate shared-read access from write ownership before triggering any upstream mutation.
	if voice.TeamID != nil && *voice.TeamID > 0 && voice.UserID != authSubject.UserID {
		h.errorResponse(c, http.StatusForbidden, "permission_error", service.ErrTeamVoiceDeleteForbidden.Message)
		return
	}

	if voice.Provider == service.CustomVoiceProviderGrok && h.gatewayService != nil {
		if acc, accErr := h.gatewayService.GetAccountByID(c.Request.Context(), voice.AccountID); accErr == nil && acc != nil {
			status, respBody, patchErr := h.gatewayService.PatchGrokCustomVoice(c.Request.Context(), acc, voice.UpstreamVoiceID, rawBody, c.GetHeader("Content-Type"))
			if patchErr != nil || status >= 400 {
				if status >= 400 && len(respBody) > 0 && gjson.ValidBytes(respBody) {
					c.Data(status, "application/json", respBody)
					return
				}
				h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to update custom voice upstream")
				return
			}
		}
	}

	updated, err := h.customVoiceService.UpdateMetadataForUser(c.Request.Context(), authSubject.UserID, voice.PublicID, name, desc)
	if err != nil {
		h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to update custom voice")
		return
	}
	c.JSON(http.StatusOK, updated)
}

// CustomVoicesDelete handles DELETE /v1/custom-voices/:voice_id.
func (h *OpenAIGatewayHandler) CustomVoicesDelete(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	authSubject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || authSubject.UserID <= 0 {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid user context")
		return
	}
	if h.customVoiceService == nil {
		if effectiveAPIKeyPlatform(c, apiKey) == service.PlatformGrok {
			h.GrokVoice(c, "custom-voices/"+c.Param("voice_id"))
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Custom voice storage is not configured")
		return
	}

	voice, status, errMsg := h.deleteOwnedCustomVoice(c.Request.Context(), authSubject.UserID, c.Param("voice_id"))
	if status != http.StatusOK {
		errType := "server_error"
		switch status {
		case http.StatusNotFound:
			errType = "not_found_error"
		case http.StatusBadGateway:
			errType = "upstream_error"
		}
		h.errorResponse(c, status, errType, errMsg)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":       voice.PublicID,
		"voice_id": voice.PublicID,
		"deleted":  true,
	})
}

// CustomVoicesAudio handles GET /v1/custom-voices/:voice_id/audio.
func (h *OpenAIGatewayHandler) CustomVoicesAudio(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	authSubject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || authSubject.UserID <= 0 {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid user context")
		return
	}
	if h.customVoiceService == nil {
		if effectiveAPIKeyPlatform(c, apiKey) == service.PlatformGrok {
			h.GrokVoice(c, "custom-voices/"+c.Param("voice_id")+"/audio")
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Custom voice storage is not configured")
		return
	}

	voice, err := h.customVoiceService.GetForUser(c.Request.Context(), authSubject.UserID, c.Param("voice_id"))
	if err != nil {
		if errors.Is(err, service.ErrCustomVoiceNotFound) {
			h.errorResponse(c, http.StatusNotFound, "not_found_error", "Custom voice not found")
			return
		}
		h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to load custom voice")
		return
	}
	if voice.Provider != service.CustomVoiceProviderGrok {
		h.errorResponse(c, http.StatusNotImplemented, "not_implemented_error", "Audio preview download is not supported by this custom voice provider")
		return
	}
	account, err := h.gatewayService.GetAccountByID(c.Request.Context(), voice.AccountID)
	if err != nil || account == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Bound upstream account for this custom voice is unavailable")
		return
	}
	_, _ = h.gatewayService.ForwardGrokVoice(c.Request.Context(), c, account, "custom-voices/"+voice.UpstreamVoiceID+"/audio", nil, "")
}

func (h *OpenAIGatewayHandler) deleteOwnedCustomVoice(ctx context.Context, userID int64, voiceID string) (*service.UserCustomVoice, int, string) {
	voice, err := h.customVoiceService.GetForUser(ctx, userID, voiceID)
	if err != nil {
		if errors.Is(err, service.ErrCustomVoiceNotFound) {
			return nil, http.StatusNotFound, "Custom voice not found"
		}
		return nil, http.StatusInternalServerError, "Failed to load custom voice"
	}

	if voice.TeamID != nil && *voice.TeamID > 0 && voice.UserID != userID {
		return nil, http.StatusForbidden, service.ErrTeamVoiceDeleteForbidden.Message
	}
	if voice.Status != "ready" {
		return nil, http.StatusConflict, "Voice enrollment has not settled"
	}
	if voice.WalletEnrollment {
		erased, e := h.eraseBoundVoice(ctx, voice)
		if e != nil {
			return nil, 503, "Bound account lookup unavailable"
		}
		if e = h.customVoiceService.DisableWalletVoice(ctx, userID, voice.PublicID, erased); e != nil {
			return nil, 503, "Failed to save voice deletion"
		}
		voice.Status = "disabled_locally"
		if erased {
			voice.Status = "deleted"
		}
		return voice, 200, ""
	}
	if h.gatewayService != nil && voice.AccountID > 0 {
		if account, accErr := h.gatewayService.GetAccountByID(ctx, voice.AccountID); accErr == nil && account != nil {
			var upstreamErr error
			switch voice.Provider {
			case service.CustomVoiceProviderDashScope:
				upstreamErr = h.gatewayService.DeleteDashScopeVoice(ctx, account, voice.UpstreamVoiceID)
			case service.CustomVoiceProviderGrok:
				upstreamErr = h.gatewayService.DeleteGrokCustomVoice(ctx, account, voice.UpstreamVoiceID)
			}
			if upstreamErr != nil {
				return nil, http.StatusBadGateway, upstreamErr.Error()
			}
		}
	}

	if err := h.customVoiceService.SoftDeleteForUser(ctx, userID, voice.PublicID); err != nil {
		if errors.Is(err, service.ErrCustomVoiceNotFound) {
			return nil, http.StatusNotFound, "Custom voice not found"
		}
		return nil, http.StatusInternalServerError, "Failed to delete custom voice"
	}
	return voice, http.StatusOK, ""
}

func parseCustomVoiceListFilter(c *gin.Context) service.CustomVoiceListFilter {
	limit := service.CustomVoiceDefaultLimit
	if v, err := strconv.Atoi(strings.TrimSpace(c.Query("limit"))); err == nil && v > 0 {
		limit = v
	}
	offset := 0
	if v, err := strconv.Atoi(strings.TrimSpace(c.Query("offset"))); err == nil && v >= 0 {
		offset = v
	}
	return service.CustomVoiceListFilter{
		TargetModel: firstNonEmptyTrimmed(c.Query("target_model"), c.Query("model")),
		Provider:    strings.ToLower(strings.TrimSpace(c.Query("provider"))),
		Limit:       limit,
		Offset:      offset,
	}
}

// =============================================================================
// User Account Management Endpoints (/api/v1/user/custom-voices*)
// =============================================================================

// UserListCustomVoices handles GET /api/v1/user/custom-voices (JWT auth).
func (h *OpenAIGatewayHandler) UserListCustomVoices(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	if h.customVoiceService == nil {
		response.Success(c, gin.H{"items": []*service.UserCustomVoice{}})
		return
	}
	voices, err := h.customVoiceService.ListForUser(c.Request.Context(), subject.UserID, parseCustomVoiceListFilter(c))
	if err != nil {
		response.InternalError(c, "Failed to list custom voices")
		return
	}
	response.Success(c, gin.H{"items": voices})
}

// UserGetCustomVoice handles GET /api/v1/user/custom-voices/:voice_id (JWT auth).
func (h *OpenAIGatewayHandler) UserGetCustomVoice(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	if h.customVoiceService == nil {
		response.NotFound(c, "Custom voice not found")
		return
	}
	voice, err := h.customVoiceService.GetForUser(c.Request.Context(), subject.UserID, c.Param("voice_id"))
	if err != nil {
		if errors.Is(err, service.ErrCustomVoiceNotFound) {
			response.NotFound(c, "Custom voice not found")
			return
		}
		response.InternalError(c, "Failed to load custom voice")
		return
	}
	response.Success(c, voice)
}

// UserUpdateCustomVoice handles PATCH /api/v1/user/custom-voices/:voice_id (JWT auth).
func (h *OpenAIGatewayHandler) UserUpdateCustomVoice(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	if h.customVoiceService == nil {
		response.NotFound(c, "Custom voice not found")
		return
	}
	var payload struct {
		Name          string `json:"name"`
		PreferredName string `json:"preferred_name"`
		Description   string `json:"description"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil {
		response.BadRequest(c, "Invalid JSON request body")
		return
	}
	name := firstNonEmptyTrimmed(payload.Name, payload.PreferredName)
	desc := strings.TrimSpace(payload.Description)

	voice, err := h.customVoiceService.GetForUser(c.Request.Context(), subject.UserID, c.Param("voice_id"))
	if err != nil {
		if errors.Is(err, service.ErrCustomVoiceNotFound) {
			response.NotFound(c, "Custom voice not found")
			return
		}
		response.InternalError(c, "Failed to load custom voice")
		return
	}
	if voice.TeamID != nil && *voice.TeamID > 0 && voice.UserID != subject.UserID {
		response.ErrorFrom(c, service.ErrTeamVoiceDeleteForbidden)
		return
	}
	if voice.Provider == service.CustomVoiceProviderGrok && h.gatewayService != nil {
		if acc, accErr := h.gatewayService.GetAccountByID(c.Request.Context(), voice.AccountID); accErr == nil && acc != nil {
			patchBytes, _ := json.Marshal(map[string]any{"name": name, "description": desc})
			status, _, patchErr := h.gatewayService.PatchGrokCustomVoice(c.Request.Context(), acc, voice.UpstreamVoiceID, patchBytes, "application/json")
			if patchErr != nil || status >= 400 {
				response.Error(c, http.StatusBadGateway, "Failed to update custom voice upstream")
				return
			}
		}
	}
	updated, err := h.customVoiceService.UpdateMetadataForUser(c.Request.Context(), subject.UserID, voice.PublicID, name, desc)
	if err != nil {
		response.InternalError(c, "Failed to update custom voice")
		return
	}
	response.Success(c, updated)
}

// UserDeleteCustomVoice handles DELETE /api/v1/user/custom-voices/:voice_id (JWT auth).
func (h *OpenAIGatewayHandler) UserDeleteCustomVoice(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	if h.customVoiceService == nil {
		response.NotFound(c, "Custom voice not found")
		return
	}
	voice, status, errMsg := h.deleteOwnedCustomVoice(c.Request.Context(), subject.UserID, c.Param("voice_id"))
	if status != http.StatusOK {
		if status == http.StatusNotFound {
			response.NotFound(c, errMsg)
			return
		}
		response.Error(c, status, errMsg)
		return
	}
	response.Success(c, gin.H{"id": voice.PublicID, "deleted": true})
}
