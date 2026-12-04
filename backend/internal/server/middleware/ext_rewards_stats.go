package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func RequireExtRewardsAdminJWT(c *gin.Context) {
	RequireFullExtAdminJWT(c)
}

func RequireFullExtAdminJWT(c *gin.Context) {
	if !hasExtRewardsAdminJWT(c) {
		AbortWithError(c, 403, "FORBIDDEN", "A full administrator JWT is required")
		return
	}
	c.Next()
}

func hasExtRewardsAdminJWT(c *gin.Context) bool {
	return c.GetString("auth_method") == "jwt" && c.GetHeader("X-API-Key") == "" && c.GetHeader("Sec-WebSocket-Protocol") == "" &&
		hasFullRewardsAdmin(c)
}

func hasFullRewardsAdmin(c *gin.Context) bool {
	role, _ := GetUserRoleFromContext(c)
	return role == service.RoleAdmin && adminaccess.RestrictedFromContext(c.Request.Context()) == nil
}

type extRewardsActivity struct {
	Checkins *int64   `json:"today_checkin_count"`
	Draws    *int64   `json:"today_lottery_draws"`
	Farm     *int64   `json:"today_farm_exchanges"`
	Claims   *int64   `json:"today_minigame_claims"`
	Budget   *float64 `json:"daily_global_credit_budget"`
}

// MergeRewardsActivity updates only extension-owned data. Any failure leaves
// the Core stats response intact and explicitly marked degraded.
func (p *ExtBridgeProxy) MergeRewardsActivity(c *gin.Context, stats service.RewardData) {
	stats["ext_degraded"] = true
	if p == nil || !hasFullRewardsAdmin(c) {
		return
	}
	date, ok := stats["today_date"].(string)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	activity, err := p.loadRewardsActivity(ctx, c, date)
	if err != nil {
		return
	}
	stats["today_checkin_count"] = *activity.Checkins
	stats["today_lottery_draws"] = *activity.Draws
	stats["today_farm_exchanges"] = *activity.Farm
	stats["today_minigame_claims"] = *activity.Claims
	if activity.Budget != nil {
		stats["daily_global_credit_budget"] = *activity.Budget
	}
	stats["ext_degraded"] = false
}

func (p *ExtBridgeProxy) loadRewardsActivity(ctx context.Context, c *gin.Context, date string) (extRewardsActivity, error) {
	var activity extRewardsActivity
	parsed := &url.URL{Path: "/ext-internal/v1/rewards/admin-activity-stats", RawQuery: url.Values{"date": {date}}.Encode()}
	request, err := p.signedBridgeRequest(c, ctx, http.MethodGet, parsed, nil, true, false)
	if err != nil {
		return activity, err
	}
	response, err := p.client.Do(request)
	if err != nil {
		return activity, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return activity, errors.New("extension activity stats unavailable")
	}
	const max = 16 << 10
	body, err := io.ReadAll(io.LimitReader(response.Body, max))
	if err != nil || len(body) >= max || json.Unmarshal(body, &activity) != nil ||
		activity.Checkins == nil || *activity.Checkins < 0 || activity.Draws == nil || *activity.Draws < 0 ||
		activity.Farm == nil || *activity.Farm < 0 || activity.Claims == nil || *activity.Claims < 0 ||
		(activity.Budget != nil && *activity.Budget < 0) {
		return activity, errors.New("invalid extension activity stats response")
	}
	return activity, nil
}
