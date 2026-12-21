//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func ccRetryTestSubmit(t *testing.T, gw *OpenAIGatewayService, ctx context.Context, media CCMediaList) *DurableVideoJob {
	t.Helper()
	// Use the synctest clock for the procurement TTL, restoring the real snapshot on exit.
	restore, err := InstallCCCatalogFixture(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(restore)
	k, _ := ccTestCard(CCVideoModel)
	j, err := gw.SubmitCCVideoJob(ctx, k, &CCVideoRequest{Prompt: "waves", Model: CCVideoModel, Size: "1280x720", Seconds: 5, Media: media})
	require.NoError(t, err)
	return j
}

func TestCCVideoOverloadSynchronous(t *testing.T) {
	for _, tc := range []struct {
		name  string
		http  int
		body  string
		final string
		posts int
	}{
		{"429", 429, `{"error":{"message":"rate limited"}}`, "pending", 2},
		{"400", 400, `{"error":"model is busy"}`, "pending", 2},
		{"422 code", 422, `{"code":"MODEL_OVERLOADED"}`, "pending", 2},
		{"plain refusal", 400, `temporarily busy`, "pending", 2},
		{"200", 200, `{"status":"FAILED: overloaded"}`, "pending", 2},
		{"exhausted", 200, `{"status":"FAILED","message":"The requested model is temporarily overloaded."}`, "failed", 3},
		{"timeout after refusal", 429, `{"message":"too many requests"}`, "review", 2},
		{"cancel while waiting", 429, `{"message":"too many requests"}`, "failed", 1},
		{"ambiguous 503", 503, `{"error":"overloaded"}`, "review", 1},
		{"truncated refusal", 429, `{"message":"overloaded"}`, "review", 1},
		{"proxy page", 429, `<html>overloaded</html>`, "review", 1},
		{"conflicting rejection", 429, `{"task_id":"issued","error":"overloaded"}`, "review", 1},
		{"conflicting 200", 200, `{"task_id":"issued","status":"FAILED: overloaded"}`, "review", 1},
		{"connection lost", 0, "", "review", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				repo := &ccTestLedger{}
				start := time.Now()
				posts := 0
				gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
					require.Equal(t, "POST", req.Method)
					require.Equal(t, time.Duration(posts)*5*time.Second, time.Since(start))
					require.Equal(t, posts, repo.job.OverloadRetryCount)
					posts++
					if tc.http == 0 {
						return nil, io.ErrUnexpectedEOF
					}
					if tc.name == "cancel while waiting" {
						time.AfterFunc(time.Second, cancel)
					}
					if posts == 2 && tc.name == "timeout after refusal" {
						return nil, context.DeadlineExceeded
					}
					if posts > 1 && tc.final == "pending" {
						return ccTestHTTP(`{"status":"RUNNING","task_id":"native"}`), nil
					}
					resp := ccTestHTTP(tc.body)
					resp.StatusCode = tc.http
					if tc.name == "truncated refusal" {
						resp.ContentLength = int64(len(tc.body) + 100)
					}
					return resp, nil
				}})
				j := ccRetryTestSubmit(t, gw, ctx, nil)
				require.Equal(t, tc.posts, posts)
				require.Equal(t, tc.final, j.State)
				require.Equal(t, 1, repo.reservations)
				require.Equal(t, posts-1, repo.job.OverloadRetryCount)
				if j.State == "failed" {
					require.Equal(t, j.HoldAmount, repo.refunded)
					require.Equal(t, "upstream_overloaded", j.FailureCode)
					out := CCVideoPublic(j)
					require.Equal(t, "retry_after_delay", out["retry_policy"])
					require.Equal(t, false, out["charged"])
					b, err := json.Marshal(out["error"])
					require.NoError(t, err)
					require.JSONEq(t, `{"code":"upstream_overloaded","message":"当前模型繁忙，请稍后再试"}`, string(b))
				} else {
					require.Zero(t, repo.refunded)
				}
				if j.State == "review" {
					require.Empty(t, repo.job.RetryPayload)
					require.Equal(t, "poll_only", CCVideoPublic(j)["retry_policy"])
				}
			})
		})
	}
}

func TestCCVideoOverloadRetryKlingBody(t *testing.T) {
	gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{})
	req := CCVideoRequest{Model: CCVideoKling45Model, Prompt: "pan", Seconds: 10, Media: CCMediaList{
		{Type: "last_frame", URL: "https://cdn.example.org/end.png"},
		{Type: "first_frame", URL: "https://cdn.example.org/start.png"},
	}}
	j := DurableVideoJob{Model: req.Model, Seconds: req.Seconds, RetryPayload: req.ccRetryPayload(), CCPlan: CCVideoPlan{
		LogicalModel: req.Model, UpstreamModel: "cc-kling-4.5-1080", Resolution: "1080p", Ratio: "16:9", Seconds: req.Seconds, ProtocolAdapter: "cc_kling_v1",
	}}
	require.Contains(t, string(j.RetryPayload), "last_frame")
	retryBody, err := gw.ccRetryBody(t.Context(), j)
	require.NoError(t, err)
	body, err := req.body(t.Context(), j, nil, "")
	require.NoError(t, err)
	require.JSONEq(t, string(body), string(retryBody))
	require.NotContains(t, string(retryBody), "last_frame")
}

type ccResignStore struct {
	ccMemoryStore
	signs int
}

