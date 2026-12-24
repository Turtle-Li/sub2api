//go:build unit

package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestDispatchRemediationCapabilityShrinkAndNVLossEvidence(t *testing.T) {
	old, err := compileRegistry("rev-1", 1, seedRegistry())
	require.NoError(t, err)

	// 1. Seedance 2.5 simultaneously archives disappeared 1080p/4k tiers and shrinks MaxReferenceVideos 10 -> 0.
	baseSpec := old.models[CCVideoModel]
	require.Equal(t, 10, baseSpec.MaxReferenceVideos)
	now := time.Now().UTC()

	shrunkSpec := baseSpec
	shrunkSpec.Resolutions = []string{"480p", "720p"}
	shrunkSpec.ArchivedResolutions = map[string]time.Time{"1080p": now, "4k": now}
	shrunkSpec.MaxReferenceVideos = 0
	var skus []ccSKU
	for _, s := range old.skus[CCVideoModel] {
		if s.Resolution == "1080p" || s.Resolution == "4k" {
			s.Status = "archived"
			at := now
			s.ArchivedAt = &at
		} else if s.Resolution == "480p" {
			s.Material = "nv"
		}
		skus = append(skus, s)
	}
	req := dispatchProposal{
		Proposal: "prop-shrink-videos", Site: "site-1", Domain: "video.cc",
		Action: "upsert_model", Requested: "l2", Required: 3,
		Video: &dispatchVideo{Model: shrunkSpec, SKUs: skus, Dry: true},
	}
	next, err := candidateRegistry(old, req)
	require.NoError(t, err)
	require.Equal(t, 0, next.models[CCVideoModel].MaxReferenceVideos)
	require.Equal(t, []string{"480p", "720p"}, next.models[CCVideoModel].Resolutions)

	// 2. Capability expansion alongside a resolution change must remain strictly rejected.
	expandedSpec := shrunkSpec
	expandedSpec.MaxReferenceVideos = 12
	reqExpand := req
	reqExpand.Video = &dispatchVideo{Model: expandedSpec, SKUs: skus, Dry: true}
	_, err = candidateRegistry(old, reqExpand)
	require.Error(t, err)

	expandedDur := shrunkSpec
	expandedDur.MaxSeconds = baseSpec.MaxSeconds + 5
	reqExpandDur := req
	reqExpandDur.Video = &dispatchVideo{Model: expandedDur, SKUs: skus, Dry: true}
	_, err = candidateRegistry(old, reqExpandDur)
	require.Error(t, err)

	// 3. NV-only tier shrink evidence is allowed for L2 review (allowNVLoss=true) when model requires videos,
	// but forbidden for strict absence checks (allowNVLoss=false) and unattended auto_unavailable execution.
	ccVideoCatalog.Lock()
	prevSnap := ccVideoCatalog.snapshot
	prevPending := ccVideoCatalog.pendingLoss
	ccVideoCatalog.pendingLoss = nil
	ccVideoCatalog.snapshot = &ccCatalogSnapshot{
		SyncedAt:          time.Now(),
		DefaultGroupRatio: 1,
		Models: map[string]ccCatalogEntry{
			"cc-sd2.5-480":   {ModelPrice: 0.18, SupportsReferenceVideo: false},
			"cc-sd2.5-t-480": {ModelPrice: 4.40, SupportsReferenceVideo: false},
			"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true},
		},
		ActiveSKUs: map[string][]ccSKU{
			CCVideoModel: {
				{ID: "cc-sd2.5-480", LogicalModel: CCVideoModel, Resolution: "480p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.18, Status: "active"},
				{ID: "cc-sd2.5-t-480", LogicalModel: CCVideoModel, Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.40, Status: "active"},
				{ID: "cc-sd2.5-t-720", LogicalModel: CCVideoModel, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, Status: "active"},
			},
		},
	}
	ccVideoCatalog.Unlock()
	t.Cleanup(func() {
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = prevSnap
		ccVideoCatalog.pendingLoss = prevPending
		ccVideoCatalog.Unlock()
	})

	// 1080p and 4k are completely absent -> passes both strict and allowNVLoss.
	require.True(t, tierShrinkEvidenceFor(old, CCVideoModel, []string{"1080p", "4k"}, false))
	require.True(t, tierShrinkEvidenceFor(old, CCVideoModel, []string{"1080p", "4k"}, true))
	// 480p still exists upstream as nv-only -> rejected by strict mode, accepted by L2 allowNVLoss.
	require.False(t, tierShrinkEvidenceFor(old, CCVideoModel, []string{"480p", "1080p", "4k"}, false))
	require.True(t, tierShrinkEvidenceFor(old, CCVideoModel, []string{"480p", "1080p", "4k"}, true))
	// 720p still has an active `all` SKU -> rejected by both.
	require.False(t, tierShrinkEvidenceFor(old, CCVideoModel, []string{"720p"}, true))

	// Auto-unavailable must be rejected when tier_shrink_nv_loss_requires_l2 is present.
	nvArchiveSpec := baseSpec
	nvArchiveSpec.Resolutions = []string{"720p"}
	nvArchiveSpec.ArchivedResolutions = map[string]time.Time{"480p": now, "1080p": now, "4k": now}
	var archSKUs []ccSKU
	for _, s := range old.skus[CCVideoModel] {
		if s.Resolution != "720p" {
			s.Status = "archived"
			at := now
			s.ArchivedAt = &at
		}
		archSKUs = append(archSKUs, s)
	}
	g := dispatchGroup{
		ID: 50, Managed: true, Revision: 5,
		Allow: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}},
		Cards: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{CCVideoModel}, ManagedBy: "manual", PricingRevision: 5}},
	}
	reqArch := dispatchProposal{
		Proposal: "prop-nv-arch", Site: "site-1", Domain: "video.cc",
		Action: "upsert_model", Requested: "l2", Required: 3,
		Video: &dispatchVideo{
			Model:   nvArchiveSpec,
			SKUs:    archSKUs,
			Updates: []dispatchUpdate{{Group: 50, Action: "keep", Expected: 5, Owner: "dispatch"}},
			Dry:     true,
		},
	}
	nextArch, err := candidateRegistry(old, reqArch)
	require.NoError(t, err)
	plan := dispatchPlan{
		ID: "plan-1", Site: "site-1", Domain: "video.cc", Hash: "h1", SpecHash: nextArch.models[CCVideoModel].SpecSHA256,
		Expires: time.Now().Add(time.Hour), Dry: true, Gate: dispatchGate{OK: true},
		Denials:   []string{"tier_shrink_requires_l2", "tier_shrink_nv_loss_requires_l2"},
		Revisions: dispatchRevisions{ID: old.id, Version: old.version, Groups: map[string]int64{"50:" + CCVideoModel: 5}},
	}
	apply := dispatchApply{
		Site: "site-1", Domain: "video.cc", Proposal: reqArch.Proposal, PlanID: plan.ID, PlanHash: plan.Hash,
		Execution: "auto_unavailable",
		Approval:  dispatchApproval{Channel: "auto_unavailable", Approver: "system", At: time.Now(), Action: "auto_1"},
		Expected:  plan.Revisions,
		Video:     reqArch.Video,
	}
	err = checkApplyWithContext(apply, dispatchIdentity{Site: "site-1", Revision: old.id, Version: old.version, Writes: true}, savedDispatchPlan{Proposal: reqArch, Plan: plan}, plan, old, nextArch, map[int64]dispatchGroup{50: g})
	require.EqualError(t, err, "AUTO_UNAVAILABLE_NOT_ELIGIBLE")
}

