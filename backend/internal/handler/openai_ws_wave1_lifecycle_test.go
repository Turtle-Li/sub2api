package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const wave1Create = `{"type":"response.create","model":"gpt-5.1","input":"hello"}`
const wave1Ambiguous = `{"type":"error","error":{"code":"server_error","type":"server_error"}}`

type wave1UpstreamRequest struct {
	conn *coderws.Conn
	body []byte
	done <-chan struct{}
}

func newWave1HandlerUpstream(t *testing.T) (string, <-chan wave1UpstreamRequest, *atomic.Int32) {
	t.Helper()
	requests := make(chan wave1UpstreamRequest, 8)
	var count atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		done := make(chan struct{})
		defer close(done)
		defer func() { _ = conn.CloseNow() }()
		for {
			_, body, err := conn.Read(t.Context())
			if err != nil {
				return
			}
			count.Add(1)
			select {
			case requests <- wave1UpstreamRequest{conn: conn, body: body, done: done}:
			case <-t.Context().Done():
				return
			}
		}
	}))
	t.Cleanup(upstream.Close)
	return upstream.URL, requests, &count
}

func wave1HandlerWait[T any](t *testing.T, ch <-chan T, timeout time.Duration) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for %T", ch)
		var zero T
		return zero
	}
}

func wave1Slots(t *testing.T, h *openAIWSPassthroughHandlerHarness, slots *wsSlotCounter, accountID int64, want int) {
	t.Helper()
	u, err := slots.GetUserConcurrency(t.Context(), h.apiKey.UserID)
	require.NoError(t, err)
	a, err := slots.GetAccountConcurrency(t.Context(), accountID)
	require.NoError(t, err)
	keys, err := slots.GetAPIKeyConcurrencyBatch(t.Context(), []int64{h.apiKey.ID})
	require.NoError(t, err)
	require.Equal(t, want, u, "user slot")
	require.Equal(t, want, a, "account slot")
	require.Equal(t, want, keys[h.apiKey.ID], "API-key slot")
}

func wave1Disconnect(t *testing.T, h *openAIWSPassthroughHandlerHarness, closeStyle string) time.Time {
	t.Helper()
	at := time.Now()
	if closeStyle == "websocket_close" {
		require.NoError(t, h.clientConn.Close(coderws.StatusNormalClosure, "test client finished"))
	} else {
		require.NotNil(t, h.clientTCP)
		require.NoError(t, h.clientTCP.CloseWrite())
	}
	return at
}

func wave1ReadEvent(t *testing.T, ctx context.Context, h *openAIWSPassthroughHandlerHarness, want string) []byte {
	t.Helper()
	_, msg, err := h.clientConn.Read(ctx)
	require.NoError(t, err)
	require.Equal(t, want, gjson.GetBytes(msg, "type").String())
	return msg
}

func TestWave1Handler_DisconnectOrLeaseLossBeforeSendCancelsDialAndAllSlots(t *testing.T) {
	for _, closeStyle := range []string{"websocket_close", "tcp_close_write", "lease_loss"} {
		t.Run(closeStyle, func(t *testing.T) {
			entered := make(chan struct{}, 1)
			dialCanceled := make(chan struct{}, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				entered <- struct{}{}
				// Do not finish the upgrade: no upstream create can have been sent.
				select {
				case <-r.Context().Done():
					dialCanceled <- struct{}{}
				case <-t.Context().Done():
				}
			}))
			t.Cleanup(upstream.Close)
			slots := newWSSlotCounter()
			h := newOpenAIWSModeHandlerHarness(t, upstream.URL, service.OpenAIWSIngressModeCtxPool, 900, slots)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(wave1Create)))
			wave1HandlerWait(t, entered, time.Second)
			wave1Slots(t, h, slots, 9951, 1)

			if closeStyle == "lease_loss" {
				h.cancelControl(service.ErrOpenAIWSIngressLeaseLost)
				_, _, err := h.clientConn.Read(ctx)
				require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
			} else {
				wave1Disconnect(t, h, closeStyle)
			}
			wave1HandlerWait(t, dialCanceled, 700*time.Millisecond)
			wave1HandlerWait(t, h.handlerDone, 700*time.Millisecond)
			wave1Slots(t, h, slots, 9951, 0)
			require.Empty(t, h.usageLogs)
			require.Empty(t, h.requestLogs.FilterMessage("openai.websocket_proxy_failed").All())
		})
	}
}

