package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/stretchr/testify/require"
)

func extTestPolicy(t *testing.T, s *RewardsService, revision int64, received time.Time) *extRewardsPolicySnapshot {
	t.Helper()
	var cards CardConfig
	cards.Enabled = true
	cards.Sources.API.Enabled = true
	cards.Sources.API.DailySoftCap = 10
	cards.Sources.API.MaxChance = 1
	cards.Sources.API.ImageMultiplier = 1
	cards.Sources.API.AfterCapMultiplier = 0
	cards.Sources.API.Curve = []CardCurvePoint{{Amount: 1, Chance: 1}, {Amount: 2, Chance: 1}}
	p, err := (ExtRewardsPolicy{Revision: revision, UpdatedAt: received, LedgerRetentionDays: 30, Timezone: "America/Los_Angeles", Cards: &cards}).snapshot(received)
	require.NoError(t, err)
	s.extPolicy.Store(p)
	return p
}

func TestExtRemoteCardDropSinkBatchesSigningCapAndShutdown(t *testing.T) {
	secret := strings.Repeat("w", 32)
	batches := make(chan []remoteCardEvent, 3)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if r.Method != "POST" || r.RequestURI != "/ext-internal/v1/cards/usage-events" || r.Header.Get("X-Sub2-Service") != "core-webhook" || r.Header.Get("X-Sub2-Ext-Assertion") != "" || r.Header.Get("X-Sub2-On-Behalf-Of") != "" {
			t.Error("unexpected webhook request metadata")
		}
		canonical := internalrequest.Canonical(r.Method, r.RequestURI, r.Header.Get("X-Sub2-Timestamp"), r.Header.Get("X-Sub2-Nonce"), "core-webhook", "", body)
		if r.Header.Get("X-Sub2-Nonce") == "" || r.Header.Get("X-Sub2-Signature") != internalrequest.Signature(canonical, secret) {
			t.Error("invalid webhook signature")
		}
		var payload struct {
			Events []remoteCardEvent `json:"events"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Error(err)
		}
		batches <- payload.Events
		_, _ = io.WriteString(w, `{"capped_user_ids":[7,99]}`)
	}))
	t.Cleanup(remote.Close)
	cfg := config.ExtBridgeConfig{Enabled: true, TargetBaseURL: remote.URL, TimeoutSec: 3, BridgeSecret: strings.Repeat("b", 32), WebhookSecret: secret,
		WebhookServiceName: "core-webhook", Modules: map[string]config.ExtBridgeModuleConfig{"rewards": {State: "ext"}}}
	now := time.Date(2026, 11, 1, 17, 0, 0, 0, time.UTC) // DST transition day
	s := newRewardsService(nil, nil, nil, nil)
	s.extCfg, s.now = cfg, func() time.Time { return now }
	r, err := newRemoteCardDropSink(s, cfg)
	require.NoError(t, err)
	s.remoteCards = r
	t.Cleanup(r.Stop)
	key := strings.Repeat("a", 129)
	ev := CardUsageEvent{UserID: 7, IdemKey: key, Image: true, Amount: 3, Detail: "image-model", At: now}
	s.OfferUsage(ev) // no policy -> skip
	p := extTestPolicy(t, s, 18, now.Add(-20*time.Minute))
	require.Equal(t, float64(1200), *s.ExtMetricsSnapshot().PolicySnapshotAgeSeconds)
	for i := 0; i < 64; i++ {
		s.OfferUsage(ev)
	}
	select {
	case batch := <-batches:
		require.Len(t, batch, 64)
		require.Equal(t, remoteCardEvent{UserID: 7, Source: cardImage, Key: normalizeCardKey(key), Detail: "image-model", At: now}, batch[0])
	case <-time.After(3 * time.Second):
		t.Fatal("missing webhook batch")
	}
	require.Eventually(t, func() bool { return r.cache.has(7, p.cards, now.Unix()) }, time.Second, time.Millisecond)
	require.False(t, r.cache.has(99, p.cards, now.Unix()))
	entry := r.cache.slot(7).Load()
	require.EqualValues(t, 25*60*60, entry.end-entry.start)
	require.False(t, r.cache.has(7, p.cards, entry.end))
	s.OfferUsage(ev) // capped at multiplier zero -> skip
	extTestPolicy(t, s, 19, now)
	s.OfferUsage(ev) // new revision -> old cap entry no longer matches
	select {
	case batch := <-batches:
		require.Len(t, batch, 1) // flush below the size threshold on the timer
	case <-time.After(2 * time.Second):
		t.Fatal("missing timer-flushed webhook batch")
	}
	extTestPolicy(t, s, 20, now)
	s.OfferUsage(ev)
	r.Stop()
	require.Len(t, batches, 1)
	require.Len(t, <-batches, 1)
}

func TestExtCardDropSinkQueueFullAndFrozen(t *testing.T) {
	s := newRewardsService(nil, nil, nil, nil)
	s.extCfg = config.ExtBridgeConfig{Enabled: true, Modules: map[string]config.ExtBridgeModuleConfig{"rewards": {State: "ext"}}}
	extTestPolicy(t, s, 1, time.Now())
	s.remoteCards = &RemoteCardDropSink{owner: s, queue: make(chan remoteCardEvent, remoteCardCapacity), cache: new(cardCappedCache)}
	s.OfferUsage(CardUsageEvent{UserID: 1, IdemKey: "team-hit", Amount: 5, TeamPrincipal: true})
	require.Empty(t, s.remoteCards.queue)
	event := CardUsageEvent{UserID: 1, IdemKey: "hit", Amount: 5}
	for i := 0; i < remoteCardCapacity+1; i++ {
		s.OfferUsage(event)
	}
	require.Len(t, s.remoteCards.queue, 8192)
	require.EqualValues(t, 1, s.ExtMetricsSnapshot().CardDropEventsDroppedTotal["queue_full"])
	s.extCfg.Modules["rewards"] = config.ExtBridgeModuleConfig{State: "frozen"}
	s.OfferUsage(event)
	s.remoteCards.OfferUsage(event)
	require.EqualValues(t, 2, s.ExtMetricsSnapshot().CardDropEventsDroppedTotal["frozen"])
	require.EqualValues(t, 1, s.ExtMetricsSnapshot().CardDropEventsDroppedTotal["queue_full"])
}
