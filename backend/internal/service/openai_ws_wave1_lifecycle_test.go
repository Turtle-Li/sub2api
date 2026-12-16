package service

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type wave1ReadProbe struct {
	io.Reader
	reads, foreign atomic.Int32
}

func (p *wave1ReadProbe) Read(b []byte) (int, error) {
	p.reads.Add(1)
	var pcs [32]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "(*OpenAIWSClientSession).read") {
			break
		}
		if !more {
			p.foreign.Add(1)
			break
		}
	}
	return p.Reader.Read(b)
}

// This write gate models a socket write that cannot make progress, without
// depending on the kernel's buffer size or the scheduler's timing.
type wave1BackpressuredConn struct {
	net.Conn
	started, closed chan struct{}
	start, close    sync.Once
}

func (c *wave1BackpressuredConn) Write([]byte) (int, error) {
	c.start.Do(func() { close(c.started) })
	<-c.closed
	return 0, net.ErrClosed
}

func (c *wave1BackpressuredConn) Close() error {
	c.close.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

type wave1Hijacker struct {
	http.ResponseWriter
	transport *OpenAIWSClientTransport
	probe     *wave1ReadProbe
	block     *wave1BackpressuredConn
}

func (w *wave1Hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	reader := io.Reader(rw.Reader)
	if w.probe != nil {
		w.probe.Reader = reader
		reader = w.probe
	}
	if w.block != nil {
		w.block.Conn = conn
		conn = w.block
		rw.Writer = bufio.NewWriter(conn)
	}
	w.transport = NewOpenAIWSClientTransport(conn, reader)
	return w.transport, bufio.NewReadWriter(bufio.NewReader(w.transport), rw.Writer), nil
}

func newWave1SessionPair(t *testing.T, probe *wave1ReadProbe, block *wave1BackpressuredConn) (*OpenAIWSClientSession, *coderws.Conn) {
	t.Helper()
	accepted := make(chan *OpenAIWSClientSession, 1)
	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hijacker := &wave1Hijacker{ResponseWriter: w, probe: probe, block: block}
		conn, err := coderws.Accept(hijacker, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		conn.SetReadLimit(openAIWSClientQueueBytes)
		accepted <- NewOpenAIWSClientSession(conn, hijacker.transport, openAIWSClientQueueBytes)
	}))
	t.Cleanup(testServer.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(testServer.URL, "http"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.CloseNow() })
	session := wave1Receive(t, accepted, time.Second)
	t.Cleanup(session.CloseAndJoin)
	return session, client
}

func wave1Receive[T any](t *testing.T, ch <-chan T, timeout time.Duration) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for %T", ch)
		var zero T
		return zero
	}
}

func TestWave1ClientSession_ResidentReaderFIFOAndPeerPriority(t *testing.T) {
	probe := &wave1ReadProbe{}
	s, client := newWave1SessionPair(t, probe, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	for _, msg := range []string{"turn 1", "turn 2", "turn 3"} {
		require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(msg)))
	}
	require.Same(t, s, NewOpenAIWSClientSession(s.conn, nil, 0), "another attempt must not create a reader")
	require.Same(t, s, LookupOpenAIWSClientSession(s.conn))
	for _, want := range []string{"turn 1", "turn 2", "turn 3"} {
		mt, data, err := s.Next(ctx)
		require.NoError(t, err)
		require.Equal(t, coderws.MessageText, mt)
		require.Equal(t, want, string(data))
	}

	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte("must never start")))
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.count == 1
	}, time.Second, time.Millisecond)
	require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
	wave1Receive(t, s.PeerDone(), time.Second)
	require.Error(t, s.PeerErr())
	_, payload, err := s.Next(ctx)
	require.Error(t, err)
	require.Nil(t, payload)
	s.CloseAndJoin()
	wave1Receive(t, s.readDone, time.Second)
	require.Nil(t, LookupOpenAIWSClientSession(s.conn))
	require.Positive(t, probe.reads.Load())
	require.Zero(t, probe.foreign.Load(), "only the resident reader may read client frames")
}

