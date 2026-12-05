package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCardPackRejectsMalformedRequestsBeforeDatabase(t *testing.T) {
	s := new(CardCollectionService)
	id := uuid.NewString()
	zero, negative, aboveMax, huge := 0, -1, 11, math.MaxInt
	for _, tc := range []struct {
		name string
		req  CardOpenRequest
	}{
		{"missing ID", CardOpenRequest{PackType: "all"}},
		{"nil UUID", CardOpenRequest{RequestID: uuid.Nil.String(), PackType: "all"}},
		{"noncanonical UUID", CardOpenRequest{RequestID: strings.ReplaceAll(id, "-", ""), PackType: "all"}},
		{"empty quantity", CardOpenRequest{RequestID: id, PackType: "all", Quantity: &zero}},
		{"negative quantity", CardOpenRequest{RequestID: id, PackType: "gift", Quantity: &negative}},
		{"above batch limit", CardOpenRequest{RequestID: id, PackType: "all", Quantity: &aboveMax}},
		{"overflow-sized quantity", CardOpenRequest{RequestID: id, PackType: "premium", Quantity: &huge}},
		{"unknown pack", CardOpenRequest{RequestID: id, PackType: "inventory"}},
		{"wrong-case pack", CardOpenRequest{RequestID: id, PackType: "All"}},
		{"empty series", CardOpenRequest{RequestID: id, PackType: "series"}},
		{"invalid series", CardOpenRequest{RequestID: id, PackType: "series", SeriesKey: "INVALID"}},
		{"gift spoofing a series", CardOpenRequest{RequestID: id, PackType: "gift", SeriesKey: "protocol_chronicles"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := s.OpenPacks(context.Background(), 1, tc.req)
			require.Nil(t, out)
			require.Equal(t, "INVALID_REWARD_REQUEST", infraerrors.Reason(err))
		})
	}
	normalized, err := normalizeCardRequestID(strings.ToUpper(id))
	require.NoError(t, err)
	require.Equal(t, id, normalized)
}

func TestCardPackDebitAndShardCreditBoundaries(t *testing.T) {
	w := cardWallet{Shards: math.MaxInt64, Packs: 1}
	before := w
	_, err := w.debitPack(cardPackPremium, math.MaxInt64, 2)
	require.ErrorIs(t, err, errCardUnavailable)
	require.Equal(t, before, w)
	_, err = w.debitPack(cardPackAll, 0, 1)
	require.ErrorIs(t, err, errCardUnavailable)
	require.Equal(t, before, w)
	_, err = w.debitPack(cardPackAll, 1, 0)
	require.Equal(t, "INVALID_REWARD_REQUEST", infraerrors.Reason(err))
	require.Equal(t, before, w)
	require.Equal(t, "WALLET_CAPACITY", infraerrors.Reason(w.creditShards(1)))
	require.Equal(t, before, w)
	cost, err := w.debitPack(cardPackGift, 123, 1)
	require.NoError(t, err)
	require.Zero(t, cost)
	require.Zero(t, w.Packs)
	require.Equal(t, before.Shards, w.Shards)
	_, err = w.debitPack(cardPackGift, 0, 1)
	require.Equal(t, "NO_UNOPENED_PACKS", infraerrors.Reason(err))
	cost, err = w.debitPack(cardPackAll, math.MaxInt64, 1)
	require.NoError(t, err)
	require.Equal(t, int64(math.MaxInt64), cost)
	require.Zero(t, w.Shards)
}

func cardTestConfig(t testing.TB) RewardSystemConfig {
	t.Helper()
	raw, err := migrations.FS.ReadFile("301_rewards_and_games.sql")
	require.NoError(t, err)
	var cfg RewardSystemConfig
	require.NoError(t, json.Unmarshal([]byte(strings.Split(string(raw), "$seed$")[1]), &cfg))
	cfg.Cards = defaultCardConfig()
	return cfg
}

