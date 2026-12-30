package service

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const ccPricingFixture = `{"success":true,"pricing_version":"v1","group_ratio":{"default":1},
"model_availability":{"cc-sd2.5-nv-480":true,"cc-sd2.5-nv-720":true,"cc-sd2.5-t2-480":true},
"data":[
{"model_name":"cc-sd2.5-480","model_price":0.18,"enable_groups":["default"],"description":"30图10音频10视频"},
{"model_name":"cc-sd2.5-720","model_price":0.22,"enable_groups":["other","default"]},
{"model_name":"cc-sd2.5-1080","model_price":0.28,"enable_groups":["default"]},
{"model_name":"cc-sd2.5-t-480","model_price":4.4,"enable_groups":["default"],"description":"满血，原生真人不卡脸，5-30s，480p，30图10音频0视频"},
{"model_name":"cc-sd2.5-t-720","model_price":4.2,"enable_groups":["default"]},
{"model_name":"cc-sd2.5-t-1080","model_price":7.4,"enable_groups":["default"]},
{"model_name":"sd-2.5-d2","model_price":0.25,"enable_groups":["default"]},
{"model_name":"sd-2.5-d3","model_price":0.31,"enable_groups":["default"]},
{"model_name":"sd-2.5-c2","model_price":5.9,"enable_groups":["default"]},
{"model_name":"cc-sd2.5-flash-480","model_price":0.14,"enable_groups":["default"]},
{"model_name":"cc-sd2.5-flash-t-480","model_price":4.0,"enable_groups":["default"]},
{"model_name":"sd-2.5-f2-480","model_price":4.2,"enable_groups":["default"]},
{"model_name":"cc-sd2.5-flash-720","model_price":0.20,"enable_groups":["default"]},
{"model_name":"cc-sd2.5-flash-t-720","model_price":4.4,"enable_groups":["default"]},
{"model_name":"sd-2.5-f2-720","model_price":5.4,"enable_groups":["default"]},
{"model_name":"cc-sd2-720","model_price":2.8,"enable_groups":["default"]},
{"model_name":"sd-2-c8","model_price":3.5,"enable_groups":["default"]},
{"model_name":"cc-sd2-fast-720","model_price":1.6,"enable_groups":["default"]},
{"model_name":"sd-2-c4","model_price":1.8,"enable_groups":["default"]},
{"model_name":"sd-2-c5","model_price":2.5,"enable_groups":["default"]},
{"model_name":"sd-2-c7","model_price":2.8,"enable_groups":["default"]},
{"model_name":"cc-sd2-mini-480","model_price":0.8,"enable_groups":["default"]},
{"model_name":"cc-sd2-mini-720","model_price":1.2,"enable_groups":["default"]},
{"model_name":"cc-kling-4.5-480","model_price":0.16,"enable_groups":["default"],"description":"kling-4.5-preview ，只支持文生和首尾帧，即2图，按参考图传参第一张为首帧，第二张为尾帧。480p，4-45s"},
{"model_name":"cc-kling-4.5-t-480","model_price":2.9,"enable_groups":["default"],"description":"kling-4.5-preview ，最多6图，480p，4-45s"},
{"model_name":"cc-kling-4.5-1080","model_price":0.45,"enable_groups":["default"],"description":"kling-4.5-preview ，只支持文生和首尾帧，即2图，按参考图传参第一张为首帧，第二张为尾帧。1080p，4-45s"},
{"model_name":"cc-kling-4.5-t-1080","model_price":4.6,"enable_groups":["default"],"description":"kling-4.5-preview ，最多6图，1080p，4-45s"},
{"model_name":"cc-sd2.5-ultra-future","model_price":0.99,"enable_groups":["default"]}]}`

// Only test binaries start with a fresh deterministic procurement fixture.
func init() { ccVideoCatalog.snapshot = freshCCFixture(compiledSeed) }
func freshCCFixture(r *registrySnapshot) *ccCatalogSnapshot {
	return &ccCatalogSnapshot{SyncedAt: time.Now().UTC(), DefaultGroupRatio: 1, ActiveSKUs: r.skus}
}
func resetCCVideoCatalogForTest(t *testing.T) {
	t.Helper()
	reset := func() {
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = freshCCFixture(currentRegistry())
		ccVideoCatalog.pendingLoss = nil
		ccVideoCatalog.cooldownUntil = make(map[string]time.Time)
		ccVideoCatalog.Unlock()
		select {
		case <-ccCatalogRefresh:
		default:
		}
	}
	reset()
	t.Cleanup(reset)
}

