//go:build unit

package service

import (
	"context"
	"math"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCCVideoMarginExactFloorAndRevision(t *testing.T) {
	for _, tc := range []struct {
		cost, final int64
		markup      float64
		ok          bool
	}{
		{10000, 12000, .20, true}, {10000, 11999, .20, false}, {5, 6, .20, true}, {6, 7, .20, false},
		{10000, 13000, .30, true}, {10000, 12999, .30, false}, {10, 13, .30, true}, {11, 14, .30, false},
		{7_500_000_000_000_000_000, 9_000_000_000_000_000_000, .2, true},
		{7_000_000_000_000_000_000, 9_100_000_000_000_000_000, .3, true},
		{math.MaxInt64, math.MaxInt64, .3, false}, {100, 140, .4, true}, {100, 139, .4, false},
		{100, 150, .5, true}, {100, 149, .5, false}, {3, 5, .5, true}, {3, 4, .5, false},
		{100, 107, .07, true}, {100, 106, .07, false}, {100, 100, 0, true}, {100, 100, -1, false},
		{100, 120, math.NaN(), false}, {0, 10, .3, false}, {10, 0, .3, false},
	} {
		require.Equal(t, tc.ok, meetsCCMarginFloor(tc.cost, tc.final, tc.markup), tc)
	}
	m, g := ccMarkupAndGrossMargin(100, 130)
	require.Equal(t, .3, m)
	require.InDelta(t, 3.0/13, g, 1e-12)
	k, accounts := ccTestCard(CCVideoModel)
	*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .40
	table := ccPriceTable(k.Group, CCVideoModel, 1, accounts)
	require.Equal(t, ccHash([]any{"cc-cny-v2", CCVideoModel, table.userPrices, 1, "floor-markup-30pct-v1", .30, currentRegistry().id}), table.priceRevision)
	for _, v := range []any{[]any{"cc-cny-v2", CCVideoModel, table.userPrices, 1}, []any{"cc-cny-v2", CCVideoModel, table.userPrices, 1, "v2", .3}, []any{"cc-cny-v2", CCVideoModel, table.userPrices, 1, CCVideoMarginFloorVersion, .31}} {
		require.NotEqual(t, ccHash(v), table.priceRevision)
	}
	require.False(t, table.resolveWithDecision("1280x720", 5, false).FallbackLowMargin)
	low := ccPriceTable(k.Group, CCVideoModel, .71, accounts).resolveWithDecision("1280x720", 5, false)
	require.True(t, low.BlockedByMarginFloor)
	require.Equal(t, int64(142000000), low.FinalUnits)
	require.Equal(t, "cc-sd2.5-720", low.WorstBlockedSKU.ID)
	near := ccPriceTable(k.Group, CCVideoModel, .72, accounts).resolveWithDecision("1280x720", 5, false)
	require.True(t, near.OK && near.FallbackLowMargin)
	require.Equal(t, near.PrimarySKUID, near.Plan.UpstreamModel)
	require.False(t, ccPriceTable(k.Group, CCVideoModel, 1, nil).resolveWithDecision("1280x720", 5, false).BlockedByMarginFloor)
}

type ccMarginLedger struct {
	*ccTestLedger
	hits chan CCHealthSignal
}

func (l *ccMarginLedger) CCVideoJobs() CCVideoJobRepository { return l }
func (l *ccMarginLedger) RecordCCHealthHit(ctx context.Context, hit CCHealthSignal) error {
	select {
	case l.hits <- hit:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestCCVideoMarginCooldownSubmitAndFeishu(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	synctest.Test(t, func(t *testing.T) {
		applyCCVideoCatalogSnapshot(freshCCFixture(currentRegistry()))
		k, accounts := ccTestCard(CCVideoModel)
		*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .4
		ledger := &ccMarginLedger{&ccTestLedger{}, make(chan CCHealthSignal, 10)}
		posts := 0
		gw := ccTestGateway(ledger.ccTestLedger, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
			posts++
			return ccTestHTTP(`{"status":"PENDING","task_id":"native"}`), nil
		}})
		gw.usageBillingRepo = ledger
		markCCUpstreamModelCooldown("cc-sd2.5-720", 5*time.Minute)
		table := ccPriceTable(k.Group, CCVideoModel, 1, accounts)
		card := table.catalogue(k)
		synctest.Wait()
		require.Empty(t, ledger.hits)
		for sec := 5; sec <= 30; sec++ {
			d := table.resolveWithDecision("1280x720", sec, false)
			require.Equal(t, sec >= 14, d.OK)
			require.Equal(t, sec < 14, d.BlockedByMarginFloor)
			_, quoted := card.SizeQuotes["1280x720"][sec]
			require.Equal(t, d.OK, quoted)
			if sec < 14 {
				require.Equal(t, "cc-sd2.5-t-720", d.WorstBlockedSKU.ID)
				require.EqualValues(t, 420000000, d.BlockedUpCostUnits)
				_, err := gw.SubmitCCVideoJob(t.Context(), k, &CCVideoRequest{Model: CCVideoModel, Size: "1280x720", Seconds: sec, Prompt: "private-user-prompt"})
				require.ErrorIs(t, err, ErrCCMarginFloorBlocked)
			} else {
				require.Equal(t, "cc-sd2.5-t-720", d.Plan.UpstreamModel)
				require.Equal(t, sec <= 19, d.FallbackLowMargin)
			}
		}
		require.Zero(t, ledger.reservations)
		require.Zero(t, posts)
		synctest.Wait()
		require.Len(t, ledger.hits, 1)
		blocked := <-ledger.hits
		require.Equal(t, "margin_floor_blocked", blocked.Kind)
		require.EqualValues(t, 1, blocked.HitCount)
		require.Equal(t, "seedance-2.5/720p/cc-sd2.5-t-720", blocked.Dimension)
		require.Contains(t, blocked.Detail, "售价 ¥2.00000000")
		job, err := gw.SubmitCCVideoJob(t.Context(), k, &CCVideoRequest{Model: CCVideoModel, Size: "1280x720", Seconds: 14, Prompt: "private-user-prompt", QuoteID: card.QuoteID})
		require.NoError(t, err)
		require.Equal(t, 5.6, job.HoldAmount)
		require.Equal(t, 1, posts)
		require.Equal(t, 1, ledger.reservations)
		synctest.Wait()
		require.Len(t, ledger.hits, 1)
		hit := <-ledger.hits
		require.Equal(t, "fallback_low_margin", hit.Kind)
		require.Contains(t, hit.Detail, "markup 33.33%")
		require.Contains(t, hit.Detail, "gross_margin 25.00%")
		time.Sleep(10 * time.Second)
		synctest.Wait()
		require.Len(t, ledger.hits, 1)
		batch := <-ledger.hits
		require.EqualValues(t, 8, batch.HitCount)
		require.Contains(t, batch.Detail, "13s")
		text := buildOpsAlertFeishuText(&OpsAlertRule{MetricType: OpsAlertMetricCCVideoHealth, Name: "CC 视频渠道健康"}, &OpsAlertEvent{Title: "毛利地板拦单", Description: batch.Dimension + "，累计命中 9 次。" + batch.Detail})
		for _, part := range []string{"毛利地板拦单", "累计命中 9 次", "13s", "售价 ¥5.20000000", "上游成本 ¥4.20000000", "markup 23.81%", "gross_margin 19.23%", "主 SKU cc-sd2.5-720", "当前 SKU cc-sd2.5-t-720", "+30% / 23.08%"} {
			require.Contains(t, text, part)
		}
		for _, secret := range []string{"private-user-prompt", "dummy", "https://", "Bearer"} {
			require.NotContains(t, text, secret)
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		require.Empty(t, gw.ccMarginHits.pending)
		restored := ccPriceTable(k.Group, CCVideoModel, 1, accounts).resolveWithDecision("1280x720", 5, false)
		require.True(t, restored.OK)
		require.Equal(t, "cc-sd2.5-720", restored.Plan.UpstreamModel)
	})
}

func TestCCVideoMarginConcurrentHits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b ccMarginBuffer
		l := &ccMarginLedger{hits: make(chan CCHealthSignal, 100)}
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() {
				b.record(l, CCHealthSignal{Kind: "fallback_low_margin", Dimension: "seedance-2.5/720p/cc-sd2.5-720", HitCount: 1}, time.Second)
			})
		}
		wg.Wait()
		synctest.Wait()
		require.Len(t, l.hits, 1)
		time.Sleep(time.Second)
		synctest.Wait()
		require.Len(t, l.hits, 2)
		require.EqualValues(t, 1, (<-l.hits).HitCount)
		require.EqualValues(t, 99, (<-l.hits).HitCount)
		time.Sleep(time.Second)
		synctest.Wait()
		require.Empty(t, b.pending)
	})
}

