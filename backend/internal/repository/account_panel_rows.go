package repository

import (
	"context"
	"strings"

	"entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	a "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Panel data is an opt-in read model, never an input to scheduling or account editing.
var panelColumns = []string{
	a.FieldID, a.FieldName, a.FieldNotes, a.FieldPlatform, a.FieldType,
	a.FieldProxyID, a.FieldProxyFallbackOriginID, a.FieldConcurrency, a.FieldLoadFactor, a.FieldPriority, a.FieldRateMultiplier,
	a.FieldStatus, a.FieldErrorMessage, a.FieldLastUsedAt, a.FieldExpiresAt, a.FieldAutoPauseOnExpired, a.FieldCreatedAt, a.FieldUpdatedAt,
	a.FieldSchedulable, a.FieldRateLimitedAt, a.FieldRateLimitResetAt, a.FieldOverloadUntil, a.FieldTempUnschedulableUntil, a.FieldTempUnschedulableReason,
	a.FieldSessionWindowStart, a.FieldSessionWindowEnd, a.FieldSessionWindowStatus, a.FieldParentAccountID, a.FieldQuotaDimension, a.FieldPoolID,
}

const panelCredentialKeys = `email plan_type subscription_expires_at subscription_tier auth_mode base_url chatgpt_account_id account_mode oauth_type project_id tier_id api_protocol api_base_urls`
const panelExtraKeys = `email_address email privacy_mode subscription_tier model_rate_limits antigravity_credits_overages paid_fallback load_code_assist pinned_at
codex_5h_reset_after_seconds codex_5h_reset_at codex_5h_used_percent codex_5h_window_minutes codex_7d_reset_after_seconds codex_7d_reset_at codex_7d_used_percent codex_7d_window_minutes codex_usage_updated_at codex_referral_snapshot codex_credits_snapshot codex_reset_credit_snapshot codex_auto_reset_credit_state auto_reset_credit_enabled
openai_compact_mode openai_compact_supported openai_compact_checked_at openai_compact_last_status openai_compact_last_error
grok_billing_snapshot grok_quota_snapshot grok_usage_snapshot cpr_quota_last_error passive_usage_7d_oi_reset passive_usage_7d_oi_utilization passive_usage_7d_reset passive_usage_7d_utilization passive_usage_sampled_at session_window_utilization
upstream_billing_probe upstream_billing_probe_enabled upstream_billing_group_sync_enabled upstream_billing_rate_sync_enabled
window_cost_limit window_cost_sticky_reserve max_sessions session_idle_timeout_minutes base_rpm rpm_strategy rpm_sticky_buffer
user_msg_queue_enabled user_msg_queue_mode enable_tls_fingerprint tls_fingerprint_profile_id session_id_masking_enabled cache_ttl_override_enabled cache_ttl_override_target custom_base_url_enabled custom_base_url
quota_currency quota_used quota_limit quota_daily_limit quota_daily_used quota_daily_start quota_daily_request_used quota_daily_request_limit quota_daily_request_reset_at quota_weekly_limit quota_weekly_used quota_weekly_start quota_monthly_limit quota_monthly_used quota_monthly_start quota_daily_reset_at quota_daily_reset_mode quota_daily_reset_hour quota_weekly_reset_at quota_weekly_reset_mode quota_weekly_reset_hour quota_weekly_reset_day quota_monthly_reset_at quota_monthly_reset_mode quota_monthly_reset_hour quota_monthly_reset_day quota_reset_timezone
quota_notify_daily_enabled quota_notify_weekly_enabled quota_notify_monthly_enabled quota_notify_total_enabled quota_notify_daily_threshold quota_notify_weekly_threshold quota_notify_monthly_threshold quota_notify_total_threshold quota_notify_daily_threshold_type quota_notify_weekly_threshold_type quota_notify_monthly_threshold_type quota_notify_total_threshold_type`

// Only compile-time field names are used in these expressions, never URL filters.
// Looking up known keys avoids transferring/decompressing model catalogs in Go.
func panelJSON(col, keys, platform string) string {
	arr := "ARRAY['" + strings.Join(strings.Fields(keys), "','") + "']"
	if platform != "" {
		suffixes := strings.Fields("balance balances balance_currency balance_low balance_updated_at 5h_used_percent 5h_reset_at weekly_used_percent weekly_reset_at monthly_used_percent monthly_reset_at usage_updated_at")
		for _, suf := range suffixes {
			arr += " || ARRAY[" + platform + " || '_" + suf + "']"
		}
	}
	// Expand once on the DB side rather than re-reading a potentially toasted
	// document for every candidate key. Project nested display fields too.
	const value = `CASE k
		WHEN 'api_base_urls' THEN jsonb_strip_nulls(jsonb_build_object('chat_completions', CASE WHEN jsonb_typeof(v->'chat_completions')='string' THEN v->'chat_completions' END))
		WHEN 'paid_fallback' THEN to_jsonb(v <> 'false'::jsonb)
		WHEN 'load_code_assist' THEN jsonb_strip_nulls(jsonb_build_object(
			'paidTier', CASE WHEN jsonb_typeof(v#>'{paidTier,id}')='string' THEN jsonb_build_object('id',v#>'{paidTier,id}') END,
			'currentTier', CASE WHEN jsonb_typeof(v#>'{currentTier,id}')='string' THEN jsonb_build_object('id',v#>'{currentTier,id}') END,
			'has_ineligible_tiers', jsonb_typeof(v->'ineligibleTiers')='array' AND v#>'{ineligibleTiers,0}' IS NOT NULL))
		ELSE v END`
	return "(SELECT jsonb_object_agg(k," + value + ") FROM jsonb_each(CASE WHEN jsonb_typeof(" + col + ")='object' THEN " + col + " ELSE '{}'::jsonb END) AS fields(k,v) WHERE k=ANY(" + arr + "))"
}

func panelQuery(q *dbent.AccountQuery, usage bool) *dbent.AccountQuery {
	return q.SelectAccountProjection(panelColumns, func(s *sql.Selector) {
		cred, extra := panelCredentialKeys, panelExtraKeys
		if usage { // Private input to sibling resolution; the runtime DTO has no JSON maps.
			cred += " api_key"
			extra += " ollama_cloud_usage_session ollama_cloud_usage_auto_refresh ollama_cloud_usage_snapshot opencode_go_usage_auto_refresh opencode_go_usage_snapshot"
		}
		s.AppendSelectExprAs(sql.Raw(panelJSON(s.C(a.FieldCredentials), cred, "")), a.FieldCredentials)
		s.AppendSelectExprAs(sql.Raw(panelJSON(s.C(a.FieldExtra), extra, s.C(a.FieldPlatform))), a.FieldExtra)
	})
}

func (r *accountRepository) listPanelAccounts(ctx context.Context, params pagination.PaginationParams, filter service.AccountListFilter) ([]service.Account, *pagination.PaginationResult, error) {
	p := filter.Panel
	q := r.accountListQueryFromFilter(filter)
	total := 0
	if p.IDs == nil {
		end := servertiming.Observe(ctx, "stage_count")
		var err error
		total, err = q.Clone().Count(ctx)
		end()
		if err != nil {
			return nil, nil, err
		}
		q.Offset(params.Offset()).Limit(params.Limit())
		for _, order := range accountListOrder(params) {
			q.Order(order)
		}
	} else {
		q.Where(a.IDIn(p.IDs...))
	}
	end := servertiming.Observe(ctx, "stage_rows")
	if p.ParentDisplay {
		q.SelectAccountProjection([]string{a.FieldID}, func(s *sql.Selector) {
			s.AppendSelectExprAs(sql.Raw(panelJSON(s.C(a.FieldCredentials), "email plan_type subscription_expires_at chatgpt_account_id", "")), a.FieldCredentials)
			s.AppendSelectExprAs(sql.Raw(panelJSON(s.C(a.FieldExtra), "privacy_mode", "")), a.FieldExtra)
		})
	} else if p.IDs != nil && !p.Usage && !p.Scores && !p.CapacityDetails {
		q.Select(a.FieldID)
	} else {
		panelQuery(q, p.Usage)
	}
	rows, err := q.All(ctx)
	end()
	if err != nil {
		return nil, nil, err
	}
	end = servertiming.Observe(ctx, "stage_relations")
	defer end()
	var out []service.Account
	if p.IDs == nil {
		out, err = r.accountsToServiceLite(ctx, rows)
	} else {
		total = len(rows)
		var groups map[int64][]int64
		if p.Scores {
			visibleIDs := make([]int64, len(rows))
			for i, row := range rows {
				visibleIDs[i] = row.ID
			}
			groups, err = r.loadAccountGroupIDsOnly(ctx, visibleIDs)
			if err != nil {
				return nil, nil, err
			}
		}
		out = make([]service.Account, 0, len(rows))
		for _, row := range rows {
			acc := accountEntityToService(row)
			acc.GroupIDs = groups[row.ID]
			out = append(out, *acc)
		}
	}
	return out, paginationResultFromTotal(int64(total), params), err
}
