package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

type BundleTemplateSlot struct {
	SlotKey    string  `json:"slot_key"`
	Label      string  `json:"label"`
	Capability string  `json:"capability_domain"`
	Endpoint   string  `json:"endpoint_scope"`
	MatchType  string  `json:"model_match_type"`
	Pattern    string  `json:"model_pattern"`
	Priority   int     `json:"priority"`
	Optional   bool    `json:"optional"`
	Upcoming   bool    `json:"upcoming"`
	Suggested  []int64 `json:"suggested_group_ids"`
}

type BundleTemplate struct {
	Code        string               `json:"code"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Tier        string               `json:"default_tier"`
	Slots       []BundleTemplateSlot `json:"slots"`
}

type BundleCandidateGroup struct {
	ID               int64    `json:"id"`
	Name             string   `json:"name"`
	Platform         string   `json:"platform"`
	Status           string   `json:"status"`
	IsBundle         bool     `json:"is_bundle"`
	Exclusive        bool     `json:"is_exclusive"`
	SubscriptionType string   `json:"subscription_type"`
	Capabilities     []string `json:"detected_capabilities"`
}

func BundleTemplates() []BundleTemplate {
	slot := func(key, label, cap, ep string, priority int, optional, upcoming bool) BundleTemplateSlot {
		return BundleTemplateSlot{SlotKey: key, Label: label, Capability: cap, Endpoint: ep, MatchType: "any", Priority: priority, Optional: optional, Upcoming: upcoming, Suggested: []int64{}}
	}
	codex := slot("codex_director", "Codex 对话 / 导演模型", "chat", "responses", 10, false, false)
	claude := slot("claude_script", "Claude 脚本 / 分镜对话", "chat", "messages", 20, false, false)
	image := slot("image_studio", "全能生图", "image", "any", 30, false, false)
	video := slot("video_studio", "全能生视频", "video", "videos", 40, false, false)
	tts := slot("tts_voice", "AI 配音与旁白", "tts", "audio_speech", 50, false, false)
	stt := slot("stt_transcribe", "语音转写", "stt", "audio_transcriptions", 60, true, false)
	bgm := slot("bgm_music", "AI 配乐 / BGM", "bgm", "audio_music", 70, true, true)
	return []BundleTemplate{
		{"video_editing_suite", "视频创作", "对话脚本、生图、生视频与配音一站式聚合（预留 BGM）", "scenario_l2", []BundleTemplateSlot{codex, claude, image, video, tts, bgm}},
		{"media_creation_suite", "多模态媒体", "生图、生视频与配音聚合（预留 BGM）", "scenario_l2", []BundleTemplateSlot{image, video, tts, bgm}},
		{"coding_all_in_one", "全能对话", "聚合 Codex Responses 与 Claude Messages 对话编程", "domain_l1", []BundleTemplateSlot{codex, claude}},
		{"audio_studio_suite", "语音音频", "语音合成与语音转写聚合（预留 BGM）", "domain_l1", []BundleTemplateSlot{tts, stt, bgm}},
	}
}

// BundleTemplateRoutes assigns only unambiguous recommendations. A draft
// retains the selected template code so the admin can fill unresolved slots.
func BundleTemplateRoutes(t BundleTemplate) ([]BundleRoute, bool) {
	out := []BundleRoute{}
	complete := true
	for _, slot := range t.Slots {
		if slot.Upcoming {
			continue
		}
		if len(slot.Suggested) != 1 {
			if !slot.Optional {
				complete = false
			}
			continue
		}
		out = append(out, BundleRoute{SlotKey: slot.SlotKey, Capability: slot.Capability, Endpoint: slot.Endpoint, MatchType: slot.MatchType, Pattern: slot.Pattern, TargetID: slot.Suggested[0], Priority: slot.Priority, Enabled: true})
	}
	return out, complete
}

func IsBundleTemplate(code string) bool {
	for _, t := range BundleTemplates() {
		if t.Code == code {
			return true
		}
	}
	return false
}

func BundleGroupSupports(g *Group, ep BundleEndpoint) bool {
	if g == nil || !g.IsActive() || g.IsSubscriptionType() {
		return false
	}
	compatible := domain.UsesOpenAIGateway(g.Platform)
	composite := g.Platform == PlatformComposite
	switch ep.Scope {
	case "responses", "embeddings":
		return (compatible || composite) && !isVideoStudioModelOnly(g)
	case "chat_completions":
		return (compatible || composite || g.Platform == PlatformAnthropic) && !isVideoStudioModelOnly(g)
	case "messages":
		return (g.Platform == PlatformAnthropic || g.Platform == PlatformAntigravity || g.Platform == PlatformGemini || compatible && g.AllowMessagesDispatch || composite) && !isVideoStudioModelOnly(g)
	case "gemini":
		return g.Platform == PlatformGemini || g.Platform == PlatformAntigravity || composite
	case "images_realtime":
		return GroupAllowsImageGeneration(g) && (g.Platform == PlatformOpenAI || g.Platform == PlatformGrok || composite) && !isVideoStudioModelOnly(g)
	case "images_batch":
		return g.AllowBatchImageGeneration && (g.Platform == PlatformOpenAI || g.Platform == PlatformGemini) && !isVideoStudioModelOnly(g)
	case "videos":
		return g.Platform == PlatformGrok || composite || IsUnifiedVideoGroup(g) || IsGoodPutVideoGroup(g) || IsHiAPIVideoGroup(g) || IsKlingVideoGroup(g) || IsGoodPutWanVideoGroup(g) || isVideoStudioModelOnly(g)
	case "audio_speech":
		return compatible || composite || g.Platform == PlatformGemini
	case "audio_transcriptions":
		return g.Platform == PlatformGrok
	}
	return false
}

func RecommendBundleTemplates(groups []Group, bundles map[int64]*VirtualBundle, models map[int64]map[string][]string) ([]BundleTemplate, []BundleCandidateGroup) {
	templates := BundleTemplates()
	candidates := []BundleCandidateGroup{}
	for _, g := range groups {
		if bundles[g.ID] != nil || !g.IsActive() || g.IsSubscriptionType() {
			continue
		}
		detected := []string{}
		for _, cap := range bundleCapabilities {
			for scope, ep := range bundleEndpoints {
				if ep.Capability == cap && len(models[g.ID][scope]) > 0 {
					detected = append(detected, cap)
					break
				}
			}
		}
		candidates = append(candidates, BundleCandidateGroup{ID: g.ID, Name: g.Name, Platform: g.Platform, Status: g.Status, Exclusive: g.IsExclusive, SubscriptionType: g.SubscriptionType, Capabilities: detected})
		for _, t := range templates {
			for i := range t.Slots {
				slot := &t.Slots[i]
				if slot.Upcoming {
					continue
				}
				for scope, ep := range bundleEndpoints {
					if ep.Capability == slot.Capability && (slot.Endpoint == "any" || slot.Endpoint == scope) && len(models[g.ID][scope]) > 0 {
						slot.Suggested = append(slot.Suggested, g.ID)
						break
					}
				}
			}
		}
	}
	return templates, candidates
}

type BundleModelSource func(ctx context.Context, group *Group, endpoint BundleEndpoint) ([]string, error)

// VirtualBundleModels reads current account mappings and explicit dispatch routes.
// In contrast to normal /models, an empty source stays empty.
func (s *GatewayService) VirtualBundleModels(ctx context.Context, group *Group, ep BundleEndpoint) ([]string, error) {
	if !BundleGroupSupports(group, ep) {
		return nil, nil
	}
	accounts, err := s.listModelCatalogAccounts(ctx, &group.ID)
	if err != nil {
		return nil, err
	}
	result := []string{}
	for i := range accounts {
		a := &accounts[i]
		if group.Platform != PlatformComposite && !domain.IsGroupAccountPlatformCompatible(group.Platform, a.Platform) && !mixedListingAccountAllowed(group.Platform, a) {
			continue
		}
		if ep.Scope == "audio_transcriptions" && a.IsGrok() && a.IsModelSupported(GrokVoiceSchedulingModel) {
			result = append(result, GrokTranscriptionModel)
		}
		// credentials.model_mapping is explicit inventory. GetModelMapping can
		// return the static provider fallback for an unmapped account.
		mapping := stringMappingFromRaw(a.Credentials["model_mapping"])
		for model, target := range mapping {
			if !strings.ContainsAny(model, "*?") && strings.TrimSpace(target) != "" && (bundleModelSupports(ep, model) || bundleModelSupports(ep, target)) && bundleInventoryAccountSupports(a, ep, target) {
				result = append(result, model)
			}
		}
		if a.IsOllamaCloud() && (ep.Scope == "chat_completions" || ep.Scope == "responses") && bundleInventoryAccountSupports(a, ep, "") {
			result = append(result, ollamaCloudOutboundModelNames(a)...)
		}
		for _, model := range group.ModelAllowlist.Models {
			if IsCCVideoModel(model) && ep.Scope == "videos" {
				if bundleInventoryAccountSupports(a, ep, model) {
					result = append(result, model)
				}
				continue
			}
			// An explicit leaf listing can make an otherwise unenumerable account
			// visible, but only when a schedulable account accepts that model.
			if !strings.ContainsAny(model, "*?") && bundleModelSupports(ep, model) && a.IsModelSupported(model) && bundleInventoryAccountSupports(a, ep, a.GetMappedModel(model)) {
				result = append(result, model)
			}
		}
	}
	if group.Platform == PlatformComposite && ep.Capability == "chat" && s.compositeResolver != nil {
		aliases, err := s.GetCompositeRouteModels(ctx, &group.ID, ep.Scope, true)
		if err != nil {
			return nil, err
		}
		for _, alias := range aliases {
			d, err := s.compositeResolver.Resolve(ctx, group.ID, alias, ep.Scope)
			if err != nil {
				return nil, err
			}
			if d.UpstreamModel == "" || !bundleModelSupports(ep, d.UpstreamModel) {
				continue
			}
			for i := range accounts {
				a := &accounts[i]
				if domain.IsGroupAccountPlatformCompatible(d.TargetPlatform, a.Platform) && a.IsModelSupported(d.UpstreamModel) && bundleInventoryAccountSupports(a, ep, a.GetMappedModel(d.UpstreamModel)) {
					result = append(result, alias)
					break
				}
			}
		}
	}
	return dedupeAndSortModelIDs(result), nil
}

func bundleInventoryAccountSupports(a *Account, ep BundleEndpoint, model string) bool {
	switch ep.Scope {
	case "chat_completions", "responses", "messages":
		if a.IsOpenAICompatible() {
			return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions)
		}
		return true
	case "embeddings":
		return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityEmbeddings)
	case "gemini":
		return a.Platform == PlatformGemini || a.Platform == PlatformAntigravity && isAntigravityGeminiModel(model)
	case "images_batch":
		platform, supported := batchImageModelPlatform(model)
		return supported && platform == a.Platform && a.Type == AccountTypeAPIKey
	case "videos":
		switch {
		case IsCCVideoModel(model):
			return a.supportsCCVideo() && slices.ContainsFunc(ccSKUs[model], func(o ccSKU) bool { return a.ccAllows(o.ID) })
		case IsGoodPutVideoModel(model):
			return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo) || a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityHiAPIVideo) || a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityWorkBuddyVideo)
		case model == KlingVideoModel:
			return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityWorkBuddyVideo)
		case model == MuseVideoModel:
			return a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityMuseVideo)
		case a.IsGrok():
			eligible, _ := a.GrokMediaGenerationEligibility()
			return eligible
		}
	case "audio_speech":
		if IsDashScopeQwenTTSModel(model) {
			return IsDashScopeTTSAccount(a, model)
		}
	}
	return true
}

func bundleModelSupports(ep BundleEndpoint, model string) bool {
	id := strings.ToLower(model)
	video := videoStudioModelFamily(id) != "" || strings.Contains(id, "imagine-video")
	image := !video && (IsBatchImageModel(id) || IsGPTImageGenerationModel(id) || strings.Contains(id, "imagine-image") || strings.Contains(id, "image-generation"))
	tts := IsDashScopeQwenTTSModel(id) || strings.Contains(id, "-tts") || strings.HasPrefix(id, "tts-") || strings.Contains(id, "-speech")
	stt := id == GrokTranscriptionModel || strings.Contains(id, "whisper") || strings.Contains(id, "transcrib") || strings.Contains(id, "-stt")
	embedding := strings.Contains(id, "embedding")
	switch ep.Capability {
	case "video":
		return video
	case "image":
		return image
	case "tts":
		return tts
	case "stt":
		return stt
	case "chat":
		if ep.Scope == "embeddings" {
			return embedding
		}
		return !video && !image && !tts && !stt && !embedding
	}
	return false
}

var bundleStandardPaths = map[string]string{
	"chat_completions": "/v1/chat/completions", "responses": "/v1/responses", "messages": "/v1/messages", "embeddings": "/v1/embeddings", "gemini": "/v1beta/models",
	"images_realtime": "/v1/images/generations", "images_batch": "/v1/images/batches", "videos": "/v1/videos", "audio_speech": "/v1/audio/speech", "audio_transcriptions": "/v1/stt",
}

func (g BundleGraph) Catalog(ctx context.Context, entry int64, key *APIKey, scopes []string, policy MediaStudioPolicy, useDraft, explain bool, source BundleModelSource) ([]BundleCatalogModel, error) {
	out := []BundleCatalogModel{}
	if source == nil {
		return out, nil
	}
	byID := map[string]*BundleCatalogModel{}
	for _, ep := range bundleEndpoints {
		if len(scopes) > 0 && !slices.Contains(scopes, ep.Capability) || key != nil && key.IsTeamCredential() && ep.Async {
			continue
		}
		candidateIDs := map[string]bool{}
		for id, group := range g.Groups {
			if g.Bundles[id] != nil || !BundleGroupSupports(group, ep) {
				continue
			}
			models, err := source(ctx, group, ep)
			if err != nil {
				return nil, err
			}
			for _, id := range models {
				candidateIDs[id] = true
			}
		}
		for id := range candidateIDs {
			if !BundleAllowsModel(key, policy, ep, id) {
				continue
			}
			// Resolve first, then verify the winning leaf supplies this model. Do
			// not advertise a lower-priority leaf shadowed by an active winner.
			d, err := g.Resolve(entry, ep, id, useDraft, explain, key != nil && key.IsTeamCredential(), 0, nil)
			if err != nil {
				continue
			}
			models, err := source(ctx, d.Leaf, ep)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(models, id) {
				continue
			}
			m := byID[id]
			if m == nil {
				m = &BundleCatalogModel{ID: id, Object: "model", OwnedBy: "sub2api"}
				byID[id] = m
			}
			m.Capabilities = append(m.Capabilities, ep.Capability)
			m.Protocols = append(m.Protocols, ep.Scope)
			m.Endpoints = append(m.Endpoints, bundleStandardPaths[ep.Scope])
			mod := ep.Capability
			switch mod {
			case "chat":
				mod = "text"
			case "tts", "stt":
				mod = "audio"
			}
			m.Modalities = append(m.Modalities, mod)
		}
	}
	for _, m := range byID {
		for _, values := range []*[]string{&m.Capabilities, &m.Protocols, &m.Endpoints, &m.Modalities} {
			slices.Sort(*values)
			*values = slices.Compact(*values)
		}
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b BundleCatalogModel) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

func BundleAllowsModel(key *APIKey, policy MediaStudioPolicy, ep BundleEndpoint, model string) bool {
	if key != nil && model != "" && !key.AllowsTeamModel(model) {
		return false
	}
	if key.IsTeamCredential() && ep.Scope == "images_realtime" && (model == MuseImageModel || IsBatchImageBridgeOrCrossPlatformModel(model) && !IsGeminiImageModel(model)) {
		return false
	}
	switch ep.Capability {
	case "image", "video":
		return !policy.Model(MediaStudioKind(ep.Capability), model).Disabled
	}
	return true
}

func (g BundleGraph) RevisionDigest() string {
	// Exclude draft edits, but bind directory validators to every reachable
	// published child, group ACL and active state.
	type published struct {
		State     string
		Revision  int64
		Routes    []BundleRoute
		AllowTeam bool
	}
	bs := map[int64]published{}
	for id, b := range g.Bundles {
		bs[id] = published{b.State, b.Revision, b.Published, b.AllowTeam}
	}
	type groupPolicy struct {
		Status, Platform, Subscription string
		Image, BatchImage, Messages    bool
		Allowlist                      GroupModelAllowlist
	}
	gs := map[int64]groupPolicy{}
	for id, group := range g.Groups {
		gs[id] = groupPolicy{group.Status, group.Platform, group.SubscriptionType, group.AllowImageGeneration, group.AllowBatchImageGeneration, group.AllowMessagesDispatch, group.ModelAllowlist}
	}
	data, _ := json.Marshal([]any{g.Enabled, g.MaxDepth, bs, gs})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func BundleCapabilityDirectory(models []BundleCatalogModel) []map[string]any {
	out := []map[string]any{}
	for _, cap := range bundleCapabilities {
		ids, paths := []string{}, []string{}
		for _, m := range models {
			if !slices.Contains(m.Capabilities, cap) {
				continue
			}
			ids = append(ids, m.ID)
			for _, scope := range m.Protocols {
				if bundleEndpoints[scope].Capability == cap {
					paths = append(paths, bundleStandardPaths[scope])
				}
			}
		}
		if len(ids) > 0 {
			slices.Sort(paths)
			out = append(out, map[string]any{"capability": cap, "models": ids, "endpoints": slices.Compact(paths)})
		}
	}
	return out
}
