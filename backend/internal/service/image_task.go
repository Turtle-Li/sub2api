package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	ImageTaskStatusProcessing = "processing"
	ImageTaskStatusRetrying   = "retrying"
	ImageTaskStatusCompleted  = "completed"
	ImageTaskStatusFailed     = "failed"

	defaultImageTaskTTL              = 24 * time.Hour
	defaultImageTaskExecutionTimeout = 30 * time.Minute
)

var (
	ErrImageTaskNotFound    = infraerrors.New(http.StatusNotFound, "IMAGE_TASK_NOT_FOUND", "image task not found")
	ErrImageTaskForbidden   = infraerrors.New(http.StatusForbidden, "IMAGE_TASK_FORBIDDEN", "image task does not belong to this API key")
	ErrImageTaskUnavailable = infraerrors.New(http.StatusServiceUnavailable, "IMAGE_TASK_UNAVAILABLE", "image task storage is unavailable")
)

// ImageTaskRecord is the private Redis representation of an asynchronous image
// request. Ownership fields are intentionally omitted from the public view.
type ImageTaskRecord struct {
	ExecutionUntil int64 `json:"execution_until,omitempty"`
	// An upload claim is private. A reader sees processing until its owner
	// publishes a terminal record. Never re-upload after a lost response.
	UploadClaim string `json:"upload_claim,omitempty"`
	UploadUntil int64  `json:"upload_until,omitempty"`

	EntryGroupID     int64           `json:"entry_group_id,omitempty"`
	ExecutionGroupID int64           `json:"execution_group_id,omitempty"`
	Model            string          `json:"model,omitempty"`
	ID               string          `json:"id"`
	UserID           int64           `json:"user_id"`
	APIKeyID         int64           `json:"api_key_id"`
	Status           string          `json:"status"`
	HTTPStatus       int             `json:"http_status,omitempty"`
	Result           json.RawMessage `json:"result,omitempty"`
	Error            json.RawMessage `json:"error,omitempty"`
	Attempt          int             `json:"attempt,omitempty"`
	MaxAttempts      int             `json:"max_attempts,omitempty"`
	CreatedAt        int64           `json:"created_at"`
	CompletedAt      *int64          `json:"completed_at,omitempty"`
	ExpiresAt        int64           `json:"expires_at"`
}

