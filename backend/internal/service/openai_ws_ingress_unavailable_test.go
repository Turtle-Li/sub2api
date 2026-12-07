package service

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCtxPoolUnavailableUsesAuthoritativeTerminalOrFailsOnce(t *testing.T) {
	const bare = `{"type":"error","error":{"type":"server_error","code":"upstream_unavailable"}}`
	const correlated = `{"type":"error","status":503,"request_id":"req_gateway","headers":{"x-request-id":"req_provider","x-gateway-request-id":"req_gateway"},"error":{"type":"server_error","code":"upstream_unavailable","message":"Unavailable"}}`
	const failed = `{"type":"response.failed","response":{"id":"resp_A","status":"failed","error":{"code":"upstream_unavailable"},"usage":{"input_tokens":13,"output_tokens":2}}}`
	const created = `{"type":"response.created","response":{"id":"resp_A"}}`
	const completed = `{"type":"response.completed","response":{"id":"resp_A","status":"completed","usage":{"input_tokens":13,"output_tokens":2}}}`
	const cprURL = "https://configured-cpr.example"
	useCPRQuotaSettings(t, cprURL, cprTestAdminKey)
	for _, tc := range []struct {
		name, first, followup, terminal string
		delay                           time.Duration
		otherRelay                      bool
	}{
		{"failed_with_usage", bare, failed, "response.failed", 0, false},
		{"delayed_failed_with_usage", bare, failed, "response.failed", 2500 * time.Millisecond, false},
		{"other_relay_same_envelope", correlated, failed, "response.failed", 2500 * time.Millisecond, true},
		{"ambiguous_error_then_completed", bare, completed, "response.completed", 0, false},
		{"healthy_silent_then_completed", created, completed, "response.completed", 2500 * time.Millisecond, false},
		{"upstream_closes_after_error", bare, "", "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cfg := newOpenAIWSExecutionScopeTestConfig()
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 900
			up := newStagedPassthroughConn()
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(&stagedPassthroughDialer{conn: up})
			defer pool.Close()
			svc := newPassthroughLifecycleService(cfg, up)
			svc.openaiWSPool = pool
			account := passthroughLifecycleAccount()
			if !tc.otherRelay {
				account.Credentials["base_url"] = cprURL
			}
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = OpenAIWSIngressModeCtxPool
			type settlement struct {
				result       *OpenAIForwardResult
				err          error
				markedFailed bool
			}
			settled := make(chan settlement, 2)
			server, ended := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
				return &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, err error) {
					failure, marked := GetOpsStreamError(c)
					settled <- settlement{result, err, marked && failure.CountTowardsSLA}
				}}
			})
			defer server.Close()
			cli := dialPassthroughLifecycleClient(t, server)
			defer func() { _ = cli.CloseNow() }()
			up.Send(tc.first)
			first, err := readPassthroughLifecycleFrame(t, cli, 3*time.Second)
			require.NoError(t, err)
			require.JSONEq(t, tc.first, string(first))
			if tc.delay > 0 {
				select {
				case early := <-settled:
					t.Fatalf("turn settled before the authoritative terminal: result=%v, err=%v", early.result, early.err)
				case <-time.After(tc.delay):
				}
			}
			if tc.followup != "" {
				up.Send(tc.followup)
				last, err := readPassthroughLifecycleFrame(t, cli, 3*time.Second)
				require.NoError(t, err)
				require.JSONEq(t, tc.followup, string(last))
			} else {
				up.Fail(io.ErrUnexpectedEOF)
			}
			select {
			case turn := <-settled:
				if tc.followup == "" {
					require.ErrorIs(t, turn.err, io.ErrUnexpectedEOF)
					require.Nil(t, turn.result)
					require.True(t, turn.markedFailed)
				} else {
					require.NoError(t, turn.err)
					require.NotNil(t, turn.result)
					require.Equal(t, tc.terminal, turn.result.UpstreamTerminalEvent)
					require.Equal(t, tc.terminal == "response.failed", turn.markedFailed)
					require.EqualValues(t, 13, turn.result.Usage.InputTokens)
					require.EqualValues(t, 2, turn.result.Usage.OutputTokens)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("turn did not settle")
			}
			_ = cli.CloseNow()
			select {
			case <-ended:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not exit")
			}
			require.Empty(t, settled)
		})
	}
}

