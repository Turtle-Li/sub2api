package handler

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// wsNetConnCaptureWriter wraps an http.ResponseWriter passed to coder/websocket.Accept
// so the handler captures the hijacked underlying net.Conn. During graceful shutdown,
// closing that raw net.Conn breaks even an already in-progress coder/websocket Conn.Close()
// (5s write + 5s peer close handshake) in <1ms (H-1).
type wsNetConnCaptureWriter struct {
	http.ResponseWriter
	mu        sync.Mutex
	rawConn   net.Conn
	transport *service.OpenAIWSClientTransport
}

func newWSNetConnCaptureWriter(w http.ResponseWriter) *wsNetConnCaptureWriter {
	return &wsNetConnCaptureWriter{ResponseWriter: w}
}

func (w *wsNetConnCaptureWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil && conn != nil {
		// An emptied HTTP reader falls through to net/http's connReader, whose
		// EOF handler cancels the HTTP request. After hijack only the WS session
		// should observe a peer FIN; it must not look like control cancellation.
		buffered := io.LimitReader(rw.Reader, int64(rw.Reader.Buffered()))
		transport := service.NewOpenAIWSClientTransport(conn, io.MultiReader(buffered, conn))
		w.mu.Lock()
		w.rawConn = conn
		w.transport = transport
		w.mu.Unlock()
		// Keep any bytes buffered by net/http behind the transport tap so a
		// Close coalesced with the upgrade is observed as well.
		return transport, bufio.NewReadWriter(bufio.NewReader(transport), rw.Writer), nil
	}
	return conn, rw, err
}

func (w *wsNetConnCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// WriteHeaderNow forwards Gin's ResponseWriter.WriteHeaderNow so coder/websocket's
// Accept() flushes HTTP 101 Switching Protocols before hijacking the socket.
func (w *wsNetConnCaptureWriter) WriteHeaderNow() {
	if gw, ok := w.ResponseWriter.(interface{ WriteHeaderNow() }); ok {
		gw.WriteHeaderNow()
	}
}

func (w *wsNetConnCaptureWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *wsNetConnCaptureWriter) forceCloseRawConn() {
	if w == nil {
		return
	}
	w.mu.Lock()
	conn := w.rawConn
	w.mu.Unlock()
	if conn != nil {
		_ = conn.SetDeadline(time.Now())
		_ = conn.Close()
	}
}

// errWSServerShuttingDown aliases service.ErrOpenAIWSServerShuttingDown so
// gateway WebSocket read helpers recognize shutdown cancellation and use CloseNow().
var errWSServerShuttingDown = service.ErrOpenAIWSServerShuttingDown

// wsDrainTracker tracks upgraded gateway WebSocket sessions and any inline
// synchronous usage-record fallback settlements so graceful shutdown waits for
// all hijacked connections and settlements before closing consumers/infra (H-1 / H-2 / H-3 / H-4).
//
// Invariants:
//   - Session and sync-fallback counters are mutex-guarded integers (NOT sync.WaitGroup)
//     so concurrent 0<->1 transitions during parallel HTTP+WS shutdown can NEVER trigger
//     a Go runtime "WaitGroup is reused before previous Wait has returned" panic (H-2).
//   - Shutdown close callbacks invoke CloseNow() BEFORE canceling session contexts
//     (and read helpers also call CloseNow() on ErrOpenAIWSServerShuttingDown), so in
//     coder/websocket v1.8.14 a silent peer never traps CloseNow() behind Close()'s 5s lock (H-1).
//   - Terminal finalize/persistence failures reported by draining sessions (e.g. Live
//     usage log or lease release failures) are aggregated and returned to shutdown (M-2).
//
// The zero value is ready to use.
type wsDrainTracker struct {
	mu               sync.Mutex
	draining         bool
	shutdownCh       chan struct{}
	nextID           uint64
	closers          map[uint64]func()
	wsInFlight       int
	wsZeroCh         chan struct{}
	fallbackInFlight int
	fallbackZeroCh   chan struct{}
	drainErrs        []error
}

func (t *wsDrainTracker) recordDrainError(err error) {
	if t == nil || err == nil {
		return
	}
	t.mu.Lock()
	t.drainErrs = append(t.drainErrs, err)
	t.mu.Unlock()
}

func (t *wsDrainTracker) joinedDrainError() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.drainErrs) == 0 {
		return nil
	}
	return errors.Join(t.drainErrs...)
}

