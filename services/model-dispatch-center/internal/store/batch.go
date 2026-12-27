package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

// Read a bounded-in-time set before drafting. Later arrivals belong to the next poll.
func (s *Store) ReadyIntents(ctx context.Context, source string) ([]Intent, error) {
	rows, e := s.QueryContext(ctx, `SELECT id,model,observations FROM change_intents WHERE source=? AND state IN ('queued','stale','expired','retry_wait') AND due<=unixepoch()
 AND NOT EXISTS(SELECT 1 FROM proposals WHERE source=? AND status IN ('draft','planned','pending_approval','approved','applying','apply_unknown','applied'))
 AND NOT EXISTS(SELECT 1 FROM meta WHERE key='halt:'||?) ORDER BY queued_at,state IN ('expired','stale'),model,id`, source, source, source)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var result []Intent
	for rows.Next() {
		var i Intent
		var raw []byte
		if e = rows.Scan(&i.ID, &i.Model, &raw); e != nil {
			return nil, e
		}
		if json.Unmarshal(raw, &i.Obs) != nil || len(i.Obs) == 0 || i.Obs[0].Model != i.Model {
			return nil, Conflict
		}
		result = append(result, i)
	}
	return result, rows.Err()
}

type Batch struct {
	ID, Hash, Message string
	Expires           time.Time
	Attention         []string
	AlertIDs          []string `json:"-"`
	Items             []BatchItem
}
type BatchItem struct {
	P                      plugin.Proposal
	V                      plugin.Plan
	Tariff, State, Failure string
	Approval               plugin.Approval
}

func (b Batch) Digest() string {
	var facts []any
	for _, x := range b.Items {
		facts = append(facts, []any{x.P, x.V, x.Tariff})
	}
	return plugin.Hash(plugin.JSON([]any{b.ID, b.Expires.Unix(), facts}))
}

