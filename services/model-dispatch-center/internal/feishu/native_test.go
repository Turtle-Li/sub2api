package feishu

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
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

func TestBatchLongConnGuards(t *testing.T) {
	count := 0
	svc := Service{LongConn: true, Allowed: map[string]bool{"owner": true}, Decide: func(_ context.Context, a Action, ref plugin.Approval) error {
		count++
		if a.EventKey != "evt" || ref.ID != "act_"+plugin.Hash([]byte("evt")) {
			t.Error("missing event")
		}
		return Temporary
	}}
	for _, tc := range []struct {
		who, decision, item string
		form                map[string]any
		pass                bool
	}{{"other", "approve_all", "", nil, false}, {"owner", "approve_item", "i", map[string]any{"price": 1}, false}, {"owner", "approve_item", "", nil, false}, {"owner", "approve_all", "i", nil, false}, {"owner", "approve_item", "i", nil, true}, {"owner", "reject_all", "", nil, true}} {
		e := &callback.CardActionTriggerEvent{EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt"}}, Event: &callback.CardActionTriggerRequest{Operator: &callback.Operator{OpenID: tc.who}, Action: &callback.CallBackAction{Value: map[string]any{"batch_id": "b", "plan_hash": "h", "decision": tc.decision, "item_id": tc.item}, FormValue: tc.form}}}
		r, err := svc.handleLongConnCardAction(t.Context(), e)
		if err != nil || r.Card != nil || tc.pass != (r.Toast.Type == "warning") {
			t.Fatal(tc, r, err)
		}
	}
	if count != 2 {
		t.Fatal(count)
	}
}
func TestNativeBatchRefresh(t *testing.T) {
	var updated atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			fmt.Fprint(w, `{"code":0,"tenant_access_token":"test","expire":7200}`)
			return
		}
		var msg map[string]string
		if r.Method != "PATCH" || r.URL.Path != "/open-apis/im/v1/messages/om_batch" || json.NewDecoder(r.Body).Decode(&msg) != nil || !strings.Contains(msg["content"], "已跳过") || !strings.Contains(msg["content"], "approve_item") {
			t.Error("invalid patch")
		}
		updated.Store(true)
		fmt.Fprint(w, `{"code":0}`)
	}))
	defer srv.Close()
	svc := Service{APIBase: srv.URL, HTTP: srv.Client(), AppID: "test", AppSecret: "test", ReceiveID: "oc_test", Allowed: map[string]bool{"owner": true}, LongConn: true}
	p := plugin.Proposal{Observations: []plugin.Observation{{Model: "model"}}}
	if err := svc.Refresh(t.Context(), store.Batch{Message: "om_batch", Expires: time.Now().Add(time.Minute), Items: []store.BatchItem{{P: p, State: "rejected"}, {P: p, State: "pending"}}}); err != nil || !updated.Load() {
		t.Fatal(err)
	}
}

func TestBatchReceiptRetryIdentity(t *testing.T) {
	ids := make(chan string, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "tenant_access_token") {
			fmt.Fprint(w, `{"code":0,"tenant_access_token":"test","expire":7200}`)
			return
		}
		var msg map[string]string
		if json.NewDecoder(r.Body).Decode(&msg) != nil || msg["msg_type"] != "text" || msg["uuid"] == "" {
			t.Error("missing receipt identity")
		}
		ids <- msg["uuid"]
		fmt.Fprint(w, `{"code":0}`)
	}))
	defer srv.Close()
	svc := Service{APIBase: srv.URL, HTTP: srv.Client(), AppID: "test", AppSecret: "test", ReceiveID: "oc_test"}
	for _, id := range []string{"a", "a", "b"} {
		if err := svc.BatchReceipt(t.Context(), id, "同一文案"); err != nil {
			t.Fatal(err)
		}
	}
	a, retry, b := <-ids, <-ids, <-ids
	if a != retry || a == b {
		t.Fatal(a, retry, b)
	}
}

