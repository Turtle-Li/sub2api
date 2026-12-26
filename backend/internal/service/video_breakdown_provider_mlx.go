package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func mlxBreakdown(ctx context.Context, p config.VideoBreakdownProviderConfig, m *breakdownMedia) (*VideoBreakdown, *breakdownFailure) {
	if m.Analysis == "" {
		return nil, invalidBreakdownOutput
	}
	body := map[string]any{"model": p.Model, "analysis_480p_b64": m.Analysis, "source_meta": m.SourceMeta, "shots": m.cuts(), "transcript": m.Transcript, "fps": 1, "max_tokens": 2200}
	var result struct {
		Breakdown *VideoBreakdown `json:"breakdown"`
	}
	// Both worker_busy_comfy and worker_busy use 429. Ignore the private error body.
	if fail := postBreakdownJSON(ctx, p, "/v1/analyze/mlx", body, &result); fail != nil {
		return nil, fail
	}
	return result.Breakdown, nil
}
