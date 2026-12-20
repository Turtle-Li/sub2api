CREATE TABLE IF NOT EXISTS change_intents(
 id INTEGER PRIMARY KEY, source TEXT NOT NULL, model TEXT NOT NULL, fingerprint TEXT NOT NULL,
 observations BLOB NOT NULL, state TEXT NOT NULL, queued_at INTEGER NOT NULL,
 attempts INTEGER NOT NULL DEFAULT 0, due INTEGER NOT NULL DEFAULT 0, reason TEXT, UNIQUE(source,model));
CREATE INDEX IF NOT EXISTS runnable_intents ON change_intents(source,state,due,queued_at,model);
CREATE TABLE IF NOT EXISTS notification_outbox(
 plan_id TEXT PRIMARY KEY REFERENCES proposals(plan_id),card_snapshot BLOB NOT NULL,message_id TEXT,
 status TEXT NOT NULL DEFAULT 'pending_approval', sent INTEGER NOT NULL DEFAULT 0,
 due INTEGER NOT NULL DEFAULT 0, attempts INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS incidents(incident_key TEXT PRIMARY KEY,evidence_hash TEXT NOT NULL,opened_at INTEGER,last_notified_at INTEGER,resolved_at INTEGER);
CREATE TABLE IF NOT EXISTS delist_proofs(model TEXT PRIMARY KEY,delisted_at TEXT NOT NULL,payload BLOB NOT NULL);
-- The previous publisher could write directly from planned, and recorded
-- timeouts as quarantined. Reconcile these keys before admitting new work.
UPDATE proposals SET status='apply_unknown' WHERE status IN ('planned','quarantined') AND plan_id IS NOT NULL AND plan IS NOT NULL;
UPDATE proposals SET status='expired' WHERE status IN ('draft','planned');
-- Legacy cards have neither a complete evidence fingerprint nor an outbox.
UPDATE proposals SET status='stale' WHERE status='pending_approval';
CREATE UNIQUE INDEX IF NOT EXISTS active_proposal ON proposals(source,model)
 WHERE status IN ('draft','planned','pending_approval','approved','applying','apply_unknown','applied');
CREATE UNIQUE INDEX IF NOT EXISTS executable_plan ON proposals(source) WHERE status='pending_approval';
UPDATE daily_models AS d SET proposal_id=(SELECT id FROM proposals p WHERE p.source=d.source AND p.model=d.model AND date(p.created,'unixepoch')=d.day ORDER BY p.rowid DESC LIMIT 1);
UPDATE daily_models SET state=CASE (SELECT status FROM proposals WHERE id=proposal_id)
 WHEN 'pending_approval' THEN 'reserved' WHEN 'approved' THEN 'uncertain' WHEN 'applied' THEN 'uncertain'
 WHEN 'apply_unknown' THEN 'uncertain' WHEN 'quarantined' THEN 'released' WHEN 'expired' THEN 'released' WHEN 'rejected' THEN 'released' WHEN 'stale' THEN 'released' WHEN 'rolled_back' THEN 'released' ELSE 'committed' END;
CREATE TRIGGER IF NOT EXISTS publication_transition AFTER UPDATE OF status ON proposals WHEN NEW.status<>OLD.status BEGIN
 UPDATE daily_models SET state=CASE NEW.status WHEN 'verified' THEN 'committed'
 WHEN 'applying' THEN 'uncertain' WHEN 'apply_unknown' THEN 'uncertain' WHEN 'applied' THEN 'uncertain'
 WHEN 'quarantined_financial' THEN CASE WHEN state='uncertain' THEN state ELSE 'released' END
 WHEN 'planned' THEN state WHEN 'pending_approval' THEN state WHEN 'approved' THEN state ELSE 'released' END WHERE proposal_id=NEW.id AND state!='released';
 UPDATE change_intents SET state=NEW.status,reason=NEW.failure,
 queued_at=CASE WHEN NEW.status IN ('stale','expired') THEN unixepoch() ELSE queued_at END,
 due=CASE WHEN NEW.status='retry_wait' OR (NEW.status='stale' AND attempts>0) THEN unixepoch()+min(1800,15*(1 << min(7,attempts))) WHEN NEW.status='blocked_policy' THEN unixepoch()+3600 ELSE 0 END,
 attempts=CASE WHEN NEW.status IN ('retry_wait','stale') THEN attempts+1 ELSE attempts END WHERE id=NEW.intent_id;
 UPDATE notification_outbox SET status=NEW.status WHERE plan_id=NEW.plan_id;
 UPDATE sku_stability_state SET streak=0,first_stable=0,last_seen=0
 WHERE NEW.status='withdrawn' AND source=NEW.source AND sku='missing:'||NEW.model;
END;
PRAGMA user_version=2;
