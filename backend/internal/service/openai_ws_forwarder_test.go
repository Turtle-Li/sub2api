package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestIsOpenAIWSTokenEvent_TerminalEventsExcluded 覆盖 isOpenAIWSTokenEvent 的回归用例。
// 重点验证终止事件（response.completed / response.done）不再被当作 token event，
// 否则当上游没有可识别的 delta 时，firstTokenMs 会被填到终止时刻，
// 等于把"总耗时"误报为"首 token 延迟"（issue #2651）。
func TestIsOpenAIWSTokenEvent_TerminalEventsExcluded(t *testing.T) {
	cases := []struct {
		name      string
		eventType string
		want      bool
	}{
		{name: "empty", eventType: "", want: false},
		{name: "whitespace_trimmed_empty", eventType: "   ", want: false},

		{name: "response.created", eventType: "response.created", want: false},
		{name: "response.in_progress", eventType: "response.in_progress", want: false},
		{name: "response.output_item.added", eventType: "response.output_item.added", want: false},
		{name: "response.output_item.done", eventType: "response.output_item.done", want: false},

		{name: "terminal_response.completed", eventType: "response.completed", want: false},
		{name: "terminal_response.done", eventType: "response.done", want: false},
		{name: "terminal_response.completed_padded", eventType: "  response.completed  ", want: false},
		{name: "terminal_response.done_padded", eventType: "  response.done  ", want: false},

		{name: "delta_text", eventType: "response.output_text.delta", want: true},
		{name: "delta_audio_transcript", eventType: "response.audio_transcript.delta", want: true},
		{name: "delta_function_call_arguments", eventType: "response.function_call_arguments.delta", want: true},

		{name: "output_text_done", eventType: "response.output_text.done", want: true},
		{name: "output_text_annotation_added", eventType: "response.output_text.annotation.added", want: true},

		{name: "output_audio_done", eventType: "response.output_audio.done", want: true},

		{name: "reasoning_summary_delta", eventType: "response.reasoning_summary_text.delta", want: true},

		{name: "unrelated_event_error", eventType: "error", want: false},
		{name: "unknown_event_without_match", eventType: "response.reasoning_summary_part.added", want: false},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := isOpenAIWSTokenEvent(tc.eventType)
			require.Equal(t, tc.want, got, "isOpenAIWSTokenEvent(%q)", tc.eventType)
		})
	}
}

func TestOpenAIWSIngressEventStartsUnsafeOutput(t *testing.T) {
	cases := []struct {
		eventType string
		want      bool
	}{
		{eventType: "response.created", want: false},
		{eventType: "response.in_progress", want: false},
		{eventType: "response.queued", want: false},
		{eventType: "response.metadata", want: true},
		{eventType: "codex.rate_limits", want: true},
		{eventType: "rate_limits.updated", want: true},
		{eventType: "codex.response.metadata", want: true},
		{eventType: "error", want: false},
		{eventType: "response.output_text.delta", want: true},
		{eventType: "response.output_item.added", want: true},
		{eventType: "response.completed", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.eventType, func(t *testing.T) {
			require.Equal(t, tc.want, openAIWSIngressEventStartsUnsafeOutput(tc.eventType, nil))
		})
	}
}

