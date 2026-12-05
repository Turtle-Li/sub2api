package handler

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

var (
	playgroundClientRequestIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	playgroundResponseIDPattern      = regexp.MustCompile(`^resp_[A-Za-z0-9_-]{4,58}$`)
)

type playgroundUsageDTO struct {
	RequestID                 string    `json:"request_id"`
	Model                     string    `json:"model"`
	RequestedModel            string    `json:"requested_model"`
	ResponseModel             string    `json:"response_model,omitempty"`
	GroupID                   *int64    `json:"group_id"`
	APIKeyID                  int64     `json:"api_key_id"`
	InputTokens               int       `json:"input_tokens"`
	OutputTokens              int       `json:"output_tokens"`
	CacheCreationTokens       int       `json:"cache_creation_tokens"`
	CacheReadTokens           int       `json:"cache_read_tokens"`
	CacheCreation5mTokens     int       `json:"cache_creation_5m_tokens"`
	CacheCreation1hTokens     int       `json:"cache_creation_1h_tokens"`
	InputCost                 float64   `json:"input_cost"`
	OutputCost                float64   `json:"output_cost"`
	CacheCreationCost         float64   `json:"cache_creation_cost"`
	CacheReadCost             float64   `json:"cache_read_cost"`
	TotalCost                 float64   `json:"total_cost"`
	ActualCost                float64   `json:"actual_cost"`
	RateMultiplier            float64   `json:"rate_multiplier"`
	Currency                  string    `json:"currency"`
	BillingType               int8      `json:"billing_type"`
	BillingMode               *string   `json:"billing_mode"`
	CacheTTLOverridden        bool      `json:"cache_ttl_overridden"`
	LongContextBillingApplied bool      `json:"long_context_billing_applied"`
	FirstTokenMs              *int      `json:"first_token_ms"`
	DurationMs                *int      `json:"duration_ms"`
	CacheSavingsActual        float64   `json:"cache_savings_actual"`
	CacheHitRatio             float64   `json:"cache_hit_ratio"`
	CreatedAt                 time.Time `json:"created_at"`
}

type playgroundUsageReader interface {
	GetUserUsageByRequestIDs(context.Context, int64, []string) (*service.UsageLog, error)
}

func (h *UsageHandler) PlaygroundUsage(_ *config.Config) gin.HandlerFunc {
	return playgroundUsage(h.usageService, func(ctx context.Context, channelID int64) bool {
		return h.channelService != nil && h.channelService.ResponseModelExposedChannels(ctx, []int64{channelID})[channelID]
	})
}

func playgroundUsage(usage playgroundUsageReader, exposeResponseModel func(context.Context, int64) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "Login required")
			return
		}
		clientID := c.Param("client_request_id")
		if !playgroundClientRequestIDPattern.MatchString(clientID) {
			response.BadRequest(c, "Invalid client_request_id")
			return
		}
		ids := []string{"client:" + strings.ToLower(clientID)}
		if responseIDs, present := c.GetQueryArray("response_id"); present {
			if len(responseIDs) != 1 || !playgroundResponseIDPattern.MatchString(responseIDs[0]) {
				response.BadRequest(c, "Invalid response_id")
				return
			}
			ids = append(ids, responseIDs[0])
		}
		ctx := c.Request.Context()
		log, err := usage.GetUserUsageByRequestIDs(ctx, subject.UserID, ids)
		if errors.Is(err, service.ErrUsageLogNotFound) || (err == nil && (log == nil || log.UserID != subject.UserID)) {
			response.ErrorWithDetails(c, http.StatusNotFound, "Usage is not available yet", "USAGE_PENDING", nil)
			return
		}
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		expose := log.ChannelID != nil && exposeResponseModel != nil && exposeResponseModel(ctx, *log.ChannelID)
		response.Success(c, toPlaygroundUsage(log, expose))
	}
}

func toPlaygroundUsage(log *service.UsageLog, expose bool) playgroundUsageDTO {
	requested := strings.TrimSpace(log.RequestedModel)
	if requested == "" {
		requested = log.Model
	}
	currency := log.Currency
	if currency == "" {
		currency = "USD"
	}
	out := playgroundUsageDTO{
		RequestID: log.RequestID, Model: requested, RequestedModel: requested, GroupID: log.GroupID, APIKeyID: log.APIKeyID,
		InputTokens: log.InputTokens, OutputTokens: log.OutputTokens, CacheCreationTokens: log.CacheCreationTokens, CacheReadTokens: log.CacheReadTokens,
		CacheCreation5mTokens: log.CacheCreation5mTokens, CacheCreation1hTokens: log.CacheCreation1hTokens,
		InputCost: log.InputCost, OutputCost: log.OutputCost, CacheCreationCost: log.CacheCreationCost, CacheReadCost: log.CacheReadCost,
		TotalCost: log.TotalCost, ActualCost: log.ActualCost, RateMultiplier: log.RateMultiplier, Currency: currency, BillingType: log.BillingType,
		BillingMode: log.BillingMode, CacheTTLOverridden: log.CacheTTLOverridden, LongContextBillingApplied: log.LongContextBillingApplied,
		FirstTokenMs: log.FirstTokenMs, DurationMs: log.DurationMs, CreatedAt: log.CreatedAt,
	}
	if expose {
		for _, model := range []*string{log.UpstreamResponseModel, log.UpstreamModel, &log.Model} {
			if model != nil && strings.TrimSpace(*model) != "" {
				out.ResponseModel = strings.TrimSpace(*model)
				break
			}
		}
	}
	if total := log.InputTokens + log.CacheCreationTokens + log.CacheReadTokens; total > 0 {
		out.CacheHitRatio = float64(log.CacheReadTokens) / float64(total)
	}
	// For a fully cache-hit turn, the client can use the catalog unit price
	// because the settled row contains no uncached input-unit price.
	if log.CacheReadTokens > 0 && log.InputTokens > 0 && log.InputCost > 0 {
		multiplier := log.RateMultiplier
		if log.TotalCost > 0 {
			multiplier = log.ActualCost / log.TotalCost
		}
		out.CacheSavingsActual = max(0, (log.InputCost/float64(log.InputTokens)*float64(log.CacheReadTokens)-log.CacheReadCost)*multiplier)
	}
	return out
}
