package repository

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestFinishBGMIncompleteDualRefundsHoldOnce(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	r := &canvasAudioAssetRepository{db: db}
	a := &service.CanvasAudioAsset{ID: "a", UserID: 42, Status: service.CanvasAudioStatusFailed,
		Metadata: &service.CanvasAudioMetadata{BGMMode: service.BGMModeCustomDual}}
	const held = 0.06
	for _, first := range []bool{true, false} {
		mock.ExpectBegin()
		rows := sqlmock.NewRows([]string{"hold_amount", "billing_user_id", "team_id", "group_id"})
		if first {
			rows.AddRow(held, a.UserID, nil, 7)
		}
		mock.ExpectQuery(`UPDATE canvas_bgm_jobs SET state=\$3,actual_amount=CASE WHEN \$3='completed' THEN hold_amount ELSE 0 END,.*poll_token::text=\$4.*RETURNING hold_amount, COALESCE\(billing_user_id, user_id\), team_id`).
			WithArgs(a.ID, a.UserID, a.Status, "lease").WillReturnRows(rows)
		if first {
			mock.ExpectExec(`UPDATE users SET balance=balance\+\$3,frozen_balance=COALESCE\(frozen_balance,0\)-\$2`).
				WithArgs(a.UserID, held, held).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec(`UPDATE canvas_audio_assets SET status = \$3`).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
		} else {
			mock.ExpectRollback()
		}
		applied, err := r.FinishBGM(t.Context(), a, nil, nil, "lease")
		require.NoError(t, err)
		require.Equal(t, first, applied)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
