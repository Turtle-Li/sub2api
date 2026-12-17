package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// One snapshot for both projections. Legacy counts are scoped to configured IDs
// (even if no longer schedulable); the inventory is independent of that list.
func (r *cliOAuthRepository) AudioVoiceSlots(ctx context.Context, poolIDs, legacyIDs []int64) ([]service.AudioAccountVoiceSlot, map[int64]int, error) {
	counts := make(map[int64]int, len(legacyIDs))
	for _, id := range legacyIDs {
		counts[id] = 0
	}
	rows, err := r.db.QueryContext(ctx, `WITH voices AS (
		SELECT account_id, count(*) FILTER (WHERE `+occupiedUpstreamSlot+`) AS used,
		       bool_or(provider='dashscope') AS has_dashscope
		FROM user_custom_voices GROUP BY account_id)
		SELECT a.id,a.name,a.platform,a.status,a.schedulable,a.type,
		       jsonb_build_object('base_url',a.credentials->'base_url','api_base_urls',a.credentials->'api_base_urls',
		                          'api_protocol',a.credentials->'api_protocol','account_mode',a.credentials->'account_mode'),
		       a.parent_account_id, COALESCE(a.id=ANY($1),false), COALESCE(v.used,0), COALESCE(v.has_dashscope,false), a.deleted_at IS NULL
		FROM accounts a LEFT JOIN voices v ON v.account_id=a.id
		WHERE a.id=ANY($2) OR (a.deleted_at IS NULL AND (a.status='active' OR v.has_dashscope OR a.id=ANY($1)))
		ORDER BY a.id`, pq.Array(poolIDs), pq.Array(legacyIDs))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	slots := []service.AudioAccountVoiceSlot{}
	for rows.Next() {
		var slot service.AudioAccountVoiceSlot
		var a service.Account
		var routing []byte
		var history, live bool
		if err := rows.Scan(&slot.AccountID, &slot.AccountName, &slot.Platform, &slot.Status, &slot.Schedulable, &a.Type, &routing, &a.ParentAccountID, &slot.InWalletPool, &slot.UsedSlots, &history, &live); err != nil {
			return nil, nil, err
		}
		if _, ok := counts[slot.AccountID]; ok {
			counts[slot.AccountID] = slot.UsedSlots
		}
		a.Platform = slot.Platform
		if err := json.Unmarshal(routing, &a.Credentials); err != nil {
			return nil, nil, err
		}
		activeDashScope := slot.Status == service.StatusActive && !a.IsShadow() && service.IsDashScopeTTSAccount(&a, "qwen3-tts-flash")
		if live && (slot.InWalletPool || history || activeDashScope) {
			slots = append(slots, slot)
		}
	}
	return slots, counts, rows.Err()
}
