package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type membershipRepository struct{ db *sql.DB }

func NewMembershipRepository(db *sql.DB) service.MembershipStore { return &membershipRepository{db} }

// loadUsersMembershipStatus hydrates each user's effective membership level and
// tier floor concurrency in one bounded query. Non-Postgres fixtures and legacy
// databases without the membership view keep zero/nil defaults.
func loadUsersMembershipStatus(ctx context.Context, client *dbent.Client, sqlq sqlExecutor, ids []int64, users map[int64]*service.User) error {
	if len(ids) == 0 || client == nil || client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	q := txAwareSQLExecutor(ctx, sqlq, client)
	if q == nil {
		return nil
	}
	if _, baseDriver := client.Driver().(*entsql.Driver); dbent.TxFromContext(ctx) != nil || (!baseDriver && sqlq == nil) {
		var available bool
		if err := scanSingleRow(ctx, q, `SELECT to_regclass('user_membership_status') IS NOT NULL AND to_regclass('membership_tiers') IS NOT NULL`, nil, &available); err != nil || !available {
			return err
		}
	}
	rows, err := q.QueryContext(ctx, `SELECT m.user_id, m.level, t.reference_concurrency
		FROM user_membership_status m
		LEFT JOIN membership_tiers t ON t.level = m.level
		WHERE m.user_id = ANY($1::bigint[])`, pq.Array(ids))
	var missing *pq.Error
	if errors.As(err, &missing) && missing.Code == "42P01" {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var level int
		var tierConcurrency sql.NullInt64
		if err := rows.Scan(&id, &level, &tierConcurrency); err != nil {
			return err
		}
		user := users[id]
		if user == nil {
			continue
		}
		user.MembershipLevel = level
		if tierConcurrency.Valid {
			v := int(tierConcurrency.Int64)
			user.MembershipConcurrency = &v
		} else {
			user.MembershipConcurrency = nil
		}
	}
	return rows.Err()
}

// One bounded read for this page, not one recharge query per user.
func (r *userRepository) loadMembershipLevels(ctx context.Context, ids []int64, users map[int64]*service.User) error {
	return loadUsersMembershipStatus(ctx, r.client, r.sql, ids, users)
}

type membershipReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

const tierColumns = `t.level, t.display_name, t.required_recharge, t.reference_concurrency, t.benefit_note, t.media_storage_quota_mb, t.media_retention_days, t.max_custom_voices`