func TestWave1Handler_DisconnectAfterSendHasBoundedSettlement(t *testing.T) {
	for _, closeStyle := range []string{"websocket_close", "tcp_close_write"} {
		for _, phase := range []string{"silent", "acknowledged_after_disconnect", "bare_error_with_delayed_terminal", "partial_with_keepalive"} {
			t.Run(closeStyle+"/"+phase, func(t *testing.T) {
				t.Parallel()
				url, requests, submissions := newWave1HandlerUpstream(t)
				slots := newWSSlotCounter()
				h := newOpenAIWSModeHandlerHarness(t, url, service.OpenAIWSIngressModeCtxPool, 900, slots)
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(wave1Create)))
				turn := wave1HandlerWait(t, requests, time.Second)
				wave1Slots(t, h, slots, 9951, 1)
				switch phase {
				case "bare_error_with_delayed_terminal":
					require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(wave1Ambiguous)))
					wave1ReadEvent(t, ctx, h, "error")
				case "partial_with_keepalive":
					const partial = `{"type":"response.in_progress","response":{"id":"resp_wave1","model":"gpt-5.1","usage":{"input_tokens":7,"output_tokens":3}}}`
					const delta = `{"type":"response.output_text.delta","response_id":"resp_wave1","delta":"hello"}`
					require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(partial)))
					require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(delta)))
					wave1ReadEvent(t, ctx, h, "response.in_progress")
					wave1ReadEvent(t, ctx, h, "response.output_text.delta")
				}
				gone := wave1Disconnect(t, h, closeStyle)
				var wantIn, wantOut int
				switch phase {
				case "silent":
					wave1HandlerWait(t, h.handlerDone, 1500*time.Millisecond)
					require.GreaterOrEqual(t, time.Since(gone), 700*time.Millisecond)
				case "acknowledged_after_disconnect":
					const ack = `{"type":"response.created","response":{"id":"resp_wave1_ack","model":"gpt-5.1"}}`
					require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(ack)))
					select {
					case <-h.handlerDone:
						t.Fatal("an acknowledgement should extend the original 750 ms window")
					case <-time.After(time.Until(gone.Add(900 * time.Millisecond))):
					}
					wave1Slots(t, h, slots, 9951, 1)
					const terminal = `{"type":"response.completed","response":{"id":"resp_wave1_ack","model":"gpt-5.1","usage":{"input_tokens":3,"output_tokens":1}}}`
					require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(terminal)))
					wave1HandlerWait(t, h.handlerDone, time.Second)
					wantIn, wantOut = 3, 1
				case "bare_error_with_delayed_terminal":
					select {
					case <-h.handlerDone:
						t.Fatal("bare error lost its opportunity to collect terminal usage")
					case <-time.After(250 * time.Millisecond):
					}
					wave1Slots(t, h, slots, 9951, 1)
					const terminal = `{"type":"response.failed","response":{"id":"resp_wave1","model":"gpt-5.1","usage":{"input_tokens":2,"output_tokens":1}}}`
					require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(terminal)))
					wave1HandlerWait(t, h.handlerDone, time.Second)
					wantIn, wantOut = 2, 1
				case "partial_with_keepalive":
					writerDone := make(chan int, 1)
					go func() {
						ticker := time.NewTicker(15 * time.Millisecond)
						defer ticker.Stop()
						sent := 0
						defer func() { writerDone <- sent }()
						for {
							select {
							case <-turn.done:
								return
							case <-ctx.Done():
								return
							case <-ticker.C:
								if err := turn.conn.Write(ctx, coderws.MessageText, []byte(`{"type":"codex.rate_limits"}`)); err != nil {
									return
								}
								sent++
							}
						}
					}()
					wave1HandlerWait(t, h.handlerDone, 3800*time.Millisecond)
					require.GreaterOrEqual(t, time.Since(gone), 2900*time.Millisecond)
					require.Greater(t, wave1HandlerWait(t, writerDone, time.Second), 10)
					wantIn, wantOut = 7, 3
				}
				wave1HandlerWait(t, turn.done, time.Second)
				wave1Slots(t, h, slots, 9951, 0)
				require.EqualValues(t, 1, submissions.Load())
				if wantIn > 0 {
					usage := wave1HandlerWait(t, h.usageLogs, time.Second)
					require.EqualValues(t, wantIn, usage.InputTokens)
					require.EqualValues(t, wantOut, usage.OutputTokens)
				}
				require.Empty(t, h.usageLogs, "no second charge")
				require.Empty(t, h.requestLogs.FilterMessage("openai.websocket_proxy_failed").All(), "the account failure path must not run")
			})
		}
	}
}

