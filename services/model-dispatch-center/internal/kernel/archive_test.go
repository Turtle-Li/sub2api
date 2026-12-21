package kernel

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

func archiveSite(t *testing.T, count int, age time.Duration) (*siteFixture, string) {
	t.Helper()
	return archiveSiteAt(t, count, time.Now().UTC().Add(-age))
}

func archiveSiteAt(t *testing.T, count int, at time.Time) (*siteFixture, string) {
	t.Helper()
	site := newSite(t, "")
	m := site.reg.Models[0]
	site.reg.Models = nil
	var rows []any
	for i := 1; i <= count; i++ {
		m.ID = fmt.Sprintf("seedance-2.%d", i)
		m.Label = "Model " + m.ID
		m.Best = "测试"
		m.Tags = []string{"原标签"}
		m.ArchivedResolutions = map[string]time.Time{"1080p": at}
		site.reg.Models = append(site.reg.Models, m)
		low := videocc.SKU{ID: fmt.Sprintf("cc-sd2.%d-720", i), Model: m.ID, Unit: "second", Cost: "0.2", Granularity: "per_second", Status: "active", Material: "all", Res: "720p", Min: m.Min, Max: m.Max}
		high := low
		high.ID = fmt.Sprintf("cc-sd2.%d-1080", i)
		high.Res = "1080p"
		high.Status = "archived"
		high.ArchivedAt = &at
		site.reg.SKUs = append(site.reg.SKUs, low, high)
		site.group.Allow = append(site.group.Allow, m.ID)
		site.group.Cards = append(site.group.Cards, videocc.Card{Model: m.ID, Revision: 1, CardRevision: 1, Owner: "manual", Currency: "CNY", Mode: m.Mode, Tiers: map[string]videocc.N{"720p": "0.36", "1080p": "0.54"}})
		rows = append(rows, map[string]any{"model_name": low.ID, "model_price": .2, "enable_groups": []string{"default"}})
	}
	return site, string(plugin.JSON(map[string]any{"success": true, "data": rows}))
}

func observeArchive(t *testing.T, k *Kernel, feed string, now time.Time) []plugin.Observation {
	t.Helper()
	ctx := t.Context()
	src := k.Sources["video.cc"]
	c, e := k.Main.GetCatalog(ctx, "")
	if e != nil {
		t.Fatal(e)
	}
	s := plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(feed)}
	// Advance only Normalize's clock to the poll time. Keep HTTP and SQLite
	// outside the bubble, and the registry and its archive epochs unchanged.
	var oo []plugin.Observation
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(now.UTC()))
		oo, e = src.Normalize(s)
	})
	if e != nil {
		t.Fatal(e)
	}
	ready, alerts, e := Observe(k.DB, src.Domain(), s, oo, now)
	if e != nil || len(alerts) != 0 {
		t.Fatal(e, alerts)
	}
	return ready
}

const returnedFeed = `{"success":true,"data":[{"model_name":"cc-sd2.1-720","model_price":0.2,"enable_groups":["default"]},{"model_name":"cc-sd2.1-1080","model_price":0.2,"enable_groups":["default"]}]}`