func setCCVideoCatalogSnapshotForTest(t *testing.T, body string) {
	t.Helper()
	snap, err := parseCCVideoPricingResponse(strings.NewReader(body))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snap)
}

func TestCCVideoLiveRoutingAndPerSecondUserPrice(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	snap, _ := currentCCVideoCatalog()
	require.Len(t, snap.Models, 27)
	require.Equal(t, []string{"cc-sd2.5-ultra-future"}, snap.NewSeedance)

	// User-facing pricing stays strictly linear per second (admin configured),
	// while internal upstream SKU routing dynamically picks the cheapest active SKU.
	for _, tc := range []struct {
		model, size      string
		seconds          int
		video            bool
		sku              string
		unitPrice, total float64
	}{
		{CCVideoModel, "832x480", 5, false, "cc-sd2.5-480", .36, 1.8},
		{CCVideoModel, "832x480", 30, false, "cc-sd2.5-t-480", .36, 10.8},
		{CCVideoModel, "832x480", 30, true, "cc-sd2.5-480", .36, 10.8},
		{CCVideoModel, "1280x720", 5, false, "cc-sd2.5-720", .55, 2.75},
		{CCVideoModel, "1280x720", 30, true, "cc-sd2.5-t-720", .55, 16.5},
		{CCVideoModel, "1440x1080", 5, false, "cc-sd2.5-1080", .85, 4.25},
		{CCVideoModel, "1440x1080", 30, true, "cc-sd2.5-t-1080", .85, 25.5},
		{CCVideoPortraitModel, "832x480", 5, false, "sd-2.5-d2", .42, 2.1},
		{CCVideoPortraitModel, "832x480", 30, false, "cc-sd2.5-t-480", .42, 12.6},
		{CCVideoPortraitModel, "1280x720", 5, false, "sd-2.5-d3", .65, 3.25},
		{CCVideoPortraitModel, "1280x720", 30, true, "cc-sd2.5-t-720", .65, 19.5},
		{CCVideoFlashModel, "832x480", 5, false, "cc-sd2.5-flash-480", .28, 1.4},
		{CCVideoFlashModel, "832x480", 30, false, "cc-sd2.5-flash-t-480", .28, 8.4},
		{CCVideo20MiniModel, "832x480", 10, false, "cc-sd2-mini-480", .25, 2.5},
		{CCVideoKling45Model, "832x480", 18, false, "cc-kling-4.5-480", .29, 5.22},
		{CCVideoKling45Model, "832x480", 19, false, "cc-kling-4.5-t-480", .29, 5.51},
		{CCVideoKling45Model, "1920x1080", 10, false, "cc-kling-4.5-1080", .81, 8.1},
		{CCVideoKling45Model, "1920x1080", 11, false, "cc-kling-4.5-t-1080", .81, 8.91},
		{CCVideoKling45RefModel, "1920x1080", 8, false, "cc-kling-4.5-t-1080", .81, 6.48},
	} {
		k, accounts := ccTestCard(tc.model)
		p, ok := ResolveCCVideoPlan(k.Group, tc.model, tc.size, tc.seconds, tc.video, 1, accounts)
		require.True(t, ok, tc)
		require.Equal(t, tc.sku, p.UpstreamModel)
		require.Equal(t, "second", p.BillingUnit)
		require.Equal(t, tc.seconds, p.BillingQuantity)
		require.Equal(t, tc.unitPrice, p.UnitPrice)
		require.Equal(t, tc.total, p.FinalAmount)
	}

	// Portrait 480p does not support reference video (cc-sd2.5-t-480 has "0视频").
	k, a := ccTestCard(CCVideoPortraitModel)
	_, ok := ResolveCCVideoPlan(k.Group, CCVideoPortraitModel, "832x480", 30, true, 1, a)
	require.False(t, ok)

	// If upstream dynamically annotates cc-sd2.5-480 as "0 视频", reference video
	// requests at 480p are rejected while non-video requests still succeed.
	setCCVideoCatalogSnapshotForTest(t, strings.Replace(ccPricingFixture, "10视频", "0 视频", 1))
	k, a = ccTestCard(CCVideoModel)
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, true, 1, a)
	require.False(t, ok)
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 5, false, 1, a)
	require.True(t, ok)
}

