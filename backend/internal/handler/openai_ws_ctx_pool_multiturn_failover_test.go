package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type recordedWSUpstream struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []string
	dials    atomic.Int32
}

// newRecordedWSUpstream simulates an upstream Responses WS server that records
// every incoming request payload across connections and replies according to
// per-submission scripts. Special tokens in an attempt script:
//   - "__HTTP_429__": reject the WS upgrade handshake itself with HTTP 429
//   - "__CLOSE__":    close the upstream socket immediately after prior frames
func newRecordedWSUpstream(t *testing.T, attempts [][]string) *recordedWSUpstream {
	t.Helper()
	rec := &recordedWSUpstream{}
	var submissionIdx atomic.Int32
	ctx := t.Context()

	rec.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dialNum := int(rec.dials.Add(1)) - 1
		if dialNum < len(attempts) && len(attempts[dialNum]) == 1 && attempts[dialNum][0] == "__HTTP_429__" {
			submissionIdx.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"type":"usage_limit_reached","code":"usage_limit_reached","message":"The usage limit has been reached"}}`))
			return
		}
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		for {
			_, payload, err := conn.Read(ctx)
			if err != nil {
				return
			}
			rec.mu.Lock()
			rec.requests = append(rec.requests, string(payload))
			rec.mu.Unlock()

			idx := int(submissionIdx.Add(1)) - 1
			if idx >= len(attempts) {
				return
			}
			for _, frame := range attempts[idx] {
				if frame == "__CLOSE__" {
					_ = conn.CloseNow()
					return
				}
				if err := conn.Write(ctx, coderws.MessageText, []byte(frame)); err != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(rec.server.Close)
	return rec
}

func (r *recordedWSUpstream) Requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.requests))
	copy(out, r.requests)
	return out
}

func TestResponsesWSCtxPool_MultiTurnInPlaceFailover(t *testing.T) {
	const (
		relayMetadata  = `{"type":"response.metadata","headers":{"x-request-id":"req_a"}}`
		cprPoolLimited = `{"type":"error","error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"No eligible gateway account has quota for this request."}}`
		failedLimited  = `{"type":"response.failed","response":{"id":"resp_limited","status":"failed","error":{"code":"usage_limit_reached","type":"usage_limit_reached","message":"The usage limit has been reached"}}}`
		bMetadata      = `{"type":"codex.rate_limits","rate_limits":{"source":"account-b"}}`
		cMetadata      = `{"type":"codex.rate_limits","rate_limits":{"source":"account-c"}}`
	)

	newCache := func() *concurrencyCacheMock {
		return &concurrencyCacheMock{
			acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return true, nil },
			acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
		}
	}

	readUsageLogs := func(t *testing.T, ch <-chan *service.UsageLog, count int) []*service.UsageLog {
		t.Helper()
		logs := make([]*service.UsageLog, 0, count)
		deadline := time.After(3 * time.Second)
		for len(logs) < count {
			select {
			case log := <-ch:
				logs = append(logs, log)
			case <-deadline:
				t.Fatalf("expected %d usage logs, got %d", count, len(logs))
			}
		}
		select {
		case extra := <-ch:
			t.Fatalf("unexpected extra usage log: account=%d model=%s", extra.AccountID, extra.Model)
		case <-time.After(50 * time.Millisecond):
		}
		return logs
	}

	t.Run("turn2_with_previous_response_id_fails_over_in_place_and_continues_on_turn3", func(t *testing.T) {
		turn1Reasoning := `{"type":"response.output_item.done","item":{"type":"reasoning","id":"rs_a1","encrypted_content":"enc_secret_a1"}}`
		turn1Msg := `{"type":"response.output_item.done","item":{"type":"message","id":"msg_a1","role":"assistant","content":[{"type":"output_text","text":"reply from A"}]}}`
		turn1Completed := `{"type":"response.completed","response":{"id":"resp_A1","model":"gpt-5.1","output":[{"type":"reasoning","id":"rs_a1","encrypted_content":"enc_secret_a1"},{"type":"message","id":"msg_a1","role":"assistant","content":[{"type":"output_text","text":"reply from A"}]}],"usage":{"input_tokens":10,"output_tokens":5}}}`
		turn2CompletedB := `{"type":"response.completed","response":{"id":"resp_B2","model":"gpt-5.1","output":[{"type":"message","id":"msg_b2","role":"assistant","content":[{"type":"output_text","text":"reply from B turn2"}]}],"usage":{"input_tokens":20,"output_tokens":8}}}`
		turn3CompletedB := `{"type":"response.completed","response":{"id":"resp_B3","model":"gpt-5.1","output":[{"type":"message","id":"msg_b3","role":"assistant","content":[{"type":"output_text","text":"reply from B turn3"}]}],"usage":{"input_tokens":30,"output_tokens":9}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1Reasoning, turn1Msg, turn1Completed},
			{relayMetadata, cprPoolLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{bMetadata, turn2CompletedB},
			{turn3CompletedB},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9961, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9962, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority = 1, 2
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		// Turn 1 on A.
		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"hello"}`)))
		for _, want := range []string{turn1Reasoning, turn1Msg, turn1Completed} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		// Turn 2 with previous_response_id=resp_A1 hits usage_limit_reached on A -> seamless failover to B.
		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_A1","input":"follow up"}`)))
		for _, want := range []string{bMetadata, turn2CompletedB} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		// Turn 3 continues seamlessly on B using resp_B2.
		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_B2","input":"third turn"}`)))
		_, frame, err := h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, turn3CompletedB, string(frame))

		_ = h.clientConn.CloseNow()
		select {
		case <-h.handlerDone:
		case <-ctx.Done():
			t.Fatal("handler did not exit")
		}

		reqsB := upB.Requests()
		require.Len(t, reqsB, 2)
		// First submission to B (migrated Turn 2) must carry full history, no previous_response_id, and no opaque encrypted_content/rs_* id.
		require.False(t, gjson.Get(reqsB[0], "previous_response_id").Exists(), "migrated turn must drop old account previous_response_id")
		require.NotContains(t, reqsB[0], "enc_secret_a1")
		require.NotContains(t, reqsB[0], "rs_a1")
		inputItems := gjson.Get(reqsB[0], "input").Array()
		require.Len(t, inputItems, 3)
		require.Contains(t, inputItems[0].Raw, "hello")
		require.Contains(t, inputItems[1].Raw, "reply from A")
		require.Contains(t, inputItems[2].Raw, "follow up")
		// Second submission to B (Turn 3) keeps previous_response_id=resp_B2.
		require.Equal(t, "resp_B2", gjson.Get(reqsB[1], "previous_response_id").String())

		logs := readUsageLogs(t, h.usageLogs, 3)
		require.Equal(t, int64(9961), logs[0].AccountID)
		require.Equal(t, 10, logs[0].InputTokens)
		require.Equal(t, int64(9962), logs[1].AccountID)
		require.Equal(t, 20, logs[1].InputTokens)
		require.Equal(t, int64(9962), logs[2].AccountID)
		require.Equal(t, 30, logs[2].InputTokens)
		// Logical turn numbers must remain monotonic across failover re-entry (1 -> 2 -> 3).
		require.Equal(t, int64(3), h.finalOpsTurn.Load())
		require.Equal(t, int64(3), h.finalAuditTurn.Load())
	})

	t.Run("turn2_tool_call_and_output_fails_over_in_place_on_response_failed", func(t *testing.T) {
		turn1ToolCall := `{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_a1","call_id":"call_1","name":"run_cmd","arguments":"{\"cmd\":\"ls\"}"}}`
		turn1Completed := `{"type":"response.completed","response":{"id":"resp_A_tool","model":"gpt-5.1","output":[{"type":"function_call","id":"fc_a1","call_id":"call_1","name":"run_cmd","arguments":"{\"cmd\":\"ls\"}"}],"usage":{"input_tokens":12,"output_tokens":6}}}`
		turn2CompletedB := `{"type":"response.completed","response":{"id":"resp_B_tool","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":25,"output_tokens":4}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1ToolCall, turn1Completed},
			{relayMetadata, failedLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{bMetadata, turn2CompletedB},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9963, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9964, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority = 1, 2
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"run tool"}`)))
		for _, want := range []string{turn1ToolCall, turn1Completed} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_A_tool","input":[{"type":"function_call_output","call_id":"call_1","output":"42"}]}`)))
		for _, want := range []string{bMetadata, turn2CompletedB} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		_ = h.clientConn.CloseNow()
		<-h.handlerDone

		reqsB := upB.Requests()
		require.Len(t, reqsB, 1)
		require.False(t, gjson.Get(reqsB[0], "previous_response_id").Exists())
		coverage := service.AnalyzeToolCallOutputContextCoverageBytes([]byte(reqsB[0]))
		require.True(t, coverage.HasFunctionCallOutput)
		require.True(t, coverage.ContextCoversAllCallIDs, "migrated tool output must include matching function_call")
	})

	t.Run("turn2_drops_reasoning_and_strips_upstream_ids_and_status", func(t *testing.T) {
		turn1Completed := `{"type":"response.completed","response":{"id":"resp_A_rs","model":"gpt-5.1","output":[{"type":"reasoning","id":"rs_keep","encrypted_content":"enc_drop","summary":[{"type":"summary_text","text":"step-by-step"}]},{"type":"message","id":"msg_a_rs","status":"completed","role":"assistant","content":[{"type":"output_text","text":"answer"}]},{"type":"function_call","id":"fc_a_rs","call_id":"call_rs","status":"completed","name":"inspect","arguments":"{}"}],"usage":{"input_tokens":8,"output_tokens":4}}}`
		turn2CompletedB := `{"type":"response.completed","response":{"id":"resp_B_rs","model":"gpt-5.1","usage":{"input_tokens":15,"output_tokens":3}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1Completed},
			{relayMetadata, cprPoolLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{bMetadata, turn2CompletedB},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9965, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9966, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority = 1, 2
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"think"}`)))
		_, frame, err := h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, turn1Completed, string(frame))

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_A_rs","input":[{"type":"function_call_output","call_id":"call_rs","output":"ok"}]}`)))
		for _, want := range []string{bMetadata, turn2CompletedB} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		_ = h.clientConn.CloseNow()
		<-h.handlerDone

		reqsB := upB.Requests()
		require.Len(t, reqsB, 1)
		require.NotContains(t, reqsB[0], "enc_drop")
		require.NotContains(t, reqsB[0], "rs_keep")
		require.NotContains(t, reqsB[0], "step-by-step")
		require.NotContains(t, reqsB[0], "msg_a_rs")
		require.NotContains(t, reqsB[0], "fc_a_rs")
		require.NotContains(t, reqsB[0], `"status":"completed"`)
		require.Contains(t, reqsB[0], "answer")
		require.Contains(t, reqsB[0], "call_rs")
	})

	t.Run("turn2_compaction_with_encrypted_content_degrades_safely_to_1013", func(t *testing.T) {
		turn1Completed := `{"type":"response.completed","response":{"id":"resp_A_cmp","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":8,"output_tokens":4}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1Completed},
			{relayMetadata, cprPoolLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{{bMetadata}})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9967, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9968, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority = 1, 2
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":[{"type":"compaction_summary","id":"cmp_1","encrypted_content":"enc_cmp_payload"},{"role":"user","content":"continue"}]}`)))
		_, frame, err := h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, turn1Completed, string(frame))

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_A_cmp","input":"next"}`)))
		_, frame, err = h.clientConn.Read(ctx)
		require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err), "must degrade cleanly to 1013 instead of dropping compaction context, got frame=%q err=%v", frame, err)
		require.Empty(t, upB.Requests())

		_ = h.clientConn.CloseNow()
		<-h.handlerDone
	})

	t.Run("turn2_and_turn3_chained_failover_A_to_B_to_C", func(t *testing.T) {
		turn1CompletedA := `{"type":"response.completed","response":{"id":"resp_A1","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans A1"}]}],"usage":{"input_tokens":10,"output_tokens":2}}}`
		turn2CompletedB := `{"type":"response.completed","response":{"id":"resp_B2","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans B2"}]}],"usage":{"input_tokens":20,"output_tokens":3}}}`
		turn3CompletedC := `{"type":"response.completed","response":{"id":"resp_C3","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans C3"}]}],"usage":{"input_tokens":30,"output_tokens":4}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1CompletedA},
			{relayMetadata, cprPoolLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{bMetadata, turn2CompletedB},
			{relayMetadata, cprPoolLimited},
		})
		upC := newRecordedWSUpstream(t, [][]string{
			{cMetadata, turn3CompletedC},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9969, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9970, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9971, upC.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority, accounts[2].Priority = 1, 2, 3
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"q1"}`)))
		_, frame, err := h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, turn1CompletedA, string(frame))

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_A1","input":"q2"}`)))
		for _, want := range []string{bMetadata, turn2CompletedB} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_B2","input":"q3"}`)))
		for _, want := range []string{cMetadata, turn3CompletedC} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		_ = h.clientConn.CloseNow()
		<-h.handlerDone

		reqsC := upC.Requests()
		require.Len(t, reqsC, 1)
		require.False(t, gjson.Get(reqsC[0], "previous_response_id").Exists())
		itemsC := gjson.Get(reqsC[0], "input").Array()
		require.Len(t, itemsC, 5)
		require.Contains(t, itemsC[0].Raw, "q1")
		require.Contains(t, itemsC[1].Raw, "ans A1")
		require.Contains(t, itemsC[2].Raw, "q2")
		require.Contains(t, itemsC[3].Raw, "ans B2")
		require.Contains(t, itemsC[4].Raw, "q3")

		logs := readUsageLogs(t, h.usageLogs, 3)
		require.Equal(t, int64(9969), logs[0].AccountID)
		require.Equal(t, int64(9970), logs[1].AccountID)
		require.Equal(t, int64(9971), logs[2].AccountID)
	})

	t.Run("turn2_model_switch_failover_updates_routing_and_billing_model", func(t *testing.T) {
		turn1CompletedA := `{"type":"response.completed","response":{"id":"resp_A_m1","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans m1"}]}],"usage":{"input_tokens":10,"output_tokens":2}}}`
		turn2CompletedB := `{"type":"response.completed","response":{"id":"resp_B_m2","model":"gpt-5.2","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans m2"}]}],"usage":{"input_tokens":18,"output_tokens":6}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1CompletedA},
			{relayMetadata, cprPoolLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{bMetadata, turn2CompletedB},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9972, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9973, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority = 1, 2
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"turn1"}`)))
		_, frame, err := h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, turn1CompletedA, string(frame))

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.2","store":true,"previous_response_id":"resp_A_m1","input":"turn2"}`)))
		for _, want := range []string{bMetadata, turn2CompletedB} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		_ = h.clientConn.CloseNow()
		<-h.handlerDone

		reqsB := upB.Requests()
		require.Len(t, reqsB, 1)
		require.Equal(t, "gpt-5.2", gjson.Get(reqsB[0], "model").String())

		logs := readUsageLogs(t, h.usageLogs, 2)
		require.Equal(t, "gpt-5.1", logs[0].Model)
		require.Equal(t, "gpt-5.2", logs[1].Model)
	})

	t.Run("turn2_dial_429_fails_over_in_place", func(t *testing.T) {
		turn1CompletedA := `{"type":"response.completed","response":{"id":"resp_A_d1","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans d1"}]}],"usage":{"input_tokens":9,"output_tokens":3}}}`
		turn2CompletedB := `{"type":"response.completed","response":{"id":"resp_B_d2","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans d2"}]}],"usage":{"input_tokens":19,"output_tokens":5}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1CompletedA, "__CLOSE__"},
			{"__HTTP_429__"},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{bMetadata, turn2CompletedB},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9974, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9975, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority = 1, 2
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"dial1"}`)))
		_, frame, err := h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, turn1CompletedA, string(frame))

		// Let pool observe the closed upstream socket so Turn 2 dials a fresh socket and hits HTTP 429.
		time.Sleep(50 * time.Millisecond)

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_A_d1","input":"dial2"}`)))
		for _, want := range []string{bMetadata, turn2CompletedB} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		_ = h.clientConn.CloseNow()
		<-h.handlerDone

		reqsB := upB.Requests()
		require.Len(t, reqsB, 1)
		require.False(t, gjson.Get(reqsB[0], "previous_response_id").Exists())
		itemsB := gjson.Get(reqsB[0], "input").Array()
		require.Len(t, itemsB, 3)
		require.Contains(t, itemsB[0].Raw, "dial1")
		require.Contains(t, itemsB[1].Raw, "ans d1")
		require.Contains(t, itemsB[2].Raw, "dial2")
	})

	t.Run("turn_success_resets_failover_budget_across_turns", func(t *testing.T) {
		turn1CompletedB := `{"type":"response.completed","response":{"id":"resp_B_reset1","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans B1"}]}],"usage":{"input_tokens":10,"output_tokens":3}}}`
		turn2CompletedC := `{"type":"response.completed","response":{"id":"resp_C_reset2","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans C2"}]}],"usage":{"input_tokens":20,"output_tokens":4}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{relayMetadata, cprPoolLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{bMetadata, turn1CompletedB},
			{relayMetadata, cprPoolLimited},
		})
		upC := newRecordedWSUpstream(t, [][]string{
			{cMetadata, turn2CompletedC},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9976, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9977, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9978, upC.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority, accounts[2].Priority = 1, 2, 3
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		// Cap each turn to 1 switch. Without resetting switchCount after Turn 1 succeeds,
		// Turn 2's switch from B -> C would exhaust maxAccountSwitches and close with 1013.
		h.handler.maxAccountSwitches = 1
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"q1"}`)))
		for _, want := range []string{bMetadata, turn1CompletedB} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"previous_response_id":"resp_B_reset1","input":"q2"}`)))
		for _, want := range []string{cMetadata, turn2CompletedC} {
			_, frame, err := h.clientConn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, want, string(frame))
		}

		_ = h.clientConn.CloseNow()
		<-h.handlerDone
		require.Len(t, upC.Requests(), 1)
	})

	t.Run("turn2_failover_preserves_cyber_turn_body_on_reentry", func(t *testing.T) {
		turn1CompletedA := `{"type":"response.completed","response":{"id":"resp_A_cyb1","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ans A1"}]}],"usage":{"input_tokens":10,"output_tokens":2}}}`
		turn2CyberFailedB := `{"type":"response.failed","response":{"id":"resp_B_cyb2","model":"gpt-5.1","error":{"code":"cyber_policy","message":"blocked by upstream policy"},"usage":{"input_tokens":14,"output_tokens":3}}}`

		upA := newRecordedWSUpstream(t, [][]string{
			{turn1CompletedA},
			{relayMetadata, cprPoolLimited},
		})
		upB := newRecordedWSUpstream(t, [][]string{
			{turn2CyberFailedB},
		})

		accounts := []service.Account{
			newOpenAIWSModeHandlerAccount(9979, upA.server.URL, service.OpenAIWSIngressModeCtxPool),
			newOpenAIWSModeHandlerAccount(9980, upB.server.URL, service.OpenAIWSIngressModeCtxPool),
		}
		accounts[0].Priority, accounts[1].Priority = 1, 2
		h := newOpenAIWSModeHandlerWithAccountsHarness(t, accounts, 900, newCache())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":"turn1"}`)))
		_, frame, err := h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, turn1CompletedA, string(frame))

		turn2Req := `{"type":"response.create","model":"gpt-5.1","store":true,"prompt_cache_key":"cyber-turn2-reentry","previous_response_id":"resp_A_cyb1","input":"turn2"}`
		require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, []byte(turn2Req)))
		_, frame, err = h.clientConn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, "response.failed", gjson.GetBytes(frame, "type").String())

		keyCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
		keyCtx.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", strings.NewReader(turn2Req))
		blockKey := service.CyberSessionExplicitBlockKey(h.apiKey.ID, keyCtx, []byte(turn2Req))
		require.NotEmpty(t, blockKey)
		store, ok := h.gatewayCache.(service.CyberSessionBlockStore)
		require.True(t, ok)
		require.Eventually(t, func() bool {
			matched, findErr := store.FindCyberSessionBlocked(context.Background(), []string{blockKey})
			return findErr == nil && matched == blockKey
		}, 3*time.Second, 10*time.Millisecond, "re-entered turn 2 must retain cyber turn body for session blocking")

		_ = h.clientConn.CloseNow()
		<-h.handlerDone
	})
}

func TestPruneExpiredOpenAIWSFailedAccounts(t *testing.T) {
	now := time.Now()
	failedIDs := map[int64]struct{}{1: {}, 2: {}, 3: {}}
	failedAt := map[int64]time.Time{
		1: now.Add(-30 * time.Second),
		2: now.Add(-2 * time.Minute),
		3: now.Add(-5 * time.Minute),
	}
	pruneExpiredOpenAIWSFailedAccounts(failedIDs, failedAt, now, openAIWSFailedAccountTTL)
	require.Contains(t, failedIDs, int64(1))
	require.NotContains(t, failedIDs, int64(2))
	require.NotContains(t, failedIDs, int64(3))
	require.Len(t, failedAt, 1)
}
