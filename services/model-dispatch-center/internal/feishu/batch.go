package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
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
	canAct := (s.LongConn || s.Secret != "" && s.Token != "") && len(s.Allowed) > 0
	buttons := func(id, approve, reject, suffix string) {
		if !canAct {
			return
		}
		parts = append(parts, actionRow(
			approve, "primary", Action{Batch: b.ID, Item: id, Hash: b.Hash, Decision: "approve_" + suffix},
			reject, "default", Action{Batch: b.ID, Item: id, Hash: b.Hash, Decision: "reject_" + suffix},
		))
	}
	count := 0
	hasCleanup := false
	tables := 0
	expired := !time.Now().Before(b.Expires)
	color := "blue"
	for i, x := range b.Items {
		if i > 0 {
			parts = append(parts, hrElement())
		}
		p := x.P
		modelName := ""
		if len(p.Observations) > 0 {
			modelName = p.Observations[0].Model
		}
		headerLine := fmt.Sprintf("**%d. %s** · %s", i+1, modelName, p.Kind)
		if p.View != nil && p.View.GroupNote != "" {
			headerLine += " <font color='grey'>(" + p.View.GroupNote + ")</font>"
		}
		parts = append(parts, mdElement(headerLine))
		parts = append(parts, proposalBodyElements(p, &tables)...)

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
		if state == "" {
			if p.Cleanup() {
				hasCleanup = true
				buttons(p.ID, "批准删除", "拒绝/继续保留", "item")
			} else {
				buttons(p.ID, "✅ 批准此项", "跳过此项", "item")
			}
		} else {
			parts = append(parts, mdElement("**"+state+"**"))
		}
	}
	if len(b.Attention) > 0 {
		parts = append(parts, attentionElements(b.Attention)...)
	}
	title, check := "📦 模型变更批量审批", "路由与毛利底线(≥30%)已预检"
	if len(b.Items) > 0 && b.Items[0].P.Domain == "media.price" {
		title, check = "💰 媒体渠道调价审批", "毛利底线(≥30%)通过"
	}
	if count > 0 {
		parts = append(parts, hrElement(), mdElement("<font color='grey'>"+check+" · 有效至 "+formatExpiry(b.Expires)+"（北京时间）</font>"))
		if !hasCleanup {
			buttons("", "✅ 全部通过剩余项", "全部跳过", "all")
		}
	} else {
		color = "grey"
	}
	return cardV2(color, fmt.Sprintf("%s（共 %d 项待审）", title, count), parts)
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
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&out) != nil || out.Code == nil || *out.Code != 0 {
		code := -1
		if out.Code != nil {
			code = *out.Code
		}
		log.Printf("feishu: refresh batch card failed http=%d code=%d msg=%s", res.StatusCode, code, out.Msg)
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
