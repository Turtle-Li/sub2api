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

// Mark a planned or approved proposal as applying under the transaction lock.
func (s *Store) BeginApply(p plugin.Proposal, from string) error {
	if len(p.Observations) == 0 || from != "approved" && from != "planned" {
		return Conflict
	}
	return s.Transaction(func(tx *sql.Tx) error {
		return one(tx.Exec(`UPDATE proposals SET status='applying' WHERE id=? AND status=? AND expires>unixepoch() AND NOT EXISTS(SELECT 1 FROM meta WHERE key='halt:'||source)`, p.ID, from))
	})
}

func intentFingerprint(list []plugin.Observation) string {
	facts := make([][]any, 0, len(list))
	for _, o := range list {
		facts = append(facts, []any{o.Model, o.SKU, o.Tier, o.Costs, o.Previous, o.Capability, o.Policy, o.Presence, o.Risk,
			o.ReenableSKU, o.RestoreRes, o.ShrinkRes, o.CleanupKey, o.PriceSpike, o.Missing, o.Internal, o.Restore, o.Repair,
			o.Structural, o.Unavailable, o.NoVideo, o.Issue, o.ModelHasRawL3, o.ModelRawL3Issue})
	}
	return plugin.Hash(plugin.JSON(facts))
}

func backoffKey(source, model string) string { return "ai-backoff:" + source + ":" + model }

// Reconcile the entire set, including disappearances. Keep terminal evidence
// until it changes; an uncertain write can only be advanced by reconciliation.
type IntentSyncOptions struct {
	AuditOnly bool
	Current   []plugin.Observation
}

func SyncIntents(tx *sql.Tx, source string, ready []plugin.Observation, now time.Time, opts ...IntentSyncOptions) error {
	var opt IntentSyncOptions
	if len(opts) > 0 && source == "video.cc" {
		opt = opts[0]
	}
	by := map[string][]plugin.Observation{}
	for _, o := range ready {
		by[o.Model] = append(by[o.Model], o)
	}
	if len(opt.Current) > 0 {
		if err := retainAuditIntents(tx, by, opt.Current); err != nil {
			return err
		}
	}
	ids := slices.Sorted(maps.Keys(by))
	if !opt.AuditOnly {
		rawIDs := string(plugin.JSON(ids))
		if len(ids) == 0 {
			rawIDs = "[]"
		}
		if _, e := tx.Exec(`UPDATE proposals SET status='stale' WHERE source=? AND intent_id IS NOT NULL AND status IN ('draft','planned','pending_approval') AND model NOT IN (SELECT value FROM json_each(?))`, source, rawIDs); e != nil {
			return e
		}
		if _, e := tx.Exec(`UPDATE change_intents SET state='inactive' WHERE source=? AND (state IN ('queued','stale','expired','retry_wait','withdrawn') OR (state='deferred' AND due>0 AND due<=?)) AND model NOT IN (SELECT value FROM json_each(?))`, source, now.Unix(), rawIDs); e != nil {
			return e
		}
	}

	for _, id := range ids {
		list := by[id]
		if opt.AuditOnly {
			// Never replace an approval already sent for this model.
			var pending bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM proposals WHERE source=? AND model=? AND status IN ('draft','planned','pending_approval','approved','applying','apply_unknown','applied'))", source, id).Scan(&pending); err != nil {
				return err
			}
			if pending {
				continue
			}
		}
		slices.SortFunc(list, func(a, b plugin.Observation) int { return strings.Compare(a.SKU, b.SKU) })
		raw := plugin.JSON(list)
		fp := intentFingerprint(list)
		if _, e := tx.Exec(`DELETE FROM meta WHERE key=? AND json_extract(value,'$.fp')<>?`, backoffKey(source, id), fp); e != nil {
			return e
		}
		if _, e := tx.Exec(`UPDATE proposals SET status='stale' WHERE source=? AND model=? AND status IN ('draft','planned','pending_approval') AND intent_id IN (SELECT id FROM change_intents WHERE fingerprint<>?)`, source, id, fp); e != nil {
			return e
		}
		// Keep current audit evidence without waking an unchanged held intent.
		if _, e := tx.Exec(`UPDATE change_intents SET observations=? WHERE source=? AND model=? AND fingerprint=? AND observations<>?`, raw, source, id, fp, raw); e != nil {
			return e
		}
		_, e := tx.Exec(`INSERT INTO change_intents(source,model,fingerprint,observations,state,queued_at) VALUES(?,?,?,?,'queued',?)
  ON CONFLICT(source,model) DO UPDATE SET fingerprint=excluded.fingerprint,observations=excluded.observations,state='queued',queued_at=excluded.queued_at,due=0,attempts=0,reason=NULL
  WHERE state NOT IN ('approved','applying','apply_unknown','applied','rolled_back')
    AND (fingerprint<>excluded.fingerprint OR state='inactive'
      OR (state IN ('blocked_policy','deferred') AND due>0 AND due<=?))`, source, id, fp, raw, now.Unix(), now.Unix())
		if e != nil {
			return e
		}
	}
	return nil
}

