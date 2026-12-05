//go:build integration

package repository

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func newBatchImageRepositoryWithSQL(sqlq batchImageSQLExecutor) *batchImageRepository {
	return &batchImageRepository{sql: sqlq}
}

func TestImageStudioWalletRepositoryKeepsKeyAndUserIsolation(t *testing.T) {
	ctx := t.Context()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	user, wallet, group, key := int64(101), service.ImageStudioWalletOwnerSlot, int64(45), int64(222)
	marker := batchImageTestID(t, "wallet-marker")
	params := service.CreateBatchImageJobParams{
		BatchID: batchImageTestID(t, "wallet"), UserID: user, APIKeyID: &wallet, StudioGroupID: &group,
		Provider: service.BatchImageProviderOpenAI, Model: "gpt-image-2.6-sunburst", ImageSize: "1K", ItemCount: 1, IdempotencyKey: &marker,
	}
	saved, err := repo.CreateBatchImageJob(ctx, params)
	require.NoError(t, err)
	require.Equal(t, &group, saved.StudioGroupID)
	other := params
	other.BatchID, other.APIKeyID, other.StudioGroupID = batchImageTestID(t, "legacy"), &key, nil
	_, err = repo.CreateBatchImageJob(ctx, other)
	require.NoError(t, err, "the legacy key has an independent idempotency namespace")
	got, err := repo.GetBatchImageJobByIdempotencyKey(ctx, user, wallet, marker)
	require.NoError(t, err)
	require.Equal(t, params.BatchID, got.BatchID)
	_, err = repo.GetBatchImageJobByBatchIDForOwner(ctx, user, key, params.BatchID)
	require.ErrorIs(t, err, service.ErrBatchImageJobNotFound)
	_, err = repo.GetBatchImageJobByBatchIDForOwner(ctx, user+1, wallet, params.BatchID)
	require.ErrorIs(t, err, service.ErrBatchImageJobNotFound)
	_, err = repo.GetBatchImageJobByBatchIDForOwner(ctx, user, wallet, other.BatchID)
	require.ErrorIs(t, err, service.ErrBatchImageJobNotFound)
	params.BatchID = batchImageTestID(t, "wallet-duplicate")
	_, err = repo.CreateBatchImageJob(ctx, params)
	require.ErrorIs(t, err, service.ErrBatchImageJobExists)
}

func TestBatchImageRepository_CreateJobAndDuplicates(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "create")

	job, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:       batchID,
		UserID:        1001,
		Provider:      service.BatchImageProviderGeminiAPI,
		Model:         "gemini-2.5-flash-image",
		ImageSize:     "1K",
		ItemCount:     2,
		EstimatedCost: 0.02,
	})
	require.NoError(t, err)
	require.Equal(t, batchID, job.BatchID)
	require.Equal(t, service.BatchImageJobStatusCreated, job.Status)
	require.Equal(t, "1K", job.ImageSize)
	require.Equal(t, "USD", job.Currency)

	_, err = repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderGeminiAPI,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 1,
	})
	require.Error(t, err)
	require.True(t, errors.Is(err, service.ErrBatchImageJobExists))
}

func TestBatchImageRepository_InvalidProvider(t *testing.T) {
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)

	_, err := repo.CreateBatchImageJob(context.Background(), service.CreateBatchImageJobParams{
		BatchID:   batchImageTestID(t, "provider"),
		UserID:    1001,
		Provider:  "unknown",
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 1,
	})
	require.Error(t, err)
	require.True(t, errors.Is(err, service.ErrBatchImageInvalidProvider))
}

