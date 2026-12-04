package migrations

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var files embed.FS

const migrationLock int64 = 0x7375623265787401

func Apply(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS ext_schema_migrations (
  name text PRIMARY KEY,sha256 text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return err
	}
	for _, name := range names {
		sql, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(sql)
		hash := hex.EncodeToString(sum[:])
		var previous string
		err = tx.QueryRow(ctx, `SELECT sha256 FROM ext_schema_migrations WHERE name=$1`, name).Scan(&previous)
		switch {
		case err == nil:
			if hash != previous {
				return fmt.Errorf("migration %s checksum mismatch", name)
			}
		case errors.Is(err, pgx.ErrNoRows):
			if _, err = tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("migration %s: %w", name, err)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO ext_schema_migrations(name,sha256) VALUES($1,$2)`, name, hash); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return tx.Commit(ctx)
}
