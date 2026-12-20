package handler

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCLIM3EnrollmentRejectsURLAndForgedUpload(t *testing.T) {
	for _, s := range []string{"url", "file", "oversize"} {
		t.Run(s, func(t *testing.T) {
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			require.NoError(t, mw.WriteField("target_model", "qwen3-tts-vc"))
			if s == "url" {
				require.NoError(t, mw.WriteField("url", "https://example.test/sample.wav"))
			} else {
				p, e := mw.CreateFormFile("file", "sample.wav")
				require.NoError(t, e)
				sample := "not a sound file"
				if s == "oversize" {
					sample = "RIFF0000WAVE" + strings.Repeat("x", 10<<20)
				}
				_, e = p.Write([]byte(sample))
				require.NoError(t, e)
			}
			require.NoError(t, mw.Close())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/", &body)
			c.Request.Header.Set("Content-Type", mw.FormDataContentType())
			_, _, e := parseCLIVoice(c, false)
			require.Error(t, e)
		})
	}
}
func TestCLIM3GeminiAudioIntent(t *testing.T) {
	for _, b := range []string{`{"generationConfig":{"responseModalities":["AUDIO"]}}`, `{"generation_config":{"response_modalities":[3]}}`, `{"generationConfig":{"responseModalities":["TEXT"]},"generationConfig":{"responseModalities":["AUDIO"]}}`} {
		require.True(t, geminiAudioOutput([]byte(b), "alias"))
	}
	require.False(t, geminiAudioOutput([]byte(`{"contents":[{"inlineData":{"mimeType":"audio/wav"}}]}`), "text-model"))
	require.True(t, geminiAudioOutput(nil, "gemini-preview-tts"))
}

func TestCLIM3EnrollmentCountsMultipartEpilogue(t *testing.T) {
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	require.NoError(t, m.WriteField("target_model", "qwen3-tts-vc"))
	require.NoError(t, m.Close())
	for _, chunked := range []bool{true, false} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", io.MultiReader(bytes.NewReader(body.Bytes()), strings.NewReader(strings.Repeat("x", 16<<20))))
		if !chunked {
			c.Request.ContentLength = int64(body.Len() + 16<<20)
		}
		c.Request.Header.Set("Content-Type", m.FormDataContentType())
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<20)
		_, _, err := parseCLIVoice(c, true)
		var size *http.MaxBytesError
		require.ErrorAs(t, err, &size)
	}
}

func TestParseCLIVoice_ScopeValidation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		scope     string
		wantScope string
		wantErr   bool
	}{
		{name: "default empty is auto", scope: "", wantScope: "auto"},
		{name: "explicit auto", scope: "AUTO", wantScope: "auto"},
		{name: "explicit team", scope: "team", wantScope: "team"},
		{name: "explicit personal", scope: "Personal", wantScope: "personal"},
		{name: "invalid scope rejected", scope: "org", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			require.NoError(t, mw.WriteField("target_model", "qwen3-tts-vc"))
			if tc.scope != "" {
				require.NoError(t, mw.WriteField("scope", tc.scope))
			}
			require.NoError(t, mw.Close())

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/", &body)
			c.Request.Header.Set("Content-Type", mw.FormDataContentType())

			in, _, err := parseCLIVoice(c, true)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantScope, in.Scope)
		})
	}
}
