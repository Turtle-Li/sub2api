package feishu

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0})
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
	if err := svc.Card(context.Background(), plugin.Proposal{Domain: "video.cc", Summary: "seedance-2.6"}, plan); err != nil {
		t.Fatalf("card: %v", err)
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