func TestDispatchRemediationLegacyNVTierRejectedForNVLossArchive(t *testing.T) {
	payload := seedRegistry()
	// Make 480p on seedance-2.5 a legacy nv-only tier while model still keeps MaxReferenceVideos=10.
	for i := range payload.SKUs {
		if payload.SKUs[i].LogicalModel == CCVideoModel && payload.SKUs[i].Resolution == "480p" {
			payload.SKUs[i].Material = "nv"
		}
	}
	reg, err := compileRegistry("rev-nv", 1, payload)
	require.NoError(t, err)

	ccVideoCatalog.Lock()
	prevSnap := ccVideoCatalog.snapshot
	prevPending := ccVideoCatalog.pendingLoss
	ccVideoCatalog.pendingLoss = nil
	ccVideoCatalog.snapshot = &ccCatalogSnapshot{
		SyncedAt:          time.Now(),
		DefaultGroupRatio: 1,
		Models: map[string]ccCatalogEntry{
			"cc-sd2.5-480":   {ModelPrice: 0.18, SupportsReferenceVideo: false},
			"cc-sd2.5-t-480": {ModelPrice: 4.40, SupportsReferenceVideo: false},
			"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true},
		},
		ActiveSKUs: map[string][]ccSKU{
			CCVideoModel: {
				{ID: "cc-sd2.5-480", LogicalModel: CCVideoModel, Resolution: "480p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.18, Status: "active"},
				{ID: "cc-sd2.5-t-480", LogicalModel: CCVideoModel, Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.40, Status: "active"},
				{ID: "cc-sd2.5-t-720", LogicalModel: CCVideoModel, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, Status: "active"},
			},
		},
	}
	ccVideoCatalog.Unlock()
	t.Cleanup(func() {
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = prevSnap
		ccVideoCatalog.pendingLoss = prevPending
		ccVideoCatalog.Unlock()
	})

	// Because 480p never had a live `all` SKU, nv-loss archival must NOT be allowed.
	require.False(t, tierShrinkEvidenceFor(reg, CCVideoModel, []string{"480p"}, true))
}

func TestCCVideoCatalogUpstreamUnitDriftBlocksRouting(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	prevReg := currentRegistry()
	t.Cleanup(func() { installRegistry(prevReg) })

	payload := seedRegistry()
	hwSpec := ccModelSpec{
		ID: "happywan-1.0-prime", Family: "happywan", ProtocolAdapter: "cc_happywan_v1", Origin: CCVideoOrigin,
		Status: "active", PricingMode: "base_plus_second", Label: "HappyWan Prime",
		BestFor: "test", MinSeconds: 4, MaxSeconds: 15, DefaultSeconds: 5,
		SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true,
		MaxReferenceImages: 3, MaxReferenceVideos: 0, MaxReferenceAudios: 1, MaxPromptChars: CCMaxPromptChars,
		Resolutions: []string{"480p", "720p"}, Ratios: []string{"16:9"},
	}
	payload.Models = append(payload.Models, hwSpec)
	payload.SKUs = append(payload.SKUs,
		ccSKU{ID: "cc-happywan-prime-t-480", LogicalModel: hwSpec.ID, Resolution: "480p", Material: "nv", UpstreamUnit: "request", BillingGranularity: "per_request", UpstreamCost: 2.80, BaselineCostMin: 1.40, BaselineCostMax: 5.60, MinSeconds: 4, MaxSeconds: 15, Status: "active"},
		ccSKU{ID: "cc-happywan-prime-720", LogicalModel: hwSpec.ID, Resolution: "720p", Material: "nv", UpstreamUnit: "second", BillingGranularity: "per_second", UpstreamCost: 0.45, BaselineCostMin: 0.22, BaselineCostMax: 0.90, MinSeconds: 4, MaxSeconds: 15, Status: "active"},
	)
	reg, err := compileRegistry("rev-hw-unit", 1, payload)
	require.NoError(t, err)
	installRegistry(reg)

	// 1. Apply a full healthy catalog via the real applyCCVideoCatalogSnapshot path
	// (including multiple Seedance/Kling SKUs so an incomplete snapshot triggers >50% loss protection).
	rawFull := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-happywan-prime-720", "model_price": 0.45, "enable_groups": ["default"], "billing_granularity": "per_second"},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-t-480", "model_price": 4.40, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-720", "model_price": 0.22, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-t-720", "model_price": 4.20, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-1080", "model_price": 0.28, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-t-1080", "model_price": 7.40, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-4k", "model_price": 0.35, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-kling-4.5-480", "model_price": 0.16, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapFull, err := parseCCVideoPricingResponse(strings.NewReader(rawFull))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapFull)
	require.Len(t, reg.available(hwSpec.ID, true), 2)
	require.False(t, CCVideoCatalogUnavailable(hwSpec.ID, ccSizes["480p"][0], false))

	// 2. R2 P0-01 regression: incomplete snapshot (>50% of previous SKUs missing -> retains old snapshot),
	// yet cc-happywan-prime-t-480 flipped from request to per_second_billing:true at unchanged ¥2.80.
	// Retaining the old snapshot MUST still immediately isolate the drifted SKU!
	rawPartialDrift := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": true},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapPartialDrift, err := parseCCVideoPricingResponse(strings.NewReader(rawPartialDrift))
	require.NoError(t, err)
	require.True(t, snapPartialDrift.Conflicts["cc-happywan-prime-t-480"], "unit-drifted SKU must enter snapshot.Conflicts")
	applyCCVideoCatalogSnapshot(snapPartialDrift)

	// Old snapshot retained (cc-happywan-prime-720 still healthy), while drifted 480p is immediately isolated.
	availAfterPartial := reg.available(hwSpec.ID, true)
	require.Len(t, availAfterPartial, 1)
	require.Equal(t, "cc-happywan-prime-720", availAfterPartial[0].ID)
	require.True(t, CCVideoCatalogUnavailable(hwSpec.ID, ccSizes["480p"][0], false), "drifted 480p must be isolated even when old snapshot is retained")
	require.False(t, CCVideoCatalogReady("cc-happywan-prime-t-480"))

	// 3. Full snapshot with unit flips, field conflict, and HappyWan missing structured unit -> all fail closed!
	raw := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"]},
			{"model_name": "cc-happywan-prime-720", "model_price": 0.45, "enable_groups": ["default"], "billing_granularity": "per_request"},
			{"model_name": "cc-sd2.5-720", "model_price": 0.30, "enable_groups": ["default"], "upstream_unit": "second", "per_second_billing": false},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snap, err := parseCCVideoPricingResponse(strings.NewReader(raw))
	require.NoError(t, err)
	require.True(t, snap.Conflicts["cc-happywan-prime-t-480"], "HappyWan missing structured unit fields must fail closed")
	require.True(t, snap.Conflicts["cc-happywan-prime-720"], "unit-flipped 720p must fail closed")
	require.True(t, snap.Conflicts["cc-sd2.5-720"], "conflicting unit fields must mark SKU as conflicting")
	require.Empty(t, snap.ActiveSKUs[hwSpec.ID], "unverified/drifted HappyWan SKUs must not appear in ActiveSKUs")

	// Apply twice to confirm beyond pendingLoss threshold.
	applyCCVideoCatalogSnapshot(snap)
	applyCCVideoCatalogSnapshot(snap)

	require.Empty(t, reg.available(hwSpec.ID, true), "unverified/drifted SKUs must be excluded from live routing")
	require.True(t, CCVideoCatalogUnavailable(hwSpec.ID, ccSizes["480p"][0], false), "missing-unit HappyWan 480p must report unavailable")
	require.True(t, CCVideoCatalogUnavailable(hwSpec.ID, ccSizes["720p"][0], false), "drifted 720p tier with no fallback must report unavailable")

	// 4. When explicit structured units match registry, routing recovers cleanly.
	rawOK := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-happywan-prime-720", "model_price": 0.45, "enable_groups": ["default"], "billing_granularity": "per_second"}
		]
	}`
	snapOK, err := parseCCVideoPricingResponse(strings.NewReader(rawOK))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapOK)
	applyCCVideoCatalogSnapshot(snapOK)

	avail := reg.available(hwSpec.ID, true)
	require.Len(t, avail, 2)
	require.False(t, CCVideoCatalogUnavailable(hwSpec.ID, ccSizes["480p"][0], false))

	// 5. R3 P0-01: partial snapshot (>50% lost -> retains old snapshot) where Prime 480p stays
	//    per-request (same unit!) but hikes ¥2.80 -> ¥5.00. Retained old snapshot MUST immediately
	//    isolate the hiked SKU so quote / pre-hold / routing cannot route at stale ¥2.80!
	snapFull2, err := parseCCVideoPricingResponse(strings.NewReader(rawFull))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapFull2)
	applyCCVideoCatalogSnapshot(snapFull2)
	require.Len(t, reg.available(hwSpec.ID, true), 2)

	rawPartialHike := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 5.00, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapPartialHike, err := parseCCVideoPricingResponse(strings.NewReader(rawPartialHike))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapPartialHike)

	availAfterHike := reg.available(hwSpec.ID, true)
	require.Len(t, availAfterHike, 1, "hiked Prime 480p must be isolated even when old snapshot is retained")
	require.Equal(t, "cc-happywan-prime-720", availAfterHike[0].ID)
	require.True(t, CCVideoCatalogUnavailable(hwSpec.ID, ccSizes["480p"][0], false))
	require.False(t, reg.canSendCC(ccTestAccount(), hwSpec.ID, CCVideoPlan{
		UpstreamModel: "cc-happywan-prime-t-480", Resolution: "480p", Ratio: "16:9", Seconds: 4,
		FinalAmount: 4.335, SpecSHA256: reg.models[hwSpec.ID].SpecSHA256,
	}), "pre-hold canSendCC must reject hiked SKU on retained snapshot")

	// 6. R3 P0-01b: partial snapshot where group_ratio.default increases (1.0 -> 1.2) -> ALL retained
	//    SKUs have stale low cost and must be isolated immediately.
	snapFull3, err := parseCCVideoPricingResponse(strings.NewReader(rawFull))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapFull3)
	applyCCVideoCatalogSnapshot(snapFull3)
	rawPartialRatioHike := `{
		"success": true,
		"group_ratio": {"default": 1.2},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapRatioHike, err := parseCCVideoPricingResponse(strings.NewReader(rawPartialRatioHike))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapRatioHike)
	require.Empty(t, reg.available(hwSpec.ID, true), "default group_ratio increase in partial snapshot must isolate all retained SKUs")

	// 7. R3 P1-01: description unit contradiction (per_second_billing:false + "按秒") AND single-row
	//    malformed field type (per_second_billing:"true") isolate only the bad rows without discarding
	//    conflict evidence for the rest of the catalog.
	rawDescAndType := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false, "description": "480p 按秒计费"},
			{"model_name": "cc-happywan-prime-720", "model_price": 0.45, "enable_groups": ["default"], "per_second_billing": "true"},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapDescAndType, err := parseCCVideoPricingResponse(strings.NewReader(rawDescAndType))
	require.NoError(t, err, "single malformed row must not abort parsing the whole catalog")
	require.True(t, snapDescAndType.Conflicts["cc-happywan-prime-t-480"], "description unit contradiction must mark SKU conflicting")
	require.True(t, snapDescAndType.Conflicts["cc-happywan-prime-720"], "malformed per_second_billing type must isolate SKU into Conflicts")
	require.NotContains(t, snapDescAndType.Conflicts, "cc-sd2.5-480")
	require.Contains(t, snapDescAndType.Models, "cc-sd2.5-480")
}

