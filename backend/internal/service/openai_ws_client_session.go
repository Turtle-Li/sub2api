package service

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	coderws "github.com/coder/websocket"
)

const (
	openAIWSClientSessionContextKey = "openai_ws_client_session"
	openAIWSClientQueueFrames       = 8
	openAIWSClientQueueBytes        = 128 << 20
	openAIWSClientCloseGrace        = 200 * time.Millisecond
)

var (
	ErrOpenAIWSClientGone             = errors.New("openai websocket client disconnected")
	ErrOpenAIWSClientGoneDrainExpired = errors.New("openai websocket client disconnect drain expired")
	errOpenAIWSClientQueueFull        = errors.New("openai websocket client receive queue is full")
)

type openAIWSQueueBudget struct {
	used  atomic.Int64
	limit int64
}

var processOpenAIWSQueueBudget = &openAIWSQueueBudget{limit: 256 << 20}

func (b *openAIWSQueueBudget) reserve(n int64) bool {
	for {
		used := b.used.Load()
		if n > b.limit-used {
			return false
		}
		if b.used.CompareAndSwap(used, used+n) {
			return true
		}
	}
}

// OpenAIWSClientSession owns the only Read on an accepted connection. A request
// attempt owns neither this reader nor the queue: both survive account changes.
type OpenAIWSClientSession struct {
	conn      *coderws.Conn
	transport *OpenAIWSClientTransport
	peer      context.Context
	peerGone  context.CancelCauseFunc
	ready     chan struct{}
	readDone  chan struct{}
	stopRead  context.CancelFunc
	closeOnce sync.Once

	mu              sync.Mutex
	queue           [openAIWSClientQueueFrames]openAIWSClientReadResult
	head, count     int
	bytes, maxBytes int64
	budget          *openAIWSQueueBudget
	peerAt          time.Time
	peerCloseFrame  bool
}

var openAIWSClientSessions = struct {
	sync.Mutex
	sessions map[*coderws.Conn]*OpenAIWSClientSession
}{sessions: make(map[*coderws.Conn]*OpenAIWSClientSession)}

// NewOpenAIWSClientSession must be called before the first Read. The handler
// supplies its hijacked transport; direct proxy callers can reuse the session
// keyed by their conn (and still own the outer connection lifetime).
func NewOpenAIWSClientSession(conn *coderws.Conn, transport *OpenAIWSClientTransport, readLimit int64) *OpenAIWSClientSession {
	openAIWSClientSessions.Lock()
	defer openAIWSClientSessions.Unlock()
	if existing := openAIWSClientSessions.sessions[conn]; existing != nil {
		return existing
	}
	peer, peerGone := context.WithCancelCause(context.Background())
	readCtx, stopRead := context.WithCancel(context.Background())
	maxBytes := int64(openAIWSClientQueueBytes)
	if readLimit > maxBytes {
		maxBytes = readLimit
	}
	s := &OpenAIWSClientSession{
		conn: conn, transport: transport, peer: peer, peerGone: peerGone,
		ready: make(chan struct{}, 1), readDone: make(chan struct{}), stopRead: stopRead,
		maxBytes: maxBytes, budget: processOpenAIWSQueueBudget,
	}
	if transport != nil {
		transport.onPeerClose = func(err error, closeFrame bool) { s.signalPeer(err, closeFrame) }
	}
	openAIWSClientSessions.sessions[conn] = s
	go s.read(readCtx)
	return s
}

func LookupOpenAIWSClientSession(conn *coderws.Conn) *OpenAIWSClientSession {
	openAIWSClientSessions.Lock()
	defer openAIWSClientSessions.Unlock()
	return openAIWSClientSessions.sessions[conn]
}

func (s *OpenAIWSClientSession) unregister() {
	openAIWSClientSessions.Lock()
	defer openAIWSClientSessions.Unlock()
	if openAIWSClientSessions.sessions[s.conn] == s {
		delete(openAIWSClientSessions.sessions, s.conn)
	}
}