func TestWave1Handler_CrossModeFailoverPreservesQueuedTurns(t *testing.T) {
	urlA, requestsA, countA := newWave1HandlerUpstream(t)
	urlB, requestsB, countB := newWave1HandlerUpstream(t)
	accounts := []service.Account{
		newOpenAIWSModeHandlerAccount(9951, urlA, service.OpenAIWSIngressModeCtxPool),
		newOpenAIWSModeHandlerAccount(9952, urlB, service.OpenAIWSIngressModePassthrough),
	}
	accounts[0].Priority, accounts[1].Priority = 1, 2
	slots := newWSSlotCounter()
	h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 60, slots)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	request := func(n int) []byte {
		return []byte(fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","input":"turn %d"}`, n))
	}
	assertTurn := func(requests <-chan wave1UpstreamRequest, n int) wave1UpstreamRequest {
		t.Helper()
		got := wave1HandlerWait(t, requests, time.Second)
		input := gjson.GetBytes(got.body, "input")
		if input.IsArray() {
			input = input.Get("0") // in-place failover rebuilds Responses input
		}
		require.Equal(t, fmt.Sprintf("turn %d", n), input.String())
		return got
	}
	type clientFrame struct {
		body []byte
		err  error
	}
	frames := make(chan clientFrame, 3)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for range 3 {
			_, body, err := h.clientConn.Read(ctx)
			frames <- clientFrame{body, err}
			if err != nil {
				return
			}
		}
	}()
	complete := func(turn wave1UpstreamRequest, n int) {
		t.Helper()
		id := fmt.Sprintf("resp_wave1_cross_%d", n)
		require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(fmt.Sprintf(`{"type":"response.completed","response":{"id":%q,"model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`, id))))
		frame := wave1HandlerWait(t, frames, time.Second)
		require.NoError(t, frame.err)
		require.Equal(t, "response.completed", gjson.GetBytes(frame.body, "type").String())
		require.Equal(t, id, gjson.GetBytes(frame.body, "response.id").String())
	}

	require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, request(1)))
	first := assertTurn(requestsA, 1)
	require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, request(2)))
	require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, request(3)))
	// The session may pre-read both requests while turn 1 is still active.
	// A Ping barrier ensures the frames have reached the resident reader.
	require.NoError(t, h.clientConn.Ping(ctx))
	require.EqualValues(t, 1, countA.Load(), "queued turns must not be submitted while turn 1 is active")
	complete(first, 1)
	secondA := assertTurn(requestsA, 2)
	const decline = `{"type":"error","error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"No eligible gateway account has quota for this request."}}`
	require.NoError(t, secondA.conn.Write(ctx, coderws.MessageText, []byte(decline)))
	secondB := assertTurn(requestsB, 2)
	wave1HandlerWait(t, first.done, time.Second)
	complete(secondB, 2)
	thirdB := assertTurn(requestsB, 3)
	complete(thirdB, 3)
	wave1HandlerWait(t, readerDone, time.Second)
	require.NoError(t, h.clientConn.Close(coderws.StatusNormalClosure, "done"))
	wave1HandlerWait(t, h.handlerDone, 2*time.Second) // passthrough's existing 1.2s drain
	require.EqualValues(t, 2, countA.Load())
	require.EqualValues(t, 2, countB.Load())
	wave1Slots(t, h, slots, 9952, 0)
}