func TestCCVideoCatalogDiscoveredActivationHikeAndDuplicateDescOrder(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	prevReg := currentRegistry()
	t.Cleanup(func() { installRegistry(prevReg) })

	// 1. R4 P0-01: First observe HappyWan Prime 480p as an UNREGISTERED SKU (lands in prev.Discovered).
	rawDiscovered := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-t-480", "model_price": 4.40, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-720", "model_price": 0.22, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-t-720", "model_price": 4.20, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-1080", "model_price": 0.28, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-t-1080", "model_price": 7.40, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-4k", "model_price": 0.35, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-kling-4.5-480", "model_price": 0.16, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapDisc, err := parseCCVideoPricingResponse(strings.NewReader(rawDiscovered))
	require.NoError(t, err)
	require.Contains(t, snapDisc.Discovered, "cc-happywan-prime-t-480")
	require.NotContains(t, snapDisc.Models, "cc-happywan-prime-t-480")
	applyCCVideoCatalogSnapshot(snapDisc)
	applyCCVideoCatalogSnapshot(snapDisc)

	// Now activate happywan-1.0-prime in registry while catalog still holds it in prev.Discovered.
	payload := seedRegistry()
	hwSpec := ccModelSpec{
		ID: "happywan-1.0-prime", Family: "happywan", ProtocolAdapter: "cc_happywan_v1", Origin: CCVideoOrigin,
		Status: "active", PricingMode: "base_plus_second", Label: "HappyWan Prime",
		BestFor: "test", MinSeconds: 4, MaxSeconds: 15, DefaultSeconds: 5,
		SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true,
		MaxReferenceImages: 3, MaxReferenceVideos: 0, MaxReferenceAudios: 1, MaxPromptChars: CCMaxPromptChars,
		Resolutions: []string{"480p"}, Ratios: []string{"16:9"},
	}
	payload.Models = append(payload.Models, hwSpec)
	payload.SKUs = append(payload.SKUs, ccSKU{
		ID: "cc-happywan-prime-t-480", LogicalModel: hwSpec.ID, Resolution: "480p", Material: "nv",
		UpstreamUnit: "request", BillingGranularity: "per_request", UpstreamCost: 2.80,
		BaselineCostMin: 1.40, BaselineCostMax: 5.60, MinSeconds: 4, MaxSeconds: 15, Status: "active",
	})
	regHW, err := compileRegistry("rev-hw-disc", 1, payload)
	require.NoError(t, err)
	installRegistry(regHW)
	require.Len(t, regHW.available(hwSpec.ID, true), 1)

	// Case A: Partial catalog (>50% lost) where default group_ratio jumps 1.0 -> 2.0 and Prime SKU is omitted.
	rawRatioJump := `{
		"success": true,
		"group_ratio": {"default": 2.0},
		"data": [
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapJump, err := parseCCVideoPricingResponse(strings.NewReader(rawRatioJump))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapJump)
	require.Empty(t, regHW.available(hwSpec.ID, true), "Discovered SKU must be isolated when partial catalog raises default group_ratio")
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, CCVideoPlan{
		UpstreamModel: "cc-happywan-prime-t-480", Resolution: "480p", Ratio: "16:9", Seconds: 4,
		FinalAmount: 4.335, SpecSHA256: regHW.models[hwSpec.ID].SpecSHA256,
	}))

	// Case B: Reset to prev.Discovered state, then partial catalog returns Prime SKU hiked ¥2.80 -> ¥5.00.
	installRegistry(prevReg)
	snapDisc2, err := parseCCVideoPricingResponse(strings.NewReader(rawDiscovered))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapDisc2)
	applyCCVideoCatalogSnapshot(snapDisc2)
	installRegistry(regHW)
	require.Len(t, regHW.available(hwSpec.ID, true), 1)

	rawDiscHike := `{
		"success": true,
		"group_ratio": {"default": 1.0},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 5.00, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapDiscHike, err := parseCCVideoPricingResponse(strings.NewReader(rawDiscHike))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapDiscHike)
	require.Empty(t, regHW.available(hwSpec.ID, true), "SKU previously in prev.Discovered must be isolated on partial-snapshot price hike")

	// 2. R4 P1-01: Duplicate offers with contradictory unit descriptions (no structured unit fields)
	//    must trigger Conflicts regardless of row ordering (forward and reverse).
	forwardDup := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-sd2.5-t-480", "model_price": 4.40, "enable_groups": ["default"], "description": "480p 按秒"},
			{"model_name": "cc-sd2.5-t-480", "model_price": 4.40, "enable_groups": ["default"], "description": "480p 按次"},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"]}
		]
	}`
	reverseDup := `{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{"model_name": "cc-sd2.5-t-480", "model_price": 4.40, "enable_groups": ["default"], "description": "480p 按次"},
			{"model_name": "cc-sd2.5-t-480", "model_price": 4.40, "enable_groups": ["default"], "description": "480p 按秒"},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"]}
		]
	}`
	for name, body := range map[string]string{"forward": forwardDup, "reverse": reverseDup} {
		s, err := parseCCVideoPricingResponse(strings.NewReader(body))
		require.NoError(t, err, name)
		require.True(t, s.Conflicts["cc-sd2.5-t-480"], "R4 P1-01 %s order must flag duplicate contradictory descriptions as Conflicts", name)
		require.NotContains(t, s.Models, "cc-sd2.5-t-480", name)
	}

	// 3. R5 P0-01: Reverse order ("drift BEFORE registry activation") across two consecutive Discovered snapshots.
	//    Poll 1: Prime 480p discovered at ¥2.80/request (unregistered).
	//    Poll 2: Still unregistered, partial catalog (>50% lost) returns Prime 480p at unchanged ¥2.80 but per_second_billing:true.
	//    Poll 3: Registry activates Prime 480p as per-request -> MUST ALREADY BE ISOLATED!
	installRegistry(prevReg)
	snapDisc3, err := parseCCVideoPricingResponse(strings.NewReader(rawDiscovered))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapDisc3)
	applyCCVideoCatalogSnapshot(snapDisc3)

	rawDiscUnitFlip := `{
		"success": true,
		"group_ratio": {"default": 1.0},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": true},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"}
		]
	}`
	snapDiscFlip, err := parseCCVideoPricingResponse(strings.NewReader(rawDiscUnitFlip))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapDiscFlip)

	// Activate registry AFTER the Discovered->Discovered unit flip.
	installRegistry(regHW)
	require.Empty(t, regHW.available(hwSpec.ID, true), "R5 P0-01: Discovered->Discovered unit flip before activation must isolate SKU")
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, CCVideoPlan{
		UpstreamModel: "cc-happywan-prime-t-480", Resolution: "480p", Ratio: "16:9", Seconds: 4,
		FinalAmount: 4.335, SpecSHA256: regHW.models[hwSpec.ID].SpecSHA256,
	}))

	// 4. R5 P0-02: Even when refreshCCVideoCatalog returns an error (zero registered SKUs or malformed unrelated row),
	//    confirmed default ratio hike or confirmed single-SKU price hike MUST immediately isolate stale prices!
	installRegistry(regHW)
	snapFullHW, err := parseCCVideoPricingResponse(strings.NewReader(rawDiscovered))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapFullHW)
	applyCCVideoCatalogSnapshot(snapFullHW)
	require.Len(t, regHW.available(hwSpec.ID, true), 1)

	svc := &OpenAIGatewayService{}
	doRefresh := func(body string) error {
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		return svc.refreshCCVideoCatalog(t.Context(), client)
	}

	// Case 4a: Unrelated malformed row (model_price:"bad") causes refresh error, yet Prime 480p hiked ¥2.80 -> ¥5.00 in same payload.
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 1.0},
		"data": [
			{"model_name": "unrelated-other", "model_price": "bad", "enable_groups": ["default"]},
			{"model_name": "cc-happywan-prime-t-480", "model_price": 5.00, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.Error(t, err)
	require.Empty(t, regHW.available(hwSpec.ID, true), "R5 P0-02a: malformed unrelated row must not discard confirmed price hike isolation")

	// Case 4b: Re-seed healthy snapshot, then payload returns default:2.0 with ZERO registered SKUs -> refresh fails yet ALL stale SKUs isolated!
	snapFullHW2, err := parseCCVideoPricingResponse(strings.NewReader(rawDiscovered))
	require.NoError(t, err)
	applyCCVideoCatalogSnapshot(snapFullHW2)
	applyCCVideoCatalogSnapshot(snapFullHW2)
	require.Len(t, regHW.available(hwSpec.ID, true), 1)

	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 2.0},
		"data": [
			{"model_name": "completely-unknown-model", "model_price": 1.0, "enable_groups": ["default"]}
		]
	}`)
	require.Error(t, err)
	require.Empty(t, regHW.available(hwSpec.ID, true), "R5 P0-02b: confirmed default group_ratio hike must isolate all stale SKUs even when refresh fails with zero registered models")
}

