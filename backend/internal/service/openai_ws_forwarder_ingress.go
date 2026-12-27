package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	openAIWSSameAccountRetryDelay                = 500 * time.Millisecond
	openAIWSPreambleMaxFrames                    = 8
	openAIWSPreambleMaxBytes                     = 64 << 10
	openAIWSIngressBareErrorSettleTimeoutDefault = 5 * time.Second
)

// openAIWSIngressBareErrorSettleTimeoutNanos bounds how long sendAndRelay waits
// for an authoritative terminal event (e.g. delayed response.failed with usage)
// after receiving a non-terminal bare type="error" frame. Without a short
// absolute deadline, pooled relays such as CPR that emit bare errors (e.g.
// account_capacity_unavailable or non-recoverable previous_response_not_found)
// while keeping the upstream socket alive would pin concurrency slots and
// CLOSE-WAIT client sockets for the full 15-minute openAIWSReadTimeout().
var openAIWSIngressBareErrorSettleTimeoutNanos atomic.Int64

func init() {
	openAIWSIngressBareErrorSettleTimeoutNanos.Store(int64(openAIWSIngressBareErrorSettleTimeoutDefault))
}

func getOpenAIWSIngressBareErrorSettleTimeout() time.Duration {
	return time.Duration(openAIWSIngressBareErrorSettleTimeoutNanos.Load())
}

func isOpenAIWSIngressPreambleMetadata(eventType string) bool {
	switch eventType {
	case "codex.rate_limits", "rate_limits.updated", "codex.response.metadata", "response.metadata":
		return true
	default:
		return false
	}
}

func openAIWSIngressTurnCanFailoverInPlace(turn int, previousResponseID string, payload []byte) bool {
	if turn != 1 || strings.TrimSpace(previousResponseID) != "" {
		return false
	}
	return openAIWSIngressToolContextComplete(payload)
}

func openAIWSIngressToolContextComplete(payload []byte) bool {
	if !openAIWSRawPayloadHasToolCallOutput(payload) {
		return true
	}
	coverage := AnalyzeToolCallOutputContextCoverageBytes(payload)
	return !coverage.HasFunctionCallOutput || coverage.ContextCoversAllCallIDs
}

type openAIWSRejectedFieldRetryError struct {
	body   []byte
	reason string
}

type openAIWSPreviousResponseRecovery struct{ body []byte }

func (*openAIWSPreviousResponseRecovery) Error() string {
	return "rebuild websocket turn after previous_response_not_found"
}

func (e *openAIWSRejectedFieldRetryError) Error() string {
	if e == nil || strings.TrimSpace(e.reason) == "" {
		return "retry websocket turn after rejected field normalization"
	}
	return "retry websocket turn after rejected field normalization: " + e.reason
}

func openAIWSRejectedFieldRetryHTTPStatus(message []byte) int {
	for _, value := range gjson.GetManyBytes(message, "status", "status_code", "error.status", "error.status_code") {
		status := int(value.Int())
		if status >= 100 && status <= 599 {
			return status
		}
	}
	return openAIWSErrorHTTPStatus(message)
}

func (s *OpenAIGatewayService) openAIWSIngressInterTurnIdleTimeout() time.Duration {
	if s == nil || s.cfg == nil || s.cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(s.cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds) * time.Second
}

// newOpenAIWSDownstreamWriteContext uses the outer client lifetime for the
// bounded grace of a terminal frame already observed at control cancellation.
// Ordinary writes must keep the lease and peer cancellation signals.
func newOpenAIWSDownstreamWriteContext(controlCtx context.Context, hooks *OpenAIWSIngressHooks, timeout time.Duration) (context.Context, context.CancelFunc) {
	writeParent := controlCtx
	if hooks != nil && hooks.ClientLifecycleContext != nil {
		writeParent = hooks.ClientLifecycleContext
	}
	if writeParent == nil {
		writeParent = context.Background()
	}
	return context.WithTimeout(writeParent, timeout)
}

