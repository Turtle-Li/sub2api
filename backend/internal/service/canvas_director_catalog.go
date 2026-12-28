package service

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

const CanvasDirectorMaxGenerations = 2

// CanvasDirectorModelGeneration represents a parsed major.minor release generation.
type CanvasDirectorModelGeneration struct {
	Major int
	Minor int
}

func compareCanvasDirectorGenerationDesc(a, b CanvasDirectorModelGeneration) int {
	if c := cmp.Compare(b.Major, a.Major); c != 0 {
		return c
	}
	return cmp.Compare(b.Minor, a.Minor)
}

type canvasDirectorModelInfo struct {
	family         string
	familyPriority int
	generation     CanvasDirectorModelGeneration
	variantRank    int
	normalized     string
}

// CanvasDirectorCatalogGroupRef is a minimal projection used to filter and sort
// AI Director groups consistently across the user catalog and admin directory.
type CanvasDirectorCatalogGroupRef struct {
	GroupID        int64
	Name           string
	Platform       string
	RateMultiplier float64
	Models         []string
}

// CanvasDirectorCatalogGroupSelection describes the kept groups (in display
// order) and the kept model indices (in display order) for each group.
type CanvasDirectorCatalogGroupSelection struct {
	GroupIndex   int
	ModelIndices []int
}