func TestCCVideoCatalogMalformedRowGroupRatioAndArchivedRestoreIsolation(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	prevReg := currentRegistry()
	t.Cleanup(func() { installRegistry(prevReg) })

	hwSpec := ccModelSpec{
		ID: "happywan-1.0-prime", Family: "happywan", ProtocolAdapter: "cc_happywan_v1", Origin: CCVideoOrigin,
		Status: "active", PricingMode: "base_plus_second", Label: "HappyWan Prime",
		BestFor: "test", MinSeconds: 4, MaxSeconds: 15, DefaultSeconds: 5,
		SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true,
		MaxReferenceImages: 50, MaxReferenceVideos: 0, MaxReferenceAudios: 1, MaxPromptChars: CCMaxPromptChars,
		Resolutions: []string{"480p", "720p"}, Ratios: []string{"16:9"},
	}
	sku480 := ccSKU{
		ID: "cc-happywan-prime-t-480", LogicalModel: hwSpec.ID, Resolution: "480p", Material: "nv", Status: "active",
		UpstreamUnit: "request", BillingGranularity: "per_request", UpstreamCost: 2.80,
		BaselineCostMin: 1.40, BaselineCostMax: 5.60, MinSeconds: 4, MaxSeconds: 15,
	}
	sku720 := ccSKU{
		ID: "cc-happywan-prime-t-720", LogicalModel: hwSpec.ID, Resolution: "720p", Material: "nv", Status: "active",
		UpstreamUnit: "request", BillingGranularity: "per_request", UpstreamCost: 5.20,
		BaselineCostMin: 3.00, BaselineCostMax: 7.50, MinSeconds: 4, MaxSeconds: 15,
	}
	makeReg := func(status480 string) *registrySnapshot {
		t.Helper()
		payload := seedRegistry()
		s480 := sku480
		s480.Status = status480
		payload.Models = append(payload.Models, hwSpec)
		payload.SKUs = append(payload.SKUs, s480, sku720)
		reg, err := compileRegistry("rev-r6-"+status480, 30, payload)
		require.NoError(t, err)
		return reg
	}
	regActive := makeReg("active")
	regArchived480 := makeReg("archived")

	rawFull := `{
		"success": true,
		"group_ratio": {"default": 1.0},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-happywan-prime-t-720", "model_price": 5.20, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-720", "model_price": 0.22, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-1080", "model_price": 0.45, "enable_groups": ["default"], "upstream_unit": "second"},
			{"model_name": "cc-sd2.5-t-480", "model_price": 0.90, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-t-720", "model_price": 1.50, "enable_groups": ["default"], "upstream_unit": "request"},
			{"model_name": "cc-sd2.5-t-1080", "model_price": 2.80, "enable_groups": ["default"], "upstream_unit": "request"}
		]
	}`

	seedFull := func(reg *registrySnapshot) {
		t.Helper()
		installRegistry(reg)
		snap, err := parseCCVideoPricingResponse(strings.NewReader(rawFull))
		require.NoError(t, err)
		applyCCVideoCatalogSnapshot(snap)
		applyCCVideoCatalogSnapshot(snap)
	}
	svc := &OpenAIGatewayService{}
	doRefresh := func(body string) error {
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		return svc.refreshCCVideoCatalog(t.Context(), client)
	}
	plan480 := func(reg *registrySnapshot) CCVideoPlan {
		return CCVideoPlan{
			UpstreamModel: "cc-happywan-prime-t-480", Resolution: "480p", Ratio: "16:9", Seconds: 4,
			FinalAmount: 4.335, SpecSHA256: reg.models[hwSpec.ID].SpecSHA256,
		}
	}
	plan720 := func(reg *registrySnapshot) CCVideoPlan {
		return CCVideoPlan{
			UpstreamModel: "cc-happywan-prime-t-720", Resolution: "720p", Ratio: "16:9", Seconds: 4,
			FinalAmount: 7.80, SpecSHA256: reg.models[hwSpec.ID].SpecSHA256,
		}
	}
	hasSKU := func(list []ccSKU, id string) bool {
		for _, s := range list {
			if s.ID == id {
				return true
			}
		}
		return false
	}

	// 1. R6 P0-01: Malformed non-price field (description:{}) on the same SKU row that hikes price
	//    must still isolate that SKU while keeping healthy 720p fallback routable.
	seedFull(regActive)
	require.True(t, hasSKU(regActive.available(hwSpec.ID, true), "cc-happywan-prime-t-480"))
	require.True(t, hasSKU(regActive.available(hwSpec.ID, true), "cc-happywan-prime-t-720"))

	err := doRefresh(`{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{
				"model_name": "cc-happywan-prime-t-480",
				"model_price": 5.00,
				"enable_groups": ["default"],
				"per_second_billing": false,
				"description": {}
			},
			{
				"model_name": "cc-happywan-prime-t-720",
				"model_price": 5.20,
				"enable_groups": ["default"],
				"per_second_billing": false
			}
		]
	}`)
	require.Error(t, err)
	availAfterDescErr := regActive.available(hwSpec.ID, true)
	require.False(t, hasSKU(availAfterDescErr, "cc-happywan-prime-t-480"), "R6 P0-01: malformed description on hiked SKU must isolate 480p")
	require.False(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan480(regActive)), "R6 P0-01: pre-send guard must reject isolated 480p")
	require.True(t, hasSKU(availAfterDescErr, "cc-happywan-prime-t-720"), "R6 P0-01: healthy 720p fallback must remain available")
	require.True(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan720(regActive)), "R6 P0-01: healthy 720p fallback must pass canSendCC")

	// 2a. R6 P0-02: Unrelated malformed group_ratio entry ("unrelated_group":"bad") must NOT swallow
	//     confirmed default ratio hike (1.0 -> 2.0); all stale SKUs must be isolated immediately.
	seedFull(regActive)
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 2.0, "unrelated_group": "bad"},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.Error(t, err)
	require.Empty(t, regActive.available(hwSpec.ID, true), "R6 P0-02: unrelated group_ratio error must not swallow default:2.0 hike")
	require.False(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan480(regActive)))
	require.False(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan720(regActive)))

	// 2b. R6 P0-02 variant: Non-array data ("data":"corrupted") with confirmed default:2.0 hike still isolates all SKUs.
	seedFull(regActive)
	err = doRefresh(`{"success": true, "group_ratio": {"default": 2.0}, "data": "corrupted"}`)
	require.Error(t, err)
	require.Empty(t, regActive.available(hwSpec.ID, true), "R6 P0-02 variant: malformed data field must not swallow default:2.0 hike")

	// 2c. Benign malformed unrelated group_ratio with NO ratio/price/unit anomaly keeps exact same snapshot pointer.
	seedFull(regActive)
	beforeBenign, _ := currentCCVideoCatalog()
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 1.0, "unrelated_group": "bad"},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.Error(t, err)
	afterBenign, _ := currentCCVideoCatalog()
	require.Same(t, beforeBenign, afterBenign, "benign malformed group_ratio without anomaly evidence must keep snapshot pointer unchanged")

	// 3a. R6 P1-01: Archived 480p hikes ¥2.80 -> ¥5.00 inside an incomplete (>50% lost) catalog,
	//     then registry restores 480p to active before next catalog refresh -> 480p MUST stay isolated while 720p stays routable.
	seedFull(regArchived480)
	require.False(t, hasSKU(regArchived480.available(hwSpec.ID, true), "cc-happywan-prime-t-480"))
	require.True(t, hasSKU(regArchived480.available(hwSpec.ID, true), "cc-happywan-prime-t-720"))

	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 1.0},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 5.00, "enable_groups": ["default"], "per_second_billing": false},
			{"model_name": "cc-happywan-prime-t-720", "model_price": 5.20, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.NoError(t, err)
	// Restore registry BEFORE next refresh completes.
	installRegistry(regActive)
	availRestored := regActive.available(hwSpec.ID, true)
	require.False(t, hasSKU(availRestored, "cc-happywan-prime-t-480"), "R6 P1-01: archived SKU hiked during partial catalog must remain isolated upon restore")
	require.False(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan480(regActive)))
	require.True(t, hasSKU(availRestored, "cc-happywan-prime-t-720"), "R6 P1-01: healthy 720p fallback must stay available")
	require.True(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan720(regActive)))

	// 3b. R6 P1-01 unit-drift variant: Archived 480p flips request -> second at unchanged ¥2.80 inside partial catalog,
	//     then registry restores 480p to active -> 480p MUST remain isolated while 720p stays routable.
	seedFull(regArchived480)
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 1.0},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": true},
			{"model_name": "cc-happywan-prime-t-720", "model_price": 5.20, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.NoError(t, err)
	installRegistry(regActive)
	availRestoredUnit := regActive.available(hwSpec.ID, true)
	require.False(t, hasSKU(availRestoredUnit, "cc-happywan-prime-t-480"), "R6 P1-01 unit drift: archived SKU flipped to per-second must stay isolated upon restore")
	require.False(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan480(regActive)))
	require.True(t, hasSKU(availRestoredUnit, "cc-happywan-prime-t-720"))
	require.True(t, regActive.canSendCC(ccTestAccount(), hwSpec.ID, plan720(regActive)))
}

