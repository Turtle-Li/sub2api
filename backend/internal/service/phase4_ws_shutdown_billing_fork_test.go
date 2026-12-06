package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type phase4ShutdownImageUpstreamConn struct {
	mu           sync.Mutex
	events       [][]byte
	idx          int
	closed       bool
	closeCh      chan struct{}
	imageSentCh  chan struct{}
	imageSentHit bool
}

func (c *phase4ShutdownImageUpstreamConn) WriteJSON(context.Context, any) error { return nil }
func (c *phase4ShutdownImageUpstreamConn) Ping(context.Context) error           { return nil }
func (c *phase4ShutdownImageUpstreamConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.closeCh)
	}
	return nil
}

func (c *phase4ShutdownImageUpstreamConn) ReadMessage(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	if c.idx < len(c.events) {
		msg := c.events[c.idx]
		c.idx++
		isLast := c.idx == len(c.events)
		if isLast && !c.imageSentHit && c.imageSentCh != nil {
			c.imageSentHit = true
			close(c.imageSentCh)
		}
		c.mu.Unlock()
		return msg, nil
	}
	c.mu.Unlock()
	// Hold open after delivering the image (terminal response.completed has NOT arrived yet).
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closeCh:
		return nil, context.Canceled
	}
}

// TestPhase4_R5H1_ResponsesPooledWSShutdownPreservesDeliveredImageBilling verifies that
// when SIGTERM cancels an in-flight pooled Responses WebSocket turn AFTER
// response.output_item.done delivered a generated image but BEFORE response.completed
// arrives, ProxyResponsesWebSocketFromClient still surfaces a non-nil, idempotently
// billable OpenAIForwardResult (ImageCount=1, non-empty RequestID) to hooks.AfterTurn
// and exits well within Phase 0's shutdown budget.
func TestPhase4_R5H1_ResponsesPooledWSShutdownPreservesDeliveredImageBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
	cfg.Gateway.OpenAIWS.MinIdlePerAccount = 0
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 10
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3

	upstream := &phase4ShutdownImageUpstreamConn{
		closeCh:     make(chan struct{}),
		imageSentCh: make(chan struct{}),
		events: [][]byte{
			[]byte(`{"type":"response.created","response":{"id":"resp_img_shutdown_1","model":"gpt-5.1"}}`),
			[]byte(`{"type":"response.output_item.done","item":{"id":"ig_shutdown_1","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/+=="}}`),
		},
	}
	pool := newOpenAIWSConnPool(cfg)
	pool.setClientDialerForTest(&openAIWSSingleConnDialer{conn: upstream})

	svc := &OpenAIGatewayService{
		cfg:              cfg,
		httpUpstream:     &httpUpstreamRecorder{},
		cache:            &stubGatewayCache{},
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
		toolCorrector:    NewCodexToolCorrector(),
		openaiWSPool:     pool,
	}
	account := &Account{
		ID:          214,
		Name:        "openai-r5h1-image-shutdown",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test"},
		Extra:       map[string]any{"responses_websockets_v2_enabled": true},
	}

	type afterTurnCall struct {
		result *OpenAIForwardResult
		err    error
	}
	afterTurnCh := make(chan afterTurnCall, 2)
	hooks := &OpenAIWSIngressHooks{
		AfterTurn: func(_ int, result *OpenAIForwardResult, turnErr error) {
			afterTurnCh <- afterTurnCall{result: result, err: turnErr}
		},
	}

	serverErrCh := make(chan error, 1)
	triggerShutdownCh := make(chan func(), 1)
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			serverErrCh <- err
			return
		}
		defer func() { _ = conn.CloseNow() }()

		wsCtx, cancelWS := context.WithCancelCause(r.Context())
		defer cancelWS(nil)
		triggerShutdownCh <- func() {
			_ = conn.CloseNow()
			cancelWS(ErrOpenAIWSServerShuttingDown)
		}

		rec := httptest.NewRecorder()
		ginCtx, _ := gin.CreateTestContext(rec)
		req := r.Clone(wsCtx)
		req.Header = req.Header.Clone()
		req.Header.Set("User-Agent", "unit-test-agent/1.0")
		ginCtx.Request = req

		_, firstMessage, readErr := ReadOpenAIWSClientMessage(wsCtx, conn, 3*time.Second, coderws.StatusPolicyViolation, "missing first")
		if readErr != nil {
			serverErrCh <- readErr
			return
		}
		serverErrCh <- svc.ProxyResponsesWebSocketFromClient(wsCtx, ginCtx, conn, account, "sk-test", firstMessage, hooks)
	}))
	defer wsServer.Close()

	clientConn, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = clientConn.CloseNow() }()

	triggerShutdown := <-triggerShutdownCh
	require.NoError(t, clientConn.Write(context.Background(), coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"draw a cat"}`)))

	// Wait until the client receives BOTH response.created and the delivered image item.
	readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer readCancel()
	_, msg1, err := clientConn.Read(readCtx)
	require.NoError(t, err)
	require.Contains(t, string(msg1), "response.created")
	_, msg2, err := clientConn.Read(readCtx)
	require.NoError(t, err)
	require.Contains(t, string(msg2), "image_generation_call")

	// Trigger SIGTERM shutdown while upstream is STILL silent (response.completed never arrives).
	start := time.Now()
	triggerShutdown()

	select {
	case err := <-serverErrCh:
		require.Error(t, err)
		require.Less(t, time.Since(start), 500*time.Millisecond, "shutdown must abort promptly within Phase 0 budget")
	case <-time.After(2 * time.Second):
		t.Fatal("ProxyResponsesWebSocketFromClient did not abort promptly on shutdown")
	}

	select {
	case call := <-afterTurnCh:
		require.NotNil(t, call.result, "R5-H1: AfterTurn MUST receive non-nil partial image result on shutdown cancellation")
		require.Equal(t, 1, call.result.ImageCount, "R5-H1: delivered image count must be preserved for mandatory billing")
		require.Equal(t, "resp_img_shutdown_1", call.result.RequestID, "R5-H1: stable idempotent RequestID must be preserved")
		require.True(t, errors.Is(call.err, context.Canceled) || call.err != nil)
	case <-time.After(time.Second):
		t.Fatal("R5-H1: hooks.AfterTurn was never invoked with delivered image result")
	}
}

type phase4GatedImageUpstreamConn struct {
	mu          sync.Mutex
	events      [][]byte
	idx         int
	gateBefore  int
	gateCh      chan struct{}
	closed      bool
	closeCh     chan struct{}
	afterSentCh chan struct{}
}

func (c *phase4GatedImageUpstreamConn) WriteJSON(context.Context, any) error { return nil }
func (c *phase4GatedImageUpstreamConn) Ping(context.Context) error           { return nil }
func (c *phase4GatedImageUpstreamConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.closeCh)
	}
	return nil
}

func (c *phase4GatedImageUpstreamConn) ReadMessage(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	idx := c.idx
	gate := c.gateCh
	gateIdx := c.gateBefore
	c.mu.Unlock()

	if gate != nil && idx == gateIdx {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.closeCh:
			return nil, context.Canceled
		}
	}

	c.mu.Lock()
	if c.idx < len(c.events) {
		msg := c.events[c.idx]
		c.idx++
		doneAll := c.idx == len(c.events)
		afterSent := c.afterSentCh
		c.mu.Unlock()
		if doneAll && afterSent != nil {
			select {
			case <-afterSent:
			default:
				close(afterSent)
			}
		}
		return msg, nil
	}
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closeCh:
		return nil, context.Canceled
	}
}

// TestPhase4_R5H1_UndeliveredImageAfterClientDisconnectIsNotBilled verifies that
// images emitted by upstream after the downstream client already disconnected (or
// whose writeClientMessage fails) are NEVER counted into partial shutdown billing.
func TestPhase4_R5H1_UndeliveredImageAfterClientDisconnectIsNotBilled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 10
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3

	releaseImage := make(chan struct{})
	imageEmitted := make(chan struct{})
	upstream := &phase4GatedImageUpstreamConn{
		closeCh:     make(chan struct{}),
		gateBefore:  1,
		gateCh:      releaseImage,
		afterSentCh: imageEmitted,
		events: [][]byte{
			[]byte(`{"type":"response.created","response":{"id":"resp_img_undelivered_1","model":"gpt-5.1"}}`),
			// First post-disconnect delta triggers writeClientMessage failure -> sets clientDisconnected=true;
			// subsequent image output arrives after clientDisconnected=true and must NEVER be billed.
			[]byte(`{"type":"response.output_text.delta","delta":"trigger-disconnect-1"}`),
			[]byte(`{"type":"response.output_text.delta","delta":"trigger-disconnect-2"}`),
			[]byte(`{"type":"response.output_item.done","item":{"id":"ig_undelivered_1","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/+=="}}`),
		},
	}
	pool := newOpenAIWSConnPool(cfg)
	pool.setClientDialerForTest(&openAIWSSingleConnDialer{conn: upstream})

	svc := &OpenAIGatewayService{
		cfg:              cfg,
		httpUpstream:     &httpUpstreamRecorder{},
		cache:            &stubGatewayCache{},
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
		toolCorrector:    NewCodexToolCorrector(),
		openaiWSPool:     pool,
	}
	account := &Account{
		ID:          215,
		Name:        "openai-r5h1-undelivered",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test"},
		Extra:       map[string]any{"responses_websockets_v2_enabled": true},
	}

	type afterTurnCall struct {
		result *OpenAIForwardResult
		err    error
	}
	afterTurnCh := make(chan afterTurnCall, 2)
	hooks := &OpenAIWSIngressHooks{
		AfterTurn: func(_ int, result *OpenAIForwardResult, turnErr error) {
			afterTurnCh <- afterTurnCall{result: result, err: turnErr}
		},
	}

	serverErrCh := make(chan error, 1)
	closeServerDownstreamCh := make(chan func(), 1)
	triggerShutdownCh := make(chan func(), 1)
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			serverErrCh <- err
			return
		}
		defer func() { _ = conn.CloseNow() }()

		wsCtx, cancelWS := context.WithCancelCause(r.Context())
		defer cancelWS(nil)
		closeServerDownstreamCh <- func() {
			_ = conn.CloseNow()
		}
		triggerShutdownCh <- func() {
			_ = conn.CloseNow()
			cancelWS(ErrOpenAIWSServerShuttingDown)
		}

		rec := httptest.NewRecorder()
		ginCtx, _ := gin.CreateTestContext(rec)
		req := r.Clone(wsCtx)
		req.Header = req.Header.Clone()
		req.Header.Set("User-Agent", "unit-test-agent/1.0")
		ginCtx.Request = req

		_, firstMessage, readErr := ReadOpenAIWSClientMessage(wsCtx, conn, 3*time.Second, coderws.StatusPolicyViolation, "missing first")
		if readErr != nil {
			serverErrCh <- readErr
			return
		}
		serverErrCh <- svc.ProxyResponsesWebSocketFromClient(wsCtx, ginCtx, conn, account, "sk-test", firstMessage, hooks)
	}))
	defer wsServer.Close()

	clientConn, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
	require.NoError(t, err)

	closeServerDownstream := <-closeServerDownstreamCh
	triggerShutdown := <-triggerShutdownCh
	require.NoError(t, clientConn.Write(context.Background(), coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"draw a dog"}`)))

	readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer readCancel()
	_, msg1, err := clientConn.Read(readCtx)
	require.NoError(t, err)
	require.Contains(t, string(msg1), "response.created")

	// Deterministically break the downstream transport BEFORE upstream emits the image frame
	// (avoids loopback kernel send-buffer buffering hiding the first post-FIN write).
	_ = clientConn.CloseNow()
	closeServerDownstream()

	// Now let upstream emit deltas (marking clientDisconnected=true) and the image frame, then shut down.
	close(releaseImage)
	<-imageEmitted
	time.Sleep(40 * time.Millisecond)
	triggerShutdown()

	select {
	case <-serverErrCh:
	case <-time.After(2 * time.Second):
		t.Fatal("ProxyResponsesWebSocketFromClient did not exit on shutdown")
	}

	select {
	case call := <-afterTurnCh:
		if call.result != nil {
			require.Zero(t, call.result.ImageCount, "R5-H1: undelivered image after client disconnect must NOT be billed")
		}
	case <-time.After(150 * time.Millisecond):
		// Not invoking AfterTurn for an undelivered image is also valid (zero charge).
	}
}

