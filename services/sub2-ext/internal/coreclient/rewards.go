package coreclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/outbox"
)

const RewardsScope = "rewards:operate"

type BonusGrantRequest struct {
	UserID     int64            `json:"user_id"`
	CapPolicy  string           `json:"cap_policy"`
	MaxBalance float64          `json:"max_balance"`
	Items      []BonusGrantItem `json:"items"`
}
type BonusGrantItem struct {
	ItemKey     string    `json:"item_key"`
	SourceType  string    `json:"source_type"`
	SourceRef   string    `json:"source_ref"`
	Amount      float64   `json:"amount"`
	BucketKey   string    `json:"bucket_key"`
	ExpiresAt   time.Time `json:"expires_at"`
	Description string    `json:"description"`
}
type BonusGrantOutcome struct {
	ItemKey   string    `json:"item_key"`
	Requested float64   `json:"requested"`
	Granted   float64   `json:"granted"`
	Clipped   bool      `json:"clipped"`
	BucketKey string    `json:"bucket_key"`
	ExpiresAt time.Time `json:"expires_at"`
}
type BonusGrantResponse struct {
	Items                  []BonusGrantOutcome `json:"items"`
	ActiveTotal            float64             `json:"active_total"`
	ReservedTotal          float64             `json:"reserved_total"`
	CurrentBucketKey       string              `json:"current_bucket_key"`
	CurrentBucketExpiresAt time.Time           `json:"current_bucket_expires_at"`
}

type BonusBucket struct {
	ID        int64     `json:"id"`
	Key       string    `json:"bucket_key"`
	Granted   float64   `json:"granted_amount"`
	Consumed  float64   `json:"consumed_amount"`
	Remaining float64   `json:"remaining_amount"`
	Expires   time.Time `json:"expires_at"`
	Status    string    `json:"status"`
}
type BonusCredits struct {
	ActiveBuckets  []BonusBucket     `json:"active_buckets"`
	TotalRemaining float64           `json:"total_remaining"`
	ReservedTotal  float64           `json:"reserved_total"`
	LedgerItems    []json.RawMessage `json:"ledger_items"`
	LedgerTotal    int64             `json:"ledger_total"`
	Page           int               `json:"page"`
	PageSize       int               `json:"page_size"`
	RetentionDays  int               `json:"retention_days"`
}
type CaptchaProof struct{ Token, TencentTicket, TencentRandstr string }
type CaptchaStatus struct {
	Enabled            bool   `json:"enabled"`
	Configured         bool   `json:"configured"`
	ProviderConfigured bool   `json:"provider_configured"`
	ActiveProvider     string `json:"active_provider"`
	SiteKey            string `json:"site_key"`
	TurnstileEnabled   bool   `json:"turnstile_enabled"`
	TencentAppID       string `json:"tencent_app_id"`
	AliyunSceneID      string `json:"aliyun_scene_id"`
}
type RewardUser struct {
	ID       int64  `json:"id"`
	Email    string `json:"email"`
	Username string `json:"username"`
	Active   bool   `json:"active"`
}
type RewardsPolicySync struct {
	Revision            int64           `json:"revision"`
	UpdatedAt           time.Time       `json:"updated_at"`
	Timezone            string          `json:"timezone"`
	LedgerRetentionDays int             `json:"ledger_retention_days"`
	Cards               json.RawMessage `json:"cards"`
}

func (c *Client) GrantBonusCredits(ctx context.Context, key string, req BonusGrantRequest) (outbox.Result, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return outbox.Result{}, err
	}
	code, raw, err := c.Grant(ctx, "/internal/v1/wallet/bonus-credits/grant", key, body)
	if err != nil {
		return outbox.Result{}, err
	}
	return outbox.HTTPResult(code, raw), nil
}

func rewardJSON[T any](ctx context.Context, c *Client, method, path string, req any, timeout time.Duration) (out T, err error) {
	var body []byte
	if req != nil {
		body, err = json.Marshal(req)
		if err != nil {
			return out, err
		}
	}
	status, raw, err := c.request(ctx, method, path, "", body, timeout)
	if err != nil {
		return out, err
	}
	if status != http.StatusOK {
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &envelope)
		return out, &HTTPError{Status: status, Code: envelope.Error.Code, Message: envelope.Error.Message}
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("invalid Core response: %w", err)
	}
	return out, nil
}

func (c *Client) GetBonusCredits(ctx context.Context, userID int64, page, pageSize int, eventType string) (BonusCredits, error) {
	q := url.Values{"page": {strconv.Itoa(page)}, "page_size": {strconv.Itoa(pageSize)}}
	if eventType != "" {
		q.Set("event_type", eventType)
	}
	out, err := rewardJSON[BonusCredits](ctx, c, http.MethodGet, "/internal/v1/wallet/bonus-credits/user/"+strconv.FormatInt(userID, 10)+"?"+q.Encode(), nil, IntrospectTimeout)
	if err == nil && (out.ActiveBuckets == nil || out.LedgerItems == nil || out.Page != page || out.PageSize != pageSize || out.LedgerTotal < 0) {
		err = errors.New("invalid Core bonus credits response")
	}
	return out, err
}
func (c *Client) VerifyCaptcha(ctx context.Context, proof CaptchaProof, clientIP string) error {
	out, err := rewardJSON[struct {
		Verified bool `json:"verified"`
	}](ctx, c, http.MethodPost, "/internal/v1/auth/verify-captcha", map[string]string{"token": proof.Token, "tencent_ticket": proof.TencentTicket, "tencent_randstr": proof.TencentRandstr, "client_ip": clientIP}, IntrospectTimeout)
	if err == nil && !out.Verified {
		return errors.New("Core did not verify CAPTCHA")
	}
	return err
}
func (c *Client) GetCaptchaStatus(ctx context.Context) (CaptchaStatus, error) {
	return rewardJSON[CaptchaStatus](ctx, c, http.MethodGet, "/internal/v1/auth/captcha-status", nil, IntrospectTimeout)
}
func (c *Client) LookupUsers(ctx context.Context, ids []int64) ([]RewardUser, error) {
	if len(ids) == 0 || len(ids) > 200 {
		return nil, errors.New("expected 1 to 200 user IDs")
	}
	out, err := rewardJSON[struct {
		Users []RewardUser `json:"users"`
	}](ctx, c, http.MethodPost, "/internal/v1/users/lookup", map[string][]int64{"user_ids": ids}, IntrospectTimeout)
	if err != nil {
		return nil, err
	}
	if out.Users == nil {
		return nil, errors.New("missing users in Core lookup response")
	}
	requested := make(map[int64]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	for _, u := range out.Users {
		if !requested[u.ID] {
			return nil, errors.New("invalid user in Core lookup response")
		}
		delete(requested, u.ID)
	}
	return out.Users, nil
}
func (c *Client) SyncRewardsPolicy(ctx context.Context, policy RewardsPolicySync) error {
	out, err := rewardJSON[struct {
		Revision int64 `json:"revision"`
	}](ctx, c, http.MethodPut, "/internal/v1/rewards/policy-sync", policy, SyncTimeout)
	if err == nil && out.Revision != policy.Revision {
		return errors.New("unexpected Core rewards policy revision")
	}
	return err
}
