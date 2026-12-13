//go:build unit

package repository

import (
	"errors"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestMembershipCatalogPreservesScanAndCloseErrors(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	closeErr := errors.New("closing membership rows failed")
	rows := sqlmock.NewRows([]string{"revision", "level", "display_name", "required_recharge", "reference_concurrency", "benefit_note", "media_storage_quota_mb", "media_retention_days", "max_custom_voices"}).
		AddRow(1, "not-a-level", "", nil, nil, "", nil, nil, nil).CloseError(closeErr)
	mock.ExpectQuery("FROM membership_catalog_state").WillReturnRows(rows).RowsWillBeClosed()
	mock.ExpectClose()
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		require.NoError(t, mock.ExpectationsWereMet())
	})

	catalog, err := readCatalog(t.Context(), db)
	require.Nil(t, catalog)
	require.ErrorContains(t, err, `name "level"`)
	require.ErrorIs(t, err, closeErr)
}

func TestLoadUsersMembershipStatusHydratesFloorAndDegradesOnMissingView(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() {
		_ = client.Close()
		require.NoError(t, mock.ExpectationsWereMet())
	})

	u1 := &service.User{ID: 11, Concurrency: 3}
	u2 := &service.User{ID: 12, Concurrency: 20}
	users := map[int64]*service.User{11: u1, 12: u2}

	pattern := `SELECT m\.user_id, m\.level, t\.reference_concurrency`
	mock.ExpectQuery(pattern).WithArgs("{11,12}").WillReturnRows(
		sqlmock.NewRows([]string{"user_id", "level", "reference_concurrency"}).
			AddRow(11, 2, 10).
			AddRow(12, 1, nil),
	)
	require.NoError(t, loadUsersMembershipStatus(t.Context(), client, db, []int64{11, 12}, users))
	require.Equal(t, 2, u1.MembershipLevel)
	require.NotNil(t, u1.MembershipConcurrency)
	require.Equal(t, 10, *u1.MembershipConcurrency)
	require.Equal(t, 10, u1.EffectiveConcurrency())
	require.Equal(t, 1, u2.MembershipLevel)
	require.Nil(t, u2.MembershipConcurrency)
	require.Equal(t, 20, u2.EffectiveConcurrency())

	// Missing relation (42P01) degrades safely without error.
	mock.ExpectQuery(pattern).WithArgs("{11,12}").WillReturnError(&pq.Error{Code: "42P01"})
	require.NoError(t, loadUsersMembershipStatus(t.Context(), client, db, []int64{11, 12}, users))
}

func TestMembershipCatalogPublishEnqueuesInvalidationOnlyWhenConcurrencyOrThresholdChanges(t *testing.T) {
	threshold := 500.0
	conc10 := 10
	conc12 := 12

	base := make([]service.MembershipTier, service.HighestMembershipLevel+1)
	for i := range base {
		base[i] = service.MembershipTier{Level: i}
	}
	base[2].RequiredRecharge = &threshold
	base[2].ReferenceConcurrency = &conc10

	cosmetic := append([]service.MembershipTier(nil), base...)
	cosmetic[2].DisplayName = "尊享黄金"
	require.False(t, membershipCatalogConcurrencyChanged(base, cosmetic))

	concurrencyChanged := append([]service.MembershipTier(nil), base...)
	concurrencyChanged[2].ReferenceConcurrency = &conc12
	require.True(t, membershipCatalogConcurrencyChanged(base, concurrencyChanged))

	// Verify PublishCatalog writes auth_cache_invalidation_outbox and bumps fence_revision in the same transaction.
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		require.NoError(t, mock.ExpectationsWereMet())
	})

	mock.ExpectBegin()
	mock.ExpectQuery(`UPDATE membership_catalog_state SET revision=revision\+1`).
		WithArgs(int64(2)).
		WillReturnRows(sqlmock.NewRows([]string{"revision"}).AddRow(int64(3)))
	prevRows := sqlmock.NewRows([]string{"revision", "level", "display_name", "required_recharge", "reference_concurrency", "benefit_note", "media_storage_quota_mb", "media_retention_days", "max_custom_voices"})
	for _, tier := range base {
		prevRows.AddRow(int64(3), tier.Level, tier.DisplayName, tier.RequiredRecharge, tier.ReferenceConcurrency, tier.BenefitNote, tier.MediaStorageQuotaMB, tier.MediaRetentionDays, tier.MaxCustomVoices)
	}
	mock.ExpectQuery(`FROM membership_catalog_state`).WillReturnRows(prevRows)
	for range concurrencyChanged {
		mock.ExpectExec(`UPDATE membership_tiers SET display_name=`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectQuery(`to_regclass\('auth_cache_invalidation_outbox'\)`).
		WillReturnRows(sqlmock.NewRows([]string{"o", "k", "b", "s"}).AddRow(true, true, true, true))
	mock.ExpectExec(`INSERT INTO auth_cache_invalidation_outbox`).WillReturnResult(sqlmock.NewResult(0, 5))
	mock.ExpectExec(`UPDATE payment_refund_concurrency_baselines`).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	store := NewMembershipRepository(db)
	published, err := store.PublishCatalog(t.Context(), service.MembershipCatalog{Revision: 2, Tiers: concurrencyChanged})
	require.NoError(t, err)
	require.Equal(t, int64(3), published.Revision)
}
