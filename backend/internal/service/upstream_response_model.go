package service

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	upstreamResponseModelObserverContextKey = "upstream_response_model_observer"
	upstreamResponseModelMaxLength          = 200
	// upstreamProviderMaxLength bounds the stored provider slug; the longest
	// provider slugs observed on Cline Pass are well under this.
	upstreamProviderMaxLength = 64
)

// Model-variant suffixes stripped at query time only. Ported from
// frontend/src/components/admin/usage/UsageTable.vue (normalizeModelVariant);
// the order and the patterns are kept byte-comparable with that file so the
// two can be diffed by eye until the frontend switches to calling this.
var (
	modelVariantLatestSuffix      = regexp.MustCompile(`-latest$`)
	modelVariantISODateSuffix     = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
	modelVariantCompactDateSuffix = regexp.MustCompile(`-\d{8}$`)
)

// upstreamResponseModelObserver tracks one forwarding attempt (or one WS turn).
// A terminal declaration wins over an earlier declaration; otherwise the first
// declaration is retained. Observation never affects the forwarding path.
//
// Billing normally ignores the observed model as well; the only exception is a
// channel explicitly configured with billing_model_source = response_model,
// where a conflict flag makes billing fall back to the baseline model
// (see responseModelBillingDeclaration).
//
// The same observer also records the service tier the upstream reports having
// used (OpenAI service_tier, Anthropic usage.speed). The observed tier stays
// separate from the final outbound request tier until usage recording resolves
// the billable tier for the selected credential protocol.
type upstreamResponseModelObserver struct {
	first    string
	terminal string
	conflict bool

	// firstTier holds the first non-terminal tier declaration; it is discarded
	// when later non-terminal declarations disagree. terminalTier comes from a
	// terminal event and always wins.
	firstTier         string
	firstTierConflict bool
	terminalTier      string

	// provider holds the provider that actually served the request, when the
	// upstream declares one (Cline Pass planner `finalProvider`, OpenRouter
	// `provider`). The last declaration wins: the planner pipeline only reports
	// it on the final chunk, while the direct pipeline repeats it on every
	// chunk. Observation never affects the forwarding path.
	provider string
}

func (o *upstreamResponseModelObserver) Observe(model string, terminal bool) {
	model = normalizeObservedUpstreamResponseModel(model)
	if model == "" {
		return
	}
	current := o.Model()
	if current != "" && !strings.EqualFold(current, model) {
		o.conflict = true
	}
	if terminal {
		o.terminal = model
		return
	}
	if o.first == "" {
		o.first = model
	}
}

func normalizeObservedUpstreamResponseModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	runes := []rune(model)
	if len(runes) > upstreamResponseModelMaxLength {
		model = string(runes[:upstreamResponseModelMaxLength])
	}
	return model
}

func (o *upstreamResponseModelObserver) ObserveOpenAI(payload []byte, eventType string) {
	// The provider declaration is independent of the model: the planner pipeline
	// reports it only on the final chunk of a stream.
	o.ObserveUpstreamProvider(payload)
	model := firstValidTrimmedGJSONString(payload, "response.model", "model")
	terminal := isUpstreamResponseModelTerminalEvent(eventType)
	o.Observe(model, terminal)
	// Every payload that declares a service tier also declares a model, so
	// model-free delta frames skip the extra lookups entirely.
	if model == "" {
		return
	}
	// Non-terminal Responses API events echo the requested tier rather than the
	// tier actually used. Only terminal events and untyped payloads (chat
	// completions chunks, non-streaming bodies) report the processing tier.
	if !terminal && strings.TrimSpace(eventType) != "" {
		return
	}
	tier := normalizeObservedOpenAIServiceTier(firstValidTrimmedGJSONString(payload, "response.service_tier", "service_tier"))
	o.ObserveServiceTier(tier, terminal)
}

// ObserveUpstreamProvider records the provider that served the response.
//
// Two upstream response shapes are recognised:
//   - planner (Vercel AI Gateway): provider_metadata.gateway.routing.finalProvider
//   - direct (OpenRouter): top-level provider (a display name, slugified)
//
// The last non-empty declaration wins, because a streaming planner response
// only carries the routing metadata on its final chunk. A cheap substring guard
// keeps the extra gjson lookups off the hot path for every other platform.
func (o *upstreamResponseModelObserver) ObserveUpstreamProvider(payload []byte) {
	if o == nil || len(payload) == 0 || !bytes.Contains(payload, []byte("provider")) {
		return
	}
	provider := firstValidTrimmedGJSONString(
		payload,
		"provider_metadata.gateway.routing.finalProvider",
		"data.provider_metadata.gateway.routing.finalProvider",
		"choices.0.message.provider_metadata.gateway.routing.finalProvider",
		"data.choices.0.message.provider_metadata.gateway.routing.finalProvider",
	)
	if provider == "" {
		provider = normalizeObservedUpstreamProvider(firstValidTrimmedGJSONString(payload, "provider", "data.provider"))
	}
	if provider == "" {
		return
	}
	o.provider = provider
}

