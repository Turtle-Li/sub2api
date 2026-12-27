package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"sync"
	"time"

	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	"github.com/larksuite/oapi-sdk-go/v3/ws"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

var (
	Invalid         = errors.New("INVALID")
	AlreadyApproved = errors.New("ALREADY_APPROVED")
	AlreadyRejected = errors.New("ALREADY_REJECTED")
	Expired         = errors.New("EXPIRED")
	Superseded      = errors.New("SUPERSEDED")
	Temporary       = errors.New("TEMPORARILY_UNAVAILABLE")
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
		!a.Valid() {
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
	a.EventKey = eventKey
	ref := plugin.Approval{
		Who:     opID,
		Channel: "feishu",
		At:      time.Now().UTC(),
		ID:      "act_" + plugin.Hash([]byte(eventKey)),
	}
	return s.response(a, s.Decide(ctx, a, ref), ref.At), nil
}

func (s *Service) response(a Action, err error, at time.Time) *callback.CardActionTriggerResponse {
	toast := &callback.Toast{Type: "success", Content: "审批决定已记录"}
	out := &callback.CardActionTriggerResponse{Toast: toast}
	handled := true
	switch {
	case err == nil:
	case errors.Is(err, Invalid):
		toast.Type = "error"
		toast.Content = "审批信息不匹配"
		return out
	case errors.Is(err, Temporary) || errors.Is(err, mainclient.ErrPaused) || errors.Is(err, context.DeadlineExceeded):
		toast.Type = "warning"
		toast.Content = "服务暂时不可用，请稍后重试"
		return out
	case errors.Is(err, AlreadyApproved):
		a.Decision = "approve"
		toast.Content = "已批准，无需重复操作"
	case errors.Is(err, AlreadyRejected):
		a.Decision = "reject"
		toast.Content = "此前已拒绝"
	default:
		handled = false
		toast.Type = "warning"
		toast.Content = "审批已被新版本替代"
		if errors.Is(err, Expired) {
			toast.Content = "审批已过期"
		}
	}
	if a.Batch != "" {
		if s.LoadBatch == nil {
			return out
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		b, e := s.LoadBatch(ctx, a.Batch)
		if e != nil || b.Hash != a.Hash {
			return out
		}
		out.Card = &callback.Card{Type: "raw", Data: s.BatchCard(b)}
		return out
	}
	out.Card = &callback.Card{Type: "raw", Data: s.buildResolvedCard(a.Plan, a.Decision, handled, at)}
	return out
}

// ApprovalStatus reports callback availability without exposing SDK error text.
type ApprovalStatus struct {
	State           string     `json:"state"`
	LastConnectedAt *time.Time `json:"last_connected_at,omitempty"`
	LastErrorAt     *time.Time `json:"last_error_at,omitempty"`
}

type ApprovalChannel struct {
	mu     sync.RWMutex
	status ApprovalStatus
}

func NewApprovalChannel(longConn bool) *ApprovalChannel {
	state := "webhook"
	if longConn {
		state = "connecting"
	}
	return &ApprovalChannel{status: ApprovalStatus{State: state}}
}

func (c *ApprovalChannel) Status() ApprovalStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

func (c *ApprovalChannel) set(state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now().UTC()
	c.status.State = state
	switch state {
	case "connected":
		c.status.LastConnectedAt = &now
	case "disconnected":
		c.status.LastErrorAt = &now
	}
}

func (c *ApprovalChannel) Supervise(ctx context.Context, run func(context.Context, func()) error) {
	c.supervise(ctx, run, func(ctx context.Context, d time.Duration) {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
	})
}

func (c *ApprovalChannel) supervise(ctx context.Context, run func(context.Context, func()) error, wait func(context.Context, time.Duration)) {
	defer c.set("stopped")
	delay := time.Second
	for ctx.Err() == nil {
		c.set("connecting")
		err := run(ctx, func() { c.set("connected") })
		if ctx.Err() != nil {
			return
		}
		status := c.Status()
		if status.State == "connected" && time.Since(*status.LastConnectedAt) >= time.Minute {
			delay = time.Second
		}
		c.set("disconnected")
		backoff := delay/2 + rand.N(delay/2)
		// SDK errors can include URLs. Keep them out of logs and telemetry.
		log.Printf("feishu long connection stopped (%T), retry in %s", err, backoff)
		wait(ctx, backoff)
		delay = min(2*delay, time.Minute)
	}
}

// RunLongConn runs one outbound connection. The supervisor owns retries.
func (s *Service) RunLongConn(ctx context.Context, ready func()) error {
	if s.AppID == "" || s.AppSecret == "" {
		return errors.New("feishu long connection requires app credentials")
	}
	handler := dispatcher.NewEventDispatcher("", "").
		OnP2CardActionTrigger(s.handleLongConnCardAction)
	cli := ws.NewClient(
		s.AppID,
		s.AppSecret,
		ws.WithEventHandler(handler),
		ws.WithAutoReconnect(false),
		ws.WithOnReady(ready),
		ws.WithLogLevel(larkcore.LogLevelInfo),
	)
	log.Print("feishu: starting outbound WebSocket long connection for card callbacks")
	return cli.Start(ctx)
}