func TestCardsDefaultsAndCurve(t *testing.T) {
	cfg := cardTestConfig(t)
	require.NoError(t, cfg.validate())
	raw, err := migrations.FS.ReadFile("302_card_collection.sql")
	require.NoError(t, err)
	require.JSONEq(t, string(defaultCardConfigJSON), strings.Split(string(raw), "$cards$")[1])
	snap, err := newCardSnapshot(RewardConfigView{Revision: 2, Config: cfg}, []CardCatalogItem{})
	require.NoError(t, err)
	for _, point := range cfg.Cards.Sources.API.Curve {
		require.InDelta(t, point.Chance, snap.usageChance(point.Amount, false), 1e-12)
	}
	require.InDelta(t, 0.001, snap.usageChance(0.0005, false), 1e-12)
	require.InDelta(t, 0.007, snap.usageChance(0.01, false), 1e-12)
	require.InDelta(t, 0.06, snap.usageChance(1e6, false), 1e-12)
	require.Zero(t, snap.usageChance(math.NaN(), false))
	require.Zero(t, snap.usageChance(math.Inf(1), false))
	require.Zero(t, snap.usageChance(0, false))
	snap.cfg.Sources.API.ImageMultiplier = 2
	require.InDelta(t, .024, snap.usageChance(.1, true), 1e-12)
	require.InDelta(t, .06, snap.usageChance(1, true), 1e-12)
	for name, mutate := range map[string]func(*CardConfig){
		"url-credentials": func(c *CardConfig) { c.CardAssetsBaseURL = "https://user@example.com" },
		"url-query":       func(c *CardConfig) { c.CardAssetsBaseURL = "https://example.com/a?query" },
		"curve-order":     func(c *CardConfig) { c.Sources.API.Curve[1].Amount = c.Sources.API.Curve[0].Amount },
		"curve-limit":     func(c *CardConfig) { c.Sources.API.MaxChance = .01 },
		"crop":            func(c *CardConfig) { c.Sources.Farm.CropChances["unknown"] = .5 },
		"premium":         func(c *CardConfig) { c.Packs.Premium.RarityWeights["rare"] = .5 },
		"series":          func(c *CardConfig) { c.Series[1].Key = c.Series[0].Key },
	} {
		t.Run(name, func(t *testing.T) { c := cardTestConfig(t); mutate(&c.Cards); require.Error(t, c.validate()) })
	}
}

func TestCardsRandomDistribution(t *testing.T) {
	cfg := cardTestConfig(t)
	catalog := make([]CardCatalogItem, 0, 25)
	for _, series := range cfg.Cards.Series {
		for _, rarity := range cardRarities {
			catalog = append(catalog, CardCatalogItem{CardID: series.Key + "_" + rarity, SeriesKey: series.Key, Rarity: rarity, Enabled: true})
		}
	}
	snap, err := newCardSnapshot(RewardConfigView{Config: cfg}, catalog)
	require.NoError(t, err)
	for _, source := range []CardSource{cardAPI, cardFarm, cardPackAll} {
		profile := snap.profiles[source]
		require.Equal(t, snap.profiles[cardPackAll].odds(true), profile.odds(true))
		r := rand.New(rand.NewPCG(42, 84))
		rng := func() (float64, error) { return r.Float64(), nil }
		var first *CardCatalogItem
		first, err = pickCard(profile, rng)
		require.NoError(t, err)
		r = rand.New(rand.NewPCG(42, 84))
		second, e := pickCard(profile, rng)
		require.NoError(t, e)
		require.Equal(t, first, second)
		byRarity := map[string]int{}
		bySeries := map[string]int{}
		for range 1_000_000 {
			item, e := pickCard(profile, rng)
			if e != nil {
				t.Fatal(e)
			}
			byRarity[item.Rarity]++
			bySeries[item.SeriesKey]++
		}
		for k, p := range profile.odds(true) {
			require.InDelta(t, p, float64(byRarity[k])/1e6, .002)
		}
		if source == cardFarm {
			require.InDelta(t, .76, float64(bySeries["compute_meadow"])/1e6, .002)
		}
	}
	for i := range catalog {
		if catalog[i].Rarity == "mythic" {
			catalog[i].Enabled = false
		}
	}
	cfg.Cards.Series[0].Enabled = false
	snap, err = newCardSnapshot(RewardConfigView{Config: cfg}, catalog)
	require.NoError(t, err)
	require.Zero(t, snap.profiles[cardAPI].odds(true)["mythic"])
	require.InDelta(t, 58./99.2, snap.profiles[cardAPI].odds(true)["common"], 1e-12)
	require.Zero(t, snap.seriesProfiles[cfg.Cards.Series[0].Key].total)
}