func TestWave1ClientSession_QueueOverflowClosesAndSignals(t *testing.T) {
	for _, bound := range []string{"frames", "bytes"} {
		t.Run(bound, func(t *testing.T) {
			s, client := newWave1SessionPair(t, nil, nil)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			limit := openAIWSClientQueueFrames
			if bound == "bytes" {
				s.mu.Lock()
				s.maxBytes = 4
				s.mu.Unlock()
				limit = 1 // the first legal message can use the entire byte budget
			}
			for i := 0; i <= limit; i++ {
				require.NoError(t, client.Write(ctx, coderws.MessageText, []byte("full")))
			}
			wave1Receive(t, s.PeerDone(), time.Second) // no consumer freed the queue
			require.ErrorIs(t, s.PeerErr(), errOpenAIWSClientQueueFull)
			_, payload, err := s.Next(ctx)
			require.ErrorIs(t, err, errOpenAIWSClientQueueFull)
			require.Nil(t, payload)
			wave1Receive(t, s.readDone, time.Second)
		})
	}
}

func TestWave1ClientSession_HardCloseJoinsBackpressuredPeerACKOrDataWrite(t *testing.T) {
	for _, perCase := range []string{"blocked_close_ack", "blocked_data_and_control_close"} {
		t.Run(perCase, func(t *testing.T) {
			blocked := &wave1BackpressuredConn{started: make(chan struct{}), closed: make(chan struct{})}
			s, client := newWave1SessionPair(t, nil, blocked)
			writeDone := make(chan error, 1)
			if perCase == "blocked_data_and_control_close" {
				go func() { writeDone <- s.conn.Write(t.Context(), coderws.MessageText, []byte("output")) }()
			} else {
				go func() { writeDone <- client.Close(coderws.StatusNormalClosure, "done") }()
			}
			wave1Receive(t, blocked.started, time.Second)
			if perCase == "blocked_close_ack" {
				// This is still blocked at the ACK write, not at a later Read.
				wave1Receive(t, s.PeerDone(), time.Second)
				require.ErrorIs(t, s.PeerErr(), ErrOpenAIWSClientGone)
				select {
				case <-s.readDone:
					t.Fatal("reader exited without waiting on the blocked close ACK")
				default:
				}
			}
			joined := make(chan struct{})
			go func() {
				defer close(joined)
				if perCase == "blocked_data_and_control_close" {
					_ = s.CloseForControl(ErrOpenAIWSIngressLeaseLost)
				}
				s.CloseAndJoin()
			}()
			wave1Receive(t, joined, time.Second)
			wave1Receive(t, blocked.closed, time.Second)
			wave1Receive(t, s.readDone, time.Second)
			if err := wave1Receive(t, writeDone, time.Second); perCase == "blocked_data_and_control_close" {
				require.Error(t, err)
			}
		})
	}
}