func TestCCVideoCatalogNullDefaultRatioBadRatioUnitDriftAndBadPriceNoRefVideo(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	prevReg := currentRegistry()
	t.Cleanup(func() { installRegistry(prevReg) })

	hwSpec := ccModelSpec{
		ID: "happywan-1.0-prime", Family: "happywan", ProtocolAdapter: "cc_happywan_v1", Origin: CCVideoOrigin,
		Status: "active", PricingMode: "base_plus_second", Label: "HappyWan Prime",
		BestFor: "test", MinSeconds: 4, MaxSeconds: 15, DefaultSeconds: 5,
		SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true,
		MaxReferenceImages: 50, MaxReferenceVideos: 3, MaxReferenceAudios: 1, MaxPromptChars: CCMaxPromptChars,
		Resolutions: []string{"480p", "720p"}, Ratios: []string{"16:9"},
	}
	sku480All := ccSKU{
		ID: "cc-happywan-prime-t-480", LogicalModel: hwSpec.ID, Resolution: "480p", Material: "all", Status: "active",
		UpstreamUnit: "request", BillingGranularity: "per_request", UpstreamCost: 2.80,
		BaselineCostMin: 1.40, BaselineCostMax: 5.60, MinSeconds: 4, MaxSeconds: 15,
	}
	sku720All := ccSKU{
		ID: "cc-happywan-prime-t-720", LogicalModel: hwSpec.ID, Resolution: "720p", Material: "all", Status: "active",
		UpstreamUnit: "request", BillingGranularity: "per_request", UpstreamCost: 5.20,
		BaselineCostMin: 3.00, BaselineCostMax: 8.50, MinSeconds: 4, MaxSeconds: 15,
	}
	payload := seedRegistry()
	payload.Models = append(payload.Models, hwSpec)
	payload.SKUs = append(payload.SKUs, sku480All, sku720All)
	regHW, err := compileRegistry("rev-r7-hw", 31, payload)
	require.NoError(t, err)

	fullCatalogWithRatio := func(ratioJSON string) string {
		return `{
			"success": true,
			"group_ratio": {"default": ` + ratioJSON + `},
			"data": [
				{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false},
				{"model_name": "cc-happywan-prime-t-720", "model_price": 5.20, "enable_groups": ["default"], "per_second_billing": false},
				{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "upstream_unit": "second"},
				{"model_name": "cc-sd2.5-720", "model_price": 0.22, "enable_groups": ["default"], "upstream_unit": "second"},
				{"model_name": "cc-sd2.5-1080", "model_price": 0.45, "enable_groups": ["default"], "upstream_unit": "second"},
				{"model_name": "cc-sd2.5-t-480", "model_price": 0.90, "enable_groups": ["default"], "upstream_unit": "request"},
				{"model_name": "cc-sd2.5-t-720", "model_price": 1.50, "enable_groups": ["default"], "upstream_unit": "request"},
				{"model_name": "cc-sd2.5-t-1080", "model_price": 2.80, "enable_groups": ["default"], "upstream_unit": "request"}
			]
		}`
	}

	svc := &OpenAIGatewayService{}
	doRefresh := func(body string) error {
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		return svc.refreshCCVideoCatalog(t.Context(), client)
	}
	seedFull := func(reg *registrySnapshot, ratioJSON string) {
		t.Helper()
		installRegistry(reg)
		snap, parseErr := parseCCVideoPricingResponse(strings.NewReader(fullCatalogWithRatio(ratioJSON)))
		require.NoError(t, parseErr)
		applyCCVideoCatalogSnapshot(snap)
		applyCCVideoCatalogSnapshot(snap)
	}
	hasSKU := func(list []ccSKU, id string) bool {
		for _, s := range list {
			if s.ID == id {
				return true
			}
		}
		return false
	}
	plan480 := func(amount float64) CCVideoPlan {
		return CCVideoPlan{
			UpstreamModel: "cc-happywan-prime-t-480", Resolution: "480p", Ratio: "16:9", Seconds: 4,
			FinalAmount: amount, SpecSHA256: regHW.models[hwSpec.ID].SpecSHA256,
		}
	}
	plan720 := func(amount float64) CCVideoPlan {
		return CCVideoPlan{
			UpstreamModel: "cc-happywan-prime-t-720", Resolution: "720p", Ratio: "16:9", Seconds: 4,
			FinalAmount: amount, SpecSHA256: regHW.models[hwSpec.ID].SpecSHA256,
		}
	}

	// 1. R7 P1-01: Explicit "default": null MUST NOT silently revert ratio 1.4 -> 1.0 and bypass 30% markup floor.
	seedFull(regHW, "1.4")
	beforeNull, _ := currentCCVideoCatalog()
	require.InDelta(t, 1.4, beforeNull.DefaultGroupRatio, 1e-9)
	// Cost = 2.80 * 1.4 = 3.92 -> 30% markup floor = 5.096 -> 4.335 MUST be rejected, 5.20 allowed.
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)))
	require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(5.20)))

	err = doRefresh(fullCatalogWithRatio("null"))
	require.Error(t, err, "R7 P1-01: explicit default:null must be rejected")
	afterNull, _ := currentCCVideoCatalog()
	require.Same(t, beforeNull, afterNull, "R7 P1-01: explicit default:null without other anomalies must keep prior 1.4 snapshot unchanged")
	require.InDelta(t, 1.4, afterNull.DefaultGroupRatio, 1e-9)
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)), "R7 P1-01: floor under 1.4 ratio must still reject 4.335")
	require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(5.20)))

	// 2a. R7 P1-02: Malformed default ratio ("default":"bad") MUST NOT discard price-independent unit drift (request -> second).
	seedFull(regHW, "1.0")
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": "bad"},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": true},
			{"model_name": "cc-happywan-prime-t-720", "model_price": 5.20, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.Error(t, err)
	availAfterBadRatioDrift := regHW.available(hwSpec.ID, true)
	require.False(t, hasSKU(availAfterBadRatioDrift, "cc-happywan-prime-t-480"), "R7 P1-02: unit drift under bad default ratio must isolate 480p")
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)))
	require.True(t, hasSKU(availAfterBadRatioDrift, "cc-happywan-prime-t-720"), "R7 P1-02: healthy 720p fallback must remain available")
	require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan720(7.80)))

	// 2b. R7 P1-02 benign variant: Malformed default ratio with NO unit drift or capability downgrade keeps exact same snapshot pointer.
	seedFull(regHW, "1.0")
	beforeBadRatioBenign, _ := currentCCVideoCatalog()
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": "bad"},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.Error(t, err)
	afterBadRatioBenign, _ := currentCCVideoCatalog()
	require.Same(t, beforeBadRatioBenign, afterBadRatioBenign, "R7 P1-02 benign: malformed default ratio without anomaly must preserve snapshot pointer")

	// 2c. R7 P1-02 Discovered variant: Unregistered SKU flips unit under bad default ratio, then activates -> MUST already be isolated.
	seedFull(prevReg, "1.0")
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": "bad"},
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": true}
		]
	}`)
	require.Error(t, err)
	installRegistry(regHW)
	availDiscBadRatio := regHW.available(hwSpec.ID, true)
	require.False(t, hasSKU(availDiscBadRatio, "cc-happywan-prime-t-480"), "R7 P1-02 discovered: unit drift under bad default ratio before activation must isolate 480p")
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)))
	require.True(t, hasSKU(availDiscBadRatio, "cc-happywan-prime-t-720"))

	// 3a. R7 P2-01: Malformed model_price ("bad") MUST NOT swallow explicit "0视频" reference-video downgrade.
	seedFull(regHW, "1.0")
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{
				"model_name": "cc-happywan-prime-t-480",
				"model_price": "bad",
				"enable_groups": ["default"],
				"per_second_billing": false,
				"description": "4-45s，480p，0视频"
			},
			{
				"model_name": "cc-happywan-prime-t-720",
				"model_price": 5.20,
				"enable_groups": ["default"],
				"per_second_billing": false
			}
		]
	}`)
	require.Error(t, err)
	availAfterNoRef := regHW.available(hwSpec.ID, true)
	require.False(t, hasSKU(availAfterNoRef, "cc-happywan-prime-t-480"), "R7 P2-01: explicit 0视频 downgrade with bad price must isolate prior-all 480p SKU")
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)))
	require.True(t, hasSKU(availAfterNoRef, "cc-happywan-prime-t-720"), "R7 P2-01: healthy 720p fallback must remain available")
	require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan720(7.80)))

	// 3b. R7 P2-01 benign variant: Malformed model_price WITHOUT unit drift or "0视频" downgrade preserves snapshot pointer.
	seedFull(regHW, "1.0")
	beforeBadPriceBenign, _ := currentCCVideoCatalog()
	err = doRefresh(`{
		"success": true,
		"group_ratio": {"default": 1},
		"data": [
			{
				"model_name": "cc-happywan-prime-t-480",
				"model_price": "bad",
				"enable_groups": ["default"],
				"per_second_billing": false,
				"description": "4-45s，480p"
			}
		]
	}`)
	require.Error(t, err)
	afterBadPriceBenign, _ := currentCCVideoCatalog()
	require.Same(t, beforeBadPriceBenign, afterBadPriceBenign, "R7 P2-01 benign: bad price without unit drift or capability downgrade must preserve snapshot pointer")

	// 4a. R8 P1-01: Outer "group_ratio": null MUST NOT silently revert ratio 1.4 -> 1.0 and bypass 30% markup floor.
	seedFull(regHW, "1.4")
	beforeOuterNull, _ := currentCCVideoCatalog()
	outerNullBody := strings.Replace(fullCatalogWithRatio("1.4"), `"group_ratio": {"default": 1.4}`, `"group_ratio": null`, 1)
	err = doRefresh(outerNullBody)
	require.Error(t, err, "R8 P1-01: explicit outer group_ratio:null must be rejected")
	afterOuterNull, _ := currentCCVideoCatalog()
	require.Same(t, beforeOuterNull, afterOuterNull, "R8 P1-01: outer group_ratio:null without anomaly must preserve prior 1.4 snapshot")
	require.InDelta(t, 1.4, afterOuterNull.DefaultGroupRatio, 1e-9)
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)), "R8 P1-01: 1.4 ratio floor must still reject 4.335")
	require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(5.20)))

	// 4b. R8 P1-01 + independent evidence: Outer group_ratio:null with unit drift still isolates drifted 480p while keeping healthy 720p.
	seedFull(regHW, "1.0")
	err = doRefresh(`{
		"success": true,
		"group_ratio": null,
		"data": [
			{"model_name": "cc-happywan-prime-t-480", "model_price": 2.80, "enable_groups": ["default"], "per_second_billing": true},
			{"model_name": "cc-happywan-prime-t-720", "model_price": 5.20, "enable_groups": ["default"], "per_second_billing": false}
		]
	}`)
	require.Error(t, err)
	availOuterNullDrift := regHW.available(hwSpec.ID, true)
	require.False(t, hasSKU(availOuterNullDrift, "cc-happywan-prime-t-480"), "R8 P1-01: outer group_ratio:null must still isolate unit drift")
	require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)))
	require.True(t, hasSKU(availOuterNullDrift, "cc-happywan-prime-t-720"))
	require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan720(7.80)))

	// 5a. R8 P1-02 Scenario A: Non-positive / null / omitted model_price MUST still isolate explicit "0视频" downgrade.
	for _, priceFrag := range []string{`"model_price": null,`, `"model_price": 0,`, `"model_price": -1,`, ``} {
		seedFull(regHW, "1.0")
		err = doRefresh(`{
			"success": true,
			"group_ratio": {"default": 1},
			"data": [
				{
					"model_name": "cc-happywan-prime-t-480",
					` + priceFrag + `
					"enable_groups": ["default"],
					"per_second_billing": false,
					"description": "4-45s，480p，0视频"
				}
			]
		}`)
		require.Error(t, err, "priceFrag=%s", priceFrag)
		avail := regHW.available(hwSpec.ID, true)
		require.False(t, hasSKU(avail, "cc-happywan-prime-t-480"), "R8 P1-02A (%s): 0视频 downgrade must isolate prior-all 480p", priceFrag)
		require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)), "priceFrag=%s", priceFrag)
		require.True(t, hasSKU(avail, "cc-happywan-prime-t-720"), "R8 P1-02A (%s): healthy 720p fallback must remain available", priceFrag)
		require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan720(7.80)), "priceFrag=%s", priceFrag)
	}

	// 5b. R8 P1-02 benign variant: null / zero / negative price WITHOUT anomaly preserves exact snapshot pointer.
	for _, priceFrag := range []string{`"model_price": null,`, `"model_price": 0,`, `"model_price": -1,`, ``} {
		seedFull(regHW, "1.0")
		beforeP, _ := currentCCVideoCatalog()
		err = doRefresh(`{
			"success": true,
			"group_ratio": {"default": 1},
			"data": [
				{
					"model_name": "cc-happywan-prime-t-480",
					` + priceFrag + `
					"enable_groups": ["default"],
					"per_second_billing": false,
					"description": "4-45s，480p"
				}
			]
		}`)
		require.Error(t, err, "benign priceFrag=%s", priceFrag)
		afterP, _ := currentCCVideoCatalog()
		require.Same(t, beforeP, afterP, "R8 P1-02 benign (%s): non-positive price without anomaly must keep snapshot pointer", priceFrag)
	}

	// 5c. R8 P1-02 Scenario B: Pre-registration Discovered SKU flips request -> second with model_price:0 (or null) under normal default:1,
	//     then registry activates per-request SKU -> MUST ALREADY BE ISOLATED!
	for _, priceFrag := range []string{`"model_price": 0,`, `"model_price": null,`, `"model_price": -2,`, ``} {
		seedFull(prevReg, "1.0")
		err = doRefresh(`{
			"success": true,
			"group_ratio": {"default": 1.0},
			"data": [
				{
					"model_name": "cc-happywan-prime-t-480",
					` + priceFrag + `
					"enable_groups": ["default"],
					"per_second_billing": true
				}
			]
		}`)
		require.Error(t, err, "discovered priceFrag=%s", priceFrag)
		installRegistry(regHW)
		avail := regHW.available(hwSpec.ID, true)
		require.False(t, hasSKU(avail, "cc-happywan-prime-t-480"), "R8 P1-02B (%s): Discovered unit drift with non-positive price must isolate 480p after activation", priceFrag)
		require.False(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan480(4.335)), "discovered priceFrag=%s", priceFrag)
		require.True(t, hasSKU(avail, "cc-happywan-prime-t-720"), "discovered priceFrag=%s", priceFrag)
		require.True(t, regHW.canSendCC(ccTestAccount(), hwSpec.ID, plan720(7.80)), "discovered priceFrag=%s", priceFrag)
	}
}

