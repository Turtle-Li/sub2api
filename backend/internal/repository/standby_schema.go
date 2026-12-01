package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

func prepareRuntimeSchema(ctx context.Context, db *sql.DB, files fs.FS, restricted bool) error {
	if restricted {
		return verifyStandbySchema(ctx, db, files)
	}
	return applyMigrationsFS(ctx, db, files)
}

// A restricted secondary never initializes or upgrades the shared ledger. Check
// the same trimmed SQL bytes as the primary, but require an exact set in both
// directions: a newer database is not evidence this binary is compatible.
func verifyStandbySchema(ctx context.Context, db *sql.DB, files fs.FS) (retErr error) {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return fmt.Errorf("standby: list embedded migrations: %w", err)
	}
	want := make(map[string]string, len(names))
	for _, name := range names {
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("standby: read migration %s: %w", name, err)
		}
		if text := strings.TrimSpace(string(body)); text != "" {
			sum := sha256.Sum256([]byte(text))
			want[name] = hex.EncodeToString(sum[:])
		}
	}
	if len(want) == 0 {
		return errors.New("standby: empty embedded migration manifest")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return fmt.Errorf("standby: begin schema check: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var atlas bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM public.atlas_schema_revisions)`).Scan(&atlas); err != nil {
		return fmt.Errorf("standby: read shared Atlas baseline: %w", err)
	}
	if !atlas {
		return errors.New("standby: shared Atlas baseline missing; wait for the primary")
	}
	rows, err := tx.QueryContext(ctx, `SELECT filename, checksum FROM public.schema_migrations`)
	if err != nil {
		return fmt.Errorf("standby: read shared migration manifest: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("standby: close shared migration manifest: %w", closeErr))
		}
	}()
	for rows.Next() {
		var name, sum string
		if err := rows.Scan(&name, &sum); err != nil {
			return fmt.Errorf("standby: read migration: %w", err)
		}
		if expected, ok := want[name]; !ok || expected != sum {
			return errors.New("standby: shared migration not in exact release manifest")
		}
		delete(want, name)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("standby: incomplete migration snapshot: %w", err)
	}
	if len(want) != 0 {
		return fmt.Errorf("standby: %d release migrations missing from shared database", len(want))
	}
	return tx.Commit()
}
