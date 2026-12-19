package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	"github.com/larksuite/oapi-sdk-go/v3/ws"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func (s *Service) handleLongConnCardAction(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	deny := func(msg string) (*callback.CardActionTriggerResponse, error) {
		return &callback.CardActionTriggerResponse{
			Toast: &callback.Toast{Type: "error", Content: msg},
		}, nil
	}
	if event == nil || event.Event == nil || event.Event.Operator == nil || event.Event.Action == nil || s.Decide == nil {
		return deny("无效审批事件")
	}
	opID := event.Event.Operator.OpenID
	if !s.Allowed[opID] {
		return deny("无审批权限")
	}
	if len(event.Event.Action.FormValue) > 0 {
		return deny("禁止在卡片内直接改价")
	}
	rawVal, err := json.Marshal(event.Event.Action.Value)
	if err != nil {
		return deny("审批负载解析失败")
	}
	var a Action
	if plugin.Strict(rawVal, &a) != nil ||
		(a.Decision != "approve" && a.Decision != "reject") ||
		a.Plan == "" || a.Hash == "" || a.Revisions == "" {
		return deny("审批动作不合法")
	}
	eventKey := ""
	if event.EventV2Base != nil && event.EventV2Base.Header != nil {
		eventKey = event.EventV2Base.Header.EventID
	}
	if eventKey == "" {
		eventKey = event.Event.Token
	}
	if eventKey == "" {
		return deny("缺少事件防重放标识")
	}
	ref := plugin.Approval{
		Who:     opID,
		Channel: "feishu-ws",
		At:      time.Now().UTC(),
		ID:      "act_" + plugin.Hash([]byte(eventKey)),
	}
	if err := s.Decide(ctx, a, ref); err != nil {
		return deny("审批未生效：计划已过期、已处理或状态冲突")
	}
	msg := "已记录批准，正在异步发布"
	if a.Decision == "reject" {
		msg = "已记录拒绝"
	}
	return &callback.CardActionTriggerResponse{
		Toast: &callback.Toast{Type: "success", Content: msg},
	}, nil
}

// RunLongConn maintains an outbound encrypted WebSocket connection to Feishu
// for receiving interactive card callbacks without exposing an inbound port.
func (s *Service) RunLongConn(ctx context.Context) error {
	if s.AppID == "" || s.AppSecret == "" {
		return errors.New("feishu long connection requires app credentials")
	}
	handler := dispatcher.NewEventDispatcher("", "").
		OnP2CardActionTrigger(s.handleLongConnCardAction)
	cli := ws.NewClient(
		s.AppID,
		s.AppSecret,
		ws.WithEventHandler(handler),
		ws.WithLogLevel(larkcore.LogLevelInfo),
	)
	log.Print("feishu: starting outbound WebSocket long connection for card callbacks")
	return cli.Start(ctx)
}
