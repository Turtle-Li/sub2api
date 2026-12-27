package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/drain"
	coderws "github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const (
	defaultLiveMaxSessionDuration = time.Hour
	liveLeaseRefreshInterval      = 20 * time.Second
	liveRedisOperationTimeout     = 3 * time.Second
	// R10-H1 / R11-H1: worst-case tracked WS exit across ALL paths (in-flight refreshLiveLease
	// OR ReleaseLiveController <= 0.7s + session.close <= 0.2s + finalize budget 1.2s +
	// usageLogCreateCancelWait 2.0s) = 4.1s, strictly under Phase 0's 5.0s budget.
	liveReleaseOperationTimeout = 700 * time.Millisecond
	liveShutdownFinalizeBudget  = 1200 * time.Millisecond
	liveClosedRecordTTL         = 24 * time.Hour
	liveObserverPollInterval    = 250 * time.Millisecond
	liveObserverStoreRetryLimit = 5
	liveUpstreamBodyLimit       = 2 << 20
)

// liveObserverStoreRetryInterval 是 var 以便测试缩短 store 报错的重试等待。
var liveObserverStoreRetryInterval = time.Second

var (
	chatGPTLiveCallsURL        = "https://chatgpt.com/backend-api/codex/realtime/calls?intent=quicksilver&architecture=avas"
	chatGPTLiveSidebandBaseURL = "wss://chatgpt.com/backend-api/codex"
)

type liveFrameConn interface {
	ReadFrame(ctx context.Context) (coderws.MessageType, []byte, error)
	WriteFrame(ctx context.Context, msgType coderws.MessageType, payload []byte) error
	Close() error
}

func liveSidebandReadError(err error) error {
	if coderws.CloseStatus(err) == coderws.StatusNormalClosure {
		return ErrLiveCallNotFound
	}
	return err
}

func hashLiveCallID(callID string) string {
	sum := sha256.Sum256([]byte(callID))
	return hex.EncodeToString(sum[:])
}

func liveGroupID(groupID *int64) int64 {
	if groupID == nil {
		return 0
	}
	return *groupID
}

func liveOptionalID(value int64) *int64 {
	if value <= 0 {
		return nil
	}
	result := value
	return &result
}

func (s *OpenAIGatewayService) liveStore() (LiveCallStore, error) {
	if s == nil || s.cache == nil {
		return nil, ErrLiveUnavailable
	}
	store, ok := s.cache.(LiveCallStore)
	if !ok {
		return nil, ErrLiveUnavailable
	}
	return store, nil
}

func (s *OpenAIGatewayService) liveConcurrencyCache() (LiveConcurrencyCache, error) {
	if s == nil || s.concurrencyService == nil || s.concurrencyService.cache == nil {
		return nil, ErrLiveUnavailable
	}
	cache, ok := s.concurrencyService.cache.(LiveConcurrencyCache)
	if !ok {
		return nil, ErrLiveUnavailable
	}
	return cache, nil
}

func (s *OpenAIGatewayService) liveMaxSessionDuration() time.Duration {
	if s != nil && s.cfg != nil && s.cfg.Gateway.Live.MaxSessionDurationSeconds > 0 {
		return time.Duration(s.cfg.Gateway.Live.MaxSessionDurationSeconds) * time.Second
	}
	return defaultLiveMaxSessionDuration
}

func ValidateLiveCallRequest(request *LiveCallRequest) error {
	if request == nil || strings.TrimSpace(request.SDP) == "" {
		return errors.New("sdp is required")
	}
	if len(request.Session) == 0 || !json.Valid(request.Session) {
		return errors.New("session must be valid JSON")
	}
	var sessionObject map[string]json.RawMessage
	if err := json.Unmarshal(request.Session, &sessionObject); err != nil {
		return errors.New("session must be a JSON object")
	}
	if sessionObject == nil {
		return errors.New("session must be a JSON object")
	}
	return nil
}

// CreateLiveCall 创建 Frameless 会话。调用方须在调用期间持有普通用户槽位；
// 调度器持有的普通账号槽位会被同一个 Live 租约原子接替。
func (s *OpenAIGatewayService) CreateLiveCall(
	ctx context.Context,
	request *LiveCallRequest,
	identity LiveCallIdentity,
	userMaxConcurrency int,
) (*LiveCallCreated, error) {
	if err := ValidateLiveCallRequest(request); err != nil {
		return nil, err
	}
	store, err := s.liveStore()
	if err != nil {
		return nil, err
	}
	if _, err := s.liveConcurrencyCache(); err != nil {
		return nil, err
	}
	attestation, attestationCiphertext, err := s.prepareLiveAttestation(ctx)
	if err != nil {
		return nil, err
	}

	excluded := make(map[int64]struct{})
	// Live 按通话时长计费，不属于 token 利润门的语义范围：显式豁免，避免
	// 防御性装门按文本 D 过滤 Live 账号池且门与计费时刻不同源。
	ctx = WithOpenAIProfitControlSuppressed(ctx)
	var lastErr error
	for attempt := 0; attempt <= 3; attempt++ {
		selection, _, selectErr := s.SelectAccountWithSchedulerForCapability(
			ctx,
			identity.GroupID,
			"",
			uuid.NewString(),
			"",
			excluded,
			OpenAIUpstreamTransportHTTPSSE,
			OpenAIEndpointCapabilityLive,
			false,
			false,
			false,
		)
		if selectErr != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, selectErr
		}
		if selection == nil || selection.Account == nil || !selection.Acquired {
			if selection != nil && selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			return nil, ErrLiveConcurrencyFull
		}

		account := selection.Account
		if modErr := checkAccountModerationHook(ctx, account.ID); modErr != nil {
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			return nil, modErr
		}
		leaseID := generateRequestID()
		acquired, acquireErr := s.concurrencyService.AcquireLiveLeaseWithAuthorizationFence(
			ctx,
			account.ID,
			account.Concurrency,
			identity.UserID,
			userMaxConcurrency,
			identity.APIKeyID,
			leaseID,
			true,
		)
		if acquireErr != nil || !acquired {
			selection.ReleaseFunc()
			if acquireErr != nil {
				return nil, acquireErr
			}
			return nil, ErrLiveConcurrencyFull
		}

		created, createErr := s.createUpstreamLiveCall(ctx, account, request, attestation)
		selection.ReleaseFunc()
		if createErr != nil {
			s.releaseLiveLease(account.ID, identity.UserID, identity.APIKeyID, leaseID)
			if !s.shouldFailoverLiveCreateError(account, createErr) {
				return nil, createErr
			}
			excluded[account.ID] = struct{}{}
			lastErr = createErr
			continue
		}

		now := time.Now()
		model := strings.TrimSpace(gjson.GetBytes(request.Session, "model").String())
		if model == "" {
			model = "gpt-live"
		}
		record := &LiveCallRecord{
			CallID:                created.CallID,
			CallHash:              hashLiveCallID(created.CallID),
			AccountID:             account.ID,
			APIKeyID:              identity.APIKeyID,
			UserID:                identity.UserID,
			GroupID:               liveGroupID(identity.GroupID),
			SubscriptionID:        liveGroupID(identity.SubscriptionID),
			LeaseID:               leaseID,
			Model:                 model,
			CreatedAt:             now,
			ExpiresAt:             now.Add(s.liveMaxSessionDuration()),
			Controller:            LiveControllerPending,
			UserAgent:             identity.UserAgent,
			IPAddress:             identity.IPAddress,
			InboundEndpoint:       identity.InboundEndpoint,
			AttestationCiphertext: attestationCiphertext,
		}
		mappingTTL := s.liveMaxSessionDuration() + 5*time.Minute
		if saveErr := store.SaveLiveCall(ctx, record, mappingTTL); saveErr != nil {
			s.releaseLiveLease(account.ID, identity.UserID, identity.APIKeyID, leaseID)
			return nil, fmt.Errorf("save live call mapping: %w", saveErr)
		}
		created.Account = account
		if !s.startLiveObserver(ctx, record) {
			if err := s.finalizeLiveCallOnShutdown(store, record, "", LiveControllerPending, "", nil); err != nil {
				return nil, errors.Join(ErrLiveServerShuttingDown, ErrLiveFinalizeFailed, err)
			}
			return nil, ErrLiveServerShuttingDown
		}
		return created, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrLiveUnavailable
}