func TestWave1Pool_WaitCancellationQuarantineAndAbortAreIndependent(t *testing.T) {
	pool, dialer, request := newReaderLoopTestPool(t, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	lease, err := pool.Acquire(ctx, request)
	require.NoError(t, err)
	t.Cleanup(func() { lease.AbortAndJoin(); lease.Release() })
	upstream := dialer.dialed()[0]
	require.Eventually(t, func() bool { return upstream.readers.Load() == 1 }, time.Second, time.Millisecond)
	wait, stopWait := context.WithCancelCause(ctx)
	stopWait(ErrOpenAIWSClientGone)
	_, err = lease.WaitFrame(wait)
	require.ErrorIs(t, err, ErrOpenAIWSClientGone)
	require.False(t, upstream.isClosed())

	require.True(t, lease.Quarantine())
	require.False(t, lease.Quarantine(), "idempotent and single owner")
	require.False(t, pool.HasConn(request.Account.ID, lease.ConnID()))
	fresh, err := pool.Acquire(ctx, request)
	require.NoError(t, err)
	defer fresh.Release()
	require.NotEqual(t, lease.ConnID(), fresh.ConnID())

	upstream.messages <- []byte("final usage")
	frame, err := lease.WaitFrame(ctx)
	require.NoError(t, err, "another acquire must not abort a quarantined owner's drain")
	require.Equal(t, "final usage", string(frame))
	lease.AbortAndJoin()
	require.True(t, upstream.isClosed())
	require.Zero(t, upstream.readers.Load())
	wave1Receive(t, lease.conn.readerLoopDone, time.Second)
}

func TestWave1Turn_DeadlinesShareObservationTimeAndIgnoreKeepalive(t *testing.T) {
	at := time.Now()
	s := &openAIWSIngressTurn{windows: openAIWSIngressDrainWindows{silent: openAIWSIngressSilentDrain, active: openAIWSIngressActiveDrain}}
	s.sent(at, 12*time.Second)
	deadline, cause := s.deadline(time.Minute)
	require.Equal(t, at.Add(12*time.Second), deadline)
	require.ErrorIs(t, cause, context.DeadlineExceeded)

	s.peerAt = at.Add(time.Second)
	deadline, cause = s.deadline(time.Minute)
	require.Equal(t, s.peerAt.Add(750*time.Millisecond), deadline)
	require.ErrorIs(t, cause, ErrOpenAIWSClientGoneDrainExpired)
	s.advance(s.peerAt.Add(500*time.Millisecond), true, false)
	deadline, _ = s.deadline(time.Minute)
	require.Equal(t, s.peerAt.Add(3*time.Second), deadline)
	for i := range 20 {
		s.advance(s.peerAt.Add(time.Duration(i)*100*time.Millisecond), false, false)
	}
	deadline, _ = s.deadline(time.Minute)
	require.Equal(t, s.peerAt.Add(3*time.Second), deadline)

	s.peerAt = time.Time{}
	s.bareUntil = at.Add(5 * time.Second)
	deadline, cause = s.deadline(time.Minute)
	require.Equal(t, s.bareUntil, deadline)
	require.ErrorIs(t, cause, ErrOpenAIWSBareErrorSettleExpired)
	s.peerAt = at.Add(4 * time.Second)
	deadline, cause = s.deadline(time.Minute)
	require.Equal(t, s.bareUntil, deadline, "the earlier bare error deadline wins")
	require.ErrorIs(t, cause, ErrOpenAIWSClientGoneDrainExpired)
	s.peerAt = at.Add(time.Second)
	deadline, _ = s.deadline(time.Minute)
	require.Equal(t, s.peerAt.Add(3*time.Second), deadline, "the disconnect deadline wins when earlier")
}

type wave1TurnUpstream struct {
	*openAIWSReaderLoopFakeConn
	sent chan struct{}
}

func (u *wave1TurnUpstream) WriteJSON(ctx context.Context, _ any) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	u.sent <- struct{}{}
	return nil
}

type wave1TurnSettlement struct {
	turn         int
	result       *OpenAIForwardResult
	err          error
	upstreamOpen bool
	activeReader int32
}

func newWave1CtxPoolTurn(t *testing.T, s *OpenAIWSClientSession, ctx context.Context, accountType string, customize func(*config.Config)) (*OpenAIGatewayService, *Account, *wave1TurnUpstream, <-chan wave1TurnSettlement, <-chan error) {
	t.Helper()
	cfg := newOpenAIWSExecutionScopeTestConfig()
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 900
	if customize != nil {
		customize(cfg)
	}
	up := &wave1TurnUpstream{openAIWSReaderLoopFakeConn: newOpenAIWSReaderLoopFakeConn(), sent: make(chan struct{}, 4)}
	pool := newOpenAIWSConnPool(cfg)
	pool.setClientDialerForTest(&openAIWSSingleConnDialer{conn: up})
	t.Cleanup(pool.Close)
	svc := &OpenAIGatewayService{
		cfg: cfg, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
		toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool,
	}
	account := &Account{
		ID: 19951, Name: "wave1", Platform: PlatformOpenAI, Type: accountType,
		Status: StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test"}, Extra: map[string]any{"responses_websockets_v2_enabled": true},
	}
	settled := make(chan wave1TurnSettlement, 4)
	done := make(chan error, 1)
	go func() {
		defer s.CloseAndJoin()
		c := newWave1PreemptContext()
		c.Request = c.Request.WithContext(ctx)
		_, first, err := s.Next(ctx)
		if err != nil {
			done <- err
			return
		}
		done <- svc.ProxyResponsesWebSocketFromClient(ctx, c, s.conn, account, "sk-test", first, &OpenAIWSIngressHooks{
			ClientSession: s,
			AfterTurn: func(turn int, result *OpenAIForwardResult, err error) {
				settled <- wave1TurnSettlement{turn, result, err, !up.isClosed(), up.readers.Load()}
			},
		})
	}()
	return svc, account, up, settled, done
}