func (s *Store) QueueBatch(b Batch, snapshot []byte) error {
	if len(b.Items) < 2 || b.Hash != b.Digest() {
		return Conflict
	}
	return s.Transaction(func(tx *sql.Tx) error {
		if _, e := tx.Exec(`INSERT INTO approval_batches(id,digest,expires,attention,snapshot) VALUES(?,?,?,?,?)`, b.ID, b.Hash, b.Expires.Unix(), plugin.JSON(b.Attention), snapshot); e != nil {
			return e
		}
		if err := bindAlerts(tx, b.ID, b.AlertIDs); err != nil {
			return err
		}
		for i, x := range b.Items {
			p := x.P
			if _, e := tx.Exec(`INSERT INTO batch_items(batch_id,position,proposal_id,intent_id,model,kind,diff_summary,expected_spec_hash,expected_tariff_hash,proposal_payload,frozen_plan) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, b.ID, i, p.ID, p.IntentID, p.Observations[0].Model, p.Kind, p.Diff, x.V.SpecHash, x.Tariff, plugin.JSON(p), plugin.JSON(x.V)); e != nil {
				return e
			}
			if e := one(tx.Exec(`UPDATE proposals SET status='pending_approval',expires=min(expires,?) WHERE id=? AND batch_id=? AND plan_id=? AND status='planned' AND expires>unixepoch() AND ?>unixepoch()`, b.Expires.Unix(), p.ID, b.ID, x.V.ID, b.Expires.Unix())); e != nil {
				return e
			}
		}
		return nil
	})
}

func (s *Store) Batch(ctx context.Context, id string) (Batch, error) {
	var b Batch
	var ts int64
	var raw []byte
	e := s.QueryRowContext(ctx, `SELECT id,digest,expires,attention,coalesce(message_id,'') FROM approval_batches WHERE id=?`, id).Scan(&b.ID, &b.Hash, &ts, &raw, &b.Message)
	if e != nil {
		return b, e
	}
	b.Expires = time.Unix(ts, 0)
	if json.Unmarshal(raw, &b.Attention) != nil {
		return b, Conflict
	}
	rows, e := s.QueryContext(ctx, `SELECT i.proposal_payload,i.frozen_plan,i.expected_spec_hash,i.expected_tariff_hash,i.state,coalesce(p.failure,''),coalesce(a.id,''),coalesce(a.approver,''),coalesce(a.at,0),p.id,p.model FROM batch_items i JOIN proposals p ON p.id=i.proposal_id LEFT JOIN approval_actions a ON a.proposal_id=p.id WHERE i.batch_id=? ORDER BY position`, id)
	if e != nil {
		return b, e
	}
	defer rows.Close()
	for rows.Next() {
		var x BatchItem
		var body, plan []byte
		var spec, pid, model string
		var at int64
		if e = rows.Scan(&body, &plan, &spec, &x.Tariff, &x.State, &x.Failure, &x.Approval.ID, &x.Approval.Who, &at, &pid, &model); e != nil {
			return b, e
		}
		if json.Unmarshal(body, &x.P) != nil || json.Unmarshal(plan, &x.V) != nil || len(x.P.Observations) == 0 || x.P.Observations[0].Model != model || x.P.ID != pid || x.P.BatchID != id || x.V.SpecHash != spec {
			return b, Conflict
		}
		x.Approval.At = time.Unix(at, 0).UTC()
		x.Approval.Channel = "feishu"
		if x.State == "failed" && x.Failure == "" {
			x.Failure = "审批已过期或依据已变化"
		}
		b.Items = append(b.Items, x)
	}
	if e = rows.Err(); e != nil {
		return b, e
	}
	if b.Digest() != b.Hash {
		return b, Conflict
	}
	return b, nil
}

// The event nonce and all selected decisions commit or roll back together.
func (s *Store) DecideBatch(ctx context.Context, b Batch, selected string, reject bool, ref plugin.Approval, eventKey string) error {
	tx, e := s.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = one(tx.ExecContext(ctx, `INSERT OR IGNORE INTO batch_events(event_id,batch_id) SELECT ?,id FROM approval_batches WHERE id=? AND digest=? AND expires>unixepoch() AND NOT EXISTS(SELECT 1 FROM approval_actions WHERE id=?)`, ref.ID, b.ID, b.Hash, ref.ID)); e != nil {
		return e
	}
	state := "approved"
	if reject {
		state = "rejected"
	}
	n := 0
	for _, x := range b.Items {
		if x.State != "pending" || selected != "" && selected != x.P.ID {
			continue
		}
		n++
		if e = one(tx.ExecContext(ctx, `UPDATE proposals SET status=? WHERE id=? AND batch_id=? AND status='pending_approval' AND expires>unixepoch()`, state, x.P.ID, b.ID)); e != nil {
			return e
		}
		id := "act_" + plugin.Hash([]byte(eventKey+":"+x.P.Observations[0].Model))
		if e = one(tx.ExecContext(ctx, `INSERT OR IGNORE INTO approval_actions VALUES(?,?,?,?,?)`, id, x.P.ID, ref.Who, state, ref.At.Unix())); e != nil {
			return e
		}
	}
	if n == 0 {
		return Conflict
	}
	return tx.Commit()
}

// Only replace the executable attempt. The signed decision and its inputs stay frozen in batch_items.
func (s *Store) Replan(p plugin.Proposal, v plugin.Plan) error {
	return one(s.Exec(`UPDATE proposals SET body=?,plan=?,plan_id=?,expires=min(expires,?) WHERE id=? AND batch_id=? AND status='approved' AND expires>unixepoch()`, plugin.JSON(p), plugin.JSON(v), v.ID, v.Expires.Unix(), p.ID, p.BatchID))
}

func (s *Store) ActiveBatches(ctx context.Context) ([]string, error) {
	rows, e := s.QueryContext(ctx, `SELECT id FROM approval_batches b WHERE receipt_sent=0 AND receipt_due<=unixepoch()
 AND (EXISTS (SELECT 1 FROM batch_items WHERE batch_id=b.id AND state='approved')
      OR NOT EXISTS (SELECT 1 FROM batch_items WHERE batch_id=b.id AND state IN ('pending','applying')))
 ORDER BY rowid`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return nil, e
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
