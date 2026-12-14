package attachment_gateway

import (
	"sync"
	"time"
)

// URLBreaker belongs to the shared storage destination, not an upstream
// account. The zero value is ready for use. Never hold mu across I/O.
type URLBreaker struct {
	mu           sync.Mutex
	now          func() time.Time
	first, until time.Time
	level        int
	probing      bool
	epoch        uint64
}

type URLPermit struct {
	breaker  *URLBreaker
	epoch    uint64
	finished bool // protected by breaker.mu
}

func (b *URLBreaker) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *URLBreaker) Acquire() (*URLPermit, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := "closed"
	if b.level > 0 {
		if b.clock().Before(b.until) {
			return nil, "open"
		}
		if b.probing {
			return nil, "probe_busy"
		}
		b.probing, state = true, "half_open"
	}
	return &URLPermit{breaker: b, epoch: b.epoch}, state
}

type URLOutcome int

const (
	URLInconclusive URLOutcome = iota // no upload, admission failure, cancellation, unrelated error
	URLDownloaded
	URLDownloadFailed
)

// Finish is idempotent. Late results from the burst that opened the breaker
// cannot extend its cooldown or close a newer probe.
func (p *URLPermit) Finish(outcome URLOutcome) (state string, cooldown time.Duration) {
	if p == nil {
		return "skipped", 0
	}
	b := p.breaker
	b.mu.Lock()
	defer b.mu.Unlock()
	if p.finished || b.epoch != p.epoch {
		return "stale", 0
	}
	p.finished = true
	if b.probing {
		b.probing = false
		if outcome == URLInconclusive {
			return "half_open", 0
		}
		if outcome == URLDownloaded {
			b.level, b.until = 0, time.Time{}
			b.epoch++
			return "recovered", 0
		}
	}
	if outcome != URLDownloadFailed {
		return "closed", 0
	}
	now := b.clock()
	if b.level == 0 && (b.first.IsZero() || now.Sub(b.first) > 2*time.Minute) {
		b.first = now
		return "closed", 0
	}
	backoff := [...]time.Duration{10 * time.Minute, 30 * time.Minute, time.Hour}
	b.level = min(b.level+1, len(backoff))
	cooldown = backoff[b.level-1]
	b.until, b.first = now.Add(cooldown), time.Time{}
	b.epoch++
	return "open", cooldown
}
