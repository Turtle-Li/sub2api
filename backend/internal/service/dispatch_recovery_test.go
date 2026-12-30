package service

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

// Exercise the real Plan path with the public catalog and the database
// boundary stubbed. Every modified tier has both cooldown clocks running.
func TestDispatchVideoRecoveryPlan(t *testing.T) {
	for _, tc := range []string{"kling-4.5", "seedance-2.5", "ordinary", "happywan-1.0-prime", "seedance-2.0", "manual", "locked", "unsafe"} {
		t.Run(tc, func(t *testing.T) {
			resetCCVideoCatalogForTest(t)
			original := currentRegistry()
			t.Cleanup(func() { installRegistry(original) })
			m := ccModelSpec{
				ID: CCVideoKling45Model, Family: "kling", ProtocolAdapter: "cc_kling_v1", Origin: CCVideoOrigin,
				Status: "active", PricingMode: "per_second", Label: "Kling 4.5", MinSeconds: 10, MaxSeconds: 45,
				DefaultSeconds: 10, Resolutions: []string{"480p", "1080p"}, Ratios: []string{"16:9", "9:16"},
				SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxPromptChars: 4000,
			}
			before := map[string]float64{"480p": 0.22, "1080p": 0.36}
			after := map[string]float64{"480p:base": 5.30, "480p:step": 0.06, "1080p:base": 8.30, "1080p:step": 0.10}
			var prior []ccSKU
			add := func(id, res, unit string, cost float64) {
				x := ccSKU{ID: id, LogicalModel: m.ID, Resolution: res, Material: "all", UpstreamUnit: unit, UpstreamCost: cost, MinSeconds: m.MinSeconds, MaxSeconds: m.MaxSeconds, BillingGranularity: "per_" + unit, BaselineCostMin: cost / 2, BaselineCostMax: cost * 2, Status: "active"}
				if at, ok := m.ArchivedResolutions[res]; ok {
					x.Status, x.ArchivedAt = "archived", &at
				}
				prior = append(prior, x)
			}
			restore := tc == "seedance-2.5"
			audit := tc == "happywan-1.0-prime" || tc == "seedance-2.0"
			required := 4
			if tc == "happywan-1.0-prime" {
				m.ID, m.Family, m.ProtocolAdapter = tc, "happywan", "cc_happywan_v1"
				m.MinSeconds, m.DefaultSeconds, m.Resolutions = 4, 5, []string{"1080p"}
				m.MaxReferenceImages = 3
				required = 5
				add("happywan-prime-1080", "1080p", "second", 0.54)
				add("cc-happywan-prime-t-1080", "1080p", "request", 4)
				before = map[string]float64{"1080p": 0.98}
				after = map[string]float64{"1080p": 0.98, "1080p:base": 7.20, "1080p:step": 0.10}
			} else if tc == "seedance-2.0" {
				m.ID, m.Family, m.ProtocolAdapter = tc, "seedance", "cc_seedance_v1"
				m.PricingMode = "base_plus_second"
				m.MinSeconds, m.DefaultSeconds, m.MaxSeconds, m.Resolutions = 4, 5, 15, []string{"480p", "720p"}
				m.MaxReferenceImages = 3
				add("cc-sd2-480", "480p", "request", 1.50)
				add("cc-sd2-720", "720p", "request", 2.80)
				before = map[string]float64{"480p:base": 4.30, "480p:step": 0.08, "720p:base": 4.20, "720p:step": 0.15}
				after = map[string]float64{"480p:base": 2.30, "480p:step": 0.18, "720p:base": 4.20, "720p:step": 0.34}
			} else if restore {
				m.ID, m.Label, m.Family, m.ProtocolAdapter = "seedance-2.5", "Seedance 2.5", "seedance", "cc_seedance_v1"
				m.MinSeconds, m.DefaultSeconds, m.MaxSeconds, m.MaxReferenceImages = 5, 5, 30, 10
				at := time.Now().UTC().Add(-48 * time.Hour)
				m.Resolutions = []string{"720p"}
				m.ArchivedResolutions = map[string]time.Time{"480p": at, "1080p": at, "4k": at}
				add("cc-sd2.5-480", "480p", "second", 0.18)
				add("cc-sd2.5-720", "720p", "second", 0.22)
				add("cc-sd2.5-1080", "1080p", "second", 0.28)
				add("cc-sd2.5-4k", "4k", "second", 0.40)
				before = map[string]float64{"480p": 0.33, "720p:base": 7.60, "720p:step": 0.12, "1080p": 0.51, "4k": 0.72}
				after = map[string]float64{"480p": 0.33, "720p": 0.40, "720p:base": 7.60, "720p:step": 0.12, "1080p": 0.51, "4k": 0.72}
			} else {
				add("cc-kling-4.5-480", "480p", "second", 0.12)
				add("cc-kling-4.5-t-480", "480p", "request", 2.90)
				add("cc-kling-4.5-1080", "1080p", "second", 0.20)
				add("cc-kling-4.5-t-1080", "1080p", "request", 4.60)
				if tc == "ordinary" {
					// Both long-clip prices stay below the severe 3.60x threshold.
					before["480p"], before["1080p"] = 0.23, 0.365
					m.MinSeconds = 18
					m.DefaultSeconds = 18
					for j := range prior {
						prior[j].MinSeconds = 18
					}
				}
				if tc == "unsafe" {
					after["480p:base"], after["1080p:base"] = 3, 5
				}
			}
			old, err := compileRegistry("recovery-"+tc, 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: required, Models: []ccModelSpec{m}, SKUs: prior})
			require.NoError(t, err)
			installRegistry(old)
			g := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
			g = patchDispatchGroup(g, old.models[m.ID].pricedSpec(), dispatchUpdate{Tiers: before})
			g.Cards[0].ManagedBy = "dispatch"
			if tc == "manual" {
				g.Cards[0].ManagedBy = "manual"
			}
			if tc == "locked" {
				until := time.Now().Add(time.Hour)
				g.Cards[0].LockedUntil = &until
			}
			next := slices.Clone(prior)
			if restore {
				m.Resolutions = []string{"480p", "720p", "1080p", "4k"}
				m.ArchivedResolutions = nil
			}
			snap := freshCCFixture(old)
			snap.ActiveSKUs = map[string][]ccSKU{}
			snap.Models = map[string]ccCatalogEntry{}
			for j, x := range next {
				if !audit && !restore && x.UpstreamUnit == "second" {
					next[j].Status = "disabled"
					continue
				}
				x.Status, x.ArchivedAt = "active", nil
				next[j] = x
				snap.ActiveSKUs[m.ID] = append(snap.ActiveSKUs[m.ID], x)
				snap.Models[x.ID] = ccCatalogEntry{ModelPrice: x.UpstreamCost, UpstreamUnit: x.UpstreamUnit, SupportsReferenceVideo: true}
			}
			ccVideoCatalog.Lock()
			ccVideoCatalog.snapshot = snap
			ccVideoCatalog.Unlock()
			if tc == "happywan-1.0-prime" {
				legacy := m
				legacy.MaxReferenceVideos, legacy.MinSeconds = 1, 20
				original := ccTariff{spec: legacy, userPrices: before}
				fixed := ccTariff{spec: legacy, userPrices: map[string]float64{"1080p:nv:second": 0.30, "1080p:av:second": 0.30}}
				require.False(t, dispatchTierSevereAnomaly(nil, original, fixed, "1080p", next, 1))
				require.True(t, dispatchTierSevereAnomaly(old, original, fixed, "1080p", next, 1))
				// The no-video curve is safe, but reference clips still exceed 3.60x.
				fixed.userPrices["1080p:av:second"] = 0.98
				require.False(t, dispatchTierSevereAnomaly(old, original, fixed, "1080p", next, 1))
			}
			req := dispatchProposal{Domain: "video.cc", Site: "site", Proposal: "recovery-" + tc, Action: "upsert_model", Requested: "l2", Required: required, Video: &dispatchVideo{Model: m, SKUs: next, Dry: true, Updates: []dispatchUpdate{{Group: g.ID, Expected: g.Revision, Owner: "dispatch", Action: "keep", Tiers: after}}}}
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
			raw := func(v any) string { b, e := json.Marshal(v); require.NoError(t, e); return string(b) }
			mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
			mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v2", RegistryCapability, time.Now()))
			mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
			for _, x := range snap.ActiveSKUs[m.ID] {
				mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs(x.ID, x.UpstreamCost).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
			}
			for range old.models[m.ID].Resolutions {
				mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(true, true))
			}
			mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))
			result, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(req)))
			require.NoError(t, err)
			p, ok := result.(dispatchPlan)
			require.True(t, ok)
			require.NoError(t, mock.ExpectationsWereMet())
			require.False(t, p.Eligible)
			if audit {
				require.True(t, p.Dry, "blockers=%v errors=%v", p.Blockers, p.Errors)
				require.Equal(t, "L2", p.Risk)
				require.Contains(t, p.Denials, "audit_anomaly_remediation_requires_l2")
				require.NotContains(t, p.Denials, "emergency_floor_recovery_requires_l2")
				return
			}
			if restore || tc == "kling-4.5" {
				require.True(t, p.Dry, "blockers=%v errors=%v", p.Blockers, p.Errors)
				require.Equal(t, "L2", p.Risk)
				if restore {
					require.Contains(t, p.Denials, "tier_ladder_reprice_requires_l2")
					require.NotContains(t, p.Denials, "emergency_floor_recovery_requires_l2")
				} else {
					require.Contains(t, p.Denials, "emergency_floor_recovery_requires_l2")
				}
				return
			}
			require.False(t, p.Dry)
			require.Contains(t, p.Blockers, "price_change_cooldown")
			require.Contains(t, p.Blockers, "price_decrease_cooldown")
			require.NotContains(t, p.Denials, "emergency_floor_recovery_requires_l2")
			switch tc {
			case "manual":
				require.Contains(t, p.Blockers, "MANUAL_OWNED_CARD")
			case "locked":
				require.Contains(t, p.Blockers, "card_locked")
			case "unsafe":
				require.Contains(t, p.Blockers, "primary_margin_floor")
			}
		})
	}
}