func TestBatchImageRepository_TransitionIncrementsVersionAndEvents(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "transition")
	now := time.Date(2026, 7, 3, 8, 0, 0, 0, time.UTC)

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderVertex,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 1,
	})
	require.NoError(t, err)

	err = repo.TransitionBatchImageJobStatus(ctx, batchID, service.BatchImageJobStatusUploading, service.BatchImageTransitionOptions{
		EventType:    "status_changed",
		EventPayload: map[string]any{"to": service.BatchImageJobStatusUploading},
		Now:          &now,
	})
	require.NoError(t, err)

	job, err := repo.GetBatchImageJobByBatchID(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, service.BatchImageJobStatusUploading, job.Status)
	require.Equal(t, 1, job.Version)

	var eventCount int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM batch_image_events WHERE job_id = $1 AND event_type = 'status_changed'`, batchID).Scan(&eventCount)
	require.NoError(t, err)
	require.Equal(t, 1, eventCount)
}

func TestBatchImageRepository_InvalidTransition(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "invalid-transition")

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderGeminiAPI,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 1,
	})
	require.NoError(t, err)

	err = repo.TransitionBatchImageJobStatus(ctx, batchID, service.BatchImageJobStatusRunning, service.BatchImageTransitionOptions{})
	require.Error(t, err)
	require.True(t, errors.Is(err, service.ErrBatchImageInvalidTransition))
}

func TestBatchImageRepository_TerminalStatusCannotMoveBack(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "terminal")

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderGeminiAPI,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		Status:    service.BatchImageJobStatusCompleted,
		ItemCount: 1,
	})
	require.NoError(t, err)

	err = repo.TransitionBatchImageJobStatus(ctx, batchID, service.BatchImageJobStatusRunning, service.BatchImageTransitionOptions{})
	require.Error(t, err)
	require.True(t, errors.Is(err, service.ErrBatchImageInvalidTransition))
}

func TestBatchImageRepository_ItemCustomIDUniqueness(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	firstBatchID := batchImageTestID(t, "items-a")
	secondBatchID := batchImageTestID(t, "items-b")

	for _, batchID := range []string{firstBatchID, secondBatchID} {
		_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
			BatchID:   batchID,
			UserID:    1001,
			Provider:  service.BatchImageProviderGeminiAPI,
			Model:     "gemini-2.5-flash-image",
			ImageSize: "1K",
			ItemCount: 1,
		})
		require.NoError(t, err)
	}

	_, err := repo.CreateBatchImageItem(ctx, service.CreateBatchImageItemParams{
		JobID:      firstBatchID,
		CustomID:   "line-1",
		Status:     service.BatchImageItemStatusSuccess,
		ImageCount: 1,
	})
	require.NoError(t, err)

	_, err = tx.ExecContext(ctx, `SAVEPOINT batch_image_duplicate_item`)
	require.NoError(t, err)
	_, err = repo.CreateBatchImageItem(ctx, service.CreateBatchImageItemParams{
		JobID:    firstBatchID,
		CustomID: "line-1",
		Status:   service.BatchImageItemStatusFailed,
	})
	require.Error(t, err)
	require.True(t, errors.Is(err, service.ErrBatchImageItemExists))
	_, rollbackErr := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT batch_image_duplicate_item`)
	require.NoError(t, rollbackErr)

	_, err = repo.CreateBatchImageItem(ctx, service.CreateBatchImageItemParams{
		JobID:      secondBatchID,
		CustomID:   "line-1",
		Status:     service.BatchImageItemStatusSuccess,
		ImageCount: 1,
	})
	require.NoError(t, err)

	items, err := repo.ListBatchImageItems(ctx, firstBatchID, service.BatchImageItemFilter{})
	require.NoError(t, err)
	require.Len(t, items, 1)
}

func TestBatchImageRepository_SubmitFailureFailsOnlyPendingItems(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "submit-failure-items")

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderGeminiAPI,
		Model:     "gemini-3.1-flash-image",
		ImageSize: "1K",
		ItemCount: 2,
	})
	require.NoError(t, err)
	require.NoError(t, repo.BulkCreateBatchImageItems(ctx, []service.CreateBatchImageItemParams{
		{JobID: batchID, CustomID: "pending", Status: service.BatchImageItemStatusPending},
		{JobID: batchID, CustomID: "success", Status: service.BatchImageItemStatusSuccess, ImageCount: 1},
	}))

	require.NoError(t, repo.RecordBatchImageJobSubmitFailure(
		ctx,
		batchID,
		"SUBMIT_STALE_BEFORE_PROVIDER",
		"batch image submission did not reach provider before recovery cutoff",
		true,
	))

	items, err := repo.ListBatchImageItems(ctx, batchID, service.BatchImageItemFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, items, 2)
	byID := map[string]*service.BatchImageItem{}
	for _, item := range items {
		byID[item.CustomID] = item
	}
	require.Equal(t, service.BatchImageItemStatusFailed, byID["pending"].Status)
	require.Equal(t, "SUBMIT_STALE_BEFORE_PROVIDER", derefString(byID["pending"].ErrorCode))
	require.Equal(
		t,
		"batch image submission did not reach provider before recovery cutoff",
		derefString(byID["pending"].ErrorMessage),
	)
	require.Equal(t, service.BatchImageItemStatusSuccess, byID["success"].Status)
	job, err := repo.GetBatchImageJobByBatchID(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, 1, job.SuccessCount)
	require.Equal(t, 1, job.FailCount)
}