func TestOpenAIWSCPRUnavailableRequestIDRequiresGatewayEvidence(t *testing.T) {
	const frame = `{"type":"error","status":502,"request_id":"req_A","headers":{"x-gateway-request-id":"req_A","x-request-id":"req_upstream"},"error":{"code":"upstream_unavailable","type":"server_error","message":"Unavailable"}}`
	const base = "https://cpr.example"
	useCPRQuotaSettings(t, base, cprTestAdminKey)
	account := newCPRTestAccount(1, base)
	require.Equal(t, "req_A", openAIWSCPRUnavailableRequestID(account, []byte(frame)))
	require.Equal(t, "req_A", openAIWSCPRUnavailableRequestID(account, []byte(strings.Replace(frame, `"x-request-id"`, `"x-oai-request-id"`, 1))))
	for name, altered := range map[string]string{
		"gateway id differs":         strings.Replace(frame, `"request_id":"req_A"`, `"request_id":"req_B"`, 1),
		"missing gateway id":         strings.Replace(frame, "x-gateway-request-id", "other", 1),
		"missing correlation header": strings.Replace(frame, "x-request-id", "other", 1),
		"empty id":                   strings.ReplaceAll(frame, "req_A", ""),
		"numeric id":                 strings.ReplaceAll(frame, `"req_A"`, `123`),
		"wrong status":               strings.Replace(frame, "502", "200", 1),
		"string status":              strings.Replace(frame, "502", `"502"`, 1),
		"different error type":       strings.Replace(frame, "server_error", "other", 1),
		"different error code":       strings.Replace(frame, "upstream_unavailable", "account_capacity_unavailable", 1),
		"usage extension":            strings.Replace(frame, `"status":`, `"usage":{"input_tokens":9},"status":`, 1),
		"nested extension":           strings.Replace(frame, `"code":`, `"usage":{"input_tokens":9},"code":`, 1),
		"response extension":         strings.Replace(frame, `"status":`, `"response":{"id":"resp_A"},"status":`, 1),
	} {
		t.Run(name, func(t *testing.T) { require.Empty(t, openAIWSCPRUnavailableRequestID(account, []byte(altered))) })
	}
}

func TestCtxPoolBareErrorWithoutTerminalSettlesWithinBoundedWindow(t *testing.T) {
	prev := openAIWSIngressBareErrorSettleTimeoutNanos.Swap(int64(300 * time.Millisecond))
	t.Cleanup(func() {
		openAIWSIngressBareErrorSettleTimeoutNanos.Store(prev)
	})
	for _, tc := range []struct {
		name      string
		preamble  string
		errFrame  string
		keepalive bool
	}{
		{
			name:     "silent_after_account_capacity_unavailable",
			preamble: `{"type":"response.metadata","response_id":"resp_meta"}`,
			errFrame: `{"type":"error","error":{"type":"server_error","code":"account_capacity_unavailable","message":"The gateway account pool is busy."}}`,
		},
		{
			name:      "keepalive_flood_after_bare_error",
			errFrame:  `{"type":"error","error":{"type":"invalid_request_error","code":"previous_response_not_found","message":"Previous response was not found."}}`,
			keepalive: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cfg := newOpenAIWSExecutionScopeTestConfig()
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 900
			up := newStagedPassthroughConn()
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(&stagedPassthroughDialer{conn: up})
			defer pool.Close()
			svc := newPassthroughLifecycleService(cfg, up)
			svc.openaiWSPool = pool
			account := passthroughLifecycleAccount()
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = OpenAIWSIngressModeCtxPool
			type settlement struct {
				result       *OpenAIForwardResult
				err          error
				markedFailed bool
			}
			settled := make(chan settlement, 2)
			server, ended := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
				return &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, err error) {
					failure, marked := GetOpsStreamError(c)
					settled <- settlement{result, err, marked && failure.CountTowardsSLA}
				}}
			})
			defer server.Close()
			cli := dialPassthroughLifecycleClient(t, server)
			defer func() { _ = cli.CloseNow() }()

			if tc.preamble != "" {
				up.Send(tc.preamble)
			}
			up.Send(tc.errFrame)

			if tc.preamble != "" {
				meta, err := readPassthroughLifecycleFrame(t, cli, 2*time.Second)
				require.NoError(t, err)
				require.JSONEq(t, tc.preamble, string(meta))
			}
			gotErr, err := readPassthroughLifecycleFrame(t, cli, 2*time.Second)
			require.NoError(t, err)
			require.JSONEq(t, tc.errFrame, string(gotErr))

			stopKeepalive := make(chan struct{})
			if tc.keepalive {
				go func() {
					tick := time.NewTicker(40 * time.Millisecond)
					defer tick.Stop()
					for {
						select {
						case <-stopKeepalive:
							return
						case <-up.closed:
							return
						case <-ctx.Done():
							return
						case <-tick.C:
							select {
							case up.frames <- stagedPassthroughFrame{payload: []byte(`{"type":"keepalive"}`)}:
							case <-stopKeepalive:
								return
							case <-up.closed:
								return
							case <-ctx.Done():
								return
							}
						}
					}
				}()
				defer close(stopKeepalive)
			}

			select {
			case turn := <-settled:
				require.ErrorIs(t, turn.err, context.DeadlineExceeded)
				require.Nil(t, turn.result)
				require.True(t, turn.markedFailed)
			case <-time.After(3 * time.Second):
				t.Fatal("bare error without terminal event pinned turn until full read timeout")
			}

			select {
			case <-ended:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not exit after bare error settle timeout")
			}
			select {
			case <-up.closed:
			case <-time.After(3 * time.Second):
				t.Fatal("upstream socket should be closed after bare error settle timeout")
			}
		})
	}
}