func TestDispatchAdoptManualCardGuards(t *testing.T) {
	spec := ccModelSpec{ID: CCVideoModel, Resolutions: []string{"720p"}, MinSeconds: 4, MaxSeconds: 15}
	makeCard := func(mode BillingMode, currency, owner string, rev int64) *ChannelModelPricing {
		return &ChannelModelPricing{
			Platform:        PlatformOpenAI,
			Models:          []string{CCVideoModel},
			BillingMode:     mode,
			Currency:        currency,
			ManagedBy:       owner,
			PricingRevision: rev,
		}
	}
	runCheck := func(c *ChannelModelPricing, action string, tiers map[string]float64, rev int64, hash string) []string {
		p := &dispatchPlan{}
		u := dispatchUpdate{Group: 50, Action: action, Owner: "dispatch", Tiers: tiers, CardRevision: &rev, CardHash: hash}
		p.checkCard("adopt_manual_card", u, c, spec, spec)
		return p.Blockers
	}

	valid := makeCard(BillingModeVideo, PricingCurrencyCNY, "manual", 7)
	require.Empty(t, runCheck(valid, "keep", nil, 7, ccHash(valid)))

	// Reject non-video BillingMode
	nonVideo := makeCard(BillingModeToken, PricingCurrencyCNY, "manual", 7)
	require.Contains(t, runCheck(nonVideo, "keep", nil, 7, ccHash(nonVideo)), "MANUAL_CARD_MISMATCH")

	// Reject non-CNY currency
	nonCNY := makeCard(BillingModeVideo, "USD", "manual", 7)
	require.Contains(t, runCheck(nonCNY, "keep", nil, 7, ccHash(nonCNY)), "MANUAL_CARD_MISMATCH")

	// Reject already dispatch-managed card
	alreadyDispatch := makeCard(BillingModeVideo, PricingCurrencyCNY, "dispatch", 7)
	require.Contains(t, runCheck(alreadyDispatch, "keep", nil, 7, ccHash(alreadyDispatch)), "MANUAL_CARD_MISMATCH")

	// Reject non-empty tiers or non-keep action
	require.Contains(t, runCheck(valid, "keep", map[string]float64{"720p": 0.5}, 7, ccHash(valid)), "MANUAL_CARD_MISMATCH")
	require.Contains(t, runCheck(valid, "add", nil, 7, ccHash(valid)), "MANUAL_CARD_MISMATCH")
	require.Contains(t, runCheck(valid, "keep", nil, 8, ccHash(valid)), "MANUAL_CARD_MISMATCH")
	require.Contains(t, runCheck(valid, "keep", nil, 7, "wrong-hash"), "MANUAL_CARD_MISMATCH")
}

func TestDispatchPlanAdoptManualCardContract(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	setCCVideoCatalogSnapshotForTest(t, `{"success":true,"data":[{"model_name":"cc-sd2.5-720","model_price":0.22,"enable_groups":["default"]}]}`)
	ctx := t.Context()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	svc := &MediaPublishService{}
	ident := dispatchIdentity{Site: "site-1", Writes: true, L1: true, Revision: seedRevision, Version: 1}
	spec := compiledSeed.models[CCVideoModel]

	mkCard := func(mode BillingMode, currency string) ChannelModelPricing {
		k, _ := ccTestCard(spec.ID)
		card := k.Group.ModelPricing[0]
		card.BillingMode = mode
		card.Currency = currency
		card.ManagedBy = "manual"
		card.PricingRevision = 19
		return card
	}

	runPlan := func(managed bool, card ChannelModelPricing) dispatchPlan {
		t.Helper()
		expectLifecycleValidation(mock)
		mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM dispatch_price_observations").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		cardRev := card.PricingRevision
		g := dispatchGroup{
			ID:       50,
			Managed:  managed,
			Factor:   1,
			Revision: 23,
			Updated:  time.Now().UTC(),
			Allow:    GroupModelAllowlist{Enabled: true, Models: []string{spec.ID}},
			Cards:    []ChannelModelPricing{card},
		}
		prop := dispatchProposal{
			Proposal: "prop-adopt", Site: ident.Site, Domain: "video.cc",
			Action: "adopt_manual_card", Requested: "l2", Required: 1,
			Video: &dispatchVideo{
				Model: spec,
				Dry:   true,
				Updates: []dispatchUpdate{{
					Group:        50,
					Action:       "keep",
					Expected:     23,
					Owner:        "dispatch",
					CardRevision: &cardRev,
					CardHash:     ccHash(&card),
				}},
			},
		}
		plan, _, err := svc.dispatchPlan(ctx, db, ident, compiledSeed, prop, map[int64]dispatchGroup{50: g})
		require.NoError(t, err)
		return plan
	}

	// 1. Valid managed manual video CNY card -> Dry=true, Risk=L2, Eligible=false, empty primary_checks, Group revision bound.
	okPlan := runPlan(true, mkCard(BillingModeVideo, PricingCurrencyCNY))
	require.True(t, okPlan.Dry, "blockers=%v errors=%v", okPlan.Blockers, okPlan.Errors)
	require.Equal(t, "L2", okPlan.Risk)
	require.False(t, okPlan.Eligible)
	require.Equal(t, int64(23), okPlan.Revisions.Groups["50:"+spec.ID])
	checks, _ := okPlan.Margin["primary_checks"].([]dispatchMap)
	require.Empty(t, checks)

	// 2. Unmanaged group -> hard blocked (P1-05).
	unmanagedPlan := runPlan(false, mkCard(BillingModeVideo, PricingCurrencyCNY))
	require.False(t, unmanagedPlan.Dry)
	require.Contains(t, unmanagedPlan.Blockers, "group_not_dispatch_managed")

	// 3. Non-CNY currency -> hard blocked (P1-05).
	usdPlan := runPlan(true, mkCard(BillingModeVideo, "USD"))
	require.False(t, usdPlan.Dry)
	require.Contains(t, usdPlan.Blockers, "MANUAL_CARD_MISMATCH")

	// 4. Non-video billing mode -> hard blocked (P1-05).
	tokenPlan := runPlan(true, mkCard(BillingModeToken, PricingCurrencyCNY))
	require.False(t, tokenPlan.Dry)
	require.Contains(t, tokenPlan.Blockers, "MANUAL_CARD_MISMATCH")

	require.NoError(t, mock.ExpectationsWereMet())
}

func dispatchGroupMockRows(t *testing.T, groups ...dispatchGroup) *sqlmock.Rows {
	t.Helper()
	rows := sqlmock.NewRows([]string{
		"id", "name", "dispatch_managed", "dispatch_canary", "pricing_revision",
		"rate_multiplier", "video_rate_independent", "video_rate_multiplier", "factor",
		"models_list_config", "model_pricing", "video_model_prices", "updated_at",
	})
	for _, g := range groups {
		allowJSON, err := json.Marshal(g.Allow)
		require.NoError(t, err)
		cardsJSON, err := json.Marshal(g.Cards)
		require.NoError(t, err)
		pricesJSON, err := json.Marshal(g.HybridVideoPrices)
		require.NoError(t, err)
		rate := g.Rate
		if rate <= 0 {
			rate = g.Factor
		}
		vrate := g.VideoRate
		if vrate <= 0 {
			vrate = 1
		}
		rows.AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, rate, g.Independent, vrate, g.Factor, string(allowJSON), string(cardsJSON), string(pricesJSON), g.Updated)
	}
	return rows
}