func TestCardV2TableAndLimitFallback(t *testing.T) {
	svc := &Service{
		LongConn: true,
		Allowed:  map[string]bool{"ou_owner": true},
		Decide:   func(context.Context, Action, plugin.Approval) error { return nil },
	}
	plan := plugin.Plan{ID: "p_v2", Hash: "h_v2", Revisions: json.RawMessage(`{}`), Margin: json.RawMessage(`{}`), Factor: "1", Expires: time.Now().Add(time.Minute)}
	prop := plugin.Proposal{
		Domain:       "video.cc",
		Action:       "upsert_model",
		Kind:         "扩档",
		Observations: []plugin.Observation{{Model: "seedance-2.6"}},
		View: &plugin.CardView{
			GroupNote: "分组 #50",
			Rows: []plugin.CardRow{
				{Tier: "**720p**", Before: "¥0.54/秒", After: "不变", Cost: "¥0.30 → **¥0.25/秒**"},
				{Tier: "**1080p** 🆕", Before: "—", After: "**¥0.54/秒**", Cost: "¥0.30/秒"},
			},
			Notes: []string{"**新增**：1080p（`cc-sd2.6-1080`）"},
		},
	}
	rawSnap := svc.Snapshot(prop, plan)
	var snap cardSnapshot
	if err := json.Unmarshal(rawSnap, &snap); err != nil || !snap.Schema2 {
		t.Fatalf("expected schema 2.0 snapshot: %v %+v", err, snap)
	}
	cardStr := string(snap.Card)
	for _, want := range []string{`"schema":"2.0"`, `"tag":"table"`, `"display_name":"档位"`, `"before":"—"`, `"tag":"column_set"`, `"type":"callback"`, "分组 #50"} {
		if !strings.Contains(cardStr, want) {
			t.Fatalf("missing %s in v2 card: %s", want, cardStr)
		}
	}
	// Approving a v2 card keeps the table in v2 format and removes buttons
	svc.rememberCard("p_v2", snap)
	resolved := string(plugin.JSON(svc.buildResolvedCard("p_v2", "approve", true, time.Now())))
	if !strings.Contains(resolved, `"schema":"2.0"`) || !strings.Contains(resolved, `"tag":"table"`) || !strings.Contains(resolved, `"template":"green"`) || strings.Contains(resolved, `"tag":"button"`) {
		t.Fatalf("resolved v2 card should retain table and remove buttons: %s", resolved)
	}
	// Legacy v1 snapshot stays v1 on resolve (avoiding Feishu 230099 mismatch)
	svc.rememberCard("p_v1", cardSnapshot{Title: "旧卡 · seedance-2.5", Body: "旧文本", Action: "update_price"})
	resolvedV1 := string(plugin.JSON(svc.buildResolvedCard("p_v1", "approve", true, time.Now())))
	if strings.Contains(resolvedV1, `"schema":"2.0"`) || !strings.Contains(resolvedV1, `"elements":[`) {
		t.Fatalf("legacy v1 card must resolve as v1: %s", resolvedV1)
	}
	// Batch with 6 models caps native tables at 5 and gracefully degrades item 6 to markdown
	var items []store.BatchItem
	for i := range 6 {
		p := prop
		p.ID = fmt.Sprintf("item_%d", i)
		p.Observations = []plugin.Observation{{Model: fmt.Sprintf("seedance-2.%d", i)}}
		items = append(items, store.BatchItem{P: p, State: "pending"})
	}
	batchJSON := string(plugin.JSON(svc.BatchCard(store.Batch{ID: "b6", Hash: "hb", Expires: time.Now().Add(time.Minute), Items: items})))
	if strings.Count(batchJSON, `"tag":"table"`) != 5 || !strings.Contains(batchJSON, "• **1080p** 🆕：— → **¥0.54/秒**") {
		t.Fatalf("expected 5 native tables + 1 markdown fallback: %s", batchJSON)
	}
}
