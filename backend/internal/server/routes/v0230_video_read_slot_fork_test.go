package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResponsesVideoReadEndpointDisconnectRetainsUserAndAccountSlotsUntilTurnFinishes(t *testing.T) {
	const (
		groupID   int64 = 7100
		userID    int64 = 901
		accountID int64 = 101
	)
	oauthAcc := service.Account{
		ID:          accountID,
		Name:        "video-oauth-1",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeOAuth,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 1,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{
			"access_token":       "tok-video-slot",
			"chatgpt_account_id": "acct_video_slot",
		},
	}

	h := newVideoRouteHarness(t, true, service.PlatformOpenAI, []service.Account{oauthAcc})
	// Enforce concurrency=1 on both the user and the OAuth account.
	h.apiKeyRepo.mu.Lock()
	h.apiKeyRepo.keys["sk-video-alice"].User.Concurrency = 1
	h.apiKeyRepo.mu.Unlock()
	h.concurrencyRaw.mu.Lock()
	h.concurrencyRaw.enforceAccountSlots = true
	h.concurrencyRaw.mu.Unlock()

	// 1. Stage a valid MP4 via the real /v1/files endpoint.
	var uploadBuf bytes.Buffer
	mw := multipart.NewWriter(&uploadBuf)
	require.NoError(t, mw.WriteField("purpose", "user_data"))
	part, err := mw.CreateFormFile("file", "clip.mp4")
	require.NoError(t, err)
	_, err = part.Write(routeTestMP4Bytes())
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	uploadReq := httptest.NewRequest(http.MethodPost, "/v1/files", &uploadBuf)
	uploadReq.Header.Set("Authorization", "Bearer sk-video-alice")
	uploadReq.Header.Set("Content-Type", mw.FormDataContentType())
	uploadRec := httptest.NewRecorder()
	h.router.ServeHTTP(uploadRec, uploadReq)
	require.Equal(t, http.StatusOK, uploadRec.Code, "file upload failed: %s", uploadRec.Body.String())

	var uploaded struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(uploadRec.Body.Bytes(), &uploaded))
	require.NotEmpty(t, uploaded.ID)

	// 2. Intercept the first Codex video_read inference turn so we can cancel the HTTP client mid-turn.
	turnStarted := make(chan struct{})
	turnRelease := make(chan struct{})
	var turnOnce sync.Once
	var sawVideoReadTool atomic.Bool
	h.upstream.customReply = func(aid int64, req *http.Request, body []byte) *http.Response {
		if strings.Contains(req.URL.String(), "/backend-api/codex/responses") {
			for _, tool := range gjson.GetBytes(body, "tools").Array() {
				if tool.Get("name").String() == "video_read" {
					sawVideoReadTool.Store(true)
					break
				}
			}
			turnOnce.Do(func() { close(turnStarted) })
			select {
			case <-turnRelease:
			case <-time.After(5 * time.Second):
			}
			sse := "event: response.completed\n" +
				`data: {"type":"response.completed","response":{"id":"resp_slot_1","object":"response","status":"completed","model":"gpt-5.4","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":50,"output_tokens":10,"total_tokens":60}}}` + "\n\n"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}
		}
		return nil
	}

	// 3. Call the real production POST /v1/responses -> OpenAIGatewayHandler.Responses() path with a real video_read payload.
	reqBody := `{
		"model": "gpt-5.4",
		"stream": false,
		"instructions": "Inspect the uploaded video.",
		"tools": [{"type": "video_read", "execution": "server"}],
		"input": [{
			"type": "message",
			"role": "user",
			"content": [
				{"type": "input_text", "text": "summarize"},
				{"type": "input_video_reference", "execution": "server", "file_id": "` + uploaded.ID + `"}
			]
		}]
	}`
	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()

	respReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(reqBody)).WithContext(clientCtx)
	respReq.Header.Set("Authorization", "Bearer sk-video-alice")
	respReq.Header.Set("Content-Type", "application/json")
	respRec := httptest.NewRecorder()

	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		h.router.ServeHTTP(respRec, respReq)
	}()

	select {
	case <-turnStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for video_read inference turn to reach upstream")
	}
	require.True(t, sawVideoReadTool.Load(), "intercepted request must be on the server-side video_read bridge path")

	// 4. Cancel the client while the first inference turn is actively executing.
	cancelObserved := make(chan struct{})
	stopProbe := context.AfterFunc(clientCtx, func() { close(cancelObserved) })
	defer stopProbe()
	cancelClient()
	select {
	case <-cancelObserved:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for client context cancellation")
	}

	// 5. While the turn is still running, both user and account slots (max=1) must stay held.
	for i := 0; i < 6; i++ {
		uSlot, uErr := h.concurrencySvc.AcquireUserSlot(context.Background(), userID, 1)
		require.NoError(t, uErr)
		if uSlot.Acquired {
			uSlot.ReleaseFunc()
			t.Fatalf("iteration %d: user concurrency slot was released prematurely on client disconnect (handlerDone=%v, status=%d, body=%s)", i, isClosed(handlerDone), respRec.Code, respRec.Body.String())
		}
		aSlot, aErr := h.concurrencySvc.AcquireAccountSlot(context.Background(), accountID, 1)
		require.NoError(t, aErr)
		if aSlot.Acquired {
			aSlot.ReleaseFunc()
			t.Fatalf("iteration %d: account concurrency slot was released prematurely on client disconnect (handlerDone=%v, status=%d, body=%s)", i, isClosed(handlerDone), respRec.Code, respRec.Body.String())
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 6. Complete the active inference turn and wait for Responses() to finish cleanly.
	close(turnRelease)
	select {
	case <-handlerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Responses() handler to finish after turn release")
	}

	// 7. After the turn finishes, both user and account slots must be released and acquirable.
	uAfter, err := h.concurrencySvc.AcquireUserSlot(context.Background(), userID, 1)
	require.NoError(t, err)
	require.True(t, uAfter.Acquired, "user slot must be released when video_read Responses() finishes")
	uAfter.ReleaseFunc()

	aAfter, err := h.concurrencySvc.AcquireAccountSlot(context.Background(), accountID, 1)
	require.NoError(t, err)
	require.True(t, aAfter.Acquired, "account slot must be released when video_read Responses() finishes")
	aAfter.ReleaseFunc()
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
