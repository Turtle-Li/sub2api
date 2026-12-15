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
{"model_name":"cc-sd2.5-flash-480","model_price":0.01,"enable_groups":["default"]},
{"model_name":"sd-2.5-c2","model_price":0.01,"enable_groups":["default"]},
{"model_name":"sd-2.5-f2-720","model_price":0.01,"enable_groups":["default"]}]}`

func resetCCVideoCatalogForTest(t *testing.T) {
	t.Helper()
	reset := func() {
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = nil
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
	ccVideoCatalog.Lock()
	ccVideoCatalog.snapshot = snap
	ccVideoCatalog.Unlock()
}

func TestCCVideoLivePricing(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	snap, _ := currentCCVideoCatalog()
	require.Len(t, snap.Models, 8)
	require.Len(t, ccSKUs[CCVideoModel], 8)
	require.Len(t, ccSKUs[CCVideoPortraitModel], 4)
	for _, tc := range []struct {
		model, size      string
		seconds          int
		video            bool
		sku              string
		unitPrice, total float64
	}{
		{CCVideoModel, "832x480", 5, false, "cc-sd2.5-480", .36, 1.8},
		{CCVideoModel, "1280x720", 5, false, "cc-sd2.5-720", .44, 2.2},
		{CCVideoModel, "832x480", 30, false, "cc-sd2.5-t-480", 8.8, 8.8},
		{CCVideoModel, "832x480", 30, true, "cc-sd2.5-480", .36, 10.8},
		{CCVideoModel, "1280x720", 30, true, "cc-sd2.5-t-720", 8.4, 8.4},
		{CCVideoModel, "1440x1080", 5, false, "cc-sd2.5-1080", .56, 2.8},
		{CCVideoModel, "1440x1080", 30, true, "cc-sd2.5-t-1080", 14.8, 14.8},
		{CCVideoPortraitModel, "832x480", 5, false, "sd-2.5-d2", .5, 2.5},
		{CCVideoPortraitModel, "1280x720", 5, false, "sd-2.5-d3", .62, 3.1},
		{CCVideoPortraitModel, "832x480", 30, false, "cc-sd2.5-t-480", 8.8, 8.8},
	} {
		k, accounts := ccTestCard(tc.model)
		for _, interval := range k.Group.ModelPricing[0].Intervals {
			*interval.PerRequestPrice *= 2
		}
		p, ok := ResolveCCVideoPlan(k.Group, tc.model, tc.size, tc.seconds, tc.video, 1, accounts)
		require.True(t, ok, tc)
		require.Equal(t, tc.sku, p.UpstreamModel)
		require.Equal(t, tc.unitPrice, p.UnitPrice)
		require.Equal(t, tc.total, p.FinalAmount)
	}
	k, a := ccTestCard(CCVideoPortraitModel)
	_, ok := ResolveCCVideoPlan(k.Group, CCVideoPortraitModel, "832x480", 30, true, 1, a)
	require.False(t, ok)
	setCCVideoCatalogSnapshotForTest(t, strings.Replace(ccPricingFixture, "10视频", "0 视频", 1))
	k, a = ccTestCard(CCVideoModel)
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 30, true, 1, a)
	require.False(t, ok)
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 5, false, 1, a)
	require.True(t, ok)
}

func TestCCVideoPricingRevisionAndPrecision(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	require.Equal(t, .0001, ccLivePrice(.19, .00005, 1, .19))
	require.Zero(t, ccLivePrice(.19, .000049, 1, .19))
	require.Zero(t, ccLivePrice(math.MaxFloat64, 2, 1, 1))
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
	for _, body := range []string{
		strings.Replace(ccPricingFixture, "0.22", "0.24", 1),
		strings.Replace(ccPricingFixture, "cc-sd2.5-t-480", "removed", 1),
		strings.Replace(ccPricingFixture, `"default":1`, `"default":1.25`, 1),
	} {
		next, newID := quote(body)
		require.NotEqual(t, p.PriceRevision, next.PriceRevision)
		require.NotEqual(t, id, newID)
		require.False(t, ValidCCReservation(j, k.Group, 1, accounts))
		if strings.Contains(body, "1.25") {
			require.Equal(t, .275, next.UnitPrice)
		}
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
		strings.Replace(valid, "cc-sd2.5-480", "sd-2.5-c2", 1), strings.Replace(valid, "data", "model_availability", 1),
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

func TestCCVideoCatalogTimers(t *testing.T) {
	resetCCVideoCatalogForTest(t)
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
		check(14*time.Second, 2)
		check(time.Second, 3)
		check(5*time.Minute, 4)
		cancel()
		synctest.Wait()
		check(5*time.Minute, 4)
	})
}

func TestCCVideoConcurrentCatalogReads(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	changed := strings.Replace(ccPricingFixture, `"default":1`, `"default":2`, 1)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			k, accounts := ccTestCard(CCVideoModel)
			for range 30 {
				table := ccPriceTable(k.Group, CCVideoModel, 1, accounts)
				p480, ok480 := table.resolve("832x480", 5, false)
				p720, ok720 := table.resolve("1280x720", 5, false)
				if !ok480 || !ok720 || !((p480.UnitPrice == .18 && p720.UnitPrice == .22) || (p480.UnitPrice == .36 && p720.UnitPrice == .44)) {
					t.Error("mixed catalog revisions within one tariff")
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
		k, a := ccTestCard(CCVideoModel)
		winner := func() string {
			p, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 5, false, 1, a)
			require.True(t, ok)
			return p.UpstreamModel
		}
		require.Equal(t, "cc-sd2.5-nv-720", winner())
		markCCUpstreamModelCooldown("cc-sd2.5-nv-720", 5*time.Minute)
		require.Equal(t, "cc-sd2.5-720", winner())
		markCCUpstreamModelCooldown("cc-sd2.5-720", 5*time.Minute)
		setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
		time.Sleep(5*time.Minute - time.Nanosecond)
		require.Equal(t, "cc-sd2.5-t-720", winner())
		time.Sleep(time.Nanosecond)
		require.Equal(t, "cc-sd2.5-720", winner())
	})
}
