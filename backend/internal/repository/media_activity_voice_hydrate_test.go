package repository

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestHydrateMissingMediaSpecsBackfillsVoiceEnrollMetadataAndBilling(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)

	alreadyAmt := 0.5
	items := []service.MediaActivityEntry{
		{
			// Personal historical voice enrollment missing model, voice name, charged_amount, currency.
			UserID:      89,
			Operation:   service.MediaActivityOpVoiceEnroll,
			OperationID: "op-personal-paid",
			ResourceID:  "cv_personal_paid",
			Status:      service.MediaActivityStatusSucceeded,
		},
		{
			// Team voice created by member 89 (owned by team principal 900); operation_id missing on row, discovered via user_custom_voices.
			UserID:     89,
			Operation:  service.MediaActivityOpVoiceEnroll,
			ResourceID: "cv_team_paid",
			Status:     service.MediaActivityStatusSucceeded,
		},
		{
			// Historical zero-cost enrollment should still hydrate charged_amount=0 and currency.
			UserID:      89,
			Operation:   service.MediaActivityOpVoiceEnroll,
			OperationID: "op-personal-free",
			ResourceID:  "cv_personal_free",
			Status:      service.MediaActivityStatusSucceeded,
		},
		{
			// Cross-tenant voice owned and created by user 77; must never leak to user 99.
			UserID:      99,
			Operation:   service.MediaActivityOpVoiceEnroll,
			OperationID: "op-other-tenant",
			ResourceID:  "cv_other_tenant",
			Status:      service.MediaActivityStatusSucceeded,
		},
		{
			// Already fully populated entry should remain unchanged and skipped.
			UserID:        89,
			Operation:     service.MediaActivityOpVoiceEnroll,
			OperationID:   "op-already-done",
			ResourceID:    "cv_already_done",
			Model:         "qwen-audio-3.1-tts-plus",
			Status:        service.MediaActivityStatusSucceeded,
			ChargedAmount: &alreadyAmt,
			Currency:      "CNY",
			Meta: &service.MediaActivityMeta{
				VoiceName:   "已完成音色",
				CustomVoice: true,
			},
		},
	}

	voiceRows := sqlmock.NewRows([]string{
		"public_id", "user_id", "created_by_user_id", "target_model", "preferred_name", "enrollment_operation_id", "status",
	}).
		AddRow("cv_personal_paid", int64(89), int64(89), "qwen-audio-3.1-tts-plus", "主理人旁白", "op-personal-paid", "ready").
		AddRow("cv_team_paid", int64(900), int64(89), "qwen-audio-3.1-tts-plus", "团队品牌音色", "op-team-paid", "ready").
		AddRow("cv_personal_free", int64(89), int64(89), "qwen-audio-3.1-tts-plus", "早期免费声纹", "op-personal-free", "ready").
		AddRow("cv_other_tenant", int64(77), int64(77), "qwen-audio-3.1-tts-plus", "他人隐私声纹", "op-other-tenant", "ready")

	mock.ExpectQuery(`SELECT\s+public_id, user_id, COALESCE\(created_by_user_id, user_id\),\s+COALESCE\(target_model, ''\), COALESCE\(preferred_name, ''\),\s+COALESCE\(enrollment_operation_id, ''\), COALESCE\(status, ''\)\s+FROM user_custom_voices\s+WHERE public_id = ANY\(\$1\)`).
		WillReturnRows(voiceRows)

	usageRows := sqlmock.NewRows([]string{"request_id", "user_id", "actual_cost", "currency"}).
		AddRow("op-personal-paid", int64(89), 0.5, "CNY").
		AddRow("op-team-paid", int64(900), 0.5, "CNY").
		AddRow("op-personal-free", int64(89), 0.0, "CNY").
		AddRow("op-other-tenant", int64(77), 0.5, "CNY")

	mock.ExpectQuery(`SELECT\s+request_id, user_id, COALESCE\(actual_cost, 0\)::double precision, COALESCE\(currency, ''\)\s+FROM usage_logs\s+WHERE request_id = ANY\(\$1\)\s+AND model = 'voice_enrollment'`).
		WillReturnRows(usageRows)

	r := &mediaActivityRepository{db: db}
	r.hydrateMissingMediaSpecs(t.Context(), tx, items)

	// 1. Personal paid voice hydrated completely.
	require.Equal(t, "qwen-audio-3.1-tts-plus", items[0].Model)
	require.NotNil(t, items[0].Meta)
	require.Equal(t, "主理人旁白", items[0].Meta.VoiceName)
	require.True(t, items[0].Meta.CustomVoice)
	require.NotNil(t, items[0].ChargedAmount)
	require.InDelta(t, 0.5, *items[0].ChargedAmount, 1e-9)
	require.Equal(t, "CNY", items[0].Currency)

	// 2. Team voice created by member 89 hydrated via created_by_user_id + principal usage log.
	require.Equal(t, "qwen-audio-3.1-tts-plus", items[1].Model)
	require.NotNil(t, items[1].Meta)
	require.Equal(t, "团队品牌音色", items[1].Meta.VoiceName)
	require.NotNil(t, items[1].ChargedAmount)
	require.InDelta(t, 0.5, *items[1].ChargedAmount, 1e-9)
	require.Equal(t, "CNY", items[1].Currency)

	// 3. Historical zero-cost enrollment hydrated as 0 CNY instead of blank.
	require.NotNil(t, items[2].ChargedAmount)
	require.InDelta(t, 0.0, *items[2].ChargedAmount, 1e-9)
	require.Equal(t, "CNY", items[2].Currency)

	// 4. Cross-tenant entry stays untouched.
	require.Empty(t, items[3].Model)
	require.Nil(t, items[3].Meta)
	require.Nil(t, items[3].ChargedAmount)
	require.Empty(t, items[3].Currency)

	// 5. Already populated row untouched.
	require.Equal(t, "qwen-audio-3.1-tts-plus", items[4].Model)
	require.NotNil(t, items[4].ChargedAmount)
	require.InDelta(t, 0.5, *items[4].ChargedAmount, 1e-9)

	mock.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}
