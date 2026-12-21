//go:build unit

package service

import (
	"context"
	"errors"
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
	r := shanghaidelivery.FetchObjectReceipt{Bytes: int64(len(relayMovie)), ContentType: "video/mp4", SHA256: strings.Repeat("a", 64), MD5Base64: "AAAAAAAAAAAAAAAAAAAAAA==", Published: true}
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
