package rewards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/google/uuid"
)

var errRewardChallenge = newError(400, "INVALID_CHALLENGE", "Challenge is missing, expired or already used")

func (s *RewardsService) Challenge(ctx context.Context, uid int64, client RewardClient, action string) (RewardData, error) {
	switch action {
	case "checkin", "lottery", "farm_exchange", "minigame_claim":
	default:
		return nil, rewardInvalid("Invalid challenge action")
	}
	view, err := loadRewardConfig(ctx, s.db, false)
	if err != nil {
		return nil, err
	}
	if !rewardActionEnabled(view.Config, action) {
		return nil, rewardDisabled()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprintf("sub2-ext:reward-challenge:%d:%s", uid, action)); err != nil {
		return nil, err
	}
	token := rewardChallenge{ID: uuid.NewString(), UserID: uid, Action: action, IP: client.address(), UAHash: client.UASHA256, Created: s.now()}
	raw, err := json.Marshal(token)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM ext_reward_challenges WHERE user_id=$1 AND action=$2`, uid, action); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO ext_reward_challenges(user_id,action,challenge_id,payload,expires_at) VALUES ($1,$2,$3,$4,clock_timestamp()+interval '60 seconds')`, uid, action, token.ID, raw); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return RewardData{"challenge_id": token.ID, "expires_in_seconds": 60, "min_delay_ms": view.Config.AntiAbuse.MinChallengeDelayMS}, nil
}

func (t *rewardTx) consumeProof(ctx context.Context, client RewardClient, action string, proof RewardProof, required bool) error {
	id := proof.ChallengeID
	if !required && id == "" {
		return nil
	}
	if _, err := uuid.Parse(id); err != nil {
		return t.logChallengeReject(action, "invalid_uuid")
	}
	var raw []byte
	err := t.QueryRowContext(ctx, `DELETE FROM ext_reward_challenges WHERE user_id=$1 AND action=$2 AND challenge_id=$3 AND expires_at>clock_timestamp() RETURNING payload`, t.uid, action, id).Scan(&raw)
	return t.validateChallenge(client, action, id, raw, err)
}

func (t *rewardTx) logChallengeReject(action, reason string, attrs ...any) error {
	if t != nil && t.service != nil && t.service.log != nil {
		t.service.log.Warn("reward challenge rejected", append([]any{"action", action, "reason", reason}, attrs...)...)
	}
	return errRewardChallenge
}

func (t *rewardTx) validateChallenge(client RewardClient, action, id string, raw []byte, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return t.logChallengeReject(action, "missing_or_expired")
	}
	if err != nil {
		return err
	}
	var ch rewardChallenge
	if err := json.Unmarshal(raw, &ch); err != nil {
		return t.logChallengeReject(action, "corrupt_payload")
	}
	if ch.ID != id || ch.UserID != t.uid || ch.Action != action {
		return t.logChallengeReject(action, "identity_mismatch")
	}
	if ip := client.address(); ch.IP == "" || ch.IP != ip {
		return t.logChallengeReject(action, "ip_mismatch", "challenge_ip", ch.IP, "request_ip", ip)
	}
	if ch.UAHash != client.UASHA256 {
		return t.logChallengeReject(action, "ua_mismatch")
	}
	age := t.date.now.Sub(ch.Created)
	if age >= rewardChallengeLife || age < 0 {
		return t.logChallengeReject(action, "age_out_of_range", "age_ms", age.Milliseconds())
	}
	if age < time.Duration(t.config.AntiAbuse.MinChallengeDelayMS)*time.Millisecond {
		return newError(400, "CHALLENGE_TOO_EARLY", "Wait before using this challenge")
	}
	return nil
}

// CAPTCHA is a network call and must never run while the gameplay wallet is locked.
// Two captcha calls plus the grant reserve two seconds of the bridge's
// twelve-second budget for database work and the response.
const captchaCallTimeout = 2 * time.Second

func (s *RewardsService) verifyCaptcha(ctx context.Context, cfg RewardSystemConfig, client RewardClient, proof RewardProof, required bool) error {
	if !required || !cfg.AntiAbuse.RequireCaptcha {
		return nil
	}
	configCtx, cancel := context.WithTimeout(ctx, captchaCallTimeout)
	status, err := s.captchaStatus(configCtx)
	cancel()
	if err != nil {
		return ErrServiceUnavailable
	}
	if !status.Configured {
		return errRewardCaptcha
	}
	token := proof.TurnstileToken
	if status.ActiveProvider == "aliyun" {
		token = proof.AliyunParam
	}
	verifyCtx, cancel := context.WithTimeout(ctx, captchaCallTimeout)
	defer cancel()
	if err = s.core.VerifyCaptcha(verifyCtx, coreclient.CaptchaProof{Token: token, TencentTicket: proof.TencentTicket, TencentRandstr: proof.TencentRandstr}, client.address()); err != nil {
		return fromCoreError(err)
	}
	return nil
}