func readCatalog(ctx context.Context, db membershipReader) (result *service.MembershipCatalog, err error) {
	rows, err := db.QueryContext(ctx, `SELECT s.revision, `+tierColumns+`
		FROM membership_catalog_state s CROSS JOIN membership_tiers t ORDER BY t.level`)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			result = nil
			err = errors.Join(err, closeErr)
		}
	}()
	var catalog service.MembershipCatalog
	for rows.Next() {
		var t service.MembershipTier
		if err := rows.Scan(&catalog.Revision, &t.Level, &t.DisplayName, &t.RequiredRecharge, &t.ReferenceConcurrency, &t.BenefitNote, &t.MediaStorageQuotaMB, &t.MediaRetentionDays, &t.MaxCustomVoices); err != nil {
			return nil, err
		}
		catalog.Tiers = append(catalog.Tiers, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(catalog.Tiers) != service.HighestMembershipLevel+1 {
		return nil, fmt.Errorf("incomplete membership catalog")
	}
	return &catalog, nil
}

func (r *membershipRepository) Catalog(ctx context.Context) (*service.MembershipCatalog, error) {
	return readCatalog(ctx, r.db)
}

func membershipCatalogConcurrencyChanged(before, after []service.MembershipTier) bool {
	if len(before) != len(after) {
		return true
	}
	for i := range before {
		if !sameFloat64Ptr(before[i].RequiredRecharge, after[i].RequiredRecharge) ||
			!sameIntPtr(before[i].ReferenceConcurrency, after[i].ReferenceConcurrency) {
			return true
		}
	}
	return false
}

func sameFloat64Ptr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func enqueueMembershipConcurrencyInvalidationTx(ctx context.Context, tx *sql.Tx, userID *int64) error {
	var hasOutbox, hasAPIKeys, hasBaselines, hasSources bool
	if err := tx.QueryRowContext(ctx, `SELECT
		to_regclass('auth_cache_invalidation_outbox') IS NOT NULL,
		to_regclass('api_keys') IS NOT NULL,
		to_regclass('payment_refund_concurrency_baselines') IS NOT NULL,
		to_regclass('payment_refund_benefit_sources') IS NOT NULL`).
		Scan(&hasOutbox, &hasAPIKeys, &hasBaselines, &hasSources); err != nil {
		return err
	}
	if hasOutbox && hasAPIKeys {
		var err error
		if userID == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO auth_cache_invalidation_outbox (cache_key)
				SELECT encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
				FROM api_keys AS k
				WHERE k.deleted_at IS NULL AND k.key <> ''`)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO auth_cache_invalidation_outbox (cache_key)
				SELECT encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
				FROM api_keys AS k
				WHERE k.user_id = $1 AND k.deleted_at IS NULL AND k.key <> ''`, *userID)
		}
		if err != nil {
			return err
		}
	}
	if hasBaselines {
		var err error
		if userID == nil {
			if hasSources {
				_, err = tx.ExecContext(ctx, `UPDATE payment_refund_concurrency_baselines
					SET fence_revision = fence_revision + 1, updated_at = CURRENT_TIMESTAMP
					WHERE user_id IN (
						SELECT b.user_id
						FROM payment_refund_concurrency_baselines b
						WHERE EXISTS (
							SELECT 1 FROM payment_refund_benefit_sources s WHERE s.user_id = b.user_id
						)
						ORDER BY b.user_id
						FOR UPDATE
					)`)
			}
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE payment_refund_concurrency_baselines
				SET fence_revision = fence_revision + 1, updated_at = CURRENT_TIMESTAMP
				WHERE user_id = $1`, *userID)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *membershipRepository) PublishCatalog(ctx context.Context, catalog service.MembershipCatalog) (*service.MembershipCatalog, error) {
	if err := catalog.Validate(); err != nil {
		return nil, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Claim this edition before touching a tier. Concurrent editors can't publish a mix of their drafts.
	err = tx.QueryRowContext(ctx, `UPDATE membership_catalog_state SET revision=revision+1 WHERE singleton AND revision=$1 RETURNING revision`, catalog.Revision).Scan(&catalog.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrMembershipCatalogConflict
	}
	if err != nil {
		return nil, err
	}
	previous, err := readCatalog(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, t := range catalog.Tiers {
		res, err := tx.ExecContext(ctx, `UPDATE membership_tiers SET display_name=$2, required_recharge=$3, reference_concurrency=$4, benefit_note=$5, media_storage_quota_mb=$6, media_retention_days=$7, max_custom_voices=$8 WHERE level=$1`, t.Level, t.DisplayName, t.RequiredRecharge, t.ReferenceConcurrency, t.BenefitNote, t.MediaStorageQuotaMB, t.MediaRetentionDays, t.MaxCustomVoices)
		if err != nil {
			return nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n != 1 {
			return nil, fmt.Errorf("missing membership level %d", t.Level)
		}
	}
	if membershipCatalogConcurrencyChanged(previous.Tiers, catalog.Tiers) {
		if err := enqueueMembershipConcurrencyInvalidationTx(ctx, tx, nil); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &catalog, nil
}

func readMembership(ctx context.Context, db membershipReader, userID int64) (*service.Membership, error) {
	var m service.Membership
	var currentTierConcurrency *int
	// One statement keeps the resolved level, next threshold and account limit in one snapshot.
	rows, err := db.QueryContext(ctx, `WITH account AS MATERIALIZED (
		SELECT m.*, u.concurrency FROM user_membership_status m JOIN users u ON u.id=m.user_id WHERE m.user_id=$1)
		SELECT a.level, a.automatic_level, a.manual_level, a.total_recharged, a.assignment_reason, a.concurrency, `+tierColumns+`,
		t.required_recharge - a.total_recharged FROM account a CROSS JOIN membership_tiers t ORDER BY t.level`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var tier service.MembershipTier
		var remaining *float64
		if err := rows.Scan(&m.Level, &m.AutomaticLevel, &m.ManualLevel, &m.TotalRecharged, &m.AssignmentReason, &m.AccountConcurrency, &tier.Level, &tier.DisplayName, &tier.RequiredRecharge, &tier.ReferenceConcurrency, &tier.BenefitNote, &tier.MediaStorageQuotaMB, &tier.MediaRetentionDays, &tier.MaxCustomVoices, &remaining); err != nil {
			return nil, err
		}
		if tier.Level == m.Level {
			currentTierConcurrency = tier.ReferenceConcurrency
		}
		// Subtract in PostgreSQL NUMERIC, before rounding either balance to a JSON number.
		if m.ManualLevel == nil && m.NextUpgrade == nil && tier.Level > m.AutomaticLevel && remaining != nil && *remaining > 0 {
			m.NextUpgrade = &service.MembershipUpgrade{Level: tier.Level, Target: *tier.RequiredRecharge, Remaining: *remaining}
		}
		m.Tiers = append(m.Tiers, tier)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(m.Tiers) == 0 {
		return nil, service.ErrUserNotFound
	}
	m.EffectiveConcurrency = service.ResolveEffectiveConcurrency(m.AccountConcurrency, currentTierConcurrency)
	return &m, nil
}

func (r *membershipRepository) Get(ctx context.Context, userID int64) (*service.Membership, error) {
	return readMembership(ctx, r.db, userID)
}

func (r *membershipRepository) SetOverride(ctx context.Context, userID, actorID int64, level *int, reason string) (*service.Membership, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize assign/restore even when there is no override row yet, and do not
	// assign to a deleted account. This locks the identity but does not update it.
	var liveID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, userID).Scan(&liveID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if level == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM user_membership_overrides WHERE user_id=$1`, userID)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO user_membership_overrides (user_id, level, assigned_by, reason)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id) DO UPDATE SET level=excluded.level, assigned_by=excluded.assigned_by,
			reason=excluded.reason, updated_at=CURRENT_TIMESTAMP`, userID, *level, actorID, reason)
	}
	if err != nil {
		return nil, err
	}
	if err := enqueueMembershipConcurrencyInvalidationTx(ctx, tx, &userID); err != nil {
		return nil, err
	}
	m, err := readMembership(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return m, nil
}