// TestPhase4_R5H1_MissingResponseIDUsesDistinctUUIDAcrossSessions verifies that when
// upstream delivers an image without emitting response.created (responseID==""),
// independent sessions/pools generate distinct globally unique UUID fallback RequestIDs
// instead of colliding process-local "ws-img-oa_ws_<acc>_1-1" strings.
func TestPhase4_R5H1_MissingResponseIDUsesDistinctUUIDAcrossSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)

	runOnce := func() string {
		cfg := &config.Config{}
		cfg.Security.URLAllowlist.Enabled = false
		cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		cfg.Gateway.OpenAIWS.Enabled = true
		cfg.Gateway.OpenAIWS.OAuthEnabled = true
		cfg.Gateway.OpenAIWS.APIKeyEnabled = true
		cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
		cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
		cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
		cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 10
		cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3

		upstream := &phase4ShutdownImageUpstreamConn{
			closeCh:     make(chan struct{}),
			imageSentCh: make(chan struct{}),
			events: [][]byte{
				// Deliberately omit response.created so responseID stays empty.
				[]byte(`{"type":"response.output_item.done","item":{"id":"ig_no_respid","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/+=="}}`),
			},
		}
		pool := newOpenAIWSConnPool(cfg)
		pool.setClientDialerForTest(&openAIWSSingleConnDialer{conn: upstream})

		svc := &OpenAIGatewayService{
			cfg:              cfg,
			httpUpstream:     &httpUpstreamRecorder{},
			cache:            &stubGatewayCache{},
			openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
			toolCorrector:    NewCodexToolCorrector(),
			openaiWSPool:     pool,
		}
		account := &Account{
			ID:          216,
			Name:        "openai-r5h1-uuid",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"responses_websockets_v2_enabled": true},
		}

		afterTurnCh := make(chan *OpenAIForwardResult, 2)
		hooks := &OpenAIWSIngressHooks{
			AfterTurn: func(_ int, result *OpenAIForwardResult, _ error) {
				afterTurnCh <- result
			},
		}
		serverErrCh := make(chan error, 1)
		triggerShutdownCh := make(chan func(), 1)
		wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				serverErrCh <- err
				return
			}
			defer func() { _ = conn.CloseNow() }()

			wsCtx, cancelWS := context.WithCancelCause(r.Context())
			defer cancelWS(nil)
			triggerShutdownCh <- func() {
				cancelWS(ErrOpenAIWSServerShuttingDown)
				_ = conn.CloseNow()
			}

			rec := httptest.NewRecorder()
			ginCtx, _ := gin.CreateTestContext(rec)
			req := r.Clone(wsCtx)
			req.Header = req.Header.Clone()
			req.Header.Set("User-Agent", "unit-test-agent/1.0")
			ginCtx.Request = req

			_, firstMessage, readErr := ReadOpenAIWSClientMessage(wsCtx, conn, 3*time.Second, coderws.StatusPolicyViolation, "missing first")
			if readErr != nil {
				serverErrCh <- readErr
				return
			}
			serverErrCh <- svc.ProxyResponsesWebSocketFromClient(wsCtx, ginCtx, conn, account, "sk-test", firstMessage, hooks)
		}))
		defer wsServer.Close()

		clientConn, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
		require.NoError(t, err)
		defer func() { _ = clientConn.CloseNow() }()

		triggerShutdown := <-triggerShutdownCh
		require.NoError(t, clientConn.Write(context.Background(), coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"draw a bird"}`)))

		readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer readCancel()
		_, msg, err := clientConn.Read(readCtx)
		require.NoError(t, err)
		require.Contains(t, string(msg), "image_generation_call")

		triggerShutdown()
		<-serverErrCh

		select {
		case res := <-afterTurnCh:
			require.NotNil(t, res)
			require.Equal(t, 1, res.ImageCount)
			require.True(t, strings.HasPrefix(res.RequestID, "ws-img-"), "expected ws-img- UUID prefix, got %q", res.RequestID)
			require.NotContains(t, res.RequestID, "oa_ws_", "fallback RequestID must NOT use colliding pool-local ConnID")
			return res.RequestID
		case <-time.After(time.Second):
			t.Fatal("AfterTurn was not invoked")
			return ""
		}
	}

	id1 := runOnce()
	id2 := runOnce()
	require.NotEqual(t, id1, id2, "R5-H1: fallback RequestIDs across independent pools/processes must never collide")
}

// TestPhase4_R7H1_TerminalResponseCompletedUsesDeliveredImagesAndTurnUUID verifies both
// terminal-path fixes from R7-H1:
//  1. When the client disconnected before an image item and upstream still emits
//     response.completed, terminal settlement MUST use deliveredImageCounter (ImageCount=0).
//  2. When upstream emits response.completed with an empty response.id, terminal settlement
//     assigns a per-logical-turn UUID RequestID (never colliding across turns) while keeping
//     ResponseID empty so synthetic IDs never leak into previous_response_id.
func TestPhase4_R7H1_TerminalResponseCompletedUsesDeliveredImagesAndTurnUUID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("terminal response.completed after client disconnect bills zero undelivered images", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Security.URLAllowlist.Enabled = false
		cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		cfg.Gateway.OpenAIWS.Enabled = true
		cfg.Gateway.OpenAIWS.OAuthEnabled = true
		cfg.Gateway.OpenAIWS.APIKeyEnabled = true
		cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
		cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
		cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
		cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 10
		cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3

		releasePostDisconnect := make(chan struct{})
		upstream := &phase4GatedImageUpstreamConn{
			closeCh:    make(chan struct{}),
			gateBefore: 1,
			gateCh:     releasePostDisconnect,
			events: [][]byte{
				[]byte(`{"type":"response.created","response":{"id":"resp_term_undelivered","model":"gpt-5.1"}}`),
				[]byte(`{"type":"response.output_text.delta","delta":"trigger-disconnect"}`),
				[]byte(`{"type":"response.output_item.done","item":{"id":"ig_term_undeliv","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/+=="}}`),
				[]byte(`{"type":"response.completed","response":{"id":"resp_term_undelivered","model":"gpt-5.1","output":[{"id":"ig_term_undeliv","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/+=="}],"usage":{"input_tokens":10,"output_tokens":5}}}`),
			},
		}
		pool := newOpenAIWSConnPool(cfg)
		pool.setClientDialerForTest(&openAIWSSingleConnDialer{conn: upstream})

		svc := &OpenAIGatewayService{
			cfg:              cfg,
			httpUpstream:     &httpUpstreamRecorder{},
			cache:            &stubGatewayCache{},
			openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
			toolCorrector:    NewCodexToolCorrector(),
			openaiWSPool:     pool,
		}
		account := &Account{
			ID:          217,
			Name:        "openai-r7h1-terminal-undelivered",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"responses_websockets_v2_enabled": true},
		}

		afterTurnCh := make(chan *OpenAIForwardResult, 2)
		hooks := &OpenAIWSIngressHooks{
			AfterTurn: func(_ int, result *OpenAIForwardResult, _ error) {
				afterTurnCh <- result
			},
		}

		serverErrCh := make(chan error, 1)
		closeServerDownstreamCh := make(chan func(), 1)
		wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				serverErrCh <- err
				return
			}
			defer func() { _ = conn.CloseNow() }()
			closeServerDownstreamCh <- func() { _ = conn.CloseNow() }

			rec := httptest.NewRecorder()
			ginCtx, _ := gin.CreateTestContext(rec)
			req := r.Clone(r.Context())
			req.Header = req.Header.Clone()
			req.Header.Set("User-Agent", "unit-test-agent/1.0")
			ginCtx.Request = req

			_, firstMessage, readErr := ReadOpenAIWSClientMessage(r.Context(), conn, 3*time.Second, coderws.StatusPolicyViolation, "missing first")
			if readErr != nil {
				serverErrCh <- readErr
				return
			}
			serverErrCh <- svc.ProxyResponsesWebSocketFromClient(r.Context(), ginCtx, conn, account, "sk-test", firstMessage, hooks)
		}))
		defer wsServer.Close()

		clientConn, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
		require.NoError(t, err)
		closeServerDownstream := <-closeServerDownstreamCh

		require.NoError(t, clientConn.Write(context.Background(), coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"draw a fox"}`)))
		readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer readCancel()
		_, msg1, err := clientConn.Read(readCtx)
		require.NoError(t, err)
		require.Contains(t, string(msg1), "response.created")

		// Break downstream BEFORE upstream emits image and response.completed.
		_ = clientConn.CloseNow()
		closeServerDownstream()
		close(releasePostDisconnect)

		select {
		case res := <-afterTurnCh:
			require.NotNil(t, res)
			require.Zero(t, res.ImageCount, "R7-H1: terminal response.completed must NOT bill images undelivered after client disconnect")
			require.Empty(t, res.ImageOutputSizes)
			require.Equal(t, "resp_term_undelivered", res.RequestID)
		case <-time.After(2 * time.Second):
			t.Fatal("AfterTurn was not invoked on terminal response.completed")
		}
		<-serverErrCh
	})

	t.Run("terminal response.completed without response.id assigns distinct per-turn UUID and keeps ResponseID empty", func(t *testing.T) {
		runTerminalNoID := func() *OpenAIForwardResult {
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.Enabled = false
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.OAuthEnabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
			cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
			cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
			cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
			cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 10
			cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3

			upstream := &phase4ShutdownImageUpstreamConn{
				closeCh: make(chan struct{}),
				events: [][]byte{
					[]byte(`{"type":"response.completed","response":{"model":"gpt-5.1","output":[{"id":"ig_term_noid","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/+=="}],"usage":{"input_tokens":8,"output_tokens":4}}}`),
				},
			}
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(&openAIWSSingleConnDialer{conn: upstream})

			svc := &OpenAIGatewayService{
				cfg:              cfg,
				httpUpstream:     &httpUpstreamRecorder{},
				cache:            &stubGatewayCache{},
				openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
				toolCorrector:    NewCodexToolCorrector(),
				openaiWSPool:     pool,
			}
			account := &Account{
				ID:          218,
				Name:        "openai-r7h1-terminal-noid",
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Credentials: map[string]any{"api_key": "sk-test"},
				Extra:       map[string]any{"responses_websockets_v2_enabled": true},
			}

			afterTurnCh := make(chan *OpenAIForwardResult, 2)
			hooks := &OpenAIWSIngressHooks{
				AfterTurn: func(_ int, result *OpenAIForwardResult, _ error) {
					afterTurnCh <- result
				},
			}
			wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				defer func() { _ = conn.CloseNow() }()

				rec := httptest.NewRecorder()
				ginCtx, _ := gin.CreateTestContext(rec)
				req := r.Clone(r.Context())
				req.Header = req.Header.Clone()
				req.Header.Set("User-Agent", "unit-test-agent/1.0")
				ginCtx.Request = req

				_, firstMessage, readErr := ReadOpenAIWSClientMessage(r.Context(), conn, 3*time.Second, coderws.StatusPolicyViolation, "missing first")
				if readErr != nil {
					return
				}
				_ = svc.ProxyResponsesWebSocketFromClient(r.Context(), ginCtx, conn, account, "sk-test", firstMessage, hooks)
			}))
			defer wsServer.Close()

			clientConn, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
			require.NoError(t, err)
			defer func() { _ = clientConn.CloseNow() }()

			require.NoError(t, clientConn.Write(context.Background(), coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"draw"}`)))
			readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer readCancel()
			_, msg, err := clientConn.Read(readCtx)
			require.NoError(t, err)
			require.Contains(t, string(msg), "response.completed")
			_ = clientConn.Close(coderws.StatusNormalClosure, "")

			select {
			case res := <-afterTurnCh:
				require.NotNil(t, res)
				return res
			case <-time.After(2 * time.Second):
				t.Fatal("AfterTurn was not invoked")
				return nil
			}
		}

		res1 := runTerminalNoID()
		res2 := runTerminalNoID()
		require.Equal(t, 1, res1.ImageCount)
		require.Equal(t, 1, res2.ImageCount)
		require.Empty(t, res1.ResponseID, "R7-H1: synthetic fallback ID must not populate upstream ResponseID")
		require.True(t, strings.HasPrefix(res1.RequestID, "ws-img-"))
		require.True(t, strings.HasPrefix(res2.RequestID, "ws-img-"))
		require.NotEqual(t, res1.RequestID, res2.RequestID, "R7-H1: terminal turns without response.id must get unique UUID RequestIDs")
	})

	t.Run("R8-L1 same WS connection multi-turn without response.id assigns distinct UUID per turn without polluting previous_response_id", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Security.URLAllowlist.Enabled = false
		cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		cfg.Gateway.OpenAIWS.Enabled = true
		cfg.Gateway.OpenAIWS.OAuthEnabled = true
		cfg.Gateway.OpenAIWS.APIKeyEnabled = true
		cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
		cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
		cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
		cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 10
		cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3

		upstream := &phase4ShutdownImageUpstreamConn{
			closeCh: make(chan struct{}),
			events: [][]byte{
				[]byte(`{"type":"response.completed","response":{"model":"gpt-5.1","output":[{"id":"ig_multi_1","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/+=="}],"usage":{"input_tokens":5,"output_tokens":3}}}`),
				[]byte(`{"type":"response.completed","response":{"model":"gpt-5.1","output":[{"id":"ig_multi_2","type":"image_generation_call","status":"completed","result":"iVBORw0KGgoAAAANSUhEUg/++="}],"usage":{"input_tokens":6,"output_tokens":4}}}`),
			},
		}
		pool := newOpenAIWSConnPool(cfg)
		pool.setClientDialerForTest(&openAIWSSingleConnDialer{conn: upstream})

		svc := &OpenAIGatewayService{
			cfg:              cfg,
			httpUpstream:     &httpUpstreamRecorder{},
			cache:            &stubGatewayCache{},
			openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
			toolCorrector:    NewCodexToolCorrector(),
			openaiWSPool:     pool,
		}
		account := &Account{
			ID:          219,
			Name:        "openai-r8l1-multiturn-noid",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"responses_websockets_v2_enabled": true},
		}

		afterTurnCh := make(chan *OpenAIForwardResult, 4)
		hooks := &OpenAIWSIngressHooks{
			AfterTurn: func(_ int, result *OpenAIForwardResult, _ error) {
				afterTurnCh <- result
			},
		}
		wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()

			rec := httptest.NewRecorder()
			ginCtx, _ := gin.CreateTestContext(rec)
			req := r.Clone(r.Context())
			req.Header = req.Header.Clone()
			req.Header.Set("User-Agent", "unit-test-agent/1.0")
			ginCtx.Request = req

			_, firstMessage, readErr := ReadOpenAIWSClientMessage(r.Context(), conn, 3*time.Second, coderws.StatusPolicyViolation, "missing first")
			if readErr != nil {
				return
			}
			_ = svc.ProxyResponsesWebSocketFromClient(r.Context(), ginCtx, conn, account, "sk-test", firstMessage, hooks)
		}))
		defer wsServer.Close()

		clientConn, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
		require.NoError(t, err)
		defer func() { _ = clientConn.CloseNow() }()

		readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer readCancel()

		// Turn 1 on same WS connection
		require.NoError(t, clientConn.Write(readCtx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"turn 1"}`)))
		_, msg1, err := clientConn.Read(readCtx)
		require.NoError(t, err)
		require.Contains(t, string(msg1), "ig_multi_1")

		// Turn 2 on the SAME WS connection
		require.NoError(t, clientConn.Write(readCtx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"turn 2"}`)))
		_, msg2, err := clientConn.Read(readCtx)
		require.NoError(t, err)
		require.Contains(t, string(msg2), "ig_multi_2")
		_ = clientConn.Close(coderws.StatusNormalClosure, "")

		var results []*OpenAIForwardResult
		for range 2 {
			select {
			case res := <-afterTurnCh:
				require.NotNil(t, res)
				results = append(results, res)
			case <-time.After(2 * time.Second):
				t.Fatal("expected 2 AfterTurn calls on multi-turn WS connection")
			}
		}
		require.Empty(t, results[0].ResponseID)
		require.Empty(t, results[1].ResponseID)
		require.True(t, strings.HasPrefix(results[0].RequestID, "ws-img-"))
		require.True(t, strings.HasPrefix(results[1].RequestID, "ws-img-"))
		require.NotEqual(t, results[0].RequestID, results[1].RequestID, "R8-L1: same-connection multi-turn without response.id must get distinct UUIDs")
	})
}