// ImageTask is the API-safe task representation returned to callers.
type ImageTask struct {
	ID          string          `json:"id"`
	TaskID      string          `json:"task_id"`
	Object      string          `json:"object"`
	Status      string          `json:"status"`
	HTTPStatus  int             `json:"http_status,omitempty"`
	ImageURL    string          `json:"image_url,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       json.RawMessage `json:"error,omitempty"`
	Attempt     int             `json:"attempt,omitempty"`
	MaxAttempts int             `json:"max_attempts,omitempty"`
	CreatedAt   int64           `json:"created_at"`
	CompletedAt *int64          `json:"completed_at,omitempty"`
	ExpiresAt   int64           `json:"expires_at"`
}

type ImageTaskOwner struct {
	UserID   int64
	APIKeyID int64
}

type ImageTaskStore interface {
	// CompareAndSwap must not recreate an expired record. A zero ttl
	// preserves the existing retention during the upload claim.
	CompareAndSwap(ctx context.Context, before, after *ImageTaskRecord, ttl time.Duration) (bool, error)
	Save(ctx context.Context, task *ImageTaskRecord, ttl time.Duration) error
	Get(ctx context.Context, id string) (*ImageTaskRecord, error)
}

// ImageStorageResolver reports the currently effective object-storage binding.
// It exists so the async image feature can be switched on and off from the admin
// UI without a restart: the wiring below is fixed at startup, but the answer to
// "is object storage configured right now" is re-read (and cached) per call.
type ImageStorageResolver func() (uploader *ImageResultUploader, enabled bool)

type ImageTaskService struct {
	store            ImageTaskStore
	uploader         *ImageResultUploader
	enabled          bool
	resolve          ImageStorageResolver
	ttl              time.Duration
	resultTTL        time.Duration
	executionTimeout time.Duration
}

func NewImageTaskService(store ImageTaskStore) *ImageTaskService {
	return NewImageTaskServiceWithOptions(store, defaultImageTaskTTL, defaultImageTaskExecutionTimeout)
}

func NewImageTaskServiceWithOptions(store ImageTaskStore, ttl, executionTimeout time.Duration) *ImageTaskService {
	return NewImageTaskServiceWithResultTTL(store, ttl, executionTimeout, ttl)
}

func NewImageTaskServiceWithResultTTL(store ImageTaskStore, ttl, executionTimeout, resultTTL time.Duration) *ImageTaskService {
	if ttl <= 0 {
		ttl = defaultImageTaskTTL
	}
	if resultTTL <= 0 {
		resultTTL = defaultImageTaskTTL
	}
	if executionTimeout <= 0 {
		executionTimeout = defaultImageTaskExecutionTimeout
	}
	return &ImageTaskService{store: store, ttl: ttl, resultTTL: resultTTL, executionTimeout: executionTimeout}
}

// NewImageTaskServiceWithUploader 构造一个已启用的图片任务服务：结果会先经 uploader
// 转存到对象存储再落 Redis。uploader 为 nil 时不做转存（仅用于测试）。
func NewImageTaskServiceWithUploader(store ImageTaskStore, uploader *ImageResultUploader, ttl, executionTimeout time.Duration) *ImageTaskService {
	s := NewImageTaskServiceWithOptions(store, ttl, executionTimeout)
	s.uploader = uploader
	s.enabled = true
	return s
}

// NewImageTaskServiceWithResolver 构造一个由 resolver 决定启用状态的服务：
// 开关与凭证来自后台设置，保存后立即生效，无需重启。
func NewImageTaskServiceWithResolver(store ImageTaskStore, resolve ImageStorageResolver, ttl, executionTimeout time.Duration) *ImageTaskService {
	s := NewImageTaskServiceWithOptions(store, ttl, executionTimeout)
	s.resolve = resolve
	return s
}

func NewImageTaskServiceWithResolverAndResultTTL(store ImageTaskStore, resolve ImageStorageResolver, ttl, executionTimeout, resultTTL time.Duration) *ImageTaskService {
	s := NewImageTaskServiceWithResultTTL(store, ttl, executionTimeout, resultTTL)
	s.resolve = resolve
	return s
}

// current 返回当前生效的 uploader 与启用状态。
// 注入了 resolver 时以 resolver 为准（后台设置可热切换），否则回落到构造时固定的值。
func (s *ImageTaskService) current() (*ImageResultUploader, bool) {
	if s == nil {
		return nil, false
	}
	if s.resolve != nil {
		return s.resolve()
	}
	return s.uploader, s.enabled
}

// Enabled 表示异步图片任务功能是否可用（总开关 + 凭证齐全）。
// 关闭时 handler 直接返回 404，不创建任务、不写 Redis。
func (s *ImageTaskService) Enabled() bool {
	if s == nil || s.store == nil {
		return false
	}
	_, enabled := s.current()
	return enabled
}

// Pollable 表示已创建的任务能否被查询。
// 比 Enabled 弱：只要 store 可用即可，从而在功能被关掉后仍能取回进行中的任务结果。
func (s *ImageTaskService) Pollable() bool {
	return s != nil && s.store != nil
}

func (s *ImageTaskService) ExecutionTimeout() time.Duration {
	if s == nil || s.executionTimeout <= 0 {
		return defaultImageTaskExecutionTimeout
	}
	return s.executionTimeout
}

func (s *ImageTaskService) Create(ctx context.Context, owner ImageTaskOwner) (*ImageTask, error) {
	if s == nil || s.store == nil {
		return nil, ErrImageTaskUnavailable
	}
	now := time.Now().UTC()
	task := &ImageTaskRecord{
		ExecutionUntil: now.Add(s.ExecutionTimeout()).UnixMilli(),
		ID:             "imgtask_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		UserID:         owner.UserID,
		APIKeyID:       owner.APIKeyID,
		Status:         ImageTaskStatusProcessing,
		Attempt:        1,
		MaxAttempts:    3,
		CreatedAt:      now.Unix(),
		ExpiresAt:      now.Add(s.ttl).Unix(),
	}
	if d, ok := BundleDecisionFromContext(ctx); ok {
		task.EntryGroupID, task.ExecutionGroupID, task.Model = d.EntryGroupID, d.LeafGroupID, d.Model
	}
	if err := s.store.Save(ctx, task, s.ttl); err != nil {
		return nil, ErrImageTaskUnavailable.WithCause(err)
	}
	return imageTaskToPublic(task), nil
}

func (s *ImageTaskService) MarkRetrying(ctx context.Context, id string, attempt int) error {
	if s == nil || s.store == nil {
		return ErrImageTaskUnavailable
	}
	task, err := s.pending(ctx, strings.TrimSpace(id))
	if err != nil || task == nil {
		return err
	}
	before := *task
	if attempt < 1 {
		attempt = 1
	}
	task.Status = ImageTaskStatusRetrying
	task.Attempt = attempt
	if task.MaxAttempts <= 0 {
		task.MaxAttempts = 3
	}
	task.CompletedAt = nil
	task.Error = nil
	task.ExpiresAt = time.Now().UTC().Add(s.ttl).Unix()
	if _, err := s.store.CompareAndSwap(ctx, &before, task, s.ttl); err != nil {
		return imageTaskStoreError(err)
	}
	return nil
}

func (s *ImageTaskService) Get(ctx context.Context, owner ImageTaskOwner, id string) (*ImageTask, error) {
	var entry, leaf int64
	if d, ok := BundleDecisionFromContext(ctx); ok {
		entry, leaf = d.EntryGroupID, d.LeafGroupID
	}
	task, err := s.readOwned(ctx, owner, entry, id)
	if err != nil {
		return nil, err
	}
	if task.ExecutionGroupID != leaf {
		return nil, ErrImageTaskNotFound
	}
	if task.expired() {
		// Time out abandoned work only after verifying ownership. This never
		// authorizes a retry, a refund or a second model execution.
		if err := s.timeout(ctx, task); err != nil {
			return nil, err
		}
		task, err = s.store.Get(ctx, task.ID)
		if err != nil {
			return nil, imageTaskStoreError(err)
		}
		if task.UserID != owner.UserID || task.APIKeyID != owner.APIKeyID || task.EntryGroupID != entry || task.ExecutionGroupID != leaf {
			return nil, ErrImageTaskNotFound
		}
	}
	return imageTaskToPublic(task), nil
}

func (s *ImageTaskService) BundleTaskOwner(ctx context.Context, user, key, entry int64, id string) (int64, string, error) {
	if entry <= 0 {
		return 0, "", ErrImageTaskNotFound
	}
	task, err := s.readOwned(ctx, ImageTaskOwner{UserID: user, APIKeyID: key}, entry, id)
	if err != nil {
		return 0, "", err
	}
	if task.ExecutionGroupID <= 0 || task.Model == "" {
		return 0, "", ErrImageTaskNotFound
	}
	return task.ExecutionGroupID, task.Model, nil
}

func (s *ImageTaskService) readOwned(ctx context.Context, owner ImageTaskOwner, entry int64, id string) (*ImageTaskRecord, error) {
	if s == nil || s.store == nil {
		return nil, ErrImageTaskUnavailable
	}
	task, err := s.store.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, ErrImageTaskNotFound) {
			return nil, ErrImageTaskNotFound
		}
		return nil, ErrImageTaskUnavailable.WithCause(err)
	}
	if task.UserID != owner.UserID || task.APIKeyID != owner.APIKeyID || task.EntryGroupID != entry {
		// Do not reveal whether a random task ID exists for another caller.
		return nil, ErrImageTaskNotFound
	}
	return task, nil
}

func (task *ImageTaskRecord) expired() bool {
	until := task.ExecutionUntil
	if task.UploadClaim != "" {
		until = task.UploadUntil
	}
	return (task.Status == ImageTaskStatusProcessing || task.Status == ImageTaskStatusRetrying) && until > 0 && time.Now().UnixMilli() >= until
}

func (s *ImageTaskService) timeout(ctx context.Context, task *ImageTaskRecord) error {
	return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusGatewayTimeout, nil, imageTaskErrorJSON("timeout_error", "image task timed out"))
}

func (s *ImageTaskService) Complete(ctx context.Context, id string, statusCode int, result json.RawMessage) error {
	if !json.Valid(result) {
		return s.Fail(ctx, id, http.StatusBadGateway, imageTaskErrorJSON("api_error", "upstream returned a non-JSON image response"))
	}
	task, err := s.pending(ctx, id)
	if err != nil || task == nil {
		return err
	}
	uploader, enabled := s.current()
	if (!enabled || uploader == nil) && validateStoredImageTaskResult(result) != nil {
		return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON("api_error", "image object storage is unavailable"))
	}
	if enabled && uploader != nil {
		// The native uploader uses deterministic object keys. Acquiring the
		// claim AFTER Rewrite would still let a losing worker replace bytes.
		claim := *task
		claim.UploadClaim = uuid.NewString()
		uploadCtx, cancel := context.WithTimeout(ctx, s.ExecutionTimeout())
		defer cancel()
		deadline, _ := uploadCtx.Deadline()
		claim.UploadUntil = deadline.UnixMilli()
		ok, err := s.store.CompareAndSwap(ctx, task, &claim, 0)
		if err != nil {
			return imageTaskStoreError(err)
		}
		if !ok {
			return nil
		}
		task = &claim
		rewritten, err := uploader.Rewrite(uploadCtx, id, result)
		if err != nil {
			logger.L().Error("image_task.offload_failed", zap.String("task_id", id))
			return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON("api_error", "failed to store generated image to object storage"))
		}
		if task.expired() {
			return s.timeout(ctx, task)
		}
		if validateStoredImageTaskResult(rewritten) != nil {
			return s.finish(ctx, task, ImageTaskStatusFailed, http.StatusBadGateway, nil, imageTaskErrorJSON("api_error", "image storage returned no image"))
		}
		result = rewritten
	}
	return s.finish(ctx, task, ImageTaskStatusCompleted, statusCode, result, nil)
}

// CompleteStored persists a result that the gateway has already written to
// object storage under the task ID. It deliberately does not call Rewrite
// again, preventing duplicate objects and a second fallible download/upload.
func (s *ImageTaskService) CompleteStored(ctx context.Context, id string, statusCode int, result json.RawMessage) error {
	if err := validateStoredImageTaskResult(result); err != nil {
		logger.L().Error("image_task.stored_result_invalid", zap.String("task_id", id), zap.Error(err))
		return s.Fail(ctx, id, http.StatusBadGateway, imageTaskErrorJSON("api_error", "generated image was not stored correctly"))
	}
	task, err := s.pending(ctx, id)
	if err != nil || task == nil {
		return err
	}
	return s.finish(ctx, task, ImageTaskStatusCompleted, statusCode, result, nil)
}

func validateStoredImageTaskResult(result json.RawMessage) error {
	if !json.Valid(result) {
		return errors.New("result is not valid JSON")
	}
	var response struct {
		Data []struct {
			URL     string          `json:"url"`
			B64JSON json.RawMessage `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal(result, &response); err != nil {
		return fmt.Errorf("parse stored image result: %w", err)
	}
	if len(response.Data) == 0 {
		return errors.New("stored image result has no images")
	}
	for i, item := range response.Data {
		url := strings.TrimSpace(item.URL)
		if url == "" || strings.HasPrefix(strings.ToLower(url), "data:") {
			return fmt.Errorf("stored image %d has no object-storage URL", i)
		}
		if len(item.B64JSON) > 0 && string(item.B64JSON) != "null" {
			return fmt.Errorf("stored image %d still contains b64_json", i)
		}
	}
	return nil
}

