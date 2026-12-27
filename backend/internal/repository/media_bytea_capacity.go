package repository

import (
	"context"
	"database/sql"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const mediaByteaLimit int64 = 1 << 30

// Resolve optional relations before referencing them: a missing relation aborts
// the whole transaction in PostgreSQL. Include the optional CC retry input too.
func mediaByteaUsage(ctx context.Context, q batchImageSQLExecutor) (int64, error) {
	var images, videos, retry bool
	err := q.QueryRowContext(ctx, `SELECT to_regclass('batch_image_result_checkpoints') IS NOT NULL,
        to_regclass('cc_video_jobs') IS NOT NULL,
        EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass('cc_video_jobs')
            AND attname='retry_payload' AND NOT attisdropped)`).Scan(&images, &videos, &retry)
	if err != nil {
		return 0, err
	}
	query := "SELECT 0::bigint"
	if images {
		query += " + (SELECT COALESCE(SUM(octet_length(payload)),0) FROM batch_image_result_checkpoints)"
	}
	if videos {
		query += " + (SELECT COALESCE(SUM(octet_length(delivery_bytes)),0)"
		if retry {
			query += " + COALESCE(SUM(octet_length(retry_payload)),0)"
		}
		query += " FROM cc_video_jobs)"
	}
	var used int64
	err = q.QueryRowContext(ctx, query).Scan(&used)
	return used, err
}

func checkMediaByteaCapacity(ctx context.Context, q batchImageSQLExecutor, incoming int64) error {
	used, err := mediaByteaUsage(ctx, q)
	if err != nil {
		return err
	}
	if incoming < 0 || used > mediaByteaLimit-incoming {
		return service.ErrMediaDBCapacityExceeded
	}
	return nil
}

// Take the transaction lock in a separate statement so READ COMMITTED obtains
// a fresh snapshot *after* the previous writer has committed. Hold to commit.
func lockMediaByteaCapacity(ctx context.Context, tx *sql.Tx, incoming int64) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('sub2api.media.bytea',0))"); err != nil {
		return err
	}
	return checkMediaByteaCapacity(ctx, tx, incoming)
}

func (r videoJobLedger) CheckMediaDBCapacity(ctx context.Context, incoming int64) error {
	return checkMediaByteaCapacity(ctx, r.db, incoming)
}

func (r videoJobLedger) writeCCBytes(ctx context.Context, data []byte, write func(batchImageSQLExecutor) error) error {
	if len(data) == 0 {
		return write(r.db)
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = lockMediaByteaCapacity(ctx, tx, int64(len(data))); err != nil {
		return err
	}
	if err = write(tx); err != nil {
		return err
	}
	return tx.Commit()
}
