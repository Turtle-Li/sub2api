//go:build integration

package repository

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Test transports can model relay receipts but have no real HTTP client fallback.
type offlineVideoUpstream struct {
	service.HTTPUpstream
	do func(*http.Request, int64) (*http.Response, error)
}

func (u offlineVideoUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	return u.do(req, id)
}

func offlineVideoJSON(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

func TestGoodPutWanVideoBillingDurationAndReceiptTier(t *testing.T) {
	ctx := t.Context()
	db := testEmptyDatabase(t)
	require.NoError(t, ApplyMigrations(ctx, db))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	group := mustCreateGroup(t, client, &service.Group{Name: "Wan billing " + uuid.NewString(), Platform: service.PlatformOpenAI, IsExclusive: true})
	account := mustCreateAccount(t, client, &service.Account{Name: "Offline Wan billing", Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI,
		Credentials: map[string]any{"base_url": "https://api.goodputai.cn/v1", "api_key": "fixture-only", "model_mapping": map[string]any{service.GoodPutWanVideoModel: service.GoodPutWanVideoModel}}})
	repo := &usageBillingRepository{db: db}
	tests := []struct {
		name, size, tier, wantState string
		seconds, receiptTier        int
		price                       float64
		job                         service.DurableVideoJob
	}{
		{name: "2s at 480p", size: "832x480", tier: "480p", seconds: 2, receiptTier: 480, price: .6, wantState: "completed"},
		{name: "30s at 1080p", size: "1080x1920", tier: "1080p", seconds: 30, receiptTier: 1080, price: 36, wantState: "completed"},
		{name: "mismatched receipt tier", size: "832x480", tier: "480p", seconds: 2, receiptTier: 720, price: .6, wantState: "review"},
	}
	receipts := map[string]string{}
	for i := range tests {
		tc := &tests[i]
		user := mustCreateUser(t, client, &service.User{Balance: 50})
		key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &group.ID, Quota: 50})
		req, err := service.ParseGoodPutVideoRequest("application/json", []byte(fmt.Sprintf(`{"model":%q,"prompt":"offline test","size":%q,"seconds":%d}`, service.GoodPutWanVideoModel, tc.size, tc.seconds)))
		require.NoError(t, err)
		info := req.Info()
		require.Equal(t, tc.tier, info.Resolution)
		id := uuid.NewString()
		native := "video_" + strings.ReplaceAll(id, "-", "")
		tc.job = service.DurableVideoJob{ID: id, UserID: user.ID, APIKeyID: key.ID, GroupID: group.ID, AccountID: account.ID,
			Model: info.Model, Seconds: info.DurationSeconds, Resolution: info.Resolution, HoldAmount: tc.price, ReferenceAmount: tc.price,
			Multiplier: 1, Currency: "USD"}
		require.NoError(t, repo.ReserveVideoJob(ctx, tc.job, false))
		require.NoError(t, repo.AttachVideoReceipt(ctx, id, "gpv_"+id, native))
		assertVideoTestWallet(t, db, user.ID, 50-tc.price, tc.price)
		receipts["/v1/videos/"+native] = fmt.Sprintf(`{"id":%q,"status":"completed","usage":{"duration_seconds":%d,"SR":%d,"video_count":1}}`, native, tc.seconds, tc.receiptTier)
	}
	var unexpected atomic.Int32
	upstream := offlineVideoUpstream{do: func(req *http.Request, id int64) (*http.Response, error) {
		body, ok := receipts[req.URL.Path]
		if !ok || id != account.ID || req.URL.Host != "api.goodputai.cn" || req.Method != http.MethodGet {
			unexpected.Add(1)
			return nil, fmt.Errorf("unexpected offline GoodPut request")
		}
		return offlineVideoJSON(body), nil
	}}
	conc := service.NewConcurrencyService(NewConcurrencyCache(testRedis(t), 2, 15))
	gw := service.NewOpenAIGatewayService(NewAccountRepository(client, db, nil), nil, repo, nil, nil, nil, nil,
		&config.Config{}, nil, conc, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var job *service.DurableVideoJob
			require.Eventually(t, func() bool {
				var err error
				job, err = repo.FindVideoJob(ctx, "gpv_"+tc.job.ID, tc.job.UserID, tc.job.APIKeyID, group.ID)
				return err == nil && job != nil && job.State == tc.wantState
			}, 16*time.Second, 50*time.Millisecond)
			require.Equal(t, tc.tier, job.Resolution)
			var count int
			var cost, quotaUsed float64
			var duration int
			var tier string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(actual_cost),0),
				COALESCE(MAX(video_duration_seconds),0),COALESCE(MAX(video_resolution),'') FROM usage_logs WHERE api_key_id=$1`, job.APIKeyID).Scan(&count, &cost, &duration, &tier))
			require.NoError(t, db.QueryRowContext(ctx, `SELECT quota_used FROM api_keys WHERE id=$1`, job.APIKeyID).Scan(&quotaUsed))
			if tc.wantState == "review" {
				require.Equal(t, service.GoodPutReviewUsageUnverified, job.ReviewReason)
				require.Zero(t, job.BilledSeconds)
				require.Zero(t, count)
				require.Zero(t, quotaUsed)
				assertVideoTestWallet(t, db, job.UserID, 50-tc.price, tc.price)
				return
			}
			require.Equal(t, tc.seconds, job.BilledSeconds)
			require.Equal(t, 1, count)
			require.Equal(t, tc.seconds, duration)
			require.Equal(t, tc.tier, tier)
			require.InDelta(t, tc.price, cost, 1e-8)
			require.InDelta(t, tc.price, quotaUsed, 1e-8)
			assertVideoTestWallet(t, db, job.UserID, 50-tc.price, 0)
		})
	}
	require.Zero(t, unexpected.Load())
}
