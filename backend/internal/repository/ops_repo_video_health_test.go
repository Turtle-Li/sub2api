package repository

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCCVideoHealthQuietKinds(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	quiet := regexp.QuoteMeta(`('tier_unavailable','model_delisted','model_cooldown')`)
	ok := sqlmock.NewResult(0, 1)
	mock.ExpectExec(`DELETE FROM cc_video_health_signals WHERE expires_at`).WillReturnResult(ok)
	mock.ExpectExec(`UPDATE ops_alert_events e SET status='resolved'.*status='firing'.*split_part\(e.cc_video_health_key,':',1\) IN ` + quiet + ` OR NOT EXISTS`).WithArgs(42).WillReturnResult(ok)
	mock.ExpectExec(`INSERT INTO ops_alert_events.*FROM cc_video_health_signals WHERE kind NOT IN `+quiet+` AND NOT EXISTS`).WithArgs(42, "P0", sqlmock.AnyArg()).WillReturnResult(ok)
	require.NoError(t, syncCCHealth(t.Context(), tx, &service.OpsAlertRule{ID: 42, Severity: "P0"}))
	require.NoError(t, mock.ExpectationsWereMet())
}