func cardOfferFixture(t testing.TB) (*CardCollectionService, *cardSnapshot, CardUsageEvent) {
	t.Helper()
	cfg := cardTestConfig(t)
	snap, err := newCardSnapshot(RewardConfigView{Revision: 2, Config: cfg}, []CardCatalogItem{})
	require.NoError(t, err)
	svc := newCardCollectionService(nil, nil, 1)
	ev := CardUsageEvent{UserID: 1, Amount: 10, IdemKey: "api:fixture:1", At: time.Now()}
	return svc, snap, ev
}

func forceCardOfferHits(snap *cardSnapshot) {
	snap.cfg.Sources.API.MaxChance = 1
	for i := range snap.cfg.Sources.API.Curve {
		snap.cfg.Sources.API.Curve[i].Chance = 1
	}
}

func TestCardsOfferUsageGates(t *testing.T) {
	svc, snap, ev := cardOfferFixture(t)
	forceCardOfferHits(snap)
	svc.OfferUsage(ev)
	require.Empty(t, svc.queue)
	svc.snap.Store(snap)
	svc.OfferUsage(ev)
	require.Len(t, svc.queue, 1)
	svc.OfferUsage(ev)
	require.Equal(t, uint64(1), svc.metrics.droppedFull.Load())
	svc.breakerUntil.Store(time.Now().Add(time.Minute).UnixNano())
	svc.OfferUsage(ev)
	require.Equal(t, uint64(1), svc.metrics.droppedBreaker.Load())
	svc.breakerUntil.Store(0)
	svc.capped.slot(ev.UserID).Store(&cardCappedEntry{uid: ev.UserID, revision: snap.revision, start: ev.At.Unix() - 1, end: ev.At.Unix() + 1})
	svc.OfferUsage(ev)
	require.Equal(t, uint64(1), svc.metrics.capped.Load())
	svc.capped.slot(ev.UserID).Store(nil)
	svc.admission.Or(cardClosedBit)
	svc.OfferUsage(ev)
	require.Equal(t, uint64(1), svc.metrics.droppedClosed.Load())
}

func BenchmarkOfferUsage(b *testing.B) {
	b.Run("default_curve", func(b *testing.B) {
		s, snap, ev := cardOfferFixture(b)
		s.snap.Store(snap)
		ev.Amount = .3
		b.ReportAllocs()
		for b.Loop() {
			s.OfferUsage(ev)
		}
	})
	b.Run("hit_full", func(b *testing.B) {
		s, snap, ev := cardOfferFixture(b)
		forceCardOfferHits(snap)
		s.snap.Store(snap)
		s.OfferUsage(ev)
		b.ReportAllocs()
		for b.Loop() {
			s.OfferUsage(ev)
		}
	})
	b.Run("hit_enqueued_and_drain", func(b *testing.B) {
		s, snap, ev := cardOfferFixture(b)
		forceCardOfferHits(snap)
		s.snap.Store(snap)
		b.ReportAllocs()
		for b.Loop() {
			s.OfferUsage(ev)
			<-s.queue
		}
	})
}

type cardTestSink []CardUsageEvent

func (c *cardTestSink) OfferUsage(ev CardUsageEvent) { *c = append(*c, ev) }

type cardTestBillingRepo struct {
	UsageBillingRepository
	applied bool
	err     error
}