func TestDispatchFloorRecoveryRequiresCompleteLiveCoverage(t *testing.T) {
	m := ccModelSpec{ID: "video", Status: "active", MinSeconds: 5, MaxSeconds: 15, Resolutions: []string{"720p"}, Ratios: []string{"16:9", "9:16"}, MaxReferenceVideos: 1}
	old := ccTariff{model: m.ID, spec: m, userPrices: map[string]float64{"720p": 0.30}, factor: 1}
	next := old
	next.userPrices = map[string]float64{"720p": 0.40}
	x := ccSKU{Resolution: "720p", Status: "canary", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.20, MinSeconds: 5, MaxSeconds: 15}
	cheap := x
	cheap.UpstreamCost = 0.01
	check := func(factor float64, wantCovered, wantRecovery bool, skus ...ccSKU) {
		t.Helper()
		covered, recovery := dispatchTierFloor(nil, old, next, "720p", skus, factor)
		require.Equal(t, wantCovered, covered)
		require.Equal(t, wantRecovery, recovery)
	}
	check(1, true, false, x)
	for _, status := range []string{"disabled", "archived"} {
		cheap.Status = status
		check(0.8, true, true, x, cheap)
	}
	cheap.Status = "active"
	check(0.8, true, false, x, cheap)
	cheap.Material = "nv"
	check(0.8, true, true, x, cheap)
	x.Ratios = []string{"16:9"}
	check(0.8, false, false, x, cheap)
	x.Ratios = nil
	x.MaxSeconds = 14
	check(0.8, false, false, x, cheap)
	x.MaxSeconds = 15
	old.userPrices = map[string]float64{"720p:av:second": 0.40}
	check(1, true, true, x)
}
