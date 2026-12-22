package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	goodPutBalancePath                 = "/v1/balance"
	goodPutBalanceCheckInterval        = 24 * time.Hour
	goodPutBalanceAlertThresholdCents  = 1000 // ¥10.00 CNY
	goodPutBalanceRequestTimeout       = 10 * time.Second
	goodPutCeilingAlertCooldown        = time.Hour
	goodPutCeilingAlertDeliveryTimeout = 5 * time.Second
)

type goodPutBalanceSnapshot struct {
	BalanceRat  *big.Rat
	BalanceRaw  string
	Currency    string
	IsAvailable bool
}

func queryGoodPutAccountBalance(ctx context.Context, upstream HTTPUpstream, account *Account) (*goodPutBalanceSnapshot, error) {
	if upstream == nil || account == nil {
		return nil, errors.New("goodput balance query missing upstream or account")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(account.GetCredential("base_url")), "/")
	if !isGoodPutOriginURL(baseURL) {
		return nil, errors.New("not a goodput account")
	}
	apiKey := strings.TrimSpace(account.GetCredential("api_key"))
	if apiKey == "" {
		return nil, errors.New("goodput account missing api_key")
	}
	proxy, err := ResolveAccountProxyURL(account)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(ctx)), goodPutBalanceRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+goodPutBalancePath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := upstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("goodput balance endpoint unreachable")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("goodput balance endpoint returned status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, errors.New("goodput balance response unreadable")
	}
	return parseGoodPutBalanceResponse(body)
}

