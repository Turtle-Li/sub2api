package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
)

func TestApprovalHealthDoesNotFailLiveness(t *testing.T) {
	check := func(c *feishu.ApprovalChannel, ready func(context.Context) bool, code int, state string) {
		t.Helper()
		w := httptest.NewRecorder()
		approvalHealth(c, ready)(w, httptest.NewRequest("GET", "/", nil))
		var body struct {
			Approval feishu.ApprovalStatus `json:"approval_channel"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != code || body.Approval.State != state {
			t.Fatal(err, w.Code, w.Body.String())
		}
	}
	ok := func(context.Context) bool { return true }
	c := feishu.NewApprovalChannel(true)
	check(c, nil, 200, "connecting")
	check(c, ok, 503, "connecting")
	check(feishu.NewApprovalChannel(false), ok, 200, "webhook")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.Supervise(ctx, func(_ context.Context, ready func()) error {
		ready()
		check(c, ok, 200, "connected")
		check(c, func(context.Context) bool { return false }, 503, "connected")
		cancel()
		return nil
	})
}
