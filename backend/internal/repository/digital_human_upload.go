package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// The lease outlives the bounded PUT. A completed receipt is immutable across
// restarts, drain and blue/green overlap, even after staging cleanup.
func (r digitalHumanVideoLedger) ClaimDigitalHumanUpload(ctx context.Context, jti string, uid int64, job, key string) (time.Time, bool, error) {
	var lease time.Time
	err := r.db.QueryRowContext(ctx, `INSERT INTO digital_human_upload_receipts(jti,job_id,stage_key,lease_until)
 SELECT $1,id,$4,NOW()+INTERVAL '6 minutes' FROM digital_human_video_jobs WHERE id=$3 AND user_id=$2 AND state IN ('pending','submitting','review')
 ON CONFLICT(jti) DO UPDATE SET lease_until=EXCLUDED.lease_until WHERE digital_human_upload_receipts.bytes=0 AND digital_human_upload_receipts.lease_until<NOW() AND digital_human_upload_receipts.stage_key=EXCLUDED.stage_key RETURNING lease_until`, jti, uid, job, key).Scan(&lease)
	if errors.Is(err, sql.ErrNoRows) {
		return lease, false, nil
	}
	return lease, err == nil, err
}
func (r digitalHumanVideoLedger) FinishDigitalHumanUpload(ctx context.Context, jti string, lease time.Time, m service.DigitalHumanUploadReceipt) error {
	if !m.OK {
		return requireDHWrite(r.db.ExecContext(ctx, `DELETE FROM digital_human_upload_receipts WHERE jti=$1 AND lease_until=$2 AND bytes=0`, jti, lease))
	}
	return requireDHWrite(r.db.ExecContext(ctx, `UPDATE digital_human_upload_receipts SET bytes=$3,sha256=$4,content_type=$6 WHERE jti=$1 AND lease_until=$2 AND bytes=0 AND stage_key=$5`, jti, lease, m.Bytes, m.SHA256, m.StageKey, m.ContentType))
}
func (r digitalHumanVideoLedger) DigitalHumanUploadDigest(ctx context.Context, key string) (service.DigitalHumanUploadReceipt, error) {
	var m service.DigitalHumanUploadReceipt
	err := r.db.QueryRowContext(ctx, `SELECT bytes,sha256,content_type FROM digital_human_upload_receipts WHERE stage_key=$1`, key).Scan(&m.Bytes, &m.SHA256, &m.ContentType)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if m.Bytes <= 0 {
		return m, service.ErrMediaCloudUnavailable
	}
	m.OK, m.StageKey = true, key
	return m, nil
}