func TestArchiveStaggeredTierApprovals(t *testing.T) {
	// These epochs exercise both sort orders of the two hashed cleanup SKUs.
	for _, day := range []int{1, 2} {
		t.Run(fmt.Sprintf("day%d", day), func(t *testing.T) {
			at := time.Date(2025, 1, day, 0, 0, 0, 0, time.UTC)
			site, feed := archiveSiteAt(t, 1, at)
			later := at.Add(time.Hour)
			site.reg.Models[0].ArchivedResolutions["480p"] = later
			sku := site.reg.SKUs[1]
			sku.ID, sku.Res, sku.ArchivedAt = "cc-sd2.1-480", "480p", &later
			site.reg.SKUs = append(site.reg.SKUs, sku)
			site.group.Cards[0].Tiers["480p"] = "0.27"
			k := site.kernel(filepath.Join(t.TempDir(), "db"))
			src := localSource{k.Sources["video.cc"].(*videocc.Plugin), feed}
			k.Sources["video.cc"] = src
			ctx := t.Context()
			first := at.Add(7 * 24 * time.Hour)
			ready := observeArchive(t, k, feed, first)
			if len(ready) != 1 || ready[0].CleanupRes != "1080p" || ready[0].SnapshotHash == "" {
				t.Fatal(ready)
			}
			if err := k.drain(ctx, src); err != nil || site.cards != 1 {
				t.Fatal(err, site.cards, site.alerts)
			}
			action := click(t, k, "plan1")
			next := observeArchive(t, k, feed, first.Add(time.Hour))
			if len(next) != 1 || next[0].CleanupKey != ready[0].CleanupKey || next[0].SnapshotHash != ready[0].SnapshotHash {
				t.Fatal("sibling expiry displaced the first cleanup or changed its evidence", next)
			}
			if err := k.Decide(ctx, action, ref("first")); err != nil {
				t.Fatal(err)
			}
			a, err := k.DB.Lookup(ctx, "plan1")
			if err != nil || a.State != "verified" || site.applies != 1 || site.rollbacks != 0 || len(site.reg.Models[0].ArchivedResolutions) != 1 || !site.reg.Models[0].ArchivedResolutions["480p"].Equal(later) {
				t.Fatal(err, a.State, site.reg, site.alerts)
			}
			next = observeArchive(t, k, feed, first.Add(70*time.Minute))
			if len(next) != 1 || next[0].CleanupRes != "480p" {
				t.Fatal(next)
			}
			if err := k.drain(ctx, src); err != nil || site.cards != 2 || site.applies != 1 {
				t.Fatal(err, site.cards, site.applies, site.alerts)
			}
			a, err = k.DB.Lookup(ctx, "plan2")
			if err != nil || a.State != "pending_approval" || len(a.P.Observations) != 1 || a.P.Observations[0].CleanupKey != next[0].CleanupKey {
				t.Fatal(err, a.State)
			}
		})
	}
}

func TestArchiveExpiryPreservesPriceApprovalAndStreak(t *testing.T) {
	at := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	site, feed := archiveSiteAt(t, 1, at)
	site.group.Cards[0].Owner = "dispatch"
	feed = strings.ReplaceAll(feed, `"model_price":0.2`, `"model_price":0.23`)
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	src := localSource{k.Sources["video.cc"].(*videocc.Plugin), feed}
	k.Sources["video.cc"] = src
	expires := at.Add(7 * 24 * time.Hour)
	for i := range 7 {
		observeArchive(t, k, feed, expires.Add(time.Duration(i-7)*10*time.Minute))
	}
	ctx := t.Context()
	if err := k.drain(ctx, src); err != nil || site.cards != 1 {
		t.Fatal(err, site.cards, site.alerts)
	}
	before, err := k.DB.Lookup(ctx, "plan1")
	if err != nil || before.State != "pending_approval" || before.P.Action != "update_price" || len(before.P.Observations) != 1 {
		t.Fatal(err, before.State, before.P.Action)
	}
	ready := observeArchive(t, k, feed, expires)
	after, err := k.DB.Lookup(ctx, "plan1")
	if err != nil || after.State != "pending_approval" || len(ready) != 1 || ready[0].CleanupKey != "" || ready[0].SnapshotHash != before.P.Observations[0].SnapshotHash {
		t.Fatal(err, after.State, ready)
	}
	var streak int
	if err := k.DB.QueryRow(`SELECT streak FROM sku_stability_state WHERE source='video.cc' AND sku='seedance-2.1|cc-sd2.1-720'`).Scan(&streak); err != nil || streak != 8 {
		t.Fatal(err, streak)
	}
}

