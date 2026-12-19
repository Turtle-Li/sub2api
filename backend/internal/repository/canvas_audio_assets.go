package repository

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type canvasAudioAssetRepository struct {
	db *sql.DB
}

func NewCanvasAudioAssetRepository(db *sql.DB) service.CanvasAudioAssetStore {
	return &canvasAudioAssetRepository{db: db}
}

const canvasAudioSelectCols = `
	id::text, user_id, board_id::text, kind, source, title, mime_type,
	duration_ms, byte_size, storage_key, status, model, voice_id,
	metadata_json, billing_request_id, error_message, created_at, updated_at, expires_at
`

func scanCanvasAudioAsset(row interface{ Scan(dest ...any) error }) (*service.CanvasAudioAsset, error) {
	var (
		asset      service.CanvasAudioAsset
		boardID    sql.NullString
		billingReq sql.NullString
		expiresAt  sql.NullTime
		metaRaw    []byte
	)
	err := row.Scan(
		&asset.ID,
		&asset.UserID,
		&boardID,
		&asset.Kind,
		&asset.Source,
		&asset.Title,
		&asset.MimeType,
		&asset.DurationMS,
		&asset.ByteSize,
		&asset.StorageKey,
		&asset.Status,
		&asset.Model,
		&asset.VoiceID,
		&metaRaw,
		&billingReq,
		&asset.ErrorMessage,
		&asset.CreatedAt,
		&asset.UpdatedAt,
		&expiresAt,
	)
	if err != nil {
		return nil, err
	}
	if boardID.Valid && strings.TrimSpace(boardID.String) != "" {
		v := boardID.String
		asset.BoardID = &v
	}
	if billingReq.Valid && strings.TrimSpace(billingReq.String) != "" {
		v := billingReq.String
		asset.BillingRequestID = &v
	}
	if expiresAt.Valid {
		t := expiresAt.Time
		asset.ExpiresAt = &t
	}
	asset.Metadata = service.UnmarshalCanvasAudioMetadata(metaRaw)
	return &asset, nil
}

type canvasAudioExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (r *canvasAudioAssetRepository) Create(ctx context.Context, asset *service.CanvasAudioAsset) error {
	if r == nil || r.db == nil {
		return service.ErrAudioStorageUnavailable
	}
	return createCanvasAudioAsset(ctx, r.db, asset)
}

func createCanvasAudioAsset(ctx context.Context, q canvasAudioExecer, asset *service.CanvasAudioAsset) error {
	if asset == nil {
		return service.ErrAudioStorageUnavailable
	}
	metaRaw, err := service.MarshalCanvasAudioMetadata(asset.Metadata)
	if err != nil {
		return err
	}
	var boardID any
	if asset.BoardID != nil && strings.TrimSpace(*asset.BoardID) != "" {
		boardID = *asset.BoardID
	}
	var billingReq any
	if asset.BillingRequestID != nil && strings.TrimSpace(*asset.BillingRequestID) != "" {
		billingReq = *asset.BillingRequestID
	}
	_, err = q.ExecContext(ctx, `
		INSERT INTO canvas_audio_assets (
			id, user_id, board_id, kind, source, title, mime_type,
			duration_ms, byte_size, storage_key, status, model, voice_id,
			metadata_json, billing_request_id, error_message, created_at, updated_at, expires_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12, $13,
			$14::jsonb, $15, $16, $17, $18, $19
		)
	`,
		asset.ID,
		asset.UserID,
		boardID,
		asset.Kind,
		asset.Source,
		asset.Title,
		asset.MimeType,
		asset.DurationMS,
		asset.ByteSize,
		asset.StorageKey,
		asset.Status,
		asset.Model,
		asset.VoiceID,
		string(metaRaw),
		billingReq,
		asset.ErrorMessage,
		asset.CreatedAt,
		asset.UpdatedAt,
		asset.ExpiresAt,
	)
	return err
}

func (r *canvasAudioAssetRepository) GetByIDForUser(ctx context.Context, userID int64, assetID string) (*service.CanvasAudioAsset, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	row := r.db.QueryRowContext(ctx, `
		SELECT `+canvasAudioSelectCols+`
		FROM canvas_audio_assets
		WHERE user_id = $1 AND id = $2
	`, userID, assetID)
	asset, err := scanCanvasAudioAsset(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return asset, err
}

func (r *canvasAudioAssetRepository) GetByBillingRequestID(ctx context.Context, userID int64, billingRequestID string) (*service.CanvasAudioAsset, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	row := r.db.QueryRowContext(ctx, `
		SELECT `+canvasAudioSelectCols+`
		FROM canvas_audio_assets
		WHERE user_id = $1 AND billing_request_id = $2
	`, userID, billingRequestID)
	asset, err := scanCanvasAudioAsset(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return asset, err
}

func (r *canvasAudioAssetRepository) ListForUser(ctx context.Context, userID int64, filter service.CanvasAudioAssetFilter) ([]*service.CanvasAudioAsset, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	args := []any{userID}
	clauses := []string{"user_id = $1"}
	if filter.BoardID != "" {
		args = append(args, filter.BoardID)
		clauses = append(clauses, fmt.Sprintf("board_id = $%d", len(args)))
	}
	if filter.Kind != "" {
		args = append(args, filter.Kind)
		clauses = append(clauses, fmt.Sprintf("kind = $%d", len(args)))
	}
	args = append(args, filter.Limit, filter.Offset)
	query := fmt.Sprintf(
		`SELECT %s FROM canvas_audio_assets WHERE %s ORDER BY created_at DESC LIMIT $%d OFFSET $%d`,
		canvasAudioSelectCols,
		strings.Join(clauses, " AND "),
		len(args)-1,
		len(args),
	)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]*service.CanvasAudioAsset, 0)
	for rows.Next() {
		asset, err := scanCanvasAudioAsset(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, asset)
	}
	return items, rows.Err()
}

