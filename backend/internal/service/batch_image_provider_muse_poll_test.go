//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type imagePollTestRepo struct {
	*fakeBatchImageRepository
	*batchImageCheckpointMemory
}

func TestMuseBatchPollReviewAndBackoff(t *testing.T) {
	for _, scenario := range []string{"id", "alias", "kind", "output kind", "no identity", "malformed", "401", "403", "404", "expired", "429", "503", "valid"} {
		t.Run(scenario, func(t *testing.T) {
			var posts, gets atomic.Int32
			encoded := museTestPNG(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
					w.WriteHeader(202)
					fmt.Fprint(w, `{"id":"receipt-1","status":"queued"}`)
					return
				}
				gets.Add(1)
				id, kind, outKind := `"task_id":"receipt-1",`, "image", "image"
				switch scenario {
				case "401", "403", "404", "429", "503":
					w.WriteHeader(map[string]int{"401": 401, "403": 403, "404": 404, "429": 429, "503": 503}[scenario])
					return
				case "malformed":
					fmt.Fprint(w, "{")
					return
				case "id":
					id = `"id":"another",`
				case "alias":
					id += `"id":"other",`
				case "no identity":
					id = ""
				case "kind":
					kind = "video"
				case "output kind":
					outKind = "video"
				}
				fmt.Fprintf(w, `{%s"kind":%q,"status":"completed","data":[{"kind":%q,"b64_json":%q}]}`, id, kind, outKind, encoded)
			}))
			defer srv.Close()
			ctx := t.Context()
			store := newFakeOpenAIImageBatchStore()
			repo := &imagePollTestRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
			worker := func() *OpenAIImagesBatchProvider {
				p := newTestMuseProvider(store, testOpenAIImageBatchObjectPrefix)
				p.checkpoints, p.config = repo, newDirectTestConfig("")
				return p
			}
			p := worker()
			a := museTestAccount(srv.URL)
			a.Concurrency = 1
			job := museSubmitJob(t, p, a, "imgbatch_musepoll")
			job.Status = BatchImageJobStatusRunning
			job.HoldAmount = new(float64)
			*job.HoldAmount = 0.15
			repo.jobs[job.BatchID] = job
			_, err := p.Advance(ctx, job, a)
			require.NoError(t, err)
			key := p.itemAttemptKey(job.BatchID, 0)
			age := time.Minute
			if scenario == "expired" {
				age = batchImageOpenAIItemTimeout + time.Second
			}
			marker := time.Now().Add(-age).UTC().Format(time.RFC3339Nano)
			require.NoError(t, store.Put(ctx, key, "text/plain", strings.NewReader(marker), int64(len(marker))))
			// The new provider has no in-process poll counter or clock.
			p = worker()
			status, err := p.Advance(ctx, job, a)
			require.NoError(t, err)
			require.Equal(t, int32(1), posts.Load())
			if scenario == "expired" {
				require.Zero(t, gets.Load())
			} else {
				require.Equal(t, int32(1), gets.Load())
			}
			if scenario == "valid" {
				require.True(t, status.Done)
				cp, err := repo.GetBatchImageCheckpoint(ctx, job.BatchID, "one", BatchImageCheckpointSource)
				require.NoError(t, err)
				require.NotNil(t, cp)
				require.Contains(t, string(cp.Data), encoded)
				return
			}
			require.False(t, status.Done)
			require.Empty(t, repo.entries)
			exists, err := store.Exists(ctx, key+".upstream")
			require.NoError(t, err)
			require.True(t, exists)
			if scenario == "429" || scenario == "503" {
				require.GreaterOrEqual(t, status.SuggestedRequeueAfter, 16*time.Second)
				require.LessOrEqual(t, status.SuggestedRequeueAfter, 40*time.Second)
				require.Equal(t, BatchImageJobStatusRunning, job.Status)
				return
			}
			require.Equal(t, BatchImageJobStatusIndexing, job.Status)
			require.Equal(t, batchImageIndexReview, batchImageDerefString(job.LastErrorCode))
			billing := &fakeBatchImageBillingRepo{}
			processor := BatchImageProviderProcessor{Repo: repo, ProviderRegistry: NewBatchImageProviderRegistry(p), AccountResolver: &BatchImageAccountRepositoryResolver{}, BillingRepo: billing}
			next, err := processor.Process(ctx, job.BatchID)
			require.NoError(t, err)
			require.True(t, next.Terminal)
			require.Empty(t, billing.releases)
			require.Equal(t, int32(1), posts.Load())
		})
	}
}

func TestBatchImageWanPollClassification(t *testing.T) {
	for _, tc := range []struct {
		response bridgeResponse
		want     error
	}{
		{bridgeResponse{State: "accepted", TaskID: "task-123"}, errImageBatchItemPending},
		{bridgeResponse{State: "accepted", TaskID: "task-456"}, errImageBatchPollReview},
		{bridgeResponse{State: "rejected", Category: "provider_error"}, errImageBatchPollReview},
		{bridgeResponse{State: "outcome_unknown", Category: "invalid_status_response"}, errImageBatchPollReview},
		{bridgeResponse{State: "outcome_unknown", Category: "provider_error"}, errImageBatchPollTransient},
		{bridgeResponse{State: "completed", TaskStatus: "UNKNOWN"}, errImageBatchPollReview},
	} {
		_, err := wanBatchPollResult(&tc.response, "task-123")
		require.ErrorIs(t, err, tc.want)
	}
	_, err := wanBatchPollResult(&bridgeResponse{State: "completed", TaskStatus: "FAILED"}, "task-123")
	require.Error(t, err)
	require.False(t, errors.Is(err, errImageBatchItemPending))
}

func TestBatchImagePollDeadlineSurvivesWorkerRestart(t *testing.T) {
	store := newFakeOpenAIImageBatchStore()
	req := OpenAIImageBatchItemRequest{StateKey: "one.started.upstream"}
	marker := time.Now().Add(-batchImageOpenAIItemTimeout).UTC().Format(time.RFC3339Nano)
	require.NoError(t, store.Put(t.Context(), "one.started", "text/plain", strings.NewReader(marker), int64(len(marker))))
	for range 2 {
		p := &OpenAIImagesBatchProvider{store: store}
		_, err := p.pollImageTask(t.Context(), req, func(context.Context) (*OpenAIImageBatchItemResult, error) {
			t.Fatal("expired receipt must not call upstream")
			return nil, nil
		})
		require.ErrorIs(t, err, errImageBatchPollReview)
	}
}
