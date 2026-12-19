package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// A failed item remains in history even when its batch's successful outputs are cleaned up.
const galleryRetiredOutput = `(((i.status = 'success' AND i.image_count > 0)
OR (i.status = 'result_available' AND j.status IN ('completed', 'output_deleted')))
AND (j.status = 'output_deleted' OR j.output_deleted_at IS NOT NULL
OR (j.output_expires_at IS NOT NULL AND j.output_expires_at <= NOW())))`

func (r *batchImageRepository) ListBatchImageGalleryForOwner(ctx context.Context, userID, keyID int64, q service.BatchImageGalleryQuery) ([]service.BatchImageGalleryRecord, error) {
	// Page items, not batches: one huge batch cannot expand an initial page to
	// thousands of cards. The tuple cursor stays stable when newer jobs arrive.
	query := `SELECT j.id, j.batch_id, j.parent_batch_id, j.task_name, j.status,
j.provider, j.model, j.image_size, j.item_count, j.success_count, j.fail_count,
j.estimated_cost, j.hold_amount, j.actual_cost, j.created_at, j.settled_at,
j.output_expires_at, j.output_deleted_at, j.last_error_code, j.last_error_message,
i.id, i.custom_id, i.status, i.prompt_preview, i.mime_type, i.file_extension,
i.image_count, i.error_code, i.error_message, i.preview_width, i.preview_height, i.provider_source_object
FROM batch_image_jobs j JOIN batch_image_items i ON i.job_id = j.batch_id
WHERE j.user_id = $1 AND j.api_key_id = $2 AND j.user_deleted_at IS NULL
AND ($3::bigint = 0 OR j.id <= $3)
AND ($3::bigint = 0 OR (j.id, i.id) < ($3, $4))`
	args := []any{userID, keyID, q.BeforeJob, q.BeforeItem}
	if q.RootBatchID != "" {
		args = append(args, q.RootBatchID)
		query += fmt.Sprintf(` AND (j.batch_id = $%d OR j.parent_batch_id = $%d)`, len(args), len(args))
	}
	switch q.Status {
	case "current":
		query += ` AND NOT ` + galleryRetiredOutput
	case "expired":
		query += ` AND ` + galleryRetiredOutput
	case "pending":
		query += ` AND j.status NOT IN ('completed', 'failed', 'cancelled', 'output_deleted')`
	case "completed":
		query += ` AND j.status = 'completed'
AND ((i.status = 'success' AND i.image_count > 0) OR i.status = 'result_available')
AND j.output_deleted_at IS NULL
AND (j.output_expires_at IS NULL OR j.output_expires_at > NOW())`
	case "failed":
		query += ` AND (i.status = 'failed' OR (j.status = 'failed' AND i.status IN ('pending', 'result_available')))`
	}
	if q.Search != "" {
		literal := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q.Search)
		args = append(args, "%"+literal+"%")
		query += fmt.Sprintf(` AND (i.prompt_preview ILIKE $%d OR j.model ILIKE $%d)`, len(args), len(args))
	}
	limit := q.Limit
	if limit <= 0 || limit > 51 {
		limit = 25
	}
	args = append(args, limit)
	query += fmt.Sprintf(` ORDER BY j.id DESC, i.id DESC LIMIT $%d`, len(args))
	rows, err := r.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read image studio gallery: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]service.BatchImageGalleryRecord, 0)
	for rows.Next() {
		job, item := &service.BatchImageJob{}, &service.BatchImageItem{}
		var previewWidth, previewHeight *int
		if err := rows.Scan(&job.ID, &job.BatchID, &job.ParentBatchID, &job.TaskName, &job.Status,
			&job.Provider, &job.Model, &job.ImageSize, &job.ItemCount, &job.SuccessCount, &job.FailCount,
			&job.EstimatedCost, &job.HoldAmount, &job.ActualCost, &job.CreatedAt, &job.SettledAt,
			&job.OutputExpiresAt, &job.OutputDeletedAt, &job.LastErrorCode, &job.LastErrorMessage,
			&item.ID, &item.CustomID, &item.Status, &item.PromptPreview, &item.MimeType, &item.FileExtension,
			&item.ImageCount, &item.ErrorCode, &item.ErrorMessage, &previewWidth, &previewHeight, &item.ProviderSourceObject); err != nil {
			return nil, fmt.Errorf("scan image studio gallery: %w", err)
		}
		item.JobID = job.BatchID
		item.PreviewSize = batchImagePreviewSize(previewWidth, previewHeight)
		result = append(result, service.BatchImageGalleryRecord{Job: job, Item: item})
	}
	return result, rows.Err()
}