func (r *canvasAudioAssetRepository) UpdateStatusAndContent(ctx context.Context, asset *service.CanvasAudioAsset) error {
	if r == nil || r.db == nil || asset == nil {
		return service.ErrAudioStorageUnavailable
	}
	return updateCanvasAudioAsset(ctx, r.db, asset)
}

func updateCanvasAudioAsset(ctx context.Context, q canvasAudioExecer, asset *service.CanvasAudioAsset) error {
	metaRaw, err := service.MarshalCanvasAudioMetadata(asset.Metadata)
	if err != nil {
		return err
	}
	res, err := q.ExecContext(ctx, `
		UPDATE canvas_audio_assets
		SET status = $3,
		    mime_type = $4,
		    duration_ms = $5,
		    byte_size = $6,
		    storage_key = $7,
		    metadata_json = $8::jsonb,
		    error_message = $9,
		    updated_at = $10
		WHERE user_id = $1 AND id = $2
		  AND status IN ('pending', 'processing')
	`,
		asset.UserID,
		asset.ID,
		asset.Status,
		asset.MimeType,
		asset.DurationMS,
		asset.ByteSize,
		asset.StorageKey,
		string(metaRaw),
		asset.ErrorMessage,
		asset.UpdatedAt,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return service.ErrAudioAssetStateConflict
	}
	return err
}

func (r *canvasAudioAssetRepository) DeleteForUser(ctx context.Context, userID int64, assetID string) (*service.CanvasAudioAsset, error) {
	if r == nil || r.db == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	row := r.db.QueryRowContext(ctx, `
		DELETE FROM canvas_audio_assets
		WHERE user_id = $1 AND id = $2
 AND NOT (status = 'processing' AND source = 'ai_bgm_generated' AND COALESCE(metadata_json->>'provider_id','')='kie_suno')
		RETURNING `+canvasAudioSelectCols,
		userID, assetID,
	)
	asset, err := scanCanvasAudioAsset(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return asset, err
}

// =============================================================================
// Dual-mode private audio binary store (Object Storage preferred, local disk fallback)
// =============================================================================

type compositeCanvasAudioBlobStore struct {
	objectStore service.BatchImageUpscaleObjectStore
	objectPfx   string
	localDir    string
}

func ProvideCanvasAudioBlobStore(deliveryStore service.BatchImageDeliveryObjectStore, cfg *config.Config) service.CanvasAudioBlobStore {
	objStore, _ := deliveryStore.(service.BatchImageUpscaleObjectStore)
	prefix := ""
	localDir := ""
	if cfg != nil {
		prefix = cfg.BatchImage.DeliveryCOSPrefix
		if d := strings.TrimSpace(cfg.Pricing.DataDir); d != "" {
			localDir = filepath.Join(d, "canvas-audio")
		}
	}
	if localDir == "" {
		if d := strings.TrimSpace(os.Getenv("DATA_DIR")); d != "" {
			localDir = filepath.Join(d, "canvas-audio")
		}
	}
	return NewCanvasAudioBlobStore(objStore, prefix, localDir)
}

func NewCanvasAudioBlobStore(objectStore service.BatchImageUpscaleObjectStore, objectPrefix, localDir string) service.CanvasAudioBlobStore {
	cleanDir := strings.TrimSpace(localDir)
	if cleanDir == "" {
		cleanDir = filepath.Join(os.TempDir(), "sub2api-canvas-audio")
	}
	return &compositeCanvasAudioBlobStore{
		objectStore: objectStore,
		objectPfx:   strings.Trim(strings.TrimSpace(objectPrefix), "/"),
		localDir:    filepath.Clean(cleanDir),
	}
}

func (s *compositeCanvasAudioBlobStore) fullObjectKey(key string) string {
	clean := strings.TrimLeft(strings.TrimSpace(key), "/")
	if s.objectPfx == "" {
		return clean
	}
	return s.objectPfx + "/" + clean
}

func (s *compositeCanvasAudioBlobStore) safeLocalPath(key string) (string, error) {
	cleaned := filepath.Clean(strings.TrimLeft(strings.TrimSpace(key), "/\\"))
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") || filepath.IsAbs(cleaned) {
		return "", service.ErrAudioAssetInvalid
	}
	full := filepath.Join(s.localDir, cleaned)
	rel, err := filepath.Rel(s.localDir, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", service.ErrAudioAssetInvalid
	}
	return full, nil
}

func (s *compositeCanvasAudioBlobStore) Put(ctx context.Context, key, contentType string, data []byte) error {
	if s.objectStore != nil {
		return s.objectStore.Put(ctx, s.fullObjectKey(key), contentType, bytes.NewReader(data), int64(len(data)))
	}
	target, err := s.safeLocalPath(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".audio-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *compositeCanvasAudioBlobStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, string, error) {
	if s.objectStore != nil {
		return s.objectStore.Open(ctx, s.fullObjectKey(key))
	}
	target, err := s.safeLocalPath(key)
	if err != nil {
		return nil, 0, "", err
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, 0, "", err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, "", err
	}
	return f, info.Size(), "", nil
}

func (s *compositeCanvasAudioBlobStore) Delete(ctx context.Context, key string) error {
	if s.objectStore != nil {
		return s.objectStore.Delete(ctx, []string{s.fullObjectKey(key)})
	}
	target, err := s.safeLocalPath(key)
	if err != nil {
		return err
	}
	err = os.Remove(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
