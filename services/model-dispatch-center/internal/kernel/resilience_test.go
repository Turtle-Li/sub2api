package kernel

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

type alertSink struct {
	Notify
	attempts int
}

func (s *alertSink) Alert(context.Context, string) error {
	s.attempts++
	if s.attempts <= 2 {
		return errors.New("offline")
	}
	return nil
}

func TestIncidentRetryUntilDelivered(t *testing.T) {
	for _, round := range []bool{true, false} {
		ctx := t.Context()
		site := newSite(t, "")
		path := filepath.Join(t.TempDir(), "db")
		k := site.kernel(path)
		sink := &alertSink{Notify: k.Notify}
		k.Notify = sink
		if round {
			ctx = context.WithValue(ctx, roundKey{}, &store.Batch{})
		}
		if err := k.incident(ctx, "key", "proof", "alert"); err != nil {
			t.Fatal(err)
		}
		if round && k.sendRound(ctx, k.Sources["video.cc"], collection(ctx)) == nil {
			t.Fatal("expected failure")
		}
		// Reopen against the same file, with no new observation to trigger a send.
		k = site.kernel(path)
		k.Notify = sink
		for i := 1; i <= 2; i++ {
			var last sql.NullInt64
			var attempts, due int
			err := k.DB.QueryRow("SELECT last_notified_at, attempts,due-unixepoch() FROM incidents JOIN pending_alerts USING(incident_key)").Scan(&last, &attempts, &due)
			if err != nil || last.Valid || attempts != i || due <= 0 || due > 10*i {
				t.Fatal(last, attempts, due, err)
			}
			if err := k.retryAlerts(ctx); err != nil || sink.attempts != i {
				t.Fatal("backoff", err, sink.attempts)
			}
			if _, err = k.DB.Exec("UPDATE pending_alerts SET due=0"); err != nil {
				t.Fatal(err)
			}
			if err = k.retryAlerts(ctx); (err != nil) != (i == 1) {
				t.Fatal(i, err)
			}
		}
		var last int64
		if err := k.DB.QueryRow("SELECT last_notified_at FROM incidents").Scan(&last); err != nil || last == 0 {
			t.Fatal(last, err)
		}
		if err := k.incident(t.Context(), "key", "proof", "alert"); err != nil || sink.attempts != 3 {
			t.Fatal(err, sink.attempts)
		}
		if err := k.incident(t.Context(), "key", "changed", "alert"); err != nil || sink.attempts != 4 {
			t.Fatal(err, sink.attempts)
		}
	}
}

func TestIncidentWaitsForApprovalReceipt(t *testing.T) {
	site := newSite(t, "outbox")
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	queueOne(t, k)
	ctx := context.WithValue(t.Context(), roundKey{}, &store.Batch{})
	if err := k.incident(ctx, "a", "b", "urgent"); err != nil {
		t.Fatal(err)
	}
	if err := k.drain(ctx, k.Sources["video.cc"]); err == nil {
		t.Fatal("expected failed card")
	}
	var last sql.NullInt64
	if err := k.DB.QueryRow("SELECT last_notified_at FROM incidents WHERE incident_key='a'").Scan(&last); err != nil || last.Valid {
		t.Fatal(last, err)
	}
	if _, err := k.DB.Exec("UPDATE pending_alerts SET due=0; UPDATE notification_outbox SET due=0"); err != nil {
		t.Fatal(err)
	}
	if err := k.retryAlerts(ctx); err != nil {
		t.Fatal(err)
	}
	if err := k.flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := k.DB.QueryRow("SELECT last_notified_at FROM incidents WHERE incident_key='a'").Scan(&last); err != nil || !last.Valid {
		t.Fatal(last, err)
	}
	site.mu.Lock()
	defer site.mu.Unlock()
	if len(site.alerts) != 0 || site.cards != 2 {
		t.Fatal(site.alerts, site.cards)
	}
}

func TestSamplesFreezeCommitsWithAlertAndCursor(t *testing.T) {
	k := newSite(t, "").kernel(filepath.Join(t.TempDir(), "db"))
	k.Samples = filepath.Join(t.TempDir(), "samples")
	sink := &alertSink{Notify: k.Notify}
	k.Notify = sink
	raw := plugin.JSON(Sample{"drift", "llm", "m", "10", "20"})
	if err := os.WriteFile(k.Samples, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := k.DB.Exec(`CREATE TRIGGER unavailable BEFORE INSERT ON pending_alerts BEGIN SELECT RAISE(ABORT,'busy'); END`); err != nil {
		t.Fatal(err)
	}
	if err := k.samples(t.Context()); err == nil {
		t.Fatal("missing queue failure")
	}
	if v, err := k.DB.Meta("shadow_samples_cursor"); err != nil || v != "" {
		t.Fatal(v, err)
	}
	if _, err := k.DB.Exec("DROP TRIGGER unavailable"); err != nil {
		t.Fatal(err)
	}
	if err := k.samples(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v, err := k.DB.Meta("freeze:llm"); err != nil || v != "l2" {
		t.Fatal(v, err)
	}
	if err := os.WriteFile(k.Samples, append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := k.samples(t.Context()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := k.DB.QueryRow("SELECT count(*) FROM pending_alerts WHERE attempts=1").Scan(&count); err != nil || count != 1 || sink.attempts != 1 {
		t.Fatal(count, err, sink.attempts)
	}
}

func TestSamplesIncrementalAndRotation(t *testing.T) {
	k := newSite(t, "").kernel(filepath.Join(t.TempDir(), "db"))
	k.Samples = filepath.Join(t.TempDir(), "samples")
	line := func(id string) string { return string(plugin.JSON(Sample{id, "llm", "m", "10", "10"})) + "\n" }
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(n int) {
		t.Helper()
		if err := k.samples(t.Context()); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := k.DB.QueryRow("SELECT count(*) FROM shadow_reconcile_samples").Scan(&count); err != nil || count != n {
			t.Fatal(count, n, err)
		}
	}
	write(k.Samples, line("first")+line("second"))
	check(2)
	if _, err := k.DB.Exec(`CREATE TRIGGER no_rescan BEFORE INSERT ON shadow_reconcile_samples WHEN NEW.id='first' BEGIN SELECT RAISE(ABORT,'rescanned'); END`); err != nil {
		t.Fatal(err)
	}
	check(2)
	f, err := os.OpenFile(k.Samples, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(line("third")); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	check(3)
	write(k.Samples, line("four"))
	check(4)
	write(k.Samples+".new", line("fifth")+line("sixth"))
	if err := os.Rename(k.Samples+".new", k.Samples); err != nil {
		t.Fatal(err)
	}
	check(6)
	write(k.Samples, line("seven")+line("eight"))
	check(8)
	write(k.Samples, line("nine")+"{")
	if err = k.samples(t.Context()); err == nil {
		t.Fatal("partial input accepted")
	}
	var count int
	if err = k.DB.QueryRow("SELECT count(*) FROM shadow_reconcile_samples WHERE id='nine'").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial commit", err, count)
	}
	write(k.Samples, line("nine")+line("ten"))
	check(10)
	if err = k.DB.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='idx_shadow_reconcile_source_at_clean'").Scan(&count); err != nil || count != 1 {
		t.Fatal("missing index", err)
	}
}
