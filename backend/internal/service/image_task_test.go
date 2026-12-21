package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type imageTaskMemoryStore struct {
	task    *ImageTaskRecord
	ttl     time.Duration
	saveErr error
	getErr  error
}

func (s *imageTaskMemoryStore) Save(_ context.Context, task *ImageTaskRecord, ttl time.Duration) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	copy := *task
	s.task = &copy
	s.ttl = ttl
	return nil
}

func (s *imageTaskMemoryStore) CompareAndSwap(ctx context.Context, before, after *ImageTaskRecord, ttl time.Duration) (bool, error) {
	if !reflect.DeepEqual(s.task, before) {
		return false, nil
	}
	if ttl == 0 {
		ttl = s.ttl
	}
	err := s.Save(ctx, after, ttl)
	return err == nil, err
}

func (s *imageTaskMemoryStore) Get(_ context.Context, _ string) (*ImageTaskRecord, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	if s.task == nil {
		return nil, ErrImageTaskNotFound
	}
	copy := *s.task
	return &copy, nil
}

func TestImageTaskServiceLifecycleAndOwnership(t *testing.T) {
	store := &imageTaskMemoryStore{}
	svc := NewImageTaskServiceWithOptions(store, time.Hour, 10*time.Minute)
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}

	created, err := svc.Create(context.Background(), owner)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusProcessing, created.Status)
	require.Equal(t, created.ID, created.TaskID)
	require.Equal(t, "image.generation.task", created.Object)
	require.Equal(t, time.Hour, store.ttl)
	require.Equal(t, owner.UserID, store.task.UserID)
	require.Equal(t, owner.APIKeyID, store.task.APIKeyID)

	_, err = svc.Get(context.Background(), ImageTaskOwner{UserID: 7, APIKeyID: 10}, created.ID)
	require.ErrorIs(t, err, ErrImageTaskNotFound)

	result := json.RawMessage(`{"created":123,"data":[{"url":"https://example.test/image.png"}]}`)
	require.NoError(t, svc.Complete(context.Background(), created.ID, http.StatusOK, result))

	completed, err := svc.Get(context.Background(), owner, created.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusCompleted, completed.Status)
	require.Equal(t, http.StatusOK, completed.HTTPStatus)
	require.Equal(t, "https://example.test/image.png", completed.ImageURL)
	require.JSONEq(t, string(result), string(completed.Result))
	require.NotNil(t, completed.CompletedAt)
}

func TestImageTaskServiceConfiguredResultTTLIsUsedForTerminalRetention(t *testing.T) {
	store := &imageTaskMemoryStore{}
	processingTTL := 2 * time.Hour
	resultTTL := 7 * time.Minute
	svc := NewImageTaskServiceWithResultTTL(store, processingTTL, 10*time.Minute, resultTTL)
	created, err := svc.Create(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2})
	require.NoError(t, err)
	require.Equal(t, processingTTL, store.ttl)

	require.NoError(t, svc.Complete(context.Background(), created.ID, http.StatusOK, json.RawMessage(`{"data":[]}`)))
	require.Equal(t, resultTTL, store.ttl)
	require.InDelta(t, time.Now().Add(resultTTL).Unix(), store.task.ExpiresAt, 2)
}

func TestImageTaskServiceInvalidResultTTLFallsBackWithoutChangingExecutionTimeout(t *testing.T) {
	svc := NewImageTaskServiceWithResultTTL(&imageTaskMemoryStore{}, time.Hour, 10*time.Minute, 0)
	require.Equal(t, defaultImageTaskTTL, svc.resultTTL)
	require.Equal(t, 10*time.Minute, svc.ExecutionTimeout())

	svc = NewImageTaskServiceWithResultTTL(&imageTaskMemoryStore{}, time.Hour, 10*time.Minute, -time.Second)
	require.Equal(t, defaultImageTaskTTL, svc.resultTTL)
}

func TestImageTaskServiceInvalidResultBecomesFailed(t *testing.T) {
	store := &imageTaskMemoryStore{}
	svc := NewImageTaskServiceWithOptions(store, time.Hour, time.Minute)
	created, err := svc.Create(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2})
	require.NoError(t, err)

	require.NoError(t, svc.Complete(context.Background(), created.ID, http.StatusOK, json.RawMessage(`not-json`)))
	got, err := svc.Get(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2}, created.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusFailed, got.Status)
	require.Equal(t, http.StatusBadGateway, got.HTTPStatus)
	require.Contains(t, string(got.Error), "non-JSON")
}

func TestImageTaskServiceSanitizesProviderSafetyErrors(t *testing.T) {
	store := &imageTaskMemoryStore{}
	svc := NewImageTaskServiceWithOptions(store, time.Hour, time.Minute)
	created, err := svc.Create(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2})
	require.NoError(t, err)

	raw := json.RawMessage(`{"type":"image_generation_user_error","code":"moderation_blocked","message":"Your request was rejected by the safety system. safety_violations=[sexual]."}`)
	require.NoError(t, svc.Fail(context.Background(), created.ID, http.StatusBadRequest, raw))

	got, err := svc.Get(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2}, created.ID)
	require.NoError(t, err)
	var payload struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(got.Error, &payload))
	require.Equal(t, "content_policy_violation", payload.Type)
	require.Equal(t, "content_policy_violation", payload.Code)
	require.Equal(t, imageTaskSafetyBlockedMessage, payload.Message)
	require.NotContains(t, payload.Message, "sexual")
}

func TestImageTaskServiceCompleteStoredRejectsInlineImage(t *testing.T) {
	store := &imageTaskMemoryStore{}
	svc := NewImageTaskServiceWithOptions(store, time.Hour, time.Minute)
	created, err := svc.Create(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2})
	require.NoError(t, err)

	result := json.RawMessage(`{"data":[{"url":"data:image/png;base64,AA==","b64_json":"AA=="}]}`)
	require.NoError(t, svc.CompleteStored(context.Background(), created.ID, http.StatusOK, result))
	got, err := svc.Get(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2}, created.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusFailed, got.Status)
	require.Equal(t, http.StatusBadGateway, got.HTTPStatus)
	require.NotContains(t, string(got.Result), "b64_json")
}

func TestImageTaskServiceMapsStoreFailures(t *testing.T) {
	store := &imageTaskMemoryStore{saveErr: errors.New("redis down")}
	svc := NewImageTaskService(store)

	_, err := svc.Create(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2})
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
}

func TestVirtualBundleImageTaskOwnershipIsNotInheritedOnRebind(t *testing.T) {
	store := &imageTaskMemoryStore{}
	svc := NewImageTaskServiceWithOptions(store, time.Hour, time.Minute)
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
	dec := ResolvedBundleDecision{EntryGroupID: 10, LeafGroupID: 20, Model: "gpt-image-1"}
	ctx := WithBundleDecision(t.Context(), dec)
	task, err := svc.Create(ctx, owner)
	require.NoError(t, err)
	_, err = svc.Get(t.Context(), owner, task.ID)
	require.ErrorIs(t, err, ErrImageTaskNotFound)
	_, err = svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	leaf, model, err := svc.BundleTaskOwner(t.Context(), owner.UserID, owner.APIKeyID, dec.EntryGroupID, task.ID)
	require.NoError(t, err)
	require.Equal(t, dec.LeafGroupID, leaf)
	require.Equal(t, dec.Model, model)
	_, _, err = svc.BundleTaskOwner(t.Context(), owner.UserID, owner.APIKeyID, dec.EntryGroupID+1, task.ID)
	require.ErrorIs(t, err, ErrImageTaskNotFound)
}
