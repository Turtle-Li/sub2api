package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

var _ service.CanvasBGMStore = (*canvasAudioAssetRepository)(nil)

func (r *canvasAudioAssetRepository) BGMSpareTags(ctx context.Context, model string) (map[string]bool, error) {
	rs, err := r.db.QueryContext(ctx, `SELECT DISTINCT preset_tag FROM canvas_bgm_spare_pool
 WHERE status='available' AND created_at >= NOW() - INTERVAL '30 days' AND ($1='' OR model=$1)`, model)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	result := make(map[string]bool)
	for rs.Next() {
		var tag string
		if err = rs.Scan(&tag); err != nil {
			return nil, err
		}
		result[tag] = true
	}
	return result, rs.Err()
}

func (r *canvasAudioAssetRepository) PurgeExpiredBGMSpares(ctx context.Context, cutoff time.Time, limit int) ([]service.BGMSpare, error) {
	return r.scanBGMSpareBlobDeletes(ctx, `WITH expired AS (
 DELETE FROM canvas_bgm_spare_pool WHERE id IN (
  SELECT id FROM canvas_bgm_spare_pool WHERE status='available' AND created_at < $1
  ORDER BY created_at ASC, id ASC LIMIT $2 FOR UPDATE SKIP LOCKED
 ) RETURNING id, storage_key
) INSERT INTO canvas_bgm_spare_blob_deletes(id, storage_key)
 SELECT id, storage_key FROM expired RETURNING id::text, storage_key`, cutoff, limit)
}

func (r *canvasAudioAssetRepository) PendingBGMSpareBlobDeletes(ctx context.Context, limit int) ([]service.BGMSpare, error) {
	return r.scanBGMSpareBlobDeletes(ctx, `SELECT id::text, storage_key FROM canvas_bgm_spare_blob_deletes
 ORDER BY queued_at, id LIMIT $1`, limit)
}

func (r *canvasAudioAssetRepository) scanBGMSpareBlobDeletes(ctx context.Context, query string, args ...any) ([]service.BGMSpare, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var spares []service.BGMSpare
	for rows.Next() {
		var spare service.BGMSpare
		if err := rows.Scan(&spare.ID, &spare.StorageKey); err != nil {
			return nil, err
		}
		spares = append(spares, spare)
	}
	return spares, rows.Err()
}

