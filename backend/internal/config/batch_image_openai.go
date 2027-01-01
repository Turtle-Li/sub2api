package config

import (
	"fmt"
	"net/url"
	"strings"
)

func DefaultOpenAIBatchModels() []string {
	return []string{"gpt-image-2.5-flare", "gpt-image-2.5-flare-2026-09-08", "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst-2026-09-08"}
}

func OfficialOpenAIBatchURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || u.RawPath != "" {
		return false
	}
	switch strings.ToLower(u.Host) {
	case "api.openai.com", "api.openai.com:443":
	default:
		return false
	}
	switch u.Path {
	case "", "/", "/v1", "/v1/":
		return true
	}
	return false
}

func (b BatchImageConfig) OpenAIBatchEnvironment() string {
	env := strings.ToLower(strings.TrimSpace(b.OpenAIBatchEnv))
	if env == "" {
		return "prod"
	}
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, env)
}

func (b *BatchImageConfig) normalizeOpenAIBatch() error {
	if !OfficialOpenAIBatchURL(b.OpenAIBatchBaseURL) {
		return fmt.Errorf("batch_image.openai_batch_base_url must be the official OpenAI origin")
	}
	b.OpenAIBatchBaseURL = "https://api.openai.com"
	b.OpenAIBatchEnv = b.OpenAIBatchEnvironment()
	if len(b.OpenAIBatchEnv) > 64 {
		return fmt.Errorf("batch_image.openai_batch_env too long")
	}
	if len(b.OpenAIBatchModels) == 0 {
		b.OpenAIBatchModels = DefaultOpenAIBatchModels()
	}
	for i, m := range b.OpenAIBatchModels {
		m = strings.ToLower(strings.TrimSpace(m))
		if !strings.HasPrefix(m, "gpt-image-") {
			return fmt.Errorf("batch_image.openai_batch_models requires GPT Image models")
		}
		b.OpenAIBatchModels[i] = m
	}
	if b.OpenAIBatchMaxInflightPerAccount <= 0 {
		b.OpenAIBatchMaxInflightPerAccount = 5
	}
	if b.OpenAIBatchMaxItemsPerJob1K <= 0 {
		b.OpenAIBatchMaxItemsPerJob1K = 500
	}
	b.OpenAIBatchMaxItemsPerJob1K = min(b.OpenAIBatchMaxItemsPerJob1K, 50000)
	if d := b.OpenAIBatchUserDiscountMultiplier; !(d > 0 && d <= 1) {
		b.OpenAIBatchUserDiscountMultiplier = 1
	}
	if b.OpenAIBatchHighResolutionFinalizeConcurrency <= 0 {
		b.OpenAIBatchHighResolutionFinalizeConcurrency = 1
	}
	if b.OpenAIBatchOrphanFileRetentionHours <= 0 {
		b.OpenAIBatchOrphanFileRetentionHours = 48
	}
	return nil
}