func (s *OpenAIGatewayService) shouldFailoverLiveCreateError(account *Account, err error) bool {
	var upstreamErr *UpstreamFailoverError
	if !errors.As(err, &upstreamErr) {
		// 凭证读取和网络传输错误都可能只影响当前账号或代理。
		return true
	}
	return s.shouldFailoverOpenAIUpstreamResponse(account,
		upstreamErr.StatusCode,
		"",
		upstreamErr.ResponseBody,
	)
}

func (s *OpenAIGatewayService) createUpstreamLiveCall(
	ctx context.Context,
	account *Account,
	request *LiveCallRequest,
	attestation string,
) (*LiveCallCreated, error) {
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "access_token", err)
		return nil, err
	}
	body, err := json.Marshal(struct {
		SDP     string          `json:"sdp"`
		Session json.RawMessage `json:"session"`
	}{
		SDP:     request.SDP,
		Session: request.Session,
	})
	if err != nil {
		return nil, err
	}
	reqCtx := WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI))
	upstreamReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, chatGPTLiveCallsURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	authHeaders, err := s.buildOpenAIAuthenticationHeaders(ctx, account, token)
	if err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "authentication_headers", err)
		return nil, err
	}
	for key, values := range authHeaders {
		for _, value := range values {
			upstreamReq.Header.Add(key, value)
		}
	}
	upstreamReq.Host = "chatgpt.com"
	if err := resolveAndSetOpenAIChatGPTAccountHeaders(ctx, s.accountRepo, upstreamReq.Header, account); err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "account_headers", err)
		return nil, err
	}
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Accept", "application/sdp")
	upstreamReq.Header.Set(liveAttestationHeader, attestation)
	applyLiveUpstreamIdentityHeaders(upstreamReq.Header)

	resp, err := s.doOpenAIModelUpstream(upstreamReq, resolveAccountProxyURL(account), account)
	if err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "upstream_transport", err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, liveUpstreamBodyLimit+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(responseBody) > liveUpstreamBodyLimit {
		return nil, errors.New("live upstream response is too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logLiveUpstreamFailure(ctx, account.ID, resp.StatusCode, resp.Header, responseBody)
		return nil, &UpstreamFailoverError{
			StatusCode:      resp.StatusCode,
			ResponseBody:    responseBody,
			ResponseHeaders: resp.Header.Clone(),
		}
	}
	callID, err := liveCallIDFromLocation(resp.Header.Get("Location"))
	if err != nil {
		return nil, err
	}
	return &LiveCallCreated{
		SDP:      responseBody,
		CallID:   callID,
		Location: resp.Header.Get("Location"),
	}, nil
}

func logLiveCreateStageFailure(ctx context.Context, accountID int64, stage string, err error) {
	logger.FromContext(ctx).Warn(
		"OpenAI Live 创建阶段失败",
		zap.Int64("account_id", accountID),
		zap.String("stage", stage),
		zap.String("error_type", fmt.Sprintf("%T", err)),
	)
}

func logLiveUpstreamFailure(
	ctx context.Context,
	accountID int64,
	statusCode int,
	headers http.Header,
	body []byte,
) {
	errorType := strings.TrimSpace(gjson.GetBytes(body, "error.type").String())
	errorCode := strings.TrimSpace(gjson.GetBytes(body, "error.code").String())
	errorMessage := strings.TrimSpace(gjson.GetBytes(body, "error.message").String())
	if errorType == "" {
		errorType = strings.TrimSpace(gjson.GetBytes(body, "type").String())
	}
	if errorCode == "" {
		errorCode = strings.TrimSpace(gjson.GetBytes(body, "code").String())
	}
	if errorMessage == "" {
		errorMessage = strings.TrimSpace(gjson.GetBytes(body, "message").String())
	}
	if errorMessage == "" {
		errorMessage = strings.TrimSpace(gjson.GetBytes(body, "detail").String())
	}

	logger.FromContext(ctx).Warn(
		"OpenAI Live 上游拒绝请求",
		zap.Int64("account_id", accountID),
		zap.Int("upstream_status_code", statusCode),
		zap.String("upstream_error_type", truncateOpenAIWSLogValue(errorType, 120)),
		zap.String("upstream_error_code", truncateOpenAIWSLogValue(errorCode, 120)),
		zap.String("upstream_error_message", truncateOpenAIWSLogValue(errorMessage, 300)),
		zap.String("upstream_content_type", truncateOpenAIWSLogValue(headers.Get("Content-Type"), 120)),
		zap.String("upstream_server", truncateOpenAIWSLogValue(headers.Get("Server"), 120)),
		zap.String("upstream_cf_mitigated", truncateOpenAIWSLogValue(headers.Get("Cf-Mitigated"), 120)),
		zap.String("upstream_cf_ray", truncateOpenAIWSLogValue(headers.Get("Cf-Ray"), 120)),
		zap.String("upstream_request_id", truncateOpenAIWSLogValue(headers.Get("X-Request-Id"), 120)),
	)
}

func liveCallIDFromLocation(location string) (string, error) {
	location = strings.TrimSpace(location)
	if location == "" {
		return "", errors.New("live upstream response has no Location")
	}
	parsed, err := url.Parse(location)
	if err != nil {
		return "", fmt.Errorf("parse live Location: %w", err)
	}
	callID := strings.TrimSpace(path.Base(strings.TrimSuffix(parsed.Path, "/")))
	if callID == "" || callID == "." || callID == "codex" {
		return "", errors.New("live upstream Location has no call id")
	}
	return callID, nil
}

func applyLiveUpstreamIdentityHeaders(headers http.Header) {
	headers.Set("OpenAI-Alpha", "quicksilver=v2")
	ensureCodexIdentityHeaders(headers)
	enforceCodexIdentityHeaders(headers)
	if strings.TrimSpace(headers.Get("session-id")) == "" {
		headers.Set("session-id", uuid.NewString())
	}
	if strings.TrimSpace(headers.Get("thread-id")) == "" {
		headers.Set("thread-id", uuid.NewString())
	}
	// Realtime/Live 不使用 Responses 的实验头。
	headers.Del("OpenAI-Beta")
}

