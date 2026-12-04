package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const playgroundUsageQuery = `SELECT request_id, model, requested_model, upstream_model, upstream_response_model,
	channel_id, group_id, api_key_id, input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens,
	cache_creation_5m_tokens, cache_creation_1h_tokens, input_cost, output_cost, cache_creation_cost,
	cache_read_cost, total_cost, actual_cost, rate_multiplier, currency, billing_type, billing_mode,
	cache_ttl_overridden, long_context_billing_applied, first_token_ms, duration_ms, created_at
	FROM usage_logs WHERE user_id = $1 AND request_id = ANY($2) ORDER BY id DESC LIMIT 1`

func (r *usageLogRepository) GetUserUsageByRequestIDs(ctx context.Context, userID int64, requestIDs []string) (*service.UsageLog, error) {
	if userID <= 0 || len(requestIDs) == 0 {
		return nil, service.ErrUsageLogNotFound
	}
	log := &service.UsageLog{UserID: userID}
	var requested, currency sql.NullString
	err := scanSingleRow(ctx, r.sql, playgroundUsageQuery, []any{userID, pq.Array(requestIDs)},
		&log.RequestID, &log.Model, &requested, &log.UpstreamModel, &log.UpstreamResponseModel,
		&log.ChannelID, &log.GroupID, &log.APIKeyID, &log.InputTokens, &log.OutputTokens, &log.CacheCreationTokens, &log.CacheReadTokens,
		&log.CacheCreation5mTokens, &log.CacheCreation1hTokens, &log.InputCost, &log.OutputCost, &log.CacheCreationCost,
		&log.CacheReadCost, &log.TotalCost, &log.ActualCost, &log.RateMultiplier, &currency, &log.BillingType, &log.BillingMode,
		&log.CacheTTLOverridden, &log.LongContextBillingApplied, &log.FirstTokenMs, &log.DurationMs, &log.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUsageLogNotFound
	}
	if err != nil {
		return nil, err
	}
	log.RequestedModel, log.Currency = requested.String, currency.String
	return log, nil
}