func TestDispatchVerifyPublishAdoptManualBrokenCardAndL2NVArchiveCommitCheck(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	prevReg := currentRegistry()
	t.Cleanup(func() { installRegistry(prevReg) })

	// 1. R2 P1-02: verifyPublish for adopt_manual_card must verify ownership/revision/hash/currency/billingMode
	//    and SUCCEED even when the legacy manual price card is currently below the 30% margin floor
	//    (so post-commit verification does NOT compensate-rollback adoption before the next reprice cycle!).
	setCCVideoCatalogSnapshotForTest(t, `{"success":true,"data":[{"model_name":"cc-sd2.5-720","model_price":0.30,"enable_groups":["default"]}]}`)
	ctx := t.Context()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	spec := compiledSeed.models[CCVideoModel]
	k, _ := ccTestCard(spec.ID)
	brokenCard := k.Group.ModelPricing[0]
	brokenCard.BillingMode = BillingModeVideo
	brokenCard.Currency = PricingCurrencyCNY
	brokenCard.ManagedBy = "manual"
	brokenCard.PricingRevision = 19
	// Intentionally set 720p price to 0.10/s (far below 0.30*1.3=0.39/s floor).
	lowPrice := 0.10
	for i := range brokenCard.Intervals {
		brokenCard.Intervals[i].PerRequestPrice = &lowPrice
	}
	beforeGroup := dispatchGroup{
		ID: 50, Name: "vip", Managed: true, Factor: 0.85, Revision: 23, Updated: time.Now().UTC(),
		Allow: GroupModelAllowlist{Enabled: true, Models: []string{spec.ID}},
		Cards: []ChannelModelPricing{brokenCard},
	}
	cardRev := brokenCard.PricingRevision
	u := dispatchUpdate{
		Group: 50, Action: "keep", Expected: 23, Owner: "dispatch",
		CardRevision: &cardRev, CardHash: ccHash(&brokenCard),
	}
	afterGroup := patchDispatchGroup(beforeGroup, spec, u)
	afterGroup.Revision = 24
	afterGroup.Cards[0].PricingRevision = 24
	require.Equal(t, "dispatch", afterGroup.card(spec.ID).ManagedBy)

	// Compile candidate revision for verifyPublish readback (do NOT pre-install so d.refresh reads from DB).
	nextReg, err := candidateRegistry(compiledSeed, dispatchProposal{
		Action: "adopt_manual_card", Site: "site-1", Domain: "video.cc",
		Video: &dispatchVideo{Model: spec, Dry: true, Updates: []dispatchUpdate{u}},
	})
	require.NoError(t, err)

	d := &DispatchRuntime{db: db, publish: &MediaPublishService{}}
	payloadBytes, err := json.Marshal(nextReg.payload)
	require.NoError(t, err)

	expectVerify := func(readback dispatchGroup) {
		mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(sqlmock.NewRows([]string{"id", "version"}).AddRow(nextReg.id, nextReg.version))
		mock.ExpectQuery("SELECT payload,sha256,required_capability").WillReturnRows(sqlmock.NewRows([]string{"payload", "sha", "cap"}).AddRow(string(payloadBytes), ccHash(nextReg.payload), nextReg.payload.RequiredCapability))
		mock.ExpectQuery("SELECT EXISTS.*video_model_registry_pointer").WillReturnRows(sqlmock.NewRows([]string{"matches"}).AddRow(true))
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, readback))
	}

	// Valid readback of adopted broken-floor card -> MUST succeed (no false rollback).
	expectVerify(afterGroup)
	err = d.verifyPublish(ctx, "adopt_manual_card", compiledSeed, nextReg, map[int64]dispatchGroup{50: afterGroup}, &dispatchVideo{Model: spec, Updates: []dispatchUpdate{u}})
	require.NoError(t, err)

	// Tampered readback (still manual) -> MUST fail with REVISION_CONFLICT.
	// Note: nextReg is now cached from the first verifyPublish, so d.refresh skips SELECT payload.
	tampered := afterGroup
	tampered.Cards = append([]ChannelModelPricing(nil), afterGroup.Cards...)
	tampered.Cards[0].ManagedBy = "manual"
	mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(sqlmock.NewRows([]string{"id", "version"}).AddRow(nextReg.id, nextReg.version))
	mock.ExpectQuery("SELECT EXISTS.*video_model_registry_pointer").WillReturnRows(sqlmock.NewRows([]string{"matches"}).AddRow(true))
	mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, tampered))
	err = d.verifyPublish(ctx, "adopt_manual_card", compiledSeed, nextReg, map[int64]dispatchGroup{50: afterGroup}, &dispatchVideo{Model: spec, Updates: []dispatchUpdate{u}})
	require.Error(t, err)

	require.NoError(t, mock.ExpectationsWereMet())

	// 2. R2 P1-01: pre-commit evidence check for human-approved L2 NV-loss archival matches Plan
	//    (passes when Execution=="l2_approved" & Denial=="tier_shrink_nv_loss_requires_l2", while
	//    auto_unavailable still requires strict absence and fails when 480p is still sold as nv).
	ccVideoCatalog.Lock()
	ccVideoCatalog.pendingLoss = nil
	ccVideoCatalog.snapshot = &ccCatalogSnapshot{
		SyncedAt:          time.Now(),
		DefaultGroupRatio: 1,
		Models: map[string]ccCatalogEntry{
			"cc-sd2.5-480":   {ModelPrice: 0.18, SupportsReferenceVideo: false, UpstreamUnit: "second"},
			"cc-sd2.5-t-480": {ModelPrice: 4.40, SupportsReferenceVideo: false, UpstreamUnit: "request"},
			"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true, UpstreamUnit: "request"},
		},
		ActiveSKUs: map[string][]ccSKU{
			CCVideoModel: {
				{ID: "cc-sd2.5-480", LogicalModel: CCVideoModel, Resolution: "480p", Material: "nv", UpstreamUnit: "second", UpstreamCost: 0.18, Status: "active"},
				{ID: "cc-sd2.5-t-480", LogicalModel: CCVideoModel, Resolution: "480p", Material: "nv", UpstreamUnit: "request", UpstreamCost: 4.40, Status: "active"},
				{ID: "cc-sd2.5-t-720", LogicalModel: CCVideoModel, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, Status: "active"},
			},
		},
	}
	ccVideoCatalog.Unlock()

	removed := []string{"480p", "1080p", "4k"}
	// Strict auto_unavailable check -> false (480p still present as nv).
	require.False(t, tierShrinkEvidenceFor(compiledSeed, CCVideoModel, removed, false))
	// Human-approved L2 check (matching dispatch_apply.go:438) -> true.
	require.True(t, tierShrinkEvidenceFor(compiledSeed, CCVideoModel, removed, true))
	// Once 480p regains reference-video (`all`) before commit -> even L2 check fails (evidence stale!).
	ccVideoCatalog.Lock()
	ccVideoCatalog.snapshot.Models["cc-sd2.5-480"] = ccCatalogEntry{ModelPrice: 0.18, SupportsReferenceVideo: true, UpstreamUnit: "second"}
	ccVideoCatalog.Unlock()
	require.False(t, tierShrinkEvidenceFor(compiledSeed, CCVideoModel, removed, true))
}

type stubDispatchAccountRepo struct {
	AccountRepository
	accounts map[int64][]VideoStudioCatalogueAccount
}

func (r stubDispatchAccountRepo) DispatchCatalogueAccounts(_ context.Context, _ *sql.Tx, _ []int64) (map[int64][]VideoStudioCatalogueAccount, error) {
	return r.accounts, nil
}