func newWave1PreemptContext() *gin.Context {
	groupID := int64(7)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	c.Request.Header.Set("session-id", "wave1-session")
	c.Request.Header.Set(openAIWSTurnMetadataHeader, `{"session_id":"wave1-session","thread_id":"wave1-thread"}`)
	c.Set("api_key", &APIKey{ID: 11, GroupID: &groupID})
	return c
}

const wave1ServiceCreate = `{"type":"response.create","model":"gpt-5.1","input":"hello"}`

func TestWave1HTTPBridge_LeaseLossInterruptsBlockedOutputAndKeepsUsage(t *testing.T) {
	blocked := &wave1BackpressuredConn{started: make(chan struct{}), closed: make(chan struct{})}
	s, client := newWave1SessionPair(t, nil, blocked)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	cfg := newOpenAIWSExecutionScopeTestConfig()
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	sse := "data: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"resp_bridge_lease\",\"usage\":{\"input_tokens\":4,\"output_tokens\":1}}}\n\n" +
		"data: {\"type\":\"response.output_text.delta\",\"response_id\":\"resp_bridge_lease\",\"delta\":\"hello\"}\n\n"
	svc := &OpenAIGatewayService{
		cfg: cfg, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
		httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(sse)),
		}},
	}
	account := &Account{
		ID: 19953, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
		Extra: map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeHTTPBridge},
	}
	settled := make(chan wave1TurnSettlement, 2)
	done := make(chan error, 1)
	go func() {
		defer s.CloseAndJoin()
		c := newWave1PreemptContext()
		c.Request = c.Request.WithContext(ctx)
		_, first, err := s.Next(ctx)
		if err == nil {
			err = svc.ProxyResponsesWebSocketFromClient(ctx, c, s.conn, account, "sk-test", first, &OpenAIWSIngressHooks{
				ClientSession:          s,
				ClientLifecycleContext: t.Context(),
				AfterTurn: func(turn int, result *OpenAIForwardResult, err error) {
					settled <- wave1TurnSettlement{turn: turn, result: result, err: err}
				},
			})
		}
		done <- err
	}()
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(wave1ServiceCreate)))
	wave1Receive(t, blocked.started, time.Second)
	cancel(ErrOpenAIWSIngressLeaseLost)
	got := wave1Receive(t, settled, time.Second)
	require.ErrorIs(t, got.err, ErrOpenAIWSIngressLeaseLost)
	require.NotNil(t, got.result)
	require.Equal(t, 4, got.result.Usage.InputTokens)
	require.Equal(t, 1, got.result.Usage.OutputTokens)
	require.Empty(t, got.result.UpstreamTerminalEvent)
	require.ErrorIs(t, wave1Receive(t, done, time.Second), ErrOpenAIWSIngressLeaseLost)
	wave1Receive(t, s.readDone, time.Second)
	require.Empty(t, settled)
}

func TestWave1CtxPool_BareErrorBoundsFirstBackpressuredWrite(t *testing.T) {
	previous := openAIWSIngressBareErrorSettleTimeoutNanos.Swap(int64(180 * time.Millisecond))
	t.Cleanup(func() { openAIWSIngressBareErrorSettleTimeoutNanos.Store(previous) })
	blocked := &wave1BackpressuredConn{started: make(chan struct{}), closed: make(chan struct{})}
	s, client := newWave1SessionPair(t, nil, blocked)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, _, upstream, settled, done := newWave1CtxPoolTurn(t, s, ctx, AccountTypeAPIKey, nil)
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(wave1ServiceCreate)))
	wave1Receive(t, upstream.sent, time.Second)
	upstream.messages <- []byte(`{"type":"error","error":{"code":"provider_unknown"},"usage":{"input_tokens":13,"output_tokens":2}}`)
	wave1Receive(t, blocked.started, time.Second)
	got := wave1Receive(t, settled, time.Second)
	require.ErrorIs(t, got.err, ErrOpenAIWSBareErrorSettleExpired)
	require.False(t, got.upstreamOpen, "hard-close must precede settlement")
	require.Zero(t, got.activeReader, "upstream reader must be joined before settlement")
	require.NotNil(t, got.result)
	require.Equal(t, 13, got.result.Usage.InputTokens)
	require.Equal(t, 2, got.result.Usage.OutputTokens)
	require.Empty(t, got.result.UpstreamTerminalEvent, "no synthesized terminal")
	require.ErrorIs(t, wave1Receive(t, done, time.Second), ErrOpenAIWSBareErrorSettleExpired)
	wave1Receive(t, s.readDone, time.Second)
	require.Empty(t, settled)
	require.Empty(t, upstream.sent)
}

