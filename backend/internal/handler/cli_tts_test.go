package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type testGrokHTTPUpstream struct {
	service.HTTPUpstream
	client    *http.Client
	targetURL string
}

func (u *testGrokHTTPUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	if u.targetURL != "" {
		parsed, err := http.NewRequestWithContext(req.Context(), req.Method, u.targetURL+req.URL.Path, req.Body)
		if err != nil {
			return nil, err
		}
		parsed.Header = req.Header.Clone()
		cloned = parsed
	}
	return u.client.Do(cloned)
}

func TestCLITTSHoldReleaseGate_GeminiAdapter408AndEmptyBodyStayFrozen(t *testing.T) {
	gin.SetMode(gin.TestMode)

	runAdapterClientErr := func(clientErr *service.GeminiInteractionClientError) (*cliTTSDispatch, *cliAudioBuffer) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/audio/tts", nil)
		buf := &cliAudioBuffer{
			studioBuffer: studioBuffer{ResponseWriter: c.Writer, header: make(http.Header), status: 200},
			ctx:          context.Background(),
		}
		c.Writer = buf
		state := &cliTTSDispatch{op: "op-tts-test"}
		c.Set("cli_wallet_tts", state)

		// Mirrors gemini_interactions_handler.go clientErr handling path verbatim.
		state.markDispatched(c)
		state.markConfirmedUpstreamRejection(clientErr.StatusCode, clientErr.Body)
		writeOpenAISpeechError(c, clientErr.StatusCode, "invalid_request_error", extractGeminiTTSUpstreamErrorMessage(clientErr.Body))
		return state, buf
	}

	// 1. Upstream HTTP 408 with empty body wrapped by writeOpenAISpeechError into valid JSON MUST NOT release hold.
	s1, b1 := runAdapterClientErr(&service.GeminiInteractionClientError{
		StatusCode: http.StatusRequestTimeout,
		Body:       nil,
	})
	require.Equal(t, http.StatusRequestTimeout, b1.status)
	require.True(t, s1.uncertain)
	require.False(t, s1.confirmedRejected)
	require.False(t, shouldReleaseCLITTSHold(s1, b1), "408 empty body wrapped as JSON must keep hold frozen")

	// 2. Upstream HTTP 408 even with JSON body MUST NOT release hold.
	s2, b2 := runAdapterClientErr(&service.GeminiInteractionClientError{
		StatusCode: http.StatusRequestTimeout,
		Body:       []byte(`{"error":{"message":"deadline exceeded"}}`),
	})
	require.True(t, s2.uncertain)
	require.False(t, shouldReleaseCLITTSHold(s2, b2), "408 JSON body must keep hold frozen")

	// 3. Upstream HTTP 400 with empty raw body synthesized into JSON by adapter MUST NOT release hold.
	s3, b3 := runAdapterClientErr(&service.GeminiInteractionClientError{
		StatusCode: http.StatusBadRequest,
		Body:       []byte("   "),
	})
	require.True(t, s3.uncertain)
	require.False(t, shouldReleaseCLITTSHold(s3, b3), "empty upstream error body synthesized into JSON must keep hold frozen")

	// 4. Upstream HTTP 400 with non-JSON raw error text wrapped into JSON by adapter MUST NOT release hold.
	s4NonJSON, b4NonJSON := runAdapterClientErr(&service.GeminiInteractionClientError{
		StatusCode: http.StatusBadRequest,
		Body:       []byte("plain text upstream proxy rejection"),
	})
	require.True(t, json.Valid(b4NonJSON.buf.Bytes()), "adapter wrapped client response into valid JSON")
	require.True(t, s4NonJSON.uncertain)
	require.False(t, shouldReleaseCLITTSHold(s4NonJSON, b4NonJSON), "non-JSON raw upstream error wrapped as JSON must keep hold frozen")

	// 5. Clean non-timeout upstream 400 with explicit raw JSON error body MAY release hold.
	s4, b4 := runAdapterClientErr(&service.GeminiInteractionClientError{
		StatusCode: http.StatusBadRequest,
		Body:       []byte(`{"error":{"message":"invalid voice parameter"}}`),
	})
	require.False(t, s4.uncertain)
	require.True(t, s4.confirmedRejected)
	require.True(t, shouldReleaseCLITTSHold(s4, b4), "explicit non-timeout 400 JSON rejection should release hold")

	// 6. Pre-dispatch local 400 rejection (never sent upstream) MAY release hold.
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	buf := &cliAudioBuffer{
		studioBuffer: studioBuffer{ResponseWriter: c.Writer, header: make(http.Header), status: 200},
		ctx:          context.Background(),
	}
	c.Writer = buf
	writeOpenAISpeechError(c, http.StatusBadRequest, "invalid_request_error", "unsupported format")
	s5 := &cliTTSDispatch{op: "op-pre-dispatch"}
	require.False(t, s5.dispatched)
	require.True(t, shouldReleaseCLITTSHold(s5, buf))
}

