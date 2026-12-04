package service

import (
	"context"
	"errors"
	"net/netip"

	"github.com/lib/pq"
)

type ExtRewardUser struct {
	ID       int64  `json:"id"`
	Email    string `json:"email"`
	Username string `json:"username"`
	Active   bool   `json:"active"`
}

func (s *RewardsService) LookupExtUsers(ctx context.Context, ids []int64) ([]ExtRewardUser, error) {
	if len(ids) == 0 || len(ids) > 200 {
		return nil, rewardInvalid("Expected 1 to 200 unique positive user IDs")
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return nil, rewardInvalid("Expected unique positive user IDs")
		}
		seen[id] = true
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,email,username,status FROM users WHERE deleted_at IS NULL AND id=ANY($1) ORDER BY array_position($1::bigint[],id)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	users := make([]ExtRewardUser, 0, len(ids))
	for rows.Next() {
		var user ExtRewardUser
		var status string
		if err := rows.Scan(&user.ID, &user.Email, &user.Username, &status); err != nil {
			return nil, err
		}
		user.Active = (&User{Status: status}).IsActive()
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *RewardsService) VerifyExtCaptcha(ctx context.Context, proof CaptchaProof, ip string) error {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Zone() != "" || (proof.TurnstileToken == "" && (proof.TencentTicket == "" || proof.TencentRandstr == "")) {
		return rewardInvalid("Expected captcha proof and a valid client_ip")
	}
	if s.auth == nil {
		return ErrServiceUnavailable
	}
	err = s.auth.VerifyCaptcha(context.WithValue(ctx, requiredActionCaptchaKey{}, true), proof, ip)
	if errors.Is(err, ErrTurnstileNotConfigured) || errors.Is(err, ErrAliyunCaptchaNotConfigured) || errors.Is(err, ErrTencentCaptchaNotConfigured) || errors.Is(err, ErrCaptchaProviderConflict) {
		return errRewardCaptcha
	}
	return err
}

func (s *RewardsService) ExtCaptchaStatus(ctx context.Context) (RewardData, error) {
	if s.settings == nil || s.auth == nil {
		return nil, ErrServiceUnavailable
	}
	cfg, err := s.settings.GetCaptchaProviderConfig(ctx)
	if err != nil {
		return nil, err
	}
	status := s.rewardCaptchaProviderStatus(cfg)
	return RewardData{"enabled": status.ActiveProvider != "", "configured": status.Configured, "provider_configured": status.Configured,
		"active_provider": status.ActiveProvider, "site_key": cfg.TurnstileSiteKey, "turnstile_enabled": cfg.TurnstileEnabled,
		"tencent_app_id": cfg.Tencent.AppID, "aliyun_scene_id": cfg.Aliyun.SceneID}, nil
}