// Provider returns the provider reported by the upstream response, or "" when
// the response never declared one.
func (o *upstreamResponseModelObserver) Provider() string {
	if o == nil {
		return ""
	}
	return o.provider
}

// normalizeObservedUpstreamProvider slugifies a provider display name
// (e.g. "GMICloud" -> "gmicloud") and bounds the stored length.
func normalizeObservedUpstreamProvider(provider string) string {
	provider = strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(provider)), "-"))
	if provider == "" {
		return ""
	}
	runes := []rune(provider)
	if len(runes) > upstreamProviderMaxLength {
		provider = string(runes[:upstreamProviderMaxLength])
	}
	return provider
}

func (o *upstreamResponseModelObserver) ObserveAnthropic(payload []byte) {
	model := firstValidTrimmedGJSONString(payload, "message.model", "model")
	o.Observe(model, false)
	// usage.speed travels with the message object (message_start in streams,
	// the top-level body otherwise), i.e. only in payloads that declare a model.
	if model == "" {
		return
	}
	tier := normalizeObservedAnthropicSpeed(firstValidTrimmedGJSONString(payload, "message.usage.speed", "usage.speed"))
	o.ObserveServiceTier(tier, false)
}

// ObserveServiceTier records a tier declared by the upstream response. A
// terminal declaration always wins; non-terminal declarations are only trusted
// when they agree with each other.
func (o *upstreamResponseModelObserver) ObserveServiceTier(tier string, terminal bool) {
	if o == nil || tier == "" {
		return
	}
	if terminal {
		o.terminalTier = tier
		return
	}
	if o.firstTier == "" {
		o.firstTier = tier
		return
	}
	if o.firstTier != tier {
		o.firstTierConflict = true
	}
}

// ServiceTier returns the tier the upstream reports having used, or "" when the
// response never declared one unambiguously.
func (o *upstreamResponseModelObserver) ServiceTier() string {
	if o == nil {
		return ""
	}
	if o.terminalTier != "" {
		return o.terminalTier
	}
	if o.firstTierConflict {
		return ""
	}
	return o.firstTier
}

// normalizeObservedOpenAIServiceTier maps a tier reported by an OpenAI response
// onto the billing vocabulary. "auto" never describes a processing tier and
// unknown values are ignored rather than guessed at.
func normalizeObservedOpenAIServiceTier(raw string) string {
	switch value := strings.ToLower(strings.TrimSpace(raw)); value {
	case "priority", "fast":
		return OpenAIFastTierPriority
	case "default", "flex", "scale":
		return value
	default:
		return ""
	}
}

// normalizeObservedAnthropicSpeed maps Anthropic usage.speed onto the billing
// vocabulary: "fast" is the billable fast-mode tier, "standard" the base rate.
func normalizeObservedAnthropicSpeed(raw string) string {
	switch value := strings.ToLower(strings.TrimSpace(raw)); value {
	case "fast", "standard":
		return value
	default:
		return ""
	}
}

func (o *upstreamResponseModelObserver) ObserveGemini(payload []byte) {
	model := firstValidTrimmedGJSONString(
		payload,
		"modelVersion",
		"response.modelVersion",
		"response.response.modelVersion",
	)
	// Gemini streaming has no universal terminal event carrying modelVersion;
	// treating each declaration as terminal retains the latest chunk.
	o.Observe(model, true)
}

func (o *upstreamResponseModelObserver) Model() string {
	if o == nil {
		return ""
	}
	if o.terminal != "" {
		return o.terminal
	}
	return o.first
}

func (o *upstreamResponseModelObserver) Conflict() bool {
	return o != nil && o.conflict
}

func beginUpstreamResponseModelObservation(c *gin.Context) *upstreamResponseModelObserver {
	observer := &upstreamResponseModelObserver{}
	if c != nil {
		c.Set(upstreamResponseModelObserverContextKey, observer)
	}
	return observer
}