func parseGoodPutBalanceResponse(body []byte) (*goodPutBalanceSnapshot, error) {
	var parsed struct {
		Object      string `json:"object"`
		Currency    string `json:"currency"`
		Balance     string `json:"balance"`
		IsAvailable *bool  `json:"is_available"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, errors.New("goodput balance JSON malformed")
	}
	raw := strings.TrimSpace(parsed.Balance)
	if raw == "" {
		return nil, errors.New("goodput balance missing value")
	}
	rat, ok := new(big.Rat).SetString(raw)
	if !ok {
		return nil, errors.New("goodput balance not a decimal number")
	}
	currency := strings.ToUpper(strings.TrimSpace(parsed.Currency))
	if currency == "" {
		currency = PricingCurrencyCNY
	}
	available := true
	if parsed.IsAvailable != nil {
		available = *parsed.IsAvailable
	}
	return &goodPutBalanceSnapshot{
		BalanceRat:  rat,
		BalanceRaw:  rat.FloatString(2),
		Currency:    currency,
		IsAvailable: available,
	}, nil
}

func (s *CNProviderBalanceCheckService) goodPutNowTime() time.Time {
	if s != nil && s.goodPutNow != nil {
		return s.goodPutNow()
	}
	return time.Now()
}

func (s *CNProviderBalanceCheckService) goodPutInterval() time.Duration {
	if s != nil && s.goodPutCheckEvery > 0 {
		return s.goodPutCheckEvery
	}
	return goodPutBalanceCheckInterval
}

func (s *CNProviderBalanceCheckService) goodPutSender() FeishuPaymentTextSender {
	if s == nil {
		return nil
	}
	if s.goodPutAlertSender != nil {
		return s.goodPutAlertSender
	}
	if s.cfg != nil && s.cfg.FeishuPaymentAlerts.Enabled {
		return NewFeishuPaymentTextSender()
	}
	return nil
}

// checkGoodPutBalancesIfDue runs at most once every 24 hours under the existing
// CNProviderBalanceCheckService leader lock and sends a Feishu warning whenever
// an active GoodPut account drops below ¥10.00 CNY or becomes unavailable.
func (s *CNProviderBalanceCheckService) checkGoodPutBalancesIfDue(ctx context.Context) {
	if s == nil || s.accountRepo == nil || s.balanceService == nil || s.balanceService.httpUpstream == nil {
		return
	}
	sender := s.goodPutSender()
	if sender == nil {
		return
	}
	now := s.goodPutNowTime()
	interval := s.goodPutInterval()

	s.goodPutMu.Lock()
	if !s.goodPutLastCheckAt.IsZero() && now.Sub(s.goodPutLastCheckAt) < interval {
		s.goodPutMu.Unlock()
		return
	}
	s.goodPutLastCheckAt = now
	if s.goodPutAlertedAt == nil {
		s.goodPutAlertedAt = make(map[int64]time.Time)
	}
	s.goodPutMu.Unlock()

	accounts, err := s.accountRepo.ListByPlatform(ctx, PlatformOpenAI)
	if err != nil {
		log.Printf("[GoodPutBalance] list openai accounts failed: %v", err)
		return
	}
	threshold := big.NewRat(goodPutBalanceAlertThresholdCents, 100)
	for i := range accounts {
		acc := &accounts[i]
		if !acc.IsActive() || !isGoodPutOriginURL(acc.GetCredential("base_url")) || strings.TrimSpace(acc.GetCredential("api_key")) == "" {
			continue
		}
		snap, qErr := queryGoodPutAccountBalance(ctx, s.balanceService.httpUpstream, acc)
		if qErr != nil {
			log.Printf("[GoodPutBalance] query account %d failed: %v", acc.ID, qErr)
			continue
		}
		low := !snap.IsAvailable || snap.BalanceRat.Cmp(threshold) < 0
		if !low {
			s.goodPutMu.Lock()
			delete(s.goodPutAlertedAt, acc.ID)
			s.goodPutMu.Unlock()
			continue
		}

		s.goodPutMu.Lock()
		lastAlert := s.goodPutAlertedAt[acc.ID]
		alreadyAlerted := !lastAlert.IsZero() && now.Sub(lastAlert) < interval
		if !alreadyAlerted {
			s.goodPutAlertedAt[acc.ID] = now
		}
		s.goodPutMu.Unlock()
		if alreadyAlerted {
			continue
		}

		availText := "可用"
		if !snap.IsAvailable {
			availText = "不可用（已欠费或受限）"
		}
		accountName := strings.TrimSpace(acc.Name)
		if accountName == "" {
			accountName = fmt.Sprintf("Account #%d", acc.ID)
		}
		msg := fmt.Sprintf(
			"💰 [Sub2API 余额提醒] GoodPut 账号余额低于 ¥10.00\n账号：#%d（%s）\n当前余额：¥%s %s（状态：%s）\n提醒阈值：¥10.00 CNY\n影响范围：MiniMax H3 视频、Wan 2.7 文生图、Wan 2.7/3.0 视频\n请及时充值，避免业务中断。",
			acc.ID, accountName, snap.BalanceRaw, snap.Currency, availText,
		)
		sendCtx, cancel := context.WithTimeout(ctx, goodPutCeilingAlertDeliveryTimeout)
		sendErr := sender.SendText(sendCtx, msg)
		cancel()
		if sendErr != nil {
			log.Printf("[GoodPutBalance] send feishu alert for account %d failed: %v", acc.ID, sendErr)
			s.goodPutMu.Lock()
			delete(s.goodPutAlertedAt, acc.ID)
			s.goodPutMu.Unlock()
		}
	}
}

var (
	goodPutCeilingAlertMu     sync.Mutex
	goodPutCeilingAlertLast   = map[string]time.Time{}
	goodPutCeilingAlertSender func() FeishuPaymentTextSender
	goodPutCeilingAlertNow    = time.Now
)

// notifyGoodPutCeilingBlocked sends a deduplicated asynchronous Feishu warning
// whenever GoodPut's real-time catalog price breaches Sub2API's safety ceiling
// and causes a protective order block, preventing silent margin inversion.
func notifyGoodPutCeilingBlocked(cfg *config.Config, model, detail string) {
	model = strings.TrimSpace(model)
	if model == "" {
		return
	}
	var sender FeishuPaymentTextSender
	if goodPutCeilingAlertSender != nil {
		sender = goodPutCeilingAlertSender()
	} else if cfg != nil && cfg.FeishuPaymentAlerts.Enabled {
		sender = NewFeishuPaymentTextSender()
	}
	if sender == nil {
		return
	}
	now := goodPutCeilingAlertNow()
	goodPutCeilingAlertMu.Lock()
	if last := goodPutCeilingAlertLast[model]; !last.IsZero() && now.Sub(last) < goodPutCeilingAlertCooldown {
		goodPutCeilingAlertMu.Unlock()
		return
	}
	goodPutCeilingAlertLast[model] = now
	goodPutCeilingAlertMu.Unlock()

	msg := fmt.Sprintf(
		"🚨 [Sub2API 成本防护告警] GoodPut 上游涨价或折扣取消，已自动拦单防倒挂\n模型：%s\n触发原因：%s\n建议动作：立即核查 GoodPut 官网价格与折扣状态，必要时调整我方售价或切换备用渠道。",
		model, strings.TrimSpace(detail),
	)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), goodPutCeilingAlertDeliveryTimeout)
		defer cancel()
		if err := sender.SendText(ctx, msg); err != nil {
			log.Printf("[GoodPutPriceAlert] send feishu alert for %s failed: %v", model, err)
		}
	}()
}
