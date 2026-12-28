//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/stretchr/testify/require"
)

type ccRelayFake struct {
	*fakeMediaCloudObjectStore
	failure   error
	key, ack  string
	badLength bool
}

const relayMovie = "0000ftypisomvideo"

func (f *ccRelayFake) FetchAndPutCCVideoViaShanghai(ctx context.Context, key, _ string) (shanghaidelivery.FetchObjectReceipt, error) {
	f.key = key
	if f.failure != nil {
		return shanghaidelivery.FetchObjectReceipt{}, f.failure
	}
	r := shanghaidelivery.FetchObjectReceipt{Bytes: int64(len(relayMovie)), ContentType: "video/mp4", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(relayMovie))), MD5Base64: "AAAAAAAAAAAAAAAAAAAAAA==", Published: true}
	if f.badLength {
		r.Bytes++
	}
	return r, f.Put(ctx, key, r.ContentType, strings.NewReader(relayMovie), r.Bytes)
}
func (f *ccRelayFake) AckShanghaiFetchObject(_ context.Context, key string) error {
	f.ack = key
	return nil
}

func TestCCVideoShanghaiSettlementFence(t *testing.T) {
	for _, mode := range []string{"studio", "bearer", "bad_length", "ssrf_blocked", "too_large", "invalid_url", "not_video", "host_not_allowed", "transport", "excluded", "uncertain_metadata"} {
		t.Run(mode, func(t *testing.T) {
			j := DurableVideoJob{ID: "job", PublicID: "receipt", StudioRequestID: "studio", UserID: 23, APIKeyID: 3, State: "pending", Model: CCVideoModel, DeliveryPhase: "archiving", ArchiveLeaseToken: "lease", CreatedAt: time.Now()}
			if mode == "studio" || mode == "uncertain_metadata" {
				j.APIKeyID = 0
			}
			repo := &ccTestLedger{job: j}
			gets := 0
			gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(r *http.Request, _ int64) (*http.Response, error) {
				gets++
				require.True(t, HTTPUpstreamPublicHostsOnly(r.Context()))
				require.True(t, HTTPUpstreamRedirectsDisabled(r.Context()))
				return ccTestHTTP(relayMovie), nil
			}})
			gw.cfg.BatchImage.ShanghaiVideoFetchCanaryUserID = 23
			f := &ccRelayFake{fakeMediaCloudObjectStore: newFakeMediaCloudObjectStore()}
			store := &fakeMediaCloudStore{saveResult: true}
			gw.SetMediaCloud(NewMediaCloudService(store, f, nil, gw.cfg))
			switch mode {
			case "studio", "bearer":
			case "excluded":
				gw.cfg.BatchImage.ShanghaiVideoFetchCanaryUserID = 24
			case "bad_length":
				f.badLength = true
			case "transport":
				f.failure = errors.New("down")
			case "uncertain_metadata":
				store.saveErr = errors.New("uncertain")
			default:
				f.failure = shanghaidelivery.FetchError{Code: mode}
			}
			err := gw.archiveCCPreSettlement(t.Context(), repo, j, ccTestAccount(), "https://cdn.example.org/v.mp4", "lease")
			switch mode {
			case "excluded", "host_not_allowed", "transport":
				require.NoError(t, err)
				require.Equal(t, 1, gets)
				require.Empty(t, f.ack)
				require.Equal(t, 1, repo.finishes)
			case "studio", "bearer":
				require.NoError(t, err)
				require.Zero(t, gets)
				require.NotEmpty(t, f.key)
				require.Equal(t, f.key, f.ack)
				require.Equal(t, f.key, repo.job.CCDeliveryObjectKey)
				require.Equal(t, 1, repo.finishes)
				if mode == "studio" {
					require.Len(t, store.savedMeta, 1)
					require.Equal(t, f.key, store.savedMeta[0].MediaObjectKey)
					require.Contains(t, f.key, "video-studio/u23/studio/video-")
				}
			default:
				require.Error(t, err)
				require.Zero(t, gets)
				require.Zero(t, repo.finishes)
				require.Empty(t, f.ack)
				require.Empty(t, repo.job.CCDeliveryObjectKey)
			}
		})
	}
}