func TestOpenAIWSPhase1UsageLimitHelpers(t *testing.T) {
	t.Run("stream semantic status classifies usage_limit and insufficient_quota as 429", func(t *testing.T) {
		usageLimitBody := []byte(`{"type":"response.failed","response":{"error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"The usage limit has been reached"}}}`)
		require.Equal(t, http.StatusTooManyRequests, openAIStreamFailedEventSemanticStatus(usageLimitBody, "The usage limit has been reached"))
		require.True(t, openAIStreamFailedEventShouldFailover(usageLimitBody, "The usage limit has been reached"))
		require.True(t, openAIStreamErrorEventShouldFailover(usageLimitBody, "The usage limit has been reached"))

		quotaBody := []byte(`{"type":"error","error":{"code":"insufficient_quota","type":"insufficient_quota","message":"quota exceeded"}}`)
		require.Equal(t, http.StatusTooManyRequests, openAIStreamFailedEventSemanticStatus(quotaBody, "quota exceeded"))
		require.True(t, openAIStreamErrorEventShouldFailover(quotaBody, "quota exceeded"))
	})

	t.Run("parseOpenAIWSFailureEventFields reads response.failed error fields", func(t *testing.T) {
		payload := []byte(`{"type":"response.failed","response":{"id":"resp_1","error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"The usage limit has been reached"}}}`)
		code, errType, msg := parseOpenAIWSFailureEventFields("response.failed", payload)
		require.Equal(t, "usage_limit_reached", code)
		require.Equal(t, "usage_limit_reached", errType)
		require.Equal(t, "The usage limit has been reached", msg)
	})

	t.Run("openAIWSIngressTurnCanFailoverInPlace checks turn, previous_response_id, and tool coverage", func(t *testing.T) {
		plain := []byte(`{"type":"response.create","model":"gpt-5.1","input":"hello"}`)
		selfContained := []byte(`{"type":"response.create","model":"gpt-5.1","input":[{"type":"function_call","call_id":"c1","name":"ls","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"ok"}]}`)
		orphan := []byte(`{"type":"response.create","model":"gpt-5.1","input":[{"type":"function_call_output","call_id":"c_missing","output":"ok"}]}`)

		require.True(t, openAIWSIngressTurnCanFailoverInPlace(1, "", plain))
		require.True(t, openAIWSIngressTurnCanFailoverInPlace(1, "", selfContained))
		require.False(t, openAIWSIngressTurnCanFailoverInPlace(1, "", orphan))
		require.False(t, openAIWSIngressTurnCanFailoverInPlace(1, "resp_prev", selfContained))
		require.False(t, openAIWSIngressTurnCanFailoverInPlace(2, "", selfContained))
	})

	t.Run("isCPRPoolQuotaExhaustedBody and extractOpenAIWSJSONEventHeaders", func(t *testing.T) {
		cprBody := []byte(`{"type":"error","headers":{"x-codex-primary-used-percent":"100"},"error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"No eligible gateway account has quota for this request."}}`)
		require.True(t, isCPRPoolQuotaExhaustedBody(cprBody))
		require.True(t, isCPRPoolQuotaExhaustedBody([]byte(`{"error":{"message":"All eligible accounts have exhausted their quota."}}`)))
		require.False(t, isCPRPoolQuotaExhaustedBody([]byte(`{"error":{"message":"ordinary error"}}`)))
		hdrs := extractOpenAIWSJSONEventHeaders(cprBody)
		require.Equal(t, "100", hdrs.Get("x-codex-primary-used-percent"))
	})
}

func TestOpenAIWSCapacityShedErrorClassification(t *testing.T) {
	cases := []struct {
		name    string
		code    string
		typ     string
		message string
		want    bool
	}{
		{name: "server overloaded code", code: "server_is_overloaded", want: true},
		{name: "slow down code", code: "slow_down", want: true},
		{name: "overloaded message", message: "Our servers are currently overloaded. Please try again later.", want: true},
		{name: "our servers overloaded message", message: "Our servers are overloaded. Please try again later.", want: true},
		{name: "singular server overloaded message", message: "The server is overloaded. Please retry.", want: true},
		{name: "slow down message", message: "Please slow down and retry later.", want: true},
		{name: "model capacity message", message: "Selected model is at capacity. Please try a different model.", want: true},
		{name: "ordinary server error", code: "server_error", typ: "server_error", message: "Internal error", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isOpenAIWSCapacityShedError(tc.code, tc.typ, tc.message))
		})
	}
	require.Equal(t, http.StatusServiceUnavailable, openAIWSErrorHTTPStatusFromRaw("server_is_overloaded", ""))
	require.Equal(t, http.StatusServiceUnavailable, openAIWSErrorHTTPStatusFromRaw("slow_down", ""))
	require.Equal(t, http.StatusServiceUnavailable, openAIWSErrorHTTPStatusFromEventFields("", "", "Our servers are overloaded. Please try again later."))
	require.Equal(t, http.StatusServiceUnavailable, openAIWSErrorHTTPStatus([]byte(`{"type":"error","error":{"message":"Our servers are overloaded. Please try again later."}}`)))
	require.Equal(t, http.StatusTooManyRequests, openAIWSErrorHTTPStatusFromEventFields("rate_limit_exceeded", "rate_limit_error", "Rate limit reached; please slow down."))
	require.False(t, isOpenAIWSRequestScopedCapacityShed("rate_limit_exceeded", "rate_limit_error", "Rate limit reached; please slow down."))
	require.True(t, isOpenAIWSRequestScopedCapacityShed("", "", "Our servers are overloaded. Please try again later."))
}

