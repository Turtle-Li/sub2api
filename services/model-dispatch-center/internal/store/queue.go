package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type Intent struct {
	ID    int64
	Model string
	Obs   []plugin.Observation
}

// Recheck midnight turnover under the same lock as the applying marker.
func (s *Store) BeginApply(p plugin.Proposal, from string) error {
	if len(p.Observations) == 0 || from != "approved" && from != "planned" {
		return Conflict
	}
	return s.Transaction(func(tx *sql.Tx) error {
		if p.Observations[0].NewModel {
			var count int
			if e := tx.QueryRow(`SELECT count(*) FROM daily_models WHERE source=? AND day=date('now') AND state!='released' AND proposal_id IS NOT ?`, p.Domain, p.ID).Scan(&count); e != nil {
				return e
			}
			if count >= 2 {
				return Conflict
			}
			if e := one(tx.Exec(`INSERT INTO daily_models(source,day,model,state,proposal_id)
 SELECT source,date('now'),model,'reserved',proposal_id FROM daily_models WHERE proposal_id=? AND state='reserved'
 ON CONFLICT(source,day,model) DO UPDATE SET state='reserved',proposal_id=excluded.proposal_id
 WHERE state='released' OR proposal_id=excluded.proposal_id`, p.ID)); e != nil {
				return e
			}
			if _, e := tx.Exec(`UPDATE daily_models SET state='released' WHERE day<>date('now') AND proposal_id=? AND state='reserved'`, p.ID); e != nil {
				return e
			}
		}
		return one(tx.Exec(`UPDATE proposals SET status='applying' WHERE id=? AND status=? AND expires>unixepoch() AND NOT EXISTS(SELECT 1 FROM meta WHERE key='halt:'||source)`, p.ID, from))
	})
}

