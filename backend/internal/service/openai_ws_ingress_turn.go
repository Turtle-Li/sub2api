package service

import (
	"context"
	"errors"
	"time"
)

const (
	openAIWSIngressSilentDrain = 750 * time.Millisecond
	openAIWSIngressActiveDrain = 3 * time.Second
)

var (
	ErrOpenAIWSBareErrorSettleExpired    = errors.New("openai websocket bare error settlement expired")
	ErrOpenAIWSRelayInterruptedWithUsage = errors.New("openai websocket upstream relay stopped with observed usage")
)

// Per-connection hooks can inject shorter windows in tests without sharing
// timer state with other connections in the process.
type openAIWSIngressDrainWindows struct {
	silent time.Duration
	active time.Duration
}

// Ingress settlement has a stricter lifetime than ordinary HTTP-side account
// updates, which may deliberately outlive their requester.
type openAIWSBoundAccountStateKey struct{}

func withOpenAIWSBoundAccountState(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAIWSBoundAccountStateKey{}, true)
}

type openAIWSIngressTurnPhase uint8

const (
	openAIWSIngressAdmitting openAIWSIngressTurnPhase = iota
	openAIWSIngressSending
	openAIWSIngressRelaying
	openAIWSIngressSettling
	openAIWSIngressFinalized
)

// Only the forwarding goroutine changes this state. The reader publishes a
// timestamp, not a competing settlement callback.
type openAIWSIngressTurn struct {
	phase         openAIWSIngressTurnPhase
	admission     context.Context
	preflight     context.Context
	stopPreflight context.CancelFunc
	stop          func()
	windows       openAIWSIngressDrainWindows
	peerAt        time.Time
	bareUntil     time.Time
	firstOutput   time.Time
	lastAdvance   time.Time
	acknowledged  bool
}

func newOpenAIWSIngressTurn(control context.Context, session *OpenAIWSClientSession, budget time.Duration, windows openAIWSIngressDrainWindows) *openAIWSIngressTurn {
	admission, stopAdmission := session.AdmissionContext(control)
	if windows.silent <= 0 {
		windows.silent = openAIWSIngressSilentDrain
	}
	if windows.active <= 0 {
		windows.active = openAIWSIngressActiveDrain
	}
	turn := &openAIWSIngressTurn{admission: admission, windows: windows}
	turn.startPreflight(budget)
	turn.stop = func() { turn.stopPreflight(); stopAdmission() }
	return turn
}

// A queued admission has a separate budget; start upstream preflight once the
// queue returns. Relay deadlines and same-turn retry deadlines never roll.
func (t *openAIWSIngressTurn) startPreflight(budget time.Duration) {
	if t.stopPreflight != nil {
		t.stopPreflight()
	}
	t.preflight, t.stopPreflight = context.WithTimeout(t.admission, budget)
}

// The send starts only after the last admission step, ordered with the
// reader's publication of peer closure. The write itself remains cancellable.
func (t *openAIWSIngressTurn) beginSend(s *OpenAIWSClientSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cause := context.Cause(t.admission); cause != nil {
		return cause
	}
	if s.PeerErr() != nil {
		return ErrOpenAIWSClientGone
	}
	t.phase = openAIWSIngressSending
	return nil
}

func (t *openAIWSIngressTurn) sent(now time.Time, firstOutputTimeout time.Duration) {
	t.phase = openAIWSIngressRelaying
	t.lastAdvance = now
	t.firstOutput = time.Time{}
	if firstOutputTimeout > 0 {
		t.firstOutput = now.Add(firstOutputTimeout)
	}
	t.bareUntil = time.Time{}
	t.acknowledged = false
}

func (t *openAIWSIngressTurn) advance(now time.Time, acknowledged, output bool) {
	if (acknowledged && !t.acknowledged) || output {
		t.acknowledged = true
		t.lastAdvance = now
	}
	if output {
		t.firstOutput = time.Time{}
	}
}

func earlierOpenAIWSDeadline(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

func (t *openAIWSIngressTurn) deadline(readTimeout time.Duration) (time.Time, error) {
	if !t.peerAt.IsZero() {
		window := t.windows.silent
		if t.acknowledged || !t.bareUntil.IsZero() {
			window = t.windows.active
		}
		return earlierOpenAIWSDeadline(t.peerAt.Add(window), t.bareUntil), ErrOpenAIWSClientGoneDrainExpired
	}
	if !t.bareUntil.IsZero() {
		return t.bareUntil, ErrOpenAIWSBareErrorSettleExpired
	}
	deadline := t.lastAdvance.Add(readTimeout)
	return earlierOpenAIWSDeadline(deadline, t.firstOutput), context.DeadlineExceeded
}
