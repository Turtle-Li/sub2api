package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type breakdownTestRedis struct {
	VideoBreakdownRedis
	client     *redis.Client
	beforeSave func(string) error
}

func (r *breakdownTestRedis) EvalText(ctx context.Context, script string, keys []string, args ...any) (string, error) {
	if script == breakdownSave && r.beforeSave != nil {
		if err := r.beforeSave(args[2].(string)); err != nil {
			return "", err
		}
	}
	return r.client.Eval(ctx, script, keys, args...).Text()
}

func (r *breakdownTestRedis) GetBytes(ctx context.Context, key string) ([]byte, error) {
	return r.client.Get(ctx, key).Bytes()
}

func newBreakdownTestRedis(t *testing.T) (*breakdownTestRedis, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &breakdownTestRedis{client: client}, mr
}

func TestVideoBreakdownSaveChecksExpiryAndSummaryTTL(t *testing.T) {
	r, mr := newBreakdownTestRedis(t)
	b := breakdownStore{redis: r, ttl: time.Minute}
	j := VideoBreakdownJob{JobID: uuid.NewString(), UserID: 7, Status: "analyzing", CreatedAt: time.Now()}
	key := breakdownPrefix(7) + "job:" + j.JobID
	summary := breakdownPrefix(7) + "summary:" + j.JobID
	require.ErrorIs(t, b.save(j), ErrVideoBreakdownJobExpired)
	require.False(t, mr.Exists(summary))
	require.NoError(t, mr.Set(key, `{"status":"queued"}`))
	require.NoError(t, b.save(j))
	require.Equal(t, time.Minute, mr.TTL(key))
	mr.FastForward(23 * time.Second)
	mr.Del(summary)
	require.NoError(t, b.save(j))
	require.Equal(t, 37*time.Second, mr.TTL(summary))
	require.Equal(t, mr.TTL(key), mr.TTL(summary))
	mr.FastForward(30 * time.Second)
	j.Status = "settling"
	require.ErrorIs(t, b.save(j), ErrVideoBreakdownJobExpired)
	mr.FastForward(8 * time.Second)
	require.False(t, mr.Exists(summary))
}

type stagedBreakdownBilling struct {
	UsageBillingRepository
	apply func(*UsageBillingCommand)
}

func (b stagedBreakdownBilling) Apply(_ context.Context, cmd *UsageBillingCommand) (*UsageBillingApplyResult, error) {
	b.apply(cmd)
	return &UsageBillingApplyResult{Applied: true}, nil
}

func TestVideoBreakdownSavesBeforeCharge(t *testing.T) {
	for _, scenario := range []string{"success", "expired", "transient publish failure", "persistent publish failure"} {
		t.Run(scenario, func(t *testing.T) {
			r, mr := newBreakdownTestRedis(t)
			m, result := breakdownFixture()
			raw, err := json.Marshal(result)
			require.NoError(t, err)
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/v1/preprocess" {
					_ = json.NewEncoder(w).Encode(m)
					return
				}
				calls.Add(1)
				fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"text":%q}]}}]}`, string(raw))
			}))
			defer srv.Close()
			s := NewVideoBreakdownService(breakdownTestConfig(srv.URL), r, nil, nil, nil, nil, nil)
			attachTestBreakdownBilling(s, 10)
			j := VideoBreakdownJob{JobID: uuid.NewString(), UserID: 7, Status: "queued", RequestedModel: "cloud", CreatedAt: time.Now()}
			_, err = s.reserve(t.Context(), j, "once", "digest", true)
			require.NoError(t, err)
			key := breakdownPrefix(7) + "job:" + j.JobID
			bills, publications := 0, 0
			r.beforeSave = func(status string) error {
				if status == "settling" && scenario == "expired" {
					mr.Del(key)
				}
				if status == "completed" {
					publications++
					if scenario == "persistent publish failure" || (scenario == "transient publish failure" && publications == 1) {
						return errors.New("temporary Redis failure")
					}
				}
				return nil
			}
			s.billing = stagedBreakdownBilling{apply: func(cmd *UsageBillingCommand) {
				bills++
				require.Equal(t, "video_breakdown:"+j.JobID, cmd.RequestID)
				saved, err := mr.Get(key)
				require.NoError(t, err)
				var stored struct {
					Staged VideoBreakdownJob `json:"staged"`
				}
				require.NoError(t, json.Unmarshal([]byte(saved), &stored))
				require.NotNil(t, stored.Staged.Breakdown)
				require.NotEmpty(t, stored.Staged.VideoMD)
				require.NotEmpty(t, stored.Staged.ContactSheetB64)
				hidden, err := s.GetJob(t.Context(), 7, j.JobID)
				require.NoError(t, err)
				require.Equal(t, "settling", hidden.Status)
				require.Nil(t, hidden.Breakdown)
				require.Empty(t, hidden.VideoMD)
			}}
			s.admitted <- struct{}{}
			s.run(j, VideoBreakdownInput{File: []byte(breakdownMovie)}, false)
			require.Equal(t, int32(1), calls.Load())
			if scenario == "expired" {
				require.Zero(t, bills)
				require.Zero(t, publications)
				return
			}
			require.Equal(t, 1, bills)
			got, err := s.GetJob(t.Context(), 7, j.JobID)
			require.NoError(t, err)
			if scenario == "persistent publish failure" {
				require.Equal(t, "settling", got.Status)
				require.Nil(t, got.Breakdown)
				saved, err := mr.Get(key)
				require.NoError(t, err)
				require.Contains(t, saved, `"staged"`)
				return
			}
			require.Equal(t, "completed", got.Status)
			require.True(t, got.Charged)
			require.NotNil(t, got.Breakdown)
		})
	}
}
