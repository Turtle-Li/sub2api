package feishu

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func TestEncryptedV2(t *testing.T) {
	body := []byte(`{"encrypt":"P37w+VZImNgPEO1RBhJ6RtKl7n6zymIbEG1pReEzghk="}`)
	h := sha256.Sum256(append([]byte("123abc test key"), body...))
	data, e := native("123", "abc ", "test key", body, h[:])
	if e != nil || string(data) != "hello world" {
		t.Fatal(e, string(data))
	}
	if _, e = native("123", "abd ", "test key", body, h[:]); e == nil {
		t.Fatal("wrong nonce")
	}
}

func TestNativeAppDirectCardAndAlert(t *testing.T) {
	tokenCalls := 0
	var seenMsgTypes []string
	var seenRecvTypes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			tokenCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "t-tok-123", "expire": 7200})
		case "/open-apis/im/v1/messages":
			if r.Header.Get("Authorization") != "Bearer t-tok-123" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			seenRecvTypes = append(seenRecvTypes, r.URL.Query().Get("receive_id_type"))
			var req struct {
				ReceiveID string `json:"receive_id"`
				MsgType   string `json:"msg_type"`
				Content   string `json:"content"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Content == "" {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			seenMsgTypes = append(seenMsgTypes, req.MsgType)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"message_id": "om_card"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := &Service{
		HTTP:      srv.Client(),
		AppID:     "cli_test123",
		AppSecret: strings.Repeat("a", 24),
		ReceiveID: "ou_owner1",
		APIBase:   srv.URL,
		Secret:    strings.Repeat("b", 32),
		Token:     "v_token_1234",
		Allowed:   map[string]bool{"ou_owner1": true},
	}
	if err := svc.Alert(context.Background(), "hello"); err != nil {
		t.Fatalf("alert: %v", err)
	}
	plan := plugin.Plan{ID: "p1", Hash: "h1", Revisions: json.RawMessage(`{}`), Margin: json.RawMessage(`{}`), Factor: "1", Expires: time.Now().Add(time.Minute)}
	if id, err := svc.Deliver(t.Context(), plan.ID, svc.Snapshot(plugin.Proposal{Domain: "video.cc", Summary: "seedance-2.6"}, plan)); err != nil || id != "om_card" {
		t.Fatalf("card: %s %v", id, err)
	}
	if tokenCalls != 1 {
		t.Fatalf("expected tenant token cached (1 call), got %d", tokenCalls)
	}
	if len(seenMsgTypes) != 2 || seenMsgTypes[0] != "text" || seenMsgTypes[1] != "interactive" || seenRecvTypes[0] != "open_id" {
		t.Fatalf("unexpected native calls: types=%v recv=%v", seenMsgTypes, seenRecvTypes)
	}
	svc.ReceiveID = "oc_group1"
	if err := svc.Alert(context.Background(), "group msg"); err != nil {
		t.Fatalf("group alert: %v", err)
	}
	if seenRecvTypes[2] != "chat_id" {
		t.Fatalf("expected chat_id for oc_, got %s", seenRecvTypes[2])
	}
}

func TestLongConnCardActionSecurity(t *testing.T) {
	decided := 0
	svc := &Service{
		LongConn: true,
		Allowed:  map[string]bool{"ou_owner1": true},
		Decide: func(_ context.Context, a Action, ref plugin.Approval) error {
			decided++
			if a.Decision != "approve" || ref.Channel != "feishu" || ref.Who != "ou_owner1" || !strings.HasPrefix(ref.ID, "act_") {
				t.Fatalf("unexpected decide args: %+v %+v", a, ref)
			}
			return nil
		},
	}
	baseEvent := func(openID string, form map[string]any) *callback.CardActionTriggerEvent {
		return &callback.CardActionTriggerEvent{
			EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt_12345"}},
			Event: &callback.CardActionTriggerRequest{
				Operator: &callback.Operator{OpenID: openID},
				Action: &callback.CallBackAction{
					Value:     map[string]any{"plan_id": "p1", "plan_hash": "h1", "revisions": "{}", "decision": "approve"},
					FormValue: form,
				},
			},
		}
	}
	svc.rememberCard("p1", cardSnapshot{
		Title:  "🆕 新视频模型上线审批 · seedance-2.6",
		Body:   "模型：seedance-2.6\n720p ¥0.54/秒",
		Action: "upsert_model",
	})
	// Unauthorized user rejected and card must NOT be mutated
	resp, err := svc.handleLongConnCardAction(context.Background(), baseEvent("ou_stranger", nil))
	if err != nil || resp.Toast.Type != "error" || resp.Card != nil || decided != 0 {
		t.Fatalf("stranger must be denied without card update: %+v %v %d", resp, err, decided)
	}
	// Inline price form mutation rejected and card must NOT be mutated
	resp, err = svc.handleLongConnCardAction(context.Background(), baseEvent("ou_owner1", map[string]any{"price": "0.1"}))
	if err != nil || resp.Toast.Type != "error" || resp.Card != nil || decided != 0 {
		t.Fatalf("form mutation must be denied without card update: %+v %v %d", resp, err, decided)
	}
	// Authorized click succeeds and returns green buttonless raw card
	resp, err = svc.handleLongConnCardAction(context.Background(), baseEvent("ou_owner1", nil))
	if err != nil || resp.Toast.Type != "success" || decided != 1 || resp.Card == nil || resp.Card.Type != "raw" {
		t.Fatalf("valid approval should succeed with raw card update: %+v %v %d", resp, err, decided)
	}
	cardJSON := string(plugin.JSON(resp.Card.Data))
	if !strings.Contains(cardJSON, `"template":"green"`) || !strings.Contains(cardJSON, "已批准执行 · seedance-2.6") || strings.Contains(cardJSON, `"tag":"button"`) || strings.Contains(cardJSON, `"tag":"action"`) {
		t.Fatalf("approved card must be green and remove action buttons: %s", cardJSON)
	}
	// Expired / already-handled click updates stale card to grey without buttons
	svc.Decide = func(_ context.Context, _ Action, _ plugin.Approval) error {
		return errors.New("already handled")
	}
	resp, err = svc.handleLongConnCardAction(context.Background(), baseEvent("ou_owner1", nil))
	if err != nil || resp.Toast.Type != "warning" || resp.Card == nil || resp.Card.Type != "raw" {
		t.Fatalf("expired click should return warning + grey card: %+v %v", resp, err)
	}
	staleJSON := string(plugin.JSON(resp.Card.Data))
	if !strings.Contains(staleJSON, `"template":"grey"`) || !strings.Contains(staleJSON, "已处理或已失效") || strings.Contains(staleJSON, `"tag":"button"`) {
		t.Fatalf("stale card must be grey and buttonless: %s", staleJSON)
	}
}
