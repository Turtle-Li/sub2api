package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.VideoStudioStore = (*apiKeyRepository)(nil)

func (r *apiKeyRepository) HasBoundCCVideoHistory(ctx context.Context, user, key, group int64) (bool, error) {
	var found bool
	err := scanSingleRow(ctx, r.sql, `SELECT EXISTS(SELECT 1 FROM video_studio_jobs WHERE user_id=$1 AND api_key_id=$2 AND group_id=$3 AND (lane='cc' OR receipt LIKE 'ccv\_%' ESCAPE '\'))`, []any{user, key, group}, &found)
	return found, err
}

const (
	videoStudioLegacySQL      = `'muse-video','minimax/h3','minimax/h3-fast','kling-video-v3','wan/wan3.0-video','wan/wan3.0-video-prime','wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v','echo','pulse','aura','nova','aria','dh-latentsync-lite','dh-infinitetalk-fast','dh-infinitetalk-pro','dh-nova','dh-aria'`
	videoStudioKnownModelsSQL = `SELECT unnest(ARRAY[` + videoStudioLegacySQL + `]) UNION ALL SELECT model_id FROM video_model_registry_models WHERE status IN ('active','canary')`
	videoStudioNonHiAPISQL    = videoStudioKnownModelsSQL + ` AND model_id<>'seedance-2.0-mini'`
)

