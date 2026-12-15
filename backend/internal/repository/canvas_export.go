package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type canvasOverlayRepository struct {
	db *sql.DB
}

func NewCanvasOverlayRepository(db *sql.DB) service.CanvasOverlayStore {
	return &canvasOverlayRepository{db: db}
}

func (r *canvasOverlayRepository) Create(ctx context.Context, a *service.CanvasOverlayAsset) error {
	if r == nil || r.db == nil || a == nil {
		return service.ErrAudioStorageUnavailable
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO canvas_overlay_assets (id, user_id, title, mime_type, width, height, byte_size, storage_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, a.ID, a.UserID, a.Title, a.MimeType, a.Width, a.Height, a.ByteSize, a.StorageKey, a.CreatedAt)
	return err
}

func (r *canvasOverlayRepository) ListForUser(ctx context.Context, userID int64, limit int) ([]*service.CanvasOverlayAsset, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id::text, user_id, title, mime_type, width, height, byte_size, storage_key, created_at
		FROM canvas_overlay_assets
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]*service.CanvasOverlayAsset, 0)
	for rows.Next() {
		var a service.CanvasOverlayAsset
		if err := rows.Scan(&a.ID, &a.UserID, &a.Title, &a.MimeType, &a.Width, &a.Height, &a.ByteSize, &a.StorageKey, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (r *canvasOverlayRepository) GetByIDForUser(ctx context.Context, userID int64, id string) (*service.CanvasOverlayAsset, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	var a service.CanvasOverlayAsset
	err := r.db.QueryRowContext(ctx, `
		SELECT id::text, user_id, title, mime_type, width, height, byte_size, storage_key, created_at
		FROM canvas_overlay_assets
		WHERE user_id = $1 AND id = $2
	`, userID, id).Scan(&a.ID, &a.UserID, &a.Title, &a.MimeType, &a.Width, &a.Height, &a.ByteSize, &a.StorageKey, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (r *canvasOverlayRepository) DeleteForUser(ctx context.Context, userID int64, id string) (*service.CanvasOverlayAsset, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	var a service.CanvasOverlayAsset
	err := r.db.QueryRowContext(ctx, `
		DELETE FROM canvas_overlay_assets
		WHERE user_id = $1 AND id = $2
		RETURNING id::text, user_id, title, mime_type, width, height, byte_size, storage_key, created_at
	`, userID, id).Scan(&a.ID, &a.UserID, &a.Title, &a.MimeType, &a.Width, &a.Height, &a.ByteSize, &a.StorageKey, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// =============================================================================
// Export Jobs Repository
// =============================================================================

type canvasExportRepository struct {
	db *sql.DB
}

func NewCanvasExportRepository(db *sql.DB) service.CanvasExportStore {
	return &canvasExportRepository{db: db}
}

const canvasExportSelectCols = `
	id::text, user_id, board_id::text, status, progress_pct, title, aspect_ratio, resolution,
	renderer_mode, spec_snapshot_json, duration_ms, byte_size, output_storage_key, error_message,
	created_at, updated_at, completed_at, expires_at
`

func scanCanvasExportJob(row interface{ Scan(dest ...any) error }) (*service.CanvasExportJob, error) {
	var (
		j           service.CanvasExportJob
		specRaw     []byte
		completedAt sql.NullTime
		expiresAt   sql.NullTime
	)
	if err := row.Scan(
		&j.ID, &j.UserID, &j.BoardID, &j.Status, &j.ProgressPct, &j.Title, &j.AspectRatio, &j.Resolution,
		&j.RendererMode, &specRaw, &j.DurationMS, &j.ByteSize, &j.OutputStorageKey, &j.ErrorMessage,
		&j.CreatedAt, &j.UpdatedAt, &completedAt, &expiresAt,
	); err != nil {
		return nil, err
	}
	if completedAt.Valid {
		t := completedAt.Time
		j.CompletedAt = &t
	}
	if expiresAt.Valid {
		t := expiresAt.Time
		j.ExpiresAt = &t
	}
	if len(bytes.TrimSpace(specRaw)) > 2 {
		var spec service.CanvasAssemblySpec
		if err := json.Unmarshal(specRaw, &spec); err == nil {
			j.SpecSnapshot = &spec
		}
	}
	return &j, nil
}

func (r *canvasExportRepository) Create(ctx context.Context, job *service.CanvasExportJob) error {
	if r == nil || r.db == nil || job == nil {
		return service.ErrAudioStorageUnavailable
	}
	specRaw := []byte("{}")
	if job.SpecSnapshot != nil {
		b, err := json.Marshal(job.SpecSnapshot)
		if err != nil {
			return err
		}
		specRaw = b
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO canvas_export_jobs (
			id, user_id, board_id, status, progress_pct, title, aspect_ratio, resolution,
			renderer_mode, spec_snapshot_json, duration_ms, byte_size, output_storage_key,
			error_message, created_at, updated_at, completed_at, expires_at, lease_expires_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10::jsonb, $11, $12, $13,
			$14, $15, $16, $17, $18, NOW() + INTERVAL '5 minutes'
		)
	`,
		job.ID, job.UserID, job.BoardID, job.Status, job.ProgressPct, job.Title, job.AspectRatio, job.Resolution,
		job.RendererMode, string(specRaw), job.DurationMS, job.ByteSize, job.OutputStorageKey,
		job.ErrorMessage, job.CreatedAt, job.UpdatedAt, job.CompletedAt, job.ExpiresAt,
	)
	if err != nil && (strings.Contains(err.Error(), "23505") || strings.Contains(err.Error(), "idx_canvas_export_jobs_user_active_uniq")) {
		return service.ErrCanvasExportBusy
	}
	return err
}

func (r *canvasExportRepository) CountActiveForUser(ctx context.Context, userID int64) (int, error) {
	if r == nil || r.db == nil {
		return 0, service.ErrAudioStorageUnavailable
	}
	// Reap expired leases for this user without disturbing actively heartbeating jobs
	// on peer blue/green instances.
	if _, err := r.db.ExecContext(ctx, `
		UPDATE canvas_export_jobs
		SET status = 'failed',
		    error_message = CASE WHEN error_message = '' THEN '渲染任务已超时中断，请重新提交' ELSE error_message END,
		    lease_expires_at = NULL,
		    updated_at = NOW()
		WHERE user_id = $1
		  AND status IN ('queued', 'running')
		  AND (
		      (lease_expires_at IS NOT NULL AND lease_expires_at < NOW())
		      OR (lease_expires_at IS NULL AND updated_at < NOW() - INTERVAL '10 minutes')
		  )
	`, userID); err != nil {
		return 0, err
	}
	var n int
	err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM canvas_export_jobs
		WHERE user_id = $1 AND status IN ('queued', 'running')
	`, userID).Scan(&n)
	return n, err
}

func (r *canvasExportRepository) GetByIDForUser(ctx context.Context, userID int64, boardID, exportID string) (*service.CanvasExportJob, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	// Atomically reap this specific job if its worker lease has expired so status
	// polling (--wait) converges to failed instead of polling forever after a restart.
	_, _ = r.db.ExecContext(ctx, `
		UPDATE canvas_export_jobs
		SET status = 'failed',
		    error_message = CASE WHEN error_message = '' THEN '渲染任务已超时中断，请重新提交' ELSE error_message END,
		    lease_expires_at = NULL,
		    updated_at = NOW()
		WHERE user_id = $1 AND board_id = $2 AND id = $3
		  AND status IN ('queued', 'running')
		  AND (
		      (lease_expires_at IS NOT NULL AND lease_expires_at < NOW())
		      OR (lease_expires_at IS NULL AND updated_at < NOW() - INTERVAL '10 minutes')
		  )
	`, userID, boardID, exportID)
	row := r.db.QueryRowContext(ctx, `
		SELECT `+canvasExportSelectCols+`
		FROM canvas_export_jobs
		WHERE user_id = $1 AND board_id = $2 AND id = $3
	`, userID, boardID, exportID)
	j, err := scanCanvasExportJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return j, err
}

func (r *canvasExportRepository) ListForBoard(ctx context.Context, userID int64, boardID string, limit int) ([]*service.CanvasExportJob, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+canvasExportSelectCols+`
		FROM canvas_export_jobs
		WHERE user_id = $1 AND board_id = $2
		ORDER BY created_at DESC
		LIMIT $3
	`, userID, boardID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]*service.CanvasExportJob, 0)
	for rows.Next() {
		j, err := scanCanvasExportJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// RenewLease extends the lease of an active export job without ever modifying status or progress.
func (r *canvasExportRepository) RenewLease(ctx context.Context, userID int64, exportID string) error {
	if r == nil || r.db == nil {
		return service.ErrAudioStorageUnavailable
	}
	now := time.Now().UTC()
	_, err := r.db.ExecContext(ctx, `
		UPDATE canvas_export_jobs
		SET lease_expires_at = $3,
		    updated_at = $4
		WHERE user_id = $1 AND id = $2
		  AND status IN ('queued', 'running')
	`, userID, exportID, now.Add(5*time.Minute), now)
	return err
}

func (r *canvasExportRepository) UpdateProgress(ctx context.Context, userID int64, exportID, status string, progressPct int, errMsg string) error {
	if r == nil || r.db == nil {
		return service.ErrAudioStorageUnavailable
	}
	now := time.Now().UTC()
	var lease *time.Time
	if status == service.CanvasExportStatusQueued || status == service.CanvasExportStatusRunning {
		exp := now.Add(5 * time.Minute)
		lease = &exp
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE canvas_export_jobs
		SET status = $3,
		    progress_pct = CASE WHEN $4 >= 0 THEN $4 ELSE progress_pct END,
		    error_message = CASE WHEN $5 <> '' OR $3 IN ('failed', 'canceled') THEN $5 ELSE error_message END,
		    lease_expires_at = $6,
		    updated_at = $7
		WHERE user_id = $1 AND id = $2
		  AND status IN ('queued', 'running')
	`, userID, exportID, status, progressPct, errMsg, lease, now)
	return err
}

func (r *canvasExportRepository) Complete(ctx context.Context, userID int64, exportID, outputKey string, durationMS int, byteSize int64, completedAt, expiresAt time.Time) error {
	if r == nil || r.db == nil {
		return service.ErrAudioStorageUnavailable
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE canvas_export_jobs
		SET status = 'completed',
		    progress_pct = 100,
		    output_storage_key = $3,
		    duration_ms = $4,
		    byte_size = $5,
		    error_message = '',
		    completed_at = $6,
		    expires_at = $7,
		    lease_expires_at = NULL,
		    updated_at = $6
		WHERE user_id = $1 AND id = $2
		  AND status IN ('queued', 'running')
	`, userID, exportID, outputKey, durationMS, byteSize, completedAt, expiresAt)
	if err != nil {
		return err
	}
	if n, nErr := res.RowsAffected(); nErr == nil && n == 0 {
		return service.ErrCanvasExportNotFound
	}
	return nil
}

// =============================================================================
// Dual-mode Export & Overlay Binary Store (Object Storage preferred, local disk fallback)
// =============================================================================

type compositeCanvasExportBlobStore struct {
	base *compositeCanvasAudioBlobStore
}

func ProvideCanvasExportBlobStore(deliveryStore service.BatchImageDeliveryObjectStore, cfg *config.Config) service.CanvasExportBlobStore {
	objStore, _ := deliveryStore.(service.BatchImageUpscaleObjectStore)
	prefix := ""
	localDir := ""
	if cfg != nil {
		prefix = cfg.BatchImage.DeliveryCOSPrefix
		if d := strings.TrimSpace(cfg.Pricing.DataDir); d != "" {
			localDir = filepath.Join(d, "canvas-exports")
		}
	}
	if localDir == "" {
		if d := strings.TrimSpace(os.Getenv("DATA_DIR")); d != "" {
			localDir = filepath.Join(d, "canvas-exports")
		} else {
			localDir = filepath.Join(os.TempDir(), "sub2api-canvas-exports")
		}
	}
	return &compositeCanvasExportBlobStore{
		base: &compositeCanvasAudioBlobStore{
			objectStore: objStore,
			objectPfx:   strings.Trim(strings.TrimSpace(prefix), "/"),
			localDir:    filepath.Clean(localDir),
		},
	}
}

func (s *compositeCanvasExportBlobStore) Put(ctx context.Context, key, contentType string, data []byte) error {
	return s.base.Put(ctx, key, contentType, data)
}

func (s *compositeCanvasExportBlobStore) PutFile(ctx context.Context, key, contentType, localPath string) (int64, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if s.base.objectStore != nil {
		if err := s.base.objectStore.Put(ctx, s.base.fullObjectKey(key), contentType, f, info.Size()); err != nil {
			return 0, err
		}
		return info.Size(), nil
	}
	target, err := s.base.safeLocalPath(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".export-tmp-*")
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	written, copyErr := io.Copy(tmp, f)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		return 0, errors.Join(copyErr, closeErr)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return 0, err
	}
	cleanup = false
	return written, nil
}

func (s *compositeCanvasExportBlobStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, string, error) {
	return s.base.Open(ctx, key)
}

func (s *compositeCanvasExportBlobStore) Delete(ctx context.Context, key string) error {
	return s.base.Delete(ctx, key)
}
