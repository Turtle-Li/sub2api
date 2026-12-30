package kernel

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func change(o plugin.Observation) (changed, lower, spike bool) {
	if len(o.Previous) == 0 {
		return true, false, false
	}
	for i, v := range o.Costs {
		r := new(big.Rat).Quo(plugin.Rat(v), plugin.Rat(o.Previous[i]))
		if r.Cmp(plugin.Rat("1.50")) >= 0 {
			spike = true
		}
		if r.Cmp(plugin.Rat("0.95")) <= 0 {
			changed = true
		}
		if r.Cmp(plugin.Rat("1")) < 0 {
			lower = true
		}
		if r.Cmp(plugin.Rat("1.05")) >= 0 {
			changed = true
		}
	}
	return
}

type ObserveOptions struct {
	DelistConfirmWindow time.Duration
	Policy              string
}

func fingerprints(o plugin.Observation) (string, string, string, string) {
	return o.Presence, o.EconomicFingerprint(), o.CapabilityFingerprint(), o.Policy
}

// Observe commits a full poll as a unit. An absent SKU or an interrupted poll breaks the streak.
func Observe(db *store.Store, source string, snap plugin.UpstreamSnapshot, obs []plugin.Observation, now time.Time, opts ...ObserveOptions) (ready []plugin.Observation, alerts []string, err error) {
	window := 6 * time.Hour
	if len(opts) != 0 && opts[0].DelistConfirmWindow > 0 {
		window = opts[0].DelistConfirmWindow
	}
	missing := 0
	for i := range obs {
		if obs[i].Missing {
			missing++
		}
	}
	if missing > 1 {
		alerts = append(alerts, "L3 多个视频模型同时缺失，暂停下架审批，请人工核查目录")
		for i := range obs {
			if obs[i].Missing {
				obs[i].Risk = plugin.L3
			}
		}
	}
	policy := "compiler-v3"
	if source == "video.cc" {
		policy += ":archive-policy-v1"
	}
	if len(opts) > 0 {
		policy += opts[0].Policy
	}
	policy = plugin.Hash(plugin.JSON([]any{policy, snap.Catalog.PolicyRevision, window}))
	presence := map[string][]string{}
	for _, o := range obs {
		if o.CleanupKey != "" {
			continue // A retention deadline is not an upstream SKU change.
		}
		presence[o.Model] = append(presence[o.Model], o.SKU)
	}
	for id, ids := range presence {
		slices.Sort(ids)
		presence[id] = []string{plugin.Hash(plugin.JSON(ids))}
	}
	obs = slices.Clone(obs)
	var archiveSeen []string
	for i := range obs {
		archiveSeen = append(archiveSeen, obs[i].ArchiveSeen...)
		obs[i].ArchiveSeen = nil
	}
	slices.SortFunc(obs, func(a, b plugin.Observation) int { return strings.Compare(a.Model+"|"+a.SKU, b.Model+"|"+b.SKU) })
	type proof struct{ pr, ec, cap, pol, hash string }
	proofs := make([]proof, len(obs))
	for i := range obs {
		obs[i].Policy = plugin.Hash([]byte(policy + obs[i].Policy))
		if ids := presence[obs[i].Model]; len(ids) > 0 {
			obs[i].Presence = ids[0]
		}
		o := obs[i]
		pr, ec, cap, pol := fingerprints(o)
		proofs[i] = proof{pr, ec, cap, pol, plugin.Hash(plugin.JSON([]any{o.Model, o.Tier, pr, ec, cap, pol, o.Risk}))}
	}
	raw, digest := plugin.JSON(obs), plugin.Hash(snap.Raw)
	err = db.Transaction(func(tx *sql.Tx) error {
		var prev int64
		if e := tx.QueryRow("SELECT coalesce(max(id),0) FROM upstream_snapshots WHERE source=?", source).Scan(&prev); e != nil {
			return e
		}
		r, e := tx.Exec("INSERT INTO upstream_snapshots(source,fetched_at,sha256,observations) VALUES(?,?,?,?)", source, now.Unix(), digest, raw)
		if e != nil {
			return e
		}
		poll, e := r.LastInsertId()
		if e != nil {
			return e
		}
		for _, v := range snap.Evidence {
			if _, e = tx.Exec("INSERT OR REPLACE INTO evidence_records VALUES(?,?,?,?,?)", v.URL, v.Domain, v.Hash, now.Unix(), v.Summary); e != nil {
				return e
			}
		}
		added := 0
		var cleanups []plugin.Observation
		models := map[string]bool{}
		seen := map[string]bool{}
		for i, o := range obs {
			if o.CleanupKey != "" {
				if source != "video.cc" || o.SKU != "cleanup:"+o.CleanupKey || o.Risk != plugin.L2 || o.RetentionDays < 7 || o.RetentionDays > 90 || o.Model == "" || o.Tier != o.Model+":cleanup:"+o.CleanupRes || o.Missing || o.ShrinkRes != "" || len(o.Costs)+len(o.Previous) != 0 {
					return errors.New("invalid archive cleanup observation")
				}
				cleanups = append(cleanups, o)
				continue
			}
			key := o.SKU
			if source == "video.cc" && !o.Missing {
				key = o.Model + "|" + o.SKU
			}
			shrink := o.ShrinkRes != ""
			if o.SKU == "" || o.Model == "" || o.Tier == "" || seen[key] || !o.Missing && !shrink && (len(o.Costs) == 0 || len(o.Previous) != 0 && len(o.Previous) != len(o.Costs)) {
				return errors.New("invalid observation")
			}
			seen[key] = true
			f := proofs[i]
			pr, ec, cap, pol, hash := f.pr, f.ec, f.cap, f.pol, f.hash
			if o.Missing || shrink {
				confirm := window
				if shrink {
					if source != "video.cc" || o.Missing || o.SKU != "missing_tier:"+o.Tier || o.Tier != o.Model+":"+o.ShrinkRes || o.Risk != plugin.L2 || len(o.Costs)+len(o.Previous) != 0 {
						return errors.New("档位缺失观测不完整或与整模型下架冲突")
					}
					confirm = time.Hour
				} else if source != "video.cc" || o.SKU != "missing:"+o.Model || o.Tier != o.Model+":delist" {
					return errors.New("invalid missing observation")
				}
				if o.Missing && (missing > 1 || o.Risk == plugin.L3) {
					continue
				}
				var first, count int64
				e = tx.QueryRow(`INSERT INTO sku_stability_state(source,sku,tier,fingerprint,streak,first_stable,last_seen,model,presence_fingerprint,economic_fingerprint,capability_fingerprint,policy_fingerprint)
 VALUES(?,?,?,?,1,?,?,?,?,?,?,?) ON CONFLICT(source,sku) DO UPDATE SET
 streak=CASE WHEN last_seen=? AND streak>0 AND fingerprint=excluded.fingerprint THEN streak+1 ELSE 1 END,
 first_stable=CASE WHEN last_seen=? AND streak>0 AND fingerprint=excluded.fingerprint THEN first_stable ELSE excluded.first_stable END,
 last_seen=excluded.last_seen, fingerprint=excluded.fingerprint,model=excluded.model,presence_fingerprint=excluded.presence_fingerprint,economic_fingerprint=excluded.economic_fingerprint,capability_fingerprint=excluded.capability_fingerprint,policy_fingerprint=excluded.policy_fingerprint RETURNING streak, first_stable`, source, key, o.Tier, hash, now.Unix(), poll, o.Model, pr, ec, cap, pol, prev, prev).Scan(&count, &first)
				if e != nil {
					return e
				}
				if count >= 6 && now.Unix()-first >= int64(confirm.Seconds()) {
					o.Risk = plugin.L2
					ready = append(ready, o)
				}
				continue
			}

			var last, first, drop, updated int64
			var fingerprint string
			var count int
			var blocked bool
			e = tx.QueryRow("SELECT fingerprint,streak,first_stable,last_seen,last_change,last_drop,quarantined FROM sku_stability_state WHERE source=? AND sku=?", source, key).Scan(&fingerprint, &count, &first, &last, &updated, &drop, &blocked)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if errors.Is(e, sql.ErrNoRows) && key != o.SKU {
				// A legacy quarantine belongs to the physical SKU, including all its aliases.
				if e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sku_stability_state WHERE source=? AND sku=? AND quarantined=1)`, source, o.SKU).Scan(&blocked); e != nil {
					return e
				}
			}
			fresh := len(o.Previous) == 0
			if fresh && (last != prev || last == 0) {
				added++
				if o.NewModel {
					models[o.Model] = true
				}
			}
			for _, costs := range [][]json.Number{o.Costs, o.Previous} {
				for _, value := range costs {
					v := plugin.Rat(value)
					if v.Sign() <= 0 {
						return errors.New("invalid cost")
					}
				}
			}
			if last != 0 && hash != fingerprint {
				// A card can outlive the input it was priced from, even if the site CAS has not moved.
				if _, e = tx.Exec("UPDATE proposals SET status='expired' WHERE source=? AND model=? AND status IN ('planned','pending_approval')", source, o.Model); e != nil {
					return e
				}
			}
			if last != prev || hash != fingerprint {
				first = now.Unix()
				count = 0
			}
			count++
			changed, lower, spike := change(o)
			// Quarantine is persistent even while the L2-only arbitration window matures.
			held := false
			if source == "video.cc" {
				if spike {
					o.PriceSpike, o.Risk = true, max(o.Risk, plugin.L2)
				}
				if spike || blocked || o.RestoreRes != "" {
					held, e = store.MatchSpikeDecision(tx, source, key, ec, cap, spike || o.RestoreRes != "")
					if e != nil {
						return e
					}
					blocked = spike || held
				}
			} else if spike && !blocked && source != "media.price" {
				blocked = true
				alerts = append(alerts, "P0 暴涨隔离 "+o.SKU)
			}
			_, e = tx.Exec(`INSERT INTO sku_stability_state
 (source,sku,tier,fingerprint,streak,first_stable,last_seen,quarantined,model,presence_fingerprint,economic_fingerprint,capability_fingerprint,policy_fingerprint)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(source,sku) DO UPDATE SET
 tier=excluded.tier,fingerprint=excluded.fingerprint,streak=excluded.streak,
 first_stable=excluded.first_stable,last_seen=excluded.last_seen,
 quarantined=excluded.quarantined,model=excluded.model,presence_fingerprint=excluded.presence_fingerprint,economic_fingerprint=excluded.economic_fingerprint,capability_fingerprint=excluded.capability_fingerprint,policy_fingerprint=excluded.policy_fingerprint`, source, key, o.Tier, hash, count, first, poll, blocked, o.Model, pr, ec, cap, pol)
			if e != nil {
				return e
			}
			// This source emits only confirmed floor breaches, never discounts or
			// new listings. Requiring six samples here would prolong a loss.
			if source == "media.price" {
				if !blocked && count >= 2 {
					o.Risk = max(plugin.L2, o.Risk)
					ready = append(ready, o)
				}
				continue
			}
			longWindow := fresh || o.Restore || o.Structural || o.Repair || o.PriceSpike || o.ReenableSKU
			if !(changed || longWindow || o.Issue != "") || held || blocked && !o.PriceSpike || count < 2 || longWindow && count < 6 || now.Unix()-first < 3600 {
				continue
			}
			// Retail direction is only known after compiling against each card.
			// Draft and the site enforce cooldowns on the actual retail edits.
			if source == "video.cc" {
				if o.Internal || fresh || lower {
					o.Risk = max(plugin.L2, o.Risk)
				}
				lower = false
			} else if o.Internal {
				o.Risk = max(plugin.L2, o.Risk)
				lower = false // upstream flat-fee savings are not retail discounts
			} else if lower || fresh || changed {
				if e = tx.QueryRow("SELECT max(last_change),max(last_drop) FROM sku_stability_state WHERE source=? AND tier=?", source, o.Tier).Scan(&updated, &drop); e != nil {
					return e
				}
				if updated != 0 && now.Unix()-updated < 86400 || lower && drop != 0 && now.Unix()-drop < 7*86400 {
					alerts = append(alerts, fmt.Sprintf("%s（SKU %s）仍在调价冷却期：同档调价间隔 24 小时、降价间隔 7 天。", o.Tier, o.SKU))
					continue
				}
				if lower || fresh {
					o.Risk = max(o.Risk, plugin.L2)
				}
			}
			o.Lower = lower
			ready = append(ready, o)
		}
		if source == "video.cc" {
			// An upstream reappearance restarts the absence clock, even when no
			// restore was approved. Keep these facts across restarts and failed polls.
			for _, key := range archiveSeen {
				if _, e = tx.Exec("INSERT OR REPLACE INTO meta VALUES(?,?)", "archive-seen:"+key, now.Unix()); e != nil {
					return e
				}
			}
			// Never bundle deletion with pricing, restoration or stop-loss.
			for _, o := range cleanups {
				i := slices.IndexFunc(ready, func(x plugin.Observation) bool { return x.Model == o.Model })
				if i >= 0 && ready[i].CleanupKey == "" {
					continue
				}
				// A newly due sibling can sort before the in-flight cleanup. Prefer
				// the current key, but let SyncIntents recheck its fresh evidence.
				var skip, current bool
				e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM meta WHERE key=? AND CAST(value AS INTEGER)>?) OR EXISTS(
 SELECT 1 FROM meta m WHERE key=? AND NOT EXISTS(SELECT 1 FROM proposals p WHERE p.id=m.value AND p.status='pending_approval')),
 EXISTS(SELECT 1 FROM change_intents WHERE source=? AND model=? AND state IN ('draft','planned','pending_approval')
 AND json_extract(CAST(observations AS TEXT),'$[0].CleanupKey')=?)`,
					"archive-seen:"+o.CleanupKey, now.Add(-time.Duration(o.RetentionDays)*24*time.Hour).Unix(), "archive-notified:"+o.CleanupKey,
					source, o.Model, o.CleanupKey).Scan(&skip, &current)
				if e != nil {
					return e
				}
				if skip {
					continue
				}
				if i < 0 {
					ready = append(ready, o)
				} else if current {
					ready[i] = o
				}
			}
			if e = store.ResetUnconfirmedDelistings(tx, poll); e != nil {
				return e
			}
		}
		if source != "media.price" && (added > 3 || len(models) > 1) {
			alerts = append(alerts, "检测到上游一次新增了多个视频模型，系统已自动保持人工审批（L2）模式，不会擅自上架，就绪后将汇总审批。")
			if _, e = tx.Exec("INSERT OR REPLACE INTO meta VALUES(?,'l2')", "freeze:"+source); e != nil {
				return e
			}
		}
		// Propagate model-level raw L3 risk barrier across stability filtering so an
		// unstabilized raw L3 anomaly on sibling SKU B still blocks AI remediation
		// for already-stable SKU A of the same model.
		rawL3ByModel := map[string]string{}
		for _, o := range obs {
			if o.Risk >= plugin.L3 || o.ModelHasRawL3 {
				if _, exists := rawL3ByModel[o.Model]; !exists {
					msg := o.ModelRawL3Issue
					if msg == "" {
						msg = o.Issue
					}
					if msg == "" {
						msg = fmt.Sprintf("同模型通道 %s 存在未解除的 L3 异常，已阻断自动自愈。", o.SKU)
					}
					rawL3ByModel[o.Model] = msg
				}
			}
		}
		for i := range ready {
			if msg, ok := rawL3ByModel[ready[i].Model]; ok {
				ready[i].ModelHasRawL3 = true
				if ready[i].ModelRawL3Issue == "" {
					ready[i].ModelRawL3Issue = msg
				}
			}
		}
		slices.SortFunc(ready, func(a, b plugin.Observation) int { return strings.Compare(a.Model+"|"+a.SKU, b.Model+"|"+b.SKU) })
		if e = store.SyncIntents(tx, source, ready, now, store.IntentSyncOptions{Current: obs}); e != nil {
			return e
		}
		_, e = tx.Exec("DELETE FROM upstream_snapshots WHERE source=? AND id<? AND fetched_at<?", source, poll, now.Add(-30*24*time.Hour).Unix())
		return e
	})
	return
}