func TestWave1CtxPool_OAuthPreemptionStopsUpstreamBeforeOneSettlement(t *testing.T) {
	s, client := newWave1SessionPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	svc, account, upstream, settled, done := newWave1CtxPoolTurn(t, s, ctx, AccountTypeOAuth, nil)
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(wave1ServiceCreate)))
	wave1Receive(t, upstream.sent, time.Second)
	upstream.messages <- []byte(`{"type":"response.in_progress","response":{"id":"resp_wave1_preempt","model":"gpt-5.1","usage":{"input_tokens":6,"output_tokens":2}}}`)
	_, _, err := client.Read(ctx)
	require.NoError(t, err, "upstream usage must be observed before preemption")
	keyAccount := &Account{ID: account.ID + 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	_, noCleanup, armed := svc.BeginOpenAIWSIngressSessionPreemptionWithClient(ctx, newWave1PreemptContext(), keyAccount, []byte(wave1ServiceCreate), nil)
	defer noCleanup()
	require.False(t, armed, "an API key must not preempt the OAuth session")
	require.Empty(t, settled)

	replacement, _ := newWave1SessionPair(t, nil, nil)
	_, cleanup, armed := svc.BeginOpenAIWSIngressSessionPreemptionWithClient(ctx, newWave1PreemptContext(), account, []byte(wave1ServiceCreate), replacement)
	defer cleanup()
	require.True(t, armed)
	_, _, err = client.Read(ctx)
	require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
	require.ErrorContains(t, err, openAIWSSessionPreemptedCloseReason)
	got := wave1Receive(t, settled, time.Second)
	require.True(t, IsOpenAIWSSessionPreemptedError(got.err))
	require.Equal(t, 1, got.turn)
	require.False(t, got.upstreamOpen)
	require.Zero(t, got.activeReader)
	require.NotNil(t, got.result)
	require.Equal(t, 6, got.result.Usage.InputTokens)
	require.Equal(t, 2, got.result.Usage.OutputTokens)
	require.Empty(t, got.result.UpstreamTerminalEvent)
	require.True(t, IsOpenAIWSSessionPreemptedError(wave1Receive(t, done, time.Second)))
	wave1Receive(t, s.readDone, time.Second)
	require.Empty(t, settled)
	require.Empty(t, upstream.sent)
}