func TestCCVideoDelistingAndAdminRoutingStatus(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	// Remove cc-sd2.5-720 (per-second) and reprice cc-sd2.5-t-480 down to 2.40 so
	// 480p switches after 13s (0.18*13 = 2.34, 0.18*14 = 2.52 > 2.40).
	mutated := strings.Replace(ccPricingFixture, `"model_name":"cc-sd2.5-720"`, `"model_name":"retired-720"`, 1)
	mutated = strings.Replace(mutated, `"model_name":"cc-sd2.5-t-480","model_price":4.4`, `"model_name":"cc-sd2.5-t-480","model_price":2.4`, 1)
	setCCVideoCatalogSnapshotForTest(t, mutated)

	k, accounts := ccTestCard(CCVideoModel)
	// 720p can only fail over when the per-second revenue covers the floor.
	p720, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 5, false, 1, accounts)
	require.False(t, ok)
	require.Empty(t, p720)
	p720, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 10, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-t-720", p720.UpstreamModel)
	require.Equal(t, 5.50, p720.FinalAmount)

	// 480p 14s now crosses the new 2.40 per-request breakpoint.
	p480, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 14, false, 1, accounts)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-t-480", p480.UpstreamModel)
	require.Equal(t, 5.04, p480.FinalAmount)

	// Admin routing status reflects live sync, delisted SKU, and updated costs.
	status := CCVideoAdminRoutingStatus(CCVideoModel)
	require.NotNil(t, status)
	require.True(t, status.Live)
	require.NotEmpty(t, status.SyncedAt)
	require.Contains(t, status.RemovedSKUs, "cc-sd2.5-720")
	require.Nil(t, status.Tiers["720p"].PerSecondCost)
	require.NotNil(t, status.Tiers["720p"].PerRequestCost)
	require.InDelta(t, 4.2, *status.Tiers["720p"].PerRequestCost, 1e-6)
	require.NotNil(t, status.Tiers["480p"].PerRequestCost)
	require.InDelta(t, 2.4, *status.Tiers["480p"].PerRequestCost, 1e-6)
}

func TestCCVideoRouteRevisionAndCostPrecision(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	require.Equal(t, 0.275, ccLiveUpstreamCost(0.22, 1.25))
	require.Zero(t, ccLiveUpstreamCost(math.MaxFloat64, 2))
	k, accounts := ccTestCard(CCVideoModel)
	quote := func(body string) (CCVideoPlan, string) {
		setCCVideoCatalogSnapshotForTest(t, body)
		p, id, ok := ResolveCCVideoQuote(k, CCVideoModel, "1280x720", 5, false, 1, accounts)
		require.True(t, ok)
		return p, id
	}
	p, id := quote(ccPricingFixture)
	j := DurableVideoJob{UserID: k.UserID, GroupID: k.Group.ID, Model: p.LogicalModel, RelayOrigin: CCVideoOrigin, Multiplier: 1, AccountID: p.AccountID, Resolution: p.Resolution, Seconds: p.Seconds, Currency: p.Currency, HoldAmount: p.FinalAmount, ReferenceAmount: p.FinalAmount, CCPlan: p, CCQuoteID: id}
	require.True(t, ValidCCReservation(j, k.Group, 1, accounts))
	for i, body := range []string{
		strings.Replace(ccPricingFixture, "0.22", "0.24", 1),
		strings.Replace(ccPricingFixture, "cc-sd2.5-t-480", "removed", 1),
		strings.Replace(ccPricingFixture, `"default":1`, `"default":1.25`, 1),
	} {
		next, newID := quote(body)
		require.Equal(t, i == 1, p.RouteRevision != next.RouteRevision)
		require.Equal(t, i == 1, id != newID)
		require.Equal(t, i != 1, ValidCCReservation(j, k.Group, 1, accounts))
		// User-facing unit price stays stable at admin's configured 0.55 CNY/s.
		require.Equal(t, 0.55, next.UnitPrice)
	}
}