func (s *OpenAIGatewayService) liveSidebandHeaders(
	ctx context.Context,
	account *Account,
	record *LiveCallRecord,
) (http.Header, error) {
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	headers, err := s.buildOpenAIAuthenticationHeaders(ctx, account, token)
	if err != nil {
		return nil, err
	}
	if err := resolveAndSetOpenAIChatGPTAccountHeaders(ctx, s.accountRepo, headers, account); err != nil {
		return nil, err
	}
	attestation, err := s.decryptLiveAttestation(record)
	if err != nil {
		return nil, err
	}
	headers.Set(liveAttestationHeader, attestation)
	applyLiveUpstreamIdentityHeaders(headers)
	return headers, nil
}

// LiveSidebandDial opens the transport using the prepared account and credentials.
type LiveSidebandDial func(context.Context) (liveFrameConn, error)

// PrepareLiveSidebandDial resolves the account, credentials and egress before
// WebSocket admission. OAuth may synchronously persist a rotated credential
// even after cancellation; the admitted socket must only wait on the dial I/O.
func (s *OpenAIGatewayService) PrepareLiveSidebandDial(ctx context.Context, record *LiveCallRecord) LiveSidebandDial {
	failed := func(err error) LiveSidebandDial {
		return func(context.Context) (liveFrameConn, error) { return nil, err }
	}
	account, err := s.accountRepo.GetByID(ctx, record.AccountID)
	if err != nil {
		return failed(err)
	}
	if account == nil || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLive) {
		return failed(ErrLiveUnavailable)
	}
	headers, err := s.liveSidebandHeaders(ctx, account, record)
	if err != nil {
		return failed(err)
	}
	target := strings.TrimRight(chatGPTLiveSidebandBaseURL, "/") + "/" + url.PathEscape(record.CallID)
	proxyURL, err := ResolveAccountProxyURL(account)
	if err != nil {
		return failed(err)
	}
	dialer := s.getOpenAIWSPassthroughDialer()
	return func(ctx context.Context) (liveFrameConn, error) {
		return dialPreparedLiveSideband(ctx, dialer, target, headers, proxyURL)
	}
}

func dialPreparedLiveSideband(ctx context.Context, dialer openAIWSClientDialer, target string, headers http.Header, proxyURL string) (liveFrameConn, error) {
	conn, status, _, err := dialer.Dial(ctx, target, headers, proxyURL)
	if err != nil {
		return nil, fmt.Errorf("dial live sideband (status %d): %w", status, err)
	}
	raw, ok := conn.(liveFrameConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("live sideband transport does not support raw frames")
	}
	return raw, nil
}

func (s *OpenAIGatewayService) GetLiveCallForIdentity(
	ctx context.Context,
	callID string,
	identity LiveCallIdentity,
) (*LiveCallRecord, error) {
	store, err := s.liveStore()
	if err != nil {
		return nil, err
	}
	record, err := store.GetLiveCall(ctx, hashLiveCallID(callID))
	if err != nil {
		return nil, err
	}
	if record.CallID != callID ||
		record.APIKeyID != identity.APIKeyID ||
		record.UserID != identity.UserID ||
		record.GroupID != liveGroupID(identity.GroupID) {
		return nil, ErrLiveIdentityMismatch
	}
	if record.Controller == LiveControllerClosed {
		return nil, ErrLiveCallNotFound
	}
	return record, nil
}

// ProxyLiveSideband 让认证后的客户端接管控制连接；媒体始终不经过这里。
func (s *OpenAIGatewayService) ProxyLiveSideband(
	ctx context.Context,
	record *LiveCallRecord,
	downstream *coderws.Conn,
	dial LiveSidebandDial,
) error {
	if record == nil || downstream == nil || dial == nil {
		return ErrLiveCallNotFound
	}
	store, err := s.liveStore()
	if err != nil {
		return err
	}
	owner := uuid.NewString()
	claimCtx, claimCancel := context.WithTimeout(ctx, liveReleaseOperationTimeout)
	claimed, err := store.ClaimLiveController(claimCtx, record.CallHash, LiveControllerProxy, owner)
	claimCancel()
	if err != nil {
		// A lost Redis reply can leave proxy(owner) committed. Only compensate
		// that exact owner: unlike a confirmed claim followed by release, this
		// path has no right to close pending or a peer's active controller.
		if _, ok := store.(liveCallTokenCloseStore); !ok {
			return fmt.Errorf("%w: cannot reconcile live controller claim: %w", ErrLiveFinalizeFailed, err)
		}
		budgetCtx, cancel := context.WithTimeout(context.Background(), liveShutdownFinalizeBudget)
		defer cancel()
		_, finErr := s.tryFinalizeLiveCallWithinBudget(budgetCtx, record, LiveControllerProxy, owner, "claim:"+owner)
		if finErr != nil {
			err = errors.Join(err, ErrLiveFinalizeFailed, finErr)
		}
		if isLiveShuttingDown(ctx) {
			return errors.Join(ErrLiveServerShuttingDown, err)
		}
		return err
	}
	if !claimed {
		return ErrLiveControllerChanged
	}

	// observer 轮询到接管状态后会关闭旧控制连接；同一个 call 可重新加入。
	select {
	case <-time.After(liveObserverPollInterval):
	case <-ctx.Done():
		return s.handoffOrFinalizeLiveSideband(ctx, store, record, owner, context.Cause(ctx), nil)
	}
	upstream, err := dial(ctx)
	if err != nil {
		return s.handoffOrFinalizeLiveSideband(ctx, store, record, owner, err, nil)
	}
	// R7-H2: always tear down the upstream WebSocket with CloseNow() (application-level
	// session.close is already sent explicitly above when needed) so a silent upstream
	// can NEVER stall defer upstream.Close() in a 5s+5s Close() handshake across Phase 0.
	defer closeLiveUpstreamNow(upstream)
	downstream.SetReadLimit(openAIWSMessageReadLimitBytes)

	proxyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 2)
	go func() {
		for {
			messageType, payload, readErr := downstream.Read(proxyCtx)
			if readErr != nil {
				errCh <- readErr
				return
			}
			if writeErr := upstream.WriteFrame(proxyCtx, messageType, payload); writeErr != nil {
				errCh <- writeErr
				return
			}
		}
	}()
	go func() {
		for {
			messageType, payload, readErr := upstream.ReadFrame(proxyCtx)
			if readErr != nil {
				errCh <- liveSidebandReadError(readErr)
				return
			}
			if writeErr := downstream.Write(proxyCtx, messageType, payload); writeErr != nil {
				errCh <- writeErr
				return
			}
			if messageType == coderws.MessageText {
				eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
				if eventType == "session.closed" || eventType == "session.ended" {
					errCh <- ErrLiveCallNotFound
					return
				}
			}
		}
	}()

	runErr := s.runLiveController(proxyCtx, record, upstream, errCh)
	shuttingDown := errors.Is(runErr, ErrLiveServerShuttingDown) || isLiveShuttingDown(ctx)
	if shuttingDown {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = upstream.WriteFrame(closeCtx, coderws.MessageText, []byte(`{"type":"session.close"}`))
		closeCancel()
		closeLiveUpstreamNow(upstream)
	}
	cancel()

	// M-2 / R10-H1 / R11-M2: on terminal or shutdown exit, ALWAYS use the bounded
	// finalizeLiveCallOnShutdown path (1.2s budget + strict bounded DB write) AND
	// unconditionally wrap any finErr with ErrLiveFinalizeFailed so the handler's
	// wsDrain.mu-linearized finish() never misses a failure even if drain begins
	// between this return and wsInFlight--.
	if shuttingDown || liveSessionEnded(runErr) || !time.Now().Before(record.ExpiresAt) {
		finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerProxy, owner, nil)
		if shuttingDown || isLiveShuttingDown(ctx) {
			if finErr != nil {
				return fmt.Errorf("%w: %w: %w", ErrLiveServerShuttingDown, ErrLiveFinalizeFailed, finErr)
			}
			return ErrLiveServerShuttingDown
		}
		if finErr != nil {
			if runErr != nil {
				return fmt.Errorf("%w: %w: %w", runErr, ErrLiveFinalizeFailed, finErr)
			}
			return fmt.Errorf("%w: %w", ErrLiveFinalizeFailed, finErr)
		}
		return runErr
	}

	return s.handoffOrFinalizeLiveSideband(ctx, store, record, owner, runErr, func() { closeLiveUpstreamNow(upstream) })
}

