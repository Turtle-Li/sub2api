package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	ag "github.com/Wei-Shaw/sub2api/internal/service/attachment_gateway"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const attachmentReject = `{"type":"error","error":{"code":"invalid_value","type":"invalid_request_error","message":"Unable to download content from the provided URL before the timeout."}}`
const attachmentFailed = `{"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","code":"invalid_value","message":"Error while downloading file."}}}`
const attachmentOK = `{"type":"response.completed","response":{"id":"resp_url_ok","model":"gpt-5.1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":2,"output_tokens":1}}}`

type attachmentStorageFixture struct{}

func (attachmentStorageFixture) Save(context.Context, string, string, []byte) (string, error) {
	return "https://storage.example.test/obj?x=1&y=2", nil
}

func attachmentFixture(t *testing.T, stream bool, limit int64) ([]byte, *OpenAIAttachmentTurn) {
	t.Helper()
	e, err := ag.NewURLExternalizer(ag.URLConfig{Enabled: true, MinBodyBytes: 1}, attachmentStorageFixture{})
	require.NoError(t, err)
	r := e.Externalize(t.Context(), []byte(fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","stream":%t,"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/webp;base64,%s"}]}]}`, stream, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("w"), 1024)))))
	require.NotNil(t, r.Fallback)
	p, _ := new(ag.URLBreaker).Acquire()
	return r.Body, NewOpenAIAttachmentTurn(p, r.Fallback, limit, config.AttachmentGatewayConfig{})
}

func TestOpenAIAttachmentDownloadClassification(t *testing.T) {
	for _, tc := range []struct {
		status  int
		payload string
		want    bool
	}{
		{200, attachmentReject, true}, {200, attachmentFailed, true}, {400, `{"error":{"message":"Timeout while downloading image"}}`, true},
		{400, `{"error":{"code":"invalid_value","message":"Invalid value: 'ultra'"}}`, false},
		{400, `{"error":{"message":"Unsupported image format"}}`, false},
		{400, `{"error":{"code":"content_policy_violation","message":"Error while downloading file."}}`, false},
		{400, `{"message":"Error while downloading file."}`, false}, {429, attachmentReject, false}, {500, attachmentReject, false},
		{200, strings.Replace(attachmentReject, `"error":`, `"status":503,"error":`, 1), false},
		{200, strings.Replace(attachmentReject, "invalid_value", "upstream_unavailable", 1), false},
	} {
		require.Equal(t, tc.want, openAIAttachmentDownloadFailure(tc.status, []byte(tc.payload)), tc.payload)
	}
	var none *OpenAIAttachmentTurn
	require.Nil(t, none.reject(t.Context(), nil, 400, []byte(attachmentReject), true))
	for _, tc := range []string{"oversize", "usage", "committed", "cancel", "other_url", "finish", "plugin", "budget", "passthrough"} {
		t.Run(tc, func(t *testing.T) {
			body, turn := attachmentFixture(t, true, 0)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			failure := attachmentFailed
			switch tc {
			case "oversize":
				turn.maxBytes = int64(len(body) + 2)
			case "usage":
				failure = strings.Replace(failure, `"status":`, `"usage":{"input_tokens":1},"status":`, 1)
			case "committed":
				turn.committed()
			case "plugin":
				turn.guardResponse(ctx, nil, &http.Response{Body: &pluginResponseBody{}})
			case "budget":
				turn.maxCount, turn.maxInline = 1, 128
			case "passthrough":
				turn.observePassthrough(body)
				body = nil
			case "cancel":
				cancel()
			case "other_url":
				body = bytes.ReplaceAll(body, []byte("storage.example.test"), []byte("user.invalid"))
			case "finish":
				turn.Finish(false)
			}
			require.Nil(t, turn.reject(ctx, body, 200, []byte(failure), true))
			if tc == "other_url" {
				require.NotNil(t, turn.fallback)
				turn.Finish(false)
			}
			require.Nil(t, turn.fallback)
		})
	}
}

func attachmentResponse(status int, text string) *http.Response {
	ct := "text/event-stream"
	if status == 400 {
		ct = "application/json"
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(text))}
}

func TestOpenAIAttachmentHTTPRetry(t *testing.T) {
	for _, pass := range []bool{false, true} {
		for _, tc := range []string{"400", "stream", "buffered", "already_written", "heartbeat", "visible_delta", "second_failure", "limit"} {
			t.Run(fmt.Sprintf("pass=%t/%s", pass, tc), func(t *testing.T) {
				body, turn := attachmentFixture(t, tc != "400" && tc != "buffered", 0)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				first := attachmentResponse(200, "data: "+attachmentFailed+"\n\n")
				second := attachmentResponse(200, "data: "+attachmentOK+"\n\n")
				calls := 2
				switch tc {
				case "400":
					first = attachmentResponse(400, attachmentReject)
				case "already_written":
					c.Writer.WriteHeaderNow()
					calls = 1
				case "heartbeat":
					stop := startOpenAISSEKeepalive(c, time.Hour)
					defer stop()
					ka, ok := c.MustGet(openAICompactSSEKeepaliveKey).(*openAICompactSSEKeepalive)
					require.True(t, ok && ka.beat())
					calls = 1
				case "visible_delta":
					first = attachmentResponse(200, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"visible\"}\n\ndata: "+attachmentFailed+"\n\n")
					calls = 1
				case "second_failure":
					second = attachmentResponse(400, attachmentReject)
				case "limit":
					turn.maxBytes = 512
					calls = 1
				}
				up := &httpUpstreamRecorder{responses: []*http.Response{first, second}}
				svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: up, toolCorrector: NewCodexToolCorrector()}
				account := &Account{ID: 88, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "local-test"}, Extra: map[string]any{"openai_passthrough": pass}}
				result, err := svc.Forward(WithOpenAIAttachmentTurn(t.Context(), turn), c, account, body)
				require.Len(t, up.bodies, calls, "%v", err)
				require.Contains(t, string(up.bodies[0]), "storage.example.test")
				if calls == 2 {
					require.Contains(t, string(up.bodies[1]), "data:image/webp;base64,")
					require.NotContains(t, string(up.bodies[1]), "storage.example.test")
				}
				if calls == 2 && tc != "second_failure" {
					require.NoError(t, err)
					require.Equal(t, 2, result.Usage.InputTokens)
					require.NotContains(t, rec.Body.String(), "downloading file")
				} else {
					require.Error(t, err)
				}
			})
		}
	}
}

