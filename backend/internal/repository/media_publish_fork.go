package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/ent/group"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const mediaPublishPolicySettingKey = "media_studio_model_policy"

type mediaPublishRepository struct {
	client *dbent.Client
	sqlDB  *sql.DB
}

func NewMediaPublishRepository(client *dbent.Client, sqlDB *sql.DB) service.MediaPublishRepository {
	return &mediaPublishRepository{
		client: client,
		sqlDB:  sqlDB,
	}
}

// CheckVideoDBConstraints inspects pg_constraint definitions on cc_video_jobs and video_studio_jobs
// so the readiness console accurately detects missing migrations before a new model is published.
func (r *mediaPublishRepository) CheckVideoDBConstraints(ctx context.Context, model string) (service.MediaPublishDBConstraintCheck, error) {
	if r == nil || r.sqlDB == nil {
		return service.MediaPublishDBConstraintCheck{Supported: true, VideoJobsOK: true, CCJobsOK: true, Detail: "no_sql_db"}, nil
	}
	if service.IsCCVideoServable(model) {
		var ok bool
		err := r.sqlDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_model_registry_models WHERE model_id=$1) AND EXISTS(SELECT 1 FROM pg_constraint WHERE conrelid='cc_video_jobs'::regclass AND conname='cc_video_jobs_model_fk' AND convalidated) AND EXISTS(SELECT 1 FROM pg_constraint WHERE conrelid='video_studio_jobs'::regclass AND conname='video_studio_jobs_seconds_check' AND convalidated)`, model).Scan(&ok)
		return service.MediaPublishDBConstraintCheck{Supported: ok, CCJobsOK: ok, VideoJobsOK: ok}, err
	}
	quoted := "'" + strings.ReplaceAll(model, "'", "''") + "'"
	checkTable := func(table, conName string) (bool, error) {
		var def sql.NullString
		err := r.sqlDB.QueryRowContext(ctx, `
			SELECT pg_get_constraintdef(c.oid)
			FROM pg_constraint c
			WHERE c.conrelid = to_regclass($1)
			  AND c.contype = 'c'
			  AND c.conname = $2
			LIMIT 1
		`, table, conName).Scan(&def)
		if err != nil {
			if err == sql.ErrNoRows {
				return false, nil
			}
			return false, err
		}
		if !def.Valid {
			return false, nil
		}
		return strings.Contains(def.String, quoted), nil
	}

	ccOK, err := checkTable("cc_video_jobs", "cc_video_jobs_model_check")
	if err != nil {
		return service.MediaPublishDBConstraintCheck{}, fmt.Errorf("check cc_video_jobs constraint: %w", err)
	}
	videoOK, err := checkTable("video_studio_jobs", "video_studio_jobs_seconds_check")
	if err != nil {
		return service.MediaPublishDBConstraintCheck{}, fmt.Errorf("check video_studio_jobs constraint: %w", err)
	}
	return service.MediaPublishDBConstraintCheck{
		Supported:   ccOK && videoOK,
		VideoJobsOK: videoOK,
		CCJobsOK:    ccOK,
	}, nil
}

// MinUserGroupRate returns the lowest custom user_group_rates multiplier configured for a group.
func (r *mediaPublishRepository) MinUserGroupRate(ctx context.Context, groupID int64) (*float64, error) {
	if r == nil || r.sqlDB == nil || groupID <= 0 {
		return nil, nil
	}
	var v sql.NullFloat64
	err := r.sqlDB.QueryRowContext(ctx, `
		SELECT MIN(rate_multiplier)
		FROM user_group_rates
		WHERE group_id = $1 AND rate_multiplier > 0
	`, groupID).Scan(&v)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("query min user group rate: %w", err)
	}
	if !v.Valid {
		return nil, nil
	}
	val := v.Float64
	return &val, nil
}

// ListGroupAccountIDs returns all non-deleted account IDs attached to a group,
// regardless of transient rate-limit or schedulability status (M3).
func (r *mediaPublishRepository) ListGroupAccountIDs(ctx context.Context, groupID int64) ([]int64, error) {
	if r == nil || r.sqlDB == nil || groupID <= 0 {
		return nil, nil
	}
	rows, err := r.sqlDB.QueryContext(ctx, `
		SELECT ag.account_id
		FROM account_groups ag
		JOIN accounts a ON a.id = ag.account_id
		WHERE ag.group_id = $1 AND a.deleted_at IS NULL
		ORDER BY ag.account_id ASC
	`, groupID)
	if err != nil {
		return nil, fmt.Errorf("list group account ids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan group account id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate group account ids: %w", err)
	}
	return ids, nil
}

// ApplyPublishAtomic applies group, account, and policy patches plus scheduler_outbox entries
// inside ONE PostgreSQL transaction with SELECT ... FOR UPDATE CAS verification.
// Account credentials are patched minimally via jsonb_set / key deletion on {model_mapping}
// so unrelated keys (e.g. concurrently refreshed tokens) are never overwritten (M5).
// video_studio_price_directory is updated automatically by PostgreSQL triggers.
func (r *mediaPublishRepository) ApplyPublishAtomic(ctx context.Context, in service.MediaPublishApplyTxInput) error {
	if r == nil || r.client == nil {
		return service.ErrMediaPublishDisabled
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return fmt.Errorf("begin media publish tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	txctx := dbent.NewTxContext(ctx, tx)
	txClient := tx.Client()
	now := time.Now().UTC()

	// 1. Lock and CAS-verify target group row, then apply minimal field updates.
	if in.Group != nil {
		gp := in.Group
		row, err := txClient.Group.Query().
			Where(group.IDEQ(gp.GroupID), group.DeletedAtIsNil()).
			Select(group.FieldID, group.FieldUpdatedAt).
			ForUpdate().
			Only(txctx)
		if err != nil {
			return translatePersistenceError(err, service.ErrGroupNotFound, nil)
		}
		if !samePGTimestamp(row.UpdatedAt, gp.ExpectedUpdatedAt) {
			return service.ErrMediaPublishConflict
		}

		upd := txClient.Group.Update().
			Where(group.IDEQ(gp.GroupID), group.DeletedAtIsNil()).
			SetUpdatedAt(now)
		if gp.UpdateAllowlist {
			upd = upd.SetModelAllowlist(service.DomainGroupModelAllowlist(gp.NewAllowlist))
		}
		if gp.UpdateModelPricing {
			if err := service.NormalizeModelPricingCurrencies(gp.NewModelPricing); err != nil {
				return fmt.Errorf("normalize group model pricing: %w", err)
			}
			encoded, err := json.Marshal(gp.NewModelPricing)
			if err != nil {
				return fmt.Errorf("marshal group model pricing: %w", err)
			}
			upd = upd.SetModelPricing(encoded)
		}
		if gp.UpdateVideoModelPrices {
			upd = upd.SetVideoModelPrices(service.NormalizeVideoModelPrices(gp.NewVideoModelPrices))
		}
		if gp.UpdateImagePrices {
			if gp.NewImagePrice1K != nil {
				upd = upd.SetImagePrice1k(*gp.NewImagePrice1K)
			}
			if gp.NewImagePrice2K != nil {
				upd = upd.SetImagePrice2k(*gp.NewImagePrice2K)
			}
			if gp.NewImagePrice4K != nil {
				upd = upd.SetImagePrice4k(*gp.NewImagePrice4K)
			}
		}

		affected, err := upd.Save(txctx)
		if err != nil {
			return fmt.Errorf("update group in media publish tx: %w", err)
		}
		if affected == 0 {
			return service.ErrGroupNotFound
		}
	}

	// 2. Lock and CAS-verify target accounts in ascending ID order to avoid deadlocks.
	// Patch ONLY credentials.model_mapping via jsonb_set or jsonb key deletion (M5).
	accounts := slices.Clone(in.Accounts)
	slices.SortFunc(accounts, func(a, b service.MediaPublishAccountPatch) int {
		if a.AccountID < b.AccountID {
			return -1
		}
		if a.AccountID > b.AccountID {
			return 1
		}
		return 0
	})
	for _, ap := range accounts {
		row, err := txClient.Account.Query().
			Where(account.IDEQ(ap.AccountID), account.DeletedAtIsNil()).
			Select(account.FieldID, account.FieldUpdatedAt).
			ForUpdate().
			Only(txctx)
		if err != nil {
			return translatePersistenceError(err, service.ErrAccountNotFound, nil)
		}
		if !samePGTimestamp(row.UpdatedAt, ap.ExpectedUpdatedAt) {
			return service.ErrMediaPublishConflict
		}
		var res sql.Result
		if ap.DeleteModelMapping {
			res, err = txClient.ExecContext(txctx, `
				UPDATE accounts
				SET credentials = COALESCE(credentials, '{}'::jsonb) - 'model_mapping',
				    updated_at = $1
				WHERE id = $2 AND deleted_at IS NULL
			`, now, ap.AccountID)
		} else {
			payload, mErr := json.Marshal(normalizeJSONMap(ap.NewModelMapping))
			if mErr != nil {
				return fmt.Errorf("marshal account model_mapping: %w", mErr)
			}
			res, err = txClient.ExecContext(txctx, `
				UPDATE accounts
				SET credentials = jsonb_set(COALESCE(credentials, '{}'::jsonb), '{model_mapping}', $1::jsonb, true),
				    updated_at = $2
				WHERE id = $3 AND deleted_at IS NULL
			`, string(payload), now, ap.AccountID)
		}
		if err != nil {
			return fmt.Errorf("update account model_mapping in media publish tx: %w", err)
		}
		if rows, _ := res.RowsAffected(); rows == 0 {
			return service.ErrAccountNotFound
		}
	}

	// 3. Policy settings CAS inside the exact same PG transaction.
	if in.Policy != nil {
		saved, err := compareAndSetSettingValue(txctx, txClient, mediaPublishPolicySettingKey, in.Policy.ExpectedRaw, in.Policy.NewRaw)
		if err != nil {
			return fmt.Errorf("cas media studio policy in publish tx: %w", err)
		}
		if !saved {
			return service.ErrMediaPublishConflict
		}
	}

	// 4. Enqueue scheduler_outbox events INSIDE the same transaction before commit.
	if in.Group != nil {
		gid := in.Group.GroupID
		if err := enqueueSchedulerOutbox(txctx, txClient, service.SchedulerOutboxEventGroupChanged, nil, &gid, nil); err != nil {
			return fmt.Errorf("enqueue group scheduler outbox: %w", err)
		}
	}
	for _, ap := range accounts {
		aid := ap.AccountID
		if err := enqueueSchedulerOutbox(txctx, txClient, service.SchedulerOutboxEventAccountChanged, &aid, nil, nil); err != nil {
			return fmt.Errorf("enqueue account scheduler outbox: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit media publish tx: %w", err)
	}
	return nil
}

func samePGTimestamp(a, b time.Time) bool {
	return a.UTC().Truncate(time.Microsecond).Equal(b.UTC().Truncate(time.Microsecond))
}