func (r *canvasAudioAssetRepository) CompleteBGMSpareBlobDelete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM canvas_bgm_spare_blob_deletes WHERE id=$1`, id)
	return err
}

type bgmQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func findBGMRequest(ctx context.Context, q bgmQueryer, user int64, id, hash string) (*service.CanvasAudioAsset, error) {
	var assetID, prior string
	err := q.QueryRowContext(ctx, `SELECT asset_id::text, request_hash FROM canvas_bgm_jobs WHERE user_id=$1 AND request_id=$2`, user, id).Scan(&assetID, &prior)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if hash != prior {
		return nil, service.ErrBGMIdempotencyConflict
	}
	a, err := scanCanvasAudioAsset(q.QueryRowContext(ctx, `SELECT `+canvasAudioSelectCols+` FROM canvas_audio_assets WHERE user_id=$1 AND id=$2`, user, assetID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrAudioAssetNotFound
	}
	return a, err
}
func (r *canvasAudioAssetRepository) FindBGMRequest(ctx context.Context, user int64, id, hash string) (*service.CanvasAudioAsset, error) {
	return findBGMRequest(ctx, r.db, user, id, hash)
}

func (r *canvasAudioAssetRepository) ReserveBGM(ctx context.Context, a *service.CanvasAudioAsset, p service.BGMReservation) (*service.CanvasAudioAsset, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = rejectTeamPrincipalTx(ctx, tx, a.UserID); err != nil {
		return nil, false, err
	}
	billingUID := a.UserID
	isTeam := false
	var billingUIDArg, teamIDArg any
	if p.TeamID != nil && *p.TeamID > 0 && p.BillingUserID > 0 && p.BillingUserID != a.UserID {
		isTeam = true
		billingUID = p.BillingUserID
		billingUIDArg = billingUID
		teamIDArg = *p.TeamID
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO canvas_bgm_jobs(asset_id,user_id,billing_user_id,team_id,request_id,request_hash,group_id,hold_amount,currency,state,deadline_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'submitting',NOW()+INTERVAL '2 minutes') ON CONFLICT(user_id,request_id) DO NOTHING`, a.ID, a.UserID, billingUIDArg, teamIDArg, *a.BillingRequestID, p.RequestHash, p.GroupID, p.FullCost, p.Currency)
	if err != nil {
		return nil, false, err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if inserted == 0 {
		existing, e := findBGMRequest(ctx, tx, a.UserID, *a.BillingRequestID, p.RequestHash)
		return existing, false, e
	}
	cost := p.FullCost
	if a.Metadata.BGMMode == service.BGMModePresetPool {
		if err := claimBGMSpare(ctx, tx, a); err != nil {
			return nil, false, err
		}
	}
	if a.Metadata.FromSparePool {
		// The claimed key is transferred, never copied or made public. The pool
		// record is spent permanently; only this owner may read/delete the blob.
		if _, err = tx.ExecContext(ctx, `UPDATE canvas_bgm_jobs SET hold_amount=$2,actual_amount=$2,state='completed' WHERE asset_id=$1`, a.ID, cost); err != nil {
			return nil, false, err
		}
	}
	if isTeam {
		if a.Metadata.FromSparePool {
			meta := &cliTeamAttributionMeta{GroupID: &p.GroupID, Model: a.Model, BillingMode: "bgm"}
			if _, _, err = cliTeamDirectDebitWithMetaTx(ctx, tx, *p.TeamID, billingUID, a.UserID, cost, false, true, "cli_bgm", a.ID, "cli:bgm:"+a.ID, a.Model, meta); err != nil {
				return nil, false, err
			}
		} else {
			if _, _, err = cliTeamReserveHoldTx(ctx, tx, *p.TeamID, billingUID, a.UserID, "bgm:"+a.ID, cost, a.Model); err != nil {
				return nil, false, err
			}
		}
	} else if a.Metadata.FromSparePool {
		// A spare is delivered immediately. This is an ordinary paid-first debit.
		updated, err := tx.ExecContext(ctx, `UPDATE users SET balance=balance-$2,updated_at=NOW()
 WHERE id=$1 AND deleted_at IS NULL AND balance >= $2::numeric`, billingUID, cost)
		if err != nil {
			return nil, false, err
		}
		if n, err := updated.RowsAffected(); err != nil {
			return nil, false, err
		} else if n != 1 {
			return nil, false, service.ErrInsufficientBalance
		}
	} else if _, _, err = holdPersonalWalletWithComponentsTx(ctx, tx, billingUID, bgmWalletHold(a.ID), usageBillingAmount(cost), decimal.Zero); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, service.ErrInsufficientBalance
		}
		return nil, false, err
	}
	if err = createCanvasAudioAsset(ctx, tx, a); err != nil {
		return nil, false, err
	}
	if err = tx.Commit(); err != nil {
		return nil, false, err
	}
	return a, !a.Metadata.FromSparePool, nil
}

