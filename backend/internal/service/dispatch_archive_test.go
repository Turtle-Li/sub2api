package service

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDispatchRestoreTierRefreshBounds(t *testing.T) {
	at := time.Now().UTC()
	old := ccModelSpec{MinSeconds: 4, MaxSeconds: 30, Resolutions: []string{"720p"}, ArchivedResolutions: map[string]time.Time{"1080p": at, "4k": at}}
	next := ccModelSpec{MinSeconds: 5, MaxSeconds: 30, Resolutions: []string{"720p", "1080p"}, ArchivedResolutions: map[string]time.Time{"4k": at}}
	archived := ccSKU{ID: "cc-sd2.6-1080", Resolution: "1080p", MinSeconds: 4, MaxSeconds: 30, Material: "nv", Status: "archived", ArchivedAt: &at}
	kept := archived
	kept.ID, kept.Resolution, kept.MinSeconds = "cc-sd2.6-4k", "4k", 5
	before := []ccSKU{archived, kept}
	restored := archived
	restored.MinSeconds, restored.Material, restored.Status, restored.ArchivedAt = 5, "all", "active", nil
	validate := func(x, y ccSKU) error {
		return validateTierLifecycle(old, before, &next, []ccSKU{x, y}, "upsert_model", at)
	}
	require.NoError(t, validate(restored, kept))
	for _, change := range []func(*ccSKU){
		func(s *ccSKU) { s.MinSeconds = 3 },
		func(s *ccSKU) { s.MaxSeconds = 31 },
		func(s *ccSKU) { s.MaxSeconds = 3 },
		func(s *ccSKU) { s.Material = "other" },
		func(s *ccSKU) { s.UpstreamUnit = "request" },
	} {
		bad := restored
		change(&bad)
		require.Error(t, validate(bad, kept))
	}
	kept.Material = "all"
	require.Error(t, validate(restored, kept))
	// An unchanged archived bound can still be illegal under the new model.
	reg, _, req := returningTierFixture(t, "active")
	req.Video.SKUs[1].MinSeconds = 4
	_, err := candidateRegistry(reg, req)
	require.Error(t, err)
}

func TestDispatchTierArchiveRoundTrip(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	id := CCVideoKling45RefModel
	old, g, req := tierPolicyFixture(t, id)
	backdated := time.Now().UTC().Add(-10 * minimumArchiveAge)
	req.Video.Model.ArchivedResolutions["1080p"] = backdated
	for i, x := range req.Video.SKUs {
		if x.Status == "archived" {
			req.Video.SKUs[i].ArchivedAt = &backdated
		}
	}
	now := time.Now().UTC()
	r, err := candidateRegistry(old, req)
	require.NoError(t, err)
	m := r.models[id]
	at := m.ArchivedResolutions["1080p"]
	require.False(t, at.Before(now))
	require.Equal(t, 3, r.payload.RequiredCapability)
	require.False(t, gateFor([]dispatchProcess{{Capability: 2}}, requiredRegistryCapability(r.payload)).OK)
	require.True(t, gateFor([]dispatchProcess{{Capability: 3}}, requiredRegistryCapability(r.payload)).OK)
	require.Len(t, r.skus[id], len(old.skus[id]))
	require.True(t, isAutoUnavailableAction(old, r, req, map[int64]dispatchGroup{g.ID: g}))
	require.Equal(t, []string{"480p"}, r.studioModel(id).Resolutions)
	require.Equal(t, []string{"480p:base", "480p:step"}, m.priceTiers())
	for _, x := range r.skus[id] {
		if x.Resolution == "1080p" {
			require.Equal(t, "archived", x.Status)
			require.Equal(t, &at, x.ArchivedAt)
			require.False(t, r.allowsSKU(ccTestAccount(), id, x.ID))
		}
	}
	for _, x := range r.available(id, true) {
		require.NotEqual(t, "1080p", x.Resolution)
	}
	group := &Group{ModelPricing: g.Cards}
	prices := r.priceTable(group, id, 1, nil, r.skus[id]).userPrices
	require.Equal(t, map[string]float64{"480p:base": 4.4, "480p:step": .18}, prices)
	require.Equal(t, g.Cards, patchDispatchGroup(g, m, req.Video.Updates[0]).Cards)
	before := dispatchTiers(g.card(id), m)
	require.False(t, validArchivePrices("update_price", m, m, before, prices))
	require.True(t, validArchivePrices("cleanup_tiers", m, old.models[id], before, prices))
	require.False(t, validArchivePrices("cleanup_tiers", m, old.models[id], before, map[string]float64{"480p:base": 5, "480p:step": .18}))
	// Authority and time change without changing the stable capability digest.
	p := r.payload
	p.Models = slices.Clone(p.Models)
	p.SKUs = slices.Clone(p.SKUs)
	p.Models[0].ArchivedResolutions = map[string]time.Time{"1080p": backdated}
	for i, x := range p.SKUs {
		if x.Status == "archived" {
			p.SKUs[i].ArchivedAt = &backdated
		}
	}
	aged, err := compileRegistry("aged", 3, p)
	require.NoError(t, err)
	require.Equal(t, m.SpecSHA256, aged.models[id].SpecSHA256)
	require.NotEqual(t, ccHash(r.payload), ccHash(aged.payload))
	p.Models[0].Resolutions = old.models[id].Resolutions
	_, err = compileRegistry("overlap", 4, p)
	require.Error(t, err)
	// A bare shrink, a forged timestamp, or a hidden delete via repricing all fail.
	req.Video.Model.ArchivedResolutions = nil
	req.Video.SKUs = slices.DeleteFunc(slices.Clone(req.Video.SKUs), func(x ccSKU) bool { return x.Status == "archived" })
	_, err = candidateRegistry(old, req)
	require.Error(t, err)
	req.Video.Model = aged.models[id]
	req.Video.SKUs = aged.skus[id]
	_, err = candidateRegistry(r, req)
	require.Error(t, err)
	req.Video.Model = m
	req.Video.SKUs = slices.DeleteFunc(slices.Clone(r.skus[id]), func(x ccSKU) bool { return x.Status == "archived" })
	req.Action = "update_price"
	_, err = candidateRegistry(r, req)
	require.Error(t, err)
	req.Video.Model.ArchivedResolutions = nil
	req.Action = "cleanup_tiers"
	req.Video.Updates[0].Tiers = prices
	_, err = candidateRegistry(r, req)
	require.Error(t, err)
	cleaned, err := candidateRegistry(aged, req)
	require.NoError(t, err)
	require.Len(t, cleaned.skus[id], 1)
	require.Empty(t, cleaned.models[id].ArchivedResolutions)
	require.False(t, isAutoUnavailableAction(aged, cleaned, req, nil))
	require.False(t, cleanupEvidence(aged, cleaned.models[id], req.Action), "returned upstream channel must veto deletion")
	ccVideoCatalog.Lock()
	ccVideoCatalog.snapshot = &ccCatalogSnapshot{SyncedAt: time.Now(), Models: map[string]ccCatalogEntry{"other": {}}}
	ccVideoCatalog.Unlock()
	require.True(t, cleanupEvidence(aged, cleaned.models[id], req.Action))
	req.Action = "upsert_model"
	req.Video.Model = old.models[id]
	req.Video.SKUs = slices.Clone(old.skus[id])
	req.Video.Updates[0].Tiers = nil
	restored, err := candidateRegistry(r, req)
	require.NoError(t, err)
	require.Equal(t, old.models[id].SpecSHA256, restored.models[id].SpecSHA256)
	require.Equal(t, old.skus[id], restored.skus[id])
	require.Equal(t, before, dispatchTiers(patchDispatchGroup(g, restored.models[id], req.Video.Updates[0]).card(id), restored.models[id]))
	require.False(t, isAutoUnavailableAction(r, restored, req, nil))
	prior := activeRegistry.Swap(r)
	defer activeRegistry.Store(prior)
	after := *group
	var changes []MediaPublishEntityDiff
	require.NoError(t, applyMinimalPricingPatch(MediaPlazaKindVideo, id, group, &after, &MediaPublishPricingInput{Tiers: prices}, &MediaPublishGroupPatch{}, &changes))
	require.True(t, maps.Equal(before, dispatchTiers(matchGroupModelPricing(&after, id), m)))
}