func TestCCVideoMarginPublishWindows(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	k, _ := ccTestCard(CCVideoModel)
	var svc MediaPublishService
	check := func(accounts []*Account, minRate *float64) MediaPublishMarginCheck {
		return svc.evaluateMarginCheck(MediaPlazaKindVideo, CCVideoModel, k.Group, accounts, minRate, false)
	}
	price, rate := .50, .80
	k.Group.ModelPricing[0].Intervals = []PricingInterval{{TierLabel: "720p", PerRequestPrice: &price}}
	c := check(nil, &rate)
	require.Equal(t, "ok", c.Status)
	require.Nil(t, c.Worst)
	require.Len(t, c.FallbackWindows, 2)
	for i, w := range c.FallbackWindows {
		require.Equal(t, i == 1, w.HasVideo)
		require.Equal(t, rate, w.Rate)
		require.Equal(t, "cc-sd2.5-t-720", w.SKU)
		require.False(t, w.AlwaysBlocked)
		require.Equal(t, 14, w.MinProfitableSeconds)
		require.Equal(t, 30, w.MaxProfitableSeconds)
	}
	price = .28
	c = check(nil, nil)
	require.Equal(t, "blocker", c.Status)
	require.Equal(t, "cc-sd2.5-720", c.Worst.PrimarySKU)
	require.Greater(t, c.Worst.ActualMarkup, 0.0)
	require.Less(t, c.Worst.ActualMarkup, c.FloorMarkup)
	nv, av := .40, .25
	k.Group.ModelPricing[0].Intervals = []PricingInterval{{TierLabel: "720p:nv:second", PerRequestPrice: &nv}, {TierLabel: "720p:av:second", PerRequestPrice: &av}}
	c = check(nil, nil)
	require.Equal(t, "blocker", c.Status)
	require.True(t, c.Worst.HasVideo)
	a := ccTestAccount()
	a.Credentials["model_mapping"] = map[string]string{"cc-sd2.5-t-720": "cc-sd2.5-t-720"}
	c = check([]*Account{a}, nil)
	require.Equal(t, "blocker", c.Status)
	require.Equal(t, "cc-sd2.5-t-720", c.Worst.PrimarySKU)
	require.Empty(t, c.FallbackWindows)
	base, step := 1.5, .01
	k.Group.ModelPricing[0].Intervals = []PricingInterval{{TierLabel: "720p:base", PerRequestPrice: &base}, {TierLabel: "720p:step", PerRequestPrice: &step}}
	c = check(nil, nil)
	require.Equal(t, "blocker", c.Status)
	require.Equal(t, 20, c.Worst.Seconds)
	require.True(t, c.FallbackWindows[0].AlwaysBlocked)
}

