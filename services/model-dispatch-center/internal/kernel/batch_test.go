package kernel

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func loadBatch(t *testing.T, k *Kernel) store.Batch {
	t.Helper()
	var id string
	if e := k.DB.QueryRow("SELECT id FROM approval_batches").Scan(&id); e != nil {
		t.Fatal(e)
	}
	b, e := k.DB.Batch(t.Context(), id)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func batchAction(b store.Batch, decision string, n int) feishu.Action {
	a := feishu.Action{Batch: b.ID, Hash: b.Hash, Decision: decision}
	if n >= 0 {
		a.Item = b.Items[n].P.ID
	}
	return a
}

func fourModels(t *testing.T) (*Kernel, *siteFixture, store.Batch) {
	t.Helper()
	site := newSite(t, "")
	base := site.reg.Models[0]
	site.reg.Models = nil
	var data []any
	for n := 1; n <= 4; n++ {
		m := base
		m.ID = fmt.Sprintf("seedance-2.%d", n)
		m.Label = "Model " + m.ID
		m.Best = "测试"
		m.Tags = []string{"原标签"}
		sku := fmt.Sprintf("cc-sd2.%d-720", n)
		site.reg.SKUs = append(site.reg.SKUs, videocc.SKU{ID: sku, Model: m.ID, Unit: "second", Cost: "0.20", Granularity: "per_second", Status: "active", Material: "all", Res: "720p", Min: m.Min, Max: m.Max})
		price := 0.16
		card := videocc.Card{Model: m.ID, Revision: 1, CardRevision: 1, Owner: "", Currency: "CNY", Mode: m.Mode, Tiers: map[string]videocc.N{"720p": "0.36"}}
		switch n {
		case 1:
			m.Res = []string{"720p", "1080p"}
			x := site.reg.SKUs[0]
			x.ID = "cc-sd2.1-1080"
			x.Res = "1080p"
			site.reg.SKUs = append(site.reg.SKUs, x)
			card.Tiers["1080p"] = "0.54"
		case 3:
			data = append(data, map[string]any{"model_name": "cc-sd2.3-1080", "model_price": .3, "enable_groups": []string{"default"}})
		case 4:
			price = .25 // requires a retail increase on a protected card
		}
		data = append(data, map[string]any{"model_name": sku, "model_price": price, "enable_groups": []string{"default"}})
		site.reg.Models = append(site.reg.Models, m)
		site.group.Allow = append(site.group.Allow, m.ID)
		site.group.Cards = append(site.group.Cards, card)
	}
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	ctx := t.Context()
	src := localSource{k.Sources["video.cc"].(*videocc.Plugin), string(plugin.JSON(map[string]any{"success": true, "data": data}))}
	k.Sources["video.cc"] = src
	c, e := k.Main.GetCatalog(ctx, "")
	if e != nil {
		t.Fatal(e)
	}
	snap, _ := src.Fetch(ctx, c)
	obs, e := src.Normalize(snap)
	if e != nil {
		t.Fatal(e)
	}
	for n := range 7 {
		if _, _, e = Observe(k.DB, src.Domain(), snap, obs, time.Now().Add(time.Duration(n-6)*10*time.Minute)); e != nil {
			t.Fatal(e)
		}
	}
	if e = k.drain(ctx, src); e != nil {
		t.Fatal(e)
	}
	b := loadBatch(t, k)
	if len(b.Items) != 3 || len(b.Attention) != 1 || site.cards != 1 || len(site.alerts) != 0 ||
		!strings.Contains(site.cardJSON, `"schema":"2.0"`) ||
		strings.Count(site.cardJSON, `"tag":"table"`) != 3 ||
		strings.Count(site.cardJSON, "¥0.36/秒") != 3 ||
		strings.Count(site.cardJSON, "不变(人工)") != 3 ||
		!strings.Contains(site.cardJSON, "人工价卡") ||
		strings.Count(site.cardJSON, "approve_item") != 3 ||
		!strings.Contains(site.cardJSON, "共 3 项待审") {
		t.Fatal(site.cardJSON, site.alerts)
	}
	for i, kind := range []string{"缩档", "成本更新", "扩档"} {
		if b.Items[i].P.Kind != kind || !strings.Contains(b.Items[i].P.Diff, "💰 价格变化") {
			t.Fatal(i, b.Items[i].P.Kind)
		}
	}
	return k, site, b
}

func TestTierBatchRebaseAll(t *testing.T) {
	k, site, b := fourModels(t)
	if e := k.Decide(t.Context(), batchAction(b, "approve_item", 0), ref("one")); e != nil {
		t.Fatal(e)
	}
	if e := k.Decide(t.Context(), batchAction(b, "approve_all", -1), ref("rest")); e != nil {
		t.Fatal(e)
	}
	after := loadBatch(t, k)
	for _, item := range after.Items {
		if item.State != "verified" {
			t.Fatal(item.State, item.Failure)
		}
	}
	if site.applies != 3 || strings.Join(site.plans[3:], ",") != "seedance-2.1:r1,seedance-2.2:r2,seedance-2.3:r3" {
		t.Fatal(site.plans)
	}
	for _, c := range site.group.Cards {
		if c.Owner != "" || c.Tiers["720p"] != "0.36" || c.Model == "seedance-2.1" && len(c.Tiers) != 1 || c.Model == "seedance-2.2" && c.CardRevision != 1 || c.Model == "seedance-2.3" && c.Tiers["1080p"] != "0.54" {
			t.Fatal(c)
		}
	}
}

func callbackBody(t *testing.T, k *Kernel, a feishu.Action, nonce string) string {
	t.Helper()
	fs := k.Notify.(*feishu.Service)
	fs.Secret = "test"
	fs.Token = "token"
	ts := fmt.Sprint(time.Now().Unix())
	body := plugin.JSON(map[string]any{"header": map[string]string{"token": fs.Token, "event_type": "card.action.trigger"}, "event": map[string]any{"operator": map[string]string{"open_id": "owner"}, "action": map[string]any{"value": a}}})
	r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
	mac := hmac.New(sha256.New, []byte(fs.Secret))
	fmt.Fprintf(mac, "%s\n%s\n", ts, nonce)
	mac.Write(body)
	r.Header.Set("X-Lark-Request-Timestamp", ts)
	r.Header.Set("X-Lark-Request-Nonce", nonce)
	r.Header.Set("X-Lark-Signature", fmt.Sprintf("%x", mac.Sum(nil)))
	w := httptest.NewRecorder()
	fs.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	return w.Body.String()
}

func TestBatchPartialAndOneReceipt(t *testing.T) {
	k, site, b := fourModels(t)
	first := "first-event-key-001"
	last := "last-event-key-003"
	card := callbackBody(t, k, batchAction(b, "approve_item", 0), first)
	if !strings.Contains(card, "核验通过") || strings.Count(card, "approve_item") != 2 || len(site.alerts) != 0 {
		t.Fatal(card, site.alerts)
	}
	card = callbackBody(t, k, batchAction(b, "reject_item", 1), "second-event-key-002")
	if !strings.Contains(card, "已跳过") || strings.Count(card, "approve_item") != 1 || !strings.Contains(card, "approve_all") || len(site.alerts) != 0 {
		t.Fatal(card, site.alerts)
	}
	_ = callbackBody(t, k, batchAction(b, "approve_all", -1), first)
	if site.applies != 1 {
		t.Fatal("replayed event")
	}
	card = callbackBody(t, k, batchAction(b, "approve_all", -1), last)
	if strings.Contains(card, "button") || !strings.Contains(card, "已跳过") || strings.Count(card, "核验通过") != 2 {
		t.Fatal(card)
	}
	if e := k.ReconcileOutstanding(t.Context()); e != nil {
		t.Fatal(e)
	}
	after := loadBatch(t, k)
	if after.Items[0].State != "verified" || after.Items[1].State != "rejected" || after.Items[2].State != "verified" || site.applies != 2 || site.cards != 1 || len(site.alerts) != 1 || !strings.Contains(site.alerts[0], "成功 2 项") || !strings.Contains(site.alerts[0], "跳过 1 项") || !strings.Contains(site.alerts[0], "失败 0 项") || strings.Join(site.plans[3:], ",") != "seedance-2.1:r1,seedance-2.3:r2" {
		t.Fatal(site.alerts, site.plans)
	}
	if site.refs[0] != "act_"+plugin.Hash([]byte(first+":seedance-2.1")) || site.refs[1] != "act_"+plugin.Hash([]byte(last+":seedance-2.3")) {
		t.Fatal(site.refs)
	}
}

func TestBatchDriftAndExpiry(t *testing.T) {
	for _, mode := range []string{"spec-drift", "margin-drift", "price-drift", "manual", "upstream", "expiry", "reject_all"} {
		t.Run(mode, func(t *testing.T) {
			k, site, b := fourModels(t)
			ctx := t.Context()
			a := batchAction(b, "approve_item", 0)
			bad := a
			bad.Hash = "tamper"
			if !errors.Is(k.Decide(ctx, bad, ref("x")), feishu.Invalid) {
				t.Fatal("bad hash")
			}
			switch mode {
			case "manual":
				site.group.Cards[0].Tiers["720p"] = "0.38"
			case "upstream":
				l := k.Sources["video.cc"].(localSource)
				l.feed = strings.ReplaceAll(l.feed, "0.16", "0.14")
				k.Sources["video.cc"] = l
			case "expiry":
				if e := k.DB.Expire(time.Now().Add(time.Hour)); e != nil {
					t.Fatal(e)
				}
				if e := k.Decide(ctx, a, ref("no")); !errors.Is(e, feishu.Superseded) && !errors.Is(e, feishu.Expired) {
					t.Fatal(e)
				}
				if err := k.ReconcileOutstanding(ctx); err != nil || len(site.alerts) != 0 {
					t.Fatal(err, site.alerts)
				}
				return
			case "reject_all":
				a = batchAction(b, "reject_all", -1)
			default:
				site.mode = mode
			}
			if e := k.Decide(ctx, a, ref("go")); e != nil {
				t.Fatal(e)
			}
			after := loadBatch(t, k)
			if site.applies != 0 {
				t.Fatal("wrote through drift")
			}
			if mode == "reject_all" {
				if len(site.alerts) != 1 || !strings.Contains(site.alerts[0], "跳过 3 项") {
					t.Fatal(site.alerts)
				}
			} else if after.Items[0].State != "failed" || after.Items[0].Failure == "" || after.Items[1].State != "pending" {
				t.Fatal(after.Items[0].State, after.Items[0].Failure)
			}
		})
	}
}

func TestBatchOnlyNewIncidentsAndRestart(t *testing.T) {
	t.Run("only incidents", func(t *testing.T) {
		site := newSite(t, "account_route_unavailable")
		k := site.kernel(filepath.Join(t.TempDir(), "db"))
		queuePair(t, k)
		for range 2 {
			if e := k.drain(t.Context(), k.Sources["video.cc"]); e != nil {
				t.Fatal(e)
			}
			if _, e := k.DB.Exec("UPDATE change_intents SET state='queued',due=0"); e != nil {
				t.Fatal(e)
			}
		}
		if site.cards != 0 || len(site.alerts) != 1 || !strings.Contains(site.alerts[0], "seedance-2.7-flash") || !strings.Contains(site.alerts[0], "cc-sd2.7-720") {
			t.Fatal(site.cards, site.alerts)
		}
	})
	t.Run("resume approved before BeginApply", func(t *testing.T) {
		site := newSite(t, "")
		path := filepath.Join(t.TempDir(), "db")
		k := site.kernel(path)
		queuePair(t, k)
		ctx := t.Context()
		if e := k.drain(ctx, k.Sources["video.cc"]); e != nil {
			t.Fatal(e)
		}
		b := loadBatch(t, k)
		if e := k.DB.DecideBatch(ctx, b, "", false, ref("event"), "event"); e != nil {
			t.Fatal(e)
		}
		if e := k.DB.Close(); e != nil {
			t.Fatal(e)
		}
		k = site.kernel(path)
		k.Sources["video.cc"] = localSource{k.Sources["video.cc"].(*videocc.Plugin), pairFeed}
		for range 2 {
			if e := k.ReconcileOutstanding(ctx); e != nil {
				t.Fatal(e)
			}
		}
		if site.applies != 2 || len(site.alerts) != 1 || site.cards != 1 || site.reads != 0 {
			t.Fatal(site.applies, site.alerts)
		}
	})
}

func TestRouteBlockerUsesLatestAvailability(t *testing.T) {
	site := newSite(t, "")
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	id := "kling-4.5-ref"
	p := plugin.Proposal{Domain: "video.cc", Video: plugin.JSON(videocc.Payload{Model: videocc.Spec{ID: id}}), Before: []byte(`{"SKUs":[{"id":"cc-kling-4.5-t-1080","resolution":"1080p","upstream_cost":3,"status":"active"}]}`)}
	if e := k.DB.Set("availability:video.cc", `{"registry_revision_id":"r1","declared_capabilities":{"kling-4.5-ref":["480p","1080p"]},"available_capabilities":{"kling-4.5-ref":["480p"]}}`); e != nil {
		t.Fatal(e)
	}
	if why := k.planReason(p, "account_route_unavailable", "r1"); !strings.Contains(why, "1080p 档位在上游目录中已缺失") || !strings.Contains(why, "cc-kling-4.5-t-1080") {
		t.Fatal(why)
	}
	if why := k.planReason(p, "account_route_unavailable", "r2"); strings.Contains(why, "已缺失") {
		t.Fatal("stale evidence", why)
	}
}