func TestCCVideoInvalidCatalogKeepsSnapshot(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	const valid = `{"success":true,"data":[{"model_name":"cc-sd2.5-480","model_price":0.18,"enable_groups":["default"]}]}`
	setCCVideoCatalogSnapshotForTest(t, valid)
	before, _ := currentCCVideoCatalog()
	require.Equal(t, 1., before.DefaultGroupRatio)
	s := &OpenAIGatewayService{}
	for i, body := range []string{"", "{", `{"success":true,"data":[]}`, valid + "{}", strings.Replace(valid, "true", "false", 1),
		strings.Replace(valid, "0.18", "0", 1), strings.Replace(valid, "0.18", "1e500", 1), strings.Replace(valid, "default", "other", 1),
		strings.Replace(valid, "cc-sd2.5-480", "unknown-sku", 1), strings.Replace(valid, "data", "model_availability", 1),
		strings.Replace(ccPricingFixture, `"default":1`, `"default":0`, 1), valid + strings.Repeat(" ", ccPricingLimit+1-len(valid)),
	} {
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			require.Equal(t, CCVideoOrigin+"/api/pricing", r.URL.String())
			require.Equal(t, http.MethodGet, r.Method)
			require.Empty(t, r.Header.Get("Authorization"))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		require.Error(t, s.refreshCCVideoCatalog(t.Context(), client), i)
		after, _ := currentCCVideoCatalog()
		require.Same(t, before, after)
	}
}

func TestCCVideoCatalogPartialSnapshotAndAvailability(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	d, c := CCVideoUpstreamStatus(CCVideoModel)
	require.False(t, d)
	require.False(t, c)
	require.Equal(t, []string{CCVideoFlashModel, CCVideoKling45Model, MuseVideoModel}, CCVideoSuggestedAlternatives(CCVideoModel, []VideoStudioModel{{ID: CCVideoKling45Model}, {ID: CCVideoModel}, {ID: MuseVideoModel}, {ID: CCVideoFlashModel}, {ID: CCVideoFlashModel}}))
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	prev, _ := currentCCVideoCatalog()
	partial := `{"success":true,"data":[{"model_name":"cc-sd2.5-480","model_price":0.18,"enable_groups":["default"]}]}`
	setCCVideoCatalogSnapshotForTest(t, partial)
	now, _ := currentCCVideoCatalog()
	require.Same(t, prev, now)
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	setCCVideoCatalogSnapshotForTest(t, partial)
	now, _ = currentCCVideoCatalog()
	require.Len(t, now.Models, len(prev.Models))
	setCCVideoCatalogSnapshotForTest(t, partial)
	d, c = CCVideoUpstreamStatus(CCVideoFlashModel)
	require.True(t, d)
	require.False(t, c)
	tier, available, down := CCVideoTierUpstreamDelisted(CCVideoModel, "1280x720")
	require.Equal(t, "720p", tier)
	require.Equal(t, []string{"480p"}, available)
	require.True(t, down)
	_, _, down = CCVideoTierUpstreamDelisted(CCVideoModel, "bad-size")
	require.False(t, down)
	markCCUpstreamModelCooldown("cc-sd2.5-480", time.Minute)
	d, c = CCVideoUpstreamStatus(CCVideoModel)
	require.False(t, d)
	require.True(t, c)
	require.Equal(t, []string{MuseVideoModel}, CCVideoSuggestedAlternatives(CCVideoKling45Model, []VideoStudioModel{{ID: CCVideoModel}, {ID: CCVideoFlashModel}, {ID: MuseVideoModel}}))
}

