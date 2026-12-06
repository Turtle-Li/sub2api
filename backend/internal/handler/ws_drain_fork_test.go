package handler

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type livePreflightDrainAccountRepo struct {
	service.AccountRepository
	entered chan struct{}
	resumed chan struct{}
}

func (r *livePreflightDrainAccountRepo) GetByID(context.Context, int64) (*service.Account, error) {
	close(r.entered)
	// Model auth work that cannot return immediately on cancellation, e.g. durable OAuth rotation.
	<-r.resumed
	return nil, nil
}

type livePreflightDrainCache struct {
	service.GatewayCache
	service.LiveCallStore
	claims atomic.Int32
}

func (*livePreflightDrainCache) GetLiveCall(context.Context, string) (*service.LiveCallRecord, error) {
	return &service.LiveCallRecord{CallID: "call_preflight", APIKeyID: 1, UserID: 2, Controller: service.LiveControllerPending}, nil
}

func (c *livePreflightDrainCache) ClaimLiveController(context.Context, string, string, string) (bool, error) {
	c.claims.Add(1)
	return false, nil
}

func TestLiveSidebandDrainDoesNotWaitOnPreflight(t *testing.T) {
	accountRepo := &livePreflightDrainAccountRepo{entered: make(chan struct{}), resumed: make(chan struct{})}
	resume := sync.OnceFunc(func() { close(accountRepo.resumed) })
	cache := &livePreflightDrainCache{}
	svc := service.NewOpenAIGatewayService(accountRepo, nil, nil, nil, nil, nil, cache, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := &OpenAIGatewayHandler{gatewayService: svc}
	router := gin.New()
	router.GET("/v1/live/:call_id", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, Group: &service.Group{Platform: service.PlatformOpenAI, AllowLive: true}})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})
		h.LiveSideband(c)
	})
	server := httptest.NewServer(router)
	defer server.Close()
	defer resume()

	response := make(chan int, 1)
	dialCtx, cancelDial := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancelDial()
	go func() {
		conn, resp, _ := coderws.Dial(dialCtx, "ws"+strings.TrimPrefix(server.URL, "http")+"/v1/live/call_preflight", nil)
		if conn != nil {
			_ = conn.CloseNow()
		}
		if resp == nil {
			response <- 0
			return
		}
		response <- resp.StatusCode
	}()
	select {
	case <-accountRepo.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Live preflight did not start")
	}
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), time.Second)
	defer cancelDrain()
	require.NoError(t, h.DrainWebSockets(drainCtx), "HTTP preflight must not be counted as an admitted WebSocket")
	resume()
	select {
	case status := <-response:
		require.Equal(t, http.StatusServiceUnavailable, status, "preflight completion after drain must not upgrade the socket")
	case <-dialCtx.Done():
		t.Fatal("Live request did not return after preflight was resumed")
	}
	require.Zero(t, cache.claims.Load(), "rejected upgrade must not claim the Live controller")
}

func TestWSNetConnCaptureWriter_ForwardsGinWriteHeaderNowFor101Handshake(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/ws", func(c *gin.Context) {
		rawCapture := newWSNetConnCaptureWriter(c.Writer)
		conn, err := coderws.Accept(rawCapture, c.Request, &coderws.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		mt, payload, err := conn.Read(ctx)
		if err != nil {
			return
		}
		_ = conn.Write(ctx, mt, payload)
	})
	srv := httptest.NewServer(router)
	defer srv.Close()

	dialCtx, cancelDial := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelDial()
	client, _, err := coderws.Dial(dialCtx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	require.NoError(t, err, "wsNetConnCaptureWriter must forward Gin WriteHeaderNow so HTTP 101 flushes before Hijack")
	defer func() { _ = client.CloseNow() }()

	require.NoError(t, client.Write(dialCtx, coderws.MessageText, []byte("ping")))
	mt, got, err := client.Read(dialCtx)
	require.NoError(t, err)
	require.Equal(t, coderws.MessageText, mt)
	require.Equal(t, []byte("ping"), got)
}

