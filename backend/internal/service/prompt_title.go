package service

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultPromptTitleMaxRunes is the compact display limit for auto-generated
	// studio list titles and default gallery titles.
	DefaultPromptTitleMaxRunes = 24
	// MaxVideoPromptSummaryRunes caps the private prompt summary stored on
	// video_studio_jobs for gallery publishing and auto-classification.
	MaxVideoPromptSummaryRunes = 1200
)

var (
	rePromptLeadLabel = regexp.MustCompile(`(?i)^\s*(?:` +
		`(?:\[\s*)?(?:镜头|分镜|画面|场景|主体|提示词|剧情|开场|第[一二三四五六七八九十\d]+幕?|shot|scene|prompt|video|image|subject|clip)\s*\d*\s*(?:\]\s*)?[:：\-—]\s*|` +
		`(?:\[\s*)?\d{1,2}(?::\d{2})?\s*(?:[-~～至到]\s*\d{1,2}(?::\d{2})?)?\s*(?:s|sec|secs|seconds|秒)?\s*(?:\]\s*)?[:：\-—]?\s*` +
		`)`)
	rePromptTechSuffix = regexp.MustCompile(`(?i)(?:^|[\s,，;；/|+]+)(?:4k|8k|hd|uhd|hdr|60fps|30fps|24fps|masterpiece|best\s+quality|ultra[\s-]*detailed|photorealistic|hyper[\s-]*realistic|cinematic\s+lighting|unreal\s+engine|octane\s+render|35mm|9:16|16:9|1:1|3:4|4:3|ar\s*\d+:\d+|--\w+(?:\s+\S+)?)\b`)
	rePromptSpace      = regexp.MustCompile(`\s+`)
)

// leadBoilerplatePhrases are generic quality/camera lead-ins that carry little
// subject meaning on their own when followed by a concrete scene clause.
var leadBoilerplatePhrases = []string{
	"顶级", "超写实", "超高清", "电影级", "电影质感", "电影感", "大师级", "史诗级", "高清",
	"极致画质", "高质量", "高画质", "商业大片", "视觉大片", "大片感", "竖屏", "横屏",
	"一镜到底", "镜头缓慢推近", "镜头缓缓推进", "镜头拉远", "航拍俯瞰", "特写镜头",
	"cinematic", "ultra realistic", "photorealistic", "masterpiece", "best quality",
	"high quality", "slow motion", "close up", "close-up", "wide shot", "aerial view",
}

// TrimVideoPromptSummary normalizes and bounds a raw video prompt so it can be
// safely persisted on video_studio_jobs solely for gallery publishing / auto-tagging.
func TrimVideoPromptSummary(prompt string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(prompt, "\r\n", "\n"))
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	if cleaned == "" {
		return ""
	}
	if utf8.RuneCountInString(cleaned) <= MaxVideoPromptSummaryRunes {
		return cleaned
	}
	return string([]rune(cleaned)[:MaxVideoPromptSummaryRunes])
}

// GeneratePromptShortTitle extracts a concise, human-friendly title from a raw
// video/image generation prompt without calling any external LLM.
func GeneratePromptShortTitle(prompt string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = DefaultPromptTitleMaxRunes
	}
	raw := strings.TrimSpace(prompt)
	if raw == "" {
		return ""
	}

	// Split by line breaks and major sentence delimiters first.
	candidates := splitPromptClauses(raw)
	picked := ""
	for _, clause := range candidates {
		cleaned := cleanPromptClause(clause)
		if cleaned == "" {
			continue
		}
		if picked == "" {
			picked = cleaned
			// If the first clause is pure short boilerplate (e.g. "电影质感"),
			// try appending the next concrete scene clause.
			if isMostlyBoilerplate(cleaned) && utf8.RuneCountInString(cleaned) <= 10 {
				continue
			}
			break
		}
		if isMostlyBoilerplate(picked) {
			picked = cleaned
			if !isMostlyBoilerplate(cleaned) || utf8.RuneCountInString(cleaned) > 10 {
				break
			}
			continue
		}
		break
	}

	if picked == "" {
		picked = cleanPromptClause(raw)
	}
	if picked == "" {
		picked = collapseSpaces(trimWrapperPunct(raw))
	}
	if picked == "" {
		return ""
	}

	return truncateTitleSmart(picked, maxRunes)
}