func upstreamResponseModelObserverFromContext(c *gin.Context) *upstreamResponseModelObserver {
	if c == nil {
		return nil
	}
	value, ok := c.Get(upstreamResponseModelObserverContextKey)
	if !ok {
		return nil
	}
	observer, _ := value.(*upstreamResponseModelObserver)
	return observer
}

func observedUpstreamResponseModel(c *gin.Context) string {
	return upstreamResponseModelObserverFromContext(c).Model()
}

func observedUpstreamResponseModelConflict(c *gin.Context) bool {
	return upstreamResponseModelObserverFromContext(c).Conflict()
}

// observedUpstreamProvider returns the provider the upstream response reported
// having used, or "" when it declared none.
func observedUpstreamProvider(c *gin.Context) string {
	return upstreamResponseModelObserverFromContext(c).Provider()
}

func observedUpstreamResponseServiceTier(c *gin.Context) string {
	return upstreamResponseModelObserverFromContext(c).ServiceTier()
}

// resolvedOpenAIUpstreamServiceTierFromObserver preserves the final outbound
// request tier. The observed response tier remains separate on
// OpenAIForwardResult.UpstreamResponseServiceTier and is reconciled once, at
// usage time, where the account protocol is available. In particular, the
// private ChatGPT Codex backend commonly reports default even for effective
// Fast turns, while public API response tiers remain authoritative.
func resolvedOpenAIUpstreamServiceTierFromObserver(_ *upstreamResponseModelObserver, outboundBodyTier *string) *string {
	return outboundBodyTier
}

func resolvedOpenAIUpstreamServiceTier(c *gin.Context, outboundBodyTier *string) *string {
	return resolvedOpenAIUpstreamServiceTierFromObserver(upstreamResponseModelObserverFromContext(c), outboundBodyTier)
}

func observeOpenAISSEBody(observer *upstreamResponseModelObserver, body string) {
	if observer == nil || strings.TrimSpace(body) == "" {
		return
	}
	forEachOpenAISSEFrame(body, func(eventType string, payload []byte) {
		observer.ObserveOpenAI(payload, eventType)
	})
}

func firstValidTrimmedGJSONString(payload []byte, paths ...string) string {
	if len(payload) == 0 {
		return ""
	}
	for _, path := range paths {
		value := gjson.GetBytes(payload, path)
		if !value.Exists() || value.Type != gjson.String {
			continue
		}
		if text := strings.TrimSpace(value.String()); text != "" {
			// Validate only after finding a candidate. This avoids a full validation
			// pass on the common model-free delta path while still rejecting malformed
			// payloads that appear to declare a value.
			if !gjson.ValidBytes(payload) {
				return ""
			}
			return text
		}
	}
	return ""
}

func isUpstreamResponseModelTerminalEvent(eventType string) bool {
	switch strings.TrimSpace(eventType) {
	case "response.completed", "response.done", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
		return true
	default:
		return false
	}
}

func upstreamModelMismatch(sentModel, responseModel string) *bool {
	responseModel = strings.TrimSpace(responseModel)
	if responseModel == "" {
		return nil
	}
	sentModel = strings.TrimSpace(sentModel)
	mismatch := sentModel == "" || !upstreamModelsMatchForAudit(sentModel, responseModel)
	return &mismatch
}

func upstreamModelsMatchForAudit(sentModel, responseModel string) bool {
	if strings.EqualFold(sentModel, responseModel) {
		return true
	}

	// Gemini thinking-tier IDs (gemini-4-neon-high, gemini-3.8-flash-low, ...)
	// select the reasoning level by name, but Antigravity reports the base
	// model in modelVersion (gemini-4-neon; gemini-4-helium for
	// gemini-helium-high). Treat that base declaration as the same model for
	// auditing only; raw names stay recorded.
	if isGeminiThinkingTierBaseResponse(sentModel, responseModel) {
		return true
	}

	// xAI reports the runtime build ID for these supported public aliases.
	// Canonicalize only for mismatch auditing; keep the raw response model for
	// observability and for the separate response-model billing safeguards.
	sentGrokModel := canonicalGrokBuildRuntimeModel(sentModel)
	return sentGrokModel != "" && sentGrokModel == canonicalGrokBuildRuntimeModel(responseModel)
}

