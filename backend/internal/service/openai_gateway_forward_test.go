package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIGatewayForwardBoundedHeaderWait(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			upstream := &blockingOpenAIResponseHeaderUpstream{canceled: make(chan struct{})}
			svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{ResponseHeaderTimeout: 1}}, httpUpstream: upstream}
			body := []byte(fmt.Sprintf(`{"model":"gpt-5.5","stream":%t,"input":"hello"}`, stream))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
			account := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "test-only"}}
			_, err := svc.Forward(t.Context(), c, account, body)
			require.Error(t, err)
			select {
			case <-upstream.canceled:
			default:
				t.Fatal("upstream header wait was not cancelled")
			}
		})
	}
}

func TestOpenAIGatewayForwardHeaderOnlyGuard(t *testing.T) {
	s := &OpenAIGatewayService{}
	require.Equal(t, 300*time.Second, s.openAIHeaderWaitTimeout())
	s.cfg = &config.Config{Gateway: config.GatewayConfig{ResponseHeaderTimeout: 1, OpenAIResponseHeaderTimeout: 19}}
	require.Equal(t, 19*time.Second, s.openAIHeaderWaitTimeout())
	ctx, guard := newOpenAIFirstOutputHeaderGuard(context.Background(), func() {}, time.Now().Add(50*time.Millisecond))
	defer guard.close()
	require.False(t, guard.stopHeaderWait())
	select {
	case <-ctx.Done():
		t.Fatal("header deadline truncated the body")
	case <-time.After(80 * time.Millisecond):
	}
}

type delayedOpenAIResponseStream struct{ HTTPUpstream }

func (*delayedOpenAIResponseStream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	reader, writer := io.Pipe()
	go func() {
		defer func() { _ = writer.Close() }()
		select {
		case <-req.Context().Done():
			_ = writer.CloseWithError(req.Context().Err())
		case <-time.After(1100 * time.Millisecond):
			_, _ = io.WriteString(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_slow\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		}
	}()
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil
}

func TestOpenAIGatewayForwardHeaderTimeoutDoesNotLimitSuccessfulStream(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{ResponseHeaderTimeout: 1, MaxLineSize: defaultMaxLineSize}}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: &delayedOpenAIResponseStream{}, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
	body := []byte(`{"model":"gpt-5.5","stream":true,"input":"hello"}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	account := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "test-only"}}
	_, err := svc.Forward(t.Context(), c, account, body)
	require.NoError(t, err)
	require.Contains(t, rec.Body.String(), "resp_slow")
}
