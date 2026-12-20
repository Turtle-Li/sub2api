package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
)

var dispatchLLMID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{1,127}$`)

// Preserve only the affected model entry. A compensation must never revert a
// concurrent price change to another model, or overwrite a later administrator edit.
type llmPublication struct {
	Entry  json.RawMessage
	Groups map[int64][2]float64
}

func readLLMPublication(ctx context.Context, q registryReader, l *dispatchLLM, lock bool) (llmPublication, error) {
	out := llmPublication{Groups: map[int64][2]float64{}}
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT NULLIF(value,'')::jsonb -> $2::text FROM settings WHERE key=$1`+suffix, SettingKeyCustomModelPricingDefaults, strings.ToLower(l.Model)).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	out.Entry = raw
	ids := make([]int64, 0, len(l.Groups))
	for _, u := range l.Groups {
		ids = append(ids, u.Group)
	}
	slices.Sort(ids)
	for _, id := range ids {
		var values [2]float64
		if err = q.QueryRowContext(ctx, `SELECT profit_min_margin,profit_safety_buffer FROM groups WHERE id=$1 AND platform='openai' AND dispatch_managed AND profit_control_enabled AND deleted_at IS NULL`+suffix, id).Scan(&values[0], &values[1]); err != nil {
			return out, revisionConflict()
		}
		out.Groups[id] = values
	}
	return out, nil
}
func (v llmPublication) matches(l *dispatchLLM) bool {
	var entry CustomModelPricingEntry
	if json.Unmarshal(v.Entry, &entry) != nil || entry.Model != l.Model || entry.Currency != PricingCurrencyUSD || entry.InputPrice != l.Input/1e6 || entry.OutputPrice != l.Output/1e6 {
		return false
	}
	for _, u := range l.Groups {
		g, ok := profitMargin(l.Markup, u.Buffer)
		got, exists := v.Groups[u.Group]
		if !ok || !exists || math.Abs(got[0]-g) > .000050001 || math.Abs(got[1]-u.Buffer) > .000050001 || got[0]+got[1] >= 1 {
			return false
		}
	}
	return true
}
func (d *DispatchRuntime) compensateLLM(ctx context.Context, l *dispatchLLM, before, after llmPublication, site, key string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	live, err := readLLMPublication(ctx, tx, l, true)
	if err != nil {
		return err
	}
	if ccHash(live) != ccHash(after) {
		return revisionConflict()
	}
	_, err = tx.ExecContext(ctx, `UPDATE settings SET value=CASE WHEN $3::jsonb IS NULL THEN (value::jsonb - $2::text)::text ELSE jsonb_set(value::jsonb,ARRAY[$2::text],$3::jsonb)::text END,updated_at=now() WHERE key=$1`, SettingKeyCustomModelPricingDefaults, strings.ToLower(l.Model), nullableEntry(before.Entry))
	if err != nil {
		return err
	}
	for id, v := range before.Groups {
		if _, err = tx.ExecContext(ctx, `UPDATE groups SET profit_min_margin=$1,profit_safety_buffer=$2,updated_at=now() WHERE id=$3`, v[0], v[1], id); err != nil {
			return err
		}
	}
	if err = savePublicationStatus(ctx, tx, site, key, publicationRolledBack); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	d.reloadPricing(ctx, true)
	d.broadcastPricing(ctx)
	for id := range before.Groups {
		d.publish.invalidatePostCommitCaches(ctx, id, nil, "")
	}
	return nil
}
func nullableEntry(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}