func TestCCVideoRetryPolicy(t *testing.T) {
	for _, code := range []string{"upstream_rate_limited", "submission_not_sent"} {
		out := CCVideoPublic(&DurableVideoJob{State: "failed", FailureCode: code})
		require.Equal(t, "retry_after_delay", out["retry_policy"])
	}
	out := CCVideoPublic(&DurableVideoJob{State: "review"})
	require.Equal(t, "poll_only", out["retry_policy"])
	require.Equal(t, false, out["resubmit_allowed"])
	require.Equal(t, VideoReviewMessage, out["message"])
}

func TestCCVideoDispatchFailurePolicy(t *testing.T) {
	for _, tc := range []struct{ name, body, code, message string }{
		{"busy", `{"error":{"message":"rate limited"}}`, "upstream_overloaded", VideoOverloadedMessage},
		{"uncertain", `{"error":"rate limited","task_id":"accepted"}`, "outcome_unconfirmed", VideoReviewMessage},
		{"not_sent", "", "submission_not_sent", VideoPreparationMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := CCVideoPlan{UpstreamModel: "cc-sd2.5-480", Resolution: "480p", Ratio: "16:9", Seconds: 5, FinalAmount: 1.2, SpecSHA256: currentRegistry().models[CCVideoModel].SpecSHA256}
			repo := &ccTestLedger{job: DurableVideoJob{ID: "test", Model: CCVideoModel, HoldAmount: plan.FinalAmount, State: "submitting", CCPlan: plan}}
			account := ccTestAccount()
			if tc.name == "not_sent" {
				delete(account.Credentials, "api_key")
			}
			posts := 0
			gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(*http.Request, int64) (*http.Response, error) {
				posts++
				res := ccTestHTTP(tc.body)
				res.StatusCode = 429
				return res, nil
			}})
			j, err := gw.dispatchCC(t.Context(), repo, account, &CCVideoRequest{Prompt: "waves"}, repo.job)
			require.NoError(t, err)
			require.Equal(t, tc.code, repo.job.FailureCode)
			require.Equal(t, tc.message, repo.job.FailureMessage)
			require.Equal(t, 1, repo.finishes)
			require.Equal(t, tc.name == "not_sent", posts == 0)
			if tc.name == "busy" {
				require.Equal(t, 3, posts)
				require.Equal(t, 2, repo.job.OverloadRetryCount)
			}
			out := CCVideoPublic(j)
			if tc.name == "uncertain" {
				require.Zero(t, repo.refunded)
				require.Equal(t, "poll_only", out["retry_policy"])
				require.Equal(t, false, out["resubmit_allowed"])
			} else {
				require.Equal(t, plan.FinalAmount, repo.refunded)
				require.Equal(t, "retry_after_delay", out["retry_policy"])
			}
		})
	}
}

func TestCCVideoChannelHealth(t *testing.T) {
	sku := ccSKUs[CCVideoModel][0]
	snapshot := func(prev *ccCatalogSnapshot, cost float64) *ccCatalogSnapshot {
		row := sku
		row.UpstreamCost = cost
		s := &ccCatalogSnapshot{ActiveSKUs: map[string][]ccSKU{CCVideoModel: {row}}}
		s.priceAlerts = ccPriceAlerts(prev, s)
		return s
	}
	normal := snapshot(nil, sku.UpstreamCost*0.75)
	require.Empty(t, normal.priceAlerts)
	changed := snapshot(normal, sku.UpstreamCost*1.25)
	for range 2 {
		signals := ccCatalogHealth(changed)
		require.Contains(t, signals, CCHealthSignal{Kind: "price_anomaly", Dimension: sku.ID})
		require.Contains(t, signals, CCHealthSignal{Kind: "tier_unavailable", Dimension: CCVideoModel + "/720p"})
		require.Contains(t, signals, CCHealthSignal{Kind: "model_delisted", Dimension: CCVideoFlashModel})
		changed = snapshot(changed, sku.UpstreamCost*1.25)
	}
	require.Empty(t, snapshot(changed, sku.UpstreamCost).priceAlerts)
}

func (f *fakeMediaCloudObjectStore) Stat(_ context.Context, key string) (DeliveryObjectStat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[key]
	return testVideoStat(b, f.types[key], ok)
}

