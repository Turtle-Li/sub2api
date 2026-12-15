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
	cliSkill, err := os.ReadFile(filepath.Join("..", "..", "..", "cli", "skills", "sub2-creative", "SKILL.md"))
	require.NoError(t, err)
	require.Equal(t, string(backendSkill), string(cliSkill), "backend/internal/handler/cli_skill.md and cli/skills/sub2-creative/SKILL.md must stay byte-identical")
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