func TestArchiveCleanupApprovalAndDedup(t *testing.T) {
	for _, decision := range []string{"approve", "reject", "expire", "recovered", "price-drift"} {
		t.Run(decision, func(t *testing.T) {
			site, feed := archiveSite(t, 1, 7*24*time.Hour)
			changed := strings.ReplaceAll(feed, `"model_price":0.2`, `"model_price":0.201`)
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "archive.db")
			start := func() (*Kernel, localSource) {
				k := site.kernel(path)
				src := localSource{k.Sources["video.cc"].(*videocc.Plugin), feed}
				k.Sources["video.cc"] = src
				return k, src
			}
			k, src := start()
			now := time.Now()
			ready := observeArchive(t, k, feed, now)
			if len(ready) != 1 || ready[0].CleanupKey == "" {
				t.Fatal(ready)
			}
			if e := k.drain(ctx, src); e != nil {
				t.Fatal(e)
			}
			if site.cards != 1 || site.applies != 0 || !strings.Contains(site.cardJSON, "归档满 7 天清理确认") || !strings.Contains(site.cardJSON, "批准删除") || !strings.Contains(site.cardJSON, "拒绝/继续保留") {
				t.Fatal(site.cards, site.applies, site.cardJSON, site.alerts)
			}
			action := click(t, k, "plan1")
			if decision == "expire" {
				if e := k.DB.Expire(now.Add(5 * time.Hour)); e != nil {
					t.Fatal(e)
				}
			} else {
				switch decision {
				case "recovered":
					src.feed = returnedFeed
					k.Sources["video.cc"] = src
				case "price-drift":
					src.feed = changed
					k.Sources["video.cc"] = src
				case "reject":
					action.Decision = "reject"
				}
				if e := k.Decide(ctx, action, ref("click")); e != nil {
					t.Fatal(e)
				}
			}
			if decision == "approve" {
				if !slices.Equal(site.execModes, []string{"l2_approved"}) || len(site.reg.SKUs) != 1 || len(site.group.Cards[0].Tiers) != 1 || len(site.reg.Models[0].ArchivedResolutions) != 0 || site.rollbacks != 0 {
					t.Fatal(site.execModes, site.reg, site.alerts)
				}
				attempt, e := k.DB.Lookup(ctx, "plan1")
				if e != nil || attempt.State != "verified" {
					t.Fatal(e, attempt.State, site.alerts)
				}
				return
			}
			if site.applies != 0 || len(site.reg.SKUs) != 2 || len(site.group.Cards[0].Tiers) != 2 {
				t.Fatal("unauthorized deletion")
			}
			if e := k.DB.Close(); e != nil {
				t.Fatal(e)
			}
			k, src = start()
			// A fast drain after restart must not retry an expired or stale card.
			if e := k.drain(ctx, src); e != nil {
				t.Fatal(e)
			}
			for d := 1; d <= 3; d++ {
				observeArchive(t, k, changed, now.Add(time.Duration(d)*24*time.Hour))
				if e := k.drain(ctx, src); e != nil {
					t.Fatal(e)
				}
			}
			if site.cards != 1 || site.applies != 0 {
				t.Fatal("duplicate cleanup after restart", site.cards, site.applies)
			}
		})
	}
}

func TestArchiveCleanupContinuityAndRestore(t *testing.T) {
	site, feed := archiveSite(t, 1, 8*24*time.Hour)
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	now := time.Now()
	observeArchive(t, k, returnedFeed, now)
	if ready := observeArchive(t, k, feed, now.Add(6*24*time.Hour)); len(ready) > 0 {
		t.Fatal("reappearance did not restart absence window", ready)
	}
	if ready := observeArchive(t, k, feed, now.Add(7*24*time.Hour)); len(ready) != 1 || ready[0].CleanupKey == "" {
		t.Fatal("absence did not mature", ready)
	}
	site, feed = archiveSite(t, 1, 3*24*time.Hour)
	k = site.kernel(filepath.Join(t.TempDir(), "db"))
	src := localSource{k.Sources["video.cc"].(*videocc.Plugin), returnedFeed}
	k.Sources["video.cc"] = src
	if ready := observeArchive(t, k, feed, now.Add(-2*time.Hour)); len(ready) != 0 {
		t.Fatal(ready)
	}
	for i := range 7 {
		observeArchive(t, k, returnedFeed, now.Add(time.Duration(i-6)*10*time.Minute))
	}
	if e := k.drain(t.Context(), src); e != nil {
		t.Fatal(e)
	}
	if site.cards != 1 || site.applies != 0 || !strings.Contains(site.cardJSON, "档位恢复") {
		t.Fatal(site.cardJSON, site.alerts)
	}
	if e := k.Decide(t.Context(), click(t, k, "plan1"), ref("restore")); e != nil {
		t.Fatal(e)
	}
	if site.applies != 1 || site.rollbacks != 0 || !slices.Equal(site.reg.Models[0].Res, []string{"720p", "1080p"}) || site.group.Cards[0].Tiers["1080p"] != "0.54" || site.group.Cards[0].CardRevision != 1 || slices.ContainsFunc(site.reg.SKUs, func(x videocc.SKU) bool { return x.ArchivedAt != nil || x.Status != "active" }) {
		t.Fatal(site.reg, site.group, site.alerts)
	}
}