func imageTaskStoreError(err error) error {
	if errors.Is(err, ErrImageTaskNotFound) {
		return ErrImageTaskNotFound
	}
	return ErrImageTaskUnavailable.WithCause(err)
}

func (s *ImageTaskService) pending(ctx context.Context, id string) (*ImageTaskRecord, error) {
	if s == nil || s.store == nil {
		return nil, ErrImageTaskUnavailable
	}
	task, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, imageTaskStoreError(err)
	}
	if task.expired() {
		return nil, s.timeout(ctx, task)
	}
	if (task.Status != ImageTaskStatusProcessing && task.Status != ImageTaskStatusRetrying) || task.UploadClaim != "" {
		return nil, nil
	}
	return task, nil
}

func (s *ImageTaskService) Fail(ctx context.Context, id string, statusCode int, taskErr json.RawMessage) error {
	task, err := s.pending(ctx, id)
	if task == nil || err != nil {
		return err
	}
	if !json.Valid(taskErr) {
		taskErr = imageTaskErrorJSON("api_error", "image generation failed")
	}
	return s.finish(ctx, task, ImageTaskStatusFailed, statusCode, nil, sanitizeImageTaskError(taskErr))
}

func (s *ImageTaskService) finish(ctx context.Context, task *ImageTaskRecord, status string, statusCode int, result, taskErr json.RawMessage) error {
	next := *task
	now := time.Now().UTC()
	completedAt := now.Unix()
	next.UploadClaim, next.UploadUntil, next.ExecutionUntil = "", 0, 0
	next.Status, next.HTTPStatus = status, statusCode
	next.Result, next.Error = result, taskErr
	next.CompletedAt = &completedAt
	next.ExpiresAt = now.Add(s.resultTTL).Unix()
	if _, err := s.store.CompareAndSwap(ctx, task, &next, s.resultTTL); err != nil {
		return imageTaskStoreError(err)
	}
	return nil
}

