package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/stretchr/testify/require"
)

type cleanupLedger struct {
	muCleanup  sync.Mutex
	tasks      map[string]ShanghaiSlotCleanup
	next       *ShanghaiSlotCleanup
	claims     int
	stale      bool
	failure    string
	delay      time.Duration
	failIntent bool
}

func (m *cleanupLedger) PutShanghaiSlotCleanup(_ context.Context, t *ShanghaiSlotCleanup) error {
	m.muCleanup.Lock()
	defer m.muCleanup.Unlock()
	if m.failIntent {
		return errors.New("write failed")
	}
	if m.tasks == nil {
		m.tasks = map[string]ShanghaiSlotCleanup{}
	}
	t.UpdatedAt = time.Now()
	m.tasks[t.SlotID] = *t
	return nil
}
func (m *cleanupLedger) ClaimShanghaiSlotCleanup(context.Context) (*ShanghaiSlotCleanup, error) {
	m.claims++
	t := m.next
	m.next = nil
	return t, nil
}
func (m *cleanupLedger) ShanghaiSlotCleanupCurrent(context.Context, ShanghaiSlotCleanup) (bool, error) {
	return !m.stale, nil
}
func (m *cleanupLedger) FinishShanghaiSlotCleanup(_ context.Context, t ShanghaiSlotCleanup, failure string, delay time.Duration) error {
	m.muCleanup.Lock()
	defer m.muCleanup.Unlock()
	m.failure, m.delay = failure, delay
	if failure == "" {
		delete(m.tasks, t.SlotID)
	} else {
		m.tasks[t.SlotID] = t
	}
	return nil
}

type cleanupRoundTrip func(*http.Request) (*http.Response, error)

func (f cleanupRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func cleanupReply(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestBatchImageShanghaiCleanupRetryAndCAS(t *testing.T) {
	for _, code := range []int{204, 200, 404, 405, 412, 423, 503, 409, 0} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			task := ShanghaiSlotCleanup{SlotID: "s", BatchID: "batch", State: shanghaiCancelPending, Reason: shanghaidelivery.CancelStageFailed, ExpectedSHA256: strings.Repeat("1", 64), ExpectedBytes: 10, Attempts: 3}
			store := &cleanupLedger{}
			require.NoError(t, store.PutShanghaiSlotCleanup(t.Context(), &task))
			calls := 0
			fresh := strings.Repeat("b", 64)
			slot := &batchImageShanghaiSlot{endpoint: "http://100.64.0.1:18486/v1/slots/s", client: &http.Client{Transport: cleanupRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if code == 0 {
					return nil, context.DeadlineExceeded
				}
				if calls == 1 {
					require.Equal(t, http.MethodPost, r.Method)
					return cleanupReply(code, `{"code":"digest_mismatch"}`)
				}
				if calls == 2 {
					require.Equal(t, http.MethodGet, r.Method)
					return cleanupReply(200, fmt.Sprintf(`{"image":{"sha256":"%s","width":32,"height":32,"bytes":123,"mime_type":"image/png"}}`, fresh))
				}
				var req shanghaidelivery.CancelSlot
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				require.Equal(t, fresh, req.ExpectedSHA256)
				require.EqualValues(t, 123, req.ExpectedBytes)
				return cleanupReply(204, "")
			})}}
			slot.finishCleanup(t.Context(), store, nil, task)
			if code == 204 || code == 412 {
				require.Empty(t, store.tasks)
				if code == 412 {
					require.Equal(t, 3, calls)
				}
			} else {
				require.Equal(t, 1, calls)
				require.NotEmpty(t, store.failure)
				require.Equal(t, 80*time.Second, store.delay)
				require.Equal(t, shanghaiCancelPending, store.tasks["s"].State)
			}
		})
	}
}

type cleanupTestQueue struct {
	BatchImageQueue
	busy             bool
	locked, released int
}

func (q *cleanupTestQueue) TryAcquireJobLock(context.Context, string, time.Duration) (BatchImageJobLock, bool, error) {
	q.locked++
	return q, !q.busy, nil
}
func (q *cleanupTestQueue) Release(context.Context) error { q.released++; return nil }

func TestBatchImageShanghaiCleanupGatewayFence(t *testing.T) {
	previous := batchImageShanghaiHTTP
	defer func() { batchImageShanghaiHTTP = previous }()
	for _, mode := range []string{"worker", "busy", "superseded", "gateway", "ack"} {
		t.Run(mode, func(t *testing.T) {
			cfg := &config.Config{ProcessMode: "gateway"}
			cfg.BatchImage.ShanghaiDeliveryURL = "http://100.64.0.3:18486"
			if mode == "worker" {
				cfg.ProcessMode = "worker"
			}
			task := &ShanghaiSlotCleanup{BatchID: "batch", ObjectKey: "prefix/key", SlotID: shanghaidelivery.SlotID("prefix/key"), State: shanghaiStaged}
			if mode == "ack" {
				task.State = shanghaiAckPending
			}
			q := &cleanupTestQueue{busy: mode == "busy"}
			store := &cleanupLedger{next: task, stale: mode == "superseded"}
			require.NoError(t, store.PutShanghaiSlotCleanup(t.Context(), task))
			calls := 0
			batchImageShanghaiHTTP = &http.Client{Transport: cleanupRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if mode == "ack" {
					require.Equal(t, http.MethodDelete, r.Method)
				} else {
					var req shanghaidelivery.CancelSlot
					require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
					require.Equal(t, shanghaidelivery.CancelStale, req.Reason)
				}
				return cleanupReply(204, "")
			})}
			runtime := &BatchImageWorkerRuntime{cfg: cfg, worker: &BatchImageWorker{queue: q}, shanghaiCleanup: store}
			runtime.reconcileShanghaiSlotCleanup(t.Context())
			if mode == "gateway" || mode == "ack" {
				require.Equal(t, 1, calls)
				require.Empty(t, store.tasks)
			} else {
				require.Zero(t, calls)
				require.Len(t, store.tasks, 1)
			}
			if mode == "worker" {
				require.Zero(t, store.claims)
			}
			if mode == "superseded" {
				require.Equal(t, 1, q.released)
			}
		})
	}
}
