package feishu

import (
	"fmt"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

const maxCardTables = 5

func formatExpiry(t time.Time) string {
	cst := time.FixedZone("CST", 8*3600)
	exp := t.In(cst)
	now := time.Now().In(cst)
	if exp.Year() == now.Year() && exp.YearDay() == now.YearDay() {
		return exp.Format("15:04")
	}
	return exp.Format("01-02 15:04")
}

func cardV2(color, title string, elements []any) map[string]any {
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{"update_multi": true},
		"header": map[string]any{
			"template": color,
			"title":    map[string]string{"tag": "plain_text", "content": title},
		},
		"body": map[string]any{"elements": elements},
	}
}

func mdElement(content string) map[string]any {
	return map[string]any{"tag": "markdown", "content": content}
}

func hrElement() map[string]any {
	return map[string]any{"tag": "hr"}
}

func tierTableElement(rows []plugin.CardRow) map[string]any {
	tableRows := make([]map[string]string, 0, len(rows))
	for _, r := range rows {
		tableRows = append(tableRows, map[string]string{
			"tier":   r.Tier,
			"before": r.Before,
			"after":  r.After,
			"cost":   r.Cost,
		})
	}
	return map[string]any{
		"tag":        "table",
		"page_size":  10,
		"row_height": "low",
		"header_style": map[string]any{
			"text_align":       "left",
			"text_size":        "normal",
			"background_style": "grey",
			"text_color":       "default",
			"bold":             true,
			"lines":            1,
		},
		"columns": []map[string]string{
			{"name": "tier", "display_name": "档位", "width": "auto", "data_type": "lark_md"},
			{"name": "before", "display_name": "原售价", "width": "auto", "data_type": "lark_md"},
			{"name": "after", "display_name": "新售价", "width": "auto", "data_type": "lark_md"},
			{"name": "cost", "display_name": "采购成本", "width": "auto", "data_type": "lark_md"},
		},
		"rows": tableRows,
	}
}

func rowsFallbackMarkdown(rows []plugin.CardRow) string {
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		lines = append(lines, fmt.Sprintf("• %s：%s → %s（成本 %s）", r.Tier, r.Before, r.After, r.Cost))
	}
	return strings.Join(lines, "\n")
}

func callbackButton(label, style string, val Action) map[string]any {
	return map[string]any{
		"tag":   "button",
		"type":  style,
		"width": "fill",
		"text":  map[string]string{"tag": "plain_text", "content": label},
		"behaviors": []map[string]any{
			{"type": "callback", "value": val},
		},
	}
}

func actionRow(approveLabel, approveStyle string, approveVal Action, rejectLabel, rejectStyle string, rejectVal Action) map[string]any {
	return map[string]any{
		"tag":                "column_set",
		"flex_mode":          "bisect",
		"horizontal_spacing": "small",
		"columns": []map[string]any{
			{
				"tag":      "column",
				"width":    "weighted",
				"weight":   1,
				"elements": []any{callbackButton(approveLabel, approveStyle, approveVal)},
			},
			{
				"tag":      "column",
				"width":    "weighted",
				"weight":   1,
				"elements": []any{callbackButton(rejectLabel, rejectStyle, rejectVal)},
			},
		},
	}
}

func proposalBodyElements(p plugin.Proposal, tableCount *int) []any {
	var out []any
	if p.View != nil && (len(p.View.Rows) > 0 || len(p.View.Notes) > 0) {
		if len(p.View.Rows) > 0 {
			if tableCount == nil || *tableCount < maxCardTables {
				if tableCount != nil {
					*tableCount++
				}
				out = append(out, tierTableElement(p.View.Rows))
			} else {
				out = append(out, mdElement(rowsFallbackMarkdown(p.View.Rows)))
			}
		}
		if len(p.View.Notes) > 0 {
			out = append(out, mdElement(strings.Join(p.View.Notes, "\n")))
		}
		return out
	}
	text := strings.TrimSpace(p.Diff)
	if text == "" {
		text = strings.TrimSpace(p.Summary)
	}
	if text != "" {
		out = append(out, mdElement(text))
	}
	return out
}

func attentionElements(items []string) []any {
	if len(items) == 0 {
		return nil
	}
	lines := make([]string, 0, len(items)+1)
	lines = append(lines, "**⚠️ 本轮需关注（已自动拦截）**")
	for _, item := range items {
		lines = append(lines, "• "+strings.TrimSpace(item))
	}
	return []any{hrElement(), mdElement(strings.Join(lines, "\n"))}
}
