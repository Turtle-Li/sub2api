//go:build unit

package repository

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoStudioBooleanParametersJSONBRoundTrip(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	store := &apiKeyRepository{sql: db}

	audio, watermark, promptExtend := false, true, false
	j := service.VideoStudioJob{ID: "01636b55-d5ba-46a0-87d8-292de0c73810", UserID: 2, GroupID: 3,
		Model: service.GoodPutWanVideoModel, Seconds: 5, Size: "1280x720", Fingerprint: "private-fingerprint",
		Parameters: &service.VideoStudioParameters{MaterialMode: "text", Audio: &audio, Watermark: &watermark, PromptExtend: &promptExtend}}
	const stored = `{"material_mode":"text","reference_count":0,"audio":false,"watermark":true,"prompt_extend":false}`
	mock.ExpectExec(`INSERT INTO video_studio_jobs`).
		WithArgs(j.UserID, j.ID, j.KeyID, j.GroupID, j.Model, j.Seconds, j.Size, j.Fingerprint, stored, j.Lane, j.PromptSummary).
		WillReturnResult(sqlmock.NewResult(0, 1))
	won, err := store.ClaimVideoStudioJob(t.Context(), j)
	require.NoError(t, err)
	require.True(t, won)

	mock.ExpectQuery(`FROM video_studio_jobs j\s+LEFT JOIN usage_logs .* WHERE j\.user_id=\$1 AND j\.id=\$2`).WithArgs(j.UserID, j.ID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "api_key_id", "group_id", "model", "seconds", "size", "fingerprint",
			"receipt", "state", "billing_review", "created_at", "parameters", "charged_amount", "charged_currency", "actual_duration_ms",
			"media_object_key", "media_content_type", "media_size_bytes", "media_sha256", "media_probe", "poster_object_key",
			"media_archived_at", "media_expires_at", "media_deleted_at", "media_delete_reason", "phase", "lane", "overloaded"}).
			AddRow(j.ID, j.UserID, j.KeyID, j.GroupID, j.Model, j.Seconds, j.Size, j.Fingerprint,
				"private-receipt", "queued", false, time.Now(), stored, nil, nil, 0,
				"", "", 0, "", nil, "", nil, nil, nil, "", "", "", false))
	read, err := store.FindVideoStudioJob(t.Context(), j.UserID, j.ID)
	require.NoError(t, err)
	require.Equal(t, j.Parameters, read.Parameters)
	body, err := json.Marshal(read)
	require.NoError(t, err)
	require.Contains(t, string(body), `"parameters":`+stored)
	require.NotContains(t, string(body), "private-")
	require.NoError(t, mock.ExpectationsWereMet())
}