func TestDispatchApplyFullTransactionL2NVArchiveAndAdoptManualCard(t *testing.T) {
	t.Run("l2_approved_nv_loss_archive_passes_precommit_and_verifies", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		prevReg := currentRegistry()
		t.Cleanup(func() { installRegistry(prevReg) })

		// Build a Seedance 2.5 snapshot where 480p is still sold upstream as nv-only,
		// 1080p/4k disappeared, and 720p retains an `all` channel.
		rawSnap := `{
			"success": true,
			"group_ratio": {"default": 1},
			"data": [
				{"model_name": "cc-sd2.5-480", "model_price": 0.18, "enable_groups": ["default"], "description": "5-30s，480p，0视频"},
				{"model_name": "cc-sd2.5-t-480", "model_price": 4.40, "enable_groups": ["default"], "description": "5-30s，480p，0视频"},
				{"model_name": "cc-sd2.5-t-720", "model_price": 4.20, "enable_groups": ["default"], "description": "5-30s，720p，10视频"}
			]
		}`
		setCCVideoCatalogSnapshotForTest(t, rawSnap)
		setCCVideoCatalogSnapshotForTest(t, rawSnap)

		ctx := t.Context()
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer db.Close()

		spec := compiledSeed.models[CCVideoModel]
		k, accs := ccTestCard(spec.ID)
		card := k.Group.ModelPricing[0]
		card.BillingMode = BillingModeVideo
		card.Currency = PricingCurrencyCNY
		card.ManagedBy = "manual"
		card.PricingRevision = 19
		// Set 720p to a healthy rate covering 4.20*1.3=5.46 at 5s (>=1.10/s) for both 1.0 and 0.85 factor.
		hi720 := 1.40
		for i := range card.Intervals {
			if card.Intervals[i].TierLabel == "720p" {
				card.Intervals[i].PerRequestPrice = &hi720
			}
		}
		g := dispatchGroup{
			ID: 50, Name: "vip", Managed: true, Factor: 0.85, Revision: 23, Updated: time.Now().UTC(),
			Allow: GroupModelAllowlist{Enabled: true, Models: []string{spec.ID}},
			Cards: []ChannelModelPricing{card},
		}

		now := time.Now().UTC()
		archSpec := spec
		archSpec.Resolutions = []string{"720p"}
		archSpec.ArchivedResolutions = map[string]time.Time{"480p": now, "1080p": now, "4k": now}
		var archSKUs []ccSKU
		for _, s := range compiledSeed.skus[CCVideoModel] {
			if s.Resolution != "720p" {
				s.Status = "archived"
				at := now
				s.ArchivedAt = &at
			}
			archSKUs = append(archSKUs, s)
		}
		prop := dispatchProposal{
			Proposal: "prop-nv-apply", Site: "site", Domain: "video.cc",
			Action: "upsert_model", Requested: "l2", Required: 3,
			Video: &dispatchVideo{
				Model:   archSpec,
				SKUs:    archSKUs,
				Dry:     true,
				Updates: []dispatchUpdate{{Group: 50, Action: "keep", Expected: 23, Owner: "dispatch"}},
			},
		}

		d := &DispatchRuntime{
			db: db,
			publish: &MediaPublishService{
				accountRepo: stubDispatchAccountRepo{accounts: map[int64][]VideoStudioCatalogueAccount{50: accs}},
			},
		}
		ident := dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: seedRevision, Version: 1}
		exec := func(q string) { mock.ExpectExec(q).WillReturnResult(sqlmock.NewResult(0, 1)) }

		// Step 1: real d.plan(...) -> produces L2 plan with tier_shrink_nv_loss_requires_l2.
		expectSeedRead(mock)
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, g))
		expectLifecycleValidation(mock)
		mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM dispatch_price_observations").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		var saved string
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), lifecycleArg(func(v driver.Value) bool { saved = v.(string); return true })).WillReturnResult(sqlmock.NewResult(1, 1))

		rawProp, err := json.Marshal(prop)
		require.NoError(t, err)
		resPlan, err := d.plan(ctx, ident, rawProp)
		require.NoError(t, err)
		plan := resPlan.(dispatchPlan)
		require.True(t, plan.Dry, "blockers=%v errors=%v", plan.Blockers, plan.Errors)
		require.Equal(t, "L2", plan.Risk)
		require.Contains(t, plan.Denials, "tier_shrink_nv_loss_requires_l2")

		// Step 2: real d.apply(..., Execution="l2_approved") -> MUST pass pre-commit check at dispatch_apply.go:436,
		// commit tx, pass verifyPublish, and mark publicationVerified!
		afterG := patchDispatchGroup(g, archSpec, prop.Video.Updates[0])
		afterG.Revision = 24

		mock.ExpectBegin()
		mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(1))
		exec("SELECT key FROM settings")
		mock.ExpectQuery("SELECT .*dispatch_site_instance_id").WillReturnRows(sqlmock.NewRows([]string{"site", "writes", "l1", "revision", "version"}).AddRow(ident.Site, true, true, seedRevision, 1))
		mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "response"}))
		expectSeedRead(mock)
		mock.ExpectQuery("SELECT response_json FROM dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"response"}).AddRow(saved))
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, g))
		expectLifecycleValidation(mock)
		mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM dispatch_price_observations").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		pointer := sqlmock.NewRows([]string{"id", "version"})
		revision := sqlmock.NewRows([]string{"payload", "sha", "cap"})
		var revPayload string
		mock.ExpectExec("INSERT INTO video_model_registry_revisions").WithArgs(
			lifecycleArg(func(v driver.Value) bool { pointer.AddRow(v, 2); return true }), seedRevision,
			lifecycleArg(func(v driver.Value) bool { revPayload = v.(string); return true }),
			lifecycleArg(func(v driver.Value) bool { revision.AddRow(revPayload, v, 3); return true }), 3, "dispatch").WillReturnResult(sqlmock.NewResult(1, 1))
		exec("UPDATE video_model_registry_models SET status")
		for range compiledSeed.payload.Models {
			exec("INSERT INTO video_model_registry_models.*replacement_model,delisted_at,plaza_notice_until")
		}
		exec("UPDATE video_model_registry_pointer")
		exec("INSERT INTO video_studio_price_directory")
		exec("INSERT INTO dispatch_publications")
		exec("SELECT set_config")
		exec("UPDATE groups SET model_pricing")
		exec("INSERT INTO dispatch_idempotency")
		expectLegacyLease(mock)
		mock.ExpectCommit()
		mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(pointer)
		mock.ExpectQuery("SELECT payload,sha256,required_capability").WillReturnRows(revision)
		mock.ExpectQuery("SELECT EXISTS.*video_model_registry_pointer").WillReturnRows(sqlmock.NewRows([]string{"matches"}).AddRow(true))
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, afterG))
		expectPublicationStatus(mock, publicationVerified)

		applied, err := d.apply(ctx, "apply", dispatchApply{
			Key: "apply-nv-1", Site: ident.Site, Domain: "video.cc", Proposal: prop.Proposal,
			PlanID: plan.ID, PlanHash: plan.Hash, Execution: "l2_approved",
			Approval: dispatchApproval{Channel: "feishu", Approver: "admin", At: time.Now().UTC(), Action: "approve"},
			Expected: plan.Revisions, Video: prop.Video,
		})
		require.NoError(t, err)
		res := applied.(dispatchResult)
		require.True(t, res.Verified)
		require.Equal(t, publicationVerified, res.Status)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("adopt_manual_card_broken_floor_full_apply_verifies_without_rollback", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		prevReg := currentRegistry()
		t.Cleanup(func() { installRegistry(prevReg) })

		setCCVideoCatalogSnapshotForTest(t, `{"success":true,"data":[{"model_name":"cc-sd2.5-720","model_price":0.30,"enable_groups":["default"]}]}`)
		setCCVideoCatalogSnapshotForTest(t, `{"success":true,"data":[{"model_name":"cc-sd2.5-720","model_price":0.30,"enable_groups":["default"]}]}`)

		ctx := t.Context()
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer db.Close()

		spec := compiledSeed.models[CCVideoModel]
		k, _ := ccTestCard(spec.ID)
		brokenCard := k.Group.ModelPricing[0]
		brokenCard.BillingMode = BillingModeVideo
		brokenCard.Currency = PricingCurrencyCNY
		brokenCard.ManagedBy = "manual"
		brokenCard.PricingRevision = 19
		lowPrice := 0.10
		for i := range brokenCard.Intervals {
			brokenCard.Intervals[i].PerRequestPrice = &lowPrice
		}
		g := dispatchGroup{
			ID: 50, Name: "vip", Managed: true, Factor: 0.85, Revision: 23, Updated: time.Now().UTC(),
			Allow: GroupModelAllowlist{Enabled: true, Models: []string{spec.ID}},
			Cards: []ChannelModelPricing{brokenCard},
		}

		cardRev := brokenCard.PricingRevision
		u := dispatchUpdate{Group: 50, Action: "keep", Expected: 23, Owner: "dispatch", CardRevision: &cardRev, CardHash: ccHash(&brokenCard)}
		prop := dispatchProposal{
			Proposal: "prop-adopt-apply", Site: "site", Domain: "video.cc",
			Action: "adopt_manual_card", Requested: "l2", Required: 2,
			Video: &dispatchVideo{Model: spec, Dry: true, Updates: []dispatchUpdate{u}},
		}
		// Note: accountRepo is intentionally nil to prove adopt_manual_card never needs dispatchAccounts.
		d := &DispatchRuntime{db: db, publish: &MediaPublishService{}}
		ident := dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: seedRevision, Version: 1}
		exec := func(q string) { mock.ExpectExec(q).WillReturnResult(sqlmock.NewResult(0, 1)) }

		// Step 1: real d.plan(...)
		expectSeedRead(mock)
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, g))
		expectLifecycleValidation(mock)
		mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM dispatch_price_observations").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		var saved string
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), lifecycleArg(func(v driver.Value) bool { saved = v.(string); return true })).WillReturnResult(sqlmock.NewResult(1, 1))

		rawProp, err := json.Marshal(prop)
		require.NoError(t, err)
		resPlan, err := d.plan(ctx, ident, rawProp)
		require.NoError(t, err)
		plan := resPlan.(dispatchPlan)
		require.True(t, plan.Dry, "blockers=%v errors=%v", plan.Blockers, plan.Errors)
		require.Equal(t, "L2", plan.Risk)

		// Step 2: real d.apply(...) -> commit & verifyPublish pass despite broken legacy prices!
		afterG := patchDispatchGroup(g, spec, u)
		afterG.Revision = 24
		afterG.Cards[0].PricingRevision = 24

		mock.ExpectBegin()
		mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(1))
		exec("SELECT key FROM settings")
		mock.ExpectQuery("SELECT .*dispatch_site_instance_id").WillReturnRows(sqlmock.NewRows([]string{"site", "writes", "l1", "revision", "version"}).AddRow(ident.Site, true, true, seedRevision, 1))
		mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "response"}))
		expectSeedRead(mock)
		mock.ExpectQuery("SELECT response_json FROM dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"response"}).AddRow(saved))
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, g))
		expectLifecycleValidation(mock)
		mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM dispatch_price_observations").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		pointer := sqlmock.NewRows([]string{"id", "version"})
		revision := sqlmock.NewRows([]string{"payload", "sha", "cap"})
		var revPayload string
		mock.ExpectExec("INSERT INTO video_model_registry_revisions").WithArgs(
			lifecycleArg(func(v driver.Value) bool { pointer.AddRow(v, 2); return true }), seedRevision,
			lifecycleArg(func(v driver.Value) bool { revPayload = v.(string); return true }),
			lifecycleArg(func(v driver.Value) bool { revision.AddRow(revPayload, v, 2); return true }), 2, "dispatch").WillReturnResult(sqlmock.NewResult(1, 1))
		exec("UPDATE video_model_registry_models SET status")
		for range compiledSeed.payload.Models {
			exec("INSERT INTO video_model_registry_models.*replacement_model,delisted_at,plaza_notice_until")
		}
		exec("UPDATE video_model_registry_pointer")
		exec("INSERT INTO video_studio_price_directory")
		exec("INSERT INTO dispatch_publications")
		exec("SELECT set_config")
		exec("UPDATE groups SET model_pricing")
		exec("INSERT INTO dispatch_idempotency")
		expectLegacyLease(mock)
		mock.ExpectCommit()
		mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(pointer)
		mock.ExpectQuery("SELECT payload,sha256,required_capability").WillReturnRows(revision)
		mock.ExpectQuery("SELECT EXISTS.*video_model_registry_pointer").WillReturnRows(sqlmock.NewRows([]string{"matches"}).AddRow(true))
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(dispatchGroupMockRows(t, afterG))
		expectPublicationStatus(mock, publicationVerified)

		applied, err := d.apply(ctx, "apply", dispatchApply{
			Key: "apply-adopt-1", Site: ident.Site, Domain: "video.cc", Proposal: prop.Proposal,
			PlanID: plan.ID, PlanHash: plan.Hash, Execution: "l2_approved",
			Approval: dispatchApproval{Channel: "feishu", Approver: "admin", At: time.Now().UTC(), Action: "approve"},
			Expected: plan.Revisions, Video: prop.Video,
		})
		require.NoError(t, err)
		res := applied.(dispatchResult)
		require.True(t, res.Verified)
		require.Equal(t, publicationVerified, res.Status)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestDispatchPlanNewModelNoDailyLimit(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	setCCVideoCatalogSnapshotForTest(t, `{"success":true,"data":[{"model_name":"cc-sd2.5-720","model_price":0.22,"enable_groups":["default"]},{"model_name":"cc-sd2.9-720","model_price":0.20,"enable_groups":["default"]}]}`)
	ctx := t.Context()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	spec := compiledSeed.models[CCVideoModel]
	spec.ID = "seedance-2.9"
	spec.Label = "Seedance 2.9"
	spec.Status = "canary"
	spec.Resolutions = []string{"720p"}
	sku := compiledSeed.skus[CCVideoModel][0]
	sku.ID = "cc-sd2.9-720"
	sku.LogicalModel = spec.ID
	sku.Resolution = "720p"
	sku.UpstreamCost = 0.20

	acct := ccTestAccount()
	acct.GroupIDs = []int64{50}
	svc := &MediaPublishService{
		accountRepo: stubDispatchAccountRepo{
			accounts: map[int64][]VideoStudioCatalogueAccount{
				50: {{Account: *acct, HasAPIKey: true}},
			},
		},
	}
	ident := dispatchIdentity{Site: "site-1", Writes: true, L1: true, Revision: seedRevision, Version: 1}
	g := dispatchGroup{
		ID:       50,
		Managed:  true,
		Canary:   true,
		Factor:   1,
		Revision: 10,
		Updated:  time.Now().UTC(),
		Allow:    GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}},
	}
	prop := dispatchProposal{
		Proposal: "prop-new-model-unlimited", Site: ident.Site, Domain: "video.cc",
		Action: "upsert_model", Requested: "l2", Required: 1,
		Video: &dispatchVideo{
			Model: spec,
			SKUs:  []ccSKU{sku},
			Dry:   true,
			Updates: []dispatchUpdate{{
				Group:    50,
				Action:   "add",
				Expected: 10,
				Owner:    "dispatch",
				Tiers:    map[string]float64{"720p": 0.36},
			}},
		},
	}

	// Only process capability gate, L1 circuit check, price stability, and probe checks should run;
	// no daily new-model count query against video_model_registry_revisions is allowed.
	expectLifecycleValidation(mock)
	mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM dispatch_price_observations").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM dispatch_probe_ledger").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))

	plan, _, err := svc.dispatchPlan(ctx, db, ident, compiledSeed, prop, map[int64]dispatchGroup{50: g})
	require.NoError(t, err)
	require.True(t, plan.Dry, "blockers=%v errors=%v", plan.Blockers, plan.Errors)
	require.NotContains(t, plan.Blockers, "new_model_daily_limit")
	require.Contains(t, plan.Denials, "new_logical_model_requires_l2")
	require.Equal(t, "L2", plan.Risk)
	require.False(t, plan.Eligible)
	require.NoError(t, mock.ExpectationsWereMet())
}