func (f *fakeMediaCloudObjectStore) PutIfAbsent(_ context.Context, key, ct string, r io.Reader, _ int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.objects[key]; ok {
		return false, nil
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return false, err
	}
	f.objects[key] = b
	f.types[key] = ct
	return true, nil
}
func (s *ccMemoryStore) Stat(_ context.Context, key string) (DeliveryObjectStat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	return testVideoStat(b, s.contentTypes[key], ok)
}
func (s *ccMemoryStore) PutIfAbsent(ctx context.Context, key, ct string, r io.Reader, size int64) (bool, error) {
	if _, err := s.Stat(ctx, key); err == nil {
		return false, nil
	}
	err := s.Put(ctx, key, ct, r, size)
	return err == nil, err
}

type ccLeaseLostLedger struct{ *ccTestLedger }

func (r *ccLeaseLostLedger) SaveCCPreSettlementDelivery(context.Context, string, string, string, string, []byte) (bool, error) {
	return false, nil
}

func TestCCVideoShanghaiRetryUsesPersistedAttempt(t *testing.T) {
	for _, mode := range []string{"recover", "missing", "dirty", "lease lost", "studio", "claim rejected"} {
		t.Run(mode, func(t *testing.T) {
			job := DurableVideoJob{ID: "job", PublicID: "receipt", StudioRequestID: "studio", UserID: 23, APIKeyID: 5, State: "pending", Model: CCVideoModel, DeliveryPhase: "archiving", ArchiveLeaseToken: "lease", CreatedAt: time.Now()}
			old := "cc-private/results/job-old"
			if mode == "studio" {
				job.APIKeyID = 0
				old = "video-studio/u23/studio/video-old.mp4"
			}
			ledger := &ccTestLedger{job: job, archiveKey: old}
			var repo CCVideoJobRepository = ledger
			if mode == "lease lost" {
				repo = &ccLeaseLostLedger{ledger}
			}
			gw := ccTestGateway(ledger, goodPutReconcileTransport{call: func(*http.Request, int64) (*http.Response, error) {
				t.Fatal("should not re-poll or download")
				return nil, nil
			}})
			gw.cfg.BatchImage.ShanghaiVideoFetchEnabled = true
			objects := &ccRelayFake{fakeMediaCloudObjectStore: newFakeMediaCloudObjectStore()}
			meta := &fakeMediaCloudStore{saveResult: true}
			gw.SetMediaCloud(NewMediaCloudService(meta, objects, nil, gw.cfg))
			var account *Account
			if mode == "missing" || mode == "dirty" {
				account = ccTestAccount()
			}
			if mode != "missing" {
				payload := relayMovie
				if mode == "dirty" {
					payload = "incorrect header data"
				}
				require.NoError(t, objects.Put(t.Context(), old, "video/mp4", strings.NewReader(payload), int64(len(payload))))
			}
			token := "lease"
			if mode == "claim rejected" {
				token = "expired"
			}
			err := gw.archiveCCPreSettlement(t.Context(), repo, job, account, "https://cdn.example.org/movie.mp4", token)
			require.Empty(t, objects.deleted)
			if mode == "lease lost" || mode == "claim rejected" {
				require.Error(t, err)
				require.Empty(t, objects.ack)
				require.Contains(t, objects.objects, old)
				require.Zero(t, ledger.finishes)
				return
			}
			require.NoError(t, err)
			require.Equal(t, ledger.archiveKey, ledger.job.CCDeliveryObjectKey)
			require.Equal(t, ledger.archiveKey, objects.ack)
			require.Equal(t, 1, ledger.finishes)
			if mode == "missing" || mode == "dirty" {
				require.Equal(t, ledger.archiveKey, objects.key)
			} else {
				require.Empty(t, objects.key)
			}
			if mode == "dirty" {
				require.NotEqual(t, old, ledger.archiveKey)
				require.Contains(t, objects.objects, old)
			} else {
				require.Equal(t, old, ledger.archiveKey)
			}
			if mode == "studio" {
				require.Len(t, meta.savedMeta, 1)
				require.Equal(t, old, meta.savedMeta[0].MediaObjectKey)
				require.Equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte(relayMovie))), meta.savedMeta[0].MediaSHA256)
			}
		})
	}
}