func (r cardTestBillingRepo) Apply(context.Context, *UsageBillingCommand) (*UsageBillingApplyResult, error) {
	return &UsageBillingApplyResult{Applied: r.applied}, r.err
}
func (r cardTestBillingRepo) CaptureBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	return &BatchImageBalanceHoldResult{Applied: r.applied}, r.err
}

func TestCardsUsageBillingOfferOnlyAppliedBalanceAndNeverVideo(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		applied, subscription, simple bool
		images, videos                int
		amount                        float64
		err                           error
		want                          bool
	}{
		{name: "text", applied: true, amount: .2, want: true},
		{name: "image", applied: true, images: 1, amount: .2, want: true},
		{name: "video", applied: true, images: 1, videos: 1, amount: .2},
		{name: "dedup", images: 1, amount: .2},
		{name: "subscription", applied: true, subscription: true, images: 1, amount: .2},
		{name: "simple", applied: true, simple: true, amount: .2},
		{name: "zero", applied: true, images: 1},
		{name: "failed", applied: true, images: 1, amount: .2, err: errors.New("billing rollback")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sink cardTestSink
			p := &postUsageBillingParams{Cost: &CostBreakdown{ActualCost: tc.amount}, Account: &Account{ID: 3}, User: &User{ID: 2}, APIKey: &APIKey{ID: 4}, IsSubscriptionBill: tc.subscription, SimpleModeKeyRateLimitOnly: tc.simple}
			_, err := applyUsageBilling(context.Background(), "test", &UsageLog{Model: "model", ImageCount: tc.images, VideoCount: tc.videos}, p, &billingDeps{cardDrops: &sink, deferredService: &DeferredService{}}, cardTestBillingRepo{applied: tc.applied, err: tc.err})
			require.ErrorIs(t, err, tc.err)
			if !tc.want {
				require.Empty(t, sink)
				return
			}
			require.Len(t, sink, 1)
			require.Equal(t, "api:test:4", sink[0].IdemKey)
			require.Equal(t, tc.amount, sink[0].Amount)
			require.Equal(t, tc.images > 0, sink[0].Image)
		})
	}
	apiKeyID := int64(4)
	job := &BatchImageJob{UserID: 2, APIKeyID: &apiKeyID, BatchID: "test", Model: "test-model", EstimatedCost: .5}
	for _, tc := range []struct {
		applied bool
		amount  float64
		err     error
		want    bool
	}{{true, .25, nil, true}, {false, .25, nil, false}, {true, 0, nil, false}, {true, .25, errors.New("capture failed"), false}} {
		var sink cardTestSink
		_, err := captureBatchImageBalanceHold(context.Background(), cardTestBillingRepo{applied: tc.applied, err: tc.err}, job, tc.amount, "hash", &sink)
		if tc.err != nil {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		if !tc.want {
			require.Empty(t, sink)
			continue
		}
		require.Len(t, sink, 1)
		require.True(t, sink[0].Image)
		require.Equal(t, "img:test", sink[0].IdemKey)
		require.Equal(t, .25, sink[0].Amount)
	}
}

func TestCardMarkSeenItemsValidation(t *testing.T) {
	svc, _, _ := cardOfferFixture(t)
	ctx := context.Background()

	neg := int64(-1)
	_, err := svc.MarkSeenItems(ctx, 1, CardMarkSeenRequest{UpToEventID: &neg})
	require.Error(t, err)

	_, err = svc.MarkSeenItems(ctx, 1, CardMarkSeenRequest{EventIDs: []int64{0}})
	require.Error(t, err)

	tooMany := make([]int64, 101)
	for i := range tooMany {
		tooMany[i] = int64(i + 1)
	}
	_, err = svc.MarkSeenItems(ctx, 1, CardMarkSeenRequest{EventIDs: tooMany})
	require.Error(t, err)

	_, err = svc.MarkSeenItems(ctx, 1, CardMarkSeenRequest{CardID: "1234567890123456789012345678901234567890123456789"})
	require.Error(t, err)
}
