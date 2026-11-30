package httputil

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// ErrLargeRequestBodyBusy is a temporary admission failure, not a size violation.
var ErrLargeRequestBodyBusy = errors.New("large request body capacity is busy")

// LargeRequestBodyGate limits how many large buffered gateway requests can be
// alive at once, independently of the byte budget shared with small requests.
type LargeRequestBodyGate struct {
	threshold int64
	active    chan struct{}
	waiters   chan struct{}
	wait      time.Duration
}

// NewLargeRequestBodyGate returns nil when the feature is disabled.
func NewLargeRequestBodyGate(threshold int64, maxActive, maxWaiters int, wait time.Duration) *LargeRequestBodyGate {
	if threshold <= 0 || maxActive <= 0 {
		return nil
	}
	return &LargeRequestBodyGate{
		threshold: threshold,
		active:    make(chan struct{}, maxActive),
		waiters:   make(chan struct{}, maxWaiters),
		wait:      wait,
	}
}

func (g *LargeRequestBodyGate) acquire(ctx context.Context, mayWait bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case g.active <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-g.active
			return err
		}
		return nil
	default:
	}
	if !mayWait || g.wait <= 0 {
		return ErrLargeRequestBodyBusy
	}
	select {
	case g.waiters <- struct{}{}:
		defer func() { <-g.waiters }()
	default:
		return ErrLargeRequestBodyBusy
	}
	// Keep the deadline local to admission; uploading and streaming keep ctx.
	waitCtx, cancel := context.WithTimeout(ctx, g.wait)
	defer cancel()
	select {
	case g.active <- struct{}{}:
		if waitCtx.Err() == nil {
			return nil
		}
		<-g.active
	case <-waitCtx.Done():
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return ErrLargeRequestBodyBusy
}

type largeRequestBodyKey struct{}
type largeRequestBodyWireLimitKey struct{}

type largeRequestBodyAdmission struct {
	gate      *LargeRequestBodyGate
	wireLimit int64
	mu        sync.Mutex
	owners    int
	active    bool
}

// WithLargeRequestBodyAdmission attaches a request lifetime without acquiring
// a slot. Admission happens at the first buffered body read (after auth).
func WithLargeRequestBodyAdmission(ctx context.Context, gate *LargeRequestBodyGate, wireLimit int64) (context.Context, func()) {
	if gate == nil || bodyAdmissionFromContext(ctx) != nil {
		return ctx, func() {}
	}
	a := &largeRequestBodyAdmission{gate: gate, wireLimit: wireLimit, owners: 1}
	return context.WithValue(ctx, largeRequestBodyKey{}, a), sync.OnceFunc(a.release)
}

func bodyAdmissionFromContext(ctx context.Context) *largeRequestBodyAdmission {
	a, _ := ctx.Value(largeRequestBodyKey{}).(*largeRequestBodyAdmission)
	return a
}

// WithLowerLargeRequestBodyWireLimit mirrors a tighter route MaxBytesReader for
// the gate's Content-Length precheck. It does not replace the actual wire cap.
func WithLowerLargeRequestBodyWireLimit(req *http.Request, limit int64) *http.Request {
	ctx := req.Context()
	a := bodyAdmissionFromContext(ctx)
	if a != nil && limit > 0 {
		current := a.maxWireBytes(ctx)
		if current <= 0 || limit < current {
			return req.WithContext(context.WithValue(ctx, largeRequestBodyWireLimitKey{}, limit))
		}
	}
	return req
}

func (a *largeRequestBodyAdmission) maxWireBytes(ctx context.Context) int64 {
	if a == nil {
		return 0
	}
	if limit, ok := ctx.Value(largeRequestBodyWireLimitKey{}).(int64); ok {
		return limit
	}
	return a.wireLimit
}

func (a *largeRequestBodyAdmission) admit(ctx context.Context, size int64, mayWait bool) error {
	if a == nil || size <= a.gate.threshold {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.owners == 0 {
		return ErrLargeRequestBodyBusy
	}
	if !a.active {
		if err := a.gate.acquire(ctx, mayWait); err != nil {
			return err
		}
		a.active = true
	}
	return nil
}

func (a *largeRequestBodyAdmission) unadmittedThreshold(sizeLimit int64) int64 {
	if a == nil || (sizeLimit > 0 && sizeLimit <= a.gate.threshold) {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active {
		return 0
	}
	return a.gate.threshold
}

func retainLargeRequestBodyAdmission(ctx context.Context) func() {
	a := bodyAdmissionFromContext(ctx)
	if a == nil {
		return func() {}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.owners == 0 {
		return func() {}
	}
	a.owners++
	return sync.OnceFunc(a.release)
}

func (a *largeRequestBodyAdmission) release() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.owners--
	if a.owners == 0 && a.active {
		<-a.gate.active
		a.active = false
	}
}
