package feishu

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

const defaultFeishuAPIBase = "https://open.feishu.cn"

type Service struct {
	HTTP               *http.Client
	URL, Secret, Token string
	AppID, AppSecret   string
	ReceiveID, APIBase string
	LongConn           bool
	Allowed            map[string]bool
	Decide             func(context.Context, Action, plugin.Approval) error

	mu          sync.Mutex
	tenantToken string
	tokenExpiry time.Time
}

type Action struct {
	Plan      string `json:"plan_id"`
	Hash      string `json:"plan_hash"`
	Revisions string `json:"revisions"`
	Decision  string `json:"decision"`
}

func (a Action) Matches(p plugin.Plan) bool {
	return a.Plan == p.ID && a.Hash == p.Hash && a.Revisions == string(p.Revisions) && time.Now().Before(p.Expires)
}

func (s *Service) apiBase() string {
	if s.APIBase != "" {
		return strings.TrimRight(s.APIBase, "/")
	}
	return defaultFeishuAPIBase
}

func (s *Service) getTenantToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.tenantToken != "" && time.Now().Before(s.tokenExpiry) {
		tok := s.tenantToken
		s.mu.Unlock()
		return tok, nil
	}
	s.mu.Unlock()

	bad := errors.New("feishu tenant token failed")
	body := plugin.JSON(map[string]string{"app_id": s.AppID, "app_secret": s.AppSecret})
	req, e := http.NewRequestWithContext(ctx, "POST", s.apiBase()+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if e != nil {
		return "", bad
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, e := s.HTTP.Do(req)
	if e != nil {
		return "", bad
	}
	defer resp.Body.Close()
	var out struct {
		Code              *int   `json:"code"`
		TenantAccessToken string `json:"tenant_access_token"`
		Expire            int    `json:"expire"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&out) != nil || out.Code == nil || *out.Code != 0 || out.TenantAccessToken == "" {
		return "", bad
	}
	ttl := time.Duration(out.Expire)*time.Second - 5*time.Minute
	if ttl < time.Minute {
		ttl = time.Minute
	}
	s.mu.Lock()
	s.tenantToken = out.TenantAccessToken
	s.tokenExpiry = time.Now().Add(ttl)
	s.mu.Unlock()
	return out.TenantAccessToken, nil
}

func (s *Service) postNative(ctx context.Context, msgType string, contentObj any) error {
	bad := errors.New("notification failed")
	recvType := "open_id"
	if strings.HasPrefix(s.ReceiveID, "oc_") {
		recvType = "chat_id"
	} else if !strings.HasPrefix(s.ReceiveID, "ou_") {
		return bad
	}
	tok, err := s.getTenantToken(ctx)
	if err != nil {
		return err
	}
	payload := plugin.JSON(map[string]string{
		"receive_id": s.ReceiveID,
		"msg_type":   msgType,
		"content":    string(plugin.JSON(contentObj)),
	})
	req, e := http.NewRequestWithContext(ctx, "POST", s.apiBase()+"/open-apis/im/v1/messages?receive_id_type="+recvType, bytes.NewReader(payload))
	if e != nil {
		return bad
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, e := s.HTTP.Do(req)
	if e != nil {
		return bad
	}
	defer resp.Body.Close()
	var out struct {
		Code *int `json:"code"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&out) != nil || out.Code == nil || *out.Code != 0 {
		return bad
	}
	return nil
}

func (s *Service) post(ctx context.Context, v any) error {
	bad := errors.New("notification failed")
	req, e := http.NewRequestWithContext(ctx, "POST", s.URL, bytes.NewReader(plugin.JSON(v)))
	if e != nil {
		return bad
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := s.HTTP.Do(req)
	if e != nil {
		return bad
	}
	defer resp.Body.Close()
	var out struct {
		Code *int `json:"code"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&out) != nil || out.Code == nil || *out.Code != 0 {
		return bad
	}
	return nil
}

func (s *Service) Alert(ctx context.Context, text string) error {
	if s.AppID != "" && s.AppSecret != "" && s.ReceiveID != "" {
		return s.postNative(ctx, "text", map[string]string{"text": text})
	}
	return s.post(ctx, map[string]any{"msg_type": "text", "content": map[string]string{"text": text}})
}

func (s *Service) Card(ctx context.Context, p plugin.Proposal, v plugin.Plan) error {
	title := "L2 审批 · " + p.Domain
	text := p.Summary
	if p.Action == "delist_model" {
		title += " · 模型下架"
	} else {
		text += fmt.Sprintf("\n主 SKU 校验 / 按次调控与兜底 SKU 可盈利时长（无视频档位时不适用）：%s\n最低倍率 %s", v.Margin, v.Factor)
	}
	text += fmt.Sprintf("\nplan_id %s\nplan_hash %s\nrevisions %s\n过期 %s", v.ID, v.Hash, v.Revisions, v.Expires.Format(time.RFC3339))
	elements := []any{map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": text}}}
	if (s.LongConn || (s.Secret != "" && s.Token != "")) && len(s.Allowed) > 0 {
		buttons := []any{}
		for _, decision := range []string{"approve", "reject"} {
			label, color := "批准", "primary"
			if decision == "reject" {
				label, color = "拒绝", "danger"
			}
			buttons = append(buttons, map[string]any{"tag": "button", "text": map[string]string{"tag": "plain_text", "content": label}, "type": color, "value": Action{v.ID, v.Hash, string(v.Revisions), decision}})
		}
		elements = append(elements, map[string]any{"tag": "action", "actions": buttons})
	} else {
		elements = append(elements, map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": "（当前为单向通知模式，暂未启用卡片按钮回调，审批操作请核对 plan_id 后确认）"}})
	}
	card := map[string]any{"header": map[string]any{"template": "orange", "title": map[string]string{"tag": "plain_text", "content": title}}, "elements": elements}
	if s.AppID != "" && s.AppSecret != "" && s.ReceiveID != "" {
		return s.postNative(ctx, "interactive", card)
	}
	return s.post(ctx, map[string]any{"msg_type": "interactive", "card": card})
}

// Accept signed native encrypted callbacks or v2 events signed by the trusted app gateway.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	deny := func() { http.Error(w, "invalid approval", http.StatusForbidden) }
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if e != nil || r.Method != "POST" || s.Secret == "" || s.Token == "" {
		deny()
		return
	}
	ts := r.Header.Get("X-Lark-Request-Timestamp")
	nonce := r.Header.Get("X-Lark-Request-Nonce")
	n, e := strconv.ParseInt(ts, 10, 64)
	now := time.Now()
	if e != nil || n < now.Unix()-60 || n > now.Unix()+60 || len(nonce) < 16 || len(nonce) > 128 {
		deny()
		return
	}
	sig, e := hex.DecodeString(r.Header.Get("X-Lark-Signature"))
	mac := hmac.New(sha256.New, []byte(s.Secret))
	fmt.Fprintf(mac, "%s\n%s\n", ts, nonce)
	mac.Write(b)
	if e != nil {
		deny()
		return
	}
	if !hmac.Equal(sig, mac.Sum(nil)) {
		// Native v2 is SHA256(timestamp || nonce || EncryptKey || encryptedEnvelope), not gateway HMAC.
		b, e = native(ts, nonce, s.Secret, b, sig)
		if e != nil {
			deny()
			return
		}
	}
	var challenge struct{ Type, Token, Challenge string }
	if json.Unmarshal(b, &challenge) == nil && challenge.Type == "url_verification" && challenge.Challenge != "" && hmac.Equal([]byte(challenge.Token), []byte(s.Token)) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"challenge": challenge.Challenge})
		return
	}
	if len(b) == 0 {
		deny()
		return
	}
	var event struct {
		Header struct {
			Token string
			Type  string `json:"event_type"`
		}
		Event struct {
			Operator struct {
				ID string `json:"open_id"`
			}
			Action struct {
				Value json.RawMessage
				Form  json.RawMessage `json:"form_value"`
			}
		}
	}
	var a Action
	if json.Unmarshal(b, &event) != nil ||
		!hmac.Equal([]byte(event.Header.Token), []byte(s.Token)) ||
		event.Header.Type != "card.action.trigger" ||
		!s.Allowed[event.Event.Operator.ID] ||
		len(event.Event.Action.Form) > 0 ||
		plugin.Strict(event.Event.Action.Value, &a) != nil ||
		a.Decision != "approve" && a.Decision != "reject" ||
		a.Hash == "" ||
		a.Plan == "" ||
		a.Revisions == "" {
		deny()
		return
	}
	// Nonce uniqueness and pending -> approved are committed together. No inline price mutation.
	ref := plugin.Approval{Who: event.Event.Operator.ID, Channel: "feishu", At: now.UTC(), ID: "act_" + plugin.Hash([]byte(nonce))}
	if s.Decide(r.Context(), a, ref) != nil {
		deny()
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"toast":{"type":"success","content":"已记录"}}`)
}