func claimBGMSpare(ctx context.Context, tx *sql.Tx, a *service.CanvasAudioAsset) error {
	var id string
	var curve []byte
	var mediaMetaRaw []byte
	err := tx.QueryRowContext(ctx, `SELECT id::text,storage_key,mime_type,byte_size,duration_ms,intro_ms,build_ms,climax_ms,energy_curve_json,media_metadata
 FROM canvas_bgm_spare_pool WHERE preset_tag=$1 AND status='available' AND model=$2 AND provider_id=$3
 AND created_at >= NOW() - INTERVAL '30 days'
 ORDER BY created_at ASC,id ASC FOR UPDATE SKIP LOCKED LIMIT 1`, a.Metadata.PresetTag, a.Model, a.Metadata.ProviderID).
		Scan(&id, &a.StorageKey, &a.MimeType, &a.ByteSize, &a.DurationMS, &a.Metadata.IntroMS, &a.Metadata.BuildMS, &a.Metadata.ClimaxMS, &curve, &mediaMetaRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(curve, &a.Metadata.EnergyCurve); err != nil {
		return err
	}
	if len(mediaMetaRaw) > 0 && string(mediaMetaRaw) != "null" {
		var spareMeta service.BGMSpareMediaMetadata
		if json.Unmarshal(mediaMetaRaw, &spareMeta) == nil {
			// Transfer strictly allowlisted media digest & probe only; never copy prior owner/prompt/task identity.
			if sha := service.NormalizeSHA256Hex(spareMeta.ContentSHA256); sha != "" {
				a.Metadata.ContentSHA256 = sha
			}
			if spareMeta.MediaProbe != nil {
				a.Metadata.MediaProbe = spareMeta.MediaProbe.Clone()
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE canvas_bgm_spare_pool SET status='claimed',claimed_by_user_id=$2,claimed_at=NOW() WHERE id=$1`, id, a.UserID); err != nil {
		return err
	}
	a.Metadata.FromSparePool = true
	a.Status = service.CanvasAudioStatusCompleted
	return nil
}

func (r *canvasAudioAssetRepository) TryBGMAccount(ctx context.Context, asset string, account int64, maxConcurrency int) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize reservations for this account on every Core instance.
	var limit int
	err = tx.QueryRowContext(ctx, `SELECT concurrency FROM accounts WHERE id=$1 AND deleted_at IS NULL AND status='active' AND schedulable AND extra->>'bgm_provider'='kie_suno' FOR UPDATE`, account).Scan(&limit)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var used int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM canvas_bgm_jobs WHERE account_id=$1 AND state IN ('submitting','processing','unknown') AND deadline_at>NOW() AND asset_id<>$2`, account, asset).Scan(&used)
	if err != nil {
		return false, err
	}
	if used >= min(limit, maxConcurrency) {
		return false, nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE canvas_bgm_jobs SET account_id=$2,updated_at=NOW() WHERE asset_id=$1 AND state='submitting' AND deadline_at>NOW()`, asset, account)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	return true, tx.Commit()
}

func (r *canvasAudioAssetRepository) SetBGMSubmitted(ctx context.Context, a *service.CanvasAudioAsset, task string, unknown bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	state := "processing"
	if unknown {
		state = "unknown"
	}
	if !unknown && (task == "" || a.Metadata.UpstreamTask != task) {
		return service.ErrAudioAssetInvalid
	}
	res, err := tx.ExecContext(ctx, `UPDATE canvas_bgm_jobs SET state=$2,updated_at=NOW(),deadline_at=NOW()+INTERVAL '20 minutes',poll_after=NOW()
 WHERE asset_id=$1 AND state='submitting' AND account_id IS NOT NULL AND user_id=$3`, a.ID, state, a.UserID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("BGM submission no longer owns its ledger entry")
	}
	if err = updateCanvasAudioAsset(ctx, tx, a); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *canvasAudioAssetRepository) AcquireBGMPoll(ctx context.Context, asset, token string) (*service.BGMJob, error) {
	var j service.BGMJob
	err := r.db.QueryRowContext(ctx, `UPDATE canvas_bgm_jobs SET poll_after=NOW()+INTERVAL '2 minutes',poll_token=$2
 WHERE asset_id=$1 AND poll_after<=NOW() AND (state='processing' OR (state IN ('unknown','submitting') AND deadline_at<=NOW()))
 RETURNING asset_id::text,user_id,COALESCE(account_id,0),COALESCE(hold_amount,0)::double precision,COALESCE(currency,''),state,deadline_at`, asset, token).Scan(&j.AssetID, &j.UserID, &j.AccountID, &j.HoldAmount, &j.Currency, &j.State, &j.Deadline)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (r *canvasAudioAssetRepository) DeferBGMPoll(ctx context.Context, asset, token string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE canvas_bgm_jobs SET poll_after=NOW()+INTERVAL '4 seconds',poll_token=NULL
 WHERE asset_id=$1 AND poll_token=$2 AND state IN ('processing','unknown','submitting')`, asset, token)
	return err
}

func (r *canvasAudioAssetRepository) PendingBGMJobs(ctx context.Context, limit int) ([]service.BGMJob, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT asset_id::text,user_id FROM canvas_bgm_jobs WHERE poll_after<=NOW()
 AND (state='processing' OR (state IN ('submitting','unknown') AND deadline_at<=NOW())) ORDER BY poll_after,asset_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var jobs []service.BGMJob
	for rows.Next() {
		var j service.BGMJob
		if err = rows.Scan(&j.AssetID, &j.UserID); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (r *canvasAudioAssetRepository) FinishBGM(ctx context.Context, a, b *service.CanvasAudioAsset, spare *service.BGMSpare, token string) (bool, error) {
	if spare != nil && (a.Metadata == nil || a.Metadata.BGMMode != service.BGMModePresetPool || a.Metadata.PresetTag != spare.PresetTag || b != nil || a.Status != service.CanvasAudioStatusCompleted) {
		return false, service.ErrAudioAssetInvalid
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var held float64
	// Only the current poll lease may publish/settle. A synchronous unaccepted
	// submission can release its own hold but cannot publish audio.
	if a.Status != service.CanvasAudioStatusCompleted && a.Status != service.CanvasAudioStatusFailed {
		return false, service.ErrAudioAssetInvalid
	}
	if token == "" && a.Status != service.CanvasAudioStatusFailed {
		return false, service.ErrAudioAssetInvalid
	}
	var billingUID int64
	var teamID sql.NullInt64
	var groupID int64
	err = tx.QueryRowContext(ctx, `UPDATE canvas_bgm_jobs SET state=$3,actual_amount=CASE WHEN $3='completed' THEN hold_amount ELSE 0 END,
 poll_token=NULL,updated_at=NOW() WHERE asset_id=$1 AND user_id=$2 AND
 (($4='' AND state='submitting' AND poll_token IS NULL) OR ($4<>'' AND poll_token::text=$4 AND state IN ('submitting','processing','unknown')))
 RETURNING hold_amount, COALESCE(billing_user_id, user_id), team_id, group_id`, a.ID, a.UserID, a.Status, token).Scan(&held, &billingUID, &teamID, &groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if teamID.Valid && teamID.Int64 > 0 && billingUID != a.UserID {
		if a.Status == service.CanvasAudioStatusCompleted {
			meta := &cliTeamAttributionMeta{GroupID: &groupID, Model: a.Model, BillingMode: "bgm"}
			if _, _, err = cliTeamCaptureHoldWithMetaTx(ctx, tx, teamID.Int64, billingUID, a.UserID, "bgm:"+a.ID, held, held, "cli_bgm", a.ID, meta); err != nil {
				return false, err
			}
		} else {
			if _, _, err = cliTeamReleaseHoldTx(ctx, tx, teamID.Int64, billingUID, a.UserID, "bgm:"+a.ID, held); err != nil {
				return false, err
			}
		}
	} else {
		actual := decimal.Zero
		if a.Status == service.CanvasAudioStatusCompleted {
			actual = usageBillingAmount(held)
		}
		if _, _, err := settlePersonalWalletWithComponentsTx(ctx, tx, billingUID, bgmWalletHold(a.ID), usageBillingAmount(held), actual, decimal.Zero); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, fmt.Errorf("BGM wallet hold is unavailable")
			}
			return false, err
		}
	}
	if b != nil {
		if err = createCanvasAudioAsset(ctx, tx, b); err != nil {
			return false, err
		}
	}
	if spare != nil {
		curve, err := json.Marshal(spare.EnergyCurve)
		if err != nil {
			return false, err
		}
		if string(curve) == "null" {
			curve = []byte("[]")
		}
		var mediaMetaArg any
		if spare.MediaMetadata != nil {
			clean := spare.MediaMetadata.Clone()
			if clean.ContentSHA256 != "" || clean.MediaProbe != nil {
				rawMeta, metaErr := json.Marshal(clean)
				if metaErr != nil {
					return false, metaErr
				}
				mediaMetaArg = string(rawMeta)
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO canvas_bgm_spare_pool(id,preset_tag,model,provider_id,title,prompt,storage_key,mime_type,byte_size,duration_ms,intro_ms,build_ms,climax_ms,energy_curve_json,upstream_task_id,media_metadata)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::jsonb,$15,$16::jsonb)`, spare.ID, spare.PresetTag, spare.Model, spare.ProviderID, spare.Title, spare.Prompt, spare.StorageKey, spare.MimeType, spare.ByteSize, spare.DurationMS, spare.IntroMS, spare.BuildMS, spare.ClimaxMS, string(curve), spare.UpstreamTask, mediaMetaArg); err != nil {
			return false, err
		}
	}
	a.UpdatedAt = time.Now().UTC()
	if err = updateCanvasAudioAsset(ctx, tx, a); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