// geminiAuditBaseModelAliases lists Gemini base model IDs that Antigravity
// routes under one name but reports under another in modelVersion. Keys and
// values are lowercase; every name in a group maps to the same canonical ID.
// Helium is routed as gemini-helium-<tier> while modelVersion reports
// gemini-4-helium (the price catalog lists gemini-4-helium as alias_of
// gemini-helium). Only add pairs that have been observed upstream.
var geminiAuditBaseModelAliases = map[string]string{
	"gemini-helium":   "gemini-helium",
	"gemini-4-helium": "gemini-helium",
}

// canonicalGeminiAuditBaseModel folds known Gemini base-name aliases for
// mismatch auditing only. Unknown names are returned unchanged.
func canonicalGeminiAuditBaseModel(model string) string {
	if canonical, ok := geminiAuditBaseModelAliases[model]; ok {
		return canonical
	}
	return model
}

// isGeminiThinkingTierBaseResponse reports whether responseModel is the base
// model of the Gemini thinking-tier variant sentModel, either exactly or via a
// known base-name alias (gemini-helium-high -> gemini-4-helium). Only the
// direction "sent tier variant -> reported base" is accepted: a different
// tier (gemini-4-neon-high -> gemini-4-neon-low), a different family, or a
// suffixed response for a bare request still count as mismatches.
func isGeminiThinkingTierBaseResponse(sentModel, responseModel string) bool {
	sent := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(sentModel)), "models/")
	if !strings.HasPrefix(sent, "gemini-") {
		return false
	}
	base, ok := trimGeminiThinkingTierSuffix(sent)
	if !ok || base == "gemini" {
		return false
	}
	response := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(responseModel)), "models/")
	return canonicalGeminiAuditBaseModel(response) == canonicalGeminiAuditBaseModel(base)
}

func canonicalGrokBuildRuntimeModel(model string) string {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "grok-4.5", "grok-4.5-latest", "grok-4.5-build":
		return "grok-4.5-build"
	case "grok-4.6", "grok-4.6-latest", "grok-4.6-build":
		return "grok-4.6-build"
	case "grok-4.7", "grok-4.7-latest", "grok-4.7-build":
		return "grok-4.7-build"
	default:
		return ""
	}
}

// NormalizeModelVariant strips the naming-variant suffixes that make one model
// look like two: a date stamp or "-latest". It exists for query-time reporting
// only.
//
// Never wire this into upstreamModelMismatch or upstreamModelsMatchForAudit.
// usage_logs.upstream_model_mismatch is raw audit data and is billing-adjacent
// (see openai_gateway_usage.go), so its persisted meaning must not shift under
// a reporting change. TestNormalizeModelVariantDoesNotChangePersistedMismatch
// fences that.
func NormalizeModelVariant(model string) string {
	normalized := strings.ToLower(strings.TrimSpace(model))
	// Chained, not exclusive: "gpt-6-astra-latest" must lose "-latest" before
	// the date patterns get a chance to look at what is left.
	normalized = modelVariantLatestSuffix.ReplaceAllString(normalized, "")
	normalized = modelVariantISODateSuffix.ReplaceAllString(normalized, "")
	normalized = modelVariantCompactDateSuffix.ReplaceAllString(normalized, "")
	return normalized
}

// UpstreamSentModel exposes upstreamSentModel so callers outside this package
// resolve the sent model the same way the forwarding path does.
func UpstreamSentModel(requestedModel, upstreamModel string) string {
	return upstreamSentModel(requestedModel, upstreamModel)
}

// ModelDegradationSuspected reports whether a persisted mismatch is a genuine
// downgrade (gpt-6-astra answered by gpt-5.6-luna) rather than a naming variant
// of the same model (gpt-6-astra answered by gpt-6-astra-2026-03-01).
func ModelDegradationSuspected(sentModel, responseModel string) bool {
	sentModel = strings.TrimSpace(sentModel)
	responseModel = strings.TrimSpace(responseModel)
	if sentModel == "" || responseModel == "" {
		return false
	}
	// Re-applying the audit comparison here also clears rows persisted before
	// canonicalGrokBuildRuntimeModel landed, which still carry a stale
	// mismatch = true for grok-4.6 vs grok-4.6-build.
	if upstreamModelsMatchForAudit(sentModel, responseModel) {
		return false
	}
	return NormalizeModelVariant(sentModel) != NormalizeModelVariant(responseModel)
}

func upstreamSentModel(requestedModel, upstreamModel string) string {
	sentModel := strings.TrimSpace(upstreamModel)
	if sentModel == "" {
		sentModel = strings.TrimSpace(requestedModel)
	}
	return sentModel
}
