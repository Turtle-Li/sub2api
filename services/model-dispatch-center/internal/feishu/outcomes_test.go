package feishu

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestDurableCallbackOutcomes(t *testing.T) {
	svc := Service{LoadSnapshot: func(context.Context, string) ([]byte, error) {
		return plugin.JSON(cardSnapshot{Title: "审批 · 模型", Body: "重启前的原文"}), nil
	}}
	for _, tc := range []struct {
		err   error
		color string
	}{{nil, "green"}, {AlreadyApproved, "green"}, {AlreadyRejected, "grey"}, {Expired, "grey"}, {Superseded, "grey"}, {mainclient.ErrPaused, ""}, {Temporary, ""}} {
		r := svc.response(Action{Plan: "id", Decision: "approve"}, tc.err, time.Now())
		if tc.color == "" {
			if r.Card != nil || r.Toast == nil || !strings.Contains(r.Toast.Content, "重试") {
				t.Fatal(r)
			}
			continue
		}
		raw := string(plugin.JSON(r.Card))
		if !strings.Contains(raw, tc.color) || !strings.Contains(raw, "重启前的原文") || strings.Contains(raw, "button") {
			t.Fatal(raw)
		}
	}
}