// closeLiveUpstreamNow bypasses coder/websocket's blocking 5s+5s Close() handshake
// during graceful shutdown so a silent upstream can never exhaust Phase 0's budget (R7-H2).
func closeLiveUpstreamNow(conn liveFrameConn) {
	if conn == nil {
		return
	}
	if immediate, ok := conn.(interface{ CloseNow() error }); ok {
		_ = immediate.CloseNow()
		return
	}
	_ = conn.Close()
}

// handoffOrFinalizeLiveSideband unifies ALL non-terminal ProxyLiveSideband exit paths
// (poll wait cancel, upstream dial failure, and transient relay errors) so every exit
// honors the atomic wsDrain observer admission gate, checks ReleaseLiveController's
// (released, relErr) accurately, disambiguates go-redis retry false-negatives, and
// guarantees immediate upstream CloseNow() during shutdown (R7-H2 / R7-H3 / R7-H4).
func (s *OpenAIGatewayService) handoffOrFinalizeLiveSideband(
	ctx context.Context,
	store LiveCallStore,
	record *LiveCallRecord,
	owner string,
	runErr error,
	closeImmediateFn func(),
) error {
	closeUpstream := func() {
		if closeImmediateFn != nil {
			closeImmediateFn()
		}
	}
	if isLiveShuttingDown(ctx) {
		closeUpstream()
		if finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerProxy, owner, nil); finErr != nil {
			return fmt.Errorf("%w: %w: %w", ErrLiveServerShuttingDown, ErrLiveFinalizeFailed, finErr)
		}
		return ErrLiveServerShuttingDown
	}

	// R8-H1 / R9-H1 / R9-M2 / R11-H1: run bounded ReleaseLiveController (with up to 2 short
	// in-flight retries on transient non-shutdown Redis blips) INSIDE the tracked WS
	// session goroutine (wsInFlight >= 1) so shutdown NEVER strands an untracked async
	// retry goroutine with a record stuck in proxy(owner). Every attempt uses a <=0.7s
	// context that aborts immediately on shutdownCh; combined with session.close (0.2s),
	// finalize budget (1.2s), and usageLogCreateCancelWait (2.0s), worst-case exit stays
	// strictly under Phase 0's 5.0s budget (0.7s + 0.2s + 1.2s + 2.0s = 4.1s).
	var released bool
	var relErr error
	const maxReleaseAttempts = 3
	for attempt := 0; attempt < maxReleaseAttempts; attempt++ {
		if isLiveShuttingDown(ctx) {
			closeUpstream()
			if finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerProxy, owner, relErr); finErr != nil {
				return fmt.Errorf("%w: %w: %w", ErrLiveServerShuttingDown, ErrLiveFinalizeFailed, finErr)
			}
			return ErrLiveServerShuttingDown
		}
		releaseCtx, releaseCancel := liveReleaseContext(ctx)
		released, relErr = store.ReleaseLiveController(releaseCtx, record.CallHash, owner)
		releaseCancel()
		if relErr == nil {
			break
		}
		if isLiveShuttingDown(ctx) || attempt == maxReleaseAttempts-1 {
			break
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-timer.C:
		case <-liveShutdownChannel(ctx):
			timer.Stop()
		}
	}

	wrapFallbackResult := func(shuttingDownBefore bool, finErr error) error {
		if shuttingDownBefore || isLiveShuttingDown(ctx) {
			closeUpstream()
			if finErr != nil {
				return fmt.Errorf("%w: %w: %w", ErrLiveServerShuttingDown, ErrLiveFinalizeFailed, finErr)
			}
			return ErrLiveServerShuttingDown
		}
		if finErr != nil {
			if runErr != nil {
				return fmt.Errorf("%w: %w: %w", runErr, ErrLiveFinalizeFailed, finErr)
			}
			return fmt.Errorf("%w: %w", ErrLiveFinalizeFailed, finErr)
		}
		return runErr
	}

	if relErr != nil {
		// ReleaseLiveController failed across bounded retries: record may still be
		// proxy(owner) OR already pending. Finalize synchronously while still tracked
		// under wsInFlight >= 1, and unconditionally surface any finalize error with
		// ErrLiveFinalizeFailed so finishWSSession() records it atomically if draining (R11-M2).
		shuttingDownBefore := isLiveShuttingDown(ctx) || !trySpawnLiveObserver(ctx, nil)
		if shuttingDownBefore {
			closeUpstream()
		}
		finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerProxy, owner, relErr)
		return wrapFallbackResult(shuttingDownBefore, finErr)
	}

	if !released {
		// R7-H4: ReleaseLiveController returning (false, nil) does NOT prove another peer
		// took over — a go-redis retry after the first Lua already moved proxy(owner)->pending
		// also returns (false, nil). Inspect actual Redis state before deciding.
		checkCtx, cancel := liveReleaseContext(ctx)
		current, getErr := store.GetLiveCall(checkCtx, record.CallHash)
		cancel()
		if getErr != nil {
			if errors.Is(getErr, ErrLiveCallNotFound) {
				if isLiveShuttingDown(ctx) {
					closeUpstream()
					return ErrLiveServerShuttingDown
				}
				return runErr
			}
			shuttingDownBefore := isLiveShuttingDown(ctx) || !trySpawnLiveObserver(ctx, nil)
			if shuttingDownBefore {
				closeUpstream()
			}
			finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerProxy, owner, getErr)
			return wrapFallbackResult(shuttingDownBefore, finErr)
		}
		if liveCallOwnedByPeerOrClosed(current, owner) {
			if isLiveShuttingDown(ctx) {
				closeUpstream()
				return ErrLiveServerShuttingDown
			}
			return runErr
		}
		if current.Controller == LiveControllerProxy && current.ControllerOwner == owner {
			// Still owned by us despite release=false: finalize synchronously instead of
			// spawning an observer that cannot claim proxy(owner).
			shuttingDownBefore := isLiveShuttingDown(ctx) || !trySpawnLiveObserver(ctx, nil)
			if shuttingDownBefore {
				closeUpstream()
			}
			finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerProxy, owner, errors.New("live controller remained owned after release returned false"))
			return wrapFallbackResult(shuttingDownBefore, finErr)
		}
		if current.Controller == LiveControllerClosed && !current.Settled && current.CloseToken != "" {
			// R9-H2 / R10-M2 / R11-M2: an unsettled closed record must be compensated, never ignored.
			finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerProxy, owner, nil)
			return wrapFallbackResult(false, finErr)
		}
		// current.Controller == LiveControllerPending (e.g. go-redis retry): fall through
		// to the exact same gated observer/shutdown-finalize path as released == true.
	}

	// Record is confirmed pending: atomically gate observer spawn under wsDrain.mu.
	if !s.startLiveObserver(ctx, record) {
		closeUpstream()
		if finErr := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerPending, "", nil); finErr != nil {
			return fmt.Errorf("%w: %w: %w", ErrLiveServerShuttingDown, ErrLiveFinalizeFailed, finErr)
		}
		return ErrLiveServerShuttingDown
	}
	return runErr
}

