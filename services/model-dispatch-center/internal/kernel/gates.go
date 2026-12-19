package kernel

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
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

type ObserveOptions struct{ DelistConfirmWindow time.Duration }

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
	err = db.Transaction(func(tx *sql.Tx) error {
		var prev int64
		if e := tx.QueryRow("SELECT coalesce(max(id),0) FROM upstream_snapshots WHERE source=?", source).Scan(&prev); e != nil {
			return e
		}
		r, e := tx.Exec("INSERT INTO upstream_snapshots(source,fetched_at,sha256,observations) VALUES(?,?,?,?)", source, now.Unix(), plugin.Hash(snap.Raw), plugin.JSON(obs))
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
		models := map[string]bool{}
		seen := map[string]bool{}
		for _, o := range obs {
			if o.SKU == "" || o.Model == "" || o.Tier == "" || seen[o.SKU] || !o.Missing && (len(o.Costs) == 0 || len(o.Previous) != 0 && len(o.Previous) != len(o.Costs)) {
				return errors.New("invalid observation")
			}
			seen[o.SKU] = true
			if o.Missing {
				if source != "video.cc" || o.SKU != "missing:"+o.Model || o.Tier != o.Model+":delist" {
					return errors.New("invalid missing observation")
				}
				if missing > 1 || o.Risk == plugin.L3 {
					continue
				}
				var first, count int64
				e = tx.QueryRow(`INSERT INTO sku_stability_state(source,sku,tier,fingerprint,streak,first_stable,last_seen)
 VALUES(?,?,?,?,1,?,?) ON CONFLICT(source,sku) DO UPDATE SET
 streak=CASE WHEN last_seen=? AND streak>0 THEN streak+1 ELSE 1 END,
 first_stable=CASE WHEN last_seen=? AND streak>0 THEN first_stable ELSE excluded.first_stable END,
 last_seen=excluded.last_seen, fingerprint=excluded.fingerprint RETURNING streak, first_stable`, source, o.SKU, o.Tier, o.SKU, now.Unix(), poll, prev, prev).Scan(&count, &first)
				if e != nil {
					return e
				}
				if count >= 6 && now.Unix()-first >= int64(window.Seconds()) {
					o.Risk = plugin.L2
					ready = append(ready, o)
				}
				continue
			}

			var last, first, drop, updated int64
			var fingerprint string
			var count int
			var blocked bool
			e = tx.QueryRow("SELECT fingerprint,streak,first_stable,last_seen,last_change,last_drop,quarantined FROM sku_stability_state WHERE source=? AND sku=?", source, o.SKU).Scan(&fingerprint, &count, &first, &last, &updated, &drop, &blocked)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			fresh := len(o.Previous) == 0
			if fresh && (last != prev || last == 0) {
				added++
				if o.NewModel {
					models[o.Model] = true
				}
			}
			numbers := []string{}
			for _, costs := range [][]json.Number{o.Costs, o.Previous} {
				for _, value := range costs {
					v := plugin.Rat(value)
					if v.Sign() <= 0 {
						return errors.New("invalid cost")
					}
					numbers = append(numbers, v.RatString())
				}
				numbers = append(numbers, "|")
			}
			hash := plugin.Hash(plugin.JSON([]any{o.Model, o.Tier, numbers}))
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
			if spike && !blocked {
				blocked = true
				alerts = append(alerts, "P0 暴涨隔离 "+o.SKU)
			}
			_, e = tx.Exec(`INSERT INTO sku_stability_state
 (source,sku,tier,fingerprint,streak,first_stable,last_seen,quarantined)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(source,sku) DO UPDATE SET
 tier=excluded.tier,fingerprint=excluded.fingerprint,streak=excluded.streak,
 first_stable=excluded.first_stable,last_seen=excluded.last_seen,
 quarantined=excluded.quarantined`, source, o.SKU, o.Tier, hash, count, first, poll, blocked)
			if e != nil {
				return e
			}
			if !changed || blocked || count < 2 || fresh && count < 6 || now.Unix()-first < 3600 {
				continue
			}
			if lower || fresh {
				if e = tx.QueryRow("SELECT max(last_change) FROM sku_stability_state WHERE source=? AND tier=?", source, o.Tier).Scan(&updated); e != nil {
					return e
				}
				if updated != 0 && now.Unix()-updated < 86400 || lower && drop != 0 && now.Unix()-drop < 7*86400 {
					continue
				}
				o.Risk = max(o.Risk, plugin.L2)
			}
			o.Lower = lower
			ready = append(ready, o)
		}
		if source == "video.cc" {
			if e = store.ResetUnconfirmedDelistings(tx, poll); e != nil {
				return e
			}
		}
		if added > 3 || len(models) > 1 {
			alerts = append(alerts, "检测到上游一次新增了多个视频模型，系统已自动保持人工审批（L2）模式，不会擅自上架，稍后将逐个发送审批卡片供您确认。")
			if _, e = tx.Exec("INSERT OR REPLACE INTO meta VALUES(?,'l2')", "freeze:"+source); e != nil {
				return e
			}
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
	if s.ID == "" || s.Model == "" || s.Domain != "video.cc" && s.Domain != "llm" || !plugin.Positive(s.Book) || !plugin.Positive(s.Actual) && s.Actual != "0" {
		return false, errors.New("bad sample")
	}
	d := new(big.Rat).Sub(plugin.Rat(s.Actual), plugin.Rat(s.Book))
	drift := d.Abs(d).Mul(d, big.NewRat(10, 1)).Cmp(plugin.Rat(s.Book)) > 0
	var alert bool
	e := db.Transaction(func(tx *sql.Tx) error {
		r, e := tx.Exec("INSERT OR IGNORE INTO shadow_reconcile_samples VALUES(?,?,?,?,?,unixepoch(),?)", s.ID, s.Domain, s.Model, s.Book.String(), s.Actual.String(), drift)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e == nil && n == 1 && drift {
			alert = true
			_, e = tx.Exec("INSERT OR REPLACE INTO meta VALUES(?,'l2')", "freeze:"+s.Domain)
		}
		return e
	})
	return alert, e
}