func (s *ccResignStore) PresignGet(_ context.Context, k, _ string, ttl time.Duration) (string, error) {
	if ttl != time.Hour {
		return "", errCCNotSent
	}
	s.signs++
	return fmt.Sprintf("https://cos.example.org/%s?sig=%d", k, s.signs), nil
}

func TestCCVideoOverloadAsyncAndSharedBudget(t *testing.T) {
	for _, name := range []string{"success", "exhausted", "mixed", "repeat refusal", "uncertain", "attach failure", "expired", "review", "no payload", "invalid payload"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				repo := &ccTestLedger{}
				store := &ccResignStore{}
				posts := 0
				gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(req *http.Request, _ int64) (*http.Response, error) {
					if req.Method == "GET" {
						if req.URL.Host == "cdn.example.org" {
							return ccTestHTTP("0000ftypisomtestvideo"), nil
						}
						require.Equal(t, "/v1/videos/"+repo.job.NativeID, req.URL.Path)
						if name == "success" && posts == 2 {
							return ccTestHTTP(`{"status":"SUCCEEDED","object":"https://cdn.example.org/movie.mp4"}`), nil
						}
						return ccTestHTTP(fmt.Sprintf(`{"status":"FAILED","task_id":%q,"error":{"message":"The requested model is temporarily overloaded."}}`, repo.job.NativeID)), nil
					}
					posts++
					body, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.Contains(t, string(body), fmt.Sprintf("sig=%d", store.signs))
					if name == "mixed" && posts == 1 || name == "repeat refusal" && posts > 1 {
						return ccTestHTTP(`{"status":"FAILED: overload"}`), nil
					}
					if name == "uncertain" && posts > 1 {
						resp := ccTestHTTP(`{"message":"overloaded"}`)
						resp.StatusCode = 503
						return resp, nil
					}
					if name == "attach failure" && posts > 1 {
						repo.failReceipt = true
					}
					return ccTestHTTP(fmt.Sprintf(`{"status":"RUNNING","task_id":"native%d"}`, posts)), nil
				}})
				gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{}, store, nil, gw.cfg))
				j := ccRetryTestSubmit(t, gw, ctx, CCMediaList{{Type: "reference_voice", URL: "data:audio/wav;base64,UklGRjAwMDBXQVZF"}})
				require.Equal(t, "pending", j.State)
				require.JSONEq(t, `{"prompt":"waves","media":[{"type":"reference_voice","cos_input_index":0}]}`, string(repo.job.RetryPayload))
				require.Empty(t, j.RetryPayload)
				switch name {
				case "expired":
					repo.job.CreatedAt = time.Now().Add(-31 * time.Minute)
				case "review":
					repo.job.State = "review"
					gw.usageBillingRepo = &ccReviewClaimLedger{repo}
				case "no payload":
					repo.job.RetryPayload = nil
				case "invalid payload":
					repo.job.RetryPayload = []byte(`{"prompt":"waves","media":[{"type":"reference_voice","cos_input_index":9}]}`)
				}
				gw.reconcileCCStatusOnly(ctx)
				for range 2 {
					if repo.job.ReviewReason != "overload_retry" {
						break
					}
					before := posts
					require.Equal(t, "in_progress", CCVideoPublic(&repo.job)["status"])
					require.Zero(t, repo.refunded)
					require.Empty(t, store.deleted)
					gw.reconcileCCStatusOnly(ctx)
					time.Sleep(5*time.Second - time.Nanosecond)
					gw.reconcileCCOverloadRetry(ctx)
					require.Equal(t, before, posts)
					time.Sleep(time.Nanosecond)
					gw.reconcileCCOverloadRetry(ctx)
					gw.reconcileCCOverloadRetry(ctx)
					if repo.job.State == "pending" {
						require.Equal(t, fmt.Sprintf("native%d", posts), repo.job.NativeID)
						gw.reconcileCCStatusOnly(ctx)
					}
				}
				require.Empty(t, repo.job.RetryPayload)
				require.Len(t, store.puts, 1)
				require.Equal(t, 1, repo.reservations)
				switch name {
				case "success":
					require.Equal(t, 2, posts)
					require.Equal(t, 2, store.signs)
					require.Equal(t, "archiving", repo.job.DeliveryPhase)
					require.True(t, gw.reconcileCCArchive(ctx))
					require.False(t, gw.reconcileCCSettle(ctx), "archive already settled the only hold")
					require.Equal(t, "completed", repo.job.State)
					require.Equal(t, 1, repo.finishes)
					require.Zero(t, repo.refunded)
				case "uncertain", "attach failure":
					require.Equal(t, 2, posts)
					require.Equal(t, "review", repo.job.State)
					require.Zero(t, repo.refunded)
					require.Empty(t, store.deleted)
				default:
					if name == "expired" || name == "review" || name == "no payload" || name == "invalid payload" {
						require.Equal(t, 1, posts)
					} else {
						require.Equal(t, 3, posts)
						require.Equal(t, 2, repo.job.OverloadRetryCount)
					}
					require.Equal(t, 1, repo.finishes)
					require.Equal(t, "failed", repo.job.State)
					require.Equal(t, j.HoldAmount, repo.refunded)
					require.Equal(t, "upstream_overloaded", repo.job.FailureCode)
					require.Equal(t, VideoOverloadedMessage, repo.job.FailureMessage)
					require.Equal(t, store.puts, store.deleted)
				}
			})
		})
	}
}