func (r *apiKeyRepository) VideoStudioGroupIDs(ctx context.Context, user int64) ([]int64, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT g.id FROM groups g JOIN users u ON u.id=$1 AND u.status='active' AND u.deleted_at IS NULL
 WHERE g.deleted_at IS NULL AND g.status='active' AND g.platform='openai' AND g.subscription_type='standard' AND g.allow_image_generation
 AND ((NOT g.is_exclusive AND NOT u.restrict_public_groups) OR EXISTS (SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id))
 AND g.models_list_config @> '{"enabled":true}'::jsonb
 AND NOT ((g.models_list_config->'models') ? 'seedance-2.0-mini' AND NOT ((g.models_list_config->'models') ?| ARRAY(`+videoStudioNonHiAPISQL+`)))
 AND (NOT EXISTS(SELECT 1 FROM jsonb_array_elements_text(g.models_list_config->'models') AS m(val)
                WHERE NOT (lower(btrim(m.val)) IN ('muse-video','muse-image','muse-spark')
                           OR (lower(btrim(m.val)) NOT IN (`+videoStudioKnownModelsSQL+`) AND lower(btrim(m.val)) ~ $2 AND lower(btrim(m.val)) !~ $3)))
 OR NOT EXISTS(SELECT 1 FROM jsonb_array_elements_text(g.models_list_config->'models') AS m(val)
               WHERE NOT (lower(btrim(m.val)) IN (`+videoStudioKnownModelsSQL+`)
                          OR (lower(btrim(m.val)) ~ $2 AND lower(btrim(m.val)) !~ $3))))
 AND g.models_list_config->'models' ?| ARRAY(`+videoStudioKnownModelsSQL+`) ORDER BY g.sort_order,g.id`, user, service.VideoStudioUnknownVideoPattern, service.VideoStudioNonVideoMarkerPattern)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (r *apiKeyRepository) ClaimVideoStudioJob(ctx context.Context, j service.VideoStudioJob) (bool, error) {
	var params any
	if j.Parameters != nil {
		data, err := json.Marshal(j.Parameters)
		if err != nil {
			return false, err
		}
		params = string(data)
	}
	res, err := r.sql.ExecContext(ctx, `INSERT INTO video_studio_jobs(user_id,id,api_key_id,group_id,model,seconds,size,fingerprint,parameters,lane,prompt_summary) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11) ON CONFLICT(user_id,id) DO NOTHING`, j.UserID, j.ID, j.KeyID, j.GroupID, j.Model, j.Seconds, j.Size, j.Fingerprint, params, j.Lane, j.PromptSummary)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Panel, canvas and bearer reads must agree without polling a provider. Wallet
// jobs keep their existing charge; API-key jobs (both regular keys and legacy
// studio-agent child keys) read their own posted receipt from usage_logs.
const studioJobSelect = `SELECT j.id::text,j.user_id,j.api_key_id,j.group_id,j.model,j.seconds,j.size,j.fingerprint,
 COALESCE(j.receipt,''),j.state,j.billing_review,j.created_at,j.parameters,
 CASE WHEN j.api_key_id > 0 THEN COALESCE(u.actual_cost, j.charged_amount) ELSE j.charged_amount END,
 CASE WHEN j.api_key_id > 0 THEN COALESCE(u.currency, j.charged_currency) ELSE j.charged_currency END,COALESCE(j.actual_duration_ms,0),
 COALESCE(j.media_object_key,''),COALESCE(j.media_content_type,''),COALESCE(j.media_size_bytes,0),COALESCE(j.media_sha256,''),j.media_probe,COALESCE(j.poster_object_key,''),
 COALESCE(j.media_archived_at,cc.archived_at),j.media_expires_at,j.media_deleted_at,COALESCE(j.media_delete_reason,''),
 CASE WHEN cc.state='review' AND cc.review_reason='archive_stalled' THEN 'delivery_delayed' ELSE '' END,
 CASE WHEN cc.id IS NOT NULL OR j.receipt LIKE 'ccv\_%' ESCAPE '\' THEN 'cc' WHEN j.receipt LIKE 'dhv\_%' ESCAPE '\' THEN 'digital_human' ELSE j.lane END,
 COALESCE(cc.state='failed' AND cc.failure_code='upstream_overloaded',false)
 FROM video_studio_jobs j
 LEFT JOIN usage_logs u ON j.api_key_id > 0 AND u.api_key_id=j.api_key_id AND u.request_id='grok-video:'||j.receipt
 AND u.user_id=j.user_id AND u.group_id=j.group_id AND u.model=j.model
 LEFT JOIN cc_video_jobs cc ON cc.public_id=j.receipt AND cc.user_id=j.user_id AND cc.group_id=j.group_id AND cc.api_key_id=j.api_key_id
 WHERE j.user_id=$1 `

const studioAgentJobSelect = studioJobSelect + `AND j.api_key_id=$2 AND j.group_id=$3 `

type studioScanner interface{ Scan(...any) error }

func scanStudioJob(row studioScanner) (service.VideoStudioJob, error) {
	var j service.VideoStudioJob
	var params []byte
	var probeRaw []byte
	var overloaded bool
	err := row.Scan(
		&j.ID, &j.UserID, &j.KeyID, &j.GroupID, &j.Model, &j.Seconds, &j.Size, &j.Fingerprint,
		&j.Receipt, &j.Status, &j.BillingReview, &j.CreatedAt, &params, &j.ChargedAmount, &j.ChargedCurrency, &j.ActualDurationMS,
		&j.MediaObjectKey, &j.MediaContentType, &j.MediaSizeBytes, &j.MediaSHA256, &probeRaw, &j.PosterObjectKey,
		&j.MediaArchivedAt, &j.MediaExpiresAt, &j.MediaDeletedAt, &j.MediaDeleteReason, &j.Phase, &j.Lane, &overloaded,
	)
	if overloaded {
		j.Error = &service.VideoStudioJobError{Code: "upstream_overloaded", Message: service.VideoOverloadedMessage}
	}
	if err == nil && len(params) > 0 {
		err = json.Unmarshal(params, &j.Parameters)
	}
	if err == nil && len(probeRaw) > 0 && string(probeRaw) != "null" {
		var p service.MediaStreamProbe
		if json.Unmarshal(probeRaw, &p) == nil {
			j.MediaProbe = &p
		}
	}
	return j, err
}
func (r *apiKeyRepository) FindVideoStudioJob(ctx context.Context, user int64, id string) (service.VideoStudioJob, error) {
	rows, err := r.sql.QueryContext(ctx, studioJobSelect+`AND j.id=$2`, user, id)
	return readStudioRow(rows, err)
}
func (r *apiKeyRepository) FindBoundVideoStudioJob(ctx context.Context, user, key, group int64, id string) (service.VideoStudioJob, error) {
	if key <= 0 || group <= 0 {
		return service.VideoStudioJob{}, service.ErrVideoStudioNotFound
	}
	rows, err := r.sql.QueryContext(ctx, studioAgentJobSelect+`AND j.id=$4`, user, key, group, id)
	return readStudioRow(rows, err)
}
func readStudioRow(rows *sql.Rows, err error) (service.VideoStudioJob, error) {
	if err != nil {
		return service.VideoStudioJob{}, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return service.VideoStudioJob{}, err
		}
		return service.VideoStudioJob{}, service.ErrVideoStudioNotFound
	}
	return scanStudioJob(rows)
}
func (r *apiKeyRepository) ListVideoStudioJobs(ctx context.Context, user int64, cursor string, limit int) ([]service.VideoStudioJob, error) {
	rows, err := r.sql.QueryContext(ctx, studioJobSelect+`AND ($2::text='' OR (j.created_at,j.id)<(SELECT created_at,id FROM video_studio_jobs WHERE user_id=$1 AND id=NULLIF($2,'')::uuid)) ORDER BY j.created_at DESC,j.id DESC LIMIT $3`, user, cursor, limit)
	return readStudioRows(rows, err)
}
func (r *apiKeyRepository) ListBoundVideoStudioJobs(ctx context.Context, user, key, group int64, cursor string, limit int) ([]service.VideoStudioJob, error) {
	if key <= 0 || group <= 0 {
		return []service.VideoStudioJob{}, nil
	}
	rows, err := r.sql.QueryContext(ctx, studioAgentJobSelect+`AND ($4::text='' OR (j.created_at,j.id)<(SELECT created_at,id FROM video_studio_jobs WHERE user_id=$1 AND api_key_id=$2 AND group_id=$3 AND id=NULLIF($4,'')::uuid)) ORDER BY j.created_at DESC,j.id DESC LIMIT $5`, user, key, group, cursor, limit)
	return readStudioRows(rows, err)
}
func readStudioRows(rows *sql.Rows, err error) ([]service.VideoStudioJob, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []service.VideoStudioJob{}
	for rows.Next() {
		j, err := scanStudioJob(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, j)
	}
	return items, rows.Err()
}
func (r *apiKeyRepository) UpdateVideoStudioJob(ctx context.Context, user int64, id, receipt, state string, review bool) error {
	res, err := r.sql.ExecContext(ctx, `UPDATE video_studio_jobs SET
		receipt=COALESCE(receipt,NULLIF($3,'')),
		state=CASE WHEN state IN ('failed','expired') OR (state='completed' AND $4!='expired') OR (state='running' AND $4='queued') THEN state ELSE $4 END,
		billing_review=CASE WHEN $4='completed' AND state NOT IN ('expired','failed') AND (state!='completed' OR billing_review) THEN $5 ELSE billing_review END
		WHERE user_id=$1 AND id=$2 AND (receipt IS NULL OR receipt=$3)`, user, id, receipt, state, review)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("video studio receipt not updated")
	}
	return err
}

// Both interactive completion and the existing reconciliation worker observe the same private receipt.
func recordStudioDuration(ctx context.Context, db sqlExecutor, j service.VideoStudioJob, ms int64) error {
	return recordStudioMediaMetadata(ctx, db, j, ms, nil)
}

// recordStudioMediaMetadata backfills actual_duration_ms and media_probe independently
// (so rows with legacy actual_duration_ms can still receive media_probe) and enforces a
// strict symmetric media_object_key fence: an empty key only matches unarchived rows
// (media_object_key IS NULL), while a non-empty key must match the exact archived object.
func recordStudioMediaMetadata(ctx context.Context, db sqlExecutor, j service.VideoStudioJob, ms int64, probe *service.MediaStreamProbe) error {
	if j.Receipt == "" {
		return nil
	}
	if ms < 0 || ms > 1<<53-1 {
		ms = 0
	}
	var probeArg any
	if probe != nil && probe.Measured {
		raw, err := json.Marshal(probe)
		if err == nil && len(raw) > 0 && string(raw) != "null" {
			probeArg = string(raw)
		}
	}
	if ms == 0 && probeArg == nil {
		return nil
	}
	_, err := db.ExecContext(ctx, `UPDATE video_studio_jobs
 SET actual_duration_ms = CASE WHEN actual_duration_ms IS NULL AND $7 > 0 THEN $7 ELSE actual_duration_ms END,
     media_probe = CASE WHEN media_probe IS NULL AND $8::jsonb IS NOT NULL THEN $8::jsonb ELSE media_probe END
 WHERE user_id=$1 AND id=$2 AND api_key_id=$3 AND group_id=$4 AND model=$5 AND receipt=$6
   AND state NOT IN ('failed','expired')
   AND (($9 = '' AND media_object_key IS NULL) OR ($9 <> '' AND media_object_key = $9))
   AND ((actual_duration_ms IS NULL AND $7 > 0) OR (media_probe IS NULL AND $8::jsonb IS NOT NULL))`,
		j.UserID, j.ID, j.KeyID, j.GroupID, j.Model, j.Receipt, ms, probeArg, j.MediaObjectKey)
	return err
}

func (r *apiKeyRepository) RecordVideoStudioDuration(ctx context.Context, j service.VideoStudioJob, ms int64) error {
	return recordStudioDuration(ctx, r.sql, j, ms)
}
func (r *apiKeyRepository) RecordVideoStudioMediaMetadata(ctx context.Context, j service.VideoStudioJob, ms int64, probe *service.MediaStreamProbe) error {
	return recordStudioMediaMetadata(ctx, r.sql, j, ms, probe)
}
func (r *usageBillingRepository) RecordVideoStudioDuration(ctx context.Context, j service.VideoStudioJob, ms int64) error {
	return recordStudioDuration(ctx, r.db, j, ms)
}
func (r *usageBillingRepository) RecordVideoStudioMediaMetadata(ctx context.Context, j service.VideoStudioJob, ms int64, probe *service.MediaStreamProbe) error {
	return recordStudioMediaMetadata(ctx, r.db, j, ms, probe)
}

// Only the owner of an unbound, still-submitting claim can change lanes.
func (r *apiKeyRepository) ResetHybridVideoLane(ctx context.Context, j service.VideoStudioJob) (bool, error) {
	if j.Lane != service.VideoLaneCC || !service.IsGoodPutWanVideoModel(j.Model) {
		return false, nil
	}
	result, err := r.sql.ExecContext(ctx, `UPDATE video_studio_jobs v SET lane='' WHERE user_id=$1 AND id=$2 AND api_key_id=$3 AND group_id=$4 AND model=$5 AND fingerprint=$6 AND lane='cc' AND state='submitting' AND receipt IS NULL AND NOT billing_review AND NOT EXISTS(SELECT 1 FROM cc_video_jobs c WHERE c.user_id=v.user_id AND c.studio_request_id=v.id)`, j.UserID, j.ID, j.KeyID, j.GroupID, j.Model, j.Fingerprint)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
