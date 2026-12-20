-- The single-card uniqueness fence remains for legacy and standalone cards.
DROP INDEX IF EXISTS executable_plan;
ALTER TABLE proposals ADD COLUMN batch_id TEXT;
CREATE UNIQUE INDEX executable_plan ON proposals(source) WHERE status='pending_approval' AND batch_id IS NULL;
CREATE TABLE approval_batches(
 id TEXT PRIMARY KEY, digest TEXT NOT NULL, expires INTEGER NOT NULL, attention BLOB NOT NULL,
 snapshot BLOB NOT NULL, message_id TEXT, sent INTEGER NOT NULL DEFAULT 0,
 attempts INTEGER NOT NULL DEFAULT 0,due INTEGER NOT NULL DEFAULT 0,
 receipt_sent INTEGER NOT NULL DEFAULT 0,receipt_due INTEGER NOT NULL DEFAULT 0);
CREATE TABLE batch_items(
 batch_id TEXT NOT NULL REFERENCES approval_batches(id), position INTEGER NOT NULL,
 proposal_id TEXT NOT NULL UNIQUE REFERENCES proposals(id),intent_id INTEGER NOT NULL REFERENCES change_intents(id),
 model TEXT NOT NULL,kind TEXT NOT NULL,diff_summary TEXT NOT NULL,
 expected_spec_hash TEXT NOT NULL,expected_tariff_hash TEXT NOT NULL,
 proposal_payload BLOB NOT NULL, frozen_plan BLOB NOT NULL,
 state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','approved','rejected','applying','verified','failed')),
 PRIMARY KEY(batch_id,position), UNIQUE(batch_id,model));
CREATE TABLE batch_events(event_id TEXT PRIMARY KEY,batch_id TEXT NOT NULL REFERENCES approval_batches(id));
CREATE TRIGGER batch_transition AFTER UPDATE OF status ON proposals WHEN NEW.batch_id IS NOT NULL BEGIN
 UPDATE batch_items SET state=CASE NEW.status WHEN 'pending_approval' THEN 'pending' WHEN 'approved' THEN 'approved'
 WHEN 'rejected' THEN 'rejected' WHEN 'verified' THEN 'verified' WHEN 'applying' THEN 'applying'
 WHEN 'applied' THEN 'applying' WHEN 'apply_unknown' THEN 'applying' ELSE 'failed' END WHERE proposal_id=NEW.id;
END;
PRAGMA user_version=3;