func liveCallOwnedByPeerOrClosed(current *LiveCallRecord, owner string) bool {
	if current == nil {
		return true
	}
	if current.Controller == LiveControllerClosed {
		// R8-H2 / R9-H2: a closed record with CloseToken != "" and Settled == false
		// indicates an unfinished settlement (e.g. a prior close CAS committed on Redis
		// then timed out before releasing the lease / writing usage log). NEVER treat
		// it as cleanly settled regardless of which caller or closeToken inspects it!
		if current.CloseToken != "" && !current.Settled {
			return false
		}
		return true
	}
	if current.Controller == LiveControllerObserver {
		return true
	}
	return current.Controller == LiveControllerProxy && current.ControllerOwner != "" && current.ControllerOwner != owner
}

// finalizeLiveCallOnShutdown closes using a caller-scoped idempotent closeToken
// within a single shared liveShutdownFinalizeBudget (1.2s; 1.2s + 2.0s batcher wait << Phase 0's 5s budget).
// Both Redis and DB writes strictly inherit budgetCtx (never detached 15s windows).
// If CloseLiveCallWithToken commits closed+settled='0' on Redis and loses the reply:
//   - while budgetCtx still has time, an immediate retry re-enters via settled=='0';
//   - if budgetCtx expires, this call surfaces ErrLiveFinalizeFailed AND leaves
//     settled=='0' in Redis so any subsequent caller (even with a different token)
//     can take over idempotent lease release + usage-log persistence until settled=='1' (R8-H2 / R9-H1 / R9-H2).
func (s *OpenAIGatewayService) finalizeLiveCallOnShutdown(
	store LiveCallStore,
	record *LiveCallRecord,
	owner string,
	expectedController string,
	expectedOwner string,
	priorErr error,
) error {
	budgetCtx, budgetCancel := context.WithTimeout(context.Background(), liveShutdownFinalizeBudget)
	defer budgetCancel()

	closeToken := "shutdown:" + owner + ":" + uuid.NewString()
	closed, err := s.tryFinalizeLiveCallWithinBudget(budgetCtx, record, expectedController, expectedOwner, closeToken)
	if err != nil {
		return err
	}
	if closed {
		return nil
	}
	// If expected was pending and CAS missed, check whether record is still proxy(owner)
	// or vice versa (or closed+settled='0') before declaring a clean peer takeover.
	altController, altOwner := LiveControllerPending, ""
	if expectedController == LiveControllerPending {
		altController, altOwner = LiveControllerProxy, owner
	}
	closed, err = s.finalizeLiveCallWithOutcomeContext(budgetCtx, record, altController, altOwner, closeToken, true)
	if err != nil {
		return err
	}
	if closed {
		return nil
	}
	current, getErr := store.GetLiveCall(budgetCtx, record.CallHash)
	if getErr != nil {
		if errors.Is(getErr, ErrLiveCallNotFound) {
			return nil
		}
		if priorErr != nil {
			return errors.Join(priorErr, getErr)
		}
		return getErr
	}
	if liveCallOwnedByPeerOrClosed(current, owner) {
		return nil
	}
	if priorErr != nil {
		return fmt.Errorf("live call remained unclosed or unsettled (controller=%s settled=%v): %w", current.Controller, current.Settled, priorErr)
	}
	return fmt.Errorf("live call remained unclosed or unsettled (controller=%s settled=%v)", current.Controller, current.Settled)
}

func (s *OpenAIGatewayService) tryFinalizeLiveCallWithinBudget(ctx context.Context, record *LiveCallRecord, controller, owner, closeToken string) (bool, error) {
	closed, err := s.finalizeLiveCallWithOutcomeContext(ctx, record, controller, owner, closeToken, true)
	if err == nil || ctx.Err() != nil {
		return closed, err
	}
	// Retry once with the same token if a close or settlement reply was lost.
	retryClosed, retryErr := s.finalizeLiveCallWithOutcomeContext(ctx, record, controller, owner, closeToken, true)
	if retryErr != nil || retryClosed {
		return retryClosed, retryErr
	}
	return closed, err
}

type liveObserverGateKey struct{}
type liveShutdownSignalKey struct{}

// WithLiveObserverGate binds an atomic admission callback (invoked under the
// gateway wsDrain mutex) that runs spawn ONLY while shutdown draining has not
// started, returning false once drain begins (M-2).
func WithLiveObserverGate(ctx context.Context, admit func(spawn func()) bool) context.Context {
	if ctx == nil || admit == nil {
		return ctx
	}
	return context.WithValue(ctx, liveObserverGateKey{}, admit)
}

// WithLiveShutdownSignal binds a broadcast channel that closes immediately when
// gateway shutdown draining begins so in-flight Live handoff Redis calls abort
// promptly within Phase 0's budget (R8-H1).
func WithLiveShutdownSignal(ctx context.Context, ch <-chan struct{}) context.Context {
	if ctx == nil || ch == nil {
		return ctx
	}
	return context.WithValue(ctx, liveShutdownSignalKey{}, ch)
}

func liveShutdownChannel(ctx context.Context) <-chan struct{} {
	if ctx == nil {
		return nil
	}
	if ch, ok := ctx.Value(liveShutdownSignalKey{}).(<-chan struct{}); ok {
		return ch
	}
	return nil
}

func isLiveShuttingDown(ctx context.Context) bool {
	if errors.Is(context.Cause(ctx), ErrLiveServerShuttingDown) {
		return true
	}
	if ch := liveShutdownChannel(ctx); ch != nil {
		select {
		case <-ch:
			return true
		default:
		}
	}
	return false
}

// liveReleaseContext creates a bounded context (liveReleaseOperationTimeout) that
// is independent of non-shutdown client disconnect cancellation (so normal handoff
// can still release the controller) yet cancels immediately if shutdown begins (R8-H1).
func liveReleaseContext(ctx context.Context) (context.Context, context.CancelFunc) {
	opCtx, cancel := context.WithTimeout(context.Background(), liveReleaseOperationTimeout)
	if isLiveShuttingDown(ctx) {
		cancel()
		return opCtx, cancel
	}
	stopAfter := func() bool { return false }
	if ctx != nil && ctx.Err() == nil {
		stopAfter = context.AfterFunc(ctx, func() {
			if errors.Is(context.Cause(ctx), ErrLiveServerShuttingDown) {
				cancel()
			}
		})
	}
	shutdownCh := liveShutdownChannel(ctx)
	var doneWatch chan struct{}
	if shutdownCh != nil {
		doneWatch = make(chan struct{})
		go func() {
			select {
			case <-shutdownCh:
				cancel()
			case <-doneWatch:
			}
		}()
	}
	cleanup := func() {
		stopAfter()
		if doneWatch != nil {
			close(doneWatch)
		}
		cancel()
	}
	return opCtx, cleanup
}