func TestOpenAIAttachmentWSTurnRetry(t *testing.T) {
	for _, bridge := range []bool{false, true} {
		for _, failedTurn := range []int{1, 2} {
			t.Run(fmt.Sprintf("bridge=%t/turn=%d", bridge, failedTurn), func(t *testing.T) {
				wire, turn := attachmentFixture(t, true, 0)
				probe := &wave1ReadProbe{}
				session, client := newWave1SessionPair(t, probe, nil)
				cfg := newOpenAIWSExecutionScopeTestConfig()
				cfg.Gateway.OpenAIWS.IngressPreviousResponseRecoveryEnabled = true
				pool := newOpenAIWSConnPool(cfg)
				defer pool.Close()
				old := &openAIWSCaptureConn{events: [][]byte{[]byte(`{"type":"response.metadata"}`), []byte(attachmentReject)}}
				fresh := &openAIWSCaptureConn{events: [][]byte{[]byte(attachmentOK)}}
				dialer := &openAIWSQueueDialer{conns: []openAIWSClientConn{old, fresh}}
				pool.setClientDialerForTest(dialer)
				up := &httpUpstreamRecorder{responses: []*http.Response{attachmentResponse(200, "data: "+attachmentFailed+"\n\n"), attachmentResponse(200, "data: "+attachmentOK+"\n\n")}}
				first := wire
				if failedTurn == 2 {
					first = []byte(wave1ServiceCreate)
					wire = bytes.Replace(wire, []byte(`{"type":`), []byte(`{"previous_response_id":"resp_first","type":`), 1)
					previous := strings.Replace(attachmentOK, "resp_url_ok", "resp_first", 1)
					if !bridge {
						// The API-key pool retains tool output, not assistant messages.
						// An empty output makes the parent provably reconstructible.
						previous = `{"type":"response.completed","response":{"id":"resp_first","model":"gpt-5.1","output":[],"usage":{"input_tokens":2}}}`
					}
					old.events = append([][]byte{[]byte(previous)}, old.events...)
					up.responses = append([]*http.Response{attachmentResponse(200, "data: "+previous+"\n\n")}, up.responses...)
				}
				account := &Account{ID: 88, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "local-test"}, Extra: map[string]any{"responses_websockets_v2_enabled": true}}
				if bridge {
					cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
					account.Type = AccountTypeOAuth
					account.Extra["openai_oauth_responses_websockets_v2_mode"] = OpenAIWSIngressModeHTTPBridge
				}
				svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: up, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				settled := make(chan wave1TurnSettlement, 4)
				done := make(chan error, 1)
				admissions, transforms := 0, 0
				hooks := &OpenAIWSIngressHooks{ClientSession: session,
					AttachmentTurn: func(n int) *OpenAIAttachmentTurn {
						if n == failedTurn {
							return turn
						}
						return nil
					},
					BeforeTurn:       func(int) error { admissions++; return nil },
					TransformRequest: func(_ int, _ []byte, _ string) ([]byte, error) { transforms++; return wire, nil },
					AfterTurn: func(n int, r *OpenAIForwardResult, err error) {
						settled <- wave1TurnSettlement{turn: n, result: r, err: err}
					},
				}
				go func() {
					done <- svc.ProxyResponsesWebSocketFromClient(ctx, newWave1PreemptContext(), session.conn, account, "local-test", first, hooks)
				}()
				for n := 1; n <= failedTurn; n++ {
					if n > 1 {
						next := strings.Replace(wave1ServiceCreate, `{"type":`, `{"previous_response_id":"resp_first","type":`, 1)
						writeOpenAIWSExecutionScopeRequest(t, client, next)
					}
					select {
					case err := <-done:
						t.Fatalf("unexpected end: %v", err)
					case v := <-settled:
						require.NoError(t, v.err)
						require.Equal(t, n, v.turn)
						require.NotNil(t, v.result)
						require.Equal(t, 2, v.result.Usage.InputTokens)
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
					_, event, err := client.Read(ctx)
					require.NoError(t, err)
					require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
				}
				_ = client.CloseNow()
				_ = wave1Receive(t, done, 2*time.Second)
				require.Empty(t, settled)
				require.Zero(t, probe.foreign.Load())
				require.Equal(t, failedTurn, admissions)
				require.Equal(t, failedTurn-1, transforms)
				if bridge {
					require.Len(t, up.bodies, failedTurn+1)
					require.Contains(t, string(up.bodies[failedTurn]), "data:image/webp;base64,")
					if failedTurn == 2 {
						require.Contains(t, string(up.bodies[failedTurn]), "hello")
						require.NotContains(t, string(up.bodies[failedTurn]), "previous_response_id")
					}
				} else {
					require.Equal(t, 2, dialer.DialCount())
					require.True(t, old.closed)
					require.Len(t, fresh.writes, 1)
					sent, _ := json.Marshal(fresh.lastWrite)
					require.Contains(t, string(sent), "data:image/webp;base64,")
					if failedTurn == 2 {
						require.Contains(t, string(sent), "hello")
						require.NotContains(t, string(sent), "previous_response_id")
					}
				}
			})
		}
	}
}