func splitPromptClauses(raw string) []string {
	runes := []rune(raw)
	var out []string
	var cur strings.Builder
	flush := func() {
		s := strings.TrimSpace(cur.String())
		if s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for i, r := range runes {
		switch r {
		case '\n', '\r', '。', '！', '？', '；', ';', '!', '?':
			flush()
		case '.':
			prevIsDigit := i > 0 && unicode.IsDigit(runes[i-1])
			nextIsSpaceOrEnd := i+1 >= len(runes) || unicode.IsSpace(runes[i+1])
			if !prevIsDigit && nextIsSpaceOrEnd {
				flush()
			} else {
				_, _ = cur.WriteRune(r)
			}
		default:
			_, _ = cur.WriteRune(r)
		}
	}
	flush()
	if len(out) == 0 {
		return []string{raw}
	}
	// Also inspect sub-clauses separated by commas on the first long sentence so
	// we can skip pure style prefix phrases before the actual subject.
	first := out[0]
	if utf8.RuneCountInString(first) > 20 {
		var expanded []string
		for _, part := range strings.FieldsFunc(first, func(r rune) bool {
			return r == '，' || r == ',' || r == '、'
		}) {
			part = strings.TrimSpace(part)
			if part != "" {
				expanded = append(expanded, part)
			}
		}
		if len(expanded) > 1 {
			return append(expanded, out[1:]...)
		}
	}
	return out
}

func cleanPromptClause(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Strip Markdown prefixes and wrapping quotes.
	s = strings.TrimLeft(s, "#>*•·-— \t")
	for i := 0; i < 3; i++ {
		next := rePromptLeadLabel.ReplaceAllString(s, "")
		if next == s {
			break
		}
		s = strings.TrimSpace(next)
	}
	s = rePromptTechSuffix.ReplaceAllString(s, " ")
	s = trimWrapperPunct(s)
	s = collapseSpaces(s)
	return s
}

func isMostlyBoilerplate(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return true
	}
	rem := lower
	for _, phrase := range leadBoilerplatePhrases {
		rem = strings.ReplaceAll(rem, phrase, "")
	}
	rem = strings.TrimFunc(rem, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || r == '的' || r == '风' || r == '感'
	})
	return utf8.RuneCountInString(rem) <= 2
}

func trimWrapperPunct(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '"', '\'', '“', '”', '‘', '’', '「', '」', '『', '』', '《', '》',
			',', '，', '.', '。', ':', '：', ';', '；', '!', '！', '?', '？', '-', '—', '_', '|', '/', '\\', '(', ')', '（', '）', '[', ']':
			return true
		}
		return false
	})
}

func collapseSpaces(s string) string {
	return strings.TrimSpace(rePromptSpace.ReplaceAllString(s, " "))
}

func truncateTitleSmart(s string, maxRunes int) string {
	runes := []rune(s)
	// Allow slightly more characters for pure ASCII/English prompts since Latin words are narrower.
	limit := maxRunes
	if isMostlyASCII(runes) && maxRunes < 36 {
		limit = min(40, maxRunes+12)
	}
	if len(runes) <= limit {
		return trimTrailingDangling(s)
	}
	cut := runes[:limit]
	// Avoid cutting an English word in half when a space exists nearby.
	if unicode.IsLetter(cut[len(cut)-1]) && cut[len(cut)-1] < 128 {
		for i := len(cut) - 1; i >= max(4, len(cut)-10); i-- {
			if cut[i] == ' ' {
				cut = cut[:i]
				break
			}
		}
	}
	res := trimTrailingDangling(string(cut))
	if res == "" {
		res = strings.TrimSpace(string(runes[:limit]))
	}
	return res
}

func isMostlyASCII(runes []rune) bool {
	if len(runes) == 0 {
		return false
	}
	ascii := 0
	for _, r := range runes {
		if r < 128 {
			ascii++
		}
	}
	return ascii*10 >= len(runes)*8
}

func trimTrailingDangling(s string) string {
	s = strings.TrimSpace(s)
	for {
		next := trimWrapperPunct(s)
		trimmedWord := false
		for _, suffix := range []string{"的", "在", "与", "和", "将", "向", "把", "从", "着", "了", "并", "及", "以"} {
			if strings.HasSuffix(next, suffix) && utf8.RuneCountInString(next) > 4 {
				next = strings.TrimSuffix(next, suffix)
				trimmedWord = true
				break
			}
		}
		lower := strings.ToLower(next)
		for _, word := range []string{" with", " of", " in", " on", " at", " to", " and", " the", " a", " an", " for"} {
			if strings.HasSuffix(lower, word) && len(next) > len(word)+4 {
				next = next[:len(next)-len(word)]
				trimmedWord = true
				break
			}
		}
		next = strings.TrimSpace(next)
		if next == s && !trimmedWord {
			return next
		}
		s = next
	}
}