func (t *wsDrainTracker) isDraining() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	draining := t.draining
	t.mu.Unlock()
	return draining
}

// shutdownSignal returns a broadcast channel that closes immediately when
// DrainWebSockets begins, allowing in-flight Redis operations (such as
// ReleaseLiveController) to abort promptly instead of stalling past Phase 0's
// 5s budget (R8-H1).
func (t *wsDrainTracker) shutdownSignal() <-chan struct{} {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.shutdownCh == nil {
		t.shutdownCh = make(chan struct{})
		if t.draining {
			close(t.shutdownCh)
		}
	}
	return t.shutdownCh
}

// admitLiveObserver atomically checks under t.mu that shutdown draining has not
// begun before running spawn (typically `go s.observeLiveCall(record)`), closing
// the race window between checking shutdown state and spawning an untracked
// Live background observer (M-2).
func (t *wsDrainTracker) admitLiveObserver(spawn func()) bool {
	if t == nil {
		if spawn != nil {
			spawn()
		}
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.draining {
		return false
	}
	if spawn != nil {
		spawn()
	}
	return true
}

// beginSession admits a WebSocket upgrade unless shutdown draining has started.
// When admitted, callers MUST register defer finish() BEFORE acquiring any Redis
// leases, concurrency slots, or inflight balance reservations so LIFO defer order
// guarantees all Redis cleanup finishes BEFORE wsInFlight reaches zero.
// Callers call attach(abortFn) right after Accept succeeds; abortFn should cancel
// the session context and invoke CloseNow() so non-responsive peers disconnect immediately.
func (t *wsDrainTracker) beginSession() (attach func(abortFn func()), finish func(), ok bool) {
	attach, _, finish, ok = t.beginSessionWithFinalizeError()
	return attach, finish, ok
}

// beginSessionWithFinalizeError behaves identically to beginSession and also
// returns setFinalizeErr(err). Recording the finalize error is linearized inside
// finish()'s t.mu critical section right alongside wsInFlight--, eliminating any
// non-atomic gap between checking draining and untracking the WS session (R11-M2).
func (t *wsDrainTracker) beginSessionWithFinalizeError() (attach func(abortFn func()), setFinalizeErr func(error), finish func(), ok bool) {
	t.mu.Lock()
	if t.draining {
		t.mu.Unlock()
		return nil, nil, nil, false
	}
	t.nextID++
	id := t.nextID
	t.wsInFlight++
	t.mu.Unlock()

	var (
		doneOnce    sync.Once
		finalizeErr error
	)
	setFinalizeErr = func(err error) {
		if err == nil {
			return
		}
		t.mu.Lock()
		finalizeErr = err
		t.mu.Unlock()
	}
	attach = func(abortFn func()) {
		if abortFn == nil {
			return
		}
		t.mu.Lock()
		if t.closers == nil {
			t.closers = make(map[uint64]func())
		}
		t.closers[id] = abortFn
		alreadyDraining := t.draining
		t.mu.Unlock()

		if alreadyDraining {
			go abortFn()
		}
	}
	finish = func() {
		doneOnce.Do(func() {
			t.mu.Lock()
			if t.draining && finalizeErr != nil {
				t.drainErrs = append(t.drainErrs, finalizeErr)
			}
			delete(t.closers, id)
			t.wsInFlight--
			if t.wsInFlight == 0 && t.wsZeroCh != nil {
				close(t.wsZeroCh)
				t.wsZeroCh = nil
			}
			t.mu.Unlock()
		})
	}
	return attach, setFinalizeErr, finish, true
}

// beginSyncFallback records one in-flight inline synchronous usage settlement.
// Safe under arbitrary concurrent 0<->1 transitions while WaitSyncFallbacks runs (H-2).
func (t *wsDrainTracker) beginSyncFallback() func() {
	t.mu.Lock()
	t.fallbackInFlight++
	t.mu.Unlock()

	var doneOnce sync.Once
	return func() {
		doneOnce.Do(func() {
			t.mu.Lock()
			t.fallbackInFlight--
			if t.fallbackInFlight == 0 && t.fallbackZeroCh != nil {
				close(t.fallbackZeroCh)
				t.fallbackZeroCh = nil
			}
			t.mu.Unlock()
		})
	}
}

func (t *wsDrainTracker) waitSessions(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		t.mu.Lock()
		if t.wsInFlight == 0 {
			t.mu.Unlock()
			return ctx.Err()
		}
		if t.wsZeroCh == nil {
			t.wsZeroCh = make(chan struct{})
		}
		ch := t.wsZeroCh
		t.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

func (t *wsDrainTracker) waitSyncFallbacks(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		t.mu.Lock()
		if t.fallbackInFlight == 0 {
			t.mu.Unlock()
			return ctx.Err()
		}
		if t.fallbackZeroCh == nil {
			t.fallbackZeroCh = make(chan struct{})
		}
		ch := t.fallbackZeroCh
		t.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

// drain stops accepting new WebSocket upgrades, concurrently aborts all active
// upgraded sessions (canceling their session contexts and closing transports),
// waits for every tracked WebSocket session to finish its settlement and deferred
// Redis cleanup, and then waits for any in-flight inline synchronous usage fallbacks.
// It returns an error ONLY if tracked producers failed to exit within ctx; per-session
// finalize errors (e.g. Live usage-log DB failures) are exposed separately via DrainErrors()
// so a single session failure never skips global Phase 2a/2b settlement flushes (M-2).
func (t *wsDrainTracker) drain(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	t.mu.Lock()
	wasDraining := t.draining
	t.draining = true
	if !wasDraining {
		if t.shutdownCh == nil {
			t.shutdownCh = make(chan struct{})
		}
		close(t.shutdownCh)
	}
	closers := make([]func(), 0, len(t.closers))
	for _, fn := range t.closers {
		if fn != nil {
			closers = append(closers, fn)
		}
	}
	t.mu.Unlock()

	for _, fn := range closers {
		cb := fn
		go cb()
	}

	if err := t.waitSessions(ctx); err != nil {
		return err
	}
	if err := t.waitSyncFallbacks(ctx); err != nil {
		return err
	}
	return nil
}

// DrainWebSockets rejects new WebSocket upgrades on this gateway handler,
// cancels/closes active upgraded connections immediately without blocking on
// peer Close handshakes, and waits until all active WebSocket sessions and
// in-flight inline usage fallback settlements exit (H-1 / H-2 / H-3 / H-4).
// A nil return means every tracked WS session and inline fallback has exited.
func (h *OpenAIGatewayHandler) DrainWebSockets(ctx context.Context) error {
	if h == nil {
		return nil
	}
	return h.wsDrain.drain(ctx)
}

// DrainErrors returns any terminal per-session finalize/persistence errors
// recorded while draining WebSocket sessions (e.g. Live usage-log DB errors),
// separated from DrainWebSockets() so main shutdown can report non-zero exit
// without setting ingressDrained=false for unrelated queued settlements (M-2).
func (h *OpenAIGatewayHandler) DrainErrors() error {
	if h == nil {
		return nil
	}
	return h.wsDrain.joinedDrainError()
}

// WaitSyncUsageFallbacks waits until every in-flight inline synchronous usage
// fallback finishes. Callers should invoke this AFTER both HTTP server shutdown
// and DrainWebSockets have returned (so zero HTTP or WS producers remain) (H-2).
func (h *OpenAIGatewayHandler) WaitSyncUsageFallbacks(ctx context.Context) error {
	if h == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return h.wsDrain.waitSyncFallbacks(ctx)
}
