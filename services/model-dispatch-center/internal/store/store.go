package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Store struct {
	*sql.DB
	lastTx atomic.Int64
}

var Conflict = errors.New("state conflict or expired")

func Open(path string) (*Store, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	u := url.URL{Scheme: "file", Path: abs}
	db, e := sql.Open("sqlite", u.String()+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_txlock=immediate")
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	var mode string
	if e = db.QueryRow("PRAGMA journal_mode").Scan(&mode); e != nil || mode != "wal" {
		db.Close()
		return nil, fmt.Errorf("WAL unavailable: %v", e)
	}
	if e = migrate(db); e == nil {
		_, e = db.Exec(`CREATE INDEX IF NOT EXISTS idx_shadow_reconcile_source_at_clean ON shadow_reconcile_samples(source, at) WHERE drift = 0;
CREATE TABLE IF NOT EXISTS pending_alerts(
 id TEXT PRIMARY KEY, incident_key TEXT UNIQUE, body TEXT NOT NULL, card_id TEXT,
 due INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_alerts_due ON pending_alerts(due);`)
	}
	if e != nil {
		db.Close()
		return nil, e
	}
	return &Store{DB: db}, nil
}

func (s *Store) Meta(key string) (string, error) {
	var v string
	e := s.QueryRow("SELECT value FROM meta WHERE key=?", key).Scan(&v)
	if errors.Is(e, sql.ErrNoRows) {
		e = nil
	}
	return v, e
}

func (s *Store) Set(k, v string) error {
	_, e := s.Exec("INSERT OR REPLACE INTO meta VALUES(?,?)", k, v)
	return e
}

func (s *Store) Anchor(id, expected string) error {
	if id == "" || expected != "" && id != expected {
		return mainclient.ErrPaused
	}
	if _, e := s.Exec("INSERT OR IGNORE INTO meta VALUES('site_instance_id',?)", id); e != nil {
		return e
	}
	saved, e := s.Meta("site_instance_id")
	if e != nil || saved != id {
		return mainclient.ErrPaused
	}
	return nil
}

func (s *Store) Mirror(p mainclient.Probe, r mainclient.ProbeResult) error {
	_, e := s.Exec("INSERT OR REPLACE INTO probe_budget_mirror VALUES(?,?,unixepoch(),?)", r.ID, p.Proposal, plugin.JSON(r))
	return e
}

func (s *Store) ObserveL2(now time.Time) error {
	_, e := s.Exec("INSERT OR IGNORE INTO meta VALUES('l2_since',?)", now.Unix())
	return e
}

// Continuity is checked before each poll, so a dormant database cannot unlock L1 on restart.
func (s *Store) CheckContinuity(now time.Time, interval time.Duration) error {
	last, e := s.Meta("last_video_poll")
	if e != nil {
		return e
	}
	n, e := strconv.ParseInt(last, 10, 64)
	if e != nil || now.Unix() < n || now.Sub(time.Unix(n, 0)) > 2*interval+time.Minute {
		return s.Transaction(func(tx *sql.Tx) error {
			if _, err := tx.Exec("DELETE FROM meta WHERE key='l2_since'"); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE sku_stability_state SET streak=0,first_stable=0,last_seen=0;
 UPDATE proposals SET status='stale' WHERE status IN ('draft','planned','pending_approval');
 UPDATE change_intents SET state='inactive' WHERE state IN ('queued','stale','retry_wait','expired')`)
			return err
		})
	}
	return nil
}

// ResetUnconfirmedDelistings revokes notices after recovery, a failed poll,
// a batch fuse, or a polling gap (poll=0). Registry CAS cannot see a recovery.
func ResetUnconfirmedDelistings(tx *sql.Tx, poll int64) error {
	if _, err := tx.Exec(`UPDATE proposals SET status='expired' WHERE source='video.cc' AND status IN ('draft','planned','pending_approval')
 AND json_extract(CAST(body AS TEXT),'$.Action')='delist_model' AND NOT EXISTS
 (SELECT 1 FROM sku_stability_state WHERE source=proposals.source AND sku='missing:'||proposals.model AND last_seen=?)`, poll); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE sku_stability_state SET streak=0,first_stable=0 WHERE source='video.cc' AND sku LIKE 'missing:%' AND last_seen<>? AND streak>0`, poll)
	return err
}

func (s *Store) Automatic(domain string, now time.Time) bool {
	start, e := s.Meta("l2_since")
	n, err := strconv.ParseInt(start, 10, 64)
	f, fe := s.Meta("freeze:" + domain)
	if e != nil || err != nil || n <= 0 || now.Unix()-n < 14*86400 || fe != nil || f != "" {
		return false
	}
	var sampled bool
	return s.QueryRow("SELECT EXISTS(SELECT 1 FROM shadow_reconcile_samples WHERE source=? AND at>=? AND drift=0)", domain, n).Scan(&sampled) == nil && sampled
}

func (s *Store) Freeze(source string) error { return s.Set("freeze:"+source, "l2") }
func (s *Store) Transaction(fn func(*sql.Tx) error) error {
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	start := time.Now()
	defer func() { s.lastTx.Store(time.Since(start).Microseconds()) }()
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Store) Expire(now time.Time) error {
	_, e := s.Exec("UPDATE proposals SET status='expired' WHERE status IN ('draft','planned','pending_approval') AND expires<=?", now.Unix())
	return e
}

func (s *Store) Draft(p plugin.Proposal, now time.Time) error {
	_, _, err := s.DraftWithCooldown(p, now)
	return err
}

// The SQLite clock is per tier, while a reprice reason is per group. A
// discretionary edit in even one group keeps the entire tier on cooldown.
func exemptRetailTier(p plugin.Proposal, tier string) bool {
	if p.Domain != "video.cc" || p.Risk != plugin.L2 || p.Mode == "l1" {
		return false
	}
	found := false
	for key, reason := range p.RepriceReasons {
		if !strings.HasPrefix(key, tier+"#") {
			continue
		}
		found = true
		switch reason {
		case "degraded_to_request", "floor_guard", "severe_overprice", "ladder_inversion":
		case "per_sec_recovered", "ladder":
			if !slices.Contains(p.RequiredLadderCuts, key) {
				return false
			}
		default:
			return false
		}
	}
	return found
}

// retailCooldown reads every affected tier, including ladder edits without a
// matching observation. Core may identify a decrease not marked locally.
func retailCooldown(tx *sql.Tx, p plugin.Proposal, now time.Time, coreDecrease bool) (drop, change time.Duration, err error) {
	tiers := make(map[string]bool)
	for _, tier := range p.RetailTiers {
		tiers[tier] = coreDecrease
	}
	for _, o := range p.Observations {
		if !o.NewModel && !o.Internal && len(o.Previous) > 0 && (o.Lower || p.Action == "update_price" && len(p.RetailTiers) == 0) {
			tiers[o.Tier] = tiers[o.Tier] || o.Lower || coreDecrease
		}
	}
	for _, tier := range p.LadderTiers {
		tiers[tier] = true
	}
	for tier := range tiers {
		if exemptRetailTier(p, tier) {
			delete(tiers, tier)
		}
	}
	if len(tiers) == 0 {
		return 0, 0, nil
	}
	var lastDrop, lastChange int64
	err = tx.QueryRow(`SELECT coalesce(max(CASE WHEN t.value THEN s.last_drop END),0),coalesce(max(s.last_change),0)
 FROM sku_stability_state s JOIN json_each(?) t ON s.tier=t.key WHERE s.source=?`, string(plugin.JSON(tiers)), p.Domain).Scan(&lastDrop, &lastChange)
	remaining := func(last, seconds int64) time.Duration {
		if last <= 0 {
			return 0
		}
		return time.Duration(max(0, last+seconds-now.Unix())) * time.Second
	}
	return remaining(lastDrop, 7*86400), remaining(lastChange, 86400), err
}

// RemainingCooldown returns zero when Core's blocker has no active local clock.
func (s *Store) RemainingCooldown(p plugin.Proposal, now time.Time, decrease bool) (time.Duration, error) {
	var delay time.Duration
	err := s.Transaction(func(tx *sql.Tx) error {
		drop, change, err := retailCooldown(tx, p, now, decrease)
		delay = change
		if decrease {
			delay = drop
		}
		return err
	})
	return delay, err
}

// DraftWithCooldown distinguishes a local retail gate from other CAS conflicts.
func (s *Store) DraftWithCooldown(p plugin.Proposal, now time.Time) (string, time.Duration, error) {
	if len(p.Observations) == 0 {
		return "", 0, Conflict
	}
	var cooldown string
	var delay time.Duration
	err := s.Transaction(func(tx *sql.Tx) error {
		model := p.Observations[0].Model
		for _, o := range p.Observations {
			if o.Model != model {
				return Conflict
			}
		}
		drop, change, err := retailCooldown(tx, p, now, false)
		if err != nil {
			return err
		}
		if drop > 0 {
			cooldown, delay = "price_decrease_cooldown", drop
			return Conflict
		}
		if change > 0 {
			cooldown, delay = "price_change_cooldown", change
			return Conflict
		}
		if p.IntentID != 0 {
			if e := one(tx.Exec(`UPDATE change_intents SET state='draft' WHERE id=? AND state IN ('queued','retry_wait','stale','expired') AND NOT EXISTS(SELECT 1 FROM proposals WHERE source=? AND status IN ('draft','planned','pending_approval','approved','applying','apply_unknown','applied') AND NOT (status='planned' AND batch_id IS NOT NULL AND batch_id=?))`, p.IntentID, p.Domain, p.BatchID)); e != nil {
				return e
			}
		}
		r, e := tx.Exec("INSERT OR IGNORE INTO proposals(id,source,model,status,created,expires,body,intent_id,batch_id) VALUES(?,?,?,'draft',?,?,?,nullif(?,0),nullif(?,''))", p.ID, p.Domain, model, now.Unix(), now.Add(plugin.ApprovalTTL).Unix(), plugin.JSON(p), p.IntentID, p.BatchID)
		return one(r, e)
	})
	return cooldown, delay, err
}

func one(r sql.Result, e error) error {
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil || n != 1 {
		return Conflict
	}
	return nil
}

func (s *Store) Planned(id string, p plugin.Plan) error {
	return one(s.Exec("UPDATE proposals SET status='planned',plan=?,plan_id=?,expires=min(expires,?) WHERE id=? AND status='draft'", plugin.JSON(p), p.ID, p.Expires.Unix(), id))
}

// Move handles transitions that do not require an additional ledger row. Draft,
// Planned, Decide and Verified enforce their own state predicates transactionally.
func (s *Store) Move(id, from, to string) error {
	return s.Transition(id, from, to, "")
}
func (s *Store) Transition(id, from, to, reason string) error {
	return s.StopWithPolicy(id, from, to, reason, 0, 0, false)
}

// StopWithPolicy applies any scheduling override after publication_transition
// but before SyncIntents can observe the trigger's default state or deadline.
func (s *Store) StopWithPolicy(id, from, to, reason string, intentID int64, delay time.Duration, aiBackoff bool) error {
	allowed := false
	switch from {
	case "draft":
		allowed = to == "quarantined"
	case "planned":
		allowed = to == "pending_approval" || to == "applied" || to == "expired" || to == "quarantined"
	case "approved":
		allowed = to == "applied" || to == "expired" || to == "quarantined"
	case "applied":
		allowed = to == "rolled_back" || to == "quarantined"
	case "applying", "apply_unknown":
		allowed = to == "applied" || to == "apply_unknown"
	}
	if from == "planned" || from == "approved" {
		allowed = allowed || to == "applying"
	}
	switch from {
	case "draft", "planned", "approved", "applying", "apply_unknown", "applied":
		allowed = allowed || to == "stale" || to == "blocked_policy" || to == "quarantined_financial" || to == "retry_wait" || to == "rolled_back" || to == "withdrawn"
	}
	if !allowed {
		return Conflict
	}
	return s.Transaction(func(tx *sql.Tx) error {
		if err := one(tx.Exec(`UPDATE proposals SET status=?,failure=? WHERE id=? AND status=? AND (?=0 OR intent_id=?)`, to, reason, id, from, intentID, intentID)); err != nil {
			return err
		}
		if intentID == 0 {
			return nil
		}
		if delay > 0 {
			return deferIntent(tx, intentID, reason, delay)
		}
		if aiBackoff && to == "blocked_policy" {
			return backoffAI(tx, intentID)
		}
		return nil
	})
}

func (s *Store) Pending(id string) (p plugin.Proposal, v plugin.Plan, e error) {
	var b, q []byte
	e = s.QueryRow("SELECT body,plan FROM proposals WHERE plan_id=? AND batch_id IS NULL AND status='pending_approval' AND expires>unixepoch()", id).Scan(&b, &q)
	if e == nil {
		e = json.Unmarshal(b, &p)
	}
	if e == nil {
		e = json.Unmarshal(q, &v)
	}
	return
}

func (s *Store) Decide(id string, a plugin.Approval, reject bool) error {
	return s.DecideContext(context.Background(), id, a, reject)
}
func (s *Store) DecideContext(ctx context.Context, id string, a plugin.Approval, reject bool) error {
	tx, e := s.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	state := "approved"
	if reject {
		state = "rejected"
	}
	if e := one(tx.ExecContext(ctx, "UPDATE proposals SET status=? WHERE id=? AND batch_id IS NULL AND status='pending_approval' AND expires>unixepoch()", state, id)); e != nil {
		return e
	}
	if e = one(tx.ExecContext(ctx, "INSERT INTO approval_actions SELECT ?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM batch_events WHERE event_id=?)", a.ID, id, a.Who, state, a.At.Unix(), a.ID)); e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Store) Verified(p plugin.Proposal, rev string, now time.Time, delistedAt ...string) error {
	return s.Transaction(func(tx *sql.Tx) error {
		if e := one(tx.Exec("UPDATE proposals SET status='verified' WHERE id=? AND status='applied'", p.ID)); e != nil {
			return e
		}
		if _, e := tx.Exec(`DELETE FROM meta WHERE key=(SELECT 'ai-backoff:'||source||':'||model FROM proposals WHERE id=?)`, p.ID); e != nil {
			return e
		}
		if len(p.ApprovedSpikeSKUs)+len(p.QuarantinedSKUs) > 0 {
			if p.Domain != "video.cc" || len(p.Observations) == 0 {
				return Conflict
			}
			model := p.Observations[0].Model
			for _, id := range p.ApprovedSpikeSKUs {
				key := model + "|" + id
				if _, e := tx.Exec(`UPDATE sku_stability_state SET quarantined=0 WHERE source=? AND sku=?`, p.Domain, key); e != nil {
					return e
				}
				if _, e := tx.Exec(`DELETE FROM meta WHERE key=?`, spikeKey(p.Domain, key)); e != nil {
					return e
				}
			}
			if _, e := recordSpikeQuarantines(tx, p.Domain, model, p.Observations, p.QuarantinedSKUs, p.Reason, now); e != nil {
				return e
			}
		}
		if p.Action == "delist_model" && len(delistedAt) > 0 {
			if _, e := tx.Exec(`INSERT OR REPLACE INTO delist_proofs VALUES(?,?,?)`, p.Observations[0].Model, delistedAt[0], p.Video); e != nil {
				return e
			}
		}
		for _, o := range p.Observations {
			if o.NewModel || len(o.Previous) == 0 {
				continue
			}
			isLadder := slices.Contains(p.LadderTiers, o.Tier)
			if !isLadder && !slices.Contains(p.RetailTiers, o.Tier) && !(p.Kind == "" && p.Action == "update_price") {
				continue
			}
			lower := o.Lower || isLadder
			if _, e := tx.Exec("UPDATE sku_stability_state SET last_change=?,last_drop=CASE WHEN ? THEN ? ELSE last_drop END WHERE source=? AND tier=?", now.Unix(), lower, now.Unix(), p.Domain, o.Tier); e != nil {
				return e
			}
		}
		// A linked high tier can have no observation of its own. Start
		// its change clock without recording a fictitious price cut.
		linked := slices.Clone(p.LadderTiers)
		for key, reason := range p.RepriceReasons {
			if tier, _, ok := strings.Cut(key, "#"); ok && reason == "ladder_lift" && !slices.Contains(linked, tier) {
				linked = append(linked, tier)
			}
		}
		for _, tier := range linked {
			lower := slices.Contains(p.LadderTiers, tier)
			res, e := tx.Exec("UPDATE sku_stability_state SET last_change=?,last_drop=CASE WHEN ? THEN ? ELSE last_drop END WHERE source=? AND tier=?", now.Unix(), lower, now.Unix(), p.Domain, tier)
			if e != nil {
				return e
			}
			if n, _ := res.RowsAffected(); n == 0 {
				if _, e := tx.Exec(`INSERT OR IGNORE INTO sku_stability_state(source,sku,tier,fingerprint,streak,first_stable,last_seen,last_change,last_drop) VALUES(?,?,?,?,0,0,0,?,CASE WHEN ? THEN ? ELSE 0 END)`,
					p.Domain, "tier:"+tier, tier, "", now.Unix(), lower, now.Unix()); e != nil {
					return e
				}
			}
		}
		_, e := tx.Exec("INSERT OR REPLACE INTO meta VALUES('last_registry_revision',?)", rev)
		return e
	})
}

func (s *Store) List() ([]map[string]any, error) {
	rows, e := s.Query("SELECT id,source,model,status,created,expires,coalesce(plan_id,'') FROM proposals ORDER BY rowid DESC LIMIT 100")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, source, model, status, plan string
		var created, expires int64
		if e = rows.Scan(&id, &source, &model, &status, &created, &expires, &plan); e != nil {
			return nil, e
		}
		out = append(out, map[string]any{"proposal_id": id, "domain": source, "model": model, "status": status, "created": created, "expires": expires, "plan_id": plan})
	}
	return out, rows.Err()
}