func TestCCVideoHybridRampAndMixedTierPricing(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	k, accounts := ccTestCard(CCVideoModel)
	// Mixed per-resolution tariff on seedance-2.5:
	// - 480p: hybrid per-second (0.33/s) + gentle ramp (base 8.00, step 0.13)
	// - 720p: pure per-request base+step (base 7.60, step 0.12)
	sec480, base480, step480 := 0.33, 8.00, 0.13
	base720, step720 := 7.60, 0.12
	k.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "480p", PerRequestPrice: &sec480},
		{TierLabel: "480p:base", PerRequestPrice: &base480},
		{TierLabel: "480p:step", PerRequestPrice: &step480},
		{TierLabel: "720p:base", PerRequestPrice: &base720},
		{TierLabel: "720p:step", PerRequestPrice: &step720},
	}
	// Verify 720p pure base+step (5s..30s) strictly monotonic and uncapped.
	p5, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 5, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "request", p5.BillingUnit)
	require.InDelta(t, 7.60, p5.FinalAmount, 1e-8)

	p15, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 15, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "request", p15.BillingUnit)
	require.InDelta(t, 8.80, p15.FinalAmount, 1e-8)

	p30, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 30, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "request", p30.BillingUnit)
	require.InDelta(t, 10.60, p30.FinalAmount, 1e-8)

	// Verify hybrid ramp on portrait 720p (0.56/s + base 7.60, step 0.12):
	// 5s..15s follows per-second; 16s..30s transitions seamlessly onto gentle uncapped ramp.
	kp, ap := ccTestCard(CCVideoPortraitModel)
	secP, baseP, stepP := 0.56, 7.60, 0.12
	kp.Group.ModelPricing[0].Intervals = []PricingInterval{
		{TierLabel: "720p", PerRequestPrice: &secP},
		{TierLabel: "720p:base", PerRequestPrice: &baseP},
		{TierLabel: "720p:step", PerRequestPrice: &stepP},
	}
	var prev float64
	for sec := 5; sec <= 30; sec++ {
		p, ok := ResolveCCVideoPlan(kp.Group, CCVideoPortraitModel, "1280x720", sec, false, 1, ap)
		require.True(t, ok, "sec=%d", sec)
		require.Greater(t, p.FinalAmount, prev, "must stay strictly monotonic and uncapped at sec=%d", sec)
		prev = p.FinalAmount
		if sec <= 15 {
			require.Equal(t, "second", p.BillingUnit, "sec=%d", sec)
			require.InDelta(t, 0.56*float64(sec), p.FinalAmount, 1e-8)
		} else {
			require.Equal(t, "request", p.BillingUnit, "sec=%d", sec)
			require.InDelta(t, 7.60+0.12*float64(sec-5), p.FinalAmount, 1e-8)
		}
	}
}

