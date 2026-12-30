package kernel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/llm"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

// A real HTTP boundary: the mock owns the registry pointer, lease, receipts
// and group CAS. Disconnects occur after the fact has been recorded.
type siteFixture struct {
	cardJSON                             string
	cardBodies                           []string
	execModes                            []string
	refs                                 []string
	cardSent                             chan int
	mu                                   sync.Mutex
	t                                    *testing.T
	mode, holder                         string
	pointer                              int64
	reg                                  videocc.Registry
	group                                videocc.Group
	defaults                             json.RawMessage
	plans                                []string
	alerts                               []string
	receipts                             map[string]mainclient.Result
	applies, reads, rollbacks, cards, ai int
}

func newSite(t *testing.T, mode string) *siteFixture {
	s := &siteFixture{t: t, mode: mode, pointer: 1, receipts: map[string]mainclient.Result{}, group: videocc.Group{ID: 50, Managed: true, Canary: true, Revision: 1, Factor: "1"}}
	for _, id := range []string{"seedance-2.6", "seedance-2.6-flash"} {
		s.reg.Models = append(s.reg.Models, videocc.Spec{ID: id, Family: "seedance", Adapter: "cc_seedance_v1", Status: "active", Origin: "https://api.meaicc.com", Min: 4, Max: 30, Frames: true, Exclusive: true, Media: true, Default: 5, Images: 10, Prompt: 4000, Ratios: []string{"16:9"}, Mode: "per_second", Res: []string{"720p"}})
	}
	return s
}
func (s *siteFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.t
	b, _ := io.ReadAll(r.Body)
	var req map[string]any
	_ = json.Unmarshal(b, &req)
	var data any
	prefix := "/api/v1/admin/dispatch/"
	op := strings.TrimPrefix(r.URL.Path, prefix)
	rev := fmt.Sprintf("r%d", s.pointer)
	if strings.HasPrefix(r.URL.Path, prefix) {
		mac := hmac.New(sha256.New, []byte("secret"))
		fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%s", r.Method, r.URL.RequestURI(), r.Header.Get("X-Dispatch-Timestamp"), r.Header.Get("X-Dispatch-Nonce"), plugin.Hash(b))
		if fmt.Sprintf("%x", mac.Sum(nil)) != r.Header.Get("X-Dispatch-Signature") {
			t.Error("HMAC mismatch")
		}
	}
	reject := func(code string) {
		w.WriteHeader(409)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 409, "reason": code})
	}
	switch op {
	case "identity":
		data = mainclient.Identity{Site: "site", Writes: true, Revision: rev, Pointer: s.pointer}
	case "catalog":
		if s.mode == "catalog-transient" {
			s.mode = ""
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		data = plugin.MainCatalog{Site: "site", Revision: rev, Pointer: s.pointer, Registry: plugin.JSON(s.reg), Groups: plugin.JSON([]videocc.Group{s.group}), Defaults: s.defaults}
	case "lease":
		s.holder = req["holder_id"].(string)
		data = mainclient.Lease{Holder: s.holder, Fence: 17, Key: "dispatch_leader", Acquired: true, Expires: time.Now().Add(time.Minute)}
	case "capabilities":
		if s.mode == "caps-unavailable" {
			w.WriteHeader(503)
			return
		}
		data = map[string]any{"video_cc": map[string]any{"origins": []string{"https://api.meaicc.com"}, "protocol_adapters": []string{"cc_seedance_v1", "cc_kling_v1", "cc_happywan_v1"}, "materials": []string{"all", "nv"}, "min_seconds_bound": 1, "max_seconds_bound": 120, "resolutions": []string{"480p", "720p", "1080p", "4k"}, "ratios": []string{"16:9"}}}
	case "/v1/chat/completions":
		s.ai++
		if s.mode == "preserve-ramp" {
			result := `{"decision":"remediate_spec","allow_spike_skus":[],"keep_quarantined_skus":[],"archive_resolutions":[],"drop_incompatible_additions":[],"disable_skus":[],"set_min_seconds":5,"set_max_seconds":null,"set_max_reference_videos":null,"reasoning":"恢复可覆盖的 5–30 秒档位"}`
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": result}}}})
			return
		}
		if s.mode == "ai429" {
			w.WriteHeader(429)
			return
		}
		fields := map[string]any{"protocol_adapter": "cc_seedance_v1", "billing_granularity": "per_second", "min_seconds": 4, "max_seconds": 30, "default_seconds": 5, "max_reference_images": 10, "max_reference_audios": 0, "max_reference_videos": 0, "max_prompt_chars": 4000, "supports_frames": false, "supports_combined_frames_and_references": false, "supports_media": false, "frame_ref_exclusive": false, "ratios": []string{"16:9"}, "resolutions": []string{"720p"}}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(plugin.JSON(fields))}}}})
		return
	case "plan":
		groups := map[string]int64{}
		name := "llm"
		if req["domain"] == "video.cc" {
			var z videocc.Payload
			_ = json.Unmarshal(plugin.JSON(req["video_payload"]), &z)
			name = z.Model.ID
			if s.mode == "delist" && (req["action"] != "delist_model" || req["required_capability"] != float64(2) || len(z.Updates) != 1 || z.Updates[0].Allow != "remove") {
				t.Error("not a fenced L2 delisting")
			}
			if req["action"] == "archive_model" {
				if z.Model.Status != "archived" || len(z.Updates) != 0 || len(z.SKUs) != 0 || req["required_capability"] != float64(3) {
					t.Error("unexpected permanent archive payload", name)
				}
			} else {
				groups["50:"+name] = s.pointer
				if len(z.Updates) != 1 || z.Updates[0].Revision != s.pointer || !z.Model.Frames || !z.Model.Exclusive || !z.Model.Media || z.Model.Combined {
					t.Error("wrong plan CAS or family", name)
				}
			}
		}
		s.plans = append(s.plans, name+":"+rev)
		plan := plugin.Plan{ID: fmt.Sprintf("plan%d", len(s.plans)), Hash: "digest", SpecHash: "approved", Site: "site", Domain: req["domain"].(string), Risk: "L2", Dry: true, Expires: time.Now().Add(14 * time.Minute), Factor: "1", Revisions: plugin.JSON(map[string]any{"pointer_version": s.pointer, "registry_revision_id": rev, "group_pricing_revisions": groups}), Margin: []byte(`{"primary_checks":[{"ok":true}]}`)}
		plan.Gate.OK = true
		if s.mode == "floor-and-cooldown" {
			plan.Dry = false
			plan.Blockers = []json.RawMessage{plugin.JSON("price_decrease_cooldown"), plugin.JSON("primary_margin_floor")}
		}
		if s.mode == "first-price-cooldown" && len(s.plans) == 1 {
			plan.Dry = false
			plan.Blockers = []json.RawMessage{plugin.JSON("price_decrease_cooldown")}
		}
		if s.mode == "spec-drift" {
			plan.SpecHash = "unexpected"
		}
		if s.mode == "margin-drift" {
			plan.Margin = []byte(`{"primary_checks":[{"ok":true,"user_price":9.99}]}`)
		}
		if s.mode == "price-drift" {
			plan.Normalized = plugin.JSON(map[string]string{"720p": "0.99"})
		}
		if s.mode == "account_route_unavailable" || s.mode == "CAPABILITY_GATE_BLOCKED" || s.mode == "price_change_cooldown" || s.mode == "price_decrease_cooldown" || s.mode == "CATALOG_UNAVAILABLE" {
			plan.Dry = false
			plan.Blockers = []json.RawMessage{plugin.JSON(s.mode)}
			plan.Gate.OK = s.mode != "CAPABILITY_GATE_BLOCKED"
		}
		data = plan
	case "apply":
		s.applies++
		modeStr, _ := req["execution_mode"].(string)
		s.execModes = append(s.execModes, modeStr)
		var refMap map[string]any
		if a, ok := req["approval_ref"].(map[string]any); ok {
			refMap = a
			s.refs = append(s.refs, fmt.Sprint(a["card_action_id"]))
		}
		key := req["idempotency_key"].(string)
		validMode := modeStr == "l2_approved" || modeStr == "auto_unavailable" && refMap != nil && refMap["channel"] == "auto_unavailable" && refMap["approver_id"] == "system"
		if req["holder_id"] != s.holder || req["fencing_token"] != float64(17) || !validMode || refMap == nil || req["expected_revisions"].(map[string]any)["pointer_version"] != float64(s.pointer) {
			t.Error("wrong apply fence")
		}
		if s.mode == "fence" {
			reject("STALE_FENCING_TOKEN")
			return
		}
		if s.mode == "APPLY_ROLLBACK_FAILED" || s.mode == "ROLLBACK_FAILED" {
			s.receipts[key] = mainclient.Result{Applied: true, Status: "ROLLBACK_FAILED"}
			if s.mode == "ROLLBACK_FAILED" {
				reject(s.mode)
			} else {
				w.WriteHeader(500)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 500, "reason": s.mode})
			}
			return
		}
		if s.mode == "delist" {
			reject("DELIST_EVIDENCE_STALE")
			return
		}
		result := mainclient.Result{Applied: true, Status: "VERIFIED", Verified: true, Old: rev, New: rev, Pointer: s.pointer, Revisions: map[string]int64{}}
		if req["domain"] == "llm" {
			if req["mode"] != "observe_or_l2_approved" || req["video_payload"] != nil || req["llm_payload"] == nil {
				t.Error("wrong LLM DTO")
			}
			s.defaults = plugin.JSON([]any{req["llm_payload"]})
		} else {
			var z videocc.Payload
			_ = json.Unmarshal(plugin.JSON(req["video_payload"]), &z)
			s.pointer++
			z.Model.Hash = "approved"
			result.Pointer = s.pointer
			result.New = fmt.Sprintf("r%d", s.pointer)
			result.Publication = result.New
			if z.Model.Status == "archived" {
				for i, m := range s.reg.Models {
					if m.ID == z.Model.ID {
						s.reg.Models[i] = z.Model
					}
				}
				s.receipts[key] = result
				data = result
				break
			}
			s.group.Revision = s.pointer
			if s.mode == "successor" {
				z.Model.Frames = false
			}
			isDelist := len(z.Updates) > 0 && z.Updates[0].Allow == "remove" && len(z.SKUs) == 0
			s.reg.Models = slices.DeleteFunc(s.reg.Models, func(m videocc.Spec) bool { return m.ID == z.Model.ID })
			if !isDelist {
				s.reg.SKUs = slices.DeleteFunc(s.reg.SKUs, func(x videocc.SKU) bool { return x.Model == z.Model.ID })
			}
			s.group.Allow = slices.DeleteFunc(s.group.Allow, func(id string) bool { return id == z.Model.ID })
			card := videocc.Card{Model: z.Model.ID, Owner: "dispatch", Mode: z.Model.Mode, Currency: "CNY"}
			for _, c := range s.group.Cards {
				if c.Model == z.Model.ID {
					card = c
				}
			}
			card.Revision = s.pointer
			if len(z.Updates) > 0 && len(z.Updates[0].Tiers) > 0 {
				card.CardRevision = s.pointer
				card.Hash = "card"
				card.Tiers = z.Updates[0].Tiers
			}
			s.group.Cards = slices.DeleteFunc(s.group.Cards, func(c videocc.Card) bool { return c.Model == z.Model.ID })
			for i := range s.group.Cards {
				s.group.Cards[i].Revision = s.pointer
			}
			if isDelist {
				now := time.Now().UTC().Truncate(time.Second)
				z.Model.Status = "delisted"
				z.Model.DelistedAt = &now
				days := 14
				if z.PlazaNoticeDays != nil {
					days = *z.PlazaNoticeDays
				}
				if days > 0 {
					until := now.AddDate(0, 0, days)
					z.Model.PlazaNoticeUntil = &until
				}
				z.Model.ReplacementModel = z.ReplacementModel
				s.reg.Models = append(s.reg.Models, z.Model)
				s.group.Cards = append(s.group.Cards, card)
			} else {
				s.reg.Models = append(s.reg.Models, z.Model)
				s.reg.SKUs = append(s.reg.SKUs, z.SKUs...)
				s.group.Allow = append(s.group.Allow, z.Model.ID)
				s.group.Cards = append(s.group.Cards, card)
			}
			result.Revisions["50:"+z.Model.ID] = s.pointer
		}
		s.receipts[key] = result
		data = result
		if s.mode == "disconnect" {
			panic(http.ErrAbortHandler)
		}
	case "rollback":
		s.rollbacks++
		if req["mode"] != "compensate_publication" || req["expected_current_pointer_version"] != float64(s.pointer) || req["source_publication_id"] != rev || req["holder_id"] != s.holder || req["fencing_token"] != float64(17) {
			t.Error("rollback missing fence")
		}
		s.pointer++
		reject("REVISION_CONFLICT")
		return
	case "/hook":
		if req["msg_type"] == "text" {
			s.alerts = append(s.alerts, req["content"].(map[string]any)["text"].(string))
		}
		if req["msg_type"] == "interactive" {
			s.cards++
			s.cardJSON = string(plugin.JSON(req["card"]))
			s.cardBodies = append(s.cardBodies, s.cardJSON)
			if s.cardSent != nil {
				select {
				case s.cardSent <- s.cards:
				default:
				}
			}
			if s.mode == "outbox" && s.cards == 1 {
				w.WriteHeader(503)
				return
			}
		}
		data = map[string]string{"message_id": "om_saved"}
	default:
		if !strings.HasPrefix(op, "publications/apply_") || r.Method != "GET" || r.URL.Query().Get("site_instance_id") != "site" {
			t.Errorf("unexpected request %s", op)
			w.WriteHeader(404)
			return
		}
		s.reads++
		result, ok := s.receipts[strings.TrimPrefix(op, "publications/")]
		if !ok {
			result.Status = "NOT_FOUND"
		}
		data = result
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
}
func (s *siteFixture) kernel(path string) *Kernel {
	t := s.t
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = db.Close() })
	mc := mainclient.New(server.URL, "test", "secret", "site", 30*time.Second, db)
	if e = mc.Sync(t.Context()); e != nil {
		t.Fatal(e)
	}
	v := &videocc.Plugin{Main: mc, AI: videocc.Analyzer{Base: server.URL + "/v1", HTTP: server.Client()}}
	fs := &feishu.Service{HTTP: server.Client(), URL: server.URL + "/hook", LongConn: true, Allowed: map[string]bool{"owner": true}, LoadSnapshot: db.Snapshot}
	k := &Kernel{DB: db, Main: mc, Sources: map[string]plugin.Source{"video.cc": v, "llm": &llm.Plugin{Main: mc}}, Notify: fs, Mode: "l2"}
	fs.Decide = k.Decide
	fs.LoadBatch = db.Batch
	return k
}