func TestBatchImageRepository_StalePreProviderFailureFailsPendingItems(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "stale-submit-items")

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderVertex,
		Model:     "gemini-3.1-flash-image",
		ImageSize: "1K",
		Status:    service.BatchImageJobStatusUploading,
		ItemCount: 1,
	})
	require.NoError(t, err)
	require.NoError(t, repo.BulkCreateBatchImageItems(ctx, []service.CreateBatchImageItemParams{{
		JobID: batchID, CustomID: "pending", Status: service.BatchImageItemStatusPending,
	}}))

	failed, err := repo.FailStaleUnsubmittedBatchImageJob(
		ctx,
		batchID,
		time.Now().Add(time.Minute),
		"SUBMIT_STALE_BEFORE_PROVIDER",
		"batch image submission did not reach provider before recovery cutoff",
	)
	require.NoError(t, err)
	require.True(t, failed)

	items, err := repo.ListBatchImageItems(ctx, batchID, service.BatchImageItemFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, service.BatchImageItemStatusFailed, items[0].Status)
	require.Equal(t, "SUBMIT_STALE_BEFORE_PROVIDER", derefString(items[0].ErrorCode))
	job, err := repo.GetBatchImageJobByBatchID(ctx, batchID)
	require.NoError(t, err)
	require.Zero(t, job.SuccessCount)
	require.Equal(t, 1, job.FailCount)
}

func TestBatchImageRepository_ReplaceBatchImageItemsForJob(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "replace-items")
	lineOne := 1
	lineTwo := 2

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderGeminiAPI,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 2,
	})
	require.NoError(t, err)

	// 非 indexing 状态不允许重建 item 表：防止锁过期后掉队的 worker
	// 重写已完成/已结算 job 的条目。
	err = repo.ReplaceBatchImageItemsForJob(ctx, batchID, []service.CreateBatchImageItemParams{
		{CustomID: "old", Status: service.BatchImageItemStatusSuccess, SourceLineNumber: &lineOne, ImageCount: 1},
	}, service.BatchImageCounts{SuccessCount: 1})
	require.ErrorIs(t, err, service.ErrBatchImageIndexStateConflict)

	require.NoError(t, repo.TransitionBatchImageJobStatus(ctx, batchID, service.BatchImageJobStatusSubmitted, service.BatchImageTransitionOptions{}))
	require.NoError(t, repo.TransitionBatchImageJobStatus(ctx, batchID, service.BatchImageJobStatusIndexing, service.BatchImageTransitionOptions{}))

	err = repo.ReplaceBatchImageItemsForJob(ctx, batchID, []service.CreateBatchImageItemParams{
		{CustomID: "old", Status: service.BatchImageItemStatusSuccess, SourceLineNumber: &lineOne, ImageCount: 1},
	}, service.BatchImageCounts{SuccessCount: 1})
	require.NoError(t, err)

	err = repo.ReplaceBatchImageItemsForJob(ctx, batchID, []service.CreateBatchImageItemParams{
		{CustomID: "new-ok", Status: service.BatchImageItemStatusSuccess, SourceLineNumber: &lineOne, ImageCount: 1},
		{CustomID: "new-fail", Status: service.BatchImageItemStatusFailed, SourceLineNumber: &lineTwo, ErrorCode: batchImageTestStringPtr("SAFETY_BLOCKED")},
	}, service.BatchImageCounts{SuccessCount: 1, FailCount: 1})
	require.NoError(t, err)

	items, err := repo.ListBatchImageItems(ctx, batchID, service.BatchImageItemFilter{})
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "new-ok", items[0].CustomID)
	require.Equal(t, "new-fail", items[1].CustomID)

	job, err := repo.GetBatchImageJobByBatchID(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, 1, job.SuccessCount)
	require.Equal(t, 1, job.FailCount)
}