func trySpawnLiveObserver(ctx context.Context, spawn func()) bool {
	if isLiveShuttingDown(ctx) {
		return false
	}
	if ctx != nil {
		if admit, ok := ctx.Value(liveObserverGateKey{}).(func(func()) bool); ok && admit != nil {
			return admit(spawn)
		}
	}
	if spawn != nil {
		spawn()
	}
	return true
}

// ErrLiveServerShuttingDown signals that the gateway process is shutting down
// and an active Live sideband session must finalize synchronously (write usage
// log and release Redis live leases) instead of spawning a background observer (M-2).
var ErrLiveServerShuttingDown = errors.New("live server shutting down")

// ErrLiveFinalizeFailed marks a terminal Live finalization error (Redis close,
// lease release, or usage log persistence failure) so shutdown drain can fail closed (M-2).
var ErrLiveFinalizeFailed = errors.New("live finalize failed")

type liveCallOwnerCloseStore interface {
	CloseLiveCallAsOwner(ctx context.Context, callHash, expectedController, owner string, ttl time.Duration) (bool, error)
}

type liveCallTokenCloseStore interface {
	CloseLiveCallWithToken(ctx context.Context, callHash, expectedController, owner, closeToken string, ttl time.Duration) (bool, error)
	MarkLiveCallSettled(ctx context.Context, callHash, closeToken string) error
}

type liveCallMarkClosedTokenStore interface {
	MarkLiveCallClosedWithToken(ctx context.Context, callHash, closeToken string, ttl time.Duration) (bool, error)
}

// liveSessionEnded 判断控制连接的退出原因是否意味着会话已终结（应 finalize：写
// usage log 并释放租约），而不是可以交给 observer 重连的临时错误。
//
// ErrLiveUnavailable 在控制循环里只会来自租约续租失败。RefreshLiveLease 的 Lua 在
// leaseID 被 GC 后不会重新写入，重连也拿不回并发槽 —— 若按临时错误重试，会话会以
// 约 1 秒一轮的节奏空转到 ExpiresAt，期间持着上游连接却不计入任何并发限制。
func liveSessionEnded(err error) bool {
	return errors.Is(err, ErrLiveCallNotFound) ||
		errors.Is(err, ErrLiveUnavailable) ||
		errors.Is(err, ErrLiveServerShuttingDown) ||
		errors.Is(err, context.DeadlineExceeded)
}

func (s *OpenAIGatewayService) runLiveController(
	ctx context.Context,
	record *LiveCallRecord,
	upstream liveFrameConn,
	errCh <-chan error,
) error {
	refreshTicker := time.NewTicker(liveLeaseRefreshInterval)
	defer refreshTicker.Stop()
	maxTimer := time.NewTimer(time.Until(record.ExpiresAt))
	defer maxTimer.Stop()
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case err := <-errCh:
			return err
		case <-maxTimer.C:
			closeCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			_ = upstream.WriteFrame(closeCtx, coderws.MessageText, []byte(`{"type":"session.close"}`))
			cancel()
			return context.DeadlineExceeded
		case <-refreshTicker.C:
			if !s.refreshLiveLeaseContext(ctx, record) {
				return ErrLiveUnavailable
			}
		}
	}
}

// Observers outlive their creating HTTP request. Keep a separate lifetime for
// each gateway, without retaining retired gateways in the process registry.
type liveObserverGroup struct {
	mu       sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	done     chan struct{}
	watching bool
	active   int
	err      error
}

var liveObserverGroups sync.Map // weak.Pointer[OpenAIGatewayService] -> *liveObserverGroup

func liveObserverGroupValue(value any) *liveObserverGroup {
	group, ok := value.(*liveObserverGroup)
	if !ok || group == nil {
		panic("invalid live observer group in gateway registry")
	}
	return group
}

func (s *OpenAIGatewayService) liveObservers() *liveObserverGroup {
	key := weak.Make(s)
	if g, ok := liveObserverGroups.Load(key); ok {
		return liveObserverGroupValue(g)
	}
	ctx, cancel := context.WithCancel(context.Background())
	group := &liveObserverGroup{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	if g, loaded := liveObserverGroups.LoadOrStore(key, group); loaded {
		cancel()
		return liveObserverGroupValue(g)
	}
	runtime.AddCleanup(s, func(key weak.Pointer[OpenAIGatewayService]) {
		liveObserverGroups.Delete(key)
	}, key)
	return group
}

// stop closes admission under the same lock as Add. Concurrent callers wait
// on the same completion instead of starting a new waiter for each timeout.
func (g *liveObserverGroup) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx.Err() != nil {
		return
	}
	g.cancel()
	go func() { g.wg.Wait(); close(g.done) }()
}

// StopLiveObservers cancels Redis, dial, read and retry waits, then joins the
// observers after their bounded, owner-fenced settlement.
func (s *OpenAIGatewayService) StopLiveObservers(ctx context.Context) error {
	if s == nil {
		return nil
	}
	g := s.liveObservers()
	g.stop()
	select {
	case <-g.done:
		return g.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Both service-stop and blue/green shutdown call drain.Begin. Watch that
// process flag once per active gateway, even for HTTP-created observers that
// have no WebSocket shutdown channel.
func (g *liveObserverGroup) watchDrain() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-g.ctx.Done():
			return
		case <-ticker.C:
			if drain.Draining() {
				g.stop()
				return
			}
			g.mu.Lock()
			if g.active == 0 {
				g.watching = false
				g.mu.Unlock()
				return
			}
			g.mu.Unlock()
		}
	}
}

func (s *OpenAIGatewayService) startLiveObserver(parent context.Context, record *LiveCallRecord) bool {
	g := s.liveObservers()
	started := false
	return trySpawnLiveObserver(parent, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.ctx.Err() != nil || drain.Draining() {
			return
		}
		if !g.watching {
			g.watching = true
			go g.watchDrain()
		}
		g.active++
		g.wg.Add(1)
		started = true
		shutdown := liveShutdownChannel(parent)
		go func() {
			defer g.wg.Done()
			defer func() { g.mu.Lock(); g.active--; g.mu.Unlock() }()
			if shutdown != nil {
				done := make(chan struct{})
				defer close(done)
				go func() {
					select {
					case <-shutdown:
						g.stop()
					case <-done:
					}
				}()
			}
			s.observeLiveCall(record)
		}()
	}) && started
}

