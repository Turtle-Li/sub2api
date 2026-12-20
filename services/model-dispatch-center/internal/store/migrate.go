package store

import (
	"database/sql"
	_ "embed"
	"fmt"
)

//go:embed v2.sql
var v2 string

//go:embed v3.sql
var v3 string

// The original status CHECK is closed. Keep the old column for audit rather
// than copying/dropping the table referenced by approval_actions.
func migrate(db *sql.DB) error {
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var version int
	if e = tx.QueryRow("PRAGMA user_version").Scan(&version); e != nil {
		return e
	}
	if version > 3 {
		return fmt.Errorf("unsupported dispatch schema %d", version)
	}
	if version == 3 {
		return nil
	}
	if version < 2 {
		if e = migrateV2(tx); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(v3); e != nil {
		return e
	}
	return tx.Commit()
}
func migrateV2(tx *sql.Tx) error {
	var e error
	if _, e = tx.Exec(schema); e != nil {
		return e
	}
	has := func(table, col string) (bool, error) {
		var yes bool
		err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name=?)", table, col).Scan(&yes)
		return yes, err
	}
	old, e := has("proposals", "legacy_status")
	if e != nil {
		return e
	}
	if !old {
		if _, e = tx.Exec(`DROP INDEX IF EXISTS active_proposal;
 ALTER TABLE proposals RENAME COLUMN status TO legacy_status;
 ALTER TABLE proposals ADD COLUMN status TEXT NOT NULL DEFAULT 'draft';
 UPDATE proposals SET status=legacy_status;`); e != nil {
			return e
		}
	}
	for _, c := range [][3]string{{"daily_models", "state", "TEXT NOT NULL DEFAULT 'committed'"}, {"daily_models", "proposal_id", "TEXT"}, {"proposals", "intent_id", "INTEGER"}, {"proposals", "failure", "TEXT"}, {"sku_stability_state", "model", "TEXT"}, {"sku_stability_state", "presence_fingerprint", "TEXT"}, {"sku_stability_state", "economic_fingerprint", "TEXT"}, {"sku_stability_state", "capability_fingerprint", "TEXT"}, {"sku_stability_state", "policy_fingerprint", "TEXT"}} {
		ok, err := has(c[0], c[1])
		if err != nil {
			return err
		}
		if !ok {
			if _, e = tx.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c[0], c[1], c[2])); e != nil {
				return e
			}
		}
	}
	if _, e = tx.Exec(v2); e != nil {
		return e
	}
	return nil
}
