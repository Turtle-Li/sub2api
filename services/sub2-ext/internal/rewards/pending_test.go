package rewards

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/outbox"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestPendingHeaderAndBridgeBudget(t *testing.T) {
	for _, err := range []error{errRewardPending, ErrServiceUnavailable} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		require.True(t, rewardErrorFrom(c, err))
		require.Equal(t, 503, w.Code)
		if err == errRewardPending {
			require.Equal(t, "1", w.Header().Get("X-Sub2-Ext-NonInfra-503"))
			require.Equal(t, "2", w.Header().Get("Retry-After"))
			require.Contains(t, w.Body.String(), "REWARD_PENDING")
		} else {
			require.Empty(t, w.Header().Get("X-Sub2-Ext-NonInfra-503"))
		}
	}
	require.LessOrEqual(t, 2*captchaCallTimeout+bonusGrantTimeout, 10*time.Second)
}

type deadlineCore struct {
	rewardsCore
	deadlines []time.Time
}

func (c *deadlineCore) record(ctx context.Context) {
	deadline, _ := ctx.Deadline()
	c.deadlines = append(c.deadlines, deadline)
}
func (c *deadlineCore) GetCaptchaStatus(ctx context.Context) (coreclient.CaptchaStatus, error) {
	c.record(ctx)
	return coreclient.CaptchaStatus{Configured: true}, nil
}
func (c *deadlineCore) VerifyCaptcha(ctx context.Context, _ coreclient.CaptchaProof, _ string) error {
	c.record(ctx)
	return nil
}
func (c *deadlineCore) GrantBonusCredits(ctx context.Context, _ string, _ coreclient.BonusGrantRequest) (outbox.Result, error) {
	c.record(ctx)
	return outbox.Result{HTTPStatus: 503}, nil
}
func TestCheckinDeadlinePropagation(t *testing.T) {
	for _, outer := range []time.Duration{12 * time.Second, 500 * time.Millisecond} {
		core := &deadlineCore{}
		s := RewardsService{core: core}
		cfg := RewardSystemConfig{}
		cfg.AntiAbuse.RequireCaptcha = true
		payload, err := json.Marshal(rewardGrant{ActivityID: 1, Action: checkingIn, ReservedBudget: decimal.NewFromInt(1),
			Request: coreclient.BonusGrantRequest{UserID: 1, Items: []coreclient.BonusGrantItem{{}}}})
		require.NoError(t, err)
		start := time.Now()
		ctx, cancel := context.WithDeadline(t.Context(), start.Add(outer))
		require.NoError(t, s.verifyCaptcha(ctx, cfg, RewardClient{}, RewardProof{}, true))
		s.grantHandler().Send(ctx, outbox.Job{Payload: payload, UserID: 1})
		cancel()
		require.Len(t, core.deadlines, 3)
		for i, budget := range []time.Duration{2 * time.Second, 2 * time.Second, 6 * time.Second} {
			require.WithinDuration(t, start.Add(min(outer, budget)), core.deadlines[i], 200*time.Millisecond)
		}
	}
}
