package kernel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

type remediatingSource struct {
	base           plugin.Source
	remediateCalls int
	fixedProposal  plugin.Proposal
}

func (r *remediatingSource) Domain() string { return r.base.Domain() }
func (r *remediatingSource) Fetch(ctx context.Context, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	return r.base.Fetch(ctx, c)
}
func (r *remediatingSource) Normalize(s plugin.UpstreamSnapshot) ([]plugin.Observation, error) {
	return r.base.Normalize(s)
}
func (r *remediatingSource) Propose(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	return r.base.Propose(ctx, obs, c)
}
func (r *remediatingSource) Classify(p plugin.Proposal) plugin.RiskLevel { return r.base.Classify(p) }
func (r *remediatingSource) PlanRequest(p plugin.Proposal, site string) (string, []byte, error) {
	return r.base.PlanRequest(p, site)
}
func (r *remediatingSource) Verify(p plugin.Proposal, c plugin.MainCatalog, revs map[string]int64) bool {
	return r.base.Verify(p, c, revs)
}
func (r *remediatingSource) CheckPlan(p plugin.Proposal, f json.Number) error {
	return r.base.CheckPlan(p, f)
}
func (r *remediatingSource) Remediate(_ context.Context, obs []plugin.Observation, _ plugin.MainCatalog, _ plugin.Proposal, _ string) (plugin.Proposal, bool, error) {
	r.remediateCalls++
	out := r.fixedProposal
	out.Observations = obs
	return out, true, nil
}

func TestKernelPostPlanRemediationAndQuarantineRecovery(t *testing.T) {
	site := newSite(t, "")
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	ctx := t.Context()

	// Make first Plan fail with account_route_unavailable (simulating kling-4.5 4-9s short-clip route refusal),
	// and second Plan (after Remediator rebuilds the proposal) succeed cleanly.
	planCalls := 0
	origMode := site.mode
	site.mode = "account_route_unavailable"
	fixed := plugin.Proposal{
		Domain:  "video.cc",
		Action:  "upsert_model",
		Kind:    "策略自愈",
		Risk:    plugin.L2,
		Mode:    "l2",
		Summary: "AI 修复方案：将最短时长收窄为 10-45 秒",
		Diff:    "最短秒数：4 → 10",
		Video:   plugin.JSON(map[string]any{"model_spec": map[string]any{"id": "seedance-2.7", "resolutions": []string{"720p"}, "supports_frames": true, "frame_ref_exclusive": true, "supports_media": true, "supports_combined_frames_and_references": false}, "dry_run_probe": true, "group_updates": []map[string]any{{"group_id": 50, "expected_pricing_revision": 1}}}),
	}
	baseSrc := k.Sources["video.cc"]
	remSrc := &remediatingSource{base: baseSrc, fixedProposal: fixed}
	// Wrap CheckPlan / PlanRequest so once Remediate runs we lift the simulated site refusal.
	k.Sources["video.cc"] = &hookRemediator{
		remediatingSource: remSrc,
		onRemediate: func() {
			planCalls++
			site.mu.Lock()
			site.mode = origMode
			site.mu.Unlock()
		},
	}

	c, err := k.Main.GetCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	obs := []plugin.Observation{{Model: "seedance-2.7", SKU: "cc-sd2.7-720", Tier: "seedance-2.7:720p", Costs: []json.Number{"0.2"}, Risk: plugin.L2}}
	initial := plugin.Proposal{
		Domain:       "video.cc",
		Action:       "upsert_model",
		Kind:         "成本更新",
		Risk:         plugin.L2,
		Mode:         "l2",
		Observations: obs,
		Video:        fixed.Video,
	}
	if err := k.Publish(ctx, initial, c); err != nil {
		t.Fatalf("Publish with post-plan remediation failed: %v", err)
	}
	if remSrc.remediateCalls != 1 || planCalls != 1 {
		t.Fatalf("expected 1 remediation call, got %d/%d", remSrc.remediateCalls, planCalls)
	}
	var pendingCount, staleCount int
	if err := k.DB.QueryRow(`SELECT count(*) FROM proposals WHERE status='pending_approval'`).Scan(&pendingCount); err != nil || pendingCount != 1 {
		t.Fatalf("expected 1 pending_approval card after remediation, got %d (err=%v)", pendingCount, err)
	}
	if err := k.DB.QueryRow(`SELECT count(*) FROM proposals WHERE status='stale'`).Scan(&staleCount); err != nil || staleCount != 1 {
		t.Fatalf("expected 1 stale original draft, got %d (err=%v)", staleCount, err)
	}

	// Verify quarantined_financial stays frozen for identical fingerprint,
	// and automatically re-queues when fingerprint changes (e.g. policy upgrade or upstream change).
	db, err := store.Open(filepath.Join(t.TempDir(), "q.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	obs1 := []plugin.Observation{{Model: "kling-4.5", SKU: "cc-kling-4.5-480", Tier: "kling-4.5:480p", Policy: "old-policy", Costs: []json.Number{"0.12"}}}
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs1, now) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE change_intents SET state='quarantined_financial',reason='old' WHERE model='kling-4.5'`); err != nil {
		t.Fatal(err)
	}
	// Same fingerprint -> remains quarantined_financial.
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs1, now.Add(time.Minute)) }); err != nil {
		t.Fatal(err)
	}
	var st string
	if err := db.QueryRow(`SELECT state FROM change_intents WHERE model='kling-4.5'`).Scan(&st); err != nil || st != "quarantined_financial" {
		t.Fatalf("unchanged fingerprint must stay quarantined_financial, got %q (%v)", st, err)
	}
	// Policy fingerprint upgraded -> re-queues automatically for AI remediation.
	obs2 := []plugin.Observation{{Model: "kling-4.5", SKU: "cc-kling-4.5-480", Tier: "kling-4.5:480p", Policy: "remediator-v1", Costs: []json.Number{"0.12"}}}
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs2, now.Add(2*time.Minute)) }); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT state FROM change_intents WHERE model='kling-4.5'`).Scan(&st); err != nil || st != "queued" {
		t.Fatalf("upgraded policy fingerprint should re-queue quarantined_financial, got %q (%v)", st, err)
	}
}