func (s *OpenAIWSClientSession) read(ctx context.Context) {
	defer close(s.readDone)
	defer s.stopRead()
	// Direct callers may close their conn without calling CloseAndJoin. The
	// managed handler keeps its registration until it has joined this reader.
	if s.transport == nil {
		defer s.unregister()
	}
	for {
		mt, data, err := s.conn.Read(ctx)
		if err != nil {
			s.signalPeer(err, false)
			return
		}
		s.mu.Lock()
		if s.peer.Err() != nil {
			s.mu.Unlock()
			return
		}
		if s.count == len(s.queue) || int64(len(data)) > s.maxBytes-s.bytes || !s.budget.reserve(int64(len(data))) {
			s.mu.Unlock()
			s.signalPeer(NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "too many queued websocket messages", errOpenAIWSClientQueueFull), false)
			s.Abort()
			return
		}
		s.queue[(s.head+s.count)%len(s.queue)] = openAIWSClientReadResult{messageType: mt, payload: data}
		s.count++
		s.bytes += int64(len(data))
		s.mu.Unlock()
		select {
		case s.ready <- struct{}{}:
		default:
		}
	}
}

func (s *OpenAIWSClientSession) signalPeer(err error, closeFrame bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peer.Err() != nil {
		return
	}
	s.peerAt = time.Now()
	s.peerCloseFrame = closeFrame
	clear(s.queue[:])
	if s.bytes != 0 {
		s.budget.used.Add(-s.bytes)
	}
	s.count, s.bytes = 0, 0
	s.peerGone(err)
}

func (s *OpenAIWSClientSession) PeerDone() <-chan struct{} { return s.peer.Done() }
func (s *OpenAIWSClientSession) PeerErr() error            { return context.Cause(s.peer) }

func (s *OpenAIWSClientSession) peerClosedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peerAt
}

// AdmissionContext cancels only work that has not submitted a turn. An active
// upstream relay instead uses the peer timestamp to choose a bounded drain.
func (s *OpenAIWSClientSession) AdmissionContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	stop := context.AfterFunc(s.peer, func() {
		cancel(ErrOpenAIWSClientGone)
		close(done)
	})
	if s.PeerErr() != nil {
		cancel(ErrOpenAIWSClientGone)
	}
	return ctx, func() {
		if !stop() {
			<-done
		}
		cancel(nil)
	}
}

func (s *OpenAIWSClientSession) Next(ctx context.Context) (coderws.MessageType, []byte, error) {
	return s.next(ctx, nil, nil, nil)
}

// A single consumer advances the FIFO. Recheck peer/control state under the
// same lock as the pop: readiness never wins over an already observed close.
func (s *OpenAIWSClientSession) next(ctx context.Context, deadline <-chan time.Time, start <-chan struct{}, onStart func() <-chan time.Time) (coderws.MessageType, []byte, error) {
	for {
		s.mu.Lock()
		err := context.Cause(ctx)
		if err == nil {
			err = s.PeerErr()
		}
		if err != nil {
			s.mu.Unlock()
			return 0, nil, err
		}
		if s.count != 0 {
			frame := s.queue[s.head]
			s.queue[s.head] = openAIWSClientReadResult{}
			s.head = (s.head + 1) % len(s.queue)
			s.count--
			s.bytes -= int64(len(frame.payload))
			s.budget.used.Add(-int64(len(frame.payload)))
			s.mu.Unlock()
			return frame.messageType, frame.payload, nil
		}
		s.mu.Unlock()
		select {
		case <-s.ready:
		case <-s.PeerDone():
		case <-ctx.Done():
		case <-start:
			deadline = onStart()
		case <-deadline:
			if cause := context.Cause(ctx); cause != nil {
				return 0, nil, cause
			}
			if err := s.PeerErr(); err != nil {
				return 0, nil, err
			}
			return 0, nil, context.DeadlineExceeded
		}
	}
}

