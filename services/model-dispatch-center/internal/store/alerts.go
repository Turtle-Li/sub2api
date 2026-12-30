package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

// Enqueue before sending. An evidence change replaces the pending message
// and its ID, so a late receipt can never acknowledge newer evidence.
func (s *Store) QueueAlert(key, evidence, body string) (string, error) {
	var id string
	err := s.Transaction(func(tx *sql.Tx) error {
		if key != "" {
			r, err := tx.Exec(`INSERT INTO incidents(incident_key,evidence_hash,opened_at) VALUES(?,?,unixepoch())
ON CONFLICT(incident_key) DO UPDATE SET evidence_hash=excluded.evidence_hash,opened_at=unixepoch(),last_notified_at=NULL,resolved_at=NULL
WHERE resolved_at IS NOT NULL OR evidence_hash<>excluded.evidence_hash OR last_notified_at<=unixepoch()-86400`, key, evidence)
			if err != nil {
				return err
			}
			if n, err := r.RowsAffected(); err != nil || n == 0 {
				return err
			}
		}
		id = plugin.ID()
		// A round may still be assembling its approval card. Unbound rows
		// become retryable after the grace period if the process exits.
		return insertAlert(tx, id, key, body, 30)
	})
	return id, err
}

// QueueSampleAlert commits the notification with the freeze and byte offset.
func QueueSampleAlert(tx *sql.Tx, body string) error {
	return insertAlert(tx, plugin.ID(), "", body, 0)
}

func insertAlert(tx *sql.Tx, id, key, body string, graceSeconds int) error {
	_, err := tx.Exec(`INSERT OR REPLACE INTO pending_alerts(id,incident_key,body,due) VALUES(?,NULLIF(?,''),?,unixepoch()+?)`, id, key, body, graceSeconds)
	return err
}

// Record the report, outbox entry and repair intents in a single commit.
// A failed audit can retry without consuming its date or manual trigger.
func (s *Store) RecordDailyAudit(date, summary string, forced bool, obs []plugin.Observation, now time.Time) (string, error) {
	id := plugin.ID()
	err := s.Transaction(func(tx *sql.Tx) error {
		if err := SyncIntents(tx, "video.cc", obs, now, IntentSyncOptions{AuditOnly: true}); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO meta VALUES('daily_price_audit:last_date',?),('daily_price_audit:last_summary',?)", date, summary); err != nil {
			return err
		}
		if forced {
			if _, err := tx.Exec("DELETE FROM meta WHERE key='daily_price_audit:force' AND value='1'"); err != nil {
				return err
			}
		}
		return insertAlert(tx, id, "", summary, 30)
	})
	return id, err
}

func (s *Store) OpenIncidentsByPrefix(prefix string) ([]string, error) {
	rows, err := s.Query("SELECT incident_key FROM incidents WHERE resolved_at IS NULL AND instr(incident_key, ?) = 1 ORDER BY incident_key", prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (s *Store) ResolveIncident(key string) (bool, error) {
	var changed bool
	err := s.Transaction(func(tx *sql.Tx) error {
		r, err := tx.Exec("UPDATE incidents SET resolved_at=unixepoch() WHERE incident_key=? AND resolved_at IS NULL", key)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		changed = n > 0
		_, err = tx.Exec("DELETE FROM pending_alerts WHERE incident_key=?", key)
		return err
	})
	return changed, err
}

func bindAlerts(tx *sql.Tx, plan string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.Exec("UPDATE pending_alerts SET card_id=? WHERE id IN (SELECT value FROM json_each(?))", plan, string(plugin.JSON(ids)))
	return err
}

func acknowledgeAlerts(tx *sql.Tx, card string, ids []string) error {
	const match = ` WHERE card_id=? OR id IN (SELECT value FROM json_each(?))`
	args := []any{card, string(plugin.JSON(ids))}
	if _, err := tx.Exec("UPDATE incidents SET last_notified_at=unixepoch() WHERE incident_key IN (SELECT incident_key FROM pending_alerts"+match+")", args...); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM pending_alerts"+match, args...)
	return err
}

func (s *Store) AlertResult(ids []string, delivered bool) error {
	if len(ids) == 0 {
		return nil
	}
	if delivered {
		return s.Transaction(func(tx *sql.Tx) error { return acknowledgeAlerts(tx, "", ids) })
	}
	_, err := s.Exec(`UPDATE pending_alerts SET due=unixepoch()+min(900,10*(1 << min(7,attempts))),attempts=attempts+1 WHERE id IN (SELECT value FROM json_each(?))`, string(plugin.JSON(ids)))
	return err
}

// A live approval outbox owns its alerts. After expiry or withdrawal they
// fall back to text instead of being lost along with the stale card.
func (s *Store) DueAlerts(ctx context.Context) (ids, bodies []string, err error) {
	rows, err := s.QueryContext(ctx, `SELECT id, body FROM pending_alerts a WHERE due<=unixepoch()
 AND NOT EXISTS(SELECT 1 FROM notification_outbox o JOIN proposals p ON p.plan_id=o.plan_id WHERE o.plan_id=a.card_id AND o.sent=0 AND o.status='pending_approval' AND p.expires>unixepoch())
 AND NOT EXISTS(SELECT 1 FROM approval_batches b WHERE b.id=a.card_id AND b.sent=0 AND b.expires>unixepoch() AND EXISTS(SELECT 1 FROM batch_items WHERE batch_id=b.id AND state='pending'))
 ORDER BY due,rowid LIMIT 8`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, body string
		if err = rows.Scan(&id, &body); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		bodies = append(bodies, body)
	}
	return ids, bodies, rows.Err()
}