func TestDispatchCleanupApproval(t *testing.T) {
	for _, action := range []string{"cleanup_tiers", "archive_model"} {
		p := dispatchPlan{Gate: dispatchGate{OK: true}, Expires: time.Now().Add(time.Hour), Dry: true}
		saved := savedDispatchPlan{Proposal: dispatchProposal{Action: action, Requested: "l2"}, Plan: p}
		b := dispatchApply{Execution: "auto_unavailable", Approval: dispatchApproval{Approver: "system", Action: "event", At: time.Now(), Channel: "auto_unavailable"}}
		require.EqualError(t, checkApply(b, dispatchIdentity{}, saved, p), "APPROVAL_REQUIRED")
		b.Execution = "l2_approved"
		require.EqualError(t, checkApply(b, dispatchIdentity{}, saved, p), "APPROVAL_REQUIRED")
		b.Approval.Channel = "feishu"
		b.Approval.Approver = "human"
		require.NoError(t, checkApply(b, dispatchIdentity{}, saved, p))
		p.Blockers = []string{"ARCHIVE_EVIDENCE_STALE"}
		require.EqualError(t, checkApply(b, dispatchIdentity{}, saved, p), "ARCHIVE_EVIDENCE_STALE")
	}
}

func permanentModelArchive(t *testing.T) *registrySnapshot {
	t.Helper()
	id := CCVideoModel
	m := compiledSeed.models[id]
	m.Status = "delisted"
	at := time.Now().UTC()
	m.DelistedAt = &at
	p := VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 2, Models: []ccModelSpec{m}, SKUs: compiledSeed.skus[id]}
	req := dispatchProposal{Action: "archive_model", Requested: "l2", Required: 3, Video: &dispatchVideo{Model: m, Dry: true}}
	old, err := compileRegistry("recent", 1, p)
	require.NoError(t, err)
	_, err = candidateRegistry(old, req)
	require.Error(t, err)
	at = at.Add(-minimumArchiveAge)
	old, err = compileRegistry("retired", 2, p)
	require.NoError(t, err)
	r, err := candidateRegistry(old, req)
	require.NoError(t, err)
	require.Equal(t, "archived", r.models[id].Status)
	require.Equal(t, old.skus[id], r.skus[id])
	require.NotContains(t, r.catalogue, id)
	require.False(t, isAutoUnavailableAction(old, r, req, nil))
	return r
}
func TestDispatchPermanentArchive(t *testing.T) {
	r := permanentModelArchive(t)
	prior := activeRegistry.Swap(r)
	defer activeRegistry.Store(prior)
	require.True(t, IsCCVideoServable(CCVideoModel))
	require.False(t, IsCCVideoModel(CCVideoModel))
	require.Empty(t, r.available(CCVideoModel, true))
}