// dialRawSilentWebSocketPeer performs a real RFC 6455 HTTP Upgrade over TCP and
// then intentionally goes silent (never reads and NEVER echoes a Close frame),
// reproducing the coder/websocket v1.8.14 Close() 5s-lock hazard (H-1).
func dialRawSilentWebSocketPeer(t *testing.T, serverURL string) net.Conn {
	t.Helper()
	addr := strings.TrimPrefix(serverURL, "http://")
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	require.NoError(t, err)

	keyBytes := make([]byte, 16)
	_, err = rand.Read(keyBytes)
	require.NoError(t, err)
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)

	req := fmt.Sprintf(
		"GET /ws HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		addr, wsKey,
	)
	_, err = conn.Write([]byte(req))
	require.NoError(t, err)

	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	require.NoError(t, err)
	require.Contains(t, statusLine, "101", "expected 101 Switching Protocols, got %q", statusLine)
	for {
		line, err := br.ReadString('\n')
		require.NoError(t, err)
		if line == "\r\n" {
			break
		}
	}
	return conn
}

func TestOpenAIGatewayHandler_DrainWebSockets_WaitsForActiveSessionsAndSyncFallback(t *testing.T) {
	t.Run("real production ReadOpenAIWSClientMessage against silent WS peer disconnects promptly on shutdown", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		var leaseReleased atomic.Bool
		var usageSettled atomic.Bool
		upgradedCh := make(chan struct{})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attachWSClose, finishWSSession, ok := h.wsDrain.beginSession()
			if !ok {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			// LIFO defer order identical to ResponsesWebSocket / GrokRealtime:
			// finishWSSession registered BEFORE lease release.
			defer finishWSSession()
			defer func() {
				time.Sleep(25 * time.Millisecond)
				leaseReleased.Store(true)
			}()

			wsConn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			wsSessionCtx, cancelWSSession := context.WithCancelCause(r.Context())
			defer cancelWSSession(nil)
			// Deliberately cancel BEFORE CloseNow in one branch to verify ReadOpenAIWSClientMessage's
			// ErrOpenAIWSServerShuttingDown handler itself uses CloseNow() and never blocks 5s on Close().
			attachWSClose(func() {
				cancelWSSession(errWSServerShuttingDown)
				_ = wsConn.CloseNow()
			})
			defer func() { _ = wsConn.CloseNow() }()

			close(upgradedCh)
			// Exercise the REAL production Responses WS read helper (which reads on context.Background()).
			_, _, _ = service.ReadOpenAIWSClientMessage(
				wsSessionCtx,
				wsConn,
				30*time.Second,
				coderws.StatusPolicyViolation,
				"missing first response.create message",
			)

			// Simulate post-disconnect in-flight usage billing settlement before handler returns.
			h.submitMandatoryUsageRecordTask(context.Background(), func(context.Context) {
				time.Sleep(25 * time.Millisecond)
				usageSettled.Store(true)
			})
		}))
		defer srv.Close()

		silentPeer := dialRawSilentWebSocketPeer(t, srv.URL)
		defer func() { _ = silentPeer.Close() }()
		<-upgradedCh

		// Even though the peer NEVER echoes a Close frame AND ReadOpenAIWSClientMessage reads on
		// context.Background(), shutdown must break immediately (well under 500ms, never 5s Close lock).
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := h.DrainWebSockets(ctx)
		cancel()
		elapsed := time.Since(start)

		require.NoError(t, err, "H-1: production ReadOpenAIWSClientMessage against silent WS peer must drain promptly")
		require.Less(t, elapsed, 450*time.Millisecond)
		require.True(t, usageSettled.Load(), "in-flight usage billing must finish before DrainWebSockets returns")
		require.True(t, leaseReleased.Load(), "deferred Redis lease release must finish before DrainWebSockets returns")

		// New upgrades after draining starts must be rejected.
		_, _, admitted := h.wsDrain.beginSession()
		require.False(t, admitted)
	})

	t.Run("H-1 pre-accept probe phase (GrokRealtime pattern) aborts promptly on shutdown", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		probeEntered := make(chan struct{})
		var probeCanceled atomic.Bool
		var inflightReleased atomic.Bool

		doneHandler := make(chan struct{})
		go func() {
			defer close(doneHandler)
			attach, finish, ok := h.wsDrain.beginSession()
			require.True(t, ok)
			defer finish()
			wsSessionCtx, cancelWSSession := context.WithCancelCause(context.Background())
			defer cancelWSSession(nil)
			attach(func() {
				cancelWSSession(errWSServerShuttingDown)
			})
			defer func() { inflightReleased.Store(true) }()

			// Simulate a 12s pre-accept OpenGrokRealtime dial probe hanging on a blackholed upstream.
			probeCtx, cancelProbe := context.WithTimeout(wsSessionCtx, service.DefaultGrokRealtimeDialTimeout)
			defer cancelProbe()
			close(probeEntered)
			<-probeCtx.Done()
			probeCanceled.Store(true)
		}()

		<-probeEntered
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := h.DrainWebSockets(ctx)
		cancel()
		require.NoError(t, err)
		require.Less(t, time.Since(start), 300*time.Millisecond, "H-1: pre-accept 12s probe must abort immediately on shutdown")
		require.True(t, probeCanceled.Load())
		require.True(t, inflightReleased.Load())
		<-doneHandler
	})

	t.Run("timeout budget is respected when a session settlement exceeds ctx deadline", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		attach, finish, ok := h.wsDrain.beginSession()
		require.True(t, ok)

		var aborted atomic.Bool
		unblock := make(chan struct{})
		attach(func() {
			aborted.Store(true)
		})
		go func() {
			<-unblock
			finish()
		}()

		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		err := h.DrainWebSockets(ctx)
		cancel()
		elapsed := time.Since(start)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Less(t, elapsed, 300*time.Millisecond)
		require.Eventually(t, aborted.Load, time.Second, 5*time.Millisecond)

		close(unblock)
		ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
		defer cancel2()
		require.NoError(t, h.DrainWebSockets(ctx2))
	})

	t.Run("already-expired ctx deterministically returns ctx error even when zero sessions remain", func(t *testing.T) {
		for range 100 {
			h := &OpenAIGatewayHandler{}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			require.ErrorIs(t, h.DrainWebSockets(ctx), context.Canceled)
			require.ErrorIs(t, h.WaitSyncUsageFallbacks(ctx), context.Canceled)
		}
	})

	t.Run("LIFO defer ordering waits for lease release before finishing WS session", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		var leaseReleased atomic.Bool
		releaseStarted := make(chan struct{})
		allowLeaseRelease := make(chan struct{})

		doneHandler := make(chan struct{})
		sessionReady := make(chan struct{})
		go func() {
			defer close(doneHandler)
			attach, finish, ok := h.wsDrain.beginSession()
			require.True(t, ok)
			defer finish()
			defer func() {
				close(releaseStarted)
				<-allowLeaseRelease
				leaseReleased.Store(true)
			}()

			closedCh := make(chan struct{})
			attach(func() { close(closedCh) })
			close(sessionReady)
			<-closedCh
		}()

		<-sessionReady
		drainDone := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			drainDone <- h.DrainWebSockets(ctx)
		}()

		<-releaseStarted
		select {
		case err := <-drainDone:
			t.Fatalf("DrainWebSockets returned early (%v) before deferred lease release finished", err)
		case <-time.After(30 * time.Millisecond):
		}

		close(allowLeaseRelease)
		require.NoError(t, <-drainDone)
		require.True(t, leaseReleased.Load())
		<-doneHandler
	})

	t.Run("H-2 concurrent HTTP sync fallbacks transitioning 0<->1 during shutdown drain never panic", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		stopProducers := make(chan struct{})
		var prodWG sync.WaitGroup
		var totalCompleted atomic.Int64

		// 16 concurrent HTTP producers rapidly entering/exiting both normal and mandatory sync fallbacks.
		for g := range 16 {
			prodWG.Add(1)
			go func(id int) {
				defer prodWG.Done()
				for {
					select {
					case <-stopProducers:
						return
					default:
					}
					if id%2 == 0 {
						h.submitUsageRecordTask(context.Background(), func(context.Context) {
							totalCompleted.Add(1)
						})
					} else {
						h.submitMandatoryUsageRecordTask(context.Background(), func(context.Context) {
							totalCompleted.Add(1)
						})
					}
				}
			}(g)
		}

		// 4 concurrent drainers repeatedly invoking DrainWebSockets and WaitSyncUsageFallbacks
		// while fallbackInFlight rapidly oscillates between 0 and N.
		var drainWG sync.WaitGroup
		for range 4 {
			drainWG.Add(1)
			go func() {
				defer drainWG.Done()
				for range 60 {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Millisecond)
					_ = h.DrainWebSockets(ctx)
					_ = h.WaitSyncUsageFallbacks(ctx)
					cancel()
				}
			}()
		}

		time.Sleep(80 * time.Millisecond)
		close(stopProducers)
		prodWG.Wait()
		drainWG.Wait()

		// Once all producers have exited (Phase 0b), WaitSyncUsageFallbacks must return nil cleanly.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.NoError(t, h.WaitSyncUsageFallbacks(ctx))
		require.Greater(t, totalCompleted.Load(), int64(0))
	})

	t.Run("waits for inline synchronous usage fallback and mandatory fallback settlement", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		releaseFallback := make(chan struct{})
		fallbackStarted := make(chan struct{})
		var fallbackFinished atomic.Bool

		go func() {
			h.submitUsageRecordTask(context.Background(), func(context.Context) {
				close(fallbackStarted)
				<-releaseFallback
				fallbackFinished.Store(true)
			})
		}()
		<-fallbackStarted

		shortCtx, shortCancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
		err := h.WaitSyncUsageFallbacks(shortCtx)
		shortCancel()
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.False(t, fallbackFinished.Load())

		close(releaseFallback)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.NoError(t, h.WaitSyncUsageFallbacks(ctx))
		require.True(t, fallbackFinished.Load())

		// Also verify mandatory sync fallback (Grok voice/realtime money path) is tracked.
		h2 := &OpenAIGatewayHandler{}
		releaseMandatory := make(chan struct{})
		mandatoryStarted := make(chan struct{})
		var mandatoryFinished atomic.Bool
		go func() {
			h2.submitMandatoryUsageRecordTask(context.Background(), func(context.Context) {
				close(mandatoryStarted)
				<-releaseMandatory
				mandatoryFinished.Store(true)
			})
		}()
		<-mandatoryStarted
		shortCtx2, shortCancel2 := context.WithTimeout(context.Background(), 35*time.Millisecond)
		err = h2.WaitSyncUsageFallbacks(shortCtx2)
		shortCancel2()
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.False(t, mandatoryFinished.Load())
		close(releaseMandatory)
		ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
		defer cancel2()
		require.NoError(t, h2.WaitSyncUsageFallbacks(ctx2))
		require.True(t, mandatoryFinished.Load())
	})

	t.Run("GrokRealtime shutdown-initiated close preserves audio billing path", func(t *testing.T) {
		require.False(t, isExpectedGrokRealtimeCloseForDrain(net.ErrClosed, false),
			"non-shutdown net.ErrClosed remains unexpected")
		require.True(t, isExpectedGrokRealtimeCloseForDrain(net.ErrClosed, true),
			"shutdown-initiated local close must not skip GrokRealtime billing")
		require.True(t, isExpectedGrokRealtimeCloseForDrain(coderws.CloseError{Code: coderws.StatusGoingAway}, false))
		result := grokRealtimeBillingResult("grok-voice-latest", 15*time.Second, true)
		require.NotNil(t, result)
		require.NotNil(t, result.AudioUsage)
		require.Equal(t, "realtime", result.AudioUsage.Mode)
	})

	t.Run("M-2 terminal finalize failure recorded by a draining WS session reports via DrainErrors without breaking DrainWebSockets", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		attach, finish, ok := h.wsDrain.beginSession()
		require.True(t, ok)
		require.True(t, h.wsDrain.admitLiveObserver(nil), "observer admission stays open before DrainWebSockets")
		attach(func() {
			go func() {
				h.wsDrain.recordDrainError(service.ErrLiveFinalizeFailed)
				finish()
			}()
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		// DrainWebSockets returns nil because all WS sessions exited within budget (keeping
		// ingressDrained=true so Phase 2a/2b UsageRecordWorkerPool & DeferredService still flush),
		// while DrainErrors() reports the Live finalize failure for non-zero exitCode.
		require.NoError(t, h.DrainWebSockets(ctx))
		require.ErrorIs(t, h.DrainErrors(), service.ErrLiveFinalizeFailed)
		require.False(t, h.wsDrain.admitLiveObserver(func() {
			t.Fatal("observer must never spawn once DrainWebSockets has started")
		}))
	})

	t.Run("H-1 hijacked raw net.Conn abort breaks an already in-progress Conn.Close() against silent peer", func(t *testing.T) {
		h := &OpenAIGatewayHandler{}
		closeEntered := make(chan struct{})
		handlerDone := make(chan struct{})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(handlerDone)
			attachWSClose, finishWSSession, ok := h.wsDrain.beginSession()
			require.True(t, ok)
			defer finishWSSession()

			rawCapture := newWSNetConnCaptureWriter(w)
			wsConn, err := coderws.Accept(rawCapture, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			require.NoError(t, err)
			wsSessionCtx, cancelWSSession := context.WithCancelCause(r.Context())
			defer cancelWSSession(nil)

			attachWSClose(func() {
				cancelWSSession(errWSServerShuttingDown)
				rawCapture.forceCloseRawConn()
				go func() { _ = wsConn.CloseNow() }()
			})
			defer func() { _ = wsConn.CloseNow() }()

			// Signal when ReadOpenAIWSClientMessage's short 30ms timeout is about to enter
			// coder/websocket's blocking 5s+5s Conn.Close() handshake against the silent peer.
			time.AfterFunc(45*time.Millisecond, func() { close(closeEntered) })
			_, _, _ = service.ReadOpenAIWSClientMessage(
				wsSessionCtx,
				wsConn,
				25*time.Millisecond,
				coderws.StatusPolicyViolation,
				"missing first response.create message",
			)
		}))
		defer srv.Close()

		silentPeer := dialRawSilentWebSocketPeer(t, srv.URL)
		defer func() { _ = silentPeer.Close() }()

		// Wait until timeoutCh has fired and entered Conn.Close() holding coder/websocket's close lock.
		<-closeEntered

		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := h.DrainWebSockets(ctx)
		cancel()
		elapsed := time.Since(start)

		require.NoError(t, err, "H-1: forceCloseRawConn must interrupt an in-progress Conn.Close() handshake immediately")
		require.Less(t, elapsed, 350*time.Millisecond)
		<-handlerDone
	})

	t.Run("R11-M2 beginSessionWithFinalizeError linearizes finalizeErr with draining under wsDrain.mu", func(t *testing.T) {
		// Case A: finalizeErr is set while draining is still false, then DrainWebSockets starts
		// BEFORE finish() decrements wsInFlight -> finish() must atomically append finalizeErr.
		hA := &OpenAIGatewayHandler{}
		attachA, setFinalizeErrA, finishA, okA := hA.wsDrain.beginSessionWithFinalizeError()
		require.True(t, okA)
		drainStartedA := make(chan struct{})
		attachA(func() {
			close(drainStartedA)
		})
		// Set finalize error BEFORE DrainWebSockets starts (exact pre-draining gap from R11-M2).
		setFinalizeErrA(service.ErrLiveFinalizeFailed)

		drainErrCh := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			drainErrCh <- hA.DrainWebSockets(ctx)
		}()
		<-drainStartedA
		finishA()

		require.NoError(t, <-drainErrCh, "DrainWebSockets returns nil when sessions exit within budget")
		require.ErrorIs(t, hA.DrainErrors(), service.ErrLiveFinalizeFailed,
			"R11-M2: finalizeErr set before DrainWebSockets must be recorded atomically when finish() runs during drain")

		// Case B: a session that set finalizeErr and exited via finish() BEFORE DrainWebSockets
		// ever starts must NOT poison a future shutdown's DrainErrors().
		hB := &OpenAIGatewayHandler{}
		_, setFinalizeErrB, finishB, okB := hB.wsDrain.beginSessionWithFinalizeError()
		require.True(t, okB)
		setFinalizeErrB(service.ErrLiveFinalizeFailed)
		finishB()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.NoError(t, hB.DrainWebSockets(ctx))
		require.NoError(t, hB.DrainErrors(),
			"R11-M2: pre-shutdown session exit must not leak into future shutdown DrainErrors")
	})
}
