package store

import (
	"path/filepath"
	"testing"
)

func TestDurableWAL(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dispatch center.db")
	db, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	for key, want := range map[string]string{"journal_mode": "wal", "synchronous": "1", "foreign_keys": "1", "busy_timeout": "5000"} {
		var v string
		if e = db.QueryRow("PRAGMA " + key).Scan(&v); e != nil || v != want {
			t.Fatal(key, v, e)
		}
	}
	if db.Anchor("real", "other") == nil || db.Anchor("real", "") != nil {
		t.Fatal("anchor")
	}
	db.Close()
	db, e = Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if db.Anchor("other", "") == nil {
		t.Fatal("changed identity")
	}
	if v, e := db.Meta("site_instance_id"); e != nil || v != "real" {
		t.Fatal(v, e)
	}
}
