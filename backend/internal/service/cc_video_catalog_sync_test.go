package service

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type ccCatalogTestUpstream struct {
	HTTPUpstream
	call func(*http.Request, int64) (*http.Response, error)
}

func (u ccCatalogTestUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	return u.call(req, accountID)
}

func TestCCVideoCatalogSyncDynamicRoutingAndFailSafe(t *testing.T) {
	t.Cleanup(ResetCCVideoCatalogForTest)
	ResetCCVideoCatalogForTest()

	var currentStatus int
	var currentBody string
	gw := &OpenAIGatewayService{
		cfg: &config.Config{Gateway: config.GatewayConfig{CCVideoEnabled: true, CCVideoGroupID: 23}},
		httpUpstream: ccCatalogTestUpstream{call: func(req *http.Request, id int64) (*http.Response, error) {
			require.Equal(t, http.MethodGet, req.Method)
			require.Equal(t, ccCatalogPricingURL, req.URL.String())
			require.Empty(t, req.Header.Get("Authorization"))
			require.Zero(t, id)
			return &http.Response{
				StatusCode: currentStatus,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(currentBody)),
			}, nil
		}},
	}

	makePayload := func(items []ccCatalogItem) string {
		b, err := json.Marshal(ccCatalogPricingEnvelope{Success: true, Data: items})
		require.NoError(t, err)
		return string(b)
	}

	k, a := ccTestCard(CCVideoModel)
	// Baseline quote before live sync: 720p 25s routes to cc-sd2.5-t-720 (4.20 < 0.22*25).
	basePlan, baseQuote, ok := ResolveCCVideoQuote(k, CCVideoModel, "1280x720", 25, false, 1, a)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-t-720", basePlan.UpstreamModel)

	// 1. Upstream delists cc-sd2.5-t-720 and both 1080p SKUs, while raising 720p per-second to 0.26.
	currentStatus = http.StatusOK
	currentBody = makePayload([]ccCatalogItem{
		{ModelName: "cc-sd2.5-480", ModelPrice: 0.18, EnableGroups: []string{"default"}},
		{ModelName: "cc-sd2.5-t-480", ModelPrice: 4.40, EnableGroups: []string{"default"}},
		{ModelName: "cc-sd2.5-720", ModelPrice: 0.26, EnableGroups: []string{"default"}},
		{ModelName: "sd-2.5-d2", ModelPrice: 0.25, EnableGroups: []string{"default"}},
		{ModelName: "sd-2.5-d3", ModelPrice: 0.31, EnableGroups: []string{"default"}},
		{ModelName: "cc-sd2.5-ultra", ModelPrice: 0.99, EnableGroups: []string{"default"}},
	})
	require.NoError(t, gw.syncCCCatalogOnce(t.Context()))

	// 25s 720p must automatically fall back to live cc-sd2.5-720 without changing user per-second price.
	planFallback, quoteAfterDelist, ok := ResolveCCVideoQuote(k, CCVideoModel, "1280x720", 25, false, 1, a)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-720", planFallback.UpstreamModel)
	require.Equal(t, basePlan.FinalAmount, planFallback.FinalAmount)
	require.NotEqual(t, baseQuote, quoteAfterDelist, "routing change must invalidate stale quote")

	// 1080p has zero live SKUs so it stops quoting cleanly while 480p/720p continue working.
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "1920x1080", 10, false, 1, a)
	require.False(t, ok)
	_, ok = ResolveCCVideoPlan(k.Group, CCVideoModel, "832x480", 10, false, 1, a)
	require.True(t, ok)

	status := CCVideoAdminRoutingStatus(CCVideoModel)
	require.NotNil(t, status)
	require.True(t, status.Live)
	require.Contains(t, status.RemovedSKUs, "cc-sd2.5-t-720")
	require.Zero(t, status.Tiers["1080p"].ActiveSKUCount)
	require.NotNil(t, status.Tiers["720p"].PerSecondCost)
	require.InDelta(t, 0.26, *status.Tiers["720p"].PerSecondCost, 1e-8)
	require.Nil(t, status.Tiers["720p"].PerRequestCost)

	snap := ccLiveCatalog.Load()
	require.NotNil(t, snap)
	require.Equal(t, []string{"cc-sd2.5-ultra"}, snap.NewSeedance)

	// 2. Upstream errors / empty responses must fail safe and keep the last valid snapshot intact.
	for _, bad := range []struct {
		code int
		body string
	}{
		{http.StatusBadGateway, `bad gateway`},
		{http.StatusOK, `{"success":true,"data":[]}`},
		{http.StatusOK, `not json`},
		{http.StatusOK, makePayload([]ccCatalogItem{
			{ModelName: "unrelated-1", ModelPrice: 1}, {ModelName: "unrelated-2", ModelPrice: 1},
			{ModelName: "unrelated-3", ModelPrice: 1}, {ModelName: "unrelated-4", ModelPrice: 1},
			{ModelName: "unrelated-5", ModelPrice: 1},
		})},
	} {
		currentStatus, currentBody = bad.code, bad.body
		require.Error(t, gw.syncCCCatalogOnce(t.Context()))
		stillFallback, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 25, false, 1, a)
		require.True(t, ok)
		require.Equal(t, "cc-sd2.5-720", stillFallback.UpstreamModel)
	}

	// 3. cc-sd2.5-t-720 returns at a lower price (3.60) while cc-sd2.5-720 is 0.30/s:
	// cutover dynamically shifts from 20s to 13s (12s: 3.60 == 3.60 tie -> second; 13s: 3.90 > 3.60 -> request).
	currentStatus = http.StatusOK
	currentBody = makePayload([]ccCatalogItem{
		{ModelName: "cc-sd2.5-480", ModelPrice: 0.18, EnableGroups: []string{"default"}},
		{ModelName: "cc-sd2.5-t-480", ModelPrice: 4.40, EnableGroups: []string{"default"}},
		{ModelName: "cc-sd2.5-720", ModelPrice: 0.30, EnableGroups: []string{"default"}},
		{ModelName: "cc-sd2.5-t-720", ModelPrice: 3.60, EnableGroups: []string{"default"}},
		{ModelName: "cc-sd2.5-1080", ModelPrice: 0.28, EnableGroups: []string{"default"}},
	})
	require.NoError(t, gw.syncCCCatalogOnce(t.Context()))

	p12, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 12, false, 1, a)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-720", p12.UpstreamModel)
	p13, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1280x720", 13, false, 1, a)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-t-720", p13.UpstreamModel)
	// 1080p recovers automatically as soon as cc-sd2.5-1080 is back online.
	p1080, ok := ResolveCCVideoPlan(k.Group, CCVideoModel, "1920x1080", 28, false, 1, a)
	require.True(t, ok)
	require.Equal(t, "cc-sd2.5-1080", p1080.UpstreamModel)
}
