package service

import (
	"context"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func geminiBreakdown(ctx context.Context, p config.VideoBreakdownProviderConfig, m *breakdownMedia) (*VideoBreakdown, *breakdownFailure) {
	if m.Analysis == "" {
		return nil, invalidBreakdownOutput
	}
	parts := []any{map[string]any{"inline_data": map[string]string{"mime_type": "video/mp4", "data": m.Analysis}}, map[string]string{"text": breakdownPrompt(m)}}
	genCfg := map[string]any{"responseMimeType": "application/json", "temperature": 0}
	if p.MediaResolution != "" {
		genCfg["mediaResolution"] = "MEDIA_RESOLUTION_" + strings.ToUpper(p.MediaResolution)
	}
	body := map[string]any{"contents": []any{map[string]any{"role": "user", "parts": parts}}, "generationConfig": genCfg}
	var result struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string
					Thought bool
				}
			}
		}
	}
	if fail := postBreakdownJSON(ctx, p, "/v1beta/models/"+url.PathEscape(p.Model)+":generateContent", body, &result); fail != nil {
		return nil, fail
	}
	if len(result.Candidates) == 0 {
		return nil, invalidBreakdownOutput
	}
	var text strings.Builder
	for _, part := range result.Candidates[0].Content.Parts {
		if !part.Thought {
			_, _ = text.WriteString(part.Text)
		}
	}
	return parseBreakdown(text.String())
}
