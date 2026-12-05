package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/websearch"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
)

const (
	maxReasonablePricePerMTok = 10000.0
	defaultOpenAIAPIURL       = "https://api.openai.com/v1"
	defaultAnthropicAPIURL    = "https://api.anthropic.com"
	defaultGeminiAPIURL       = "https://generativelanguage.googleapis.com"
)

type aiPricingPayload struct {
	Found               bool     `json:"found"`
	Currency            string   `json:"currency"`
	InputPerMTok        *float64 `json:"input_per_mtok"`
	OutputPerMTok       *float64 `json:"output_per_mtok"`
	CacheWritePerMTok   *float64 `json:"cache_write_per_mtok"`
	CacheWrite1hPerMTok *float64 `json:"cache_write_1h_per_mtok"`
	CacheReadPerMTok    *float64 `json:"cache_read_per_mtok"`
	SourceURL           string   `json:"source_url"`
	SourceTitle         string   `json:"source_title"`
	Confidence          string   `json:"confidence"`
	Notes               string   `json:"notes"`
}

func (s *ModelPricingLookupService) isAccountSupportedForInternalLookup(acc *Account) bool {
	if acc == nil || !acc.IsActive() {
		return false
	}
	// Exclude platforms with incompatible specialized protocols.
	switch acc.Platform {
	case PlatformAntigravity, PlatformTypeSafe:
		return false
	}
	if acc.Type == AccountTypeAPIKey {
		return strings.TrimSpace(acc.GetCredential("api_key")) != ""
	}
	if acc.IsOAuth() {
		switch acc.Platform {
		case PlatformOpenAI:
			return s.openAITokenProvider != nil
		case PlatformAnthropic:
			return s.claudeTokenProvider != nil
		case PlatformGemini:
			return s.geminiTokenProvider != nil
		}
	}
	return false
}

func (s *ModelPricingLookupService) lookupViaAI(
	ctx context.Context,
	settings *ModelPricingLookupSettings,
	model string,
	platform string,
	targetCurrency string,
) ModelPricingLookupResult {
	res := ModelPricingLookupResult{
		Model:    model,
		Platform: platform,
		Currency: targetCurrency,
	}

	var evidence []websearch.SearchResult
	if settings.UseWebSearch {
		evidence = s.collectWebSearchPricingEvidence(ctx, model, platform)
	}
	for _, item := range evidence {
		if u := strings.TrimSpace(item.URL); u != "" {
			res.EvidenceURLs = append(res.EvidenceURLs, u)
		}
	}

	prompt := buildAIPricingLookupPrompt(model, platform, targetCurrency, evidence)

	var (
		rawText string
		source  string
		err     error
	)
	switch settings.AIMode {
	case ModelPricingLookupAIModeCustomAPI:
		source = "ai_custom_api"
		rawText, err = s.callCustomOpenAICompatible(ctx, settings, prompt)
	case ModelPricingLookupAIModeInternal:
		source = "ai_internal"
		rawText, err = s.callInternalAccountLLM(ctx, settings, prompt, len(evidence) > 0)
	default:
		res.Error = "AI pricing lookup is disabled"
		return res
	}
	if err != nil {
		res.Source = source
		res.Error = err.Error()
		return res
	}

	parsed, err := parseAIPricingLookupJSON(rawText)
	if err != nil {
		res.Source = source
		res.Error = fmt.Sprintf("failed to parse AI pricing response: %v", err)
		return res
	}

	res.Source = source
	res.SourceURL = strings.TrimSpace(parsed.SourceURL)
	res.SourceTitle = strings.TrimSpace(parsed.SourceTitle)
	res.Confidence = normalizeLookupConfidence(parsed.Confidence)
	res.Notes = strings.TrimSpace(parsed.Notes)

	if res.SourceURL == "" && len(res.EvidenceURLs) > 0 {
		res.SourceURL = res.EvidenceURLs[0]
	}

	if !parsed.Found {
		res.Found = false
		if res.Notes == "" {
			res.Notes = "AI lookup could not verify official pricing for this model."
		}
		return res
	}

	origCurrency, err := NormalizePricingCurrency(parsed.Currency)
	if err != nil {
		origCurrency = PricingCurrencyUSD
	}
	inMTok := derefNonNegPrice(parsed.InputPerMTok)
	outMTok := derefNonNegPrice(parsed.OutputPerMTok)
	if inMTok <= 0 && outMTok <= 0 {
		res.Found = false
		res.Error = "AI returned non-positive input/output prices"
		return res
	}
	cwMTok := derefNonNegPrice(parsed.CacheWritePerMTok)
	cw1hMTok := derefNonNegPrice(parsed.CacheWrite1hPerMTok)
	crMTok := derefNonNegPrice(parsed.CacheReadPerMTok)
	for name, val := range map[string]float64{
		"input":          inMTok,
		"output":         outMTok,
		"cache_write":    cwMTok,
		"cache_write_1h": cw1hMTok,
		"cache_read":     crMTok,
	} {
		if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 || val > maxReasonablePricePerMTok {
			res.Found = false
			res.Error = fmt.Sprintf("AI returned out-of-range %s price (%.4f/MTok)", name, val)
			return res
		}
	}

	factor := 1.0
	if origCurrency != targetCurrency {
		rate := s.currentUSDToCNYRate(ctx)
		if origCurrency == PricingCurrencyUSD && targetCurrency == PricingCurrencyCNY {
			factor = rate
		} else if origCurrency == PricingCurrencyCNY && targetCurrency == PricingCurrencyUSD {
			factor = 1.0 / rate
		}
		conversionNote := fmt.Sprintf("Original quote in %s (in=%.4g, out=%.4g /MTok), converted to %s (FX %.4f).", origCurrency, inMTok, outMTok, targetCurrency, rate)
		if res.Notes != "" {
			res.Notes = conversionNote + " " + res.Notes
		} else {
			res.Notes = conversionNote
		}
	}

	res.Found = true
	res.OriginalCurrency = origCurrency
	res.InputPrice = floatPtrIfPositive((inMTok / 1e6) * factor)
	res.OutputPrice = floatPtrIfPositive((outMTok / 1e6) * factor)
	res.CacheWritePrice = floatPtrIfPositive((cwMTok / 1e6) * factor)
	res.CacheWrite1hPrice = floatPtrIfPositive((cw1hMTok / 1e6) * factor)
	res.CacheReadPrice = floatPtrIfPositive((crMTok / 1e6) * factor)
	return res
}

