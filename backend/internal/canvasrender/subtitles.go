package canvasrender

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type assStylePreset struct {
	FontSizeScale float64
	Bold          int
	PrimaryColor  string // ASS &HAABBGGRR
	OutlineColor  string
	BackColor     string
	BorderStyle   int
	Outline       float64
	Shadow        float64
	MarginVScale  float64
	Spacing       float64
}

func resolveASSStylePreset(style string) assStylePreset {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "cinematic":
		return assStylePreset{
			FontSizeScale: 0.044,
			Bold:          0,
			PrimaryColor:  "&H00F8FAFC",
			OutlineColor:  "&H60090D16",
			BackColor:     "&H80000000",
			BorderStyle:   1,
			Outline:       1.4,
			Shadow:        2.2,
			MarginVScale:  0.065,
			Spacing:       1.5,
		}
	case "pill":
		return assStylePreset{
			FontSizeScale: 0.045,
			Bold:          1,
			PrimaryColor:  "&H00FFFFFF",
			OutlineColor:  "&H550F172A",
			BackColor:     "&H550F172A",
			BorderStyle:   3, // opaque box behind text
			Outline:       8.0,
			Shadow:        0,
			MarginVScale:  0.07,
			Spacing:       0.5,
		}
	case "bold_short":
		return assStylePreset{
			FontSizeScale: 0.056,
			Bold:          1,
			PrimaryColor:  "&H0024D8FF", // warm highlight yellow in BGR
			OutlineColor:  "&H000A0A0A",
			BackColor:     "&H70000000",
			BorderStyle:   1,
			Outline:       3.4,
			Shadow:        1.8,
			MarginVScale:  0.11,
			Spacing:       0.6,
		}
	default: // "outline" - universal high-contrast white with crisp dark outline
		return assStylePreset{
			FontSizeScale: 0.048,
			Bold:          1,
			PrimaryColor:  "&H00FFFFFF",
			OutlineColor:  "&H00090D16",
			BackColor:     "&H80000000",
			BorderStyle:   1,
			Outline:       2.6,
			Shadow:        1.4,
			MarginVScale:  0.072,
			Spacing:       0.4,
		}
	}
}

// BuildASS generates a valid SubStation Alpha v4+ subtitle script with 4 built-in presets,
// automatic line wrapping for portrait/landscape canvases, and strict control-char escaping.
func BuildASS(sub RenderSubtitles, width, height int, fontName string) string {
	if width <= 0 {
		width = 1280
	}
	if height <= 0 {
		height = 720
	}
	if strings.TrimSpace(fontName) == "" {
		fontName = "Noto Sans CJK SC"
	}
	preset := resolveASSStylePreset(sub.Style)
	baseRef := float64(min(width, height))
	fontSize := max(20, int(baseRef*preset.FontSizeScale))
	marginH := max(28, int(float64(width)*0.06))
	marginV := max(28, int(float64(height)*preset.MarginVScale))
	maxCharsPerLine := 18
	if width < height {
		maxCharsPerLine = 13 // tighter wrapping for 9:16 portrait video
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[Script Info]\n")
	fmt.Fprintf(&b, "ScriptType: v4.00+\n")
	fmt.Fprintf(&b, "PlayResX: %d\n", width)
	fmt.Fprintf(&b, "PlayResY: %d\n", height)
	fmt.Fprintf(&b, "WrapStyle: 2\n")
	fmt.Fprintf(&b, "ScaledBorderAndShadow: yes\n\n")

	fmt.Fprintf(&b, "[V4+ Styles]\n")
	fmt.Fprintf(&b, "Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	fmt.Fprintf(&b, "Style: Default,%s,%d,%s,&H000000FF,%s,%s,%d,0,0,0,100,100,%.1f,0,%d,%.1f,%.1f,2,%d,%d,%d,1\n\n",
		sanitizeASSField(fontName),
		fontSize,
		preset.PrimaryColor,
		preset.OutlineColor,
		preset.BackColor,
		preset.Bold,
		preset.Spacing,
		preset.BorderStyle,
		preset.Outline,
		preset.Shadow,
		marginH,
		marginH,
		marginV,
	)

	fmt.Fprintf(&b, "[Events]\n")
	fmt.Fprintf(&b, "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	for _, cue := range sub.Cues {
		text := strings.TrimSpace(cue.Text)
		if text == "" || cue.EndMS <= cue.StartMS {
			continue
		}
		wrapped := wrapSubtitleText(text, maxCharsPerLine)
		fmt.Fprintf(&b, "Dialogue: 0,%s,%s,Default,,0,0,0,,%s\n",
			formatASSTime(cue.StartMS),
			formatASSTime(cue.EndMS),
			escapeASSText(wrapped),
		)
	}
	return b.String()
}

func formatASSTime(ms int) string {
	if ms < 0 {
		ms = 0
	}
	centis := ms / 10
	h := centis / 360000
	rem := centis % 360000
	m := rem / 6000
	rem = rem % 6000
	s := rem / 100
	cs := rem % 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", h, m, s, cs)
}

func sanitizeASSField(s string) string {
	r := strings.NewReplacer(",", " ", "\n", " ", "\r", " ")
	return strings.TrimSpace(r.Replace(s))
}

func escapeASSText(s string) string {
	// Prevent user text from injecting raw ASS override tags {\...}.
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "{", `\{`)
	s = strings.ReplaceAll(s, "}", `\}`)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\n", `\N`)
	return s
}

func wrapSubtitleText(text string, maxRunes int) string {
	if maxRunes <= 0 || strings.Contains(text, "\n") || utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	runes := []rune(text)
	var lines []string
	for len(runes) > maxRunes {
		cut := maxRunes
		for i := maxRunes; i > maxRunes/2; i-- {
			switch runes[i-1] {
			case '，', '。', '、', '；', '：', '！', '？', ',', '.', ';', ' ':
				cut = i
				goto split
			}
		}
	split:
		lines = append(lines, strings.TrimSpace(string(runes[:cut])))
		runes = []rune(strings.TrimSpace(string(runes[cut:])))
	}
	if len(runes) > 0 {
		lines = append(lines, string(runes))
	}
	return strings.Join(lines, "\n")
}