// SelectCanvasDirectorLatestModels narrows eligible pay-as-you-go text models
// for the Creative Canvas AI Director to the latest two generations per model
// family, folds redundant dated/tiered aliases when a clean base model exists
// in the same group, and sorts GPT/OpenAI groups and latest models to the top.
func SelectCanvasDirectorLatestModels(groups []CanvasDirectorCatalogGroupRef) []CanvasDirectorCatalogGroupSelection {
	if len(groups) == 0 {
		return nil
	}

	type candidate struct {
		modelIndex int
		name       string
		info       canvasDirectorModelInfo
	}

	// Pass 1: per-group noise filtering and redundant alias/snapshot folding.
	groupCandidates := make([][]candidate, len(groups))
	familyGens := make(map[string]map[CanvasDirectorModelGeneration]struct{})

	for gi, g := range groups {
		if len(g.Models) == 0 {
			continue
		}
		// Build set of non-noise normalized model names in this group so we only
		// fold dated/preview/tiered variants when the clean base model also exists.
		presentBase := make(map[string]struct{}, len(g.Models))
		nonNoise := make([]int, 0, len(g.Models))
		for mi, raw := range g.Models {
			norm := normalizeCanvasDirectorModelName(raw)
			if norm == "" || isCanvasDirectorNoiseModel(norm) {
				continue
			}
			presentBase[norm] = struct{}{}
			nonNoise = append(nonNoise, mi)
		}

		cands := make([]candidate, 0, len(nonNoise))
		for _, mi := range nonNoise {
			raw := g.Models[mi]
			norm := normalizeCanvasDirectorModelName(raw)
			if hasCleanerCanvasDirectorSibling(norm, presentBase) {
				continue
			}
			info := parseCanvasDirectorModelInfo(raw, g.Platform)
			cands = append(cands, candidate{
				modelIndex: mi,
				name:       raw,
				info:       info,
			})
			gens := familyGens[info.family]
			if gens == nil {
				gens = make(map[CanvasDirectorModelGeneration]struct{})
				familyGens[info.family] = gens
			}
			gens[info.generation] = struct{}{}
		}
		groupCandidates[gi] = cands
	}

	// Pass 2: for each family, retain at most the top CanvasDirectorMaxGenerations
	// distinct generations across the visible catalog.
	allowedGens := make(map[string]map[CanvasDirectorModelGeneration]struct{}, len(familyGens))
	for fam, genSet := range familyGens {
		list := make([]CanvasDirectorModelGeneration, 0, len(genSet))
		for gen := range genSet {
			list = append(list, gen)
		}
		slices.SortFunc(list, compareCanvasDirectorGenerationDesc)
		limit := min(len(list), CanvasDirectorMaxGenerations)
		keep := make(map[CanvasDirectorModelGeneration]struct{}, limit)
		for _, gen := range list[:limit] {
			keep[gen] = struct{}{}
		}
		allowedGens[fam] = keep
	}

	// Pass 3: filter each group's models to allowed generations and sort models.
	type rankedGroup struct {
		groupIndex       int
		groupPriority    int
		hasGPT           bool
		bestGen          CanvasDirectorModelGeneration
		rateMultiplier   float64
		nameLower        string
		groupID          int64
		keptModelIndices []int
	}

	ranked := make([]rankedGroup, 0, len(groups))
	for gi, g := range groups {
		cands := groupCandidates[gi]
		if len(cands) == 0 {
			continue
		}
		kept := make([]candidate, 0, len(cands))
		hasGPT := false
		for _, c := range cands {
			if _, ok := allowedGens[c.info.family][c.info.generation]; !ok {
				continue
			}
			if c.info.family == "gpt" {
				hasGPT = true
			}
			kept = append(kept, c)
		}
		if len(kept) == 0 {
			continue
		}

		slices.SortFunc(kept, func(a, b candidate) int {
			if c := cmp.Compare(a.info.familyPriority, b.info.familyPriority); c != 0 {
				return c
			}
			if c := compareCanvasDirectorGenerationDesc(a.info.generation, b.info.generation); c != 0 {
				return c
			}
			if c := cmp.Compare(a.info.variantRank, b.info.variantRank); c != 0 {
				return c
			}
			if c := strings.Compare(a.info.normalized, b.info.normalized); c != 0 {
				return c
			}
			return cmp.Compare(a.modelIndex, b.modelIndex)
		})

		indices := make([]int, len(kept))
		for i, c := range kept {
			indices[i] = c.modelIndex
		}
		ranked = append(ranked, rankedGroup{
			groupIndex:       gi,
			groupPriority:    canvasDirectorGroupPriority(g.Platform, hasGPT, kept[0].info.familyPriority),
			hasGPT:           hasGPT,
			bestGen:          kept[0].info.generation,
			rateMultiplier:   g.RateMultiplier,
			nameLower:        strings.ToLower(strings.TrimSpace(g.Name)),
			groupID:          g.GroupID,
			keptModelIndices: indices,
		})
	}

	// Pass 4: sort groups so GPT/OpenAI is always at the top.
	slices.SortFunc(ranked, func(a, b rankedGroup) int {
		if c := cmp.Compare(a.groupPriority, b.groupPriority); c != 0 {
			return c
		}
		if c := compareCanvasDirectorGenerationDesc(a.bestGen, b.bestGen); c != 0 {
			return c
		}
		if c := cmp.Compare(a.rateMultiplier, b.rateMultiplier); c != 0 {
			return c
		}
		if c := strings.Compare(a.nameLower, b.nameLower); c != 0 {
			return c
		}
		if c := cmp.Compare(a.groupID, b.groupID); c != 0 {
			return c
		}
		return cmp.Compare(a.groupIndex, b.groupIndex)
	})

	out := make([]CanvasDirectorCatalogGroupSelection, len(ranked))
	for i, r := range ranked {
		out[i] = CanvasDirectorCatalogGroupSelection{
			GroupIndex:   r.groupIndex,
			ModelIndices: r.keptModelIndices,
		}
	}
	return out
}

