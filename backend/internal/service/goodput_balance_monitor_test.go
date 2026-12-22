//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type stubFeishuTextSender struct {
	mu       sync.Mutex
	messages []string
	ch       chan string
}

func (s *stubFeishuTextSender) SendText(_ context.Context, text string) error {
	s.mu.Lock()
	s.messages = append(s.messages, text)
	s.mu.Unlock()
	if s.ch != nil {
		select {
		case s.ch <- text:
		default:
		}
	}
	return nil
}

func (s *stubFeishuTextSender) Messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.messages...)
}

type goodPutBalanceTestAccountRepo struct {
	AccountRepository
	accounts []Account
}

func (r *goodPutBalanceTestAccountRepo) ListByPlatform(_ context.Context, platform string) ([]Account, error) {
	if platform != PlatformOpenAI {
		return nil, nil
	}
	return append([]Account(nil), r.accounts...), nil
}

func TestGoodPutBalanceMonitorDailyCheckAndThresholdAlert(t *testing.T) {
	gpAcc := newGoodPutWanImageAccount(256, 1)
	gpAcc.Name = "GoodPut AI"
	nonGP := Account{
		ID:          267,
		Name:        "Official OpenAI",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{"api_key": "sk-official", "base_url": "https://api.openai.com"},
	}

	var (
		mu          sync.Mutex
		balanceJSON = `{"object":"balance","currency":"CNY","balance":"47.75","is_available":true}`
		queryCount  int
	)
	upstream := &goodPutImageStubUpstream{
		handler: func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "https://api.goodputai.cn/v1/balance", req.URL.String())
			require.Equal(t, "Bearer gp-secret-key", req.Header.Get("Authorization"))
			mu.Lock()
			queryCount++
			body := balanceJSON
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		},
	}

	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	sender := &stubFeishuTextSender{}
	svc := &CNProviderBalanceCheckService{
		accountRepo:        &goodPutBalanceTestAccountRepo{accounts: []Account{gpAcc, nonGP}},
		balanceService:     &CNProviderBalanceService{httpUpstream: upstream},
		cfg:                &config.Config{},
		goodPutAlertSender: sender,
		goodPutNow:         func() time.Time { return now },
	}

	// Day 1: balance ¥47.75 >= ¥10.00 -> queries once, sends no alert.
	svc.checkGoodPutBalancesIfDue(context.Background())
	require.Equal(t, 1, queryCount)
	require.Empty(t, sender.Messages())

	// Same day 6 hours later: throttled (24h interval), does not re-query.
	now = now.Add(6 * time.Hour)
	svc.checkGoodPutBalancesIfDue(context.Background())
	require.Equal(t, 1, queryCount)
	require.Empty(t, sender.Messages())

	// Day 2: balance drops to ¥8.40 -> triggers one Feishu reminder without leaking api_key.
	now = now.Add(19 * time.Hour)
	mu.Lock()
	balanceJSON = `{"object":"balance","currency":"CNY","balance":"8.40","is_available":true}`
	mu.Unlock()
	svc.checkGoodPutBalancesIfDue(context.Background())
	require.Equal(t, 2, queryCount)
	msgs := sender.Messages()
	require.Len(t, msgs, 1)
	require.Contains(t, msgs[0], "#256")
	require.Contains(t, msgs[0], "¥8.40")
	require.NotContains(t, msgs[0], "gp-secret-key")

	// Day 3: recovers to ¥50.00 -> clears alert memory, no alert sent.
	now = now.Add(25 * time.Hour)
	mu.Lock()
	balanceJSON = `{"object":"balance","currency":"CNY","balance":"50.00","is_available":true}`
	mu.Unlock()
	svc.checkGoodPutBalancesIfDue(context.Background())
	require.Equal(t, 3, queryCount)
	require.Len(t, sender.Messages(), 1)

	// Day 4: is_available becomes false even with balance 15.00 -> alerts again.
	now = now.Add(25 * time.Hour)
	mu.Lock()
	balanceJSON = `{"object":"balance","currency":"CNY","balance":"15.00","is_available":false}`
	mu.Unlock()
	svc.checkGoodPutBalancesIfDue(context.Background())
	require.Equal(t, 4, queryCount)
	require.Len(t, sender.Messages(), 2)
	require.Contains(t, sender.Messages()[1], "不可用")
}

func TestGoodPutCeilingBlockedSendsDeduplicatedAlert(t *testing.T) {
	sender := &stubFeishuTextSender{ch: make(chan string, 4)}
	origSender := goodPutCeilingAlertSender
	origNow := goodPutCeilingAlertNow
	t.Cleanup(func() {
		goodPutCeilingAlertSender = origSender
		goodPutCeilingAlertNow = origNow
		goodPutCeilingAlertMu.Lock()
		goodPutCeilingAlertLast = map[string]time.Time{}
		goodPutCeilingAlertMu.Unlock()
	})
	goodPutCeilingAlertMu.Lock()
	goodPutCeilingAlertLast = map[string]time.Time{}
	goodPutCeilingAlertMu.Unlock()

	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	goodPutCeilingAlertNow = func() time.Time { return now }
	goodPutCeilingAlertSender = func() FeishuPaymentTextSender { return sender }

	notifyGoodPutCeilingBlocked(&config.Config{}, GoodPutH3Model, "单价从 ¥0.09 涨至 ¥0.50")
	select {
	case msg := <-sender.ch:
		require.Contains(t, msg, GoodPutH3Model)
		require.Contains(t, msg, "¥0.50")
	case <-time.After(2 * time.Second):
		t.Fatal("expected ceiling alert to be sent")
	}

	// Second trigger within 1h cooldown is deduplicated.
	now = now.Add(20 * time.Minute)
	notifyGoodPutCeilingBlocked(&config.Config{}, GoodPutH3Model, "再次拦截")
	time.Sleep(50 * time.Millisecond)
	require.Len(t, sender.Messages(), 1)

	// After 1h cooldown, sends again.
	now = now.Add(45 * time.Minute)
	notifyGoodPutCeilingBlocked(&config.Config{}, GoodPutH3Model, "仍超天花板")
	select {
	case <-sender.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("expected second ceiling alert after cooldown")
	}
	require.Len(t, sender.Messages(), 2)
}
