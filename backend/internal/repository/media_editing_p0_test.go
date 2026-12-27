//go:build unit

package repository

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoStudioArchiveAndIndependentProbeBackfillSQL(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	hasAudio := true
	probe := &service.MediaStreamProbe{
		Measured:              true,
		DurationSource:        service.MediaDurationSourceProbed,
		ActualDurationMS:      10200,
		ActualVideoDurationMS: 10200,
		Width:                 1280,
		Height:                720,
		FPSNum:                30,
		FPSDen:                1,
		HasAudio:              &hasAudio,
		AudioSampleRate:       48000,
		AudioChannels:         2,
	}
	probeJSON, err := json.Marshal(probe)
	require.NoError(t, err)
	sha := strings.Repeat("b", 64)
	now := time.Now().UTC()

	mcRepo := &mediaCloudRepository{db: db}
	mock.ExpectExec(`UPDATE video_studio_jobs\s+SET media_object_key = \$3,\s+media_content_type = \$4,\s+media_size_bytes = \$5,\s+poster_object_key = NULLIF\(\$6, ''\),\s+media_archived_at = \$7,\s+media_expires_at = \$8,\s+media_sha256 = NULLIF\(\$9, ''\),\s+media_probe = \$10::jsonb,\s+actual_duration_ms = \$11\s+WHERE user_id = \$1 AND id = \$2\s+AND \(\$12='' OR receipt=\$12\) AND media_object_key IS NULL`).
		WithArgs(int64(7), "vid-uuid", "cos/v.mp4", "video/mp4", int64(5000), "", now, now.Add(time.Hour), sha, string(probeJSON), int64(10200), "").
		WillReturnResult(sqlmock.NewResult(0, 1))

	saved, err := mcRepo.SaveVideoStudioArchive(t.Context(), service.VideoStudioArchiveMetadata{
		UserID:           7,
		JobID:            "vid-uuid",
		MediaObjectKey:   "cos/v.mp4",
		MediaContentType: "video/mp4",
		MediaSizeBytes:   5000,
		MediaSHA256:      strings.ToUpper(sha),
		MediaProbe:       probe,
		ArchivedAt:       now,
		ExpiresAt:        now.Add(time.Hour),
	})
	require.NoError(t, err)
	require.True(t, saved)

	// When archive CAS wins without a measured probe, BOTH media_probe and actual_duration_ms
	// are cleared to NULL so stale pre-archive duration cannot stay attached to the new object.
	mock.ExpectExec(`UPDATE video_studio_jobs\s+SET media_object_key = \$3,[\s\S]*media_probe = \$10::jsonb,\s+actual_duration_ms = \$11\s+WHERE user_id = \$1 AND id = \$2\s+AND \(\$12='' OR receipt=\$12\) AND media_object_key IS NULL`).
		WithArgs(int64(7), "vid-uuid-2", "cos/v2.mp4", "video/mp4", int64(4000), "", now, now.Add(time.Hour), sha, nil, nil, "").
		WillReturnResult(sqlmock.NewResult(0, 1))
	savedNoProbe, err := mcRepo.SaveVideoStudioArchive(t.Context(), service.VideoStudioArchiveMetadata{
		UserID:           7,
		JobID:            "vid-uuid-2",
		MediaObjectKey:   "cos/v2.mp4",
		MediaContentType: "video/mp4",
		MediaSizeBytes:   4000,
		MediaSHA256:      sha,
		MediaProbe:       nil,
		ArchivedAt:       now,
		ExpiresAt:        now.Add(time.Hour),
	})
	require.NoError(t, err)
	require.True(t, savedNoProbe)

	// Independent backfill with archived object key: enforces strict symmetric fence.
	store := &apiKeyRepository{sql: db}
	job := service.VideoStudioJob{
		ID:             "vid-uuid",
		UserID:         7,
		KeyID:          0,
		GroupID:        3,
		Model:          service.MuseVideoModel,
		Receipt:        "muse_123",
		MediaObjectKey: "cos/v.mp4",
	}
	mock.ExpectExec(`UPDATE video_studio_jobs\s+SET actual_duration_ms = CASE WHEN actual_duration_ms IS NULL AND \$7 > 0 THEN \$7 ELSE actual_duration_ms END,\s+media_probe = CASE WHEN media_probe IS NULL AND \$8::jsonb IS NOT NULL THEN \$8::jsonb ELSE media_probe END\s+WHERE user_id=\$1 AND id=\$2 AND api_key_id=\$3 AND group_id=\$4 AND model=\$5 AND receipt=\$6\s+AND state NOT IN \('failed','expired'\)\s+AND \(\(\$9 = '' AND media_object_key IS NULL\) OR \(\$9 <> '' AND media_object_key = \$9\)\)`).
		WithArgs(job.UserID, job.ID, job.KeyID, job.GroupID, job.Model, job.Receipt, int64(0), string(probeJSON), job.MediaObjectKey).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, store.RecordVideoStudioMediaMetadata(t.Context(), job, 0, probe))

	// Empty key MUST only match unarchived rows (media_object_key IS NULL), never cross-object archived rows.
	unarchivedJob := job
	unarchivedJob.MediaObjectKey = ""
	mock.ExpectExec(`AND \(\(\$9 = '' AND media_object_key IS NULL\) OR \(\$9 <> '' AND media_object_key = \$9\)\)`).
		WithArgs(unarchivedJob.UserID, unarchivedJob.ID, unarchivedJob.KeyID, unarchivedJob.GroupID, unarchivedJob.Model, unarchivedJob.Receipt, int64(10200), string(probeJSON), "").
		WillReturnResult(sqlmock.NewResult(0, 0))
	require.NoError(t, store.RecordVideoStudioMediaMetadata(t.Context(), unarchivedJob, 10200, probe))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBGMSparePoolClaimTransfersOnlyAllowlistedMediaMetadata(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sha := strings.Repeat("c", 64)
	// Inject extra sensitive/non-allowlisted fields into stored JSONB to prove claimBGMSpare
	// strictly strips everything outside {content_sha256, media_probe}.
	rawMeta := []byte(`{
		"content_sha256": "` + strings.ToUpper(sha) + `",
		"media_probe": {"measured": true, "duration_source": "probed", "actual_duration_ms": 30000, "actual_audio_duration_ms": 30000, "has_audio": true, "audio_sample_rate": 48000, "audio_channels": 2},
		"prompt": "prior-owner-secret-prompt",
		"user_id": 99999,
		"sibling_asset_id": "prior-sibling-id",
		"upstream_task_id": "prior-upstream-task",
		"batch_id": "prior-batch-id"
	}`)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id::text,storage_key,mime_type,byte_size,duration_ms,intro_ms,build_ms,climax_ms,energy_curve_json,media_metadata\s+FROM canvas_bgm_spare_pool`).
		WithArgs("cinematic", "suno-v6", "kie_suno").
		WillReturnRows(sqlmock.NewRows([]string{"id", "storage_key", "mime_type", "byte_size", "duration_ms", "intro_ms", "build_ms", "climax_ms", "energy_curve_json", "media_metadata"}).
			AddRow("spare-1", "canvas-bgm-spare/cinematic/1.mp3", "audio/mpeg", int64(99999), 30000, 1000, 8000, 15000, `[0.1,0.9]`, rawMeta))
	mock.ExpectExec(`UPDATE canvas_bgm_spare_pool SET status='claimed',claimed_by_user_id=\$2,claimed_at=NOW\(\) WHERE id=\$1`).
		WithArgs("spare-1", int64(42)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	asset := &service.CanvasAudioAsset{
		ID:     "asset-new",
		UserID: 42,
		Model:  "suno-v6",
		Metadata: &service.CanvasAudioMetadata{
			PresetTag:  "cinematic",
			ProviderID: "kie_suno",
			Prompt:     "new-user-prompt",
		},
	}
	require.NoError(t, claimBGMSpare(t.Context(), tx, asset))
	require.NoError(t, tx.Commit())

	require.True(t, asset.Metadata.FromSparePool)
	require.Equal(t, service.CanvasAudioStatusCompleted, asset.Status)
	require.Equal(t, sha, asset.Metadata.ContentSHA256)
	require.NotNil(t, asset.Metadata.MediaProbe)
	require.True(t, asset.Metadata.MediaProbe.Measured)
	require.Equal(t, 48000, asset.Metadata.MediaProbe.AudioSampleRate)
	require.Equal(t, "new-user-prompt", asset.Metadata.Prompt, "must preserve claimant's own prompt and never overwrite from prior owner")
	require.Empty(t, asset.Metadata.SiblingAssetID)
	require.Empty(t, asset.Metadata.UpstreamTask)
	require.Empty(t, asset.Metadata.BatchID)
	require.NoError(t, mock.ExpectationsWereMet())

	// Legacy NULL media_metadata row must claim cleanly without error.
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id::text,storage_key,mime_type,byte_size,duration_ms,intro_ms,build_ms,climax_ms,energy_curve_json,media_metadata\s+FROM canvas_bgm_spare_pool`).
		WithArgs("cinematic", "suno-v6", "kie_suno").
		WillReturnRows(sqlmock.NewRows([]string{"id", "storage_key", "mime_type", "byte_size", "duration_ms", "intro_ms", "build_ms", "climax_ms", "energy_curve_json", "media_metadata"}).
			AddRow("spare-legacy", "canvas-bgm-spare/cinematic/legacy.mp3", "audio/mpeg", int64(88888), 25000, 0, 0, 0, `[]`, nil))
	mock.ExpectExec(`UPDATE canvas_bgm_spare_pool SET status='claimed',claimed_by_user_id=\$2,claimed_at=NOW\(\) WHERE id=\$1`).
		WithArgs("spare-legacy", int64(42)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	tx2, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	legacyAsset := &service.CanvasAudioAsset{
		ID:       "asset-legacy",
		UserID:   42,
		Model:    "suno-v6",
		Metadata: &service.CanvasAudioMetadata{PresetTag: "cinematic", ProviderID: "kie_suno"},
	}
	require.NoError(t, claimBGMSpare(t.Context(), tx2, legacyAsset))
	require.NoError(t, tx2.Commit())
	require.Empty(t, legacyAsset.Metadata.ContentSHA256)
	require.Nil(t, legacyAsset.Metadata.MediaProbe)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFinishBGM_InsertsSparePoolMediaMetadataAndEnforcesAudioStatusCAS(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &canvasAudioAssetRepository{db: db}
	shaA := strings.Repeat("a", 64)
	shaSpare := strings.Repeat("d", 64)
	hasAudio := true
	spareProbe := &service.MediaStreamProbe{
		Measured:              true,
		DurationSource:        service.MediaDurationSourceProbed,
		ActualDurationMS:      28000,
		ActualAudioDurationMS: 28000,
		HasAudio:              &hasAudio,
		AudioSampleRate:       44100,
		AudioChannels:         2,
	}
	expectedSpareMetaJSON, err := json.Marshal(&service.BGMSpareMediaMetadata{
		ContentSHA256: shaSpare,
		MediaProbe:    spareProbe,
	})
	require.NoError(t, err)

	mock.ExpectBegin()
	mock.ExpectQuery(`UPDATE canvas_bgm_jobs SET state=\$3`).
		WithArgs("asset-a", int64(10), service.CanvasAudioStatusCompleted, "poll-tok-1").
		WillReturnRows(sqlmock.NewRows([]string{"hold_amount", "billing_uid", "team_id", "group_id"}).AddRow(0.5, int64(10), nil, int64(7)))
	mock.ExpectExec(`UPDATE users SET balance=balance\+\$3,frozen_balance=COALESCE\(frozen_balance,0\)-\$2`).
		WithArgs(int64(10), 0.5, 0.0).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO canvas_bgm_spare_pool\(id,preset_tag,model,provider_id,title,prompt,storage_key,mime_type,byte_size,duration_ms,intro_ms,build_ms,climax_ms,energy_curve_json,upstream_task_id,media_metadata\)\s+VALUES\(\$1,\$2,\$3,\$4,\$5,\$6,\$7,\$8,\$9,\$10,\$11,\$12,\$13,\$14::jsonb,\$15,\$16::jsonb\)`).
		WithArgs("spare-b", "cinematic", "suno-v6", "kie_suno", "Theme", "prompt-x", "canvas-audio/10/spare.mp3", "audio/mpeg", int64(64000), 28000, 500, 4000, 12000, `[0.2,0.8]`, "up-task-1", string(expectedSpareMetaJSON)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE canvas_audio_assets\s+SET status = \$3,[\s\S]*WHERE user_id = \$1 AND id = \$2\s+AND status IN \('pending', 'processing'\)`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	assetA := &service.CanvasAudioAsset{
		ID:         "asset-a",
		UserID:     10,
		Status:     service.CanvasAudioStatusCompleted,
		MimeType:   "audio/mpeg",
		DurationMS: 30000,
		ByteSize:   70000,
		StorageKey: "canvas-audio/10/asset-a.mp3",
		Metadata:   &service.CanvasAudioMetadata{ContentSHA256: shaA, BGMMode: service.BGMModePresetPool, PresetTag: "cinematic"},
	}
	spare := &service.BGMSpare{
		ID:            "spare-b",
		PresetTag:     "cinematic",
		Model:         "suno-v6",
		ProviderID:    "kie_suno",
		Title:         "Theme",
		Prompt:        "prompt-x",
		StorageKey:    "canvas-audio/10/spare.mp3",
		MimeType:      "audio/mpeg",
		ByteSize:      64000,
		DurationMS:    28000,
		IntroMS:       500,
		BuildMS:       4000,
		ClimaxMS:      12000,
		EnergyCurve:   []float64{0.2, 0.8},
		UpstreamTask:  "up-task-1",
		MediaMetadata: &service.BGMSpareMediaMetadata{ContentSHA256: strings.ToUpper(shaSpare), MediaProbe: spareProbe},
	}
	ok, err := repo.FinishBGM(t.Context(), assetA, nil, spare, "poll-tok-1")
	require.NoError(t, err)
	require.True(t, ok)

	// Direct UpdateStatusAndContent CAS conflict returns ErrAudioAssetStateConflict.
	mock.ExpectExec(`UPDATE canvas_audio_assets\s+SET status = \$3,[\s\S]*WHERE user_id = \$1 AND id = \$2\s+AND status IN \('pending', 'processing'\)`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	err = repo.UpdateStatusAndContent(t.Context(), assetA)
	require.ErrorIs(t, err, service.ErrAudioAssetStateConflict)
	require.NoError(t, mock.ExpectationsWereMet())
}