func TestOpenAIWSCapacityShedIsRecordedForOps(t *testing.T) {
	payload := []byte(`{"type":"error","error":{"code":"server_is_overloaded","type":"service_unavailable_err","message":"Our servers are currently overloaded. Please try again later."}}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	svc := &OpenAIGatewayService{}
	svc.recordOpenAIStreamUpstreamError(c, &Account{ID: 7, Platform: PlatformOpenAI, Name: "oauth-pro"}, false, "", "ws_error_event", payload, "Our servers are currently overloaded. Please try again later.")

	status, ok := c.Get(OpsUpstreamStatusCodeKey)
	require.True(t, ok)
	require.Equal(t, http.StatusServiceUnavailable, status)
	rawEvents, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := rawEvents.([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 1)
	require.Equal(t, "ws_error_event", events[0].Kind)
	require.Equal(t, int64(7), events[0].AccountID)
}

// TestOpenAIWSCyberPolicyMark_ResponseFailed 验证 WS 路径 response.failed cyber_policy 标记逻辑。
//
// 全量转发循环（forwardOpenAIWSV2 / sendAndRelay）依赖真实 WebSocket 连接，
// 无法在单元测试中驱动。本测试通过直接调用转发循环内使用的两个函数
// detectOpenAICyberPolicy + MarkOpsCyberPolicy，覆盖「从 response.failed 帧
// 到 gin context 写入」的完整调用序列，等同于循环体内对应代码段的逻辑验证。
// 全量 WS 端到端覆盖由后续集成测试（Task 12 handler 编排）承担。
func TestOpenAIWSCyberPolicyMark_ResponseFailed(t *testing.T) {
	// 构造一个真实的 response.failed 帧（cyber_policy 命中路径）。
	payload := []byte(`{"type":"response.failed","response":{"id":"resp_abc","status":"failed","error":{"code":"cyber_policy","message":"Request blocked by content policy."}}}`)

	// 验证 detectOpenAICyberPolicy 能从 response.error.code 路径识别。
	hit, code, msg := detectOpenAICyberPolicy(payload)
	require.True(t, hit, "detectOpenAICyberPolicy should return true for cyber_policy payload")
	require.Equal(t, "cyber_policy", code)
	require.Equal(t, "Request blocked by content policy.", msg)

	// 构造 gin test context，模拟转发循环调用 MarkOpsCyberPolicy。
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	usage := OpenAIUsage{InputTokens: 42, OutputTokens: 7}
	MarkOpsCyberPolicy(c, CyberPolicyMark{
		Code:           code,
		Message:        msg,
		Body:           truncateString(string(payload), 4096),
		UpstreamStatus: 200,
		UpstreamInTok:  usage.InputTokens,
		UpstreamOutTok: usage.OutputTokens,
	})

	mark := GetOpsCyberPolicy(c)
	require.NotNil(t, mark, "GetOpsCyberPolicy should return non-nil after MarkOpsCyberPolicy")
	require.Equal(t, "cyber_policy", mark.Code)
	require.Equal(t, "Request blocked by content policy.", mark.Message)
	require.Equal(t, 200, mark.UpstreamStatus)
	require.Equal(t, 42, mark.UpstreamInTok)
	require.Equal(t, 7, mark.UpstreamOutTok)

	// 验证幂等性：再次标记不覆盖首个。
	MarkOpsCyberPolicy(c, CyberPolicyMark{Code: "cyber_policy", Message: "second call"})
	require.Equal(t, "Request blocked by content policy.", GetOpsCyberPolicy(c).Message, "second MarkOpsCyberPolicy call must not overwrite first")
}

// TestOpenAIWSCyberPolicyMark_NonCyberPayload 验证非 cyber_policy 的 response.failed 不触发标记。
func TestOpenAIWSCyberPolicyMark_NonCyberPayload(t *testing.T) {
	payload := []byte(`{"type":"response.failed","response":{"id":"resp_xyz","status":"failed","error":{"code":"server_error","message":"Internal error"}}}`)

	hit, _, _ := detectOpenAICyberPolicy(payload)
	require.False(t, hit, "detectOpenAICyberPolicy should return false for non-cyber_policy error code")
}

func TestOpenAIForwardResultSucceededForScheduling_TerminalEvents(t *testing.T) {
	tests := []struct {
		name     string
		result   *OpenAIForwardResult
		expected bool
	}{
		{name: "nil legacy result", result: nil, expected: true},
		{name: "non websocket zero value", result: &OpenAIForwardResult{}, expected: true},
		{name: "websocket legacy empty terminal", result: &OpenAIForwardResult{OpenAIWSMode: true}, expected: true},
		{name: "completed", result: &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.completed"}, expected: true},
		{name: "done", result: &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.done"}, expected: true},
		{name: "failed", result: &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.failed"}, expected: false},
		{name: "incomplete", result: &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.incomplete"}, expected: false},
		{name: "cancelled", result: &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.cancelled"}, expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.result.SucceededForScheduling())
		})
	}
}

func TestOpenAIWSTerminalEvent_ResponseFailedRecordsModelTransient(t *testing.T) {
	svc := &OpenAIGatewayService{}
	svc.rateLimitService = NewRateLimitService(transientCooldownAccountRepo{}, nil, &config.Config{}, nil, nil)
	account := &Account{ID: 5201, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	payload := []byte(`{"type":"response.failed","response":{"error":{"code":"server_error","message":"Internal error"}}}`)

	for range 2 {
		terminalEvent := svc.handleOpenAIWSTerminalTransientFailure(context.Background(), account, "gpt-5.5", http.Header{}, payload)
		require.Equal(t, "response.failed", terminalEvent)
	}

	require.True(t, svc.isOpenAIAccountModelRuntimeBlocked(account, "gpt-5.5"))
}

func TestOpenAIWSTerminalCapacityFailuresTripAccountCooldown(t *testing.T) {
	repo := &capacityShedRepoStub{}
	cfg := &config.Config{}
	cfg.RateLimit.OverloadCooldownMinutes = 6
	rateLimits := NewRateLimitService(repo, nil, cfg, nil, nil)
	svc := &OpenAIGatewayService{
		cfg:                cfg,
		rateLimitService:   rateLimits,
		openaiCapacityShed: newOpenAICapacityShedState(8),
	}
	rateLimits.SetAccountRuntimeBlocker(svc)
	account := &Account{ID: 5204, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	payload := []byte(`{"type":"response.failed","response":{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}}`)

	for range openAICapacityShedThreshold {
		require.Equal(t, "response.failed", svc.handleOpenAIWSTerminalTransientFailure(context.Background(), account, "gpt-5.6-sol", http.Header{}, payload))
	}
	require.Equal(t, 1, repo.overloadCalls)
	require.True(t, svc.isOpenAIAccountRuntimeBlocked(account))
}

func TestOpenAIWSTerminalSuccessClearsProxyCapacityObservation(t *testing.T) {
	proxyID := int64(5205)
	account := &Account{ID: 5205, Platform: PlatformOpenAI, Type: AccountTypeOAuth, ProxyID: &proxyID}
	svc := &OpenAIGatewayService{openaiCapacityShed: newOpenAICapacityShedState(8)}
	svc.openaiProxyStreamCircuit = newOpenAIProxyStreamCircuit(openAIProxyStreamCircuitSettings{
		failureThreshold: 2,
		failureWindow:    time.Minute,
		quarantineTTL:    10 * time.Minute,
		maxEntries:       16,
	})
	failed := []byte(`{"type":"response.failed","response":{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}}`)
	completed := []byte(`{"type":"response.completed","response":{"id":"resp_ok","status":"completed"}}`)

	svc.handleOpenAIWSTerminalTransientFailure(context.Background(), account, "gpt-5.6-sol", http.Header{}, failed)
	require.Equal(t, "response.completed", svc.handleOpenAIWSTerminalTransientFailure(context.Background(), account, "gpt-5.6-sol", http.Header{}, completed))
	svc.handleOpenAIWSTerminalTransientFailure(context.Background(), account, "gpt-5.6-sol", http.Header{}, failed)
	require.False(t, svc.isOpenAIProxyStreamQuarantined(context.Background(), account))
}

func TestOpenAIWSErrorEvent_ServerErrorRecordsModelTransient(t *testing.T) {
	svc := &OpenAIGatewayService{}
	svc.rateLimitService = NewRateLimitService(transientCooldownAccountRepo{}, nil, &config.Config{}, nil, nil)
	account := &Account{ID: 5203, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	payload := []byte(`{"type":"error","error":{"code":"server_error","type":"server_error","message":"Internal error"}}`)

	for range 2 {
		svc.handleOpenAIWSErrorEventTransientFailure(context.Background(), account, "gpt-5.5", http.Header{}, payload)
	}

	require.True(t, svc.isOpenAIAccountModelRuntimeBlocked(account, "gpt-5.5"))
}

func TestOpenAIWSPayloadTransientStatus_Explicit529IsNotModelTransient(t *testing.T) {
	payload := []byte(`{"type":"response.failed","response":{"error":{"status_code":529,"code":"server_error","message":"overloaded"}}}`)

	require.Zero(t, openAIWSPayloadTransientStatus(payload))
}

func TestOpenAIWSDial5xxRecordsModelTransient(t *testing.T) {
	svc := &OpenAIGatewayService{}
	svc.rateLimitService = NewRateLimitService(transientCooldownAccountRepo{}, nil, &config.Config{}, nil, nil)
	account := &Account{ID: 5202, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	dialErr := &openAIWSDialError{
		StatusCode:      http.StatusBadGateway,
		ResponseHeaders: http.Header{"X-Request-Id": []string{"req-ws-502"}},
		ResponseBody:    []byte(`{"error":{"message":"bad gateway"}}`),
	}

	for range 2 {
		svc.handleOpenAIWSDialTransientFailure(context.Background(), account, "gpt-5.5", dialErr)
	}

	require.Eventually(t, func() bool {
		return svc.isOpenAIAccountModelRuntimeBlocked(account, "gpt-5.5")
	}, time.Second, 10*time.Millisecond)
}

// TestIsOpenAIWSTokenEvent_DisjointWithTerminal 守护「token 事件集合与终止事件集合互斥」的不变量。
// firstTokenMs 的计算依赖于 isTokenEvent && !isTerminalEvent；
// 若两者再次出现交集，则 issue #2651 描述的 latency 误报会重现。
func TestIsOpenAIWSTokenEvent_DisjointWithTerminal(t *testing.T) {
	terminalEvents := []string{
		"response.completed",
		"response.done",
		"response.failed",
		"response.incomplete",
		"response.cancelled",
		"response.canceled",
	}
	for _, ev := range terminalEvents {
		ev := ev
		t.Run(ev, func(t *testing.T) {
			require.True(t, isOpenAIWSTerminalEvent(ev), "expected terminal event %q to be classified as terminal", ev)
			require.False(t, isOpenAIWSTokenEvent(ev), "terminal event %q must NOT be classified as token event (issue #2651)", ev)
		})
	}
}

func TestSanitizeOpenAIWSCrossAccountReplayItems(t *testing.T) {
	t.Run("drops all reasoning and strips upstream id and status while backfilling tool call_id", func(t *testing.T) {
		origOpaque := json.RawMessage(`{"type":"reasoning","id":"rs_1","encrypted_content":"enc_1"}`)
		origSummary := json.RawMessage(`{"type":"reasoning","id":"rs_2","encrypted_content":"enc_2","content":null,"summary":[{"type":"summary_text","text":"plan"}]}`)
		origMsg := json.RawMessage(`{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"ok"}]}`)
		origToolWithCallID := json.RawMessage(`{"type":"function_call","id":"fc_1","call_id":"call_1","status":"completed","name":"inspect","arguments":"{}"}`)
		origToolMissingCallID := json.RawMessage(`{"type":"function_call","id":"fc_fallback","status":"completed","name":"lookup","arguments":"{}"}`)
		origWebSearch := json.RawMessage(`{"type":"web_search_call","id":"ws_1","status":"completed"}`)
		origMCPCall := json.RawMessage(`{"type":"mcp_call","id":"mcp_1","status":"completed","name":"docs","arguments":"{}"}`)
		origCompactionPlain := json.RawMessage(`{"type":"compaction","summary":"plain"}`)
		input := []json.RawMessage{
			origOpaque,
			origSummary,
			origMsg,
			origToolWithCallID,
			origToolMissingCallID,
			origWebSearch,
			origMCPCall,
			origCompactionPlain,
		}

		sanitized, safe := sanitizeOpenAIWSCrossAccountReplayItems(input)
		require.True(t, safe)
		require.Len(t, sanitized, 6)
		// Message: strips id and status, keeps role/content.
		require.False(t, gjson.GetBytes(sanitized[0], "id").Exists())
		require.False(t, gjson.GetBytes(sanitized[0], "status").Exists())
		require.Equal(t, "ok", gjson.GetBytes(sanitized[0], "content.0.text").String())
		// Function call with call_id: strips id/status, preserves call_id.
		require.False(t, gjson.GetBytes(sanitized[1], "id").Exists())
		require.False(t, gjson.GetBytes(sanitized[1], "status").Exists())
		require.Equal(t, "call_1", gjson.GetBytes(sanitized[1], "call_id").String())
		// Function call without call_id: backfills call_id from id before deleting id.
		require.False(t, gjson.GetBytes(sanitized[2], "id").Exists())
		require.False(t, gjson.GetBytes(sanitized[2], "status").Exists())
		require.Equal(t, "fc_fallback", gjson.GetBytes(sanitized[2], "call_id").String())
		// Web search call: strips id/status.
		require.False(t, gjson.GetBytes(sanitized[3], "id").Exists())
		require.False(t, gjson.GetBytes(sanitized[3], "status").Exists())
		require.Equal(t, "web_search_call", gjson.GetBytes(sanitized[3], "type").String())
		// MCP call: strips id/status while preserving name/arguments.
		require.False(t, gjson.GetBytes(sanitized[4], "id").Exists())
		require.False(t, gjson.GetBytes(sanitized[4], "status").Exists())
		require.Equal(t, "docs", gjson.GetBytes(sanitized[4], "name").String())
		// Plain compaction without encrypted_content passes through unchanged.
		require.Equal(t, string(origCompactionPlain), string(sanitized[5]))
		// Must not mutate original bytes in place.
		require.Contains(t, string(origMsg), "msg_1")
		require.Contains(t, string(origToolMissingCallID), "fc_fallback")
	})

	t.Run("rejects encrypted compaction items", func(t *testing.T) {
		for _, typ := range []string{"compaction", "compaction_summary"} {
			items := []json.RawMessage{
				json.RawMessage(`{"type":"` + typ + `","id":"cmp_1","encrypted_content":"secret"}`),
			}
			sanitized, safe := sanitizeOpenAIWSCrossAccountReplayItems(items)
			require.False(t, safe, "type=%s", typ)
			require.Nil(t, sanitized)
		}
	})

	t.Run("rejects item_reference items", func(t *testing.T) {
		items := []json.RawMessage{
			json.RawMessage(`{"type":"item_reference","id":"msg_old"}`),
		}
		sanitized, safe := sanitizeOpenAIWSCrossAccountReplayItems(items)
		require.False(t, safe)
		require.Nil(t, sanitized)
	})
}

func TestOpenAIWSIngressFailoverHistoryBudgetAndDegrade(t *testing.T) {
	t.Run("enforces per-connection and process limits and releases cleanly", func(t *testing.T) {
		var proc responsesWSBridgeProcessHistory
		h1 := newOpenAIWSIngressFailoverHistoryWithLimits(&proc, 512, 768)
		h2 := newOpenAIWSIngressFailoverHistoryWithLimits(&proc, 512, 768)

		require.True(t, h1.reserve(400))
		require.Equal(t, int64(400), proc.bytes.Load())
		require.False(t, h1.reserve(200), "must enforce per-connection cap")
		require.Equal(t, int64(400), proc.bytes.Load())

		require.True(t, h2.reserve(300))
		require.Equal(t, int64(700), proc.bytes.Load())
		require.False(t, h2.reserve(100), "must enforce shared process cap")

		require.True(t, h1.resize(150))
		require.Equal(t, int64(450), proc.bytes.Load())
		h1.close()
		h2.close()
		require.Zero(t, proc.bytes.Load(), "process budget must return to zero after close")
	})

	t.Run("ctx_pool degrades to nil retryPayload on history overflow without breaking turn 1", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cfg := newOpenAIWSExecutionScopeTestConfig()
		cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 30
		up := newStagedPassthroughConn()
		pool := newOpenAIWSConnPool(cfg)
		pool.setClientDialerForTest(&stagedPassthroughDialer{conn: up})
		defer pool.Close()

		svc := newPassthroughLifecycleService(cfg, up)
		svc.openaiWSPool = pool
		account := passthroughLifecycleAccount()
		account.Extra["openai_apikey_responses_websockets_v2_mode"] = OpenAIWSIngressModeCtxPool

		var proc responsesWSBridgeProcessHistory
		tinyHistory := newOpenAIWSIngressFailoverHistoryWithLimits(&proc, 64, 64)
		var proxyErr error
		proxyErrCh := make(chan error, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, nil)
			if err != nil {
				proxyErrCh <- err
				return
			}
			defer func() { _ = conn.CloseNow() }()
			_, firstMsg, err := conn.Read(ctx)
			if err != nil {
				proxyErrCh <- err
				return
			}
			ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ginCtx.Request = r.Clone(ctx)
			proxyErrCh <- svc.ProxyResponsesWebSocketFromClient(ctx, ginCtx, conn, account, "sk-test", firstMsg, &OpenAIWSIngressHooks{
				ingressFailoverHistory: tinyHistory,
			})
		}))
		defer server.Close()

		cli, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		require.NoError(t, err)
		defer func() { _ = cli.CloseNow() }()

		// Turn 1 exceeds the 64-byte failover history budget, yet completes normally.
		require.NoError(t, cli.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"`+strings.Repeat("a", 120)+`"}`)))
		turn1Done := `{"type":"response.completed","response":{"id":"resp_tiny_1","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":5,"output_tokens":2}}}`
		up.Send(turn1Done)
		frame, err := readPassthroughLifecycleFrame(t, cli, 3*time.Second)
		require.NoError(t, err)
		require.JSONEq(t, turn1Done, string(frame))

		// Turn 2 references resp_tiny_1 and hits usage_limit_reached -> must degrade to nil retryPayload (1013).
		require.NoError(t, cli.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_tiny_1","input":"next"}`)))
		up.Send(`{"type":"error","error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"limit"}}`)

		select {
		case proxyErr = <-proxyErrCh:
		case <-time.After(3 * time.Second):
			t.Fatal("proxy did not exit")
		}
		var failoverErr *UpstreamFailoverError
		require.ErrorAs(t, proxyErr, &failoverErr)
		retryPayload, isCurrentTurn := OpenAIWSCurrentTurnRetryPayload(proxyErr)
		require.True(t, isCurrentTurn)
		require.Nil(t, retryPayload, "overflowed history must degrade to nil retryPayload")
		require.Zero(t, proc.bytes.Load(), "process budget must be fully released after proxy exits")
	})

	t.Run("oauth without web search keeps full same-account replay items when failover budget overflows", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cfg := newOpenAIWSExecutionScopeTestConfig()
		cfg.Gateway.OpenAIWS.OAuthEnabled = true
		cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 30
		up := newStagedPassthroughConn()
		pool := newOpenAIWSConnPool(cfg)
		pool.setClientDialerForTest(&stagedPassthroughDialer{conn: up})
		defer pool.Close()

		svc := newPassthroughLifecycleService(cfg, up)
		svc.openaiWSPool = pool
		account := &Account{
			ID:          77,
			Name:        "oauth-ctx-pool-b1",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Credentials: map[string]any{"access_token": "tok-test", "api_key": "tok-test"},
			Extra: map[string]any{
				"responses_websockets_v2_enabled": true,
				"responses_websockets_v2_mode":    OpenAIWSIngressModeCtxPool,
			},
		}

		var proc responsesWSBridgeProcessHistory
		tinyHistory := newOpenAIWSIngressFailoverHistoryWithLimits(&proc, 64, 64)
		turnResults := make(chan *OpenAIForwardResult, 1)
		proxyErrCh := make(chan error, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, nil)
			if err != nil {
				proxyErrCh <- err
				return
			}
			defer func() { _ = conn.CloseNow() }()
			_, firstMsg, err := conn.Read(ctx)
			if err != nil {
				proxyErrCh <- err
				return
			}
			ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ginCtx.Request = r.Clone(ctx)
			proxyErrCh <- svc.ProxyResponsesWebSocketFromClient(ctx, ginCtx, conn, account, "tok-test", firstMsg, &OpenAIWSIngressHooks{
				ingressFailoverHistory: tinyHistory,
				AfterTurn: func(_ int, res *OpenAIForwardResult, _ error) {
					turnResults <- res
				},
			})
		}))
		defer server.Close()

		cli, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		require.NoError(t, err)
		defer func() { _ = cli.CloseNow() }()

		// Turn 1 declares no web_search tool (so lease.initializedWithoutWebSearch() is true)
		// and exceeds the 64-byte cross-account failover budget.
		require.NoError(t, cli.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":false,"input":"`+strings.Repeat("x", 120)+`"}`)))
		turn1Done := `{"type":"response.completed","response":{"id":"resp_oauth_1","model":"gpt-5.1","output":[{"type":"reasoning","id":"rs_o1","summary":[{"type":"summary_text","text":"keep reasoning"}]},{"type":"message","id":"msg_o1","role":"assistant","content":[{"type":"output_text","text":"assistant reply"}]},{"type":"function_call","id":"fc_o1","call_id":"call_o1","name":"inspect","arguments":"{}"}],"usage":{"input_tokens":10,"output_tokens":5}}}`
		up.Send(turn1Done)
		frame, err := readPassthroughLifecycleFrame(t, cli, 3*time.Second)
		require.NoError(t, err)
		require.JSONEq(t, turn1Done, string(frame))

		select {
		case res := <-turnResults:
			require.NotNil(t, res)
			require.True(t, res.wsAccountFailoverReplayOverflow, "cross-account failover history must mark overflow")
			require.True(t, res.wsReplayInputExists, "same-account OAuth replay input must stay populated")
			require.Len(t, res.wsReplayInput, 3, "same-account OAuth replay must retain reasoning, assistant message, and function_call")
			require.Contains(t, string(res.wsReplayInput[0]), "keep reasoning")
			require.Contains(t, string(res.wsReplayInput[1]), "assistant reply")
			require.Contains(t, string(res.wsReplayInput[2]), "call_o1")
		case <-time.After(3 * time.Second):
			t.Fatal("did not receive turn result")
		}

		_ = cli.CloseNow()
		select {
		case <-proxyErrCh:
		case <-time.After(3 * time.Second):
			t.Fatal("proxy did not exit")
		}
		require.Zero(t, proc.bytes.Load())
	})
}