// SortPlaygroundModelsLatestFirst returns model indices ordered with each
// channel's latest flagship generation first (e.g. gpt-6.3-astra before
// gpt-5.4, gemini-4-neon before gemini-3.1-pro, claude-sonnet-5-6
// before claude-sonnet-4-6) while retaining every model in the slice.
func SortPlaygroundModelsLatestFirst(platform string, names []string) []int {
	if len(names) <= 1 {
		out := make([]int, len(names))
		for i := range names {
			out[i] = i
		}
		return out
	}

	presentBase := make(map[string]struct{}, len(names))
	for _, raw := range names {
		if norm := normalizeCanvasDirectorModelName(raw); norm != "" {
			presentBase[norm] = struct{}{}
		}
	}

	type entry struct {
		idx       int
		info      canvasDirectorModelInfo
		noise     bool
		isAlias   bool
	}
	entries := make([]entry, len(names))
	for i, raw := range names {
		norm := normalizeCanvasDirectorModelName(raw)
		entries[i] = entry{
			idx:     i,
			info:    parseCanvasDirectorModelInfo(raw, platform),
			noise:   isCanvasDirectorNoiseModel(norm),
			isAlias: hasCleanerCanvasDirectorSibling(norm, presentBase),
		}
	}

	slices.SortFunc(entries, func(a, b entry) int {
		if a.noise != b.noise {
			if !a.noise {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.info.familyPriority, b.info.familyPriority); c != 0 {
			return c
		}
		if c := compareCanvasDirectorGenerationDesc(a.info.generation, b.info.generation); c != 0 {
			return c
		}
		if a.isAlias != b.isAlias {
			if !a.isAlias {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.info.variantRank, b.info.variantRank); c != 0 {
			return c
		}
		if c := strings.Compare(a.info.normalized, b.info.normalized); c != 0 {
			return c
		}
		return cmp.Compare(a.idx, b.idx)
	})

	out := make([]int, len(entries))
	for i, e := range entries {
		out[i] = e.idx
	}
	return out
}

func canvasDirectorGroupPriority(platform string, hasGPT bool, topModelFamilyPriority int) int {
	p := strings.ToLower(strings.TrimSpace(platform))
	switch {
	case p == PlatformOpenAI && hasGPT:
		return 0
	case hasGPT:
		// Composite or other groups containing GPT models sit right below dedicated OpenAI GPT groups.
		return 1
	case p == PlatformOpenAI:
		return 2
	case p == PlatformAnthropic:
		return 10
	case p == PlatformGemini:
		return 20
	case p == PlatformAntigravity:
		return 25
	case p == PlatformGrok:
		return 30
	case p == PlatformDeepseek:
		return 40
	case p == PlatformZhipu:
		return 50
	case p == PlatformKimi:
		return 60
	case p == PlatformMiniMax:
		return 70
	default:
		return 80 + topModelFamilyPriority
	}
}

func normalizeCanvasDirectorModelName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "models/")
	if slash := strings.LastIndexByte(s, '/'); slash >= 0 {
		s = strings.TrimSpace(s[slash+1:])
	}
	return s
}

func isCanvasDirectorNoiseModel(norm string) bool {
	if norm == "" || norm == "codex-auto-review" {
		return true
	}
	if strings.Contains(norm, "deep-research") ||
		strings.Contains(norm, "computer-use") ||
		strings.Contains(norm, "search-api") ||
		strings.Contains(norm, "search-preview") ||
		strings.Contains(norm, "vision-exp") ||
		strings.Contains(norm, "codex-spark") ||
		strings.Contains(norm, "codexspark") ||
		strings.Contains(norm, "cyber-permissive") {
		return true
	}
	for _, tok := range strings.FieldsFunc(norm, func(r rune) bool {
		return r == '-' || r == '_' || r == ':' || r == '.'
	}) {
		switch tok {
		case "instruct", "diarize", "cyber", "permissive":
			return true
		}
	}
	return false
}

// hasCleanerCanvasDirectorSibling returns true when norm is a dated snapshot,
// preview/latest alias, or effort-tiered variant whose clean base model is
// already present in the same group.
func hasCleanerCanvasDirectorSibling(norm string, present map[string]struct{}) bool {
	if len(present) <= 1 {
		return false
	}
	for _, base := range canvasDirectorCleanBaseCandidates(norm) {
		if base != "" && base != norm {
			if _, ok := present[base]; ok {
				return true
			}
		}
	}
	return false
}