// A routine poll only selects stable *changes*. Keep daily price approvals
// and cooldown deferrals while the full model evidence is unchanged.
func retainAuditIntents(tx *sql.Tx, by map[string][]plugin.Observation, current []plugin.Observation) error {
	hashes := map[string]string{}
	for _, o := range current {
		hashes[o.Model] = o.SnapshotHash
	}
	rows, err := tx.Query(`SELECT model,observations FROM change_intents WHERE source='video.cc'
 AND state IN ('queued','deferred','retry_wait','planned','pending_approval')
 AND instr(json_extract(CAST(observations AS TEXT),'$[0].Policy'),?)=1`, plugin.DailyPriceAuditPolicy)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var model string
		var raw []byte
		if err := rows.Scan(&model, &raw); err != nil {
			return err
		}
		var list []plugin.Observation
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		if len(list) > 0 && hashes[model] != "" && hashes[model] == list[0].SnapshotHash {
			by[model] = list
		}
	}
	return rows.Err()
}

// backoffAI runs after publication_transition has set the default one-hour due.
// Keep one counter per source/model; SyncIntents discards it on semantic change.
func backoffAI(tx *sql.Tx, id int64) error {
	var source, model, fp string
	if err := tx.QueryRow(`SELECT source,model,fingerprint FROM change_intents WHERE id=? AND state='blocked_policy'`, id).Scan(&source, &model, &fp); err != nil {
		return err
	}
	var failures int
	err := tx.QueryRow(`INSERT INTO meta(key,value) VALUES(?,json_object('fp',?,'failures',1))
 ON CONFLICT(key) DO UPDATE SET value=json_object('fp',?, 'failures',CASE WHEN json_extract(value,'$.fp')=? THEN json_extract(value,'$.failures')+1 ELSE 1 END)
 RETURNING json_extract(value,'$.failures')`, backoffKey(source, model), fp, fp, fp).Scan(&failures)
	if err != nil {
		return err
	}
	hours := [...]int{1, 4, 12, 24}
	return one(tx.Exec(`UPDATE change_intents SET due=unixepoch()+? WHERE id=? AND state='blocked_policy'`, 3600*hours[min(failures, len(hours))-1], id))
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
func (s *Store) HoldDeferred(id int64, reason string) error {
	return one(s.Exec(`UPDATE change_intents SET state='deferred',reason=?,due=0 WHERE id=? AND state IN ('queued','retry_wait','expired','stale')`, reason, id))
}

func (s *Store) Defer(id int64, reason string, ttl time.Duration) error {
	return s.Transaction(func(tx *sql.Tx) error { return deferIntent(tx, id, reason, ttl) })
}

func deferIntent(tx *sql.Tx, id int64, reason string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return one(tx.Exec(`UPDATE change_intents SET state='deferred',reason=?,due=unixepoch()+? WHERE id=? AND state IN ('queued','retry_wait','expired','stale')`, reason, int64(ttl.Seconds()), id))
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

func (s *Store) QueueCard(id, plan string, snapshot []byte, alertIDs ...string) error {
	return s.Transaction(func(tx *sql.Tx) error {
		if e := one(tx.Exec(`UPDATE proposals SET status='pending_approval',batch_id=NULL,body=json_remove(body,'$.BatchID') WHERE id=? AND plan_id=? AND status='planned' AND expires>unixepoch()`, id, plan)); e != nil {
			return e
		}
		_, e := tx.Exec(`INSERT INTO notification_outbox(plan_id,card_snapshot) VALUES(?,?)`, plan, snapshot)
		if e != nil {
			return e
		}
		return bindAlerts(tx, plan, alertIDs)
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
		if err = acknowledgeAlerts(tx, plan, nil); err != nil {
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
