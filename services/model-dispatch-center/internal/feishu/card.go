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
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

const defaultFeishuAPIBase = "https://open.feishu.cn"

type cardSnapshot struct {
	Card     json.RawMessage
	Title    string
	Body     string
	Action   string
	Schema2  bool  `json:",omitempty"`
	Elements []any `json:",omitempty"`
}

type Service struct {
	LoadBatch          func(context.Context, string) (store.Batch, error)
	LoadSnapshot       func(context.Context, string) ([]byte, error)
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
	cards       map[string]cardSnapshot
	cardOrder   []string
}

type Action struct {
	Batch     string `json:"batch_id,omitempty"`
	Item      string `json:"item_id,omitempty"`
	EventKey  string `json:"-"`
	Plan      string `json:"plan_id,omitempty"`
	Hash      string `json:"plan_hash"`
	Revisions string `json:"revisions,omitempty"`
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

func (s *Service) postNative(ctx context.Context, msgType string, contentObj any, uuid string, receipt *string) error {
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
	message := map[string]string{
		"receive_id": s.ReceiveID,
		"msg_type":   msgType,
		"content":    string(plugin.JSON(contentObj)),
	}
	if uuid != "" {
		message["uuid"] = uuid
	}
	payload := plugin.JSON(message)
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
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ID string `json:"message_id"`
		} `json:"data"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&out) != nil || out.Code == nil || *out.Code != 0 {
		code := -1
		if out.Code != nil {
			code = *out.Code
		}
		log.Printf("feishu: postNative %s failed http=%d code=%d msg=%s", msgType, resp.StatusCode, code, out.Msg)
		return bad
	}
	if receipt != nil {
		*receipt = out.Data.ID
	}
	return nil
}

func (s *Service) post(ctx context.Context, v any, receipt ...*string) error {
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
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&out) != nil || out.Code == nil || *out.Code != 0 {
		return bad
	}
	if len(receipt) > 0 {
		var data struct {
			ID string `json:"message_id"`
		}
		if json.Unmarshal(out.Data, &data) == nil {
			*receipt[0] = data.ID
		}
	}
	return nil
}

func (s *Service) Alert(ctx context.Context, text string) error {
	if s.AppID != "" && s.AppSecret != "" && s.ReceiveID != "" {
		return s.postNative(ctx, "text", map[string]string{"text": text}, "", nil)
	}
	return s.post(ctx, map[string]any{"msg_type": "text", "content": map[string]string{"text": text}})
}

func (s *Service) Card(ctx context.Context, p plugin.Proposal, v plugin.Plan) error {
	_, e := s.Deliver(ctx, v.ID, s.Snapshot(p, v))
	return e
}
func (s *Service) Snapshot(p plugin.Proposal, v plugin.Plan) []byte {
	modelName := ""
	if len(p.Observations) > 0 {
		modelName = p.Observations[0].Model
	}
	title := "💰 视频模型调价审批"
	switch p.Action {
	case "cleanup_tiers", "archive_model":
		title = "⚠️ " + p.Kind
	case "upsert_model":
		title = "📦 模型" + p.Kind + "审批"
	case "restore_model":
		title = "🔄 模型恢复审批"
	case "adopt_manual_card":
		title = "🔑 价卡托管审批"
	case "update_llm_default_price":
		title = "💰 语言模型调价审批"
	case "update_media_price":
		title = "💰 媒体渠道调价审批"
	case "delist_model":
		title = "⚠️ 模型下架审批"
	}
	if modelName != "" {
		title += " · " + modelName
	}
	text := strings.TrimSpace(p.Summary)
	if text == "" {
		text = p.Diff
	}
	tables := 0
	display := proposalBodyElements(p, &tables)
	if p.View != nil && len(p.View.Attention) > 0 {
		display = append(display, attentionElements(p.View.Attention)...)
	}
	var meta []string
	if p.View != nil && p.View.GroupNote != "" {
		meta = append(meta, p.View.GroupNote)
	}
	if p.Action != "delist_model" && p.Action != "archive_model" && p.Domain == "video.cc" && len(v.Margin) > 0 {
		meta = append(meta, "路由与毛利底线(≥30%)通过")
	}
	if p.Domain == "media.price" && len(v.Margin) > 0 {
		meta = append(meta, "毛利底线(≥30%)通过")
	}
	meta = append(meta, "有效至 "+formatExpiry(v.Expires))
	elements := append([]any{}, display...)
	elements = append(elements, hrElement(), mdElement("<font color='grey'>"+strings.Join(meta, " · ")+"</font>"))
	if (s.LongConn || (s.Secret != "" && s.Token != "")) && len(s.Allowed) > 0 {
		approveLabel, rejectLabel := "✅ 批准执行", "暂不处理"
		if p.Cleanup() {
			approveLabel, rejectLabel = "批准删除", "拒绝/继续保留"
		}
		if p.Action == "delist_model" {
			approveLabel = "确认下架"
		}
		elements = append(elements, actionRow(
			approveLabel, "primary", Action{Plan: v.ID, Hash: v.Hash, Revisions: string(v.Revisions), Decision: "approve"},
			rejectLabel, "danger", Action{Plan: v.ID, Hash: v.Hash, Revisions: string(v.Revisions), Decision: "reject"},
		))
	} else {
		elements = append(elements, mdElement("<font color='grey'>（当前为仅通知模式，暂未开启卡片按钮审批）</font>"))
	}
	card := cardV2("blue", title, elements)
	return plugin.JSON(cardSnapshot{Title: title, Body: text, Action: p.Action, Schema2: true, Elements: display, Card: plugin.JSON(card)})
}
func (s *Service) Deliver(ctx context.Context, plan string, raw []byte) (string, error) {
	var snap cardSnapshot
	if json.Unmarshal(raw, &snap) != nil || len(snap.Card) == 0 {
		return "", errors.New("审批卡快照损坏")
	}
	s.rememberCard(plan, snap)
	if s.AppID != "" && s.AppSecret != "" && s.ReceiveID != "" {
		var id string
		e := s.postNative(ctx, "interactive", snap.Card, plugin.Hash(plugin.JSON(snap.Card))[:32], &id)
		return id, e
	}
	var id string
	e := s.post(ctx, map[string]any{"msg_type": "interactive", "card": snap.Card}, &id)
	return id, e
}

func (s *Service) rememberCard(planID string, snap cardSnapshot) {
	if planID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cards == nil {
		s.cards = make(map[string]cardSnapshot)
	}
	if _, exists := s.cards[planID]; !exists {
		s.cardOrder = append(s.cardOrder, planID)
		if len(s.cardOrder) > 200 {
			evict := s.cardOrder[0]
			s.cardOrder = s.cardOrder[1:]
			delete(s.cards, evict)
		}
	}
	s.cards[planID] = snap
}

func (s *Service) lookupCard(planID string) (cardSnapshot, bool) {
	if s.LoadSnapshot != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		raw, e := s.LoadSnapshot(ctx, planID)
		var snap cardSnapshot
		if e == nil && json.Unmarshal(raw, &snap) == nil {
			return snap, true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.cards[planID]
	return snap, ok
}

func (s *Service) buildResolvedCard(planID, decision string, handled bool, at time.Time) map[string]any {
	cst := time.FixedZone("CST", 8*3600)
	ts := at.In(cst).Format("15:04:05")
	snap, ok := s.lookupCard(planID)

	template := "grey"
	title := "⌛ 该审批已处理或已失效"
	statusLine := fmt.Sprintf("⌛ 状态（%s）：该方案此前已处理、已过期或版本已更新，按钮已失效。请查看最新的审批卡片或上线结果通知。", ts)
	if handled {
		if decision == "reject" {
			template = "grey"
			title = "🚫 已拒绝审批"
			statusLine = fmt.Sprintf("🚫 处理结果（%s）：您已拒绝本次方案，未改动任何线上配置（按钮已锁定）。", ts)
		} else {
			template = "green"
			title = "✅ 已批准执行"
			statusLine = fmt.Sprintf("✅ 处理结果（%s）：已批准执行，实际发布结果请以核验通知为准（按钮已锁定）。", ts)
			if snap.Action == "delist_model" {
				title = "✅ 已确认下架"
				statusLine = fmt.Sprintf("✅ 处理结果（%s）：您已确认下架，系统正在执行并同步模型广场状态（按钮已锁定，无需重复点击）。", ts)
			}
		}
	}
	if ok && snap.Title != "" {
		if _, suffix, found := strings.Cut(snap.Title, " · "); found {
			title += " · " + suffix
		}
	}

	if ok && snap.Schema2 {
		elements := append([]any{}, snap.Elements...)
		if len(elements) > 0 {
			elements = append(elements, hrElement())
		}
		elements = append(elements, mdElement("**"+statusLine+"**"))
		return cardV2(template, title, elements)
	}

	elements := []any{}
	if ok && snap.Body != "" {
		elements = append(elements,
			map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": snap.Body}},
			map[string]any{"tag": "hr"},
		)
	}
	elements = append(elements, map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": statusLine}})
	return map[string]any{
		"config":   map[string]any{"wide_screen_mode": true, "update_multi": true},
		"header":   map[string]any{"template": template, "title": map[string]string{"tag": "plain_text", "content": title}},
		"elements": elements,
	}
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
		!a.Valid() {
		deny()
		return
	}
	// Nonce uniqueness and pending -> approved are committed together. No inline price mutation.
	ref := plugin.Approval{Who: event.Event.Operator.ID, Channel: "feishu", At: now.UTC(), ID: "act_" + plugin.Hash([]byte(nonce))}
	a.EventKey = nonce
	result := s.Decide(r.Context(), a, ref)
	if errors.Is(result, Invalid) {
		deny()
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.response(a, result, ref.At))
}