const pairFeed = `{"success":true,"data":[{"model_name":"cc-sd2.7-flash-720","model_price":0.2,"enable_groups":["default"]},{"model_name":"cc-sd2.7-720","model_price":0.3,"enable_groups":["default"]}]}`

type localSource struct {
	*videocc.Plugin
	feed string
}

func (localSource) PolicyHash() string { return "" }
func (l localSource) Fetch(_ context.Context, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	return plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(l.feed)}, nil
}

func queueOne(t *testing.T, k *Kernel) {
	t.Helper()
	queuePair(t, k)
	if _, err := k.DB.Exec("UPDATE change_intents SET state='inactive' WHERE model='seedance-2.7-flash'"); err != nil {
		t.Fatal(err)
	}
}
func queuePair(t *testing.T, k *Kernel) {
	t.Helper()
	ctx := t.Context()
	c, e := k.Main.GetCatalog(ctx, "")
	if e != nil {
		t.Fatal(e)
	}
	s := plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(pairFeed)}
	obs, e := k.Sources["video.cc"].Normalize(s)
	if e != nil {
		t.Fatal(e)
	}
	var list []plugin.Observation
	for _, o := range obs {
		if o.NewModel {
			list = append(list, o)
		}
	}
	if len(list) != 2 {
		t.Fatal(list)
	}
	for n := range 7 {
		if _, _, e = Observe(k.DB, "video.cc", s, list, time.Now().Add(time.Duration(n-6)*10*time.Minute)); e != nil {
			t.Fatal(e)
		}
	}
}
func click(t *testing.T, k *Kernel, plan string) feishu.Action {
	t.Helper()
	_, v, e := k.DB.Pending(plan)
	if e != nil {
		t.Fatal(e)
	}
	return feishu.Action{Plan: v.ID, Hash: v.Hash, Revisions: string(v.Revisions), Decision: "approve"}
}
func ref(id string) plugin.Approval {
	return plugin.Approval{ID: id, Who: "owner", At: time.Now().UTC(), Channel: "feishu"}
}
func TestT11RunDrainsWithoutNewPoll(t *testing.T) {
	s := newSite(t, "")
	s.cardSent = make(chan int, 4)
	k := s.kernel(filepath.Join(t.TempDir(), "db"))
	queuePair(t, k)
	delete(k.Sources, "llm")
	k.Sources["video.cc"] = localSource{k.Sources["video.cc"].(*videocc.Plugin), pairFeed}
	if err := k.DB.Set("last_video_poll", strconv.FormatInt(time.Now().Unix(), 10)); err != nil {
		t.Fatal(err)
	}
	k.RequireRecovery = true
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); k.Run(ctx, 10*time.Minute) }()
	defer func() { cancel(); <-done }()
	select {
	case n := <-s.cardSent:
		if n != 1 {
			t.Fatal(n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no batch")
	}
	b := loadBatch(t, k)
	if err := k.Decide(ctx, batchAction(b, "approve_all", -1), ref("operator")); err != nil {
		t.Fatal(err)
	}
	if got := loadBatch(t, k); got.Items[0].State != "verified" || got.Items[1].State != "verified" {
		t.Fatal(got.Items[0].Failure, got.Items[1].Failure)
	}
	var polls int
	if err := k.DB.QueryRow(`SELECT count(*) FROM upstream_snapshots`).Scan(&polls); err != nil || polls != 8 {
		t.Fatal("callback counted as poll", polls, err)
	}
	if a, e := k.DB.Lookup(ctx, "plan4"); e != nil || !strings.Contains(string(a.V.Revisions), `"pointer_version":2`) {
		t.Fatal("stale pointer")
	}
}

func TestT11T12T16T30SerialQueue(t *testing.T) {
	site := newSite(t, "disconnect")
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	ctx := t.Context()
	queuePair(t, k)
	v := k.Sources["video.cc"]
	if e := k.drain(ctx, v); e != nil {
		t.Fatal(e)
	}
	k.Sources["video.cc"] = localSource{v.(*videocc.Plugin), pairFeed}
	b := loadBatch(t, k)
	a := batchAction(b, "approve_item", 0)
	if _, e := k.DB.Next(ctx, "video.cc"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("second executable plan")
	}
	var wg sync.WaitGroup
	for _, id := range []string{"one", "two"} {
		wg.Go(func() {
			e := k.Decide(ctx, a, ref(id))
			if e != nil && !errors.Is(e, feishu.AlreadyApproved) {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	select {
	case <-k.events():
	case <-time.After(time.Second):
		t.Fatal("missing immediate wake")
	}
	if e := k.drain(ctx, v); e != nil {
		t.Fatal(e)
	}
	if e := k.Decide(ctx, batchAction(b, "approve_all", -1), ref("rest")); e != nil {
		t.Fatal(e)
	}
	if x, e := k.DB.Lookup(ctx, "plan4"); e != nil || x.State != "verified" || !strings.Contains(string(x.V.Revisions), `"pointer_version":2`) {
		t.Fatal(e, x.State)
	}
	site.mu.Lock()
	defer site.mu.Unlock()
	if strings.Join(site.plans, ",") != "seedance-2.7:r1,seedance-2.7-flash:r1,seedance-2.7:r1,seedance-2.7-flash:r2" || site.applies != 2 || site.reads != 2 || site.cards != 1 {
		t.Fatalf("plans=%v applies=%d reads=%d cards=%d", site.plans, site.applies, site.reads, site.cards)
	}
}

func TestT09T13T17T19T20T29BlockedAndCompensation(t *testing.T) {
	for mode, want := range map[string]string{"successor": "quarantined_financial", "fence": "retry_wait", "account_route_unavailable": "blocked_policy", "CAPABILITY_GATE_BLOCKED": "blocked_policy", "price_change_cooldown": "deferred", "CATALOG_UNAVAILABLE": "retry_wait", "outbox": "pending_approval", "ai429": "retry_wait"} {
		t.Run(mode, func(t *testing.T) {
			site := newSite(t, mode)
			k := site.kernel(filepath.Join(t.TempDir(), "db"))
			ctx := t.Context()
			if mode == "successor" || mode == "fence" {
				queueOne(t, k)
			} else {
				queuePair(t, k)
			}
			_ = k.drain(ctx, k.Sources["video.cc"])
			if mode == "successor" || mode == "fence" {
				if e := k.Decide(ctx, click(t, k, "plan1"), ref("ok")); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "outbox" {
				if _, e := k.DB.Exec("UPDATE approval_batches SET due=0"); e != nil {
					t.Fatal(e)
				}
				if e := k.flush(ctx); e != nil {
					t.Fatal(e)
				}
				var msg string
				if err := k.DB.QueryRow(`SELECT message_id FROM approval_batches WHERE sent=1 AND attempts=2`).Scan(&msg); err != nil || msg != "om_saved" {
					t.Fatal(msg, err)
				}
			}
			var state string
			if e := k.DB.QueryRow(`SELECT state FROM change_intents WHERE model='seedance-2.7'`).Scan(&state); e != nil || state != want {
				t.Fatal(e, state, want)
			}
			site.mu.Lock()
			defer site.mu.Unlock()
			if mode == "successor" {
				if site.rollbacks != 1 {
					t.Fatal(site.rollbacks)
				}
				if _, e := k.DB.Next(ctx, "video.cc"); !errors.Is(e, sql.ErrNoRows) {
					t.Fatal("not frozen")
				}
			} else if mode == "fence" {
				if k.Main.Ready() || k.Main.LeaseReady() {
					t.Fatal("lease still writable")
				}
			} else if site.applies != 0 || mode == "outbox" && site.cards != 2 || mode == "ai429" && site.ai != 2 {
				t.Fatal(site.applies, site.cards, site.ai)
			}
		})
	}
}

func TestT15RestartQueryOnly(t *testing.T) {
	for _, state := range []string{"approved", "applying", "apply_unknown", "applied"} {
		t.Run(state, func(t *testing.T) {
			site := newSite(t, "")
			path := filepath.Join(t.TempDir(), "db")
			k := site.kernel(path)
			queueOne(t, k)
			ctx := t.Context()
			if e := k.drain(ctx, k.Sources["video.cc"]); e != nil {
				t.Fatal(e)
			}
			p, v, e := k.DB.Pending("plan1")
			if e != nil {
				t.Fatal(e)
			}
			if e = k.DB.Decide(p.ID, ref("approval"), false); e != nil {
				t.Fatal(e)
			}
			if state != "approved" {
				if e = k.DB.BeginApply(p, "approved"); e != nil {
					t.Fatal(e)
				}
				a := ref("approval")
				if _, e = k.Main.Apply(ctx, p, v, &a); e != nil {
					t.Fatal(e)
				}
				if state != "applying" {
					if e = k.DB.Move(p.ID, "applying", state); e != nil {
						t.Fatal(e)
					}
				}
			}
			if e = k.DB.Close(); e != nil {
				t.Fatal(e)
			}
			k = site.kernel(path)
			if e = k.ReconcileOutstanding(ctx); e != nil {
				t.Fatal(e)
			}
			got, e := k.DB.Lookup(ctx, "plan1")
			if e != nil {
				t.Fatal(e)
			}
			site.mu.Lock()
			defer site.mu.Unlock()
			if site.reads != 1 || state == "approved" && (got.State != "stale" || site.applies != 0) || state != "approved" && (got.State != "verified" || site.applies != 1) {
				t.Fatal(got.State, site.reads, site.applies)
			}
		})
	}
}

func TestFailedCompensationChecksReceiptAndFreezes(t *testing.T) {
	for _, reason := range []string{"APPLY_ROLLBACK_FAILED", "ROLLBACK_FAILED"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			s := newSite(t, reason)
			k := s.kernel(filepath.Join(t.TempDir(), "db"))
			queueOne(t, k)
			if err := k.drain(ctx, k.Sources["video.cc"]); err != nil {
				t.Fatal(err)
			}
			p, v, err := k.DB.Pending("plan1")
			if err != nil {
				t.Fatal(err)
			}
			a := ref("ok")
			if err = k.DB.Decide(p.ID, a, false); err != nil {
				t.Fatal(err)
			}
			if err = k.apply(ctx, p, v, &a, "approved"); err == nil {
				t.Fatal("rollback failure accepted")
			}
			got, err := k.DB.Lookup(ctx, v.ID)
			if err != nil || got.State != "quarantined_financial" {
				t.Fatal(got.State, err)
			}
			for key, want := range map[string]string{"freeze:video.cc": "l2", "halt:video.cc": "manual"} {
				if v, err := k.DB.Meta(key); err != nil || v != want {
					t.Fatal(key, v, err)
				}
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.reads != 1 || s.applies != 1 {
				t.Fatal(s.reads, s.applies)
			}
		})
	}
}

func TestPublicationTerminalFacts(t *testing.T) {
	for status, want := range map[string]string{"COMMITTED_VERIFYING": "applied", "ROLLED_BACK": "rolled_back", "ROLLBACK_FAILED": "quarantined_financial", "NOT_FOUND": "apply_unknown"} {
		t.Run(status, func(t *testing.T) {
			ctx := t.Context()
			s := newSite(t, "")
			k := s.kernel(filepath.Join(t.TempDir(), "db"))
			queueOne(t, k)
			if err := k.drain(ctx, k.Sources["video.cc"]); err != nil {
				t.Fatal(err)
			}
			p, v, err := k.DB.Pending("plan1")
			if err != nil {
				t.Fatal(err)
			}
			a := ref("ok")
			if err = k.DB.Decide(p.ID, a, false); err != nil {
				t.Fatal(err)
			}
			if err = k.DB.BeginApply(p, "approved"); err != nil {
				t.Fatal(err)
			}
			var r mainclient.Result
			if status != "NOT_FOUND" {
				r, err = k.Main.Apply(ctx, p, v, &a)
				if err != nil {
					t.Fatal(err)
				}
				pending := r
				pending.Status = status
				pending.Verified = false
				s.mu.Lock()
				s.receipts["apply_"+p.ID] = pending
				s.mu.Unlock()
			}
			if err = k.ReconcileOutstanding(ctx); err != nil {
				t.Fatal(err)
			}
			got, err := k.DB.Lookup(ctx, v.ID)
			if err != nil || got.State != want {
				t.Fatal(err, got.State)
			}
			if status == "ROLLBACK_FAILED" {
				if h, err := k.DB.Meta("halt:video.cc"); err != nil || h != "manual" {
					t.Fatal(h, err)
				}
			}
			if status == "COMMITTED_VERIFYING" {
				s.mu.Lock()
				s.receipts["apply_"+p.ID] = r
				s.mu.Unlock()
				if err = k.ReconcileOutstanding(ctx); err != nil {
					t.Fatal(err)
				}
				got, err = k.DB.Lookup(ctx, v.ID)
				if err != nil || got.State != "verified" {
					t.Fatal(err, got.State)
				}
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.rollbacks != 0 || s.applies > 1 || status == "NOT_FOUND" && (s.applies != 0 || len(s.alerts) != 0) {
				t.Fatal(s.applies, s.rollbacks, s.alerts)
			}
		})
	}
}

func TestT21EvidenceAndReadiness(t *testing.T) {
	ctx := t.Context()
	s := newSite(t, "")
	k := s.kernel(filepath.Join(t.TempDir(), "db"))
	queueOne(t, k)
	if err := k.drain(ctx, k.Sources["video.cc"]); err != nil {
		t.Fatal(err)
	}
	a := click(t, k, "plan1")
	k.RequireRecovery = true
	if err := k.Decide(ctx, a, ref("not-ready")); !errors.Is(err, mainclient.ErrPaused) {
		t.Fatal(err)
	}
	k.reconciled.Store(true)
	c, err := k.Main.GetCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	snap := plugin.UpstreamSnapshot{Catalog: c, Raw: []byte(`{"success":true,"data":[{"model_name":"cc-sd2.7-720","model_price":0.3,"description":"0 视频","enable_groups":["default"]}]}`)}
	obs, err := k.Sources["video.cc"].Normalize(snap)
	if err != nil {
		t.Fatal(err)
	}
	ready, _, err := Observe(k.DB, "video.cc", snap, obs, time.Now())
	if err != nil || len(ready) != 0 {
		t.Fatal(err, ready)
	}
	var streak int
	if err = k.DB.QueryRow(`SELECT streak FROM sku_stability_state WHERE sku='seedance-2.7|cc-sd2.7-720' AND presence_fingerprint!='' AND economic_fingerprint!='' AND capability_fingerprint!='' AND policy_fingerprint!=''`).Scan(&streak); err != nil || streak != 1 {
		t.Fatal(err, streak)
	}
	if err = k.Decide(ctx, a, ref("late")); !errors.Is(err, feishu.Expired) && !errors.Is(err, feishu.Superseded) {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applies != 0 {
		t.Fatal("accepted stale evidence")
	}
}

func TestT23DelistWithdrawnT24AlertDedup(t *testing.T) {
	ctx := t.Context()
	s := newSite(t, "delist")
	id := s.reg.Models[0].ID
	s.group.Allow = []string{id}
	k := s.kernel(filepath.Join(t.TempDir(), "db"))
	obs := []plugin.Observation{{Model: id, Tier: id + ":delist", Missing: true, SKU: "missing:" + id, Risk: plugin.L2}}
	for n := range 7 {
		if _, _, err := Observe(k.DB, "video.cc", plugin.UpstreamSnapshot{}, obs, time.Now().Add(time.Duration(n-6)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.drain(ctx, k.Sources["video.cc"]); err != nil {
		t.Fatal(err)
	}
	got, err := k.DB.Lookup(ctx, "plan1")
	if err != nil || got.State != "withdrawn" {
		t.Fatal(err, got.State)
	}
	if ready, _, err := Observe(k.DB, "video.cc", plugin.UpstreamSnapshot{}, obs, time.Now().Add(time.Hour)); err != nil || len(ready) != 0 {
		t.Fatal(ready, err)
	}
	for _, proof := range []string{"a,b", "a,b", "a,b", "a,c"} {
		if err = k.incident(ctx, "video.cc:missing", proof, "同时缺失"); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applies != 1 || s.rollbacks != 0 || len(s.alerts) != 2 || !strings.Contains(s.alerts[0], "同时缺失") || !strings.Contains(s.alerts[1], "同时缺失") {
		t.Fatal(s.applies, s.rollbacks, s.alerts)
	}
}

func TestT28LLMWire(t *testing.T) {
	site := newSite(t, "")
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	ctx := t.Context()
	c, e := k.Main.GetCatalog(ctx, "")
	if e != nil {
		t.Fatal(e)
	}
	p := plugin.Proposal{Domain: "llm", Action: "update_llm_default_price", Risk: plugin.L2, Observations: []plugin.Observation{{Model: "vendor/model-1", SKU: "vendor/model-1"}}, LLM: []byte(`{"model":"vendor/model-1","input_price_per_mtok":1,"output_price_per_mtok":3,"suggested_markup_rate":0.8,"group_profit_updates":[]}`)}
	if e = k.Publish(ctx, p, c); e != nil {
		t.Fatal(e)
	}
	if e = k.Decide(ctx, click(t, k, "plan1"), ref("ok")); e != nil {
		t.Fatal(e)
	}
	a, e := k.DB.Lookup(ctx, "plan1")
	if e != nil || a.State != "verified" {
		t.Fatal(e, a.State)
	}
	p.LLM = []byte(`{"model":"bad id"}`)
	if _, _, e = k.Sources["llm"].PlanRequest(p, c.Site); e == nil {
		t.Fatal("invalid id")
	}
}

func TestDrainNewModelIgnoresLegacyDailyLimit(t *testing.T) {
	ctx := t.Context()
	s := newSite(t, "")
	k := s.kernel(filepath.Join(t.TempDir(), "db"))
	if _, err := k.DB.Exec(`INSERT INTO daily_models VALUES('video.cc',date('now'),'m1','committed','p1'),('video.cc',date('now'),'m2','committed','p2')`); err != nil {
		t.Fatal(err)
	}
	queueOne(t, k)
	if err := k.drain(ctx, k.Sources["video.cc"]); err != nil {
		t.Fatal(err)
	}
	got, err := k.DB.Lookup(ctx, "plan1")
	if err != nil || got.State != "pending_approval" {
		t.Fatal(err, got.State)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cards != 1 || len(s.alerts) != 0 {
		t.Fatalf("expected 1 approval card and 0 daily-limit alerts, got cards=%d alerts=%v", s.cards, s.alerts)
	}
}
