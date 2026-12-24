package repository

import (
	"crypto/sha256"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestCLITeamAttributionRequestID(t *testing.T) {
	for _, ref := range []string{"cli_batch_image", "cli_video", "cli_bgm", "cli_tts_reconcile", "cli_voice_reconcile"} {
		id := strings.Repeat("x", 127-len(ref))
		require.Equal(t, ref+":"+id, cliTeamAttributionRequestID(" "+ref, id+"\n"))
		long := id + "图"
		require.Equal(t, fmt.Sprintf("%s:%x", ref, sha256.Sum256([]byte(ref+":"+long))), cliTeamAttributionRequestID(ref, long))
	}
	require.Len(t, cliTeamAttributionRequestID(strings.Repeat("a", 40), strings.Repeat("b", 100)), 97)
}

const mediaInsert = `INSERT INTO team_usage_attributions .*\$1, \$2, 0, \$3, \$4, .*SELECT platform FROM groups WHERE id = \$4.*\$9, \$10, \$10, \$10, \$10, NOW\(\).*ON CONFLICT \(request_id, api_key_id\) DO NOTHING`

func TestCLITeamAttributionDefaultsAndGatewayExclusion(t *testing.T) {
	db, mock := newSQLMock(t)
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	amount := decimal.NewFromInt(2)
	for _, tc := range []struct {
		team, cost int64
		ref, id    string
	}{{0, 2, "cli_bgm", "id"}, {7, 0, "cli_video", "id"}, {7, -1, "cli_video", "id"}, {7, 2, " ", "id"}, {7, 2, "cli_bgm", " "}, {7, 2, " cli_gateway ", "id"}} {
		require.NoError(t, recordCLITeamAttributionTx(t.Context(), tx, tc.team, 42, tc.ref, tc.id, decimal.NewFromInt(tc.cost), nil))
	}
	for ref, mode := range map[string]string{"cli_batch_image": "image", "cli_video": "video", "cli_bgm": "bgm", "cli_tts_reconcile": "tts", "cli_voice_reconcile": "voice_enrollment", "other": "per_request"} {
		mock.ExpectExec(mediaInsert).WithArgs(7, ref+":id", nil, nil, "", "", mode, 0, "2", "2").WillReturnResult(sqlmock.NewResult(0, 0))
		require.NoError(t, recordCLITeamAttributionTx(t.Context(), tx, 7, 0, ref, "id", amount, nil))
	}
	zero := int64(0)
	meta := &cliTeamAttributionMeta{GroupID: &zero, BillingMode: strings.Repeat("a", 21), TotalCost: amount.Neg()}
	mock.ExpectExec(mediaInsert).WithArgs(7, "cli_video:id", 42, nil, "", "", strings.Repeat("a", 20), 0, "2", "2").WillReturnResult(sqlmock.NewResult(1, 1))
	require.NoError(t, recordCLITeamAttributionTx(t.Context(), tx, 7, 42, "cli_video", "id", amount, meta))
	cmd := &service.UsageBillingCommand{RequestID: "original", UserID: 42, APIKeyID: -1}
	require.NoError(t, recordCLIGatewayTeamAttributionTx(t.Context(), tx, 7, cmd))
	cmd.APIKeyID, cmd.BalanceCost, cmd.InputTokens = 19, 2, 17
	mock.ExpectExec(`INSERT INTO team_usage_attributions`).WithArgs(7, "original", 19, 42, nil, "", "", "per_request", 17, 0, 0, 0, 0, "2").WillReturnResult(sqlmock.NewResult(1, 1))
	require.NoError(t, recordCLIGatewayTeamAttributionTx(t.Context(), tx, 7, cmd))
	mock.ExpectCommit()
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func expectMediaLedger(mock sqlmock.Sqlmock) {
	for range 4 {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectExec(`INSERT INTO team_wallet_ledger`).WillReturnResult(sqlmock.NewResult(0, 1))
}

func expectMediaHold(mock sqlmock.Sqlmock, ref, status, actual string) {
	mock.ExpectQuery(`SELECT h.status, h.team_id.*FROM cli_team_budget_holds`).WithArgs(ref).
		WillReturnRows(sqlmock.NewRows([]string{"status", "team", "principal", "member", "day", "month", "held"}).AddRow(status, 7, 900, 42, "2026-12-24", "2026-12", "2"))
	if status == "settled" {
		mock.ExpectQuery(`SELECT COALESCE\(balance, 0\)`).WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen"}).AddRow(98, 0))
		return
	}
	mock.ExpectQuery(`UPDATE users SET balance = balance -`).WithArgs("2", actual, 900).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen"}).AddRow(98, 0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds SET status = 'settled'`).WillReturnResult(sqlmock.NewResult(0, 1))
	if actual == "0" {
		for range 4 {
			mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
		}
		return
	}
	expectMediaLedger(mock)
}

func TestCLITeamMediaCaptureSkipsSettledAndZero(t *testing.T) {
	db, mock := newSQLMock(t)
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	expectMediaHold(mock, "bgm:one", "settled", "2")
	_, _, err = cliTeamCaptureHoldTx(t.Context(), tx, 7, 900, 42, "bgm:one", 2, 2, "cli_bgm", "one")
	require.NoError(t, err)
	expectMediaHold(mock, "bgm:two", "held", "0")
	_, _, err = cliTeamCaptureHoldTx(t.Context(), tx, 7, 900, 42, "bgm:two", 2, 0, "cli_bgm", "two")
	require.NoError(t, err)
	mock.ExpectCommit()
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLITeamMediaBatchImageCapture(t *testing.T) {
	db, mock := newSQLMock(t)
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	mock.ExpectQuery(`INSERT INTO usage_billing_dedup`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	for _, query := range []string{`SELECT request_fingerprint FROM usage_billing_dedup_archive`, `SELECT 1 FROM usage_billing_dedup`, `SELECT 1 FROM usage_billing_dedup_archive`} {
		mock.ExpectQuery(query).WillReturnRows(sqlmock.NewRows([]string{"empty"}))
	}
	expectMediaHold(mock, "batch_image:batch", "held", "1.5")
	mock.ExpectExec(mediaInsert).WithArgs(7, "cli_batch_image:batch", 42, 18, "provider", "image-model", "image", 3, "1.5", "1.5").WillReturnResult(sqlmock.NewResult(1, 1))
	team, group := int64(7), int64(18)
	_, err = captureBatchImageWallet(t.Context(), tx, &service.BatchImageBalanceHoldCommand{
		BatchID: "batch", UserID: 42, BillingUserID: 900, TeamID: &team, HoldAmount: 2, ActualAmount: 1.5,
		GroupID: &group, Platform: "provider", Model: "image-model", ImageCount: 3,
	})
	require.NoError(t, err)
	mock.ExpectCommit()
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLITeamMediaVideoSettlement(t *testing.T) {
	for _, table := range []videoJobTable{goodPutVideoTable, workBuddyVideoTable, hiAPIVideoTable, museStudioVideoTable, ccVideoTable} {
		t.Run(string(table), func(t *testing.T) {
			db, mock := newSQLMock(t)
			mock.ExpectBegin()
			tx, err := db.Begin()
			require.NoError(t, err)
			team := int64(7)
			job := service.DurableVideoJob{ID: "job", State: "completed", TeamID: &team, UserID: 42, BillingUserID: 900, GroupID: 18, Model: "video-model", HoldAmount: 2, ReferenceAmount: 6, Seconds: 10}
			actual, total := "2", "6"
			if table == goodPutVideoTable || table == workBuddyVideoTable {
				job.BilledSeconds, actual, total = 5, "1", "3"
				mock.ExpectQuery(`SELECT round\(hold_amount.*FROM ` + string(table)).WillReturnRows(sqlmock.NewRows([]string{"hold", "reference", "quota"}).AddRow(actual, total, 0))
			}
			expectMediaHold(mock, "video:"+string(table)+":job", "held", actual)
			mock.ExpectExec(mediaInsert).WithArgs(7, "cli_video:job", 42, 18, "", "video-model", "video", 0, total, actual).WillReturnResult(sqlmock.NewResult(1, 1))
			ledger := videoJobLedger{&usageBillingRepository{db: db}, table}
			require.NoError(t, ledger.applyVideoJobSettlement(t.Context(), tx, job, false))
			mock.ExpectCommit()
			require.NoError(t, tx.Commit())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestCLITeamDigitalHumanAttributionFailureRollsBack(t *testing.T) {
	db, mock := newSQLMock(t)
	mock.ExpectBegin()
	now := time.Now()
	job := []driver.Value{"dh", "public", "native", 42, 900, 7, 0, 18, 0, "dh-model", "lite", 10, "720p", "", "", "",
		2, 6, 1, "CNY", 1, 0, false, false, 0, "completed", "provider", 10, 0, "", "", "", "object",
		nil, "studio", now, now, false, "", 0, now, "", "", "", ""}
	mock.ExpectQuery(`UPDATE digital_human_video_jobs`).WillReturnRows(sqlmock.NewRows(make([]string, len(job))).AddRow(job...))
	expectMediaHold(mock, "video:digital_human_video_jobs:dh", "held", "2")
	failure := errors.New("attribution unavailable")
	mock.ExpectExec(mediaInsert).WithArgs(7, "cli_video:dh", 42, 18, "", "dh-model", "video", 0, "6", "2").WillReturnError(failure)
	mock.ExpectRollback()
	ledger := digitalHumanVideoLedger{&usageBillingRepository{db: db}}
	applied, err := ledger.transitionDigitalHumanJob(t.Context(), "dh", "completed", "", "", "object", "", "", "", 10, 0)
	require.ErrorIs(t, err, failure)
	require.False(t, applied)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLITeamMediaBGM(t *testing.T) {
	for _, spare := range []bool{false, true} {
		t.Run(fmt.Sprintf("spare=%t", spare), func(t *testing.T) {
			db, mock := newSQLMock(t)
			repo := &canvasAudioAssetRepository{db: db}
			team, request := int64(7), "req"
			asset := &service.CanvasAudioAsset{ID: "song", UserID: 42, Model: "music", Status: service.CanvasAudioStatusCompleted,
				BillingRequestID: &request, Metadata: &service.CanvasAudioMetadata{FromSparePool: spare}}
			mock.ExpectBegin()
			if spare {
				t.Cleanup(service.SetCLITeamInflightReadersForTest(mockRepoBudgetInflight{}, mockRepoWalletInflight{}))
				mock.ExpectQuery(`SELECT EXISTS .*FROM team_principals`).WillReturnRows(sqlmock.NewRows([]string{"principal"}).AddRow(false))
				mock.ExpectExec(`INSERT INTO canvas_bgm_jobs`).WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectExec(`UPDATE canvas_bgm_jobs SET hold_amount`).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectQuery(`SELECT t.principal_user_id.*FROM teams t`).WillReturnRows(sqlmock.NewRows([]string{"principal", "status", "billing", "overage", "tz", "day", "month", "models"}).
					AddRow(900, "active", "balance", "block", "Asia/Shanghai", 0, 0, []byte("[]")))
				mock.ExpectQuery(`SELECT status, COALESCE.*FROM team_members`).WillReturnRows(sqlmock.NewRows([]string{"status", "enabled", "day", "month", "models"}).AddRow("active", true, nil, nil, []byte("[]")))
				mock.ExpectQuery(`SELECT COALESCE\(u.balance`).WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen", "bonus"}).AddRow(100, 0, 0))
				mock.ExpectQuery(`SELECT COALESCE\(SUM\(reserved_wallet`).WillReturnRows(sqlmock.NewRows([]string{"reserved"}).AddRow(0))
				mock.ExpectQuery(`UPDATE users SET balance`).WithArgs(900, "2").WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(98))
				expectMediaLedger(mock)
			} else {
				mock.ExpectQuery(`UPDATE canvas_bgm_jobs .*RETURNING hold_amount, .*team_id, group_id`).WillReturnRows(sqlmock.NewRows([]string{"amount", "principal", "team", "group"}).AddRow(2, 900, team, 18))
				expectMediaHold(mock, "bgm:song", "held", "2")
			}
			mock.ExpectExec(mediaInsert).WithArgs(team, "cli_bgm:song", 42, 18, "", "music", "bgm", 0, "2", "2").WillReturnResult(sqlmock.NewResult(1, 1))
			if spare {
				mock.ExpectExec(`INSERT INTO canvas_audio_assets`).WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
				_, submit, err := repo.ReserveBGM(t.Context(), asset, service.BGMReservation{TeamID: &team, BillingUserID: 900, GroupID: 18, FullCost: 2})
				require.NoError(t, err)
				require.False(t, submit)
			} else {
				mock.ExpectExec(`UPDATE canvas_audio_assets`).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
				applied, err := repo.FinishBGM(t.Context(), asset, nil, nil, "lease")
				require.NoError(t, err)
				require.True(t, applied)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestCLITeamManualAttribution(t *testing.T) {
	for _, tc := range []struct {
		source, hold, ref, mode string
	}{
		{service.FrozenHoldSourceCanvasBGM, "bgm:job", "cli_bgm", "bgm"},
		{service.FrozenHoldSourceGoodPutVideo, "video:goodput_video_jobs:job", "cli_video", "video"},
		{service.FrozenHoldSourceCLITeamSync, "tts:job", "cli_tts_reconcile", "tts"},
		{service.FrozenHoldSourceCLITeamSync, "voice:job", "cli_voice_reconcile", "voice_enrollment"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			db, mock := newSQLMock(t)
			mock.ExpectBegin()
			old := time.Now().Add(-time.Hour)
			input := service.ReleaseFrozenHoldInput{Source: tc.source, RecordID: "job", Action: service.FrozenHoldActionConfirmCaptured}
			var group driver.Value = int64(18)
			model := "media"
			switch tc.source {
			case service.FrozenHoldSourceCanvasBGM:
				mock.ExpectQuery(`FROM canvas_bgm_jobs j LEFT JOIN canvas_audio_assets.*FOR UPDATE OF j`).WillReturnRows(sqlmock.NewRows([]string{"id", "state", "held", "deadline", "user", "team", "group", "model"}).AddRow("job", "unknown", "2", old, 42, 7, group, model))
				mock.ExpectExec(`UPDATE canvas_bgm_jobs`).WillReturnResult(sqlmock.NewResult(0, 1))
			case service.FrozenHoldSourceGoodPutVideo:
				mock.ExpectQuery(`FROM goodput_video_jobs .*FOR UPDATE`).WillReturnRows(sqlmock.NewRows([]string{"id", "state", "public", "native", "held", "currency", "key", "group", "model", "studio", "created", "user", "team"}).AddRow("job", "review", "p", "n", "2", "CNY", 0, group, model, "", old, 42, 7))
				mock.ExpectExec(`UPDATE goodput_video_jobs`).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(`UPDATE ops_alert_events`).WillReturnResult(sqlmock.NewResult(0, 1))
			case service.FrozenHoldSourceCLITeamSync:
				group, model, input.RecordID = nil, "", tc.hold
				mock.ExpectQuery(`SELECT h.team_id, t.principal_user_id`).WillReturnRows(sqlmock.NewRows([]string{"team", "principal"}).AddRow(7, 900))
				if tc.mode == "voice_enrollment" {
					mock.ExpectQuery(`SELECT status, deleted_at FROM teams`).WillReturnRows(sqlmock.NewRows([]string{"status", "deleted"}).AddRow("active", nil))
					mock.ExpectQuery(`FROM user_custom_voices`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
				}
				mock.ExpectQuery(`SELECT h.member_user_id, h.status`).WillReturnRows(sqlmock.NewRows([]string{"user", "status", "amount", "created"}).AddRow(42, "held", "2", old))
				mock.ExpectQuery(`SELECT EXISTS.*usage_billing_dedup_archive`).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
				mock.ExpectQuery(`SELECT status FROM cli_idempotency_keys`).WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("pending_reconcile"))
			}
			expectMediaHold(mock, tc.hold, "held", "2")
			failure := errors.New("attribution unavailable")
			mock.ExpectExec(mediaInsert).WithArgs(7, tc.ref+":job", 42, group, "", model, tc.mode, 0, "2", "2").WillReturnError(failure)
			mock.ExpectRollback()
			_, err := (&userRepository{sql: db}).ReleaseUserFrozenHold(t.Context(), 900, input)
			require.ErrorIs(t, err, failure)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