func TestOpenAIAttachmentWSNoReplay(t *testing.T) {
	for _, reason := range []string{"unknown_parent", "committed_frame", "body_limit"} {
		t.Run(reason, func(t *testing.T) {
			wire, turn := attachmentFixture(t, true, 0)
			old := &openAIWSCaptureConn{events: [][]byte{[]byte(attachmentFailed)}}
			switch reason {
			case "unknown_parent":
				wire = bytes.Replace(wire, []byte(`{"type":`), []byte(`{"previous_response_id":"resp_other","type":`), 1)
			case "committed_frame":
				old.events = append([][]byte{[]byte(`{"type":"response.created","response":{"id":"resp_partial"}}`)}, old.events...)
			case "body_limit":
				turn.maxBytes = 512
			}
			session, client := newWave1SessionPair(t, nil, nil)
			cfg := newOpenAIWSExecutionScopeTestConfig()
			cfg.Gateway.OpenAIWS.IngressPreviousResponseRecoveryEnabled = true
			pool := newOpenAIWSConnPool(cfg)
			defer pool.Close()
			dialer := &openAIWSQueueDialer{conns: []openAIWSClientConn{old, &openAIWSCaptureConn{events: [][]byte{[]byte(attachmentOK)}}}}
			pool.setClientDialerForTest(dialer)
			svc := &OpenAIGatewayService{cfg: cfg, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool}
			account := &Account{ID: 88, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Extra: map[string]any{"responses_websockets_v2_enabled": true}}
			settled, done := make(chan int, 2), make(chan error, 1)
			hooks := &OpenAIWSIngressHooks{ClientSession: session, AttachmentTurn: func(int) *OpenAIAttachmentTurn { return turn },
				AfterTurn: func(n int, _ *OpenAIForwardResult, _ error) { settled <- n }}
			go func() {
				done <- svc.ProxyResponsesWebSocketFromClient(t.Context(), newWave1PreemptContext(), session.conn, account, "local-test", wire, hooks)
			}()
			require.Equal(t, 1, wave1Receive(t, settled, 2*time.Second))
			_ = client.CloseNow()
			_ = wave1Receive(t, done, 2*time.Second)
			require.Nil(t, turn.fallback, "confirmed rejection must still count")
			require.Equal(t, 1, dialer.DialCount())
			require.Len(t, old.writes, 1)
			require.Empty(t, settled)
		})
	}
}

func TestOpenAIAttachmentBridgeDoesNotReplayCommittedFrame(t *testing.T) {
	for _, frame := range []string{`{"type":"keepalive"}`, `{"type":"response.output_text.delta","delta":"text"}`} {
		wire, turn := attachmentFixture(t, true, 0)
		up := &httpUpstreamRecorder{responses: []*http.Response{attachmentResponse(200, "data: "+frame+"\n\ndata: "+attachmentFailed+"\n\n")}}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: up}
		account := &Account{ID: 88, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1}
		var writes int
		_, err := svc.proxyOpenAIWSHTTPBridgeTurn(WithOpenAIAttachmentTurn(t.Context(), turn), newWave1PreemptContext(), account, "local-test", wire, len(wire), "gpt-5.1", "", "", "", "", 1, nil, func([]byte) error { writes++; return nil })
		var retry *openAIInlineRetry
		require.NotErrorAs(t, err, &retry)
		require.Positive(t, writes)
		require.Len(t, up.bodies, 1)
		require.Nil(t, turn.fallback)
	}
}