// Reconcile the entire set, including disappearances. Keep terminal evidence
// until it changes; an uncertain write can only be advanced by reconciliation.
func SyncIntents(tx *sql.Tx, source string, ready []plugin.Observation, now time.Time) error {
	by := map[string][]plugin.Observation{}
	for _, o := range ready {
		by[o.Model] = append(by[o.Model], o)
	}
	ids := slices.Sorted(maps.Keys(by))
	rawIDs := string(plugin.JSON(ids))
	if len(ids) == 0 {
		rawIDs = "[]"
	}
	if _, e := tx.Exec(`UPDATE proposals SET status='stale' WHERE source=? AND intent_id IS NOT NULL AND status IN ('draft','planned','pending_approval') AND model NOT IN (SELECT value FROM json_each(?))`, source, rawIDs); e != nil {
		return e
	}
	if _, e := tx.Exec(`UPDATE change_intents SET state='inactive' WHERE source=? AND state IN ('queued','stale','expired','retry_wait','withdrawn','deferred') AND model NOT IN (SELECT value FROM json_each(?))`, source, rawIDs); e != nil {
		return e
	}
	for _, id := range ids {
		list := by[id]
		slices.SortFunc(list, func(a, b plugin.Observation) int { return strings.Compare(a.SKU, b.SKU) })
		raw := plugin.JSON(list)
		fp := plugin.Hash(raw)
		if _, e := tx.Exec(`UPDATE proposals SET status='stale' WHERE source=? AND model=? AND status IN ('draft','planned','pending_approval') AND intent_id IN (SELECT id FROM change_intents WHERE fingerprint<>?)`, source, id, fp); e != nil {
			return e
		}
		_, e := tx.Exec(`INSERT INTO change_intents(source,model,fingerprint,observations,state,queued_at) VALUES(?,?,?,?,'queued',?)
  ON CONFLICT(source,model) DO UPDATE SET fingerprint=excluded.fingerprint,observations=excluded.observations,state='queued',queued_at=excluded.queued_at,due=0,attempts=0,reason=NULL
  WHERE state NOT IN ('approved','applying','apply_unknown','applied','rolled_back')
    AND ((state NOT IN ('quarantined_financial','deferred') AND (fingerprint<>excluded.fingerprint OR state='inactive' OR (state='blocked_policy' AND due>0 AND due<=?)))
      OR (state='quarantined_financial' AND fingerprint<>excluded.fingerprint)
      OR (state='deferred' AND (fingerprint<>excluded.fingerprint OR (due>0 AND due<=?))))`, source, id, fp, raw, now.Unix(), now.Unix(), now.Unix())
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Store) Next(ctx context.Context, domain string) (i Intent, e error) {
	var raw []byte
	e = s.QueryRowContext(ctx, `SELECT id,model,observations FROM change_intents WHERE source=? AND state IN ('queued','stale','expired','retry_wait') AND due<=unixepoch()
 AND NOT EXISTS(SELECT 1 FROM proposals WHERE source=? AND status IN ('draft','planned','pending_approval','approved','applying','apply_unknown','applied'))
 AND NOT EXISTS(SELECT 1 FROM meta WHERE key='halt:'||?) ORDER BY queued_at,state IN ('expired','stale'),model,id LIMIT 1`, domain, domain, domain).Scan(&i.ID, &i.Model, &raw)
	if e == nil {
		e = json.Unmarshal(raw, &i.Obs)
		if e == nil && len(i.Obs) == 0 {
			e = Conflict
		}
	}
	return
}
func (s *Store) Retry(id int64, reason string) error {
	return one(s.Exec(`UPDATE change_intents SET state='retry_wait',reason=?,due=unixepoch()+min(1800,15*(1 << min(7,attempts))),attempts=attempts+1 WHERE id=? AND state IN ('queued','retry_wait','expired','stale')`, reason, id))
}
func (s *Store) Defer(id int64, reason string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return one(s.Exec(`UPDATE change_intents SET state='deferred',reason=?,due=unixepoch()+? WHERE id=? AND state IN ('queued','retry_wait','expired','stale')`, reason, int64(ttl.Seconds()), id))
}

func (s *Store) PriorDelist(ctx context.Context, model string, c *plugin.MainCatalog) error {
	var reg struct {
		Models []struct {
			ID string
			At string `json:"delisted_at"`
		}
	}
	if e := json.Unmarshal(c.Registry, &reg); e != nil {
		return e
	}
	for _, m := range reg.Models {
		if m.ID == model && m.At != "" {
			var body []byte
			e := s.QueryRowContext(ctx, "SELECT payload FROM delist_proofs WHERE model=? AND delisted_at=?", model, m.At).Scan(&body)
			if errors.Is(e, sql.ErrNoRows) {
				return nil
			}
			c.PriorDelist = body
			return e
		}
	}
	return nil
}

type Attempt struct {
	P       plugin.Proposal
	V       plugin.Plan
	State   string
	Expired bool
}

func readAttempt(row interface{ Scan(...any) error }) (a Attempt, e error) {
	var b, q []byte
	e = row.Scan(&b, &q, &a.State, &a.Expired)
	if e == nil {
		e = json.Unmarshal(b, &a.P)
	}
	if e == nil {
		e = json.Unmarshal(q, &a.V)
	}
	return
}
func (s *Store) Lookup(ctx context.Context, plan string) (Attempt, error) {
	return readAttempt(s.QueryRowContext(ctx, "SELECT body,plan,status,expires<=unixepoch() FROM proposals WHERE plan_id=?", plan))
}
func (s *Store) Outstanding(ctx context.Context) ([]Attempt, error) {
	rows, e := s.QueryContext(ctx, `SELECT body,plan,status,expires<=unixepoch() FROM proposals WHERE status IN ('approved','applying','apply_unknown','applied') ORDER BY rowid`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var all []Attempt
	for rows.Next() {
		a, e := readAttempt(rows)
		if e != nil {
			return nil, e
		}
		all = append(all, a)
	}
	return all, rows.Err()
}

func (s *Store) QueueCard(id, plan string, snapshot []byte) error {
	return s.Transaction(func(tx *sql.Tx) error {
		if e := one(tx.Exec(`UPDATE proposals SET status='pending_approval',batch_id=NULL,body=json_remove(body,'$.BatchID') WHERE id=? AND plan_id=? AND status='planned' AND expires>unixepoch()`, id, plan)); e != nil {
			return e
		}
		_, e := tx.Exec(`INSERT INTO notification_outbox(plan_id,card_snapshot) VALUES(?,?)`, plan, snapshot)
		return e
	})
}
func (s *Store) Snapshot(ctx context.Context, plan string) ([]byte, error) {
	var raw []byte
	e := s.QueryRowContext(ctx, "SELECT card_snapshot FROM notification_outbox WHERE plan_id=?", plan).Scan(&raw)
	return raw, e
}
func (s *Store) Outbox(ctx context.Context) (string, []byte, error) {
	var id string
	var raw []byte
	e := s.QueryRowContext(ctx, `SELECT o.plan_id,o.card_snapshot FROM notification_outbox o JOIN proposals p ON p.plan_id=o.plan_id WHERE o.sent=0 AND o.status='pending_approval' AND p.expires>unixepoch() AND o.due<=unixepoch() ORDER BY o.rowid LIMIT 1`).Scan(&id, &raw)
	if errors.Is(e, sql.ErrNoRows) {
		e = s.QueryRowContext(ctx, `SELECT id,snapshot FROM approval_batches WHERE sent=0 AND expires>unixepoch() AND due<=unixepoch() AND EXISTS(SELECT 1 FROM batch_items WHERE batch_id=approval_batches.id AND state='pending') ORDER BY rowid LIMIT 1`).Scan(&id, &raw)
	}
	return id, raw, e
}
func (s *Store) Delivered(plan, msg string, ok bool) error {
	return s.Transaction(func(tx *sql.Tx) error {
		var err error
		if strings.HasPrefix(plan, "batch_") {
			err = one(tx.Exec(`UPDATE approval_batches SET sent=?,message_id=?,due=unixepoch()+min(900,10*(1 << min(7,attempts))),attempts=attempts+1 WHERE id=? AND sent=0`, ok, msg, plan))
		} else {
			err = one(tx.Exec(`UPDATE notification_outbox SET sent=?,message_id=?,due=unixepoch()+min(900,10*(1 << min(7,attempts))),attempts=attempts+1 WHERE plan_id=? AND sent=0`, ok, msg, plan))
		}
		if err != nil || !ok {
			return err
		}
		// Persist one notification per archive epoch atomically with delivery.
		// A failed send remains retryable; expiry/rejection never prompts again.
		_, err = tx.Exec(`INSERT OR IGNORE INTO meta(key,value)
 SELECT 'archive-notified:'||json_extract(CAST(body AS TEXT),'$.Observations[0].CleanupKey'),id FROM proposals
 WHERE source='video.cc' AND (plan_id=? OR batch_id=?) AND json_valid(CAST(body AS TEXT)) AND json_extract(CAST(body AS TEXT),'$.Action') IN ('cleanup_tiers','archive_model')`, plan, plan)
		return err
	})
}
func (s *Store) Metrics(ctx context.Context) map[string]any {
	var queue, outbox int
	stats := s.Stats()
	if s.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM change_intents WHERE state IN ('queued','retry_wait','apply_unknown','pending_approval','stale','expired')),(SELECT count(*) FROM notification_outbox WHERE sent=0 AND status='pending_approval')+(SELECT count(*) FROM approval_batches WHERE sent=0 AND expires>unixepoch())`).Scan(&queue, &outbox) != nil {
		return nil
	}
	return map[string]any{"queue": queue, "outbox": outbox, "wait_ms": stats.WaitDuration.Milliseconds(), "wait_count": stats.WaitCount, "last_transaction_us": s.lastTx.Load()}
}