type Sample struct {
	ID     string      `json:"id"`
	Domain string      `json:"domain"`
	Model  string      `json:"model"`
	Book   json.Number `json:"book_cost"`
	Actual json.Number `json:"actual_cost"`
}

func Reconcile(db *store.Store, s Sample) (bool, error) {
	var alert bool
	e := db.Transaction(func(tx *sql.Tx) error {
		var err error
		alert, err = reconcileSample(tx, s)
		return err
	})
	return alert && e == nil, e
}

func reconcileSample(tx *sql.Tx, s Sample) (bool, error) {
	if s.ID == "" || s.Model == "" || s.Domain != "video.cc" && s.Domain != "llm" || !plugin.Positive(s.Book) || !plugin.Positive(s.Actual) && s.Actual != "0" {
		return false, errors.New("bad sample")
	}
	d := new(big.Rat).Sub(plugin.Rat(s.Actual), plugin.Rat(s.Book))
	drift := d.Abs(d).Mul(d, big.NewRat(10, 1)).Cmp(plugin.Rat(s.Book)) > 0
	r, e := tx.Exec("INSERT OR IGNORE INTO shadow_reconcile_samples VALUES(?,?,?,?,?,unixepoch(),?)", s.ID, s.Domain, s.Model, s.Book.String(), s.Actual.String(), drift)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	if e != nil || n == 0 || !drift {
		return false, e
	}
	_, e = tx.Exec("INSERT OR REPLACE INTO meta VALUES(?,'l2')", "freeze:"+s.Domain)
	return e == nil, e
}