func TestImageStudioPreviewSizeRoundTripsAndOnlyFillsLiveLegacyMetadata(t *testing.T) {
	ctx := t.Context()
	repo := newBatchImageRepositoryWithSQL(testTx(t))
	batchID := batchImageTestID(t, "preview-metadata")
	userID, keyID := int64(1001), int64(2001)
	measured := service.BatchImagePreviewSize{Width: 768, Height: 1024}
	legacyJPEG := service.BatchImagePreviewSize{Width: 360, Height: 480}
	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID: batchID, UserID: userID, APIKeyID: &keyID, Provider: service.BatchImageProviderGeminiAPI,
		Model: "gemini-2.5-flash-image", ImageSize: "1K", ItemCount: 3,
	})
	require.NoError(t, err)
	for _, status := range []string{service.BatchImageJobStatusSubmitted, service.BatchImageJobStatusIndexing} {
		require.NoError(t, repo.TransitionBatchImageJobStatus(ctx, batchID, status, service.BatchImageTransitionOptions{}))
	}
	require.NoError(t, repo.ReplaceBatchImageItemsForJob(ctx, batchID, []service.CreateBatchImageItemParams{
		{CustomID: "measured", Status: service.BatchImageItemStatusSuccess, ImageCount: 1, PreviewSize: &measured},
		{CustomID: "legacy", Status: service.BatchImageItemStatusSuccess, ImageCount: 1},
		{CustomID: "unread", Status: service.BatchImageItemStatusSuccess, ImageCount: 1},
	}, service.BatchImageCounts{SuccessCount: 3}))
	for _, status := range []string{service.BatchImageJobStatusSettling, service.BatchImageJobStatusCompleted} {
		require.NoError(t, repo.TransitionBatchImageJobStatus(ctx, batchID, status, service.BatchImageTransitionOptions{}))
	}
	require.NoError(t, repo.FillBatchImagePreviewSize(ctx, batchID, "legacy", legacyJPEG))
	require.NoError(t, repo.FillBatchImagePreviewSize(ctx, batchID, "measured", legacyJPEG))
	require.NoError(t, repo.DisableBatchImageThumbnails(ctx, batchID))
	require.NoError(t, repo.FillBatchImagePreviewSize(ctx, batchID, "unread", legacyJPEG))

	query := service.BatchImageGalleryQuery{RootBatchID: batchID, Limit: 49}
	rows, err := repo.ListBatchImageGalleryForOwner(ctx, userID, keyID, query)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	sizes := make(map[string]*service.BatchImagePreviewSize)
	for _, row := range rows {
		sizes[row.Item.CustomID] = row.Item.PreviewSize
	}
	require.Equal(t, map[string]*service.BatchImagePreviewSize{"measured": &measured, "legacy": &legacyJPEG, "unread": nil}, sizes)
	otherOwner, err := repo.ListBatchImageGalleryForOwner(ctx, userID, keyID+1, query)
	require.NoError(t, err)
	require.Empty(t, otherOwner)
}

