package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
)

type CardSource string

const (
	cardAPI   CardSource = "api_usage"
	cardImage CardSource = "image_usage"
)

type CardUsageEvent struct {
	UserID          int64
	Amount          float64
	Image           bool
	IdemKey, Detail string
	At              time.Time
	TeamPrincipal   bool
}

type CardDropSink interface{ OfferUsage(CardUsageEvent) }

type cardSinkPointer struct{ p atomic.Pointer[CardDropSink] }

func (p *cardSinkPointer) set(s CardDropSink) {
	if s == nil {
		p.p.Store(nil)
		return
	}
	p.p.Store(&s)
}

func (p *cardSinkPointer) get() CardDropSink {
	if p := p.p.Load(); p != nil {
		return *p
	}
	return nil
}

type cardCappedEntry struct{ uid, revision, start, end int64 }

// Direct-mapped, bounded, advisory cache. Collisions only cause an extra remote
// cap check; revision and local-day boundaries prevent false hits after a config/day change.
type cardCappedCache [1 << 17]atomic.Pointer[cardCappedEntry]

func (c *cardCappedCache) slot(uid int64) *atomic.Pointer[cardCappedEntry] {
	return &c[(uint64(uid)*11400714819323198485)>>(64-17)]
}

func (c *cardCappedCache) has(uid int64, snap *cardSnapshot, now int64) bool {
	e := c.slot(uid).Load()
	return e != nil && e.uid == uid && e.revision == snap.revision && now >= e.start && now < e.end
}

func normalizeCardKey(key string) string {
	if utf8.RuneCountInString(key) <= 128 && utf8.ValidString(key) && !strings.ContainsRune(key, 0) {
		return key
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(key)))
}

func cardDetail(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
	n := 0
	for i := range s {
		if n == 64 {
			return s[:i]
		}
		n++
	}
	return s
}

const remoteCardCapacity = 8192
const remoteCardBatchSize = 64

type remoteCardEvent struct {
	UserID   int64      `json:"user_id"`
	Source   CardSource `json:"source"`
	Key      string     `json:"idempotency_key"`
	Detail   string     `json:"detail"`
	At       time.Time  `json:"at"`
	revision int64
}

type RemoteCardDropSink struct {
	owner *RewardsService
	cfg   config.ExtBridgeConfig
	url   *url.URL
	http  *http.Client
	queue chan remoteCardEvent
	cache *cardCappedCache

	mu       sync.RWMutex
	closed   bool
	stop     chan struct{}
	done     chan struct{}
	cancel   context.CancelFunc
	stopOnce sync.Once
}

var _ CardDropSink = (*RemoteCardDropSink)(nil)
var _ CardDropSink = (*RewardsService)(nil)

func newRemoteCardDropSink(s *RewardsService, cfg config.ExtBridgeConfig) (*RemoteCardDropSink, error) {
	u, err := cfg.TargetOrigin()
	if err != nil {
		return nil, err
	}
	u.Path = "/ext-internal/v1/cards/usage-events"
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.Proxy = nil
	ctx, cancel := context.WithCancel(context.Background())
	r := &RemoteCardDropSink{owner: s, cfg: cfg, url: u, queue: make(chan remoteCardEvent, remoteCardCapacity), cache: new(cardCappedCache),
		stop: make(chan struct{}), done: make(chan struct{}), cancel: cancel, http: &http.Client{Transport: transport,
			Timeout: time.Duration(cfg.TimeoutSec) * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	go r.run(ctx)
	return r, nil
}

func (s *RewardsService) RewardsModuleState() string { return s.extCfg.ModuleState("rewards") }

// OfferUsage dispatches usage events to the extension card drop sink when active.
func (s *RewardsService) OfferUsage(ev CardUsageEvent) {
	switch s.RewardsModuleState() {
	case "frozen":
		s.extMetrics.drop("frozen", 1)
	case "ext":
		if s.remoteCards != nil {
			s.remoteCards.OfferUsage(ev)
		}
	}
}

func (r *RemoteCardDropSink) OfferUsage(ev CardUsageEvent) {
	if r.owner.RewardsModuleState() != "ext" {
		if r.owner.RewardsModuleState() == "frozen" {
			r.owner.extMetrics.drop("frozen", 1)
		}
		return
	}
	snapshot := r.owner.extPolicy.Load()
	if snapshot == nil || !snapshot.cards.usageEnabled || ev.TeamPrincipal || ev.UserID <= 0 || ev.IdemKey == "" {
		return
	}
	snap := snapshot.cards
	if ev.At.IsZero() {
		ev.At = r.owner.now()
	}
	p := snap.usageChance(ev.Amount, ev.Image)
	if r.cache.has(ev.UserID, snap, ev.At.Unix()) {
		p *= snap.cfg.Sources.API.AfterCapMultiplier
	}
	if p <= 0 || rand.Float64() >= p {
		return
	}
	source := cardAPI
	if ev.Image {
		source = cardImage
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		r.owner.extMetrics.drop("shutdown", 1)
		return
	}
	select {
	case r.queue <- remoteCardEvent{UserID: ev.UserID, Source: source, Key: normalizeCardKey(ev.IdemKey), Detail: cardDetail(ev.Detail), At: ev.At.UTC(), revision: snap.revision}:
	default:
		r.owner.extMetrics.drop("queue_full", 1)
	}
}

func (r *RemoteCardDropSink) Stop() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		close(r.stop)
		r.mu.Unlock()
		deadline := time.AfterFunc(5*time.Second, r.cancel)
		<-r.done
		deadline.Stop()
		r.cancel()
		r.http.CloseIdleConnections()
	})
}

