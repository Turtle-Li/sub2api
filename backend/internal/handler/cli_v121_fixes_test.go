package handler

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCLISkillDocsByteIdentical(t *testing.T) {
	t.Parallel()

	backendSkill, err := os.ReadFile(filepath.Join("cli_skill.md"))
	require.NoError(t, err)
	cliSkill, err := os.ReadFile(filepath.Join("..", "..", "..", "cli", "skills", "ttai-creative", "SKILL.md"))
	require.NoError(t, err)
	require.Equal(t, string(backendSkill), string(cliSkill), "backend/internal/handler/cli_skill.md and cli/skills/ttai-creative/SKILL.md must stay byte-identical")
	require.NotContains(t, string(backendSkill), "sub2", "CLI skill doc must not expose sub2 branding")
	require.NotContains(t, string(backendSkill), "Sub2", "CLI skill doc must not expose Sub2 branding")
	require.NotContains(t, string(backendSkill), "SUB2", "CLI skill doc must not expose SUB2 branding")
}

func TestAudioStudioUploadAcceptsTTSAndVoiceoverKind(t *testing.T) {
	gin.SetMode(gin.TestMode)

	store := newHandlerMemAudioStore()
	blobs := newHandlerMemBlobStore()
	svc := service.NewAudioStudioService(store, blobs, nil)
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewAudioStudioHandler(svc, nil, nil, nil, nil, nil, nil, cfg)
	userID := int64(202)
	r := newTestAudioStudioRouter(h, &userID)

	for _, tc := range []struct {
		rawKind    string
		wantStatus int
		wantKind   string
	}{
		{rawKind: "tts", wantStatus: http.StatusOK, wantKind: "tts"},
		{rawKind: "voiceover", wantStatus: http.StatusOK, wantKind: "tts"},
		{rawKind: "invalid_kind", wantStatus: http.StatusBadRequest},
	} {
		t.Run(tc.rawKind, func(t *testing.T) {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("kind", tc.rawKind)
			_ = mw.WriteField("title", "镜1旁白")
			part, err := mw.CreateFormFile("file", "voice.wav")
			require.NoError(t, err)
			_, _ = part.Write(makeMinimalWAV(1))
			require.NoError(t, mw.Close())

			req := httptest.NewRequest(http.MethodPost, "/api/v1/audio-studio/upload", &buf)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.wantStatus, w.Code, "body=%s", w.Body.String())
			if tc.wantStatus == http.StatusOK {
				var resp struct {
					Code int `json:"code"`
					Data struct {
						ID   string `json:"id"`
						Kind string `json:"kind"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				require.NotEmpty(t, resp.Data.ID)
				require.Equal(t, tc.wantKind, resp.Data.Kind)
			}
		})
	}
}

func TestCanvasDecodeUnknownFieldReportsDetail(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/canvases/test", bytes.NewBufferString(`{"title":"x","revision":1,"unknown_extra":true}`))
	c.Request.Header.Set("Content-Type", "application/json")
	var payload service.CanvasUpdate
	ok := canvasDecode(c, &payload)
	require.False(t, ok)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "unknown field")
	require.Contains(t, w.Body.String(), "画布内容无效")
}

func TestCLITTSRequestHashBackwardCompatibility(t *testing.T) {
	t.Parallel()

	// v1.2.0 TTS canonical struct shape (without board_id/title)
	var oldShape struct {
		Model, Voice, Input string
		VoiceID             string  `json:"voice_id"`
		Text                string  `json:"text"`
		Format              string  `json:"response_format"`
		Speed               float64 `json:"speed"`
		Instructions        string  `json:"instructions"`
	}
	oldShape.Model = "qwen-audio-3.1-tts-plus"
	oldShape.Voice = "Cherry"
	oldShape.Input = "你好世界"
	oldShape.Format = "wav"
	oldShape.Speed = 1.0

	// v1.2.1 TTS canonical struct shape (with omitempty on optional canvas fields)
	var newShape struct {
		Model, Voice, Input string
		VoiceID             string  `json:"voice_id"`
		Text                string  `json:"text"`
		Format              string  `json:"response_format"`
		Speed               float64 `json:"speed"`
		Instructions        string  `json:"instructions"`
		BoardID             string  `json:"board_id,omitempty"`
		Title               string  `json:"title,omitempty"`
	}
	newShape.Model = oldShape.Model
	newShape.Voice = oldShape.Voice
	newShape.Input = oldShape.Input
	newShape.Format = oldShape.Format
	newShape.Speed = oldShape.Speed

	oldBytes, err := json.Marshal(oldShape)
	require.NoError(t, err)
	newBytes, err := json.Marshal(newShape)
	require.NoError(t, err)
	require.Equal(t, string(oldBytes), string(newBytes))
	require.Equal(t, cliHash(oldBytes), cliHash(newBytes))
}