func TestArchiveBatchRequiresIndividualConsent(t *testing.T) {
	site, feed := archiveSite(t, 2, 7*24*time.Hour)
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	src := localSource{k.Sources["video.cc"].(*videocc.Plugin), feed}
	k.Sources["video.cc"] = src
	observeArchive(t, k, feed, time.Now())
	ctx := t.Context()
	if e := k.drain(ctx, src); e != nil {
		t.Fatal(e)
	}
	b := loadBatch(t, k)
	if strings.Contains(site.cardJSON, "approve_all") || strings.Count(site.cardJSON, "批准删除") != 2 || len(b.Items) != 2 || site.applies != 0 {
		t.Fatal(site.cardJSON)
	}
	if e := k.Decide(ctx, batchAction(b, "approve_all", -1), ref("all")); !errors.Is(e, feishu.Invalid) {
		t.Fatal("batch deletion permitted", e)
	}
	if e := k.Decide(ctx, batchAction(b, "approve_item", 0), ref("one")); e != nil {
		t.Fatal(e)
	}
	if e := k.Decide(ctx, batchAction(b, "reject_item", 1), ref("keep")); e != nil {
		t.Fatal(e)
	}
	if site.applies != 1 || len(site.reg.SKUs) != 3 || site.rollbacks != 0 {
		t.Fatal(site.applies, site.reg, loadBatch(t, k).Items[0].Failure)
	}
}

func TestArchiveModelRequiresApprovalAndPreservesHistory(t *testing.T) {
	site, _ := archiveSite(t, 2, 24*time.Hour)
	at := time.Now().UTC().Add(-7 * 24 * time.Hour)
	until := at.Add(14 * 24 * time.Hour)
	m := &site.reg.Models[0]
	m.Status, m.DelistedAt, m.PlazaNoticeUntil = "delisted", &at, &until
	modelID := m.ID
	site.group.Allow = slices.DeleteFunc(site.group.Allow, func(id string) bool { return id == modelID })
	before := string(plugin.JSON([]any{site.reg.SKUs, site.group}))
	feed := `{"success":true,"data":[{"model_name":"cc-sd2.2-720","model_price":0.2,"enable_groups":["default"]}]}`
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	src := localSource{k.Sources["video.cc"].(*videocc.Plugin), feed}
	k.Sources["video.cc"] = src
	ctx := t.Context()
	ready := observeArchive(t, k, feed, time.Now())
	if len(ready) != 1 || ready[0].CleanupKey == "" || ready[0].CleanupRes != "" || ready[0].Model != modelID || ready[0].SnapshotHash == "" || ready[0].Presence != "" {
		t.Fatal(ready)
	}
	if e := k.drain(ctx, src); e != nil {
		t.Fatal(e)
	}
	if site.cards != 1 || site.applies != 0 || !strings.Contains(site.cardJSON, "永久归档整模型") || !strings.Contains(site.cardJSON, "批准删除") {
		t.Fatal(site.cards, site.applies, site.cardJSON, site.alerts)
	}
	if e := k.Decide(ctx, click(t, k, "plan1"), ref("archive")); e != nil {
		t.Fatal(e)
	}
	a, err := k.DB.Lookup(ctx, "plan1")
	if err != nil || a.State != "verified" || !slices.Equal(site.execModes, []string{"l2_approved"}) || site.rollbacks != 0 || m.Status != "archived" || m.PlazaNoticeUntil != nil || !m.DelistedAt.Equal(at) || before != string(plugin.JSON([]any{site.reg.SKUs, site.group})) {
		t.Fatal(err, a.State, site.execModes, site.reg, site.group, site.alerts)
	}
}