func TestBatchImageRepository_MarkBatchImageJobSettled(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "settled")
	apiKeyID := int64(2001)
	accountID := int64(3001)
	providerJob := "providers/job"
	outputRef := "files/output"
	now := time.Date(2026, 7, 4, 10, 0, 0, 0, time.UTC)

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:           batchID,
		UserID:            1001,
		APIKeyID:          &apiKeyID,
		AccountID:         &accountID,
		Provider:          service.BatchImageProviderGeminiAPI,
		Model:             "gemini-image",
		ImageSize:         "1K",
		Status:            service.BatchImageJobStatusSettling,
		ProviderJobName:   &providerJob,
		ProviderOutputRef: &outputRef,
		ItemCount:         3,
		SuccessCount:      2,
		FailCount:         1,
	})
	require.NoError(t, err)

	err = repo.MarkBatchImageJobSettled(ctx, service.MarkBatchImageJobSettledParams{
		BatchID:      batchID,
		ActualCost:   0.5,
		ManifestHash: "manifest-hash",
		EventPayload: map[string]any{"request_id": "batch_image_settlement:" + batchID},
		Now:          &now,
	})
	require.NoError(t, err)

	job, err := repo.GetBatchImageJobByBatchID(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, service.BatchImageJobStatusCompleted, job.Status)
	require.NotNil(t, job.ActualCost)
	require.Equal(t, 0.5, *job.ActualCost)
	require.Equal(t, "manifest-hash", batchImageDerefTest(job.ManifestHash))
	require.NotNil(t, job.SettledAt)
	require.Equal(t, now, *job.SettledAt)

	var eventCount int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM batch_image_events WHERE job_id = $1 AND event_type = 'settlement_completed'`, batchID).Scan(&eventCount)
	require.NoError(t, err)
	require.Equal(t, 1, eventCount)
}

func TestBatchImageRepository_SetBatchImageJobSettlementFailed(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "settlement-failed")

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:      batchID,
		UserID:       1001,
		Provider:     service.BatchImageProviderGeminiAPI,
		Model:        "gemini-image",
		ImageSize:    "1K",
		Status:       service.BatchImageJobStatusSettling,
		ItemCount:    1,
		SuccessCount: 1,
	})
	require.NoError(t, err)

	retryCount, err := repo.SetBatchImageJobSettlementFailed(ctx, batchID, "SETTLEMENT_BILLING_FAILED", "temporary")
	require.NoError(t, err)
	require.Equal(t, 1, retryCount)

	job, err := repo.GetBatchImageJobByBatchID(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, service.BatchImageJobStatusSettling, job.Status)
	require.Equal(t, "SETTLEMENT_BILLING_FAILED", batchImageDerefTest(job.LastErrorCode))
	require.Equal(t, "temporary", batchImageDerefTest(job.LastErrorMessage))
	require.Equal(t, 1, job.RetryCount)
}

func TestBatchImageRepository_FailedOutputSchedulesProviderIndependentCleanup(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 4, 11, 0, 0, 0, time.UTC)

	tests := []struct {
		name              string
		imageSize         string
		providerOutputRef *string
	}{
		{
			name:              "provider output at 1K",
			imageSize:         "1K",
			providerOutputRef: batchImageTestStringPtr("batch-images/provider/openai/output.jsonl"),
		},
		{
			name:      "deterministic upscale output without provider ref",
			imageSize: "2K",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := testTx(t)
			repo := newBatchImageRepositoryWithSQL(tx)
			batchID := batchImageTestID(t, tt.name)

			_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
				BatchID:           batchID,
				UserID:            1001,
				Provider:          service.BatchImageProviderOpenAI,
				Model:             "gpt-image-2.5-sunburst",
				ImageSize:         tt.imageSize,
				Status:            service.BatchImageJobStatusIndexing,
				ProviderOutputRef: tt.providerOutputRef,
				ItemCount:         1,
			})
			require.NoError(t, err)

			require.NoError(t, repo.TransitionBatchImageJobStatus(
				ctx,
				batchID,
				service.BatchImageJobStatusFailed,
				service.BatchImageTransitionOptions{Now: &now},
			))

			job, err := repo.GetBatchImageJobByBatchID(ctx, batchID)
			require.NoError(t, err)
			require.NotNil(t, job.OutputExpiresAt)
			require.Equal(t, now.Add(service.BatchImageUpscaleCleanupGrace), *job.OutputExpiresAt)

			due, err := repo.ListBatchImageJobsDueForOutputCleanup(
				ctx,
				now.Add(service.BatchImageUpscaleCleanupGrace),
				10,
			)
			require.NoError(t, err)
			require.Len(t, due, 1)
			require.Equal(t, batchID, due[0].BatchID)
		})
	}
}

func TestBatchImageRepository_AppendEvent(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "event")

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    1001,
		Provider:  service.BatchImageProviderVertex,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 1,
	})
	require.NoError(t, err)

	err = repo.AppendBatchImageEvent(ctx, batchID, "job_created", map[string]any{"batch_id": batchID})
	require.NoError(t, err)

	var payload string
	err = tx.QueryRowContext(ctx, `SELECT payload::text FROM batch_image_events WHERE job_id = $1 AND event_type = 'job_created'`, batchID).Scan(&payload)
	require.NoError(t, err)
	require.Contains(t, payload, batchID)
}

func TestBatchImageRepository_SummarizeBatchImageSingleFileArchive(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "archive-sum")
	const marker = "cos-jsonl:v1:1"
	const otherMarker = "cos-jsonl:v1:2"

	_, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchID,
		UserID:    101,
		Provider:  service.BatchImageProviderVertex,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 3,
	})
	require.NoError(t, err)

	b1, b2, b3 := int64(1_500_000_000), int64(1_500_000_000), int64(500_000_001)
	require.NoError(t, repo.BulkCreateBatchImageItems(ctx, []service.CreateBatchImageItemParams{
		{JobID: batchID, CustomID: "a", Status: service.BatchImageItemStatusResultAvailable, ProviderSourceObject: batchImageTestStringPtr(marker), SourceByteLength: &b1},
		{JobID: batchID, CustomID: "b", Status: service.BatchImageItemStatusResultAvailable, ProviderSourceObject: batchImageTestStringPtr(marker), SourceByteLength: &b2},
		{JobID: batchID, CustomID: "c", Status: service.BatchImageItemStatusResultAvailable, ProviderSourceObject: batchImageTestStringPtr(marker), SourceByteLength: &b3},
	}))

	summary, err := repo.SummarizeBatchImageSingleFileArchive(ctx, batchID, marker)
	require.NoError(t, err)
	require.Equal(t, 3, summary.TotalItems)
	require.Equal(t, 3, summary.MatchingMarker)
	require.Equal(t, 3, summary.PositiveByteItems)
	require.Equal(t, b1+b2+b3, summary.TotalBytes)

	// Mixed marker / non-result_available row must be reflected in counts.
	batchMixed := batchImageTestID(t, "archive-mixed")
	_, err = repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		BatchID:   batchMixed,
		UserID:    101,
		Provider:  service.BatchImageProviderVertex,
		Model:     "gemini-2.5-flash-image",
		ImageSize: "1K",
		ItemCount: 3,
	})
	require.NoError(t, err)
	small := int64(128)
	require.NoError(t, repo.BulkCreateBatchImageItems(ctx, []service.CreateBatchImageItemParams{
		{JobID: batchMixed, CustomID: "ok", Status: service.BatchImageItemStatusResultAvailable, ProviderSourceObject: batchImageTestStringPtr(marker), SourceByteLength: &small},
		{JobID: batchMixed, CustomID: "m2", Status: service.BatchImageItemStatusResultAvailable, ProviderSourceObject: batchImageTestStringPtr(otherMarker), SourceByteLength: &small},
		{JobID: batchMixed, CustomID: "done", Status: service.BatchImageItemStatusSuccess, ProviderSourceObject: batchImageTestStringPtr(marker), SourceByteLength: &small},
	}))
	mixedSummary, err := repo.SummarizeBatchImageSingleFileArchive(ctx, batchMixed, marker)
	require.NoError(t, err)
	require.Equal(t, 3, mixedSummary.TotalItems)
	require.Equal(t, 1, mixedSummary.MatchingMarker)
	require.Equal(t, 1, mixedSummary.PositiveByteItems)
	require.Equal(t, int64(128), mixedSummary.TotalBytes)
}

func batchImageTestID(t *testing.T, prefix string) string {
	t.Helper()
	safePrefix := batchImageSafeTestIDSegment(prefix, 20)
	sum := sha1.Sum([]byte(t.Name()))
	return "imgbatch_" + safePrefix + "_" + hex.EncodeToString(sum[:])[:16]
}

func batchImageSafeTestIDSegment(v string, maxLen int) string {
	v = strings.ToLower(strings.TrimSpace(v))
	v = regexp.MustCompile(`[^a-z0-9_-]+`).ReplaceAllString(v, "-")
	v = strings.Trim(v, "-_")
	if v == "" {
		v = "job"
	}
	if len(v) > maxLen {
		v = v[:maxLen]
		v = strings.Trim(v, "-_")
	}
	if v == "" {
		return "job"
	}
	return v
}

func batchImageTestStringPtr(v string) *string {
	return &v
}

func batchImageDerefTest(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