func TestWave1Handler_CapacityReplayGuards(t *testing.T) {
	const previous = `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_wave1_bound","store":true,"input":"more"}`
	const overload = `{"type":"error","error":{"code":"server_is_overloaded","type":"server_error"}}`
	const ambiguous = `{"type":"error","error":{"code":"account_capacity_unavailable","type":"server_error","message":"server is overloaded"}}`
	const failed = `{"type":"response.failed","response":{"id":"resp_wave1_capacity","model":"gpt-5.1","error":{"code":"account_capacity_unavailable","type":"rate_limit_error","message":"rate limit reached"}}}`
	const complete = `{"type":"response.completed","response":{"id":"resp_wave1_replacement","model":"gpt-5.1"}}`
	for _, tc := range []struct {
		name, body string
		attempts   [][]string
		frames     []string
		wantA      int
		wantB      int
	}{
		{name: "preserve_first_turn_chain", body: previous, attempts: [][]string{{overload}}, wantA: 1},
		{name: "only_one_same_account_budget", body: wave1Create, attempts: [][]string{{overload}, {overload}}, frames: []string{"response.completed"}, wantA: 2, wantB: 1},
		{name: "ambiguous_capacity_never_replays", body: wave1Create, attempts: [][]string{{ambiguous, failed}}, frames: []string{"error", "response.failed"}, wantA: 1},
		{name: "terminal_capacity_is_not_replay_proof", body: wave1Create, attempts: [][]string{{failed}}, frames: []string{"response.failed"}, wantA: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, countA := newOpenAIWSPreambleUpstream(t, tc.attempts)
			b, countB := newOpenAIWSPreambleUpstream(t, [][]string{{complete}})
			accounts := []service.Account{newOpenAIWSModeHandlerAccount(9951, a, service.OpenAIWSIngressModeCtxPool), newOpenAIWSModeHandlerAccount(9952, b, service.OpenAIWSIngressModeCtxPool)}
			accounts[0].Priority, accounts[1].Priority = 1, 2
			accounts[0].Credentials["pool_mode"] = true
			accounts[0].Credentials["pool_mode_retry_count"] = 1
			h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 60, newWSSlotCounter())
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			if tc.body == previous {
				store := service.NewOpenAIWSStateStore(h.gatewayCache)
				require.NoError(t, store.BindResponseAccount(ctx, *h.apiKey.GroupID, "resp_wave1_bound", accounts[0].ID, time.Minute))
			}
			require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(tc.body)))
			for _, want := range tc.frames {
				wave1ReadEvent(t, ctx, h, want)
			}
			if tc.body == previous {
				_, _, err := h.clientConn.Read(ctx)
				require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
			} else {
				require.NoError(t, h.clientConn.Close(coderws.StatusNormalClosure, "done"))
			}
			wave1HandlerWait(t, h.handlerDone, time.Second)
			require.EqualValues(t, tc.wantA, countA.Load())
			require.EqualValues(t, tc.wantB, countB.Load())
		})
	}
}

func TestWave1Handler_LeaseLossEndsSessionWith1013(t *testing.T) {
	for _, phase := range []string{"awaiting_first_frame", "partial_usage", "between_turns"} {
		t.Run(phase, func(t *testing.T) {
			url, requests, submissions := newWave1HandlerUpstream(t)
			slots := newWSSlotCounter()
			h := newOpenAIWSModeHandlerHarness(t, url, service.OpenAIWSIngressModeCtxPool, 60, slots)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var turn wave1UpstreamRequest
			if phase != "awaiting_first_frame" {
				require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(wave1Create)))
				turn = wave1HandlerWait(t, requests, time.Second)
				event := "response.in_progress"
				if phase == "between_turns" {
					event = "response.completed"
				}
				wire := fmt.Sprintf(`{"type":%q,"response":{"id":"resp_wave1_lease","model":"gpt-5.1","usage":{"input_tokens":4,"output_tokens":1}}}`, event)
				require.NoError(t, turn.conn.Write(ctx, coderws.MessageText, []byte(wire)))
				wave1ReadEvent(t, ctx, h, event)
				if phase == "between_turns" {
					usage := wave1HandlerWait(t, h.usageLogs, time.Second)
					require.EqualValues(t, 4, usage.InputTokens)
					require.EqualValues(t, 1, usage.OutputTokens)
					wave1Slots(t, h, slots, 9951, 0)
				}
			}
			h.cancelControl(service.ErrOpenAIWSIngressLeaseLost)
			_, _, err := h.clientConn.Read(ctx)
			require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
			require.ErrorContains(t, err, "capacity lease lost")
			wave1HandlerWait(t, h.handlerDone, time.Second)
			if turn.done != nil {
				wave1HandlerWait(t, turn.done, time.Second)
				if phase == "partial_usage" {
					usage := wave1HandlerWait(t, h.usageLogs, time.Second)
					require.EqualValues(t, 4, usage.InputTokens)
					require.EqualValues(t, 1, usage.OutputTokens)
				}
				require.EqualValues(t, 1, submissions.Load())
			} else {
				require.Zero(t, submissions.Load())
			}
			wave1Slots(t, h, slots, 9951, 0)
			require.Empty(t, h.usageLogs)
		})
	}
}