func TestWave1CtxPool_FirstOutputBudgetIsNotResetByPreamble(t *testing.T) {
	s, cli := newWave1SessionPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	_, _, upstream, settled, done := newWave1CtxPoolTurn(t, s, ctx, AccountTypeAPIKey, func(cfg *config.Config) {
		cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 1
	})
	require.NoError(t, cli.Write(ctx, coderws.MessageText, []byte(wave1ServiceCreate)))
	wave1Receive(t, upstream.sent, time.Second)
	upstream.messages <- []byte(`{"type":"response.created","response":{"id":"resp_wave1_silent","model":"gpt-5.1"}}`)
	_, _, err := cli.Read(ctx)
	require.NoError(t, err)
	floodDone := make(chan struct{})
	go func() {
		defer close(floodDone)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				select {
				case upstream.messages <- []byte(`{"type":"codex.rate_limits"}`):
				case <-upstream.closed:
					return
				case <-ctx.Done():
					return
				}
			case <-upstream.closed:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	got := wave1Receive(t, settled, 1700*time.Millisecond)
	require.ErrorIs(t, got.err, context.DeadlineExceeded)
	require.False(t, got.upstreamOpen)
	require.Zero(t, got.activeReader)
	require.Nil(t, got.result, "preamble is not observed token usage")
	require.ErrorIs(t, wave1Receive(t, done, time.Second), context.DeadlineExceeded)
	wave1Receive(t, floodDone, time.Second)
	wave1Receive(t, s.readDone, time.Second)
	require.Empty(t, settled)
	require.Empty(t, upstream.sent)
}

func TestWave1Session_WriteContextPreservesCloseACKHandshake(t *testing.T) {
	newStubSession := func() *OpenAIWSClientSession {
		peer, peerGone := context.WithCancelCause(context.Background())
		return &OpenAIWSClientSession{peer: peer, peerGone: peerGone}
	}

	t.Run("peer_close_frame_waits_for_close_grace", func(t *testing.T) {
		s := newStubSession()
		writeCtx, stop := s.writeContext(t.Context(), time.Now().Add(2*time.Second))
		defer stop()

		s.signalPeer(ErrOpenAIWSClientGone, true)
		select {
		case <-writeCtx.Done():
			t.Fatalf("clean peer Close frame must not immediately abort an in-flight write: %v", context.Cause(writeCtx))
		case <-time.After(30 * time.Millisecond):
		}

		select {
		case <-writeCtx.Done():
			require.ErrorIs(t, context.Cause(writeCtx), ErrOpenAIWSClientGone)
		case <-time.After(openAIWSClientCloseGrace + 200*time.Millisecond):
			t.Fatal("stalled write was not bounded by close grace")
		}
	})

	t.Run("peer_fin_cancels_immediately", func(t *testing.T) {
		s := newStubSession()
		writeCtx, stop := s.writeContext(t.Context(), time.Now().Add(2*time.Second))
		defer stop()

		s.signalPeer(io.EOF, false)
		select {
		case <-writeCtx.Done():
			require.ErrorIs(t, context.Cause(writeCtx), ErrOpenAIWSClientGone)
		case <-time.After(100 * time.Millisecond):
			t.Fatal("peer FIN should cancel an in-flight write immediately")
		}
	})

	t.Run("already_closed_before_write", func(t *testing.T) {
		s := newStubSession()
		s.signalPeer(ErrOpenAIWSClientGone, true)

		writeCtx, stop := s.writeContext(t.Context(), time.Now().Add(2*time.Second))
		defer stop()
		require.ErrorIs(t, context.Cause(writeCtx), ErrOpenAIWSClientGone)
	})

	t.Run("lease_loss_mid_write_waits_for_close_grace", func(t *testing.T) {
		s := newStubSession()
		parent, cancelParent := context.WithCancelCause(t.Context())
		writeCtx, stop := s.writeContext(parent, time.Now().Add(2*time.Second))
		defer stop()

		cancelParent(ErrOpenAIWSIngressLeaseLost)
		select {
		case <-writeCtx.Done():
			t.Fatalf("graceful 1013 lease loss must not immediately hard-abort an in-flight write: %v", context.Cause(writeCtx))
		case <-time.After(30 * time.Millisecond):
		}

		select {
		case <-writeCtx.Done():
			require.ErrorIs(t, context.Cause(writeCtx), ErrOpenAIWSIngressLeaseLost)
		case <-time.After(openAIWSClientCloseGrace + 200*time.Millisecond):
			t.Fatal("stalled write on lease loss was not bounded by close grace")
		}
	})

	t.Run("lease_loss_already_canceled_before_write", func(t *testing.T) {
		s := newStubSession()
		parent, cancelParent := context.WithCancelCause(t.Context())
		cancelParent(ErrOpenAIWSIngressLeaseLost)

		writeCtx, stop := s.writeContext(parent, time.Now().Add(2*time.Second))
		defer stop()
		require.ErrorIs(t, context.Cause(writeCtx), ErrOpenAIWSIngressLeaseLost)
	})

	t.Run("server_shutdown_cancels_immediately", func(t *testing.T) {
		s := newStubSession()
		parent, cancelParent := context.WithCancelCause(t.Context())
		writeCtx, stop := s.writeContext(parent, time.Now().Add(2*time.Second))
		defer stop()

		cancelParent(ErrOpenAIWSServerShuttingDown)
		select {
		case <-writeCtx.Done():
			require.ErrorIs(t, context.Cause(writeCtx), ErrOpenAIWSServerShuttingDown)
		case <-time.After(100 * time.Millisecond):
			t.Fatal("server shutdown should cancel an in-flight write immediately")
		}
	})
}