func (s *OpenAIGatewayService) observeLiveCall(record *LiveCallRecord) {
	if record == nil {
		return
	}
	store, err := s.liveStore()
	if err != nil {
		return
	}
	owner := uuid.NewString()
	group := s.liveObservers()
	ctx := group.ctx
	claimCtx, cancel := context.WithTimeout(ctx, liveRedisOperationTimeout)
	claimed, claimErr := store.ClaimLiveController(claimCtx, record.CallHash, LiveControllerObserver, owner)
	cancel()
	if !claimed && claimErr == nil {
		return
	}
	// A cancelled claim may have committed. Fence cleanup by the observer's
	// exact owner and never close a proxy that has taken over the session.
	defer func() {
		if ctx.Err() == nil {
			return
		}
		if err := s.finalizeLiveCallOnShutdown(store, record, owner, LiveControllerObserver, owner, nil); err != nil {
			group.mu.Lock()
			group.err = errors.Join(group.err, ErrLiveFinalizeFailed, err)
			group.mu.Unlock()
			logger.LegacyPrintf("service.openai_live", "Live observer shutdown settlement failed: %v", err)
		}
	}()
	if claimErr != nil {
		// store 报错时无法确认控制权归属，不能静默退出：若 claim 实际已生效而
		// observer 消失，租约与 usage log 都会丢。兜底 finalize 是幂等的，即使
		// 控制权在他人手上也只会在到期后落一次库。
		s.finalizeLiveCallAfterExpiry(ctx, record)
		return
	}
	storeErrStreak := 0
	for ctx.Err() == nil {
		readCtx, cancel := context.WithTimeout(ctx, liveRedisOperationTimeout)
		latest, getErr := store.GetLiveCall(readCtx, record.CallHash)
		cancel()
		if getErr != nil {
			// 记录已被清理（closed TTL 到期）不是故障，直接退出。
			if errors.Is(getErr, ErrLiveCallNotFound) {
				return
			}
			// store 抖动不等于控制权被接管：有限次重试；仍失败则按
			// record.ExpiresAt 兜底 finalize，保证 usage log 与租约释放不丢。
			storeErrStreak++
			if storeErrStreak >= liveObserverStoreRetryLimit {
				s.finalizeLiveCallAfterExpiry(ctx, record)
				return
			}
			if !waitLiveObserver(ctx, liveObserverStoreRetryInterval) {
				return
			}
			continue
		}
		storeErrStreak = 0
		record = latest
		if record.Controller != LiveControllerObserver || (record.ControllerOwner != "" && record.ControllerOwner != owner) {
			return
		}
		if !time.Now().Before(record.ExpiresAt) {
			s.finalizeLiveCall(record)
			return
		}
		upstream, dialErr := s.PrepareLiveSidebandDial(ctx, record)(ctx)
		if dialErr != nil {
			if !s.waitForLiveObserverRetry(record) {
				return
			}
			continue
		}
		runErr := s.runLiveObserverConnection(record, upstream)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(runErr, ErrLiveControllerChanged) {
			return
		}
		if liveSessionEnded(runErr) {
			s.finalizeLiveCall(record)
			return
		}
		if !s.waitForLiveObserverRetry(record) {
			return
		}
	}
}