func canvasDirectorCleanBaseCandidates(norm string) []string {
	var out []string
	cur := norm
	for range 3 {
		next := stripOneCanvasDirectorVariantSuffix(cur)
		if next == "" || next == cur {
			break
		}
		out = append(out, next)
		cur = next
	}
	return out
}

func stripOneCanvasDirectorVariantSuffix(s string) string {
	// Vertex / Bedrock version marker: -v1:0 or -v1
	for _, suffix := range []string{"-v1:0", "-v1"} {
		if trimmed, ok := strings.CutSuffix(s, suffix); ok && trimmed != "" {
			return trimmed
		}
	}
	// ISO date suffix: -YYYY-MM-DD (11 bytes)
	if len(s) > 11 && s[len(s)-11] == '-' && s[len(s)-6] == '-' && s[len(s)-3] == '-' &&
		allASCIIExactDigits(s[len(s)-10:len(s)-6]) &&
		allASCIIExactDigits(s[len(s)-5:len(s)-3]) &&
		allASCIIExactDigits(s[len(s)-2:]) {
		return s[:len(s)-11]
	}
	// Compact 8-digit date suffix: -YYYYMMDD
	if len(s) > 9 && s[len(s)-9] == '-' && allASCIIExactDigits(s[len(s)-8:]) {
		return s[:len(s)-9]
	}
	// Short 4-digit MMDD or 3-digit revision suffix: -0813, -0309, -001
	if len(s) > 5 && s[len(s)-5] == '-' && allASCIIExactDigits(s[len(s)-4:]) {
		return s[:len(s)-5]
	}
	if len(s) > 4 && s[len(s)-4] == '-' && allASCIIExactDigits(s[len(s)-3:]) {
		return s[:len(s)-4]
	}
	for _, suffix := range []string{
		"-preview-customtools",
		"-customtools",
		"-chat-latest",
		"-latest",
		"-preview",
		"-tiered",
		"-thinking",
		"-xhigh",
		"-high",
		"-medium",
		"-low",
		"-none",
	} {
		if trimmed, ok := strings.CutSuffix(s, suffix); ok && trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func allASCIIExactDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseCanvasDirectorModelInfo(raw, groupPlatform string) canvasDirectorModelInfo {
	norm := normalizeCanvasDirectorModelName(raw)
	platform := strings.ToLower(strings.TrimSpace(groupPlatform))

	// 1. GPT / OpenAI flagship family (highest priority: 0)
	if strings.HasPrefix(norm, "gpt-") && !strings.HasPrefix(norm, "gpt-oss") {
		if gen, ok := parseVersionAfterPrefix(norm, "gpt-"); ok {
			return canvasDirectorModelInfo{
				family:         "gpt",
				familyPriority: 0,
				generation:     gen,
				variantRank:    gptVariantRank(norm),
				normalized:     norm,
			}
		}
	}
	// Legacy OpenAI o1/o3/o4 reasoning models belong to the GPT family as older
	// generations below GPT-5 so they automatically retire when GPT-5+/6+ exists.
	if oVer, ok := parseOpenAIOSeries(norm); ok {
		return canvasDirectorModelInfo{
			family:         "gpt",
			familyPriority: 0,
			generation:     CanvasDirectorModelGeneration{Major: 4, Minor: 5 + oVer},
			variantRank:    60,
			normalized:     norm,
		}
	}

	// 2. Claude family (priority: 1)
	if strings.HasPrefix(norm, "claude-") {
		gen := parseClaudeGeneration(norm)
		return canvasDirectorModelInfo{
			family:         "claude",
			familyPriority: 1,
			generation:     gen,
			variantRank:    claudeVariantRank(norm),
			normalized:     norm,
		}
	}

	// 3. Gemini family (priority: 2)
	if strings.HasPrefix(norm, "gemini-") {
		gen, _ := parseVersionAfterPrefix(norm, "gemini-")
		return canvasDirectorModelInfo{
			family:         "gemini",
			familyPriority: 2,
			generation:     gen,
			variantRank:    geminiVariantRank(norm),
			normalized:     norm,
		}
	}

	// 4. Grok family (priority: 3)
	if norm == "grok" || strings.HasPrefix(norm, "grok-") {
		gen, _ := parseGrokGeneration(norm)
		return canvasDirectorModelInfo{
			family:         "grok",
			familyPriority: 3,
			generation:     gen,
			variantRank:    grokVariantRank(norm),
			normalized:     norm,
		}
	}

	// 5. DeepSeek family (priority: 4)
	if strings.HasPrefix(norm, "deepseek-") || norm == "deepseek" {
		gen := parseDeepSeekGeneration(norm)
		return canvasDirectorModelInfo{
			family:         "deepseek",
			familyPriority: 4,
			generation:     gen,
			variantRank:    deepseekVariantRank(norm),
			normalized:     norm,
		}
	}

	// 6. GLM family (priority: 5)
	if strings.HasPrefix(norm, "glm-") {
		gen, _ := parseVersionAfterPrefix(norm, "glm-")
		return canvasDirectorModelInfo{
			family:         "glm",
			familyPriority: 5,
			generation:     gen,
			variantRank:    genericVariantRank(norm),
			normalized:     norm,
		}
	}

	// 7. Kimi family (priority: 6)
	if strings.HasPrefix(norm, "kimi-") || (strings.HasPrefix(norm, "k") && len(norm) >= 2 && norm[1] >= '0' && norm[1] <= '9') {
		gen := parseKimiGeneration(norm)
		return canvasDirectorModelInfo{
			family:         "kimi",
			familyPriority: 6,
			generation:     gen,
			variantRank:    genericVariantRank(norm),
			normalized:     norm,
		}
	}

	// 8. MiniMax family (priority: 7)
	if strings.HasPrefix(norm, "minimax-") || (platform == PlatformMiniMax && strings.HasPrefix(norm, "m") && len(norm) >= 2 && norm[1] >= '0' && norm[1] <= '9') {
		gen := parseMiniMaxGeneration(norm)
		return canvasDirectorModelInfo{
			family:         "minimax",
			familyPriority: 7,
			generation:     gen,
			variantRank:    genericVariantRank(norm),
			normalized:     norm,
		}
	}

	// 9. Qwen family (priority: 8)
	if strings.HasPrefix(norm, "qwen") {
		rest := strings.TrimPrefix(norm, "qwen")
		rest = strings.TrimPrefix(rest, "-")
		gen, _ := parseLeadingVersion(rest)
		return canvasDirectorModelInfo{
			family:         "qwen",
			familyPriority: 8,
			generation:     gen,
			variantRank:    genericVariantRank(norm),
			normalized:     norm,
		}
	}

	// 10. Generic fallback for any other model family (e.g. llama-4, mistral-3, custom models).
	fam, gen := parseGenericFamilyAndVersion(norm, platform)
	return canvasDirectorModelInfo{
		family:         fam,
		familyPriority: 9,
		generation:     gen,
		variantRank:    genericVariantRank(norm),
		normalized:     norm,
	}
}

func parseOpenAIOSeries(norm string) (int, bool) {
	if len(norm) < 2 || norm[0] != 'o' {
		return 0, false
	}
	if norm[1] != '1' && norm[1] != '3' && norm[1] != '4' {
		return 0, false
	}
	if len(norm) > 2 && norm[2] != '-' && norm[2] != '.' {
		return 0, false
	}
	return int(norm[1] - '0'), true
}

func parseVersionAfterPrefix(norm, prefix string) (CanvasDirectorModelGeneration, bool) {
	rest, ok := strings.CutPrefix(norm, prefix)
	if !ok {
		return CanvasDirectorModelGeneration{}, false
	}
	return parseLeadingVersion(rest)
}

// parseLeadingVersion extracts a major and optional 1-2 digit minor version
// from the beginning of s (e.g. "6.2-sol", "5-5", "4o-mini", "3.8-flash",
// "4-32b" -> 4.0 because "32b" is followed by a letter, "4-20250514" -> 4.0
// because 8 digits is a date).
func parseLeadingVersion(s string) (CanvasDirectorModelGeneration, bool) {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return CanvasDirectorModelGeneration{}, false
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	// Reject 4+ digit leading tokens (dates / parameter counts).
	if i == 0 || i > 2 {
		return CanvasDirectorModelGeneration{}, false
	}
	major, err := strconv.Atoi(s[:i])
	if err != nil {
		return CanvasDirectorModelGeneration{}, false
	}
	gen := CanvasDirectorModelGeneration{Major: major}
	if i >= len(s) {
		return gen, true
	}
	sep := s[i]
	if sep != '.' && sep != '-' {
		return gen, true
	}
	j := i + 1
	k := j
	for k < len(s) && s[k] >= '0' && s[k] <= '9' {
		k++
	}
	// Minor version must be 1-2 digits and NOT immediately followed by a letter
	// (e.g., "32b", "128k", "256k") so parameter/context sizes are not misread.
	if k > j && k-j <= 2 && (k == len(s) || s[k] == '-' || s[k] == '_' || s[k] == '.' || s[k] == ':') {
		if minor, err := strconv.Atoi(s[j:k]); err == nil {
			gen.Minor = minor
		}
	}
	return gen, true
}

func parseClaudeGeneration(norm string) CanvasDirectorModelGeneration {
	rest := strings.TrimPrefix(norm, "claude-")
	// Format 1: claude-{tier}-{major}[.-{minor}] (e.g. claude-opus-5-5, claude-fable-5-2, claude-opus-4-20250514)
	for _, tier := range []string{"opus-", "sonnet-", "haiku-", "fable-", "mythos-"} {
		if afterTier, ok := strings.CutPrefix(rest, tier); ok {
			if gen, ok := parseLeadingVersion(afterTier); ok {
				return gen
			}
		}
	}
	// Format 2: claude-{major}[.-{minor}]-{tier} (e.g. claude-4-opus-20250514, claude-3-7-sonnet)
	if gen, ok := parseLeadingVersion(rest); ok {
		return gen
	}
	return CanvasDirectorModelGeneration{}
}

func parseGrokGeneration(norm string) (CanvasDirectorModelGeneration, bool) {
	rest, ok := strings.CutPrefix(norm, "grok-")
	if !ok {
		return CanvasDirectorModelGeneration{}, false
	}
	gen, ok := parseLeadingVersion(rest)
	if !ok {
		return CanvasDirectorModelGeneration{}, false
	}
	// xAI's grok-4.20 represents 4.2 (older than 4.3/4.5/4.6/4.7), not minor 20.
	if gen.Major == 4 && gen.Minor == 20 {
		gen.Minor = 2
	}
	return gen, true
}

func parseDeepSeekGeneration(norm string) CanvasDirectorModelGeneration {
	rest := strings.TrimPrefix(norm, "deepseek-")
	if strings.HasPrefix(rest, "v") {
		if gen, ok := parseLeadingVersion(strings.TrimPrefix(rest, "v")); ok {
			return gen
		}
	}
	if strings.HasPrefix(rest, "r") {
		if gen, ok := parseLeadingVersion(strings.TrimPrefix(rest, "r")); ok {
			return gen
		}
	}
	if gen, ok := parseLeadingVersion(rest); ok {
		return gen
	}
	return CanvasDirectorModelGeneration{}
}

func parseKimiGeneration(norm string) CanvasDirectorModelGeneration {
	rest := strings.TrimPrefix(norm, "kimi-")
	if strings.HasPrefix(rest, "k") {
		if gen, ok := parseLeadingVersion(strings.TrimPrefix(rest, "k")); ok {
			return gen
		}
	}
	if gen, ok := parseLeadingVersion(rest); ok {
		return gen
	}
	return CanvasDirectorModelGeneration{}
}

func parseMiniMaxGeneration(norm string) CanvasDirectorModelGeneration {
	rest := strings.TrimPrefix(norm, "minimax-")
	if strings.HasPrefix(rest, "m") {
		if gen, ok := parseLeadingVersion(strings.TrimPrefix(rest, "m")); ok {
			return gen
		}
	}
	if gen, ok := parseLeadingVersion(rest); ok {
		return gen
	}
	return CanvasDirectorModelGeneration{}
}

func parseGenericFamilyAndVersion(norm, platform string) (string, CanvasDirectorModelGeneration) {
	// Find first "-<digit>" or "-v<digit>" or trailing digit right after letters (e.g. llama-4, mistral-3.2).
	for i := 1; i < len(norm); i++ {
		if norm[i-1] == '-' {
			sub := norm[i:]
			if strings.HasPrefix(sub, "v") && len(sub) > 1 && sub[1] >= '0' && sub[1] <= '9' {
				if gen, ok := parseLeadingVersion(sub[1:]); ok {
					return norm[:i-1], gen
				}
			}
			if sub[0] >= '0' && sub[0] <= '9' {
				if gen, ok := parseLeadingVersion(sub); ok {
					return norm[:i-1], gen
				}
			}
		}
	}
	if platform != "" {
		return "other:" + platform + ":" + norm, CanvasDirectorModelGeneration{}
	}
	return "other:" + norm, CanvasDirectorModelGeneration{}
}

func gptVariantRank(norm string) int {
	switch {
	case strings.Contains(norm, "-astra"):
		return 10
	case strings.Contains(norm, "-sol"):
		return 15
	case strings.Contains(norm, "-pro"):
		return 20
	case strings.Contains(norm, "-terra"):
		return 25
	case strings.Contains(norm, "-luna"):
		return 30
	case strings.Contains(norm, "-mini"):
		return 45
	case strings.Contains(norm, "-nano"):
		return 55
	case strings.Contains(norm, "codex"):
		return 60
	default:
		// Clean bare version names like "gpt-6", "gpt-5.6", "gpt-5.4"
		return 12
	}
}

func claudeVariantRank(norm string) int {
	switch {
	case strings.Contains(norm, "sonnet"):
		return 10
	case strings.Contains(norm, "opus"):
		return 15
	case strings.Contains(norm, "fable"):
		return 20
	case strings.Contains(norm, "mythos"):
		return 25
	case strings.Contains(norm, "haiku"):
		return 35
	default:
		return 50
	}
}

func geminiVariantRank(norm string) int {
	switch {
	case strings.Contains(norm, "neon"):
		return 10
	case strings.Contains(norm, "pro"):
		return 15
	case strings.Contains(norm, "carbon"):
		return 20
	case strings.Contains(norm, "argon"):
		return 25
	case strings.Contains(norm, "flash-lite"):
		return 40
	case strings.Contains(norm, "flash"):
		return 30
	case strings.Contains(norm, "hydrogen"):
		return 45
	default:
		return 50
	}
}

func grokVariantRank(norm string) int {
	switch {
	case strings.Contains(norm, "build"):
		return 40
	case strings.Contains(norm, "fast"):
		return 25
	default:
		return 10
	}
}

func deepseekVariantRank(norm string) int {
	switch {
	case strings.Contains(norm, "pro"):
		return 10
	case strings.Contains(norm, "reasoner"):
		return 15
	case strings.Contains(norm, "chat"):
		return 20
	case strings.Contains(norm, "flash"):
		return 25
	default:
		return 35
	}
}

func genericVariantRank(norm string) int {
	switch {
	case strings.Contains(norm, "max"):
		return 10
	case strings.Contains(norm, "pro"):
		return 15
	case strings.Contains(norm, "plus"):
		return 20
	case strings.Contains(norm, "turbo"):
		return 25
	case strings.Contains(norm, "flash"):
		return 30
	case strings.Contains(norm, "mini") || strings.Contains(norm, "lite") || strings.Contains(norm, "air"):
		return 40
	default:
		return 12
	}
}
