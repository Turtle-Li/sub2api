package service

import (
	"regexp"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type RewardCaptchaStatus struct {
	Configured     bool   `json:"configured"`
	ActiveProvider string `json:"active_provider"`
}

const rewardMaxValue = 1_000_000

var rewardIdentifier = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
var errRewardCaptcha = infraerrors.New(503, "CAPTCHA_NOT_CONFIGURED", "No usable CAPTCHA provider is configured")

func rewardInvalid(message string) error {
	return infraerrors.New(400, "INVALID_REWARD_REQUEST", message)
}

func rewardConflict(reason, message string) error { return infraerrors.New(409, reason, message) }

func rewardInt(v, lo, hi int) bool        { return v >= lo && v <= hi }
func rewardNumber(v, lo, hi float64) bool { return v >= lo && v <= hi }
func rewardMoney(v float64) bool {
	return rewardNumber(v, 0, rewardMaxValue) && rewardDecimal(v).InexactFloat64() == v
}
func rewardKey(v string) bool { return len(v) <= 32 && rewardIdentifier.MatchString(v) }

func (s *RewardsService) rewardCaptchaProviderStatus(cfg CaptchaProviderConfig) RewardCaptchaStatus {
	if captchaProvidersConflict(cfg.TurnstileEnabled, cfg.Tencent.Enabled, cfg.Aliyun.Enabled) {
		return RewardCaptchaStatus{}
	}
	switch {
	case cfg.TurnstileEnabled:
		return RewardCaptchaStatus{Configured: cfg.TurnstileSecretKey != "" && s.auth.turnstileService != nil, ActiveProvider: "turnstile"}
	case cfg.Tencent.Enabled:
		return RewardCaptchaStatus{Configured: cfg.Tencent.AppID != "" && cfg.Tencent.AppSecretKey != "" && cfg.Tencent.CloudSecretID != "" && cfg.Tencent.CloudSecretKey != "" && s.auth.tencentCaptchaService != nil, ActiveProvider: "tencent"}
	case cfg.Aliyun.Enabled:
		return RewardCaptchaStatus{Configured: cfg.Aliyun.AccessKeyID != "" && cfg.Aliyun.AccessKeySecret != "" && cfg.Aliyun.SceneID != "" && s.auth.aliyunCaptchaService != nil, ActiveProvider: "aliyun"}
	}
	return RewardCaptchaStatus{}
}