func TestCCVideoMarginLivePriceDriftAndDispatchFailureAndRetry(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	k, accounts := ccTestCard(CCVideoModel)
	*k.Group.ModelPricing[0].Intervals[1].PerRequestPrice = .40

	// P1-1: Routine live catalog price drift (0.22 -> 0.23, markup 73.9%) on the
	// primary SKU itself must not trigger fallback_low_margin false alarms.
	ccVideoCatalog.Lock()
	ccVideoCatalog.snapshot = &ccCatalogSnapshot{
		SyncedAt: time.Now().UTC(),
		ActiveSKUs: map[string][]ccSKU{
			CCVideoModel: {
				{Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.23, ID: "cc-sd2.5-720"},
				{Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, ID: "cc-sd2.5-t-720"},
			},
		},
	}
	ccVideoCatalog.Unlock()

	live := ccPriceTable(k.Group, CCVideoModel, 1, accounts).resolveWithDecision("1280x720", 5, false)
	require.True(t, live.OK)
	require.Equal(t, "cc-sd2.5-720", live.Plan.UpstreamModel)
	require.Equal(t, "cc-sd2.5-720", live.PrimarySKUID)
	require.False(t, live.FallbackLowMargin)

	// Cooling down the live primary SKU still flags the real fallback route at 14s
	// (0.40 * 14 = 5.60 vs 4.20 -> +33.3% markup: clears the 30% floor, triggers 50% warning).
	markCCUpstreamModelCooldown("cc-sd2.5-720", 5*time.Minute)
	fb := ccPriceTable(k.Group, CCVideoModel, 1, accounts).resolveWithDecision("1280x720", 14, false)
	require.True(t, fb.OK)
	require.Equal(t, "cc-sd2.5-t-720", fb.Plan.UpstreamModel)
	require.Equal(t, "cc-sd2.5-720", fb.PrimarySKUID)
	require.True(t, fb.FallbackLowMargin)

	// P2-1: Failed upstream dispatch (refunded immediately) must not record fallback_low_margin.
	synctest.Test(t, func(t *testing.T) {
		snap, _ := currentCCVideoCatalog()
		fixture := *snap
		fixture.SyncedAt = time.Now().UTC()
		applyCCVideoCatalogSnapshot(&fixture)
		ledger := &ccMarginLedger{&ccTestLedger{}, make(chan CCHealthSignal, 10)}
		gw := ccTestGateway(ledger.ccTestLedger, goodPutReconcileTransport{call: func(_ *http.Request, _ int64) (*http.Response, error) {
			return ccTestHTTP(`{"status":"FAILED","error":{"message":"upstream down"}}`), nil
		}})
		gw.usageBillingRepo = ledger
		card := ccPriceTable(k.Group, CCVideoModel, 1, accounts).catalogue(k)
		job, err := gw.SubmitCCVideoJob(t.Context(), k, &CCVideoRequest{Model: CCVideoModel, Size: "1280x720", Seconds: 14, Prompt: "test", QuoteID: card.QuoteID})
		require.NoError(t, err)
		require.Equal(t, "failed", job.State)
		synctest.Wait()
		require.Empty(t, ledger.hits)
	})

	// P2-3: Transient DB error retains the failed batch count and retries on the next tick.
	synctest.Test(t, func(t *testing.T) {
		var b ccMarginBuffer
		var mu sync.Mutex
		attempts := 0
		var got []CCHealthSignal
		writer := ccRetryTestWriter(func(_ context.Context, s CCHealthSignal) error {
			mu.Lock()
			defer mu.Unlock()
			attempts++
			if attempts == 1 {
				return context.DeadlineExceeded
			}
			got = append(got, s)
			return nil
		})
		b.record(writer, CCHealthSignal{Kind: "margin_floor_blocked", Dimension: "seedance-2.5/720p/cc-sd2.5-t-720", HitCount: 2}, time.Second)
		synctest.Wait()
		mu.Lock()
		require.Equal(t, 1, attempts)
		require.Empty(t, got)
		mu.Unlock()
		time.Sleep(time.Second)
		synctest.Wait()
		mu.Lock()
		require.Equal(t, 2, attempts)
		require.Len(t, got, 1)
		require.EqualValues(t, 2, got[0].HitCount)
		mu.Unlock()
		time.Sleep(time.Second)
		synctest.Wait()
		b.mu.Lock()
		require.Empty(t, b.pending)
		b.mu.Unlock()
	})
}

type ccRetryTestWriter func(context.Context, CCHealthSignal) error

func (f ccRetryTestWriter) RecordCCHealthHit(ctx context.Context, s CCHealthSignal) error {
	return f(ctx, s)
}