func TestCCVideoCatalogDiffTierTransitions(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	log := zap.New(core)
	reg := &registrySnapshot{models: map[string]ccModelSpec{
		"wan-3.0": {Status: "active", Resolutions: []string{"480p", "720p"}},
		"old":     {Status: "delisted", Resolutions: []string{"720p"}},
		"retired": {Status: "archived", Resolutions: []string{"720p"}},
	}}
	partial := &ccCatalogSnapshot{ActiveSKUs: map[string][]ccSKU{"wan-3.0": {{Resolution: "480p"}}}}
	full := &ccCatalogSnapshot{ActiveSKUs: map[string][]ccSKU{
		"wan-3.0": {{Resolution: "480p"}, {Resolution: "720p"}},
		"old":     {{Resolution: "720p"}}, "retired": {{Resolution: "720p"}},
	}}
	logCatalogDiff(nil, full, reg, log)
	require.Empty(t, logs.All())
	logCatalogDiff(nil, partial, reg, log)
	logCatalogDiff(partial, partial, reg, log)
	logCatalogDiff(partial, full, reg, log)
	logCatalogDiff(full, full, reg, log)
	logCatalogDiff(full, partial, reg, log)
	logCatalogDiff(partial, partial, reg, log)
	entries := logs.All()
	require.Len(t, entries, 3)
	for i, entry := range entries {
		require.Equal(t, "wan-3.0", entry.ContextMap()["logical_model"])
		require.Equal(t, "720p", entry.ContextMap()["resolution"])
		if i == 1 {
			require.Equal(t, zap.InfoLevel, entry.Level)
			require.Equal(t, "cc_video.upstream_tier_recovered", entry.Message)
		} else {
			require.Equal(t, zap.WarnLevel, entry.Level)
			require.Equal(t, "cc_video.upstream_tier_unavailable", entry.Message)
		}
	}
}

func TestCCVideoCatalogTimers(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	ccVideoCatalog.Lock()
	ccVideoCatalog.snapshot = nil
	ccVideoCatalog.Unlock()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		refresh := make(chan struct{}, 2)
		var calls atomic.Int32
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			code := 200
			if calls.Add(1) == 1 {
				code = 503
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(ccPricingFixture))}, nil
		})}
		go (&OpenAIGatewayService{}).runCCVideoCatalogSync(ctx, client, refresh)
		check := func(wait time.Duration, want int32) {
			time.Sleep(wait)
			synctest.Wait()
			require.Equal(t, want, calls.Load())
		}
		check(0, 1)
		check(29*time.Second, 1)
		check(time.Second, 2)
		snapshot, _ := currentCCVideoCatalog()
		require.NotNil(t, snapshot)
		refresh <- struct{}{}
		refresh <- struct{}{}
		check(4*time.Second, 2)
		check(time.Second, 3)
		check(299*time.Second, 3)
		check(time.Second, 4)
		check(10*time.Second, 4)
		refresh <- struct{}{}
		check(0, 5)
		cancel()
		synctest.Wait()
		check(5*time.Minute, 5)
	})
}

func TestCCVideoConcurrentCatalogReads(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	// Swap between normal pricing (cc-sd2.5-480 at 0.18/s beats 4.4/req at 10s)
	// and repriced snapshot where cc-sd2.5-t-480 is 1.5/req (beats 0.18*10=1.8).
	changed := strings.Replace(ccPricingFixture, `"model_name":"cc-sd2.5-t-480","model_price":4.4`, `"model_name":"cc-sd2.5-t-480","model_price":1.5`, 1)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			k, accounts := ccTestCard(CCVideoModel)
			for range 30 {
				table := ccPriceTable(k.Group, CCVideoModel, 1, accounts)
				p480, ok480 := table.resolve("832x480", 10, false)
				p720, ok720 := table.resolve("1280x720", 5, false)
				if !ok480 || !ok720 || p480.UnitPrice != .36 || p720.UnitPrice != .55 || (p480.UpstreamModel != "cc-sd2.5-480" && p480.UpstreamModel != "cc-sd2.5-t-480") {
					t.Error("inconsistent catalog read within tariff")
					return
				}
			}
		})
	}
	for range 20 {
		setCCVideoCatalogSnapshotForTest(t, changed)
		markCCUpstreamModelCooldown("cc-sd2.5-t-1080", 5*time.Minute)
		setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	}
	wg.Wait()
}

func TestCCVideoCooldownExpires(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	synctest.Test(t, func(t *testing.T) {
		applyCCVideoCatalogSnapshot(freshCCFixture(currentRegistry()))
		k, a := ccTestCard(CCVideoModel)
		winner := func() string {
			p, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 13, false, 1, a)
			require.True(t, ok)
			return p.UpstreamModel
		}
		require.Equal(t, "cc-sd2.5-720", winner())
		markCCUpstreamModelCooldown("cc-sd2.5-720", 5*time.Minute)
		setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
		time.Sleep(5*time.Minute - time.Nanosecond)
		require.Equal(t, "cc-sd2.5-t-720", winner())
		time.Sleep(time.Nanosecond)
		require.Equal(t, "cc-sd2.5-720", winner())
	})
}