func (r *RemoteCardDropSink) run(ctx context.Context) {
	defer close(r.done)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	batch := make([]remoteCardEvent, 0, remoteCardBatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		switch {
		case r.owner.RewardsModuleState() != "ext":
			r.owner.extMetrics.drop("frozen", uint64(len(batch)))
		case ctx.Err() != nil:
			r.owner.extMetrics.drop("shutdown", uint64(len(batch)))
		case r.send(ctx, batch) != nil:
			r.owner.extMetrics.drop("webhook_failed", uint64(len(batch)))
		}
		batch = batch[:0]
	}
	for {
		select {
		case <-r.stop:
			for {
				select {
				case event := <-r.queue:
					batch = append(batch, event)
					if len(batch) == remoteCardBatchSize {
						flush()
					}
				default:
					flush()
					return
				}
			}
		case event := <-r.queue:
			batch = append(batch, event)
			if len(batch) == remoteCardBatchSize {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func (r *RemoteCardDropSink) send(ctx context.Context, events []remoteCardEvent) error {
	const bodyLimit = 512 << 10
	keys, err := r.cfg.ReadWebhookSigningKeys()
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		Events []remoteCardEvent `json:"events"`
	}{events})
	if err != nil || len(body) >= bodyLimit {
		return errors.New("invalid extension card event batch")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if err := internalrequest.Sign(request, body, r.cfg.WebhookServiceName, keys.Secret, "", r.owner.now()); err != nil {
		return err
	}
	policy := r.owner.extPolicy.Load()
	response, err := r.http.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return errors.New("extension card events rejected")
	}
	var result struct {
		Capped []int64 `json:"capped_user_ids"`
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, bodyLimit))
	if err != nil || len(data) >= bodyLimit || json.Unmarshal(data, &result) != nil || result.Capped == nil {
		return errors.New("invalid extension card event acknowledgement")
	}
	current := r.owner.extPolicy.Load()
	if policy == nil || current == nil || current.policy.Revision != policy.policy.Revision {
		return nil
	}
	snap := current.cards
	now := r.owner.now().In(snap.loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, snap.loc)
	end := start.AddDate(0, 0, 1)
	sameDay := make(map[int64]bool, len(events))
	for _, event := range events {
		ok := event.revision == snap.revision && !event.At.Before(start) && event.At.Before(end)
		if previous, exists := sameDay[event.UserID]; exists {
			ok = ok && previous
		}
		sameDay[event.UserID] = ok
	}
	for _, uid := range result.Capped {
		if sameDay[uid] {
			r.cache.slot(uid).Store(&cardCappedEntry{uid: uid, revision: snap.revision, start: start.Unix(), end: end.Unix()})
		}
	}
	return nil
}