func (s *ModelPricingLookupService) collectWebSearchPricingEvidence(ctx context.Context, model, platform string) []websearch.SearchResult {
	mgr := getWebSearchManager()
	if mgr == nil || s.settingService == nil || !s.settingService.IsWebSearchEmulationEnabled(ctx) {
		return nil
	}
	query := fmt.Sprintf(`"%s" official API pricing per million tokens`, model)
	if isChinesePricingPlatformOrModel(platform, model) {
		query = fmt.Sprintf(`"%s" 官方 API 定价 价格 百万 tokens pricing`, model)
	}
	searchCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	resp, _, err := mgr.SearchWithBestProvider(searchCtx, websearch.SearchRequest{
		Query:      query,
		MaxResults: 5,
	})
	if err != nil || resp == nil {
		return nil
	}
	return resp.Results
}

func isChinesePricingPlatformOrModel(platform, model string) bool {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case PlatformKimi, PlatformDeepseek, PlatformZhipu, PlatformMiniMax:
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	for _, kw := range []string{"kimi", "moonshot", "deepseek", "glm", "minimax", "qwen", "doubao", "ernie"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func buildAIPricingLookupPrompt(model, platform, preferredCurrency string, evidence []websearch.SearchResult) string {
	var b strings.Builder
	_, _ = b.WriteString("You are an API pricing verification assistant. Find the EXACT official API token pricing for the requested AI model.\n")
	_, _ = b.WriteString("Rules:\n")
	_, _ = b.WriteString("1. ONLY report verified official API pricing (standard context tier). NEVER guess, extrapolate from other models, or fabricate prices.\n")
	_, _ = b.WriteString("2. If you cannot verify the exact model's official pricing from web search or the provided search results, return {\"found\": false, \"notes\": \"reason\"}.\n")
	_, _ = b.WriteString("3. All numeric prices MUST be per 1 MILLION tokens (per MTok), NOT per token and NOT per 1K tokens.\n")
	_, _ = b.WriteString("4. Keep the official currency (\"USD\" or \"CNY\") as published on the official pricing page.\n")
	_, _ = b.WriteString("5. Respond with ONLY a single valid JSON object matching this exact schema (no markdown commentary outside JSON):\n")
	_, _ = b.WriteString(`{"found":true,"currency":"USD","input_per_mtok":2.5,"output_per_mtok":15.0,"cache_write_per_mtok":null,"cache_write_1h_per_mtok":null,"cache_read_per_mtok":0.25,"source_url":"https://...","source_title":"...","confidence":"high","notes":"brief verification note"}`)
	_, _ = b.WriteString("\n\n")
	fmt.Fprintf(&b, "Target model: %s\n", model)
	if platform != "" {
		fmt.Fprintf(&b, "Platform hint: %s\n", platform)
	}
	fmt.Fprintf(&b, "Preferred display currency (only a hint, report actual official currency): %s\n", preferredCurrency)
	if len(evidence) > 0 {
		_, _ = b.WriteString("\nLive web search results (prioritize official vendor documentation URLs):\n")
		for i, item := range evidence {
			fmt.Fprintf(&b, "[%d] Title: %s\nURL: %s\nSnippet: %s\n\n", i+1, item.Title, item.URL, item.Snippet)
		}
	} else {
		_, _ = b.WriteString("\nUse your built-in web search / grounding tool if available to locate the latest official vendor pricing page.\n")
	}
	return b.String()
}

func (s *ModelPricingLookupService) validateRuntimeLookupURL(rawURL string) (string, error) {
	if s.httpClient != nil {
		// Injected test client uses local httptest servers.
		return rawURL, nil
	}
	allowPrivate := s.cfg != nil && s.cfg.Security.URLAllowlist.AllowPrivateHosts
	allowInsecure := s.cfg != nil && s.cfg.Security.URLAllowlist.AllowInsecureHTTP
	return urlvalidator.ValidateHTTPURL(rawURL, allowInsecure, urlvalidator.ValidationOptions{
		AllowPrivate: allowPrivate,
	})
}

func (s *ModelPricingLookupService) callCustomOpenAICompatible(ctx context.Context, settings *ModelPricingLookupSettings, prompt string) (string, error) {
	endpoint, err := resolveChatCompletionsEndpoint(settings.CustomBaseURL)
	if err != nil {
		return "", err
	}
	validated, err := s.validateRuntimeLookupURL(endpoint)
	if err != nil {
		return "", fmt.Errorf("custom lookup endpoint rejected: %w", err)
	}
	client := s.buildOutboundHTTPClient(ctx, settings.ProxyID, time.Duration(settings.TimeoutSeconds)*time.Second)
	return s.sendOpenAIChatCompletions(ctx, client, validated, settings.CustomAPIKey, settings.CustomModel, prompt)
}

func (s *ModelPricingLookupService) callInternalAccountLLM(ctx context.Context, settings *ModelPricingLookupSettings, prompt string, hasExternalEvidence bool) (string, error) {
	if s.accountRepo == nil {
		return "", errors.New("account repository unavailable for internal lookup")
	}
	acc, err := s.resolveInternalLookupAccount(ctx, settings.InternalAccountID)
	if err != nil {
		return "", err
	}

	timeout := time.Duration(settings.TimeoutSeconds) * time.Second
	proxyID := settings.ProxyID
	if proxyID == nil && acc.ProxyID != nil && *acc.ProxyID > 0 {
		proxyID = acc.ProxyID
	}
	client := s.buildOutboundHTTPClient(ctx, proxyID, timeout)

	model := strings.TrimSpace(settings.InternalModel)
	if model == "" {
		model = defaultInternalLookupModelForPlatform(acc.Platform)
	}

	switch acc.Platform {
	case PlatformAnthropic:
		token, isOAuth, err := s.resolveAccountBearerOrAPIKey(ctx, acc)
		if err != nil {
			return "", err
		}
		baseURL := strings.TrimRight(strings.TrimSpace(acc.GetBaseURL()), "/")
		if baseURL == "" {
			baseURL = defaultAnthropicAPIURL
		}
		return s.sendAnthropicMessages(ctx, client, baseURL, token, isOAuth, model, prompt, !hasExternalEvidence)

	case PlatformGemini:
		token, isOAuth, err := s.resolveAccountBearerOrAPIKey(ctx, acc)
		if err != nil {
			return "", err
		}
		baseURL := strings.TrimRight(strings.TrimSpace(acc.GetBaseURL()), "/")
		if baseURL == "" {
			baseURL = defaultGeminiAPIURL
		}
		return s.sendGeminiGenerateContent(ctx, client, baseURL, token, isOAuth, model, prompt, !hasExternalEvidence)

	default:
		token, _, err := s.resolveAccountBearerOrAPIKey(ctx, acc)
		if err != nil {
			return "", err
		}
		baseURL := strings.TrimSpace(acc.GetBaseURL())
		if baseURL == "" {
			baseURL = defaultBaseURLForOpenAICompatPlatform(acc.Platform)
		}
		// For native OpenAI without external search evidence, try Responses API with native web_search first.
		if acc.Platform == PlatformOpenAI && !hasExternalEvidence {
			responsesEndpoint, epErr := resolveResponsesEndpoint(baseURL)
			if epErr == nil {
				if text, respErr := s.sendOpenAIResponsesWithWebSearch(ctx, client, responsesEndpoint, token, model, prompt); respErr == nil && strings.TrimSpace(text) != "" {
					return text, nil
				}
			}
		}
		endpoint, err := resolveChatCompletionsEndpoint(baseURL)
		if err != nil {
			return "", err
		}
		return s.sendOpenAIChatCompletions(ctx, client, endpoint, token, model, prompt)
	}
}

func (s *ModelPricingLookupService) resolveInternalLookupAccount(ctx context.Context, accountID int64) (*Account, error) {
	if accountID > 0 {
		acc, err := s.accountRepo.GetByID(ctx, accountID)
		if err != nil || acc == nil {
			return nil, fmt.Errorf("selected internal account #%d not found", accountID)
		}
		if !s.isAccountSupportedForInternalLookup(acc) {
			return nil, fmt.Errorf("selected internal account #%d (%s/%s) is inactive or unsupported", acc.ID, acc.Platform, acc.Type)
		}
		return acc, nil
	}
	accounts, err := s.accountRepo.ListAllWithFilters(ctx, "", "", StatusActive, "", 0, "")
	if err != nil {
		return nil, fmt.Errorf("list active accounts: %w", err)
	}
	priority := map[string]int{
		PlatformOpenAI:    1,
		PlatformGemini:    2,
		PlatformAnthropic: 3,
		PlatformGrok:      4,
		PlatformDeepseek:  5,
		PlatformKimi:      6,
	}
	var best *Account
	bestScore := 999
	for i := range accounts {
		acc := &accounts[i]
		// Never auto-pick paid fallback reserves unless explicitly selected by ID.
		if acc.IsPaidFallback() || !acc.Schedulable || !s.isAccountSupportedForInternalLookup(acc) {
			continue
		}
		score := 50
		if p, ok := priority[acc.Platform]; ok {
			score = p
		}
		if acc.Type == AccountTypeAPIKey {
			score -= 0 // API keys preferred equally or slightly over OAuth
		} else {
			score += 10
		}
		if best == nil || score < bestScore {
			cp := *acc
			best = &cp
			bestScore = score
		}
	}
	if best == nil {
		return nil, errors.New("no eligible active internal account found; please select an account or configure custom API mode")
	}
	return best, nil
}

func (s *ModelPricingLookupService) resolveAccountBearerOrAPIKey(ctx context.Context, acc *Account) (token string, isOAuth bool, err error) {
	if acc.Type == AccountTypeAPIKey {
		key := strings.TrimSpace(acc.GetCredential("api_key"))
		if key == "" {
			return "", false, fmt.Errorf("account #%d has no api_key credential", acc.ID)
		}
		return key, false, nil
	}
	switch acc.Platform {
	case PlatformOpenAI:
		if s.openAITokenProvider == nil {
			return "", true, errors.New("openai token provider unavailable")
		}
		t, err := s.openAITokenProvider.GetAccessToken(ctx, acc)
		return t, true, err
	case PlatformAnthropic:
		if s.claudeTokenProvider == nil {
			return "", true, errors.New("claude token provider unavailable")
		}
		t, err := s.claudeTokenProvider.GetAccessToken(ctx, acc)
		return t, true, err
	case PlatformGemini:
		if s.geminiTokenProvider == nil {
			return "", true, errors.New("gemini token provider unavailable")
		}
		t, err := s.geminiTokenProvider.GetAccessToken(ctx, acc)
		return t, true, err
	default:
		return "", true, fmt.Errorf("unsupported oauth platform %s for pricing lookup", acc.Platform)
	}
}

func defaultInternalLookupModelForPlatform(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case PlatformOpenAI:
		return "gpt-5.4-mini"
	case PlatformAnthropic:
		return "claude-sonnet-4-5"
	case PlatformGemini:
		return "gemini-2.5-flash"
	case PlatformDeepseek:
		return "deepseek-chat"
	case PlatformKimi:
		return "kimi-k2.5"
	case PlatformGrok:
		return "grok-4-fast"
	default:
		return "gpt-4o-mini"
	}
}

func defaultBaseURLForOpenAICompatPlatform(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case PlatformDeepseek:
		return "https://api.deepseek.com/v1"
	case PlatformKimi:
		return "https://api.moonshot.cn/v1"
	case PlatformZhipu:
		return "https://open.bigmodel.cn/api/paas/v4"
	case PlatformMiniMax:
		return "https://api.minimaxi.com/v1"
	case PlatformGrok:
		return "https://api.x.ai/v1"
	default:
		return defaultOpenAIAPIURL
	}
}