func (s *OpenAIGatewayService) ProxyResponsesWebSocketFromClient(
	ctx context.Context,
	c *gin.Context,
	clientConn *coderws.Conn,
	account *Account,
	token string,
	firstClientMessage []byte,
	hooks *OpenAIWSIngressHooks,
) (returnErr error) {
	if s == nil {
		return errors.New("service is nil")
	}
	if c == nil {
		return errors.New("gin context is nil")
	}
	if clientConn == nil {
		return errors.New("client websocket is nil")
	}
	if account == nil {
		return errors.New("account is nil")
	}
	if hooks == nil {
		hooks = &OpenAIWSIngressHooks{}
	} else {
		copied := *hooks
		hooks = &copied
	}
	clientSession := hooks.ClientSession
	if clientSession == nil {
		// The same gin request can make several account/mode attempts.
		if saved, _ := c.Get(openAIWSClientSessionContextKey); saved != nil {
			if previous, ok := saved.(*OpenAIWSClientSession); ok && previous.conn == clientConn {
				clientSession = previous
			}
		}
		if clientSession == nil {
			clientSession = NewOpenAIWSClientSession(clientConn, nil, ResolveOpenAIWSClientReadLimitBytes(s.cfg))
			c.Set(openAIWSClientSessionContextKey, clientSession)
		}
		hooks.ClientSession = clientSession
	}
	var cleanupPreemption func()
	defer func() {
		if cause := context.Cause(ctx); cause != nil {
			returnErr = clientSession.CloseForControl(cause)
		}
		if cleanupPreemption != nil {
			cleanupPreemption()
		}
	}()
	if clientSession.PeerErr() != nil {
		return ErrOpenAIWSClientGone
	}
	// The handler normally owns this registration across retry attempts. Direct
	// callers arm it before identity or policy lookup, not only before dial.
	if preemptCtx, cleanupPreempt, armed := s.BeginOpenAIWSIngressSessionPreemptionWithClient(ctx, c, account, firstClientMessage, clientSession); armed {
		ctx = preemptCtx
		cleanupPreemption = cleanupPreempt
	}
	initialAdmission, stopInitialAdmission := clientSession.AdmissionContext(ctx)
	defer stopInitialAdmission()
	// A handler may reuse the same gin context across account failover attempts.
	// Never let an OAuth attempt's response aliases leak into the next account.
	setCodexToolNameReverse(c, nil)
	if _, err := s.prepareCodexAccountIdentitySource(initialAdmission, c, account); err != nil {
		return err
	}
	if err := validateOpenAIWSBearerToken(account, token); err != nil {
		return err
	}

	// 预取一次 OpenAI Fast Policy settings，绑定到 ctx，让该 WS session
	// 内所有帧的 evaluateOpenAIFastPolicy 调用复用同一份快照，避免每帧
	// 进入 DB / settingRepo。Trade-off 见 withOpenAIFastPolicyContext 注释。
	if s.settingService != nil {
		if settings, err := s.settingService.GetOpenAIFastPolicySettings(initialAdmission); err == nil && settings != nil {
			ctx = withOpenAIFastPolicyContext(ctx, settings)
		}
	}

	if cause := context.Cause(initialAdmission); cause != nil {
		return cause
	}
	// Keep the handler-prepared client frame as the account-failover replay
	// baseline. withOpenAIWSRequestTimezone only returns a replacement body, but
	// a later HTTP-bridge retry must not inherit that account's replacement.
	firstClientReplayBaseline := firstClientMessage
	var timezoneErr error
	firstClientMessage, hooks, timezoneErr = withOpenAIWSRequestTimezone(account, firstClientMessage, hooks)
	if timezoneErr != nil {
		return fmt.Errorf("rewrite OpenAI websocket request timezone: %w", timezoneErr)
	}

	wsDecision := s.getOpenAIWSProtocolResolver().Resolve(account)
	forceHTTPBridge := account.Platform == PlatformGrok ||
		(s.pluginManager != nil && s.pluginManager.ShouldRouteOpenAIOAuth(account))
	modeRouterV2Enabled := s != nil && s.cfg != nil && s.cfg.Gateway.OpenAIWS.ModeRouterV2Enabled
	ingressMode := OpenAIWSIngressModeCtxPool
	if modeRouterV2Enabled && !forceHTTPBridge {
		ingressMode = account.ResolveOpenAIResponsesWebSocketV2Mode(s.cfg.Gateway.OpenAIWS.IngressModeDefault)
		if ingressMode == OpenAIWSIngressModeOff {
			return NewOpenAIWSClientCloseError(
				coderws.StatusPolicyViolation,
				"websocket mode is disabled for this account",
				nil,
			)
		}
		switch ingressMode {
		case OpenAIWSIngressModePassthrough:
			if wsDecision.Transport != OpenAIUpstreamTransportResponsesWebsocketV2 {
				return fmt.Errorf("websocket ingress requires ws_v2 transport, got=%s", wsDecision.Transport)
			}
			if s.shouldBridgeOpenAIWSPassthroughFirstMessage(account, firstClientMessage) {
				forceHTTPBridge = true
				break
			}
			// 首轮准入由握手路径完成；后续 response.create 会在写入上游前
			// 依次回调 BeforeRequest 和 BeforeTurn，并在终止或失败时回调
			// AfterTurn，从而覆盖 turn 级利润复核、定价冻结和并发槽位释放。
			return s.proxyResponsesWebSocketV2Passthrough(
				ctx,
				c,
				clientConn,
				account,
				token,
				firstClientMessage,
				hooks,
				wsDecision,
			)
		case OpenAIWSIngressModeHTTPBridge:
			forceHTTPBridge = true
		case OpenAIWSIngressModeCtxPool, OpenAIWSIngressModeShared, OpenAIWSIngressModeDedicated:
			// continue
		default:
			return NewOpenAIWSClientCloseError(
				coderws.StatusPolicyViolation,
				"websocket mode only supports ctx_pool/passthrough/http_bridge",
				nil,
			)
		}
	}
	if !forceHTTPBridge && wsDecision.Transport != OpenAIUpstreamTransportResponsesWebsocketV2 {
		return fmt.Errorf("websocket ingress requires ws_v2 transport, got=%s", wsDecision.Transport)
	}
	dedicatedMode := modeRouterV2Enabled && ingressMode == OpenAIWSIngressModeDedicated
	firstClientCanFailoverInPlace := openAIWSIngressTurnCanFailoverInPlace(
		1,
		openAIWSPayloadStringFromRaw(firstClientMessage, "previous_response_id"),
		firstClientMessage,
	)

	wsURL := ""
	wsHost := "-"
	wsPath := "-"
	if forceHTTPBridge {
		wsHost = "xai-http-bridge"
		wsPath = "/v1/responses"
	} else {
		var err error
		wsURL, err = s.buildOpenAIResponsesWSURL(account)
		if err != nil {
			return fmt.Errorf("build ws url: %w", err)
		}
		if parsedURL, parseErr := url.Parse(wsURL); parseErr == nil && parsedURL != nil {
			wsHost = normalizeOpenAIWSLogValue(parsedURL.Host)
			wsPath = normalizeOpenAIWSLogValue(parsedURL.Path)
		}
	}
	debugEnabled := isOpenAIWSModeDebugEnabled()
	isCodexCLI := openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator")) || (s.cfg != nil && s.cfg.Gateway.ForceCodexCLI)

	type openAIWSClientPayload struct {
		payloadRaw               []byte
		accountIdentitySourceRaw []byte
		rawForHash               []byte
		promptCacheKey           string
		previousResponseID       string
		originalModel            string
		imageBillingModel        string
		imageSizeTier            string
		imageInputSize           string
		payloadBytes             int
		requestedReasoningEffort *string
	}
	ingressSessionOriginalModel := ""
	activeTurnMetadata := ""
	activeWindowID := ""
	if c != nil {
		activeTurnMetadata = strings.TrimSpace(c.GetHeader(openAIWSTurnMetadataHeader))
		activeWindowID = strings.TrimSpace(c.GetHeader("x-codex-window-id"))
	}

	applyPayloadMutation := func(current []byte, path string, value any) ([]byte, error) {
		next, err := sjson.SetBytes(current, path, value)
		if err == nil {
			return next, nil
		}

		// 仅在确实需要修改 payload 且 sjson 失败时，退回 map 路径确保兼容性。
		payload := make(map[string]any)
		if unmarshalErr := json.Unmarshal(current, &payload); unmarshalErr != nil {
			return nil, err
		}
		switch path {
		case "type", "model":
			payload[path] = value
		case "client_metadata." + openAIWSTurnMetadataHeader:
			setOpenAIWSTurnMetadata(payload, fmt.Sprintf("%v", value))
		case "client_metadata.x-codex-window-id":
			setOpenAIWSWindowIDMetadata(payload, fmt.Sprintf("%v", value))
		default:
			return nil, err
		}
		rebuilt, marshalErr := json.Marshal(payload)
		if marshalErr != nil {
			return nil, marshalErr
		}
		return rebuilt, nil
	}

	parseClientPayload := func(turn int, raw []byte) (openAIWSClientPayload, error) {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "empty websocket request payload", nil)
		}
		if !gjson.ValidBytes(trimmed) {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", errors.New("invalid json"))
		}
		// 帧内重复字段会让这里 gjson 读到的首个值与后续重编码/上游读到的值分叉
		// （GHSA-p3r4-jcm3-2hph），在读取任何字段之前拒绝。
		if field, conflict := requestmodel.ConflictingField("application/json", trimmed); conflict {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, fmt.Sprintf("websocket request payload declares field %.64q more than once", field), nil)
		}

		values := gjson.GetManyBytes(trimmed, "type", "model", "prompt_cache_key", "previous_response_id")
		eventType := strings.TrimSpace(values[0].String())
		normalized := trimmed
		switch eventType {
		case "":
			eventType = "response.create"
			next, setErr := applyPayloadMutation(normalized, "type", eventType)
			if setErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", setErr)
			}
			normalized = next
		case "response.create":
		case "response.append":
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(
				coderws.StatusPolicyViolation,
				"response.append is not supported in ws v2; use response.create with previous_response_id",
				nil,
			)
		default:
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(
				coderws.StatusPolicyViolation,
				fmt.Sprintf("unsupported websocket request type: %s", eventType),
				nil,
			)
		}
		if next, policyErr := applyOpenAIWSReasoningEffortPolicy(normalized, hooks); policyErr != nil {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, policyErr.Error(), policyErr)
		} else {
			normalized = next
		}
		responsesLite := isOpenAIResponsesLiteWebSocketPayload(normalized)
		if compatibilityBody, compatibilityChanged, compatibilityErr := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(s.cfg, normalized, account, responsesLite); compatibilityErr != nil {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", compatibilityErr)
		} else if compatibilityChanged {
			normalized = compatibilityBody
		}
		if account.IsOpenAIOAuthLike() {
			aliasedBody, reverse, aliased, aliasErr := aliasOpenAIOAuthReservedToolNamesBody(normalized)
			if aliasErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, aliasErr.Error(), aliasErr)
			}
			updateCodexToolNameReverseForWSFrame(c, normalized, reverse)
			if aliased {
				normalized = aliasedBody
			}
		}

		originalModel := strings.TrimSpace(values[1].String())
		modelMissing := originalModel == ""
		if originalModel == "" {
			// 入站 WS 长会话里，部分客户端只在第一轮 response.create 上声明
			// model，后续 turn 复用同一 session-level model。为避免因省略
			// model 直接断开用户连接，这里回落到上一轮已通过校验的客户端模型，
			// 并在下方写回上游 payload，保证账号模型映射/fast policy/图片权限
			// 仍按同一模型执行。
			originalModel = ingressSessionOriginalModel
			if originalModel == "" {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(
					coderws.StatusPolicyViolation,
					"model is required in response.create payload",
					nil,
				)
			}
		}
		promptCacheKey := strings.TrimSpace(values[2].String())
		previousResponseID := strings.TrimSpace(values[3].String())
		previousResponseIDKind := ClassifyOpenAIPreviousResponseIDKind(previousResponseID)
		if previousResponseID != "" && previousResponseIDKind == OpenAIPreviousResponseIDKindMessageID {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(
				coderws.StatusPolicyViolation,
				"previous_response_id must be a response.id (resp_*), not a message id",
				nil,
			)
		}
		frameTurnMetadata := strings.TrimSpace(gjson.GetBytes(normalized, "client_metadata."+openAIWSTurnMetadataHeader).String())
		frameWindowID := strings.TrimSpace(gjson.GetBytes(normalized, "client_metadata.x-codex-window-id").String())
		if frameTurnMetadata != "" {
			activeTurnMetadata = frameTurnMetadata
			if w := strings.TrimSpace(gjson.Get(frameTurnMetadata, "window_id").String()); w != "" {
				activeWindowID = w
			}
		} else if frameWindowID != "" {
			activeWindowID = frameWindowID
			if activeTurnMetadata != "" && strings.TrimSpace(gjson.Get(activeTurnMetadata, "window_id").String()) != frameWindowID {
				activeTurnMetadata = ""
			}
		} else if activeTurnMetadata != "" {
			next, setErr := applyPayloadMutation(normalized, "client_metadata."+openAIWSTurnMetadataHeader, activeTurnMetadata)
			if setErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", setErr)
			}
			normalized = next
		} else if activeWindowID != "" {
			next, setErr := applyPayloadMutation(normalized, "client_metadata.x-codex-window-id", activeWindowID)
			if setErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", setErr)
			}
			normalized = next
		}
		accountIdentitySourceRaw := append([]byte(nil), normalized...)
		accountScopedPayload, accountScoped, scopeErr := applyCodexAccountIdentityClientMetadataRaw(normalized, codexAccountIdentitySource(c, account), getAPIKeyIDFromContext(c), codexClientSessionID(c))
		if scopeErr != nil {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket identity metadata", scopeErr)
		}
		if accountScoped {
			normalized = accountScopedPayload
		}
		if responsesLite {
			litePayload, _, liteErr := normalizeOpenAIResponsesLitePayloadForAccount(normalized, account)
			if liteErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(
					coderws.StatusPolicyViolation,
					liteErr.Error(),
					liteErr,
				)
			}
			normalized = litePayload
		}
		apiKey := getAPIKeyFromContext(c)
		imageGenerationAllowed := GroupAllowsImageGeneration(apiKeyGroup(apiKey))
		codexImageGenerationExplicitToolPolicy := codexImageGenerationExplicitToolPolicyAllow
		if isCodexCLI {
			codexImageGenerationExplicitToolPolicy = account.CodexImageGenerationExplicitToolPolicy()
		}
		codexBridgeEnabled := isCodexCLI &&
			!isOpenAIResponsesLiteWebSocketPayload(normalized) &&
			imageGenerationAllowed &&
			codexImageGenerationExplicitToolPolicy != codexImageGenerationExplicitToolPolicyStrip &&
			s.isCodexImageGenerationBridgeEnabled(ctx, account, apiKey)
		if codexBridgeEnabled {
			payloadMap := make(map[string]any)
			if err := decodeOpenAIJSONUseNumber(normalized, &payloadMap); err != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", err)
			}
			bridgeModified := false
			if ensureOpenAIResponsesImageGenerationTool(payloadMap) {
				bridgeModified = true
				logOpenAIWSModeInfo("ingress_ws_codex_image_tool_injected account_id=%d", account.ID)
			}
			if ensureOpenAIResponsesImageGenerationToolChoiceAuto(payloadMap) {
				bridgeModified = true
				logOpenAIWSModeInfo("ingress_ws_codex_image_tool_choice_auto account_id=%d", account.ID)
			}
			if normalizeOpenAIResponsesImageGenerationTools(payloadMap) {
				bridgeModified = true
			}
			if applyCodexImageGenerationBridgeInstructions(payloadMap) {
				bridgeModified = true
				logOpenAIWSModeInfo("ingress_ws_codex_image_bridge_instructions_added account_id=%d", account.ID)
			}
			if bridgeModified {
				rebuilt, marshalErr := json.Marshal(payloadMap)
				if marshalErr != nil {
					return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", marshalErr)
				}
				normalized = rebuilt
			}
		}
		requestModel := originalModel
		if hooks != nil && hooks.MapRequestModel != nil {
			mappedModel, mapErr := hooks.MapRequestModel(turn, originalModel)
			if mapErr != nil {
				return openAIWSClientPayload{}, mapErr
			}
			if mappedModel = strings.TrimSpace(mappedModel); mappedModel != "" {
				requestModel = mappedModel
			}
		}
		upstreamModel := normalizeOpenAIModelForUpstream(account, account.GetMappedModel(requestModel))
		requestedReasoningEffort := ResolveRequestedReasoningEffort(trimmed, originalModel, upstreamModel)
		if modelMissing || upstreamModel != originalModel {
			next, setErr := applyPayloadMutation(normalized, "model", upstreamModel)
			if setErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", setErr)
			}
			normalized = next
		}
		if next, policyErr := enforceOpenAIWSGPT63PersistentCeiling(normalized, upstreamModel, hooks); policyErr != nil {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, policyErr.Error(), policyErr)
		} else {
			normalized = next
		}
		SetOpsUpstreamModel(c, upstreamModel)
		if isCodexCLI && codexImageGenerationExplicitToolPolicy == codexImageGenerationExplicitToolPolicyStrip {
			if stripped, changed, stripErr := stripOpenAIImageGenerationToolsFromRawPayload(normalized); stripErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", stripErr)
			} else if changed {
				normalized = stripped
				logOpenAIWSModeInfo("ingress_ws_codex_image_tool_stripped_by_policy account_id=%d", account.ID)
			}
		}
		if stripped, changed, stripErr := stripCodexSparkImageGenerationToolFromRawPayload(normalized, upstreamModel); stripErr != nil {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", stripErr)
		} else if changed {
			normalized = stripped
			logOpenAIWSModeInfo("ingress_ws_codex_spark_image_tool_stripped account_id=%d", account.ID)
		}
		// normalized 由 parseClientPayload 中已通过 gjson.ValidBytes 校验的字节派生，
		// 后续改写只走 sjson 或 decode→json.Marshal，合法性保持，因此跳过重复校验。
		imageIntent := IsImageGenerationIntentForPlatformValidated(openAIResponsesEndpoint, originalModel, normalized, account.Platform)
		if imageIntent && !imageGenerationAllowed {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, ImageGenerationPermissionMessage(), nil)
		}
		imageBillingModel := ""
		imageSizeTier := ""
		imageInputSize := ""
		if imageIntent {
			var imageCfgErr error
			imageCfg, imageCfgErr := resolveOpenAIResponsesImageBillingConfigDetailedFromBody(normalized, originalModel)
			if imageCfgErr != nil {
				return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, imageCfgErr.Error(), imageCfgErr)
			}
			imageBillingModel = imageCfg.Model
			imageSizeTier = imageCfg.SizeTier
			imageInputSize = imageCfg.InputSize
		}

		// Apply OpenAI Fast Policy on the response.create frame using the same
		// evaluator/normalize/scope rules as the HTTP entrypoints. This is the
		// single integration point for all WS ingress turns (first + follow-up
		// frames flow through here).
		//
		// Model fallback: first turn still requires model at the handler layer；
		// follow-up response.create frames may omit it and then reuse
		// ingressSessionOriginalModel. We always write a concrete upstream model
		// before evaluating policy, so whitelist / filter behavior remains stable.
		policyApplied, blocked, policyErr := s.applyOpenAIFastPolicyToWSResponseCreate(ctx, account, upstreamModel, normalized)
		if policyErr != nil {
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", policyErr)
		}
		if blocked != nil {
			MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
			// Send a Realtime-style error event to the client first, then
			// signal the handler to close the connection with PolicyViolation.
			// We intentionally do NOT forward this frame upstream.
			//
			// coder/websocket@v1.8.14 Conn.Write is synchronous and flushes
			// the underlying bufio writer before returning (write.go:42 →
			// 307-311), and the subsequent close handshake re-acquires the
			// same writeFrameMu, so the error event is guaranteed to reach
			// the kernel send buffer before any close frame is queued.
			eventBytes := buildOpenAIFastPolicyBlockedWSEvent(blocked)
			if eventBytes != nil {
				writeCtx, cancel := context.WithTimeout(initialAdmission, s.openAIWSWriteTimeout())
				if writeCtx.Err() == nil {
					_ = clientConn.Write(writeCtx, coderws.MessageText, eventBytes)
				}
				cancel()
			}
			return openAIWSClientPayload{}, NewOpenAIWSClientCloseError(
				coderws.StatusPolicyViolation,
				blocked.Message,
				blocked,
			)
		}
		normalized = policyApplied
		// ctx_pool 是当前 OAuth 的主路径。每轮都在最终载荷上覆写指纹，避免前面的
		// metadata 注入、模型策略或兼容转换重新带回客户端设备标识。
		var clientHeaders http.Header
		if c != nil && c.Request != nil {
			clientHeaders = c.Request.Header
		}
		fingerprintIDs := resolveCodexFingerprintIDsFromRequest(account, clientHeaders)
		if rewritten, changed := applyCodexFingerprintRawPayload(normalized, fingerprintIDs); changed {
			normalized = rewritten
		}
		storeCodexFingerprintIDs(c, fingerprintIDs)
		ingressSessionOriginalModel = originalModel

		return openAIWSClientPayload{
			payloadRaw:               normalized,
			accountIdentitySourceRaw: accountIdentitySourceRaw,
			rawForHash:               trimmed,
			promptCacheKey:           promptCacheKey,
			previousResponseID:       previousResponseID,
			originalModel:            originalModel,
			imageBillingModel:        imageBillingModel,
			imageSizeTier:            imageSizeTier,
			imageInputSize:           imageInputSize,
			payloadBytes:             len(normalized),
			requestedReasoningEffort: requestedReasoningEffort,
		}, nil
	}

	writeClientEvent := func(writeCtx context.Context, message []byte) error {
		message = restoreCodexToolNamesFromContext(c, message)
		message = rewriteCodexResponseMetadataModelsETag(getOpenAIGroupIDFromContext(c), message)
		return clientSession.WriteMessage(writeCtx, coderws.MessageText, message)
	}
	writeClientMessage := func(message []byte) error {
		writeCtx, cancel := context.WithTimeout(initialAdmission, s.openAIWSWriteTimeout())
		defer cancel()
		if cause := context.Cause(writeCtx); cause != nil {
			return cause
		}
		return writeClientEvent(writeCtx, message)
	}

	readClientMessage := func() ([]byte, error) {
		idleTimeout := s.openAIWSIngressInterTurnIdleTimeout()
		msgType, payload, readErr := clientSession.nextWithTimeout(ctx, idleTimeout, nil, nil)
		if errors.Is(readErr, context.DeadlineExceeded) && ctx.Err() == nil && clientSession.PeerErr() == nil {
			_ = clientSession.Close(coderws.StatusNormalClosure, "websocket idle timeout")
			readErr = NewOpenAIWSClientCloseError(coderws.StatusNormalClosure, "websocket idle timeout", readErr)
		}
		if readErr != nil {
			var closeErr *OpenAIWSClientCloseError
			if errors.As(readErr, &closeErr) && closeErr.StatusCode() == coderws.StatusNormalClosure {
				logOpenAIWSModeInfo("ingress_ws_inter_turn_idle_timeout account_id=%d timeout_seconds=%d", account.ID, int(idleTimeout.Seconds()))
			}
			return nil, readErr
		}
		if msgType != coderws.MessageText && msgType != coderws.MessageBinary {
			return nil, NewOpenAIWSClientCloseError(
				coderws.StatusPolicyViolation,
				fmt.Sprintf("unsupported websocket client message type: %s", msgType.String()),
				nil,
			)
		}
		return payload, nil
	}

	firstPayload, err := parseClientPayload(1, firstClientMessage)
	if err != nil {
		return err
	}

	useHTTPBridge := forceHTTPBridge || s.shouldBridgeOpenAIWSHTTP(account, firstPayload.payloadBytes, firstPayload.previousResponseID)
	turnState := strings.TrimSpace(c.GetHeader(openAIWSTurnStateHeader))
	stateStore := s.getOpenAIWSStateStore()
	groupID := getOpenAIGroupIDFromContext(c)
	apiKeyID := getAPIKeyIDFromContext(c)
	storeDisabledConnMode := s.openAIWSStoreDisabledConnMode()
	sessionHash := ""
	preferredConnID := ""
	storeDisabled := false
	refreshIngressRouteState := func(payload openAIWSClientPayload) {
		// 会话级状态按执行作用域隔离：codex 多智能体共用 session-id，只有线程标识能把
		// 父线程与子智能体区分开；没有声明身份时沿用原会话哈希。账号粘性仍由 handler 决定。
		sessionHash = s.GenerateSessionHash(c, payload.rawForHash)
		if scope, _ := resolveOpenAIWSExecutionScope(c, payload.rawForHash, apiKeyID); scope != "" {
			sessionHash = scope
		}
		preferredConnID = ""
		storeDisabled = s.isOpenAIWSStoreDisabledInRequestRaw(payload.payloadRaw, account)
		if useHTTPBridge {
			// Sticky account affinity may be shared, but an HTTP bridge must not
			// inherit another connection's native WS turn state or socket binding.
			return
		}
		if turnState == "" && stateStore != nil && sessionHash != "" {
			if savedTurnState, ok := stateStore.GetSessionTurnState(groupID, sessionHash); ok {
				turnState = savedTurnState
			}
		}

		if stateStore != nil && payload.previousResponseID != "" {
			if connID, ok := stateStore.GetResponseConn(payload.previousResponseID); ok {
				preferredConnID = connID
			}
		}

		if stateStore != nil && storeDisabled && payload.previousResponseID == "" && sessionHash != "" {
			if connID, ok := stateStore.GetSessionConn(groupID, sessionHash); ok {
				preferredConnID = connID
			}
		}
	}
	refreshIngressRouteState(firstPayload)

	if useHTTPBridge {
		bridgeThreshold, bridgeThresholdSource := s.openAIWSHTTPBridgeThreshold(account)
		logOpenAIWSModeInfo(
			"ingress_ws_http_bridge_start account_id=%d account_type=%s payload_bytes=%d threshold_bytes=%d threshold_source=%s has_session_hash=%v store_disabled=%v",
			account.ID,
			account.Type,
			firstPayload.payloadBytes,
			bridgeThreshold,
			bridgeThresholdSource,
			sessionHash != "",
			storeDisabled,
		)
		currentBridgePayload := firstPayload
		// Keep the first turn as the stable conversation seed. The mapped model
		// is resolved again for each turn below so an in-connection model switch
		// cannot reuse another model's upstream cache identity.
		var grokCacheSeedPayload []byte
		if account.Platform == PlatformGrok {
			grokCacheSeedPayload = firstPayload.payloadRaw
		}
		// The seed is fixed for this socket. Keep only the last model's digest;
		// never retain a second copy of the first frame or share it across sockets.
		var cachedSeedModel, cachedSeedIdentity string
		history := openAIWSLegacyBridgeHistory{budget: &ResponsesWSBridgeHistory{}}
		if hooks != nil && hooks.BridgeHistory != nil {
			history.budget = hooks.BridgeHistory
		}
		defer history.close()
		historyLost := false
		lastBridgeWindowID := ""
		var bridgeReplayInput []json.RawMessage
		bridgeReplayInputExists := false
		bridgeLastResponseID := ""
		var bridgeAccountFailoverInput []json.RawMessage
		bridgeAccountFailoverInputExists := false
		for turn := 1; ; turn++ {
			if clientSession.PeerErr() != nil {
				return ErrOpenAIWSClientGone
			}
			// Normal bridge replay is intentionally account-specific because it is
			// sent on this attempt. Account failover replay instead starts from the
			// client/handler payload before this account's timezone replacement.
			accountFailoverPayloadRaw := currentBridgePayload.payloadRaw
			if turn == 1 {
				accountFailoverPayloadRaw = firstClientReplayBaseline
				firstClientReplayBaseline = nil
			}
			if turn > 1 && hooks != nil && hooks.BeforeRequest != nil {
				if err := hooks.BeforeRequest(turn, currentBridgePayload.rawForHash, currentBridgePayload.originalModel); err != nil {
					return err
				}
			}
			if err := hooks.beforeTurn(clientSession, ctx, turn, func() {}); err != nil {
				return err
			}
			if turn > 1 && hooks != nil && hooks.TransformRequest != nil {
				transformed := []byte(nil)
				var transformErr error
				if hooks.transformRequestTimezoneReplayBaseline != nil {
					accountFailoverPayloadRaw, transformed, transformErr = hooks.transformRequestTimezoneReplayBaseline(
						turn,
						currentBridgePayload.payloadRaw,
						currentBridgePayload.originalModel,
					)
				} else {
					transformed, transformErr = hooks.TransformRequest(turn, currentBridgePayload.payloadRaw, currentBridgePayload.originalModel)
					accountFailoverPayloadRaw = transformed
				}
				if transformErr != nil {
					return transformErr
				}
				if len(transformed) == 0 || !gjson.ValidBytes(transformed) {
					return NewOpenAIWSClientCloseError(
						coderws.StatusPolicyViolation,
						"invalid websocket request payload after attachment processing",
						errors.New("invalid transformed websocket payload"),
					)
				}
				currentBridgePayload.payloadRaw = transformed
				currentBridgePayload.payloadBytes = len(transformed)
			}
			if turnState != "" && c != nil && c.Request != nil {
				c.Request.Header.Set(openAIWSTurnStateHeader, turnState)
			}
			if c != nil && sessionHash != "" {
				c.Set(openAIWSIngressSessionHashContextKey, sessionHash)
			}
			boundaryPayload, contextWindowBoundary, boundaryErr := normalizeOpenAIWSContextWindowBoundary(
				currentBridgePayload.payloadRaw,
				lastBridgeWindowID,
			)
			if boundaryErr != nil {
				return fmt.Errorf("normalize Codex websocket http bridge context-window boundary: %w", boundaryErr)
			}
			if contextWindowBoundary.Changed {
				if contextWindowBoundary.PreviousResponseIDRemoved {
					responsesLite := isOpenAIResponsesLiteWebSocketPayload(boundaryPayload)
					if compatBody, compatChanged, compatErr := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(s.cfg, boundaryPayload, account, responsesLite); compatErr != nil {
						return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", compatErr)
					} else if compatChanged {
						boundaryPayload = compatBody
					}
				}
				currentBridgePayload.payloadRaw = boundaryPayload
				currentBridgePayload.payloadBytes = len(boundaryPayload)
				currentBridgePayload.previousResponseID = ""
				historyLost = false
				bridgeReplayInput = nil
				bridgeReplayInputExists = false
				bridgeAccountFailoverInput = nil
				bridgeAccountFailoverInputExists = false
				history.resize(0)
				logOpenAIWSModeInfo(
					"ingress_ws_http_bridge_context_window_changed account_id=%d turn=%d action=reset_bridge_replay_state previous_window_id=%s current_window_id=%s previous_response_id_removed=%v",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(lastBridgeWindowID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(contextWindowBoundary.WindowID, openAIWSIDValueMaxLen),
					contextWindowBoundary.PreviousResponseIDRemoved,
				)
			}
			// 剥离本会话或同 API Key 在目标账号上已知失效的加密项，阻断同一失效密文随历史反复触发上游拒绝。
			// 历史序列须同步剥离，否则与已剥离的当前 input 项错位，prefix 复用失配。
			if invalidDigests := s.invalidEncryptedContentDigestsForAccount(groupID, sessionHash, apiKeyID, account.ID); len(invalidDigests) > 0 {
				strippedPayload, strippedCount := s.stripSessionInvalidEncryptedContentLogged(
					currentBridgePayload.payloadRaw, invalidDigests, "ingress_ws_http_bridge_invalid_encrypted_lineage_strip", account.ID, turn,
				)
				if strippedCount > 0 {
					currentBridgePayload.payloadRaw = strippedPayload
					currentBridgePayload.payloadBytes = len(strippedPayload)
				}
				if bytes.Equal(accountFailoverPayloadRaw, currentBridgePayload.payloadRaw) {
					accountFailoverPayloadRaw = currentBridgePayload.payloadRaw
				} else if strippedFailoverPayload, strippedFailoverCount := s.stripSessionInvalidEncryptedContentLogged(
					accountFailoverPayloadRaw,
					invalidDigests,
					"ingress_ws_http_bridge_failover_replay_invalid_encrypted_lineage_strip",
					account.ID,
					turn,
				); strippedFailoverCount > 0 {
					accountFailoverPayloadRaw = strippedFailoverPayload
				}
				if bridgeReplayInputExists {
					bridgeReplayInput, _ = stripOpenAIInvalidEncryptedContentFromReplayItems(bridgeReplayInput, invalidDigests)
				}
				if bridgeAccountFailoverInputExists {
					bridgeAccountFailoverInput, _ = stripOpenAIInvalidEncryptedContentFromReplayItems(bridgeAccountFailoverInput, invalidDigests)
				}
			}
			bridgePayloadRaw := currentBridgePayload.payloadRaw
			bridgePayloadBytes := currentBridgePayload.payloadBytes
			toolOutputCoverage := AnalyzeToolCallOutputContextCoverageBytes(currentBridgePayload.payloadRaw)
			needsBridgeReplay := currentBridgePayload.previousResponseID != "" ||
				(toolOutputCoverage.HasFunctionCallOutput && !toolOutputCoverage.ContextCoversAllCallIDs)
			if needsBridgeReplay && historyLost {
				return NewResponsesWSBridgeHistoryCloseError()
			}
			// A sticky account binding is not proof of replay history. The HTTP
			// bridge must rebuild the parent on this connection or reject before POST.
			if parent := currentBridgePayload.previousResponseID; parent != "" &&
				(parent != bridgeLastResponseID || !bridgeReplayInputExists || len(bridgeReplayInput) == 0) {
				return NewOpenAIWSClientCloseError(
					coderws.StatusPolicyViolation,
					"previous_response_id cannot be resolved on this connection; resend full input without previous_response_id",
					nil,
				)
			}
			if !needsBridgeReplay {
				// A self-contained request replaces the previous replay chain.
				bridgeReplayInput, bridgeAccountFailoverInput = nil, nil
				bridgeReplayInputExists, bridgeAccountFailoverInputExists = false, false
				history.resize(0)
			}
			// The two replay chains may differ only in this account's timezone rewrite.
			// Share owned item bodies when the input is exactly the same, not when it differs.
			sameInput := gjson.Get(openAIWSPayloadStringView(currentBridgePayload.payloadRaw), "input").Raw ==
				gjson.Get(openAIWSPayloadStringView(accountFailoverPayloadRaw), "input").Raw
			var turnReplayInput, turnAccountFailoverInput []json.RawMessage
			var turnReplayInputExists, turnAccountFailoverInputExists bool
			var failoverItems []json.RawMessage
			var failoverItemsExist, failoverItemsParsed bool
			readFailoverItems := func() error {
				items, exists, err := openAIWSExtractNormalizedInputSequence(accountFailoverPayloadRaw)
				if err != nil {
					return fmt.Errorf("build websocket http bridge account-failover replay input: %w", err)
				}
				failoverItems, failoverItemsExist, failoverItemsParsed = items, exists, true
				return nil
			}
			cacheTurn := ResponsesWSBridgeReplayInputFits(currentBridgePayload.payloadRaw, ResponsesWSBridgeHistoryLimit) &&
				(sameInput || ResponsesWSBridgeReplayInputFits(accountFailoverPayloadRaw, ResponsesWSBridgeHistoryLimit))
			if cacheTurn {
				items, exists, extractErr := openAIWSExtractNormalizedInputSequence(currentBridgePayload.payloadRaw)
				if extractErr != nil {
					return fmt.Errorf("build websocket http bridge replay input: %w", extractErr)
				}
				if sameInput {
					failoverItems, failoverItemsExist, failoverItemsParsed = items, exists, true
				} else if err := readFailoverItems(); err != nil {
					return err
				}
				cacheTurn = history.reserve(ResponsesWSBridgeReplayUnionBytes(items, failoverItems))
				if cacheTurn {
					items = CloneResponsesWSBridgeReplayItems(items)
					if sameInput {
						failoverItems = items
					} else {
						failoverItems = CloneResponsesWSBridgeReplayItems(failoverItems)
					}
					turnReplayInput, turnReplayInputExists = buildOpenAIWSReplayInputSequenceFromItems(
						bridgeReplayInput, bridgeReplayInputExists, items, exists, needsBridgeReplay,
					)
					turnAccountFailoverInput, turnAccountFailoverInputExists = buildOpenAIWSReplayInputSequenceFromItems(
						bridgeAccountFailoverInput, bridgeAccountFailoverInputExists, failoverItems, failoverItemsExist, needsBridgeReplay,
					)
					cacheTurn = history.resize(ResponsesWSBridgeReplayUnionBytes(turnReplayInput, turnAccountFailoverInput))
				}
			} else {
				history.budget.LogLimit(openAIWSLegacyBridgeHistoryPath, "connection")
			}
			if !cacheTurn {
				if needsBridgeReplay {
					return NewResponsesWSBridgeHistoryCloseError()
				}
				turnReplayInput, turnReplayInputExists = nil, false
				history.resize(0)
				// An oversized self-contained turn can still fail over during this turn,
				// but its client-baseline input must not become retained replay history.
				if !failoverItemsParsed {
					if err := readFailoverItems(); err != nil {
						return err
					}
				}
				turnAccountFailoverInput, turnAccountFailoverInputExists = failoverItems, failoverItemsExist
			}
			if needsBridgeReplay && turnReplayInputExists {
				updatedPayload, setInputErr := setOpenAIWSPayloadInputSequence(
					currentBridgePayload.payloadRaw,
					turnReplayInput,
					true,
				)
				if setInputErr != nil {
					return fmt.Errorf("set websocket http bridge replay input: %w", setInputErr)
				}
				// Only the proven full replay may replace a client-supplied parent.
				if currentBridgePayload.previousResponseID != "" {
					updatedPayload, setInputErr = sjson.DeleteBytes(updatedPayload, "previous_response_id")
					if setInputErr != nil {
						return fmt.Errorf("remove reconstructed websocket HTTP bridge parent: %w", setInputErr)
					}
				}
				bridgePayloadRaw = updatedPayload
				bridgePayloadBytes = len(updatedPayload)
				logOpenAIWSModeInfo(
					"ingress_ws_http_bridge_replay_input account_id=%d turn=%d input_items=%d previous_response_id_present=%v has_tool_output=%v",
					account.ID,
					turn,
					len(turnReplayInput),
					currentBridgePayload.previousResponseID != "",
					openAIWSRawPayloadHasToolCallOutput(currentBridgePayload.payloadRaw),
				)
			}
			if hooks != nil && hooks.ObserveForwardRequest != nil {
				hooks.ObserveForwardRequest(turn, bridgePayloadRaw, currentBridgePayload.originalModel)
			}
			grokCacheIdentity := ""
			if account.Platform == PlatformGrok {
				model := resolveGrokWSUpstreamModel(account, currentBridgePayload.payloadRaw, currentBridgePayload.originalModel)
				if model != cachedSeedModel {
					cachedSeedIdentity, err = resolveGrokWSCacheIdentity(c, account, grokCacheSeedPayload, currentBridgePayload.payloadRaw, currentBridgePayload.originalModel)
					if err != nil {
						return fmt.Errorf("resolve Grok websocket cache identity: %w", err)
					}
					cachedSeedModel = model
				}
				grokCacheIdentity = cachedSeedIdentity
			}
			collector := &openAIWSToolCallReplayCollector{
				all:      openAIWSReplayOutput{reserve: history.reserve},
				reserve:  history.reserve,
				disabled: !cacheTurn,
			}
			bridgeCtx, stopBridge := clientSession.AdmissionContext(ctx)
			bridgeCtx = WithOpenAIAttachmentTurn(bridgeCtx, hooks.attachment(turn))
			result, bridgeErr := s.proxyOpenAIWSHTTPBridgeTurn(
				bridgeCtx,
				c,
				account,
				token,
				bridgePayloadRaw,
				bridgePayloadBytes,
				currentBridgePayload.originalModel,
				currentBridgePayload.imageBillingModel,
				currentBridgePayload.imageSizeTier,
				currentBridgePayload.imageInputSize,
				grokCacheIdentity,
				turn,
				collector,
				writeClientMessage,
			)
			stopBridge()
			if cause := context.Cause(ctx); cause != nil {
				bridgeErr = cause
			} else if bridgeErr != nil && clientSession.PeerErr() != nil {
				bridgeErr = ErrOpenAIWSClientGone
			}
			if result != nil {
				// The HTTP payload can contain a policy rewrite or replayed configuration from an earlier turn.
				result.RequestedReasoningEffort = currentBridgePayload.requestedReasoningEffort
			}
			if hooks != nil && hooks.AfterTurn != nil {
				hooks.AfterTurn(turn, result, bridgeErr)
			}
			if bridgeErr != nil {
				var failoverErr *UpstreamFailoverError
				if turn > 1 && errors.As(bridgeErr, &failoverErr) && failoverErr != nil {
					retryPayload, retrySafe, retryPayloadErr := buildOpenAIWSCurrentTurnRetryPayload(
						currentBridgePayload.accountIdentitySourceRaw,
						turnAccountFailoverInput,
						turnAccountFailoverInputExists,
						currentBridgePayload.originalModel,
					)
					if retryPayloadErr != nil {
						return fmt.Errorf("build websocket current-turn failover payload: %w", retryPayloadErr)
					}
					if !retrySafe {
						retryPayload = nil
					}
					return newOpenAIWSCurrentTurnFailoverError(bridgeErr, retryPayload)
				}
				return bridgeErr
			}
			if result == nil {
				return errors.New("websocket http bridge turn result is nil")
			}
			historyLost = !cacheTurn || collector.overflow
			if historyLost {
				bridgeReplayInput, bridgeAccountFailoverInput = nil, nil
				bridgeReplayInputExists, bridgeAccountFailoverInputExists = false, false
				history.resize(0)
			} else {
				// turnReplayInput/turnAccountFailoverInput 可能共享同一头数组（转移自
				// bridgeCurrentItems），保存历史必须经 combine 新建头，禁止就地 append。
				bridgeReplayInput, bridgeAccountFailoverInput = openAIWSBridgeNextHistory(
					account.Platform, turnReplayInput, turnAccountFailoverInput, result,
				)
				bridgeReplayInputExists = turnReplayInputExists || result.wsReplayInputExists
				bridgeAccountFailoverInputExists = turnAccountFailoverInputExists || len(result.wsAccountFailoverReplayInput) > 0
				if !history.resize(ResponsesWSBridgeReplayUnionBytes(bridgeReplayInput, bridgeAccountFailoverInput)) {
					// 保存的历史超出可用预算时整体丢弃，保证持有预算始终覆盖已保留的历史；
					// 后续续接回合将按 historyLost 以 1013 要求客户端重发完整输入。
					historyLost = true
					bridgeReplayInput, bridgeAccountFailoverInput = nil, nil
					bridgeReplayInputExists, bridgeAccountFailoverInputExists = false, false
					history.resize(0)
				}
			}
			history.budget.LogSize(openAIWSLegacyBridgeHistoryPath)
			if bridgeTurnState := strings.TrimSpace(result.ResponseHeaders.Get(openAIWSTurnStateHeader)); bridgeTurnState != "" {
				// Follow-up turns on this bridge retain their own upstream state;
				// publishing it by session hash would leak it to independent bridges.
				turnState = bridgeTurnState
			}
			if contextWindowBoundary.WindowID != "" {
				lastBridgeWindowID = contextWindowBoundary.WindowID
			}
			responseID := strings.TrimSpace(result.RequestID)
			bridgeLastResponseID = ""
			if result.UpstreamTerminalEvent == "response.completed" || result.UpstreamTerminalEvent == "response.done" {
				bridgeLastResponseID = responseID
			}
			if responseID != "" && stateStore != nil {
				ttl := s.openAIWSResponseStickyTTL()
				logOpenAIWSBindResponseAccountWarn(groupID, account.ID, responseID, stateStore.BindResponseAccount(ctx, groupID, responseID, account.ID, ttl))
			}
			currentBridgePayload = openAIWSClientPayload{}
			nextClientMessage, readErr := readClientMessage()
			if readErr != nil {
				if isOpenAIWSSessionPreempted(ctx) {
					return errOpenAIWSSessionPreempted
				}
				if isOpenAIWSClientDisconnectError(readErr) {
					closeStatus, closeReason := summarizeOpenAIWSReadCloseError(readErr)
					logOpenAIWSModeInfo(
						"ingress_ws_http_bridge_client_closed account_id=%d close_status=%s close_reason=%s",
						account.ID,
						closeStatus,
						truncateOpenAIWSLogValue(closeReason, openAIWSHeaderValueMaxLen),
					)
					return nil
				}
				return fmt.Errorf("read client websocket request: %w", readErr)
			}
			nextPayload, parseErr := parseClientPayload(turn+1, nextClientMessage)
			if parseErr != nil {
				return parseErr
			}
			currentBridgePayload = nextPayload
		}
	}

	firstRoutingFields := gjson.GetManyBytes(firstPayload.payloadRaw, "model", "service_tier")
	wsHeaders, _, buildHdrErr := s.buildOpenAIWSHeaders(
		ctx,
		c,
		account,
		token,
		wsDecision,
		isCodexCLI,
		turnState,
		strings.TrimSpace(c.GetHeader(openAIWSTurnMetadataHeader)),
		firstPayload.promptCacheKey,
		firstRoutingFields[0].String(),
		firstRoutingFields[1].String(),
	)
	if buildHdrErr != nil {
		return fmt.Errorf("build ws headers: %w", buildHdrErr)
	}
	proxyURL, proxyErr := ResolveAccountProxyURL(account)
	if proxyErr != nil {
		return proxyErr
	}
	baseAcquireReq := openAIWSAcquireRequest{
		Account: account,
		WSURL:   wsURL,
		Headers: wsHeaders,
		HeadersFactory: func(factoryCtx context.Context, headers http.Header) (http.Header, error) {
			return s.refreshOpenAIAgentIdentityHeaders(factoryCtx, account, headers)
		},
		ProxyURL:     proxyURL,
		ForceNewConn: false,
	}
	pool := s.getOpenAIWSConnPool()
	if pool == nil {
		return errors.New("openai ws conn pool is nil")
	}

	logOpenAIWSModeInfo(
		"ingress_ws_protocol_confirm account_id=%d account_type=%s transport=%s ws_host=%s ws_path=%s ws_mode=%s store_disabled=%v has_session_hash=%v has_previous_response_id=%v",
		account.ID,
		account.Type,
		normalizeOpenAIWSLogValue(string(wsDecision.Transport)),
		wsHost,
		wsPath,
		normalizeOpenAIWSLogValue(ingressMode),
		storeDisabled,
		sessionHash != "",
		firstPayload.previousResponseID != "",
	)

	if debugEnabled {
		logOpenAIWSModeDebug(
			"ingress_ws_start account_id=%d account_type=%s transport=%s ws_host=%s preferred_conn_id=%s has_session_hash=%v has_previous_response_id=%v store_disabled=%v",
			account.ID,
			account.Type,
			normalizeOpenAIWSLogValue(string(wsDecision.Transport)),
			wsHost,
			truncateOpenAIWSLogValue(preferredConnID, openAIWSIDValueMaxLen),
			sessionHash != "",
			firstPayload.previousResponseID != "",
			storeDisabled,
		)
	}
	if firstPayload.previousResponseID != "" {
		firstPreviousResponseIDKind := ClassifyOpenAIPreviousResponseIDKind(firstPayload.previousResponseID)
		logOpenAIWSModeInfo(
			"ingress_ws_continuation_probe account_id=%d turn=%d previous_response_id=%s previous_response_id_kind=%s preferred_conn_id=%s session_hash=%s header_session_id=%s header_conversation_id=%s has_turn_state=%v turn_state_len=%d has_prompt_cache_key=%v store_disabled=%v",
			account.ID,
			1,
			truncateOpenAIWSLogValue(firstPayload.previousResponseID, openAIWSIDValueMaxLen),
			normalizeOpenAIWSLogValue(firstPreviousResponseIDKind),
			truncateOpenAIWSLogValue(preferredConnID, openAIWSIDValueMaxLen),
			truncateOpenAIWSLogValue(sessionHash, 12),
			openAIWSHeaderValueForLog(baseAcquireReq.Headers, "session_id"),
			openAIWSHeaderValueForLog(baseAcquireReq.Headers, "conversation_id"),
			turnState != "",
			len(turnState),
			firstPayload.promptCacheKey != "",
			storeDisabled,
		)
	}

	acquireTimeout := s.openAIWSAcquireTimeout()
	if acquireTimeout <= 0 {
		acquireTimeout = 30 * time.Second
	}

	agentTaskRecoveryTried := false
	acquireTurnLease := func(acquireCtx context.Context, turn int, preferred string, forcePreferredConn, forceNewConn bool) (*openAIWSConnLease, error) {
		req := cloneOpenAIWSAcquireRequest(baseAcquireReq)
		req.PreferredConnID = strings.TrimSpace(preferred)
		// A local sticky binding can outlive the pooled connection it names. For
		// non-strict turns, treat that as a cache miss instead of allowing the
		// picker to drift to another potentially stale idle connection.
		if req.PreferredConnID != "" && !forcePreferredConn && !pool.HasConn(account.ID, req.PreferredConnID) {
			req.PreferredConnID = ""
		}
		req.ForcePreferredConn = forcePreferredConn
		forceNewByStorePolicy := storeDisabled &&
			req.PreferredConnID == "" &&
			!forcePreferredConn &&
			shouldForceNewConnOnStoreDisabled(storeDisabledConnMode, "")
		// Dedicated mode, store-disabled fresh sessions, and retries all bypass
		// the idle pool. A replacement must not immediately borrow another stale
		// connection after the broken one was evicted.
		req.ForceNewConn = dedicatedMode || forceNewConn || forceNewByStorePolicy
		if req.ForceNewConn {
			req.PreferredConnID = ""
			req.ForcePreferredConn = false
		}
		lease, acquireErr := pool.Acquire(acquireCtx, req)
		var dialErr *openAIWSDialError
		if acquireCtx.Err() == nil && acquireErr != nil && s.isAgentIdentityAccount(acquireCtx, account) && errors.As(acquireErr, &dialErr) && isAgentIdentityTaskInvalidWSDialError(dialErr) && !agentTaskRecoveryTried {
			agentTaskRecoveryTried = true
			if recoveryErr := s.recoverAgentIdentityTask(acquireCtx, account, account.GetCredential("task_id")); recoveryErr != nil {
				return nil, fmt.Errorf("agent identity task recovery failed: %w", recoveryErr)
			}
			lease, acquireErr = pool.Acquire(acquireCtx, req)
		}
		if cause := context.Cause(acquireCtx); cause != nil {
			if lease != nil {
				lease.AbortAndJoin()
				lease.Release()
			}
			return nil, cause
		}
		if acquireErr != nil {
			if isOpenAIWSSessionPreempted(ctx) {
				return nil, errOpenAIWSSessionPreempted
			}
			canonicalModel := canonicalOpenAIAccountSchedulingModel(account, ingressSessionOriginalModel)
			accountStateCtx := withOpenAIWSBoundAccountState(acquireCtx)
			s.handleOpenAIWSDialTransientFailure(accountStateCtx, account, canonicalModel, acquireErr)
			dialStatus, dialClass, dialCloseStatus, dialCloseReason, dialRespServer, dialRespVia, dialRespCFRay, dialRespReqID := summarizeOpenAIWSDialError(acquireErr)
			logOpenAIWSModeInfo(
				"ingress_ws_upstream_acquire_fail account_id=%d turn=%d reason=%s dial_status=%d dial_class=%s dial_close_status=%s dial_close_reason=%s dial_resp_server=%s dial_resp_via=%s dial_resp_cf_ray=%s dial_resp_x_request_id=%s cause=%s preferred_conn_id=%s force_preferred_conn=%v force_new_conn=%v ws_host=%s ws_path=%s proxy_enabled=%v",
				account.ID,
				turn,
				normalizeOpenAIWSLogValue(classifyOpenAIWSAcquireError(acquireErr)),
				dialStatus,
				dialClass,
				dialCloseStatus,
				truncateOpenAIWSLogValue(dialCloseReason, openAIWSHeaderValueMaxLen),
				dialRespServer,
				dialRespVia,
				dialRespCFRay,
				dialRespReqID,
				truncateOpenAIWSLogValue(acquireErr.Error(), openAIWSLogValueMaxLen),
				truncateOpenAIWSLogValue(preferred, openAIWSIDValueMaxLen),
				forcePreferredConn,
				req.ForceNewConn,
				wsHost,
				wsPath,
				account.ProxyID != nil && account.Proxy != nil,
			)
			var dialErr *openAIWSDialError
			if errors.As(acquireErr, &dialErr) && dialErr != nil && dialErr.StatusCode == http.StatusTooManyRequests {
				s.persistOpenAIWSDialRateLimitSignal(accountStateCtx, account, dialErr.ResponseHeaders, dialErr.ResponseBody, canonicalModel)
				return nil, s.newOpenAIWSRateLimitFailoverError(account, dialErr.ResponseHeaders, dialErr.ResponseBody, acquireErr.Error())
			}
			if errors.Is(acquireErr, errOpenAIWSPreferredConnUnavailable) {
				return nil, NewOpenAIWSClientCloseError(
					coderws.StatusPolicyViolation,
					"upstream continuation connection is unavailable; please restart the conversation",
					acquireErr,
				)
			}
			if errors.Is(acquireErr, context.DeadlineExceeded) || errors.Is(acquireErr, errOpenAIWSConnQueueFull) {
				return nil, NewOpenAIWSClientCloseError(
					coderws.StatusTryAgainLater,
					"upstream websocket is busy, please retry later",
					acquireErr,
				)
			}
			return nil, acquireErr
		}
		connID := strings.TrimSpace(lease.ConnID())
		if handshakeTurnState := strings.TrimSpace(lease.HandshakeHeader(openAIWSTurnStateHeader)); handshakeTurnState != "" {
			turnState = handshakeTurnState
			if stateStore != nil && sessionHash != "" {
				stateStore.BindSessionTurnState(groupID, sessionHash, handshakeTurnState, s.openAIWSSessionStickyTTL())
			}
			updatedHeaders := cloneHeader(baseAcquireReq.Headers)
			if updatedHeaders == nil {
				updatedHeaders = make(http.Header)
			}
			updatedHeaders.Set(openAIWSTurnStateHeader, handshakeTurnState)
			baseAcquireReq.Headers = updatedHeaders
		}
		logOpenAIWSModeInfo(
			"ingress_ws_upstream_connected account_id=%d turn=%d conn_id=%s conn_reused=%v conn_idle_ms=%d conn_age_ms=%d upstream_pings=%d conn_pick_ms=%d queue_wait_ms=%d preferred_conn_id=%s force_new_conn=%v",
			account.ID,
			turn,
			truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
			lease.Reused(),
			lease.IdleBefore().Milliseconds(),
			lease.AgeBefore().Milliseconds(),
			lease.UpstreamPingCount(),
			lease.ConnPickDuration().Milliseconds(),
			lease.QueueWaitDuration().Milliseconds(),
			truncateOpenAIWSLogValue(preferred, openAIWSIDValueMaxLen),
			req.ForceNewConn,
		)
		return lease, nil
	}

	var rejectedFieldRetryState *openAIResponsesRejectedFieldRetryState
	var inlineWire []byte
	sendAndRelay := func(state *openAIWSIngressTurn, quarantine func(), preparePrevRecovery func() []byte, turn int, fallbackRequestID string, lease *openAIWSConnLease, payload []byte, payloadBytes int, originalModel string, imageBillingModel string, imageSizeTier string, imageInputSize string, requestedReasoningEffort *string, failoverHistory *openAIWSIngressFailoverHistory, cacheTurnForFailover bool) (*OpenAIForwardResult, error) {
		responseModelObserver := &upstreamResponseModelObserver{}
		if lease == nil {
			return nil, errors.New("upstream websocket lease is nil")
		}
		turnStart := time.Now()
		wroteDownstream := false
		attachment := hooks.attachment(turn)
		var pendingBareErrorPayload []byte
		defer func() {
			if len(pendingBareErrorPayload) > 0 {
				markOpenAIWSClientVisibleFailure(c, "error", pendingBareErrorPayload)
			}
		}()
		invalidEncryptedTracker := &openAIWSInvalidEncryptedTurnTracker{
			svc:         s,
			groupID:     groupID,
			sessionHash: sessionHash,
			apiKeyID:    apiKeyID,
			accountID:   account.ID,
			turn:        turn,
			logKey:      "ingress_ws_invalid_encrypted_lineage_mark",
			payload:     payload,
		}
		defer invalidEncryptedTracker.flush()
		upstreamPayload := payload
		if inlineWire != nil {
			upstreamPayload, inlineWire = inlineWire, nil
		}
		if account.UsesOpenAICodexProtocol() {
			// 与 HTTP 路径 applyCodexOAuthTransform 对齐：codex 后端只收列表形式的 input，
			// 字符串会被以 "Input must be a list" 拒绝。只改发往原生上游 WS 的副本，
			// 会话内保存的客户端载荷（跨轮前缀比对、http_bridge 路径）保持原样。
			listPayload, converted, inputErr := normalizeOpenAIWSCodexStringInput(upstreamPayload)
			if inputErr != nil {
				return nil, wrapOpenAIWSIngressTurnError("normalize_input", inputErr, false)
			}
			if converted {
				upstreamPayload = listPayload
			}
		}
		if cause := context.Cause(state.admission); cause != nil {
			return nil, cause
		}
		if clientSession.PeerErr() != nil {
			return nil, ErrOpenAIWSClientGone
		}
		finishPaid, err := BeginPaidFallbackWSSend(state.admission, account.ID, turn, originalModel, gjson.GetBytes(upstreamPayload, "model").String(), "ws_ctx_pool")
		if err != nil {
			return nil, err
		}
		if err := state.beginSend(clientSession); err != nil {
			finishPaid(0, err)
			return nil, err
		}
		// beginSend already fenced pre-send peer disconnect. Once writing to the
		// upstream socket begins, the frame may already be delivered before
		// coder/websocket clears its write-timeout watcher; canceling on peer FIN
		// here would tear down the upstream conn and bypass bounded post-send
		// settlement. Control cancellation (ctx) and openAIWSWriteTimeout still bound it.
		writeErr := lease.WriteJSONWithContextTimeout(ctx, json.RawMessage(upstreamPayload), s.openAIWSWriteTimeout())
		finishPaid(0, writeErr)
		if err := writeErr; err != nil {
			return nil, wrapOpenAIWSIngressTurnError(
				"write_upstream",
				fmt.Errorf("write upstream websocket request: %w", err),
				false,
			)
		}
		mappedPayloadModel := gjson.GetBytes(payload, "model").String()
		effort := ApplyThinkingEnabledFallback(extractOpenAIReasoningEffortFromBody(payload, mappedPayloadModel, originalModel), payload, mappedPayloadModel)
		firstOutputTimeout := s.openAIFirstOutputTimeout("")
		if effort != nil {
			firstOutputTimeout = s.openAIFirstOutputTimeout(*effort)
		}
		state.sent(time.Now(), firstOutputTimeout)
		accountStateCtx := withOpenAIWSBoundAccountState(state.admission)
		if debugEnabled {
			logOpenAIWSModeDebug(
				"ingress_ws_turn_request_sent account_id=%d turn=%d conn_id=%s payload_bytes=%d",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(lease.ConnID(), openAIWSIDValueMaxLen),
				payloadBytes,
			)
		}

		responseID := ""
		usage := OpenAIUsage{}
		imageCounter := newOpenAIImageOutputCounter()
		deliveredImageCounter := newOpenAIImageOutputCounter()
		var firstTokenMs *int
		reqStream := openAIWSPayloadBoolFromRaw(payload, "stream", true)
		turnPreviousResponseID := openAIWSPayloadStringFromRaw(payload, "previous_response_id")
		turnPreviousResponseIDKind := ClassifyOpenAIPreviousResponseIDKind(turnPreviousResponseID)
		turnPromptCacheKey := openAIWSPayloadStringFromRaw(payload, "prompt_cache_key")
		turnStoreDisabled := s.isOpenAIWSStoreDisabledInRequestRaw(payload, account)
		stagePreamble := ingressMode == OpenAIWSIngressModeCtxPool ||
			ingressMode == OpenAIWSIngressModeShared ||
			ingressMode == OpenAIWSIngressModeDedicated
		var pendingPreamble [][]byte
		pendingPreambleBytes := 0
		eventCount := 0
		tokenEventCount := 0
		terminalEventCount := 0
		replayCollector := &openAIWSToolCallReplayCollector{}
		failoverOutput := openAIWSReplayOutput{
			reserve:  failoverHistory.reserve,
			overflow: !cacheTurnForFailover,
		}
		firstEventType := ""
		lastEventType := ""
		needModelReplace := false
		clientDisconnected := false
		mappedModel := ""
		var mappedModelBytes []byte
		if originalModel != "" {
			mappedModel = strings.TrimSpace(gjson.GetBytes(payload, "model").String())
			if mappedModel == "" {
				mappedModel = normalizeOpenAIModelForUpstream(account, account.GetMappedModel(originalModel))
			}
			needModelReplace = mappedModel != "" && mappedModel != originalModel
			if needModelReplace {
				mappedModelBytes = []byte(mappedModel)
			}
		}
		// Preserve observed usage and confirmed image deliveries. An image parsed
		// from upstream before a failed downstream write is not a delivery.
		buildPartialResult := func(terminalEvent string) *OpenAIForwardResult {
			imageCount := deliveredImageCounter.Count()
			if imageCount == 0 && !openAIUsageHasTokens(&usage) {
				return nil
			}
			reqID := strings.TrimSpace(responseID)
			if reqID == "" {
				reqID = strings.TrimSpace(fallbackRequestID)
			}
			if reqID == "" {
				reqID = "ws-img-" + uuid.NewString()
			}
			return &OpenAIForwardResult{
				RequestID:                     reqID,
				Usage:                         usage,
				Model:                         originalModel,
				UpstreamModel:                 mappedModel,
				UpstreamResponseModel:         responseModelObserver.Model(),
				UpstreamResponseModelConflict: responseModelObserver.Conflict(),
				UpstreamResponseServiceTier:   responseModelObserver.ServiceTier(),
				ServiceTier:                   resolvedOpenAIUpstreamServiceTierFromObserver(responseModelObserver, extractOpenAIServiceTierFromBody(payload)),
				ReasoningEffort:               ApplyThinkingEnabledFallback(extractOpenAIReasoningEffortFromBody(payload, mappedModel, originalModel), payload, mappedModel),
				RequestedReasoningEffort:      requestedReasoningEffort,
				Stream:                        reqStream,
				OpenAIWSMode:                  true,
				ClientDisconnect:              clientDisconnected,
				UpstreamTerminalEvent:         terminalEvent,
				ResponseHeaders:               lease.HandshakeHeaders(),
				Duration:                      time.Since(turnStart),
				FirstTokenMs:                  firstTokenMs,
				ImageCount:                    imageCount,
				ImageSize:                     imageSizeTier,
				ImageInputSize:                imageInputSize,
				ImageOutputSizes:              deliveredImageCounter.Sizes(),
				BillingModel:                  imageBillingModel,
			}
		}
		markDisconnected := func(at time.Time) {
			if clientDisconnected || at.IsZero() {
				return
			}
			clientDisconnected = true
			state.peerAt = at
			state.phase = openAIWSIngressSettling
			quarantine()
		}
		for {
			if cause := context.Cause(ctx); cause != nil {
				return buildPartialResult(""), cause
			}
			markDisconnected(clientSession.peerClosedAt())
			deadline, timeoutErr := state.deadline(s.openAIWSReadTimeout())
			if !time.Now().Before(deadline) {
				return buildPartialResult(""), errors.Join(timeoutErr, context.DeadlineExceeded)
			}
			readParent := ctx
			if !clientDisconnected {
				readParent = state.admission
			}
			readCtx, cancelRead := context.WithDeadline(readParent, deadline)
			upstreamMessage, readErr := lease.WaitFrame(readCtx)
			cancelRead()
			observedAt := time.Now()
			if readErr != nil {
				if cause := context.Cause(ctx); cause != nil {
					return buildPartialResult(""), cause
				}
				if !clientDisconnected && (clientSession.PeerErr() != nil || errors.Is(readErr, ErrOpenAIWSClientGone)) {
					continue // the resident reader kept the upstream socket and queue alive
				}
				if errors.Is(readErr, context.DeadlineExceeded) && !observedAt.Before(deadline) {
					return buildPartialResult(""), errors.Join(timeoutErr, context.DeadlineExceeded)
				}
				if clientDisconnected {
					return buildPartialResult(""), ErrOpenAIWSClientGone
				}
				// Preserve the existing fresh-transport retry for a first read
				// failure. An observed acknowledgement, staged metadata, or
				// output must not reopen that gate.
				observedTurn := wroteDownstream || state.acknowledged || !state.bareUntil.IsZero() || len(pendingPreamble) > 0
				return buildPartialResult(""), wrapOpenAIWSIngressTurnError("read_upstream", fmt.Errorf("read upstream websocket event: %w", readErr), observedTurn)
			}
			if normalized, changed := normalizeCompletedImageGenerationStatus(upstreamMessage); changed {
				upstreamMessage = normalized
			}

			eventType, eventResponseID, _ := parseOpenAIWSEventEnvelope(upstreamMessage)
			cprFailureID := ""
			if eventType == "error" {
				cprFailureID = openAIWSCPRUnavailableRequestID(account, upstreamMessage)
				if cprFailureID == "" && state.bareUntil.IsZero() {
					state.bareUntil = observedAt.Add(getOpenAIWSIngressBareErrorSettleTimeout())
					var stopAccountState context.CancelFunc
					accountStateCtx, stopAccountState = context.WithDeadline(accountStateCtx, state.bareUntil)
					defer stopAccountState() // only the first bare frame establishes this deadline
				}
			}
			markDisconnected(clientSession.peerClosedAt())
			responseModelObserver.ObserveOpenAI(upstreamMessage, eventType)
			if responseID == "" && eventResponseID != "" {
				responseID = eventResponseID
			}
			if eventType != "" {
				eventCount++
				if firstEventType == "" {
					firstEventType = eventType
				}
				lastEventType = eventType
			}
			usageBefore := usage
			if openAIWSMessageShouldParseUsage(eventType, upstreamMessage) {
				parseOpenAIWSResponseUsageFromCompletedEvent(upstreamMessage, &usage)
			}
			switch eventType {
			case "error", "response.failed":
				if !markOpenAICyberPolicyEvent(c, upstreamMessage, http.StatusOK, &usage) {
					MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, upstreamMessage, "")
				}
			case "response.incomplete":
				MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, upstreamMessage, "")
			default:
				if IsOpenAIRefusalStreamEvent(eventType, upstreamMessage) {
					MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, upstreamMessage, "")
				}
			}
			previousImageCount := imageCounter.Count()
			imageCounter.AddSSEData(upstreamMessage)
			isTokenEvent := isOpenAIWSTokenEvent(eventType)
			isTerminalEvent := cprFailureID != "" || isOpenAIWSTerminalEvent(eventType)
			state.advance(observedAt, openAIWSIngressAcknowledgesTurn(eventType),
				openAIWSIngressProducesOutput(eventType) || (usage != usageBefore && openAIUsageHasTokens(&usage)) || imageCounter.Count() > previousImageCount)
			canReplayWithoutOutput := ctx.Err() == nil && !clientDisconnected && cprFailureID == "" &&
				!wroteDownstream && len(pendingBareErrorPayload) == 0 && !openAIUsageHasTokens(&usage) && imageCounter.Count() == 0
			if attachment != nil && (eventType == "error" || eventType == "response.failed") && openAIAttachmentDownloadFailure(http.StatusOK, upstreamMessage) {
				safe := canReplayWithoutOutput && state.preflight.Err() == nil && clientSession.PeerErr() == nil && tokenEventCount == 0 && !isOpenAIPaidFallbackResetRetryBlocked(state.admission, account)
				candidate := payload
				var recovered []byte
				if safe && turnPreviousResponseID != "" {
					// A fresh socket cannot inherit a connection-bound parent.
					recovered = preparePrevRecovery()
					if recovered != nil {
						candidate = recovered
					} else {
						safe = false
					}
				}
				if safe && !openAIWSIngressToolContextComplete(candidate) {
					safe = false
				}
				if inline := attachment.rejectConfirmed(state.preflight, candidate, upstreamMessage, safe); inline != nil && int64(len(inline)) <= ResolveOpenAIWSClientReadLimitBytes(s.cfg) {
					return nil, &openAIInlineRetry{body: inline, recoveredParent: recovered}
				}
			}
			parentNotFound := false
			switch eventType {
			case "error":
				s.handleOpenAIWSErrorEventTransientFailure(accountStateCtx, account, mappedModel, lease.HandshakeHeaders(), upstreamMessage)
				errCodeRaw, errTypeRaw, errMsgRaw := parseOpenAIWSErrorEventFields(upstreamMessage)
				// A gateway reporting ambiguous availability is not proof that
				// the turn was rejected before execution, even if other fields
				// resemble a retryable rate-limit or capacity error.
				canReplayWithoutOutput = canReplayWithoutOutput && openAIWSIngressErrorCodeAllowsReplay(errCodeRaw)
				cyberHit, _, _ := detectOpenAICyberPolicy(upstreamMessage)
				statusCode := openAIWSRejectedFieldRetryHTTPStatus(upstreamMessage)
				if canReplayWithoutOutput && state.preflight.Err() == nil && statusCode == http.StatusBadRequest && rejectedFieldRetryState != nil {
					retryBody, retryReason, changed, retryErr := normalizeOpenAIResponsesRejectedFieldRetryBody(
						statusCode,
						payload,
						upstreamMessage,
					)
					if retryErr != nil {
						return nil, fmt.Errorf("normalize websocket rejected field retry: %w", retryErr)
					}
					if changed && rejectedFieldRetryState.Allow(retryBody) {
						logOpenAIWSModeInfo(
							"ingress_ws_rejected_field_retry account_id=%d turn=%d conn_id=%s reason=%s",
							account.ID,
							turn,
							truncateOpenAIWSLogValue(lease.ConnID(), openAIWSIDValueMaxLen),
							truncateOpenAIWSLogValue(retryReason, openAIWSLogValueMaxLen),
						)
						return nil, &openAIWSRejectedFieldRetryError{
							body:   append([]byte(nil), retryBody...),
							reason: retryReason,
						}
					}
				}
				if !cyberHit {
					s.persistOpenAIWSRateLimitSignal(accountStateCtx, account, lease.HandshakeHeaders(), upstreamMessage, errCodeRaw, errTypeRaw, errMsgRaw, mappedModel)
				}
				fallbackReason, _ := classifyOpenAIWSErrorEventFromRaw(errCodeRaw, errTypeRaw, errMsgRaw)
				if fallbackReason == openAIWSFallbackReasonInvalidEncryptedContent {
					invalidEncryptedTracker.record(errMsgRaw)
				}
				errCode, errType, errMessage := summarizeOpenAIWSErrorEventFieldsFromRaw(errCodeRaw, errTypeRaw, errMsgRaw)
				capacityShed := account.Platform == PlatformOpenAI && openAIWSIngressErrorCodeAllowsReplay(errCodeRaw) &&
					isOpenAIWSRequestScopedCapacityShed(errCodeRaw, errTypeRaw, errMsgRaw)
				if capacityShed {
					s.recordOpenAIStreamUpstreamError(c, account, false, "", "ws_error_event", upstreamMessage, errMessage)
				}
				var recoveryBody []byte
				if fallbackReason == openAIWSIngressStagePreviousResponseNotFound && canReplayWithoutOutput {
					recoveryBody = preparePrevRecovery()
				}
				if len(recoveryBody) != 0 {
					// 可恢复场景使用非 error 关键字日志，避免被 LegacyPrintf 误判为 ERROR 级别。
					logOpenAIWSModeInfo(
						"ingress_ws_prev_response_recoverable account_id=%d turn=%d conn_id=%s idx=%d reason=%s code=%s type=%s message=%s previous_response_id=%s previous_response_id_kind=%s response_id=%s store_disabled=%v has_prompt_cache_key=%v",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(lease.ConnID(), openAIWSIDValueMaxLen),
						eventCount,
						truncateOpenAIWSLogValue(fallbackReason, openAIWSLogValueMaxLen),
						errCode,
						errType,
						errMessage,
						truncateOpenAIWSLogValue(turnPreviousResponseID, openAIWSIDValueMaxLen),
						normalizeOpenAIWSLogValue(turnPreviousResponseIDKind),
						truncateOpenAIWSLogValue(responseID, openAIWSIDValueMaxLen),
						turnStoreDisabled,
						turnPromptCacheKey != "",
					)
				} else {
					logOpenAIWSModeInfo(
						"ingress_ws_error_event account_id=%d turn=%d conn_id=%s idx=%d first_event=%s wrote_downstream=%v fallback_reason=%s err_code=%s err_type=%s err_message=%s previous_response_id=%s previous_response_id_kind=%s response_id=%s store_disabled=%v has_prompt_cache_key=%v",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(lease.ConnID(), openAIWSIDValueMaxLen),
						eventCount,
						truncateOpenAIWSLogValue(firstEventType, openAIWSLogValueMaxLen),
						wroteDownstream,
						truncateOpenAIWSLogValue(fallbackReason, openAIWSLogValueMaxLen),
						errCode,
						errType,
						errMessage,
						truncateOpenAIWSLogValue(turnPreviousResponseID, openAIWSIDValueMaxLen),
						normalizeOpenAIWSLogValue(turnPreviousResponseIDKind),
						truncateOpenAIWSLogValue(responseID, openAIWSIDValueMaxLen),
						turnStoreDisabled,
						turnPromptCacheKey != "",
					)
				}
				if len(recoveryBody) != 0 {
					return nil, &openAIWSPreviousResponseRecovery{body: recoveryBody}
				}
				parentNotFound = fallbackReason == openAIWSIngressStagePreviousResponseNotFound && !cyberHit
				// A parent lookup rejection is the end of this turn even when
				// the provider keeps the connection open after a bare error.
				isTerminalEvent = isTerminalEvent || parentNotFound
				if parentNotFound {
					pendingPreamble = nil
				}
				if capacityShed && canReplayWithoutOutput {
					failover := &UpstreamFailoverError{
						StatusCode:             http.StatusServiceUnavailable,
						ResponseBody:           bytes.Clone(upstreamMessage),
						ResponseHeaders:        cloneHeader(lease.HandshakeHeaders()),
						RetryableOnSameAccount: true,
						RequestScopedTransient: true,
					}
					if turn == 1 && (!firstClientCanFailoverInPlace || !openAIWSIngressTurnCanFailoverInPlace(turn, turnPreviousResponseID, payload)) {
						return nil, newOpenAIWSCurrentTurnFailoverError(failover, nil)
					}
					return nil, failover
				}
				if !cyberHit && canReplayWithoutOutput && openAIWSIngressErrorCodeAllowsReplay(errCodeRaw) && isOpenAIWSRateLimitError(errCodeRaw, errTypeRaw, errMsgRaw) {
					semanticHeaders := openAIWSSemantic429HeadersWithBody(account, mappedModel, lease.HandshakeHeaders(), upstreamMessage)
					failoverErr := s.newOpenAIWSRateLimitFailoverError(account, semanticHeaders, upstreamMessage, errMsgRaw)
					if turn == 1 && (!firstClientCanFailoverInPlace || !openAIWSIngressTurnCanFailoverInPlace(turn, turnPreviousResponseID, payload)) {
						return nil, newOpenAIWSCurrentTurnFailoverError(failoverErr, nil)
					}
					return nil, failoverErr
				}
				if errCodeRaw == "upstream_unavailable" {
					// The submitted turn must not be replayed, even if the client goes
					// away while we are delivering this error.
					wroteDownstream = true
				}
			case "response.failed":
				cyberHit, _, _ := detectOpenAICyberPolicy(upstreamMessage)
				errCodeRaw, errTypeRaw, errMsgRaw := parseOpenAIWSFailureEventFields(eventType, upstreamMessage)
				if !cyberHit && canReplayWithoutOutput && openAIWSIngressErrorCodeAllowsReplay(errCodeRaw) && isOpenAIWSRateLimitError(errCodeRaw, errTypeRaw, errMsgRaw) {
					s.persistOpenAIWSRateLimitSignal(accountStateCtx, account, lease.HandshakeHeaders(), upstreamMessage, errCodeRaw, errTypeRaw, errMsgRaw, mappedModel)
					semanticHeaders := openAIWSSemantic429HeadersWithBody(account, mappedModel, lease.HandshakeHeaders(), upstreamMessage)
					failoverErr := s.newOpenAIWSRateLimitFailoverError(account, semanticHeaders, upstreamMessage, errMsgRaw)
					if turn == 1 && (!firstClientCanFailoverInPlace || !openAIWSIngressTurnCanFailoverInPlace(turn, turnPreviousResponseID, payload)) {
						return nil, newOpenAIWSCurrentTurnFailoverError(failoverErr, nil)
					}
					return nil, failoverErr
				}
				if !invalidEncryptedTracker.markedTargeted {
					failedCode, failedType, failedMsg := parseOpenAIWSResponseFailedErrorFields(upstreamMessage)
					if reason, _ := classifyOpenAIWSErrorEventFromRaw(failedCode, failedType, failedMsg); reason == openAIWSFallbackReasonInvalidEncryptedContent {
						invalidEncryptedTracker.record(failedMsg)
					}
				}
			}
			if eventType == "error" && !isTerminalEvent {
				state.phase = openAIWSIngressSettling
				pendingBareErrorPayload = bytes.Clone(upstreamMessage)
			}
			if isTokenEvent {
				tokenEventCount++
			}
			if isTerminalEvent {
				terminalEventCount++
			}
			if firstTokenMs == nil && isTokenEvent {
				ms := int(time.Since(turnStart).Milliseconds())
				firstTokenMs = &ms
			}

			if !clientDisconnected && (ctx.Err() == nil || isTerminalEvent) {
				// Recovery above returns before flushing this attempt's metadata.
				// Stage only a leading run of known metadata, never response events.
				if stagePreamble && !wroteDownstream && isOpenAIWSIngressPreambleMetadata(eventType) &&
					len(pendingPreamble) < openAIWSPreambleMaxFrames && len(upstreamMessage) <= openAIWSPreambleMaxBytes-pendingPreambleBytes &&
					!openAIUsageHasTokens(&usage) && imageCounter.Count() == 0 && gjson.ValidBytes(upstreamMessage) {
					pendingPreamble = append(pendingPreamble, bytes.Clone(upstreamMessage))
					pendingPreambleBytes += len(upstreamMessage)
					continue
				}
				commitsOutput := parentNotFound || cprFailureID != "" || openAIWSIngressEventStartsUnsafeOutput(eventType, upstreamMessage) ||
					(stagePreamble && eventType == "") || openAIUsageHasTokens(&usage) || imageCounter.Count() > 0
				stagePreamble = false

				if needModelReplace && len(mappedModelBytes) > 0 && openAIWSEventMayContainModel(eventType) && bytes.Contains(upstreamMessage, mappedModelBytes) {
					upstreamMessage = replaceOpenAIWSMessageModel(upstreamMessage, mappedModel, originalModel)
				}
				if openAIWSEventMayContainToolCalls(eventType) && openAIWSMessageLikelyContainsToolCalls(upstreamMessage) {
					if corrected, changed := s.toolCorrector.CorrectToolCallsInSSEBytes(upstreamMessage); changed {
						upstreamMessage = corrected
					}
				}
				replayCollector.AddEvent(eventType, upstreamMessage)
				if !failoverOutput.overflow {
					forEachOpenAIWSReplayOutputItem(eventType, upstreamMessage, func(item gjson.Result) bool {
						failoverOutput.addItem(item)
						return !failoverOutput.overflow
					})
				}
				// 客户端写出副本改写容量降载码：Codex 对 error/response.failed 中的
				// server_is_overloaded / slow_down 判致命并终止会话，改写后走客户端
				// 内置退避重试。HTTP/SSE（openai_gateway_response_handling.go）与
				// http_bridge（openai_ws_http_bridge.go）两条路径早已这么做，
				// ctx_pool 的 ingress 直写路径是唯一漏掉的一条 —— 同一个上游降载
				// 事件在这里会让会话就地终止，切到 http_bridge 却能正常退避重试。
				//
				// 必须写进独立变量而不是原地改 upstreamMessage：下面的
				// markOpenAIWSClientVisibleFailure 与 handleOpenAIWSTerminalTransientFailure
				// 仍要按未改写的原始 payload 判定账号状态，这正是
				// sanitizeOpenAICapacityShedErrorCodeForClient 注释里写明的前提。
				clientMessage := upstreamMessage
				if eventType == "error" || eventType == "response.failed" {
					if rewritten, changed := sanitizeOpenAICapacityShedErrorCodeForClient(clientMessage); changed {
						clientMessage = rewritten
					}
					if stripped, ok := stripOpenAISafetyReviewDetailsForClient(clientMessage); ok {
						clientMessage = stripped
					}
				}
				messages := [][]byte{clientMessage}
				if len(pendingPreamble) > 0 {
					messages = append(pendingPreamble, clientMessage)
					pendingPreamble = nil
				}
				for i, message := range messages {
					attachment.committed() // even a non-semantic keepalive closes this replay gate
					writeDeadline := earlierOpenAIWSDeadline(time.Now().Add(s.openAIWSWriteTimeout()), state.bareUntil)
					var writeCtx context.Context
					var cancelWrite context.CancelFunc
					if isTerminalEvent && ctx.Err() != nil && clientSession.PeerErr() == nil {
						// Preserve the already observed final frame if immediately writable.
						// Control exit still owns settlement and never opens a drain window.
						writeDeadline = earlierOpenAIWSDeadline(writeDeadline, time.Now().Add(openAIWSClientCloseGrace))
						writeCtx, cancelWrite = newOpenAIWSDownstreamWriteContext(context.WithoutCancel(ctx), hooks, time.Until(writeDeadline))
					} else {
						writeCtx, cancelWrite = clientSession.writeContext(ctx, writeDeadline)
					}
					err := context.Cause(writeCtx)
					if err == nil {
						err = writeClientEvent(writeCtx, message)
					}
					cancelWrite()
					if err != nil {
						at := clientSession.peerClosedAt()
						// A coder/websocket write timeout also closes our socket and
						// wakes the reader. It must not turn an online bare error
						// deadline into a fresh client-disconnect drain.
						if ctx.Err() == nil && !isTerminalEvent && !state.bareUntil.IsZero() && !time.Now().Before(state.bareUntil) &&
							(at.IsZero() || !at.Before(state.bareUntil) || errors.Is(clientSession.PeerErr(), net.ErrClosed)) {
							return buildPartialResult(""), errors.Join(ErrOpenAIWSBareErrorSettleExpired, context.DeadlineExceeded)
						}
						if at.IsZero() && ctx.Err() == nil {
							at = time.Now()
						}
						markDisconnected(at)
						closeStatus, closeReason := summarizeOpenAIWSReadCloseError(err)
						logOpenAIWSModeInfo(
							"ingress_ws_client_disconnected_drain account_id=%d turn=%d conn_id=%s close_status=%s close_reason=%s",
							account.ID,
							turn,
							truncateOpenAIWSLogValue(lease.ConnID(), openAIWSIDValueMaxLen),
							closeStatus,
							truncateOpenAIWSLogValue(closeReason, openAIWSHeaderValueMaxLen),
						)
						break
					}
					if i < len(messages)-1 {
						wroteDownstream = true // Visible account metadata closes the replay gate.
					} else {
						// R5-H1: record delivered image outputs ONLY after downstream write succeeded.
						deliveredImageCounter.AddSSEData(message)
						if commitsOutput {
							wroteDownstream = true
							markOpenAIWSClientVisibleFailure(c, eventType, upstreamMessage)
							if eventType == "response.failed" {
								pendingBareErrorPayload = nil
							}
						} else if eventType == "error" {
							wroteDownstream = true
							pendingBareErrorPayload = bytes.Clone(upstreamMessage)
						}
					}
				}
			}
			if isTerminalEvent {
				// Authoritative success settles any earlier bare error; response.failed
				// and CPR unavailable already marked failure on downstream write above.
				// Non-success terminals such as response.incomplete/cancelled keep the
				// deferred bare-error failure mark intact.
				if eventType == "response.completed" || eventType == "response.done" || cprFailureID != "" {
					pendingBareErrorPayload = nil
				}
				terminalEvent := eventType
				var terminalErr error
				if parentNotFound {
					return buildPartialResult("error"), wrapOpenAIWSIngressTurnError(openAIWSIngressStagePreviousResponseNotFound,
						errors.New("upstream could not resolve previous_response_id"), true)
				}
				if cprFailureID != "" {
					if !openAIUsageHasTokens(&usage) && deliveredImageCounter.Count() == 0 {
						return nil, ErrOpenAIWSCPRUnavailable
					}
					terminalErr = ErrOpenAIWSCPRUnavailable
				} else {
					terminalEvent = s.handleOpenAIWSTerminalTransientFailure(accountStateCtx, account, mappedModel, lease.HandshakeHeaders(), upstreamMessage)
				}
				firstTokenMsValue := -1
				if firstTokenMs != nil {
					firstTokenMsValue = *firstTokenMs
				}
				if debugEnabled {
					logOpenAIWSModeDebug(
						"ingress_ws_turn_completed account_id=%d turn=%d conn_id=%s response_id=%s duration_ms=%d events=%d token_events=%d terminal_events=%d first_event=%s last_event=%s first_token_ms=%d client_disconnected=%v",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(lease.ConnID(), openAIWSIDValueMaxLen),
						truncateOpenAIWSLogValue(responseID, openAIWSIDValueMaxLen),
						time.Since(turnStart).Milliseconds(),
						eventCount,
						tokenEventCount,
						terminalEventCount,
						truncateOpenAIWSLogValue(firstEventType, openAIWSLogValueMaxLen),
						truncateOpenAIWSLogValue(lastEventType, openAIWSLogValueMaxLen),
						firstTokenMsValue,
						clientDisconnected,
					)
				}
				// R5-H1 / R7-H1 / R8-L1: terminal settlement MUST bill only images confirmed
				// written to the downstream client (deliveredImageCounter), assign cprFailureID
				// or the per-logical-turn UUID fallbackRequestID to billing RequestID when
				// upstream omitted responseID, and keep ResponseID strictly equal to the real
				// upstream responseID (never mixing gateway-generated IDs into ResponseID).
				imageCount := deliveredImageCounter.Count()
				upstreamResponseID := strings.TrimSpace(responseID)
				billingRequestID := upstreamResponseID
				if billingRequestID == "" && cprFailureID != "" {
					billingRequestID = strings.TrimSpace(cprFailureID)
				}
				if billingRequestID == "" {
					billingRequestID = strings.TrimSpace(fallbackRequestID)
				}
				if billingRequestID == "" {
					billingRequestID = "ws-img-" + uuid.NewString()
				}
				result := &OpenAIForwardResult{
					RequestID:                     billingRequestID,
					ResponseID:                    upstreamResponseID,
					Usage:                         usage,
					Model:                         originalModel,
					UpstreamModel:                 mappedModel,
					UpstreamResponseModel:         responseModelObserver.Model(),
					UpstreamResponseModelConflict: responseModelObserver.Conflict(),
					UpstreamResponseServiceTier:   responseModelObserver.ServiceTier(),
					ServiceTier:                   resolvedOpenAIUpstreamServiceTierFromObserver(responseModelObserver, extractOpenAIServiceTierFromBody(payload)),
					ReasoningEffort:               ApplyThinkingEnabledFallback(extractOpenAIReasoningEffortFromBody(payload, mappedModel, originalModel), payload, mappedModel),
					RequestedReasoningEffort:      requestedReasoningEffort,
					Stream:                        reqStream,
					OpenAIWSMode:                  true,
					ClientDisconnect:              clientDisconnected,
					UpstreamTerminalEvent:         terminalEvent,
					ResponseHeaders:               lease.HandshakeHeaders(),
					Duration:                      time.Since(turnStart),
					FirstTokenMs:                  firstTokenMs,
				}
				if isTerminalEvent {
					replayInput := replayCollector.Items()
					if account.IsOpenAIOAuthLike() && lease.initializedWithoutWebSearch() {
						// Keep complete output while search activation can require a new socket.
						replayInput = replayCollector.AllItems()
					}
					result.wsReplayOutputsComplete = !replayCollector.overflow &&
						(eventType == "response.completed" || eventType == "response.done") &&
						len(replayCollector.all.items) == len(replayInput)
					if len(replayInput) > 0 {
						result.wsReplayInput = replayInput
						result.wsReplayInputExists = true
					}
				}
				if failoverOutput.overflow {
					result.wsAccountFailoverReplayOverflow = true
				} else if len(failoverOutput.items) > 0 {
					restored := make([]json.RawMessage, len(failoverOutput.items))
					for i, item := range failoverOutput.items {
						restored[i] = json.RawMessage(restoreCodexToolNamesFromContext(c, item))
					}
					result.wsAccountFailoverReplayInput = restored
				}
				if imageCount > 0 {
					result.ImageCount = imageCount
					result.ImageSize = imageSizeTier
					result.ImageInputSize = imageInputSize
					result.ImageOutputSizes = deliveredImageCounter.Sizes()
					result.BillingModel = imageBillingModel
				}
				return result, terminalErr
			}
		}
	}

	currentPayload := firstPayload.payloadRaw
	// Admission hooks must see client model candidates before upstream mapping.
	currentClientPayload := firstPayload.rawForHash
	currentOriginalModel := firstPayload.originalModel
	currentImageBillingModel := firstPayload.imageBillingModel
	currentImageSizeTier := firstPayload.imageSizeTier
	currentImageInputSize := firstPayload.imageInputSize
	currentPayloadBytes := firstPayload.payloadBytes
	currentRequestedReasoningEffort := firstPayload.requestedReasoningEffort
	isStrictAffinityTurn := func(payload []byte) bool {
		if !storeDisabled {
			return false
		}
		return strings.TrimSpace(openAIWSPayloadStringFromRaw(payload, "previous_response_id")) != ""
	}
	var sessionLease *openAIWSConnLease
	sessionConnID := ""
	pinnedSessionConnID := ""
	unpinSessionConn := func(connID string) {
		connID = strings.TrimSpace(connID)
		if connID == "" || pinnedSessionConnID != connID {
			return
		}
		pool.UnpinConn(account.ID, connID)
		pinnedSessionConnID = ""
	}
	pinSessionConn := func(connID string) {
		if !storeDisabled {
			return
		}
		connID = strings.TrimSpace(connID)
		if connID == "" || pinnedSessionConnID == connID {
			return
		}
		if pinnedSessionConnID != "" {
			pool.UnpinConn(account.ID, pinnedSessionConnID)
			pinnedSessionConnID = ""
		}
		if pool.PinConn(account.ID, connID) {
			pinnedSessionConnID = connID
		}
	}
	lastTurnClean := false
	releaseSessionLease := func() {
		if sessionLease == nil {
			return
		}
		unpinSessionConn(sessionConnID)
		sessionLease.Release()
		if debugEnabled {
			logOpenAIWSModeDebug(
				"ingress_ws_upstream_released account_id=%d conn_id=%s",
				account.ID,
				truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
			)
		}
	}

	turn := 1
	ingressFailoverHistory := newOpenAIWSIngressFailoverHistory()
	if hooks != nil && hooks.ingressFailoverHistory != nil {
		ingressFailoverHistory = hooks.ingressFailoverHistory
	}
	defer ingressFailoverHistory.close()
	ingressFailoverHistoryLost := false
	var ingressAccountFailoverInput []json.RawMessage
	ingressAccountFailoverInputExists := false
	ingressAccountFailoverInputComplete := false
	ingressChainDeclaredInstructions := false
	ingressChainDeclaredTools := false
	var turnAccountFailoverInput []json.RawMessage
	turnAccountFailoverInputExists := false
	turnAccountFailoverInputComplete := false
	turnNeedsHistoryChain := false
	currentAccountFailoverBaseline := firstClientReplayBaseline
	currentAccountFailoverTurnPrepared := 0
	openAIWSPayloadDeclaresInstructions := func(payload []byte) bool {
		v := gjson.GetBytes(payload, "instructions")
		return v.Exists() && v.Type != gjson.Null && strings.TrimSpace(v.String()) != ""
	}
	openAIWSPayloadDeclaresTools := func(payload []byte) bool {
		v := gjson.GetBytes(payload, "tools")
		return v.Exists() && v.IsArray() && len(v.Array()) > 0
	}
	buildCurrentTurnFailoverRetryPayload := func() []byte {
		if turn <= 1 || ingressFailoverHistoryLost || !turnAccountFailoverInputComplete || !turnAccountFailoverInputExists {
			return nil
		}
		if turnNeedsHistoryChain {
			if ingressChainDeclaredInstructions {
				instr := gjson.GetBytes(currentAccountFailoverBaseline, "instructions")
				if !instr.Exists() || instr.Type == gjson.Null {
					return nil
				}
			}
			if ingressChainDeclaredTools {
				tools := gjson.GetBytes(currentAccountFailoverBaseline, "tools")
				if !tools.Exists() || tools.Type == gjson.Null {
					return nil
				}
			}
		}
		candidateItems := turnAccountFailoverInput
		if invalidDigests := s.invalidEncryptedContentDigestsForAccount(groupID, sessionHash, apiKeyID, account.ID); len(invalidDigests) > 0 {
			candidateItems, _ = stripOpenAIInvalidEncryptedContentFromReplayItems(candidateItems, invalidDigests)
		}
		sanitizedItems, safe := sanitizeOpenAIWSCrossAccountReplayItems(candidateItems)
		if !safe {
			return nil
		}
		retryPayload, retrySafe, retryErr := buildOpenAIWSCurrentTurnRetryPayload(
			currentAccountFailoverBaseline,
			sanitizedItems,
			true,
			currentOriginalModel,
		)
		if retryErr != nil || !retrySafe || len(retryPayload) == 0 {
			return nil
		}
		if maxBytes := ResolveOpenAIWSClientReadLimitBytes(s.cfg); maxBytes > 0 && int64(len(retryPayload)) > maxBytes {
			return nil
		}
		return retryPayload
	}
	defer func() {
		var failoverErr *UpstreamFailoverError
		var currentTurnErr *openAIWSCurrentTurnFailoverError
		if turn > 1 && errors.As(returnErr, &failoverErr) && !errors.As(returnErr, &currentTurnErr) {
			// Rebuild the current turn from the clean client baseline plus bounded
			// accumulated history for seamless cross-account failover. If history
			// is incomplete, overflowed, or unsafe (e.g. encrypted compaction,
			// item_reference, or uncovered tool output), nil retryPayload degrades
			// gracefully to a 1013 client reconnect.
			returnErr = newOpenAIWSCurrentTurnFailoverError(returnErr, buildCurrentTurnFailoverRetryPayload())
		}
	}()
	rejectedFieldRetryState = newOpenAIResponsesRejectedFieldRetryState(currentPayload)
	turnRetry := 0
	sameAccountRetryCount := 0
	turnPrevRecoveryTried := false
	lastTurnFinishedAt := time.Time{}
	lastTurnResponseID := ""
	lastTurnWindowID := ""
	lastTurnPayload := []byte(nil)
	var lastTurnStrictState *openAIWSIngressPreviousTurnStrictState
	lastTurnReplayInput := []json.RawMessage(nil)
	lastTurnReplayInputExists := false
	lastTurnReplayInputComplete := false
	currentTurnReplayInput := []json.RawMessage(nil)
	currentTurnReplayInputExists := false
	currentTurnReplayInputComplete := false
	skipBeforeTurn := false
	forceNewConnNextAcquire := false
	// A strict recovery changes transport only for a failed turn. Keep its
	// outcome visible so operators can distinguish a transparent replacement
	// from a client-visible retry after recovery itself fails.
	strictRecoveryPending := false
	strictRecoverySourceConnID := ""
	hasCurrentOrReplayFunctionCallOutput := func(payload []byte) bool {
		if openAIWSRawPayloadHasToolCallOutput(payload) {
			return true
		}
		return currentTurnReplayInputExists && openAIWSRawItemsHasFunctionCallOutput(currentTurnReplayInput)
	}
	quarantineSessionLease := func() {
		if sessionLease != nil && sessionLease.Quarantine() && stateStore != nil {
			stateStore.DeleteConnBindings(sessionConnID)
		}
	}
	resetSessionLease := func(markBroken bool) {
		if sessionLease == nil {
			return
		}
		if markBroken {
			quarantineSessionLease()
			sessionLease.AbortAndJoin()
		}
		releaseSessionLease()
		sessionLease = nil
		sessionConnID = ""
		preferredConnID = ""
	}
	var activeTurn *openAIWSIngressTurn
	finishTurn := func(result *OpenAIForwardResult, turnErr error, discardLease bool) {
		if activeTurn == nil || activeTurn.phase == openAIWSIngressFinalized {
			return
		}
		activeTurn.phase = openAIWSIngressSettling
		if discardLease {
			resetSessionLease(true)
		}
		activeTurn.stop()
		activeTurn.phase = openAIWSIngressFinalized
		if hooks.AfterTurn != nil {
			hooks.AfterTurn(turn, result, turnErr)
		}
	}
	defer func() {
		if activeTurn != nil && activeTurn.phase != openAIWSIngressFinalized {
			if cause := context.Cause(ctx); cause != nil {
				returnErr = cause
			} else if clientSession.PeerErr() != nil && !errors.Is(returnErr, ErrOpenAIWSClientGoneDrainExpired) {
				returnErr = ErrOpenAIWSClientGone
			}
			finishTurn(nil, returnErr, true)
		}
		resetSessionLease(!lastTurnClean || ctx.Err() != nil)
	}()
	retryIngressTurn := func(relayErr error, turn int, connID string) bool {
		if !isOpenAIWSIngressTurnRetryable(relayErr) || turnRetry >= 1 {
			return false
		}
		if isStrictAffinityTurn(currentPayload) {
			if !isOpenAIWSIngressKeepalivePingTimeout(relayErr) {
				logOpenAIWSModeInfo(
					"ingress_ws_turn_retry_skip account_id=%d turn=%d conn_id=%s reason=strict_affinity_non_keepalive_transport",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
				)
				return false
			}
			// A connection-bound previous_response_id cannot be sent on a fresh
			// upstream WebSocket.  Do not expose a transient transport failure to
			// the client when this turn has not produced any downstream event:
			// rebuild it as one full-context create on a brand-new connection.
			//
			// Function-call outputs are safe only when the replay buffer contains
			// their matching function-call context.  Otherwise preserving the
			// strict binding is the only way to avoid creating a request the
			// upstream cannot validate.
			hasFunctionCallOutput := hasCurrentOrReplayFunctionCallOutput(currentPayload)
			hasReplayToolContext := hasFunctionCallOutput &&
				currentTurnReplayInputExists &&
				openAIWSRawItemsHaveToolCallContextForOutputs(currentTurnReplayInput)
			previousResponseID := strings.TrimSpace(openAIWSPayloadStringFromRaw(currentPayload, "previous_response_id"))
			if previousResponseID != "" && currentTurnReplayInputComplete && currentTurnReplayInputExists && (!hasFunctionCallOutput || hasReplayToolContext) {
				updatedPayload, removed, dropErr := dropPreviousResponseIDFromRawPayload(currentPayload)
				if dropErr == nil && removed {
					updatedWithInput, setInputErr := setOpenAIWSPayloadInputSequence(
						updatedPayload,
						currentTurnReplayInput,
						currentTurnReplayInputExists,
					)
					if setInputErr == nil {
						turnRetry++
						logOpenAIWSModeInfo(
							"ingress_ws_turn_retry_strict_recovery account_id=%d turn=%d retry=%d reason=%s conn_id=%s has_function_call_output=%v has_replay_tool_context=%v",
							account.ID,
							turn,
							turnRetry,
							truncateOpenAIWSLogValue(openAIWSIngressTurnRetryReason(relayErr), openAIWSLogValueMaxLen),
							truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
							hasFunctionCallOutput,
							hasReplayToolContext,
						)
						currentPayload = updatedWithInput
						currentPayloadBytes = len(updatedWithInput)
						strictRecoveryPending = true
						strictRecoverySourceConnID = strings.TrimSpace(connID)
						resetSessionLease(true)
						forceNewConnNextAcquire = true
						skipBeforeTurn = true
						return true
					}
					logOpenAIWSModeInfo(
						"ingress_ws_turn_retry_skip account_id=%d turn=%d conn_id=%s reason=strict_affinity_full_input_error cause=%s",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
						truncateOpenAIWSLogValue(setInputErr.Error(), openAIWSLogValueMaxLen),
					)
				} else {
					reason := "not_removed"
					if dropErr != nil {
						reason = "drop_error"
					}
					logOpenAIWSModeInfo(
						"ingress_ws_turn_retry_skip account_id=%d turn=%d conn_id=%s reason=strict_affinity_%s",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
						normalizeOpenAIWSLogValue(reason),
					)
				}
			}
			logOpenAIWSModeInfo(
				"ingress_ws_turn_retry_skip account_id=%d turn=%d conn_id=%s reason=strict_affinity_unsafe_replay has_function_call_output=%v has_replay_tool_context=%v",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
				hasFunctionCallOutput,
				hasReplayToolContext,
			)
			return false
		}
		turnRetry++
		logOpenAIWSModeInfo(
			"ingress_ws_turn_retry account_id=%d turn=%d retry=%d reason=%s conn_id=%s",
			account.ID,
			turn,
			turnRetry,
			truncateOpenAIWSLogValue(openAIWSIngressTurnRetryReason(relayErr), openAIWSLogValueMaxLen),
			truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
		)
		resetSessionLease(true)
		forceNewConnNextAcquire = true
		skipBeforeTurn = true
		return true
	}
	turnFallbackRequestID := ""
	for {
		if activeTurn == nil || activeTurn.phase == openAIWSIngressFinalized {
			activeTurn = newOpenAIWSIngressTurn(ctx, clientSession, acquireTimeout, hooks.ingressDrainWindows)
		}
		activeTurn.phase = openAIWSIngressAdmitting
		if cause := context.Cause(activeTurn.admission); cause != nil {
			return cause
		}
		if !skipBeforeTurn || turnFallbackRequestID == "" {
			turnFallbackRequestID = "ws-img-" + uuid.NewString()
		}
		if turn > 1 && !skipBeforeTurn && hooks != nil && hooks.BeforeRequest != nil {
			if err := hooks.BeforeRequest(turn, currentClientPayload, currentOriginalModel); err != nil {
				return err
			}
		}
		waitedForAdmission := false
		if !skipBeforeTurn {
			if err := hooks.beforeTurn(clientSession, activeTurn.admission, turn, func() {
				waitedForAdmission = true
				// Another checkout could change socket-scoped state. Retire the
				// old lease before queuing; never carry it through the wait.
				resetSessionLease(true)
			}); err != nil {
				return err
			}
			if waitedForAdmission {
				activeTurn.startPreflight(acquireTimeout)
			}
		}
		if turn > 1 && !skipBeforeTurn && hooks != nil && hooks.TransformRequest != nil {
			var transformed []byte
			var baselineAfterTransform []byte
			var transformErr error
			if hooks.transformRequestTimezoneReplayBaseline != nil {
				baselineAfterTransform, transformed, transformErr = hooks.transformRequestTimezoneReplayBaseline(turn, currentPayload, currentOriginalModel)
			} else {
				transformed, transformErr = hooks.TransformRequest(turn, currentPayload, currentOriginalModel)
				baselineAfterTransform = transformed
			}
			if transformErr != nil {
				return transformErr
			}
			if len(transformed) == 0 || !gjson.ValidBytes(transformed) {
				return NewOpenAIWSClientCloseError(
					coderws.StatusPolicyViolation,
					"invalid websocket request payload after attachment processing",
					errors.New("invalid transformed websocket payload"),
				)
			}
			if !bytes.Equal(baselineAfterTransform, currentPayload) {
				// Mirror attachment-processed input into the clean client failover baseline
				// without inheriting account-specific rewrites (timezone/model/fingerprint/aliases).
				if inputField := gjson.GetBytes(baselineAfterTransform, "input"); inputField.Exists() {
					restoredInput := restoreCodexToolNamesFromContext(c, []byte(inputField.Raw))
					if updatedBase, setErr := sjson.SetRawBytes(currentAccountFailoverBaseline, "input", restoredInput); setErr == nil {
						currentAccountFailoverBaseline = updatedBase
					}
				}
			}
			currentPayload = transformed
			currentPayloadBytes = len(transformed)
		}
		skipBeforeTurn = false
		boundaryPayload, contextWindowBoundary, boundaryErr := normalizeOpenAIWSContextWindowBoundary(
			currentPayload,
			lastTurnWindowID,
		)
		if boundaryErr != nil {
			return fmt.Errorf("normalize Codex websocket context-window boundary: %w", boundaryErr)
		}
		if contextWindowBoundary.Changed {
			if contextWindowBoundary.PreviousResponseIDRemoved {
				responsesLite := isOpenAIResponsesLiteWebSocketPayload(boundaryPayload)
				if compatBody, compatChanged, compatErr := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(s.cfg, boundaryPayload, account, responsesLite); compatErr != nil {
					return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", compatErr)
				} else if compatChanged {
					boundaryPayload = compatBody
				}
			}
			currentPayload = boundaryPayload
			currentPayloadBytes = len(boundaryPayload)
			lastTurnResponseID = ""
			lastTurnPayload = nil
			lastTurnStrictState = nil
			lastTurnReplayInput = nil
			lastTurnReplayInputExists = false
			lastTurnReplayInputComplete = false
			logOpenAIWSModeInfo(
				"ingress_ws_context_window_changed account_id=%d turn=%d conn_id=%s action=break_previous_response_chain previous_window_id=%s current_window_id=%s previous_response_id_removed=%v",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
				truncateOpenAIWSLogValue(lastTurnWindowID, openAIWSIDValueMaxLen),
				truncateOpenAIWSLogValue(contextWindowBoundary.WindowID, openAIWSIDValueMaxLen),
				contextWindowBoundary.PreviousResponseIDRemoved,
			)
		}
		// 剥离本会话或同 API Key 在目标账号上已知失效的加密项，阻断同一失效密文随历史反复触发上游拒绝。
		// 历史序列须同步剥离，否则与已剥离的当前 input 项错位，prefix 复用失配。
		if invalidDigests := s.invalidEncryptedContentDigestsForAccount(groupID, sessionHash, apiKeyID, account.ID); len(invalidDigests) > 0 {
			strippedPayload, strippedCount := s.stripSessionInvalidEncryptedContentLogged(
				currentPayload, invalidDigests, "ingress_ws_invalid_encrypted_lineage_strip", account.ID, turn,
			)
			if strippedCount > 0 {
				currentPayload = strippedPayload
				currentPayloadBytes = len(strippedPayload)
			}
			if lastTurnReplayInputExists {
				lastTurnReplayInput, _ = stripOpenAIInvalidEncryptedContentFromReplayItems(lastTurnReplayInput, invalidDigests)
			}
		}
		currentPreviousResponseID := openAIWSPayloadStringFromRaw(currentPayload, "previous_response_id")
		expectedPrev := strings.TrimSpace(lastTurnResponseID)
		toolSignals := ToolContinuationSignals{
			HasFunctionCallOutput: openAIWSRawPayloadHasToolCallOutput(currentPayload),
		}
		if toolSignals.HasFunctionCallOutput {
			var currentReqBody map[string]any
			if err := json.Unmarshal(currentPayload, &currentReqBody); err == nil {
				toolSignals = AnalyzeToolContinuationSignals(currentReqBody)
			}
		}
		hasFunctionCallOutput := toolSignals.HasFunctionCallOutput
		// store=false + function_call_output 场景必须有续链锚点。
		// 若客户端未传 previous_response_id，优先回填上一轮响应 ID，避免上游报 call_id 无法关联。
		if shouldInferIngressFunctionCallOutputPreviousResponseID(
			storeDisabled,
			turn,
			toolSignals,
			currentPreviousResponseID,
			expectedPrev,
		) {
			updatedPayload, setPrevErr := setPreviousResponseIDToRawPayload(currentPayload, expectedPrev)
			if setPrevErr != nil {
				logOpenAIWSModeInfo(
					"ingress_ws_function_call_output_prev_infer_skip account_id=%d turn=%d conn_id=%s reason=set_previous_response_id_error cause=%s expected_previous_response_id=%s",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(setPrevErr.Error(), openAIWSLogValueMaxLen),
					truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
				)
			} else {
				currentPayload = updatedPayload
				currentPayloadBytes = len(updatedPayload)
				currentPreviousResponseID = expectedPrev
				logOpenAIWSModeInfo(
					"ingress_ws_function_call_output_prev_infer account_id=%d turn=%d conn_id=%s action=set_previous_response_id previous_response_id=%s",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
				)
			}
		}
		nextReplayInput, nextReplayInputExists, replayInputErr := buildOpenAIWSReplayInputSequence(
			lastTurnReplayInput,
			lastTurnReplayInputExists,
			currentPayload,
			currentPreviousResponseID != "",
		)
		currentTurnReplayInputComplete = replayInputErr == nil && (currentPreviousResponseID == "" ||
			(lastTurnReplayInputComplete && lastTurnReplayInputExists && currentPreviousResponseID == lastTurnResponseID))
		if replayInputErr != nil {
			logOpenAIWSModeInfo(
				"ingress_ws_replay_input_skip account_id=%d turn=%d conn_id=%s reason=build_error cause=%s",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
				truncateOpenAIWSLogValue(replayInputErr.Error(), openAIWSLogValueMaxLen),
			)
			currentTurnReplayInput = nil
			currentTurnReplayInputExists = false
		} else {
			currentTurnReplayInput = nextReplayInput
			currentTurnReplayInputExists = nextReplayInputExists
		}
		if currentAccountFailoverTurnPrepared != turn {
			currentAccountFailoverTurnPrepared = turn
			if contextWindowBoundary.Changed {
				if nextBase, _, err := normalizeOpenAIWSContextWindowBoundary(currentAccountFailoverBaseline, lastTurnWindowID); err == nil {
					currentAccountFailoverBaseline = nextBase
				}
			}
			if invalidDigests := s.invalidEncryptedContentDigestsForAccount(groupID, sessionHash, apiKeyID, account.ID); len(invalidDigests) > 0 {
				if strippedBase, strippedCount := s.stripSessionInvalidEncryptedContentLogged(
					currentAccountFailoverBaseline, invalidDigests, "ingress_ws_failover_baseline_invalid_encrypted_lineage_strip", account.ID, turn,
				); strippedCount > 0 {
					currentAccountFailoverBaseline = strippedBase
				}
				if ingressAccountFailoverInputExists {
					ingressAccountFailoverInput, _ = stripOpenAIInvalidEncryptedContentFromReplayItems(ingressAccountFailoverInput, invalidDigests)
					if !ingressFailoverHistory.resize(ResponsesWSBridgeReplayItemsBytes(ingressAccountFailoverInput)) {
						ingressFailoverHistoryLost = true
						ingressAccountFailoverInput = nil
						ingressAccountFailoverInputExists = false
						ingressAccountFailoverInputComplete = false
						ingressFailoverHistory.resize(0)
					}
				}
			}
			baseCoverage := AnalyzeToolCallOutputContextCoverageBytes(currentAccountFailoverBaseline)
			basePrevID := strings.TrimSpace(openAIWSPayloadStringFromRaw(currentAccountFailoverBaseline, "previous_response_id"))
			needsHistoryChain := currentPreviousResponseID != "" || basePrevID != "" ||
				(baseCoverage.HasFunctionCallOutput && !baseCoverage.ContextCoversAllCallIDs)
			turnNeedsHistoryChain = needsHistoryChain
			if !needsHistoryChain {
				// Self-contained client turn replaces any prior accumulated cross-account chain.
				ingressAccountFailoverInput = nil
				ingressAccountFailoverInputExists = false
				ingressAccountFailoverInputComplete = false
				ingressChainDeclaredInstructions = false
				ingressChainDeclaredTools = false
				ingressFailoverHistoryLost = false
				ingressFailoverHistory.resize(0)
			}
			canContinueChain := !needsHistoryChain || (turn > 1 &&
				!ingressFailoverHistoryLost &&
				ingressAccountFailoverInputComplete &&
				!contextWindowBoundary.Changed &&
				lastTurnResponseID != "" &&
				(currentPreviousResponseID == "" || currentPreviousResponseID == lastTurnResponseID))
			turnAccountFailoverInput = nil
			turnAccountFailoverInputExists = false
			turnAccountFailoverInputComplete = false
			if canContinueChain && ResponsesWSBridgeReplayInputFits(currentAccountFailoverBaseline, ingressFailoverHistory.maxConnBytes()) {
				baseItems, baseExists, extractErr := openAIWSExtractNormalizedInputSequence(currentAccountFailoverBaseline)
				if extractErr == nil {
					deltaBytes := ResponsesWSBridgeReplayItemsBytes(baseItems)
					if ingressFailoverHistory.reserve(deltaBytes) {
						clonedItems := CloneResponsesWSBridgeReplayItems(baseItems)
						turnAccountFailoverInput, turnAccountFailoverInputExists = buildOpenAIWSReplayInputSequenceFromItems(
							ingressAccountFailoverInput,
							ingressAccountFailoverInputExists,
							clonedItems,
							baseExists,
							needsHistoryChain,
						)
						if ingressFailoverHistory.resize(ResponsesWSBridgeReplayItemsBytes(turnAccountFailoverInput)) {
							turnAccountFailoverInputComplete = turnAccountFailoverInputExists
						} else {
							ingressFailoverHistoryLost = true
							ingressAccountFailoverInput = nil
							ingressAccountFailoverInputExists = false
							ingressAccountFailoverInputComplete = false
							turnAccountFailoverInput = nil
							turnAccountFailoverInputExists = false
							ingressFailoverHistory.resize(0)
						}
					} else {
						ingressFailoverHistoryLost = true
						ingressAccountFailoverInput = nil
						ingressAccountFailoverInputExists = false
						ingressAccountFailoverInputComplete = false
						ingressFailoverHistory.resize(0)
					}
				}
			} else if canContinueChain {
				ingressFailoverHistoryLost = true
				ingressAccountFailoverInput = nil
				ingressAccountFailoverInputExists = false
				ingressAccountFailoverInputComplete = false
				ingressFailoverHistory.resize(0)
			}
		}
		replayHasFunctionCallOutput := currentTurnReplayInputExists &&
			openAIWSRawItemsHasFunctionCallOutput(currentTurnReplayInput)
		hasFunctionCallOutput = hasFunctionCallOutput || replayHasFunctionCallOutput
		if storeDisabled && turn > 1 && currentPreviousResponseID != "" {
			shouldKeepPreviousResponseID := false
			strictReason := ""
			var strictErr error
			if lastTurnStrictState != nil {
				shouldKeepPreviousResponseID, strictReason, strictErr = shouldKeepIngressPreviousResponseIDWithStrictState(
					lastTurnStrictState,
					currentPayload,
					lastTurnResponseID,
					hasFunctionCallOutput,
				)
			} else {
				shouldKeepPreviousResponseID, strictReason, strictErr = shouldKeepIngressPreviousResponseID(
					lastTurnPayload,
					currentPayload,
					lastTurnResponseID,
					hasFunctionCallOutput,
				)
			}
			if strictErr != nil {
				logOpenAIWSModeInfo(
					"ingress_ws_prev_response_strict_eval account_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s cause=%s previous_response_id=%s expected_previous_response_id=%s has_function_call_output=%v",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
					normalizeOpenAIWSLogValue(strictReason),
					truncateOpenAIWSLogValue(strictErr.Error(), openAIWSLogValueMaxLen),
					truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
					hasFunctionCallOutput,
				)
			} else if !shouldKeepPreviousResponseID && !currentTurnReplayInputComplete {
				logOpenAIWSModeInfo(
					"ingress_ws_prev_response_strict_eval account_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s drop_reason=incomplete_replay_history previous_response_id=%s expected_previous_response_id=%s has_function_call_output=%v",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
					normalizeOpenAIWSLogValue(strictReason),
					truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
					hasFunctionCallOutput,
				)
			} else if !shouldKeepPreviousResponseID {
				updatedPayload, removed, dropErr := dropPreviousResponseIDFromRawPayload(currentPayload)
				if dropErr != nil || !removed {
					dropReason := "not_removed"
					if dropErr != nil {
						dropReason = "drop_error"
					}
					logOpenAIWSModeInfo(
						"ingress_ws_prev_response_strict_eval account_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s drop_reason=%s previous_response_id=%s expected_previous_response_id=%s has_function_call_output=%v",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
						normalizeOpenAIWSLogValue(strictReason),
						normalizeOpenAIWSLogValue(dropReason),
						truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
						truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
						hasFunctionCallOutput,
					)
				} else {
					updatedWithInput, setInputErr := setOpenAIWSPayloadInputSequence(
						updatedPayload,
						currentTurnReplayInput,
						currentTurnReplayInputExists,
					)
					if setInputErr != nil {
						logOpenAIWSModeInfo(
							"ingress_ws_prev_response_strict_eval account_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s drop_reason=set_full_input_error previous_response_id=%s expected_previous_response_id=%s cause=%s has_function_call_output=%v",
							account.ID,
							turn,
							truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
							normalizeOpenAIWSLogValue(strictReason),
							truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
							truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
							truncateOpenAIWSLogValue(setInputErr.Error(), openAIWSLogValueMaxLen),
							hasFunctionCallOutput,
						)
					} else {
						currentPayload = updatedWithInput
						currentPayloadBytes = len(updatedWithInput)
						logOpenAIWSModeInfo(
							"ingress_ws_prev_response_strict_eval account_id=%d turn=%d conn_id=%s action=drop_previous_response_id_full_create reason=%s previous_response_id=%s expected_previous_response_id=%s has_function_call_output=%v",
							account.ID,
							turn,
							truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
							normalizeOpenAIWSLogValue(strictReason),
							truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
							truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
							hasFunctionCallOutput,
						)
						currentPreviousResponseID = ""
					}
				}
			}
		}
		forcePreferredConn := isStrictAffinityTurn(currentPayload)
		if waitedForAdmission && forcePreferredConn {
			// A replacement may replay only a fully proven local chain.
			if !currentTurnReplayInputComplete {
				return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "previous_response_id cannot be resumed after waiting; reconnect with full input", nil)
			}
			rebuilt, safe, err := buildOpenAIWSCurrentTurnRetryPayload(currentPayload, currentTurnReplayInput, currentTurnReplayInputExists, "")
			if err != nil || !safe {
				return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "previous_response_id cannot be resumed after waiting; reconnect with full input", err)
			}
			currentPayload, currentPayloadBytes = rebuilt, len(rebuilt)
			forcePreferredConn = false
			forceNewConnNextAcquire = true
		}
		if sessionLease == nil {
			acquiredLease, acquireErr := acquireTurnLease(activeTurn.preflight, turn, preferredConnID, forcePreferredConn, forceNewConnNextAcquire || turnRetry > 0)
			if acquireErr != nil {
				if strictRecoveryPending {
					logOpenAIWSModeInfo(
						"ingress_ws_turn_retry_strict_recovery_failed account_id=%d turn=%d source_conn_id=%s replacement_conn_id=%s outcome=acquire_failed cause=%s",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(strictRecoverySourceConnID, openAIWSIDValueMaxLen),
						truncateOpenAIWSLogValue(preferredConnID, openAIWSIDValueMaxLen),
						truncateOpenAIWSLogValue(acquireErr.Error(), openAIWSLogValueMaxLen),
					)
				}
				return fmt.Errorf("acquire upstream websocket: %w", acquireErr)
			}
			forceNewConnNextAcquire = false
			sessionLease = acquiredLease
			sessionConnID = strings.TrimSpace(sessionLease.ConnID())
			if storeDisabled {
				pinSessionConn(sessionConnID)
			} else {
				unpinSessionConn(sessionConnID)
			}
		}
		if account.IsOpenAIOAuthLike() && sessionLease.initializedWithoutWebSearch() && openAIWSWebSearchDeclared(currentPayload) {
			fullPayload, safe, err := buildOpenAIWSCurrentTurnRetryPayload(currentPayload, currentTurnReplayInput, currentTurnReplayInputExists, "")
			if err != nil {
				return fmt.Errorf("rebuild websocket input for web search activation: %w", err)
			}
			if !safe || !currentTurnReplayInputComplete {
				return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "web search activation requires complete input history; please reconnect with full input", nil)
			}
			logOpenAIWSModeInfo("ingress_ws_web_search_activation account_id=%d turn=%d action=reconnect", account.ID, turn)
			resetSessionLease(true)
			acquiredLease, acquireErr := acquireTurnLease(activeTurn.preflight, turn, "", false, true)
			if acquireErr != nil {
				return fmt.Errorf("acquire upstream websocket for web search activation: %w", acquireErr)
			}
			sessionLease = acquiredLease
			sessionConnID = strings.TrimSpace(sessionLease.ConnID())
			pinSessionConn(sessionConnID)
			currentPayload = fullPayload
			currentPayloadBytes = len(fullPayload)
			currentPreviousResponseID = ""
			forcePreferredConn = false
		}
		shouldPreflightPing := turn > 1 && sessionLease != nil && sessionLease.SupportsIdlePingWithoutReader() && turnRetry == 0
		if shouldPreflightPing && openAIWSIngressPreflightPingIdle > 0 && !lastTurnFinishedAt.IsZero() {
			if time.Since(lastTurnFinishedAt) < openAIWSIngressPreflightPingIdle {
				shouldPreflightPing = false
			}
		}
		if shouldPreflightPing {
			if pingErr := sessionLease.PingWithContextTimeout(activeTurn.preflight, openAIWSProbePingTO); pingErr != nil {
				if cause := context.Cause(activeTurn.preflight); cause != nil {
					return cause
				}
				logOpenAIWSModeInfo(
					"ingress_ws_upstream_preflight_ping_fail account_id=%d turn=%d conn_id=%s cause=%s",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(pingErr.Error(), openAIWSLogValueMaxLen),
				)
				if forcePreferredConn {
					// 携带 function_call_output 的请求不能丢弃 previous_response_id：
					// 上游 API 需要 response chain 来匹配 tool_result 与之前的 tool_use，
					// 除非 replay input 已经包含与每个 tool_result 匹配的 tool_use 上下文。
					hasFCOutput := hasFunctionCallOutput
					hasReplayToolContext := hasFCOutput &&
						currentTurnReplayInputExists &&
						openAIWSRawItemsHaveToolCallContextForOutputs(currentTurnReplayInput)
					if !turnPrevRecoveryTried && currentPreviousResponseID != "" && currentTurnReplayInputComplete && (!hasFCOutput || hasReplayToolContext) {
						updatedPayload, removed, dropErr := dropPreviousResponseIDFromRawPayload(currentPayload)
						if dropErr != nil || !removed {
							reason := "not_removed"
							if dropErr != nil {
								reason = "drop_error"
							}
							logOpenAIWSModeInfo(
								"ingress_ws_preflight_ping_recovery_skip account_id=%d turn=%d conn_id=%s reason=%s previous_response_id=%s",
								account.ID,
								turn,
								truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
								normalizeOpenAIWSLogValue(reason),
								truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
							)
						} else {
							updatedWithInput, setInputErr := setOpenAIWSPayloadInputSequence(
								updatedPayload,
								currentTurnReplayInput,
								currentTurnReplayInputExists,
							)
							if setInputErr != nil {
								logOpenAIWSModeInfo(
									"ingress_ws_preflight_ping_recovery_skip account_id=%d turn=%d conn_id=%s reason=set_full_input_error previous_response_id=%s cause=%s",
									account.ID,
									turn,
									truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
									truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
									truncateOpenAIWSLogValue(setInputErr.Error(), openAIWSLogValueMaxLen),
								)
							} else {
								logOpenAIWSModeInfo(
									"ingress_ws_preflight_ping_recovery account_id=%d turn=%d conn_id=%s action=drop_previous_response_id_retry previous_response_id=%s has_function_call_output=%v has_replay_tool_context=%v",
									account.ID,
									turn,
									truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
									truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
									hasFCOutput,
									hasReplayToolContext,
								)
								turnPrevRecoveryTried = true
								currentPayload = updatedWithInput
								currentPayloadBytes = len(updatedWithInput)
								resetSessionLease(true)
								forceNewConnNextAcquire = true
								skipBeforeTurn = true
								continue
							}
						}
					}
					if hasFCOutput && currentPreviousResponseID != "" {
						reason := "function_call_output_missing_replay_context"
						if hasReplayToolContext {
							reason = "function_call_output_replay_not_applied"
						}
						logOpenAIWSModeInfo(
							"ingress_ws_preflight_ping_recovery_skip account_id=%d turn=%d conn_id=%s reason=%s action=fail_close previous_response_id=%s has_replay_tool_context=%v",
							account.ID,
							turn,
							truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
							reason,
							truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
							hasReplayToolContext,
						)
					}
					resetSessionLease(true)
					return NewOpenAIWSClientCloseError(
						coderws.StatusPolicyViolation,
						"upstream continuation connection is unavailable; please restart the conversation",
						pingErr,
					)
				}
				resetSessionLease(true)

				acquiredLease, acquireErr := acquireTurnLease(activeTurn.preflight, turn, preferredConnID, forcePreferredConn, true)
				if acquireErr != nil {
					return fmt.Errorf("acquire upstream websocket after preflight ping fail: %w", acquireErr)
				}
				forceNewConnNextAcquire = false
				sessionLease = acquiredLease
				sessionConnID = strings.TrimSpace(sessionLease.ConnID())
				if storeDisabled {
					pinSessionConn(sessionConnID)
				}
			}
		}
		connID := sessionConnID
		if currentPreviousResponseID != "" {
			chainedFromLast := expectedPrev != "" && currentPreviousResponseID == expectedPrev
			currentPreviousResponseIDKind := ClassifyOpenAIPreviousResponseIDKind(currentPreviousResponseID)
			logOpenAIWSModeInfo(
				"ingress_ws_turn_chain account_id=%d turn=%d conn_id=%s previous_response_id=%s previous_response_id_kind=%s last_turn_response_id=%s chained_from_last=%v preferred_conn_id=%s header_session_id=%s header_conversation_id=%s has_turn_state=%v turn_state_len=%d has_prompt_cache_key=%v store_disabled=%v",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
				truncateOpenAIWSLogValue(currentPreviousResponseID, openAIWSIDValueMaxLen),
				normalizeOpenAIWSLogValue(currentPreviousResponseIDKind),
				truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
				chainedFromLast,
				truncateOpenAIWSLogValue(preferredConnID, openAIWSIDValueMaxLen),
				openAIWSHeaderValueForLog(baseAcquireReq.Headers, "session_id"),
				openAIWSHeaderValueForLog(baseAcquireReq.Headers, "conversation_id"),
				turnState != "",
				len(turnState),
				openAIWSPayloadStringFromRaw(currentPayload, "prompt_cache_key") != "",
				storeDisabled,
			)
		}

		preparePrevRecovery := func() []byte {
			// A missing parent is evidence of rejection, not evidence that the
			// delta can stand alone. Retry only with the proven complete chain.
			if turnPrevRecoveryTried || activeTurn.preflight.Err() != nil || clientSession.PeerErr() != nil ||
				!s.openAIWSIngressPreviousResponseRecoveryEnabled() || !currentTurnReplayInputComplete || !currentTurnReplayInputExists ||
				hasCurrentOrReplayFunctionCallOutput(currentPayload) {
				return nil
			}
			updated, removed, err := dropPreviousResponseIDFromRawPayload(currentPayload)
			if err != nil || !removed {
				return nil
			}
			updated, err = setOpenAIWSPayloadInputSequence(updated, currentTurnReplayInput, currentTurnReplayInputExists)
			if err != nil || len(updated) == 0 || int64(len(updated)) > ResolveOpenAIWSClientReadLimitBytes(s.cfg) ||
				hasCurrentOrReplayFunctionCallOutput(updated) {
				return nil
			}
			return updated
		}
		result, relayErr := sendAndRelay(activeTurn, quarantineSessionLease, preparePrevRecovery, turn, turnFallbackRequestID, sessionLease, currentPayload, currentPayloadBytes, currentOriginalModel, currentImageBillingModel, currentImageSizeTier, currentImageInputSize, currentRequestedReasoningEffort, ingressFailoverHistory, turnAccountFailoverInputComplete)
		if cause := context.Cause(ctx); cause != nil {
			finishTurn(result, cause, true)
			return cause
		}
		if !activeTurn.peerAt.IsZero() || clientSession.PeerErr() != nil {
			if relayErr != nil && !errors.Is(relayErr, ErrOpenAIWSClientGoneDrainExpired) &&
				!errors.Is(relayErr, ErrOpenAIWSBareErrorSettleExpired) && !errors.Is(relayErr, ErrOpenAIWSCPRUnavailable) {
				relayErr = ErrOpenAIWSClientGone
			}
			// Preserve completed turn sticky bindings (and healthy upstream conn when
			// peer closed only after receiving the terminal frame) so a fast client
			// reconnect with previous_response_id resolves to the owning account.
			cleanPostTurnClose := relayErr == nil && result != nil && activeTurn.peerAt.IsZero()
			if cleanPostTurnClose {
				lastTurnClean = true
			}
			finishTurn(result, relayErr, !cleanPostTurnClose)
			if relayErr == nil && result != nil && stateStore != nil {
				responseID := strings.TrimSpace(result.ResponseID)
				if responseID == "" && !strings.HasPrefix(strings.TrimSpace(result.RequestID), "ws-img-") {
					responseID = strings.TrimSpace(result.RequestID)
				}
				connStillLive := pool.HasConn(account.ID, connID)
				if responseID != "" {
					ttl := s.openAIWSResponseStickyTTL()
					logOpenAIWSBindResponseAccountWarn(groupID, account.ID, responseID, stateStore.BindResponseAccount(ctx, groupID, responseID, account.ID, ttl))
					if connStillLive {
						stateStore.BindResponseConn(responseID, connID, ttl)
					}
				}
				if storeDisabled && sessionHash != "" && connStillLive {
					stateStore.BindSessionConn(groupID, sessionHash, connID, s.openAIWSSessionStickyTTL())
				}
			}
			return relayErr
		}
		var parentFailure *openAIWSIngressTurnError
		parentRejected := errors.As(relayErr, &parentFailure) && parentFailure.stage == openAIWSIngressStagePreviousResponseNotFound
		if relayErr != nil && !parentRejected {
			if turnAccountFailoverInputComplete {
				ingressFailoverHistory.resize(ResponsesWSBridgeReplayItemsBytes(turnAccountFailoverInput))
			} else {
				ingressFailoverHistory.resize(0)
			}
			lastTurnClean = false
			var failoverErr *UpstreamFailoverError
			if errors.As(relayErr, &failoverErr) && failoverErr.RetryableOnSameAccount && failoverErr.SameAccountRetryDeadline.IsZero() {
				var currentTurnErr *openAIWSCurrentTurnFailoverError
				retryLimit := account.GetPoolModeRetryCount()
				if activeTurn.preflight.Err() == nil && sameAccountRetryCount < retryLimit && !errors.As(relayErr, &currentTurnErr) {
					sameAccountRetryCount++
					logOpenAIWSModeInfo(
						"ingress_ws_pool_mode_same_account_retry account_id=%d turn=%d retry=%d retry_limit=%d status=%d",
						account.ID,
						turn,
						sameAccountRetryCount,
						retryLimit,
						failoverErr.StatusCode,
					)
					resetSessionLease(true)
					if err := sleepWithContext(activeTurn.preflight, openAIWSSameAccountRetryDelay); err != nil {
						return err
					}
					forceNewConnNextAcquire = true
					skipBeforeTurn = true
					continue
				}
				// The pool owner spent this budget. The handler can move accounts,
				// but cannot spend another same-account budget for this failure.
				failoverErr.RetryableOnSameAccount = false
			}
			if retry, ok := relayErr.(*openAIInlineRetry); ok {
				resetSessionLease(true)
				if err := activeTurn.preflight.Err(); err != nil {
					finishTurn(result, err, true)
					return err
				}
				forceNewConnNextAcquire = true
				if retry.recoveredParent != nil {
					currentPayload, currentPayloadBytes = retry.recoveredParent, len(retry.recoveredParent)
					turnPrevRecoveryTried = true
				}
				inlineWire, skipBeforeTurn = retry.body, true
				continue
			}
			var rejectedFieldErr *openAIWSRejectedFieldRetryError
			if errors.As(relayErr, &rejectedFieldErr) && rejectedFieldErr != nil && len(rejectedFieldErr.body) > 0 && activeTurn.preflight.Err() == nil {
				resetSessionLease(true)
				forceNewConnNextAcquire = true
				currentPayload = append([]byte(nil), rejectedFieldErr.body...)
				currentPayloadBytes = len(currentPayload)
				skipBeforeTurn = true
				continue
			}
			var prevRecovery *openAIWSPreviousResponseRecovery
			if errors.As(relayErr, &prevRecovery) {
				turnPrevRecoveryTried = true
				currentPayload = prevRecovery.body
				currentPayloadBytes = len(currentPayload)
				resetSessionLease(true)
				forceNewConnNextAcquire = true
				skipBeforeTurn = true
				continue
			}
			if activeTurn.preflight.Err() == nil && retryIngressTurn(relayErr, turn, connID) {
				continue
			}
			if strictRecoveryPending {
				logOpenAIWSModeInfo(
					"ingress_ws_turn_retry_strict_recovery_failed account_id=%d turn=%d source_conn_id=%s replacement_conn_id=%s outcome=relay_failed cause=%s",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(strictRecoverySourceConnID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(relayErr.Error(), openAIWSLogValueMaxLen),
				)
			}
			finalErr := relayErr
			var turnErr *openAIWSIngressTurnError
			if errors.As(relayErr, &turnErr) && turnErr != nil && turnErr.cause != nil {
				finalErr = turnErr.cause
			}
			if result != nil && result.UpstreamTerminalEvent == "" {
				finalErr = errors.Join(ErrOpenAIWSRelayInterruptedWithUsage, finalErr)
			}
			finishTurn(result, finalErr, true)
			return finalErr
		}
		if strictRecoveryPending {
			successful, responseID, terminalEvent := openAIWSIngressStrictRecoveryResultMetadata(result)
			responseID = truncateOpenAIWSLogValue(responseID, openAIWSIDValueMaxLen)
			terminalEvent = normalizeOpenAIWSLogValue(terminalEvent)
			if successful {
				logOpenAIWSModeInfo(
					"ingress_ws_turn_retry_strict_recovery_completed account_id=%d turn=%d source_conn_id=%s replacement_conn_id=%s response_id=%s terminal_event=%s",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(strictRecoverySourceConnID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
					responseID,
					terminalEvent,
				)
			} else {
				logOpenAIWSModeInfo(
					"ingress_ws_turn_retry_strict_recovery_failed account_id=%d turn=%d source_conn_id=%s replacement_conn_id=%s outcome=upstream_terminal_failed response_id=%s terminal_event=%s",
					account.ID,
					turn,
					truncateOpenAIWSLogValue(strictRecoverySourceConnID, openAIWSIDValueMaxLen),
					truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
					responseID,
					terminalEvent,
				)
			}
			strictRecoveryPending = false
			strictRecoverySourceConnID = ""
		}
		turnRetry = 0
		sameAccountRetryCount = 0
		turnPrevRecoveryTried = false
		lastTurnFinishedAt = time.Now()
		lastTurnClean = !parentRejected
		var turnFailoverReplayInput []json.RawMessage
		if result != nil {
			turnFailoverReplayInput = result.wsAccountFailoverReplayInput
			result.wsAccountFailoverReplayInput = nil
		}
		if parentRejected {
			if result != nil {
				relayErr = errors.Join(ErrOpenAIWSRelayInterruptedWithUsage, relayErr)
			}
			finishTurn(result, relayErr, true)
			// Keep the downstream session open for an explicit full-input retry
			// without recording a response/parent binding for the rejected turn.
			result = &OpenAIForwardResult{UpstreamTerminalEvent: "error"}
			currentTurnReplayInput = nil
			currentTurnReplayInputExists = false
			currentTurnReplayInputComplete = false
		} else {
			finishTurn(result, nil, false)
		}
		if result == nil {
			return errors.New("websocket turn result is nil")
		}
		// Keep synthetic ws-img-* billing fallback IDs out of lastTurnResponseID so they
		// are never sent upstream as previous_response_id on subsequent turns.
		responseID := strings.TrimSpace(result.ResponseID)
		if responseID == "" && !strings.HasPrefix(strings.TrimSpace(result.RequestID), "ws-img-") {
			responseID = strings.TrimSpace(result.RequestID)
		}
		lastTurnResponseID = responseID
		if contextWindowBoundary.WindowID != "" {
			lastTurnWindowID = contextWindowBoundary.WindowID
		}
		// 正文共享：currentPayload/currentTurnReplayInput 均不可变，历史直接引用；
		// collector 增量经 combine 合并（新头数组）。
		lastTurnReplayInput = currentTurnReplayInput
		lastTurnReplayInputExists = currentTurnReplayInputExists
		lastTurnReplayInputComplete = currentTurnReplayInputComplete && result.wsReplayOutputsComplete
		if result.wsReplayInputExists {
			lastTurnReplayInput = combineOpenAIWSReplayItems(lastTurnReplayInput, result.wsReplayInput)
			lastTurnReplayInputExists = true
		}
		completedTerminal := normalizeOpenAIWSTerminalEvent(result.UpstreamTerminalEvent)
		if turnAccountFailoverInputComplete && !result.wsAccountFailoverReplayOverflow &&
			(completedTerminal == "response.completed" || completedTerminal == "response.done") {
			nextAccountFailoverInput := turnAccountFailoverInput
			if len(turnFailoverReplayInput) > 0 {
				nextAccountFailoverInput = combineOpenAIWSReplayItems(nextAccountFailoverInput, turnFailoverReplayInput)
			}
			if ingressFailoverHistory.resize(ResponsesWSBridgeReplayItemsBytes(nextAccountFailoverInput)) {
				ingressAccountFailoverInput = nextAccountFailoverInput
				ingressAccountFailoverInputExists = true
				ingressAccountFailoverInputComplete = true
				if openAIWSPayloadDeclaresInstructions(currentAccountFailoverBaseline) {
					ingressChainDeclaredInstructions = true
				}
				if openAIWSPayloadDeclaresTools(currentAccountFailoverBaseline) {
					ingressChainDeclaredTools = true
				}
			} else {
				ingressFailoverHistoryLost = true
				ingressAccountFailoverInput = nil
				ingressAccountFailoverInputExists = false
				ingressAccountFailoverInputComplete = false
				ingressChainDeclaredInstructions = false
				ingressChainDeclaredTools = false
				ingressFailoverHistory.resize(0)
			}
		} else {
			ingressFailoverHistoryLost = true
			ingressAccountFailoverInput = nil
			ingressAccountFailoverInputExists = false
			ingressAccountFailoverInputComplete = false
			ingressChainDeclaredInstructions = false
			ingressChainDeclaredTools = false
			ingressFailoverHistory.resize(0)
		}
		nextStrictState, strictStateErr := buildOpenAIWSIngressPreviousTurnStrictState(currentPayload)
		if strictStateErr != nil {
			lastTurnStrictState = nil
			// strict 状态不可用时保留整份上一轮 payload 供慢路径比较。
			lastTurnPayload = currentPayload
			logOpenAIWSModeInfo(
				"ingress_ws_prev_response_strict_state_skip account_id=%d turn=%d conn_id=%s reason=build_error cause=%s",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
				truncateOpenAIWSLogValue(strictStateErr.Error(), openAIWSLogValueMaxLen),
			)
		} else {
			lastTurnStrictState = nextStrictState
			lastTurnPayload = nil
		}

		connStillLive := pool.HasConn(account.ID, connID)
		if responseID != "" && stateStore != nil {
			ttl := s.openAIWSResponseStickyTTL()
			logOpenAIWSBindResponseAccountWarn(groupID, account.ID, responseID, stateStore.BindResponseAccount(ctx, groupID, responseID, account.ID, ttl))
			if connStillLive {
				stateStore.BindResponseConn(responseID, connID, ttl)
			}
		}
		if stateStore != nil && storeDisabled && sessionHash != "" && connStillLive {
			stateStore.BindSessionConn(groupID, sessionHash, connID, s.openAIWSSessionStickyTTL())
		}
		if connStillLive {
			preferredConnID = connID
		} else {
			preferredConnID = ""
		}

		currentAccountFailoverBaseline, currentPayload = nil, nil
		rejectedFieldRetryState = nil // initialBody may still reference the untransformed client frame
		nextClientMessage, readErr := readClientMessage()
		if readErr != nil {
			if isOpenAIWSSessionPreempted(ctx) {
				return errOpenAIWSSessionPreempted
			}
			if isOpenAIWSClientDisconnectError(readErr) {
				closeStatus, closeReason := summarizeOpenAIWSReadCloseError(readErr)
				logOpenAIWSModeInfo(
					"ingress_ws_client_closed account_id=%d conn_id=%s close_status=%s close_reason=%s",
					account.ID,
					truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
					closeStatus,
					truncateOpenAIWSLogValue(closeReason, openAIWSHeaderValueMaxLen),
				)
				return nil
			}
			return fmt.Errorf("read client websocket request: %w", readErr)
		}

		nextPayload, parseErr := parseClientPayload(turn+1, nextClientMessage)
		if parseErr != nil {
			return parseErr
		}
		nextRoutingFields := gjson.GetManyBytes(nextPayload.payloadRaw, "model", "service_tier")
		applyCodexFingerprintHeaders(baseAcquireReq.Headers, codexFingerprintIDsFromContext(c, account))
		if nextPayload.promptCacheKey != "" {
			// ingress 会话在整个客户端 WS 生命周期内复用同一上游连接；
			// prompt_cache_key 对握手头的更新仅在未来需要重新建连时生效。
			updatedHeaders, _, updHdrErr := s.buildOpenAIWSHeaders(
				ctx,
				c,
				account,
				token,
				wsDecision,
				isCodexCLI,
				turnState,
				strings.TrimSpace(c.GetHeader(openAIWSTurnMetadataHeader)),
				nextPayload.promptCacheKey,
				nextRoutingFields[0].String(),
				nextRoutingFields[1].String(),
			)
			if updHdrErr != nil {
				logOpenAIWSModeInfo("ingress_ws_update_headers_failed account_id=%d err=%v", account.ID, updHdrErr)
			} else {
				baseAcquireReq.Headers = updatedHeaders
			}
		}
		setOpenAICodexRoutingHint(baseAcquireReq.Headers, account, nextRoutingFields[0].String(), nextRoutingFields[1].String())
		if nextPayload.previousResponseID != "" {
			expectedPrev := strings.TrimSpace(lastTurnResponseID)
			chainedFromLast := expectedPrev != "" && nextPayload.previousResponseID == expectedPrev
			nextPreviousResponseIDKind := ClassifyOpenAIPreviousResponseIDKind(nextPayload.previousResponseID)
			logOpenAIWSModeInfo(
				"ingress_ws_next_turn_chain account_id=%d turn=%d next_turn=%d conn_id=%s previous_response_id=%s previous_response_id_kind=%s last_turn_response_id=%s chained_from_last=%v has_prompt_cache_key=%v store_disabled=%v",
				account.ID,
				turn,
				turn+1,
				truncateOpenAIWSLogValue(connID, openAIWSIDValueMaxLen),
				truncateOpenAIWSLogValue(nextPayload.previousResponseID, openAIWSIDValueMaxLen),
				normalizeOpenAIWSLogValue(nextPreviousResponseIDKind),
				truncateOpenAIWSLogValue(expectedPrev, openAIWSIDValueMaxLen),
				chainedFromLast,
				nextPayload.promptCacheKey != "",
				storeDisabled,
			)
		}
		if stateStore != nil && nextPayload.previousResponseID != "" {
			if stickyConnID, ok := stateStore.GetResponseConn(nextPayload.previousResponseID); ok {
				if sessionConnID != "" && stickyConnID != "" && stickyConnID != sessionConnID {
					logOpenAIWSModeInfo(
						"ingress_ws_keep_session_conn account_id=%d turn=%d conn_id=%s sticky_conn_id=%s previous_response_id=%s",
						account.ID,
						turn,
						truncateOpenAIWSLogValue(sessionConnID, openAIWSIDValueMaxLen),
						truncateOpenAIWSLogValue(stickyConnID, openAIWSIDValueMaxLen),
						truncateOpenAIWSLogValue(nextPayload.previousResponseID, openAIWSIDValueMaxLen),
					)
				} else {
					preferredConnID = stickyConnID
				}
			}
		}
		currentPayload = nextPayload.payloadRaw
		currentClientPayload = nextPayload.rawForHash
		currentAccountFailoverBaseline = nextPayload.rawForHash
		currentOriginalModel = nextPayload.originalModel
		currentImageBillingModel = nextPayload.imageBillingModel
		currentImageSizeTier = nextPayload.imageSizeTier
		currentImageInputSize = nextPayload.imageInputSize
		currentPayloadBytes = nextPayload.payloadBytes
		currentRequestedReasoningEffort = nextPayload.requestedReasoningEffort
		rejectedFieldRetryState = newOpenAIResponsesRejectedFieldRetryState(currentPayload)
		storeDisabled = s.isOpenAIWSStoreDisabledInRequestRaw(currentPayload, account)
		if !storeDisabled {
			unpinSessionConn(sessionConnID)
		}
		turnAccountFailoverInput = nil
		turnAccountFailoverInputExists = false
		turnAccountFailoverInputComplete = false
		turnNeedsHistoryChain = false
		turn++
	}
}