func imageTaskToPublic(task *ImageTaskRecord) *ImageTask {
	if task == nil {
		return nil
	}
	return &ImageTask{
		ID:          task.ID,
		TaskID:      task.ID,
		Object:      "image.generation.task",
		Status:      task.Status,
		HTTPStatus:  task.HTTPStatus,
		ImageURL:    firstImageTaskURL(task.Result),
		Result:      task.Result,
		Error:       task.Error,
		Attempt:     task.Attempt,
		MaxAttempts: task.MaxAttempts,
		CreatedAt:   task.CreatedAt,
		CompletedAt: task.CompletedAt,
		ExpiresAt:   task.ExpiresAt,
	}
}

func firstImageTaskURL(result json.RawMessage) string {
	if len(result) == 0 || !json.Valid(result) {
		return ""
	}
	var response struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if json.Unmarshal(result, &response) != nil || len(response.Data) == 0 {
		return ""
	}
	return strings.TrimSpace(response.Data[0].URL)
}

func imageTaskErrorJSON(errorType, message string) json.RawMessage {
	data, _ := json.Marshal(map[string]string{"type": errorType, "message": message})
	return data
}

const imageTaskSafetyBlockedMessage = "Image generation was blocked by the provider's content safety policy. Revise the prompt or reference images and try again."

func sanitizeImageTaskError(taskErr json.RawMessage) json.RawMessage {
	var payload struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(taskErr, &payload); err != nil {
		return taskErr
	}
	text := strings.ToLower(strings.TrimSpace(payload.Type + " " + payload.Code + " " + payload.Message))
	if !strings.Contains(text, "moderation_blocked") &&
		!strings.Contains(text, "content_policy_violation") &&
		!strings.Contains(text, "safety") &&
		!strings.Contains(text, "prohibited") &&
		!strings.Contains(text, "blocked by") {
		return taskErr
	}
	data, _ := json.Marshal(map[string]string{
		"type":    "content_policy_violation",
		"code":    "content_policy_violation",
		"message": imageTaskSafetyBlockedMessage,
	})
	return data
}