// WriteMessage sends frames using the connection owned by this session.
func (s *OpenAIWSClientSession) WriteMessage(ctx context.Context, typ coderws.MessageType, payload []byte) error {
	return s.conn.Write(ctx, typ, payload)
}

// writeContext bounds a downstream frame write against control cancellation,
// deadline expiry, and abrupt peer disconnects, without letting either a clean
// WebSocket Close frame or a graceful 1013 control close abort coder/websocket
// before it finishes flushing the in-flight frame and sends its Close handshake.
func (s *OpenAIWSClientSession) writeContext(parent context.Context, deadline time.Time) (context.Context, func()) {
	base, cancelDeadline := context.WithDeadline(context.WithoutCancel(parent), deadline)
	ctx, cancel := context.WithCancelCause(base)
	if parent.Err() != nil {
		cancel(context.Cause(parent))
		return ctx, func() {
			cancel(nil)
			cancelDeadline()
		}
	}
	if s.PeerErr() != nil {
		cancel(ErrOpenAIWSClientGone)
		return ctx, func() {
			cancel(nil)
			cancelDeadline()
		}
	}
	var (
		mu                sync.Mutex
		stopped           bool
		graceTimer        *time.Timer
		controlGraceTimer *time.Timer
	)
	peerDone := make(chan struct{})
	stopPeer := context.AfterFunc(s.peer, func() {
		defer close(peerDone)
		s.mu.Lock()
		allowACK, at := s.peerCloseFrame, s.peerAt
		s.mu.Unlock()
		if !allowACK {
			cancel(ErrOpenAIWSClientGone)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		remaining := time.Until(at.Add(openAIWSClientCloseGrace))
		if remaining <= 0 {
			cancel(ErrOpenAIWSClientGone)
			return
		}
		graceTimer = time.AfterFunc(remaining, func() {
			cancel(ErrOpenAIWSClientGone)
		})
	})
	parentDone := make(chan struct{})
	stopParent := context.AfterFunc(parent, func() {
		defer close(parentDone)
		cause := context.Cause(parent)
		gracefulRetryClose := errors.Is(cause, ErrOpenAIWSIngressLeaseLost) || IsOpenAIWSSessionPreemptedError(cause)
		if !gracefulRetryClose {
			cancel(cause)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		controlGraceTimer = time.AfterFunc(openAIWSClientCloseGrace, func() {
			cancel(cause)
		})
	})
	return ctx, func() {
		if !stopPeer() {
			<-peerDone
		}
		if !stopParent() {
			<-parentDone
		}
		mu.Lock()
		stopped = true
		if graceTimer != nil {
			graceTimer.Stop()
		}
		if controlGraceTimer != nil {
			controlGraceTimer.Stop()
		}
		mu.Unlock()
		cancel(nil)
		cancelDeadline()
	}
}

// Abort interrupts I/O even if coder/websocket is already inside Close.
func (s *OpenAIWSClientSession) Abort() {
	if s.transport != nil {
		_ = s.transport.Close()
	} else {
		// Legacy direct callers have no hijack handle. Canceling an active
		// Read invokes coder/websocket's internal hard close, even while a
		// graceful Close already owns its public closing flag.
		s.stopRead()
		_ = s.conn.CloseNow()
	}
}

// Close is shared by normal policy closes, lease loss, and OAuth preemption.
// With a hijacked transport we never wait on the library's 5s+5s handshake.
func (s *OpenAIWSClientSession) Close(status coderws.StatusCode, reason string) error {
	s.closeOnce.Do(func() {
		defer s.unregister()
		if s.PeerErr() != nil {
			s.finishPeerClose()
			return
		}
		reason = truncateString(strings.TrimSpace(reason), 120)
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			_ = s.conn.Close(status, reason)
		}()
		timer := time.NewTimer(openAIWSClientCloseGrace)
		defer timer.Stop()
		select {
		case <-finished:
		case <-timer.C:
			s.Abort()
			<-finished
		}
		<-s.readDone
	})
	return nil
}

func (s *OpenAIWSClientSession) CloseAndJoin() {
	s.closeOnce.Do(func() {
		defer s.unregister()
		s.finishPeerClose()
	})
}

func (s *OpenAIWSClientSession) finishPeerClose() {
	s.mu.Lock()
	allowACK, at := s.peerCloseFrame, s.peerAt
	s.mu.Unlock()
	if allowACK {
		timer := time.NewTimer(time.Until(at.Add(openAIWSClientCloseGrace)))
		defer timer.Stop()
		select {
		case <-s.readDone:
			return
		case <-timer.C:
		}
	}
	s.Abort()
	<-s.readDone
	_ = s.conn.CloseNow()
}

// OpenAIWSClientTransport observes an inbound Close at the transport boundary.
// coder/websocket reports it to Read only *after* writing its ACK, which can
// wait on a backpressured writer. This tap only follows frame boundaries; the
// library still owns validation, unmasking, decompression, and the handshake.
type OpenAIWSClientTransport struct {
	net.Conn
	reader      io.Reader
	onPeerClose func(error, bool)
	closeOnce   sync.Once
	header      [10]byte
	headerBytes int
	remaining   uint64
	closeFrame  bool
}

func NewOpenAIWSClientTransport(conn net.Conn, reader io.Reader) *OpenAIWSClientTransport {
	return &OpenAIWSClientTransport{Conn: conn, reader: reader}
}

func (t *OpenAIWSClientTransport) Read(p []byte) (int, error) {
	n, err := t.reader.Read(p)
	if t.onPeerClose != nil {
		t.observe(p[:n])
		if err != nil {
			t.onPeerClose(err, false)
		}
	}
	return n, err
}

func (t *OpenAIWSClientTransport) observe(data []byte) {
	for len(data) != 0 {
		if t.remaining > 0 {
			n := min(t.remaining, uint64(len(data)))
			t.remaining -= n
			data = data[n:]
			if t.remaining == 0 && t.closeFrame {
				_ = t.SetWriteDeadline(time.Now().Add(openAIWSClientCloseGrace))
				t.onPeerClose(ErrOpenAIWSClientGone, true)
				return
			}
			continue
		}
		want := 2
		if t.headerBytes >= 2 {
			switch t.header[1] & 127 {
			case 126:
				want = 4
			case 127:
				want = 10
			}
		}
		n := copy(t.header[t.headerBytes:want], data)
		t.headerBytes += n
		data = data[n:]
		if t.headerBytes < 2 {
			return
		}
		length := uint64(t.header[1] & 127)
		switch length {
		case 126:
			if t.headerBytes < 4 {
				continue
			}
			length = uint64(binary.BigEndian.Uint16(t.header[2:4]))
		case 127:
			if t.headerBytes < 10 {
				continue
			}
			length = binary.BigEndian.Uint64(t.header[2:10]) & (1<<63 - 1)
		}
		masked := t.header[1]&128 != 0
		t.closeFrame = t.header[0] == 0x88 && masked && t.headerBytes == 2 && length != 1
		if masked {
			length += 4
		}
		t.headerBytes = 0
		t.remaining = length
	}
}

func (t *OpenAIWSClientTransport) Close() error {
	t.closeOnce.Do(func() { hardCloseOpenAIWSNetConn(t.Conn) })
	return nil
}

func hardCloseOpenAIWSNetConn(conn net.Conn) {
	// tls.Conn.Close can itself wait to send close_notify. Close the socket.
	for conn != nil {
		wrapped, ok := conn.(interface{ NetConn() net.Conn })
		if !ok {
			break
		}
		inner := wrapped.NetConn()
		if inner == nil || inner == conn {
			break
		}
		conn = inner
	}
	if conn != nil {
		_ = conn.Close()
	}
}
