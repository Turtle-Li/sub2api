package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func (a Action) Valid() bool {
	if a.Hash == "" {
		return false
	}
	if a.Batch == "" {
		return a.Item == "" && a.Plan != "" && a.Revisions != "" && (a.Decision == "approve" || a.Decision == "reject")
	}
	if a.Plan != "" || a.Revisions != "" {
		return false
	}
	switch a.Decision {
	case "approve_item", "reject_item":
		return a.Item != ""
	case "approve_all", "reject_all":
		return a.Item == ""
	}
	return false
}

func (s *Service) BatchCard(b store.Batch) map[string]any {
	var parts []any
	line := func(text string) {
		parts = append(parts, map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": text}})
	}
	buttons := func(id, approve, reject, suffix string) {
		if !(s.LongConn || s.Secret != "" && s.Token != "") || len(s.Allowed) == 0 {
			return
		}
		var actions []any
		for _, x := range [][3]string{{approve, "primary", "approve_"}, {reject, "default", "reject_"}} {
			actions = append(actions, map[string]any{"tag": "button", "type": x[1], "text": map[string]string{"tag": "plain_text", "content": x[0]}, "value": Action{Batch: b.ID, Item: id, Hash: b.Hash, Decision: x[2] + suffix}})
		}
		parts = append(parts, map[string]any{"tag": "action", "actions": actions})
	}
	count := 0
	expired := !time.Now().Before(b.Expires)
	color := "blue"
	for i, x := range b.Items {
		p := x.P
		text := p.Diff
		if text == "" {
			text = p.Summary
		}
		state := ""
		switch x.State {
		case "pending":
			if expired {
				state = "⚪ 已过期"
			} else {
				count++
			}
		case "approved":
			state = "🟢 已批准，等待串行上线"
		case "applying":
			state = "🟢 正在串行上线或核验"
		case "verified":
			state = "✅ 已执行，主站核验通过"
		case "rejected":
			state = "⚪ 已跳过"
		case "failed":
			state = "🔴 已拦截：" + x.Failure
		}
		check := "主站预检通过"
		if p.Domain == "video.cc" && p.Action != "delist_model" {
			check = "主站预检通过：账号路由可用，最低加价率达到 20%。"
		}
		line(fmt.Sprintf("【%d】%s · %s\n%s\n%s", i+1, p.Observations[0].Model, p.Kind, text, check))
		if state == "" {
			buttons(p.ID, "✅ 批准此项", "🚫 跳过此项", "item")
		} else {
			line(state)
		}
	}
	if len(b.Attention) > 0 {
		line("⚠️ 本轮需关注项（已自动拦截）\n" + strings.Join(b.Attention, "\n"))
	}
	if count > 0 {
		line("⏰ 审批有效期至：" + b.Expires.In(time.FixedZone("CST", 8*3600)).Format("15:04:05") + "（北京时间）")
		buttons("", "✅ 全部通过剩余项（自动串行上线）", "🚫 全部跳过剩余项", "all")
	} else {
		color = "grey"
	}
	return map[string]any{"config": map[string]bool{"wide_screen_mode": true, "update_multi": true}, "header": map[string]any{"template": color, "title": map[string]string{"tag": "plain_text", "content": fmt.Sprintf("📦 模型变更批量审批（共 %d 项待审）", count)}}, "elements": parts}
}

func (s *Service) BatchSnapshot(b store.Batch) []byte {
	return plugin.JSON(cardSnapshot{Card: plugin.JSON(s.BatchCard(b)), Action: "batch"})
}

// Callback responses update both transports. Native messages additionally support
// asynchronous refresh once the background worker has verified the write.
func (s *Service) Refresh(ctx context.Context, b store.Batch) error {
	if b.Message == "" || s.AppID == "" || s.AppSecret == "" || s.ReceiveID == "" {
		return nil
	}
	tok, e := s.getTenantToken(ctx)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPatch, s.apiBase()+"/open-apis/im/v1/messages/"+url.PathEscape(b.Message), bytes.NewReader(plugin.JSON(map[string]string{"content": string(plugin.JSON(s.BatchCard(b)))})))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	res, e := s.HTTP.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	var out struct {
		Code *int `json:"code"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&out) != nil || out.Code == nil || *out.Code != 0 {
		return errors.New("批量审批卡刷新失败")
	}
	return nil
}

// A stable UUID allows the native transport to deduplicate a retry after an ambiguous response.
func (s *Service) BatchReceipt(ctx context.Context, batchID, text string) error {
	if s.AppID != "" && s.AppSecret != "" && s.ReceiveID != "" {
		key := plugin.Hash([]byte("receipt:" + batchID))[:32]
		return s.postNative(ctx, "text", map[string]string{"text": text}, key, nil)
	}
	return s.Alert(ctx, text)
}