func TestKernelDeferredIntentPersistsAndDoesNotLoop(t *testing.T) {
	// 1. Store-level deferred persistence: same fingerprint stays deferred until due; changed fingerprint re-queues immediately.
	db, err := store.Open(filepath.Join(t.TempDir(), "defer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	obs1 := []plugin.Observation{{Model: "seedance-2.6-flash", SKU: "cc-sd2.6-flash-480", Tier: "seedance-2.6-flash:480p", Costs: []json.Number{"0.1"}, Risk: plugin.L2}}
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs1, now) }); err != nil {
		t.Fatal(err)
	}
	intent, err := db.Next(t.Context(), "video.cc")
	if err != nil {
		t.Fatalf("expected queued intent: %v", err)
	}
	if err := db.Defer(intent.ID, "保留现有 4s 能力，暂缓 5-30s 新增", 24*time.Hour); err != nil {
		t.Fatalf("Defer failed: %v", err)
	}
	// Next poll with identical fingerprint must NOT re-queue.
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs1, now.Add(10*time.Minute)) }); err != nil {
		t.Fatal(err)
	}
	var st, reason string
	if err := db.QueryRow(`SELECT state, COALESCE(reason,'') FROM change_intents WHERE id=?`, intent.ID).Scan(&st, &reason); err != nil || st != "deferred" || reason == "" {
		t.Fatalf("identical fingerprint must remain deferred, got state=%q reason=%q err=%v", st, reason, err)
	}
	if _, err := db.Next(t.Context(), "video.cc"); err == nil {
		t.Fatal("deferred intent must not be returned by Next before due")
	}
	// Changed fingerprint (e.g. upstream price or duration changed) re-queues immediately.
	obs2 := []plugin.Observation{{Model: "seedance-2.6-flash", SKU: "cc-sd2.6-flash-480", Tier: "seedance-2.6-flash:480p", Costs: []json.Number{"0.09"}, Risk: plugin.L2}}
	if err := db.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs2, now.Add(20*time.Minute)) }); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT state FROM change_intents WHERE id=?`, intent.ID).Scan(&st); err != nil || st != "queued" {
		t.Fatalf("changed fingerprint must re-queue deferred intent, got %q (%v)", st, err)
	}

	// 2. Post-Plan Remediate returning Deferred=true persists deferred on the intent and stops without alerting/quarantining.
	site := newSite(t, "")
	k := site.kernel(filepath.Join(t.TempDir(), "kdefer.db"))
	ctx := t.Context()
	site.mode = "account_route_unavailable"
	baseSrc := k.Sources["video.cc"]
	remSrc := &remediatingSource{
		base: baseSrc,
		fixedProposal: plugin.Proposal{
			Domain:     "video.cc",
			Deferred:   true,
			Remediated: true,
			Reason:     "post-plan AI 决定暂缓窄区间新增通道",
		},
	}
	k.Sources["video.cc"] = remSrc
	if err := k.DB.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs1, now) }); err != nil {
		t.Fatal(err)
	}
	in, err := k.DB.Next(ctx, "video.cc")
	if err != nil {
		t.Fatal(err)
	}
	c, err := k.Main.GetCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	initial := plugin.Proposal{
		Domain:       "video.cc",
		Action:       "upsert_model",
		Kind:         "扩档",
		Risk:         plugin.L2,
		Mode:         "l2",
		IntentID:     in.ID,
		Observations: obs1,
		Video:        plugin.JSON(map[string]any{"model_spec": map[string]any{"id": "seedance-2.6-flash", "resolutions": []string{"480p", "720p"}, "supports_frames": true, "frame_ref_exclusive": true, "supports_media": true, "supports_combined_frames_and_references": false}, "dry_run_probe": true, "group_updates": []map[string]any{{"group_id": 50, "expected_pricing_revision": 1}}}),
	}
	err = k.Publish(ctx, initial, c)
	var stop stopped
	if err == nil || !errors.As(err, &stop) {
		t.Fatalf("expected stopped error after post-plan defer, got %v", err)
	}
	if err := k.DB.QueryRow(`SELECT state, COALESCE(reason,'') FROM change_intents WHERE id=?`, in.ID).Scan(&st, &reason); err != nil || st != "deferred" || !strings.Contains(reason, "暂缓") {
		t.Fatalf("expected intent state=deferred after post-plan defer, got state=%q reason=%q err=%v", st, reason, err)
	}

	// A changed quote can also lead to indefinite quarantine after a Plan failure.
	obs2[0].PriceSpike = true
	obs2[0].Previous = []json.Number{"0.05"}
	if err := k.DB.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obs2, now) }); err != nil {
		t.Fatal(err)
	}
	remSrc.fixedProposal.HoldUntilChange = true
	remSrc.fixedProposal.QuarantinedSKUs = []string{obs2[0].SKU}
	remSrc.fixedProposal.Reason = "主力模型更有性价比"
	initial.Observations = obs2
	if err := k.Publish(ctx, initial, c); !errors.As(err, &stop) {
		t.Fatalf("expected stopped after post-plan hold, got %v", err)
	}
	var due int64
	if err := k.DB.QueryRow(`SELECT state,due FROM change_intents WHERE id=?`, in.ID).Scan(&st, &due); err != nil || st != "deferred" || due != 0 {
		t.Fatalf("post-plan hold: state=%q due=%d err=%v", st, due, err)
	}
	if raw, err := k.DB.Meta("spike-decision:video.cc:" + in.Model + "|" + obs2[0].SKU); err != nil || !strings.Contains(raw, obs2[0].EconomicFingerprint()) || len(site.alerts) != 1 {
		t.Fatalf("post-plan quarantine: decision=%s alerts=%v err=%v", raw, site.alerts, err)
	}

	// 3. R2 P2-01: post-Plan Remediate declining with diagnostic Reason preserves the AI diagnostic on blocked_policy!
	obsDiag := []plugin.Observation{{Model: "seedance-2.7", SKU: "cc-sd2.7-720", Tier: "seedance-2.7:720p", Costs: []json.Number{"0.2"}, Risk: plugin.L2}}
	if err := k.DB.Transaction(func(tx *sql.Tx) error { return store.SyncIntents(tx, "video.cc", obsDiag, now.Add(time.Minute)) }); err != nil {
		t.Fatal(err)
	}
	inDiag, err := k.DB.Next(ctx, "video.cc")
	if err != nil {
		t.Fatal(err)
	}
	k.Sources["video.cc"] = &decliningRemediator{base: baseSrc, diag: "AI 诊断（gpt-6.3-astra/medium）：分组 #50 人工价卡已锁定，须人工解锁"}
	initDiag := plugin.Proposal{
		Domain:       "video.cc",
		Action:       "upsert_model",
		Kind:         "成本更新",
		Risk:         plugin.L2,
		Mode:         "l2",
		IntentID:     inDiag.ID,
		Observations: obsDiag,
		Video:        plugin.JSON(map[string]any{"model_spec": map[string]any{"id": "seedance-2.7", "resolutions": []string{"720p"}, "supports_frames": true, "frame_ref_exclusive": true, "supports_media": true, "supports_combined_frames_and_references": false}, "dry_run_probe": true, "group_updates": []map[string]any{{"group_id": 50, "expected_pricing_revision": 1}}}),
	}
	err = k.Publish(ctx, initDiag, c)
	if err == nil || !errors.As(err, &stop) {
		t.Fatalf("expected stopped after declined remediation, got %v", err)
	}
	if err := k.DB.QueryRow(`SELECT state, COALESCE(reason,'') FROM change_intents WHERE id=?`, inDiag.ID).Scan(&st, &reason); err != nil || st != "blocked_policy" || !strings.Contains(reason, "人工价卡已锁定") {
		t.Fatalf("R2 P2-01: expected post-plan AI diagnostic persisted on blocked_policy intent, got state=%q reason=%q err=%v", st, reason, err)
	}
}

type decliningRemediator struct {
	base plugin.Source
	diag string
}

func (d *decliningRemediator) Domain() string { return d.base.Domain() }
func (d *decliningRemediator) Fetch(ctx context.Context, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	return d.base.Fetch(ctx, c)
}
func (d *decliningRemediator) Normalize(s plugin.UpstreamSnapshot) ([]plugin.Observation, error) {
	return d.base.Normalize(s)
}
func (d *decliningRemediator) Propose(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	return d.base.Propose(ctx, obs, c)
}
func (d *decliningRemediator) Classify(p plugin.Proposal) plugin.RiskLevel { return d.base.Classify(p) }
func (d *decliningRemediator) PlanRequest(p plugin.Proposal, site string) (string, []byte, error) {
	return d.base.PlanRequest(p, site)
}
func (d *decliningRemediator) Verify(p plugin.Proposal, c plugin.MainCatalog, revs map[string]int64) bool {
	return d.base.Verify(p, c, revs)
}
func (d *decliningRemediator) CheckPlan(p plugin.Proposal, f json.Number) error {
	return d.base.CheckPlan(p, f)
}
func (d *decliningRemediator) Remediate(context.Context, []plugin.Observation, plugin.MainCatalog, plugin.Proposal, string) (plugin.Proposal, bool, error) {
	return plugin.Proposal{Reason: d.diag}, false, nil
}

func TestKernelRawL3BarrierSurvivesStabilityFiltering(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "l3gate.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	k := &Kernel{DB: db}
	baseTime := time.Now().Add(-2 * time.Hour)

	// Poll 1..5: SKU A (cc-sd2.5-720) stabilizes a structural change over >1 hour; SKU B (cc-sd2.5-480) is healthy.
	for i := 0; i < 5; i++ {
		at := baseTime.Add(time.Duration(i*15) * time.Minute)
		obs := []plugin.Observation{
			{Model: "seedance-2.5", SKU: "cc-sd2.5-720", Tier: "seedance-2.5:720p", Structural: true, Costs: []json.Number{"0.24"}, Previous: []json.Number{"0.22"}, Risk: plugin.L2, Capability: "capA", Policy: "pol1"},
			{Model: "seedance-2.5", SKU: "cc-sd2.5-480", Tier: "seedance-2.5:480p", Costs: []json.Number{"0.18"}, Previous: []json.Number{"0.18"}, Risk: plugin.L1, Capability: "capB-ok", Policy: "pol1"},
		}
		if _, _, err := Observe(db, "video.cc", plugin.UpstreamSnapshot{Raw: []byte(`{}`)}, obs, at); err != nil {
			t.Fatalf("Observe poll %d: %v", i, err)
		}
	}

	// Poll 6 (>1h later): SKU A reaches 6 stable samples and enters `ready`,
	// while sibling SKU B JUST developed a brand-new raw L3 unit conflict (only 1 sample -> filtered OUT of `ready`!).
	finalAt := baseTime.Add(75 * time.Minute)
	finalObs := []plugin.Observation{
		{Model: "seedance-2.5", SKU: "cc-sd2.5-720", Tier: "seedance-2.5:720p", Structural: true, Costs: []json.Number{"0.24"}, Previous: []json.Number{"0.22"}, Risk: plugin.L2, Capability: "capA", Policy: "pol1"},
		{Model: "seedance-2.5", SKU: "cc-sd2.5-480", Tier: "seedance-2.5:480p", Costs: []json.Number{"0.18"}, Previous: []json.Number{"0.18"}, Risk: plugin.L3, Issue: "480p 档位单位冲突", Capability: "capB-l3", Policy: "pol1"},
	}
	if _, _, err := Observe(db, "video.cc", plugin.UpstreamSnapshot{Raw: []byte(`{}`)}, finalObs, finalAt); err != nil {
		t.Fatalf("Observe final poll: %v", err)
	}
	_ = k

	intent, err := db.Next(t.Context(), "video.cc")
	if err != nil {
		t.Fatalf("expected queued intent for ready SKU A: %v", err)
	}
	if len(intent.Obs) != 1 || intent.Obs[0].SKU != "cc-sd2.5-720" {
		t.Fatalf("expected only stabilized SKU A in ready intent (SKU B filtered), got %+v", intent.Obs)
	}
	if !intent.Obs[0].ModelHasRawL3 || !strings.Contains(intent.Obs[0].ModelRawL3Issue, "480p 档位单位冲突") {
		t.Fatalf("R3 P1-02: expected ModelHasRawL3 barrier propagated through gates.Observe onto ready SKU A, got %+v", intent.Obs[0])
	}
}

type hookRemediator struct {
	*remediatingSource
	onRemediate func()
}

func (h *hookRemediator) Remediate(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog, prev plugin.Proposal, failure string) (plugin.Proposal, bool, error) {
	h.onRemediate()
	return h.remediatingSource.Remediate(ctx, obs, c, prev, failure)
}
func (h *hookRemediator) CheckPlan(plugin.Proposal, json.Number) error { return nil }