func TestCLITTSHoldReleaseGate_RealGrokForwardErrorPipeline(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var respStatus int
	var respBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(respStatus)
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	gwSvc := service.NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil, nil,
		&config.Config{},
		nil, nil, nil, nil, nil,
		&testGrokHTTPUpstream{client: srv.Client(), targetURL: srv.URL},
		nil, nil, nil, nil, nil, nil, nil, nil,
	)
	acc := &service.Account{
		ID:       9,
		Platform: service.PlatformGrok,
		Type:     service.AccountTypeAPIKey,
		Status:   service.StatusActive,
		Credentials: map[string]any{
			"api_key":  "xai-test",
			"base_url": "https://api.x.ai/v1",
		},
	}

	runRealGrok := func(status int, rawBody string) (*cliTTSDispatch, *cliAudioBuffer) {
		respStatus, respBody = status, rawBody
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/audio/tts", nil)
		buf := &cliAudioBuffer{
			studioBuffer: studioBuffer{ResponseWriter: c.Writer, header: make(http.Header), status: 200},
			ctx:          context.Background(),
		}
		c.Writer = buf
		state := &cliTTSDispatch{op: "op-grok-tts"}
		c.Set("cli_wallet_tts", state)

		// Execute the exact production sequence: markDispatched -> ForwardGrokVoice -> GetUpstreamRawRejection.
		state.markDispatched(c)
		_, forwardErr := gwSvc.ForwardGrokVoice(context.Background(), c, acc, "tts", []byte(`{"text":"hello","voice_id":"ara"}`), "application/json")
		require.Error(t, forwardErr)
		if rej, ok := service.GetUpstreamRawRejection(c); ok {
			state.markConfirmedUpstreamRejection(rej.StatusCode, rej.RawBody)
		} else {
			state.markUncertain()
		}
		return state, buf
	}

	// 1. Grok HTTP 400 + empty raw body: writeGrokMediaErrorResponse synthesizes valid JSON in buf,
	//    but raw upstream body was empty -> MUST stay frozen (uncertain)!
	sEmpty, bEmpty := runRealGrok(http.StatusBadRequest, "")
	require.Equal(t, http.StatusBadRequest, bEmpty.status)
	require.True(t, json.Valid(bEmpty.buf.Bytes()), "writeGrokMediaErrorResponse wraps empty body into valid JSON")
	require.True(t, sEmpty.uncertain)
	require.False(t, sEmpty.confirmedRejected)
	require.False(t, shouldReleaseCLITTSHold(sEmpty, bEmpty), "Grok 400 + empty raw body MUST NOT release hold")

	// 2. Grok HTTP 408 + empty raw body -> MUST stay frozen!
	s408, b408 := runRealGrok(http.StatusRequestTimeout, "")
	require.True(t, s408.uncertain)
	require.False(t, shouldReleaseCLITTSHold(s408, b408), "Grok 408 + empty body MUST NOT release hold")

	// 3. Grok HTTP 400 + non-JSON raw text -> wrapped by adapter, MUST stay frozen!
	sPlain, bPlain := runRealGrok(http.StatusBadRequest, "bad request from edge proxy")
	require.True(t, json.Valid(bPlain.buf.Bytes()))
	require.True(t, sPlain.uncertain)
	require.False(t, shouldReleaseCLITTSHold(sPlain, bPlain), "Grok 400 + non-JSON raw body MUST NOT release hold")

	// 4. Grok HTTP 400 + explicit raw JSON rejection -> MAY release hold!
	sOK, bOK := runRealGrok(http.StatusBadRequest, `{"error":"invalid voice_id"}`)
	require.False(t, sOK.uncertain)
	require.True(t, sOK.confirmedRejected)
	require.True(t, shouldReleaseCLITTSHold(sOK, bOK), "Grok 400 + explicit raw JSON rejection should release hold")
}