func (s *OpenAIGatewayService) runLiveObserverConnection(record *LiveCallRecord, upstream liveFrameConn) error {
	ctx, cancel := context.WithCancel(s.liveObservers().ctx)
	readerDone := make(chan struct{})
	defer func() {
		cancel()
		closeLiveUpstreamNow(upstream)
		<-readerDone
	}()
	frameCh := make(chan []byte, 1)
	errCh := make(chan error, 1)
	go func() {
		defer close(readerDone)
		for {
			messageType, payload, err := upstream.ReadFrame(ctx)
			if err != nil {
				select {
				case errCh <- liveSidebandReadError(err):
				case <-ctx.Done():
				}
				return
			}
			if messageType == coderws.MessageText {
				select {
				case frameCh <- payload:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	refreshTicker := time.NewTicker(liveLeaseRefreshInterval)
	defer refreshTicker.Stop()
	pollInterval := liveObserverPollInterval
	controllerTicker := time.NewTicker(pollInterval)
	defer controllerTicker.Stop()
	maxTimer := time.NewTimer(time.Until(record.ExpiresAt))
	defer maxTimer.Stop()
	store, _ := s.liveStore()
	for {
		select {
		case payload := <-frameCh:
			eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
			if eventType == "session.closed" || eventType == "session.ended" {
				return ErrLiveCallNotFound
			}
		case err := <-errCh:
			return err
		case <-ctx.Done():
			return ErrLiveServerShuttingDown
		case <-controllerTicker.C:
			readCtx, release := context.WithTimeout(ctx, liveRedisOperationTimeout)
			controller, err := store.GetLiveController(readCtx, record.CallHash)
			release()
			if err != nil {
				return err
			}
			if controller != LiveControllerObserver {
				return ErrLiveControllerChanged
			}
			pollInterval = min(2*pollInterval, time.Second)
			controllerTicker.Reset(pollInterval)
		case <-refreshTicker.C:
			if !s.refreshLiveLeaseContext(ctx, record) {
				return ErrLiveUnavailable
			}
		case <-maxTimer.C:
			closeCtx, closeCancel := context.WithTimeout(ctx, 2*time.Second)
			_ = upstream.WriteFrame(closeCtx, coderws.MessageText, []byte(`{"type":"session.close"}`))
			closeCancel()
			return context.DeadlineExceeded
		}
	}
}

func waitLiveObserver(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

func (s *OpenAIGatewayService) waitForLiveObserverRetry(record *LiveCallRecord) bool {
	ctx := s.liveObservers().ctx
	if !waitLiveObserver(ctx, time.Second) {
		return false
	}
	store, err := s.liveStore()
	if err != nil {
		return false
	}
	readCtx, cancel := context.WithTimeout(ctx, liveRedisOperationTimeout)
	defer cancel()
	controller, getErr := store.GetLiveController(readCtx, record.CallHash)
	if getErr != nil && !errors.Is(getErr, ErrLiveCallNotFound) {
		// store 报错不等于控制权被接管：返回 true 交回 observeLiveCall 循环顶部，
		// 由它对 store 故障做有限次重试与 ExpiresAt 兜底 finalize。在这里返回
		// false 会让 Redis 抖动时会话静默结束、不留记录。
		return true
	}
	// 过期不在此处判定：返回 true 让调用方回到循环顶部的过期分支，由它 finalize
	// （写 usage log + 释放租约）。在这里直接返回 false 会让会话静默结束、不留记录。
	return getErr == nil && controller == LiveControllerObserver
}

// finalizeLiveCallAfterExpiry 是 store 持续报错、observer 无法继续观察时的兜底：
// 等到会话最长时限 ExpiresAt 再 finalize，保证 usage log 与租约释放最迟在会话到期
// 时完成。MarkLiveCallClosed 的 first 语义保证与其他恢复路径不会重复落库。
func (s *OpenAIGatewayService) finalizeLiveCallAfterExpiry(ctx context.Context, record *LiveCallRecord) {
	if record == nil {
		return
	}
	if waitLiveObserver(ctx, time.Until(record.ExpiresAt)) {
		s.finalizeLiveCall(record)
	}
}

// refreshLiveLeaseContext bounds each in-flight lease refresh by
// liveReleaseOperationTimeout (0.7s) AND inherits proxyCtx cancellation so a
// slow Redis refresh during SIGTERM can never push tracked WS exit past Phase 0's
// 5s shutdown budget (R11-H1).
func (s *OpenAIGatewayService) refreshLiveLeaseContext(parent context.Context, record *LiveCallRecord) bool {
	cache, err := s.liveConcurrencyCache()
	if err != nil {
		return false
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, liveReleaseOperationTimeout)
	defer cancel()
	refreshed, err := cache.RefreshLiveLease(ctx, record.AccountID, record.UserID, record.APIKeyID, record.LeaseID)
	return err == nil && refreshed
}

func (s *OpenAIGatewayService) releaseLiveLease(accountID, userID, apiKeyID int64, leaseID string) {
	_ = s.releaseLiveLeaseWithErr(accountID, userID, apiKeyID, leaseID)
}

func (s *OpenAIGatewayService) releaseLiveLeaseWithErr(accountID, userID, apiKeyID int64, leaseID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
	defer cancel()
	return s.releaseLiveLeaseWithErrContext(ctx, accountID, userID, apiKeyID, leaseID)
}

func (s *OpenAIGatewayService) releaseLiveLeaseWithErrContext(ctx context.Context, accountID, userID, apiKeyID int64, leaseID string) error {
	cache, err := s.liveConcurrencyCache()
	if err != nil {
		return nil
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), liveRedisOperationTimeout)
		defer cancel()
	}
	return cache.ReleaseLiveLease(ctx, accountID, userID, apiKeyID, leaseID)
}

func (s *OpenAIGatewayService) finalizeLiveCall(record *LiveCallRecord) {
	_ = s.finalizeLiveCallWithError(record, "", "")
}

func (s *OpenAIGatewayService) finalizeLiveCallWithError(record *LiveCallRecord, expectedController, expectedOwner string) error {
	_, err := s.finalizeLiveCallWithOutcome(record, expectedController, expectedOwner)
	return err
}

func (s *OpenAIGatewayService) finalizeLiveCallWithOutcome(record *LiveCallRecord, expectedController, expectedOwner string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
	defer cancel()
	closeToken := "close:" + uuid.NewString()
	return s.finalizeLiveCallWithOutcomeContext(ctx, record, expectedController, expectedOwner, closeToken, false)
}

func (s *OpenAIGatewayService) finalizeLiveCallWithOutcomeContext(opCtx context.Context, record *LiveCallRecord, expectedController, expectedOwner, closeToken string, strictBudget bool) (bool, error) {
	if record == nil {
		return false, nil
	}
	store, err := s.liveStore()
	if err != nil {
		return false, err
	}
	if opCtx == nil {
		var cancel context.CancelFunc
		opCtx, cancel = context.WithTimeout(context.Background(), liveRedisOperationTimeout)
		defer cancel()
	}
	var first bool
	tokenStore, hasTokenStore := store.(liveCallTokenCloseStore)
	if expectedController != "" {
		if hasTokenStore && closeToken != "" {
			first, err = tokenStore.CloseLiveCallWithToken(opCtx, record.CallHash, expectedController, expectedOwner, closeToken, liveClosedRecordTTL)
		} else if ownerStore, ok := store.(liveCallOwnerCloseStore); ok {
			first, err = ownerStore.CloseLiveCallAsOwner(opCtx, record.CallHash, expectedController, expectedOwner, liveClosedRecordTTL)
		} else {
			first, err = store.MarkLiveCallClosed(opCtx, record.CallHash, liveClosedRecordTTL)
		}
	} else {
		if markTokenStore, ok := store.(liveCallMarkClosedTokenStore); ok && closeToken != "" {
			first, err = markTokenStore.MarkLiveCallClosedWithToken(opCtx, record.CallHash, closeToken, liveClosedRecordTTL)
		} else {
			first, err = store.MarkLiveCallClosed(opCtx, record.CallHash, liveClosedRecordTTL)
		}
	}
	if err != nil {
		return false, fmt.Errorf("mark live call closed: %w", err)
	}
	if !first {
		return false, nil
	}
	var errs []error
	if leaseErr := s.releaseLiveLeaseWithErrContext(opCtx, record.AccountID, record.UserID, record.APIKeyID, record.LeaseID); leaseErr != nil {
		errs = append(errs, fmt.Errorf("release live lease: %w", leaseErr))
	}
	if s.usageLogRepo == nil {
		if len(errs) == 0 && hasTokenStore && closeToken != "" {
			_ = tokenStore.MarkLiveCallSettled(opCtx, record.CallHash, closeToken)
		}
		return true, errors.Join(errs...)
	}
	duration := int(time.Since(record.CreatedAt).Milliseconds())
	if duration < 0 {
		duration = 0
	}
	inboundEndpoint := record.InboundEndpoint
	upstreamEndpoint := "/backend-api/codex/realtime/calls"
	userAgent := record.UserAgent
	ipAddress := record.IPAddress
	billingType := int8(BillingTypeBalance)
	if record.SubscriptionID > 0 {
		billingType = BillingTypeSubscription
	}
	usageLogEntry := &UsageLog{
		UserID:           record.UserID,
		APIKeyID:         record.APIKeyID,
		AccountID:        record.AccountID,
		RequestID:        record.CallHash,
		Model:            record.Model,
		RequestedModel:   record.Model,
		GroupID:          liveOptionalID(record.GroupID),
		SubscriptionID:   liveOptionalID(record.SubscriptionID),
		RateMultiplier:   1,
		BillingType:      billingType,
		RequestType:      RequestTypeLive,
		DurationMs:       &duration,
		UserAgent:        &userAgent,
		IPAddress:        &ipAddress,
		InboundEndpoint:  &inboundEndpoint,
		UpstreamEndpoint: &upstreamEndpoint,
		CreatedAt:        record.CreatedAt,
	}
	// TODO(billing): Live 会话目前不计费：TotalCost/ActualCost 恒为 0，完全绕过
	// recordUsageCore/applyUsageBilling，余额模式下极低余额也能反复开启最长
	// liveMaxSessionDuration 的会话。若确认按时长计费，应在此接入计费管道；
	// 若确认有意免费，删除本注释即可（零值行为由
	// TestFinalizeLiveCallIsIdempotentAndWritesZeroUsage 锁定）。
	//
	// 这是该会话唯一一次落库机会（MarkLiveCallClosed/CloseLiveCallWithToken 已标记 first），失败即永久
	// 丢失，因此走带日志与同步兜底的写入；停机路径严格使用 writeUsageLogWithBoundedContext
	// 遵守 2.5s budgetCtx，绝不剥离 deadline 扩大到 15s 拖垮 Phase 0 的 5s 预算（R9-H1）。
	var logErr error
	if strictBudget {
		logErr = writeUsageLogWithBoundedContext(opCtx, s.usageLogRepo, usageLogEntry, "service.openai_live")
	} else {
		logErr = writeUsageLogBestEffortWithErr(opCtx, s.usageLogRepo, usageLogEntry, "service.openai_live")
	}
	if logErr != nil {
		errs = append(errs, fmt.Errorf("persist live usage log: %w", logErr))
	}
	if len(errs) == 0 && hasTokenStore && closeToken != "" {
		_ = tokenStore.MarkLiveCallSettled(opCtx, record.CallHash, closeToken)
	}
	return true, errors.Join(errs...)
}