func resolveChatCompletionsEndpoint(rawBase string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(rawBase), "/")
	if base == "" {
		return "", errors.New("base URL is empty")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid base URL: %s", rawBase)
	}
	lowerPath := strings.ToLower(parsed.Path)
	if strings.HasSuffix(lowerPath, "/chat/completions") {
		return base, nil
	}
	if strings.HasSuffix(lowerPath, "/v1") || strings.HasSuffix(lowerPath, "/v4") {
		return base + "/chat/completions", nil
	}
	return base + "/v1/chat/completions", nil
}

func resolveResponsesEndpoint(rawBase string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(rawBase), "/")
	if base == "" {
		return "", errors.New("base URL is empty")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid base URL: %s", rawBase)
	}
	lowerPath := strings.ToLower(parsed.Path)
	if strings.HasSuffix(lowerPath, "/responses") {
		return base, nil
	}
	if strings.HasSuffix(lowerPath, "/chat/completions") {
		return strings.TrimSuffix(base, "/chat/completions") + "/responses", nil
	}
	if strings.HasSuffix(lowerPath, "/v1") {
		return base + "/responses", nil
	}
	return base + "/v1/responses", nil
}

func (s *ModelPricingLookupService) sendOpenAIChatCompletions(ctx context.Context, client *http.Client, endpoint, apiKey, model, prompt string) (string, error) {
	reqBody := map[string]any{
		"model":       model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": "Return ONLY valid JSON with verified official AI API pricing per 1M tokens. Never guess."},
			{"role": "user", "content": prompt},
		},
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}
	validatedEndpoint, err := s.validateRuntimeLookupURL(endpoint)
	if err != nil {
		return "", fmt.Errorf("chat completions endpoint rejected: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, validatedEndpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req) //nolint:gosec // G704: validatedEndpoint passed urlvalidator.ValidateHTTPURL above and redirects are disabled.
	if err != nil {
		return "", fmt.Errorf("chat completions request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("chat completions HTTP %d: %s", resp.StatusCode, truncateSnippet(string(respBytes), 240))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("chat completions returned empty choices")
	}
	return extractContentText(parsed.Choices[0].Message.Content), nil
}

func (s *ModelPricingLookupService) sendOpenAIResponsesWithWebSearch(ctx context.Context, client *http.Client, endpoint, apiKey, model, prompt string) (string, error) {
	reqBody := map[string]any{
		"model": model,
		"input": prompt,
		"tools": []map[string]any{{"type": "web_search"}},
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}
	validatedEndpoint, err := s.validateRuntimeLookupURL(endpoint)
	if err != nil {
		return "", fmt.Errorf("chat completions endpoint rejected: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, validatedEndpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req) //nolint:gosec // G704: validatedEndpoint passed urlvalidator.ValidateHTTPURL above and redirects are disabled.
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("responses HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if strings.TrimSpace(parsed.OutputText) != "" {
		return parsed.OutputText, nil
	}
	var parts []string
	for _, out := range parsed.Output {
		for _, c := range out.Content {
			if strings.TrimSpace(c.Text) != "" {
				parts = append(parts, c.Text)
			}
		}
	}
	return strings.Join(parts, "\n"), nil
}

func (s *ModelPricingLookupService) sendAnthropicMessages(ctx context.Context, client *http.Client, baseURL, token string, isOAuth bool, model, prompt string, tryNativeSearch bool) (string, error) {
	endpoint := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(strings.ToLower(endpoint), "/v1/messages") {
		if strings.HasSuffix(strings.ToLower(endpoint), "/v1") {
			endpoint += "/messages"
		} else {
			endpoint += "/v1/messages"
		}
	}
	doCall := func(withTool bool) (string, int, error) {
		payload := map[string]any{
			"model":      model,
			"max_tokens": 1024,
			"messages":   []map[string]string{{"role": "user", "content": prompt}},
		}
		if withTool {
			payload["tools"] = []map[string]any{
				{"type": "web_search_20250305", "name": "web_search", "max_uses": 3},
			}
		}
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return "", 0, err
		}
		validatedEndpoint, err := s.validateRuntimeLookupURL(endpoint)
		if err != nil {
			return "", 0, fmt.Errorf("anthropic endpoint rejected: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, validatedEndpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return "", 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("anthropic-version", "2023-06-01")
		if isOAuth {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			req.Header.Set("x-api-key", token)
		}
		resp, err := client.Do(req) //nolint:gosec // G704: validatedEndpoint passed urlvalidator.ValidateHTTPURL above and redirects are disabled.
		if err != nil {
			return "", 0, err
		}
		defer func() { _ = resp.Body.Close() }()
		respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return "", resp.StatusCode, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", resp.StatusCode, fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, truncateSnippet(string(respBytes), 240))
		}
		var parsed struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return "", resp.StatusCode, err
		}
		var parts []string
		for _, block := range parsed.Content {
			if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "\n"), resp.StatusCode, nil
	}
	if tryNativeSearch {
		text, status, err := doCall(true)
		if err == nil && strings.TrimSpace(text) != "" {
			return text, nil
		}
		if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
			if err != nil {
				return "", err
			}
		}
	}
	text, _, err := doCall(false)
	return text, err
}

func (s *ModelPricingLookupService) sendGeminiGenerateContent(ctx context.Context, client *http.Client, baseURL, token string, isOAuth bool, model, prompt string, tryGoogleSearch bool) (string, error) {
	cleanModel := strings.TrimPrefix(strings.TrimSpace(model), "models/")
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", strings.TrimRight(baseURL, "/"), url.PathEscape(cleanModel))
	if !isOAuth {
		endpoint += "?key=" + url.QueryEscape(token)
	}
	doCall := func(withSearch bool) (string, int, error) {
		payload := map[string]any{
			"contents": []map[string]any{
				{"role": "user", "parts": []map[string]string{{"text": prompt}}},
			},
			"generationConfig": map[string]any{"temperature": 0},
		}
		if withSearch {
			payload["tools"] = []map[string]any{{"google_search": map[string]any{}}}
		}
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return "", 0, err
		}
		validatedEndpoint, err := s.validateRuntimeLookupURL(endpoint)
		if err != nil {
			return "", 0, fmt.Errorf("gemini endpoint rejected: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, validatedEndpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return "", 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		if isOAuth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req) //nolint:gosec // G704: validatedEndpoint passed urlvalidator.ValidateHTTPURL above and redirects are disabled.
		if err != nil {
			return "", 0, err
		}
		defer func() { _ = resp.Body.Close() }()
		respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return "", resp.StatusCode, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", resp.StatusCode, fmt.Errorf("gemini HTTP %d: %s", resp.StatusCode, truncateSnippet(string(respBytes), 240))
		}
		var parsed struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return "", resp.StatusCode, err
		}
		if len(parsed.Candidates) == 0 {
			return "", resp.StatusCode, errors.New("gemini returned empty candidates")
		}
		var parts []string
		for _, p := range parsed.Candidates[0].Content.Parts {
			if strings.TrimSpace(p.Text) != "" {
				parts = append(parts, p.Text)
			}
		}
		return strings.Join(parts, "\n"), resp.StatusCode, nil
	}
	if tryGoogleSearch {
		text, status, err := doCall(true)
		if err == nil && strings.TrimSpace(text) != "" {
			return text, nil
		}
		if status != http.StatusBadRequest {
			if err != nil {
				return "", err
			}
		}
	}
	text, _, err := doCall(false)
	return text, err
}

func extractContentText(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if text, ok := m["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func parseAIPricingLookupJSON(raw string) (*aiPricingPayload, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty AI response")
	}
	// Strip markdown fenced code blocks if present.
	if idx := strings.Index(trimmed, "```"); idx >= 0 {
		rest := trimmed[idx+3:]
		if nl := strings.Index(rest, "\n"); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			trimmed = strings.TrimSpace(rest[:end])
		}
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start < 0 || end < start {
		return nil, errors.New("no JSON object found in AI response")
	}
	jsonSlice := trimmed[start : end+1]
	var out aiPricingPayload
	if err := json.Unmarshal([]byte(jsonSlice), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func derefNonNegPrice(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func normalizeLookupConfidence(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "high", "medium", "low":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "medium"
	}
}

func truncateSnippet(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// Unused import guard for domain in this file if needed in future.
var _ = domain.IsConcretePlatform