func TestCtxPoolBareErrorDefersOpsFailureUntilTerminalOrEOF(t *testing.T) {
	const bareServerErr = `{"type":"error","error":{"type":"server_error","code":"server_error","message":"transient"}}`
	const completed = `{"type":"response.completed","response":{"id":"resp_ok","status":"completed","usage":{"input_tokens":5,"output_tokens":2}}}`
	const incomplete = `{"type":"response.incomplete","response":{"id":"resp_inc","status":"incomplete","usage":{"input_tokens":5,"output_tokens":1}}}`

	for _, tc := range []struct {
		name             string
		followup         string
		wantMarkedFailed bool
	}{
		{name: "bare_server_error_then_completed_does_not_mark_sla_failure", followup: completed, wantMarkedFailed: false},
		{name: "bare_server_error_then_incomplete_marks_ops_failure", followup: incomplete, wantMarkedFailed: true},
		{name: "bare_server_error_then_eof_marks_ops_failure", followup: "", wantMarkedFailed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cfg := newOpenAIWSExecutionScopeTestConfig()
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 30
			up := newStagedPassthroughConn()
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(&stagedPassthroughDialer{conn: up})
			defer pool.Close()

			svc := newPassthroughLifecycleService(cfg, up)
			svc.openaiWSPool = pool
			account := passthroughLifecycleAccount()
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = OpenAIWSIngressModeCtxPool

			type outcome struct {
				err          error
				markedFailed bool
			}
			settled := make(chan outcome, 2)
			server, ended := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
				return &OpenAIWSIngressHooks{AfterTurn: func(_ int, _ *OpenAIForwardResult, err error) {
					failure, marked := GetOpsStreamError(c)
					settled <- outcome{err: err, markedFailed: marked && failure.CountTowardsSLA}
				}}
			})
			defer server.Close()
			cli := dialPassthroughLifecycleClient(t, server)
			defer func() { _ = cli.CloseNow() }()

			up.Send(bareServerErr)
			first, err := readPassthroughLifecycleFrame(t, cli, 3*time.Second)
			require.NoError(t, err)
			require.JSONEq(t, bareServerErr, string(first))

			if tc.followup != "" {
				up.Send(tc.followup)
				second, err := readPassthroughLifecycleFrame(t, cli, 3*time.Second)
				require.NoError(t, err)
				require.JSONEq(t, tc.followup, string(second))
			} else {
				up.Fail(io.ErrUnexpectedEOF)
			}

			select {
			case res := <-settled:
				if tc.followup == "" {
					require.True(t, errors.Is(res.err, io.ErrUnexpectedEOF))
				} else {
					require.NoError(t, res.err)
				}
				require.Equal(t, tc.wantMarkedFailed, res.markedFailed)
			case <-time.After(3 * time.Second):
				t.Fatal("turn did not settle")
			}
			_ = cli.CloseNow()
			select {
			case <-ended:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not exit")
			}
		})
	}
}
