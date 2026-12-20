package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestLegacyDatabaseUpgradeAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dispatch.db")
	old, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = old.Exec(schema + `
 INSERT INTO meta VALUES('site_instance_id','site');
 INSERT INTO proposals VALUES('p','video.cc','m','approved',unixepoch(),unixepoch()+60,'{"ID":"p"}','{"plan_id":"v"}','v');
 INSERT INTO approval_actions VALUES('nonce','p','who','approved',unixepoch());
 INSERT INTO proposals VALUES('q','video.cc','q','quarantined',unixepoch(),0,'{}',NULL,NULL);
 INSERT INTO proposals VALUES('lost','video.cc','x','quarantined',unixepoch(),0,'{"ID":"lost"}','{"plan_id":"lost-plan"}','lost-plan');
 INSERT INTO proposals VALUES('l1','video.cc','a','planned',unixepoch(),0,'{"ID":"l1"}','{"plan_id":"auto"}','auto');
 INSERT INTO proposals VALUES('legacy','video.cc','b','pending_approval',unixepoch(),unixepoch()+60,'{}','{}','old');
 INSERT INTO daily_models VALUES('video.cc',date('now'),'m');
 INSERT INTO sku_stability_state(source,sku,tier,fingerprint,streak,first_stable,last_seen,last_drop) VALUES('video.cc','x','m:720p','digest',6,101,9,123);
 INSERT INTO evidence_records VALUES('fixture','local','sha',1,'proof');
 INSERT INTO probe_budget_mirror VALUES('fact','p',1,'{}');
 INSERT INTO upstream_snapshots VALUES(9,'video.cc',2,'hash','[]');
 INSERT INTO shadow_reconcile_samples VALUES('sample','video.cc','m','1','1',1,0);`); e != nil {
		t.Fatal(e)
	}
	if e = old.Close(); e != nil {
		t.Fatal(e)
	}
	for range 3 {
		db, e := Open(path)
		if e != nil {
			t.Fatal(e)
		}
		var good bool
		if e = db.QueryRow(`SELECT (SELECT user_version FROM pragma_user_version)=2 AND NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check)
 AND (SELECT integrity_check FROM pragma_integrity_check)='ok' AND (SELECT value FROM meta WHERE key='site_instance_id')='site'
 AND EXISTS(SELECT 1 FROM sku_stability_state WHERE fingerprint='digest' AND streak=6 AND last_drop=123)
 AND EXISTS(SELECT 1 FROM approval_actions a JOIN proposals p ON p.id=a.proposal_id WHERE a.id='nonce' AND p.status='approved')
 AND EXISTS(SELECT 1 FROM proposals WHERE id='q' AND legacy_status='quarantined')
 AND (SELECT count(*) FROM proposals WHERE id IN ('l1','lost') AND status='apply_unknown')=2
 AND EXISTS(SELECT 1 FROM proposals WHERE id='legacy' AND legacy_status='pending_approval' AND status='stale')
 AND EXISTS(SELECT 1 FROM daily_models WHERE proposal_id='p' AND state='uncertain')
 AND EXISTS(SELECT 1 FROM upstream_snapshots WHERE id=9) AND EXISTS(SELECT 1 FROM evidence_records)
 AND EXISTS(SELECT 1 FROM probe_budget_mirror) AND EXISTS(SELECT 1 FROM shadow_reconcile_samples)`).Scan(&good); e != nil || !good {
			t.Fatal(e, good)
		}
		if e = db.Close(); e != nil {
			t.Fatal(e)
		}
	}
}

func TestT13T14QuotaAndOutbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	draft := func(id string) plugin.Proposal {
		p := plugin.Proposal{ID: id, Domain: "video.cc", Observations: []plugin.Observation{{Model: id, NewModel: true}}}
		must(db.Draft(p, now))
		return p
	}
	for _, id := range []string{"failed1", "failed2"} {
		draft(id)
		must(db.Move(id, "draft", "retry_wait"))
	}
	draft("third")
	must(db.Planned("third", plugin.Plan{ID: "v", Expires: now.Add(time.Minute)}))
	must(db.QueueCard("third", "v", []byte("snapshot")))
	must(db.Delivered("v", "", false))
	must(db.Close())
	db, e = Open(path)
	must(e)
	defer db.Close()
	if _, _, e = db.Outbox(t.Context()); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("no backoff", e)
	}
	_, e = db.Exec("UPDATE notification_outbox SET due=0")
	must(e)
	id, raw, e := db.Outbox(t.Context())
	if e != nil || id != "v" || string(raw) != "snapshot" {
		t.Fatal(id, e)
	}
	must(db.Delivered(id, "om_real_fixture", true))
	must(db.Expire(now.Add(time.Hour)))
	var good bool
	must(db.QueryRow(`SELECT (SELECT count(*) FROM daily_models WHERE state='released')=3 AND EXISTS(SELECT 1 FROM notification_outbox WHERE status='expired' AND message_id='om_real_fixture')`).Scan(&good))
	if !good {
		t.Fatal("lost message or quota")
	}
	p := draft("next")
	must(db.Planned(p.ID, plugin.Plan{ID: "p2", Expires: now.Add(time.Minute)}))
	must(db.QueueCard(p.ID, "p2", []byte("card")))
	must(db.Decide(p.ID, plugin.Approval{ID: "approved", At: now}, false))
	must(db.BeginApply(p, "approved"))
	must(db.Move(p.ID, "applying", "apply_unknown"))
	must(db.Expire(now.Add(time.Hour)))
	var state string
	must(db.QueryRow("SELECT state FROM daily_models WHERE model='next'").Scan(&state))
	if state != "uncertain" {
		t.Fatal(state)
	}
	must(db.Move(p.ID, "apply_unknown", "applied"))
	must(db.Verified(p, "r2", now))
	must(db.QueryRow("SELECT state FROM daily_models WHERE model='next'").Scan(&state))
	if state != "committed" {
		t.Fatal(state)
	}
}

func TestT30IntentOrderAndSuppression(t *testing.T) {
	db, e := Open(filepath.Join(t.TempDir(), "q.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	now := time.Now()
	feed := func(why string) {
		e := db.Transaction(func(tx *sql.Tx) error {
			return SyncIntents(tx, "video.cc", []plugin.Observation{{Model: "z", SKU: "sku"}, {Model: "a", SKU: "sku", Policy: why}}, now)
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	feed("p1")
	for _, want := range []string{"a", "z", "a"} {
		i, e := db.Next(t.Context(), "video.cc")
		if e != nil || i.Model != want {
			t.Fatal(i, e)
		}
		if want == "z" {
			feed("p2")
			continue
		}
		if _, e = db.Exec("UPDATE change_intents SET state='rejected' WHERE id=?", i.ID); e != nil {
			t.Fatal(e)
		}
		feed(i.Obs[0].Policy)
	}
}

func TestMidnightReservation(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "q.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	p := plugin.Proposal{ID: "p", Domain: "video.cc", Observations: []plugin.Observation{{Model: "new", NewModel: true}}}
	if err = db.Draft(p, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE daily_models SET day=date('now','-1 day')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Planned(p.ID, plugin.Plan{ID: "plan", Expires: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err = db.BeginApply(p, "planned"); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err = db.QueryRow(`SELECT count(*)=2 AND sum(state='released' AND day=date('now','-1 day'))=1 AND sum(state='uncertain' AND day=date('now'))=1 FROM daily_models`).Scan(&ok); err != nil || !ok {
		t.Fatal(err, ok)
	}
}
