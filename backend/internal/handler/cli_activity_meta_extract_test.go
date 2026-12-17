//go:build unit

package handler

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func TestPeekRequestConfigBestEffortPreservesBodyAndNeverLeaksPrompt(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name      string
		op        int16
		body      string
		wantModel string
		check     func(t *testing.T, m *service.MediaActivityMeta)
	}{
		{
			name:      "image with reference and count",
			op:        service.MediaActivityOpImage,
			body:      `{"model":"nano-banana-2","prompt":"secret prompt never save","n":2,"size":"1024x1024","aspect_ratio":"16:9","reference_images":["https://a/1.png"]}`,
			wantModel: "nano-banana-2",
			check: func(t *testing.T, m *service.MediaActivityMeta) {
				if m == nil || m.ImageCount != 2 || m.Resolution != "1024x1024" || m.AspectRatio != "16:9" || !m.HasReferenceImage || m.Mode != "image_to_image" {
					t.Fatalf("unexpected image meta: %+v", m)
				}
			},
		},
		{
			name:      "video first_last_frame",
			op:        service.MediaActivityOpVideo,
			body:      `{"model":"seedance-2.5","duration":10,"resolution":"1080p","aspect_ratio":"9:16","first_frame":"a.png","last_frame":"b.png"}`,
			wantModel: "seedance-2.5",
			check: func(t *testing.T, m *service.MediaActivityMeta) {
				if m == nil || m.DurationSec != 10 || m.Resolution != "1080p" || m.Mode != "first_last_frame" || !m.HasReferenceImage {
					t.Fatalf("unexpected video meta: %+v", m)
				}
			},
		},
		{
			name:      "tts counts runes and detects custom voice",
			op:        service.MediaActivityOpTTS,
			body:      `{"model":"speech-2.6","input":"你好世界！","voice":"cv_team_host"}`,
			wantModel: "speech-2.6",
			check: func(t *testing.T, m *service.MediaActivityMeta) {
				if m == nil || m.BilledChars != 5 || m.VoiceName != "cv_team_host" || !m.CustomVoice {
					t.Fatalf("unexpected tts meta: %+v", m)
				}
			},
		},
		{
			name:      "bgm instrumental",
			op:        service.MediaActivityOpBGM,
			body:      `{"model":"suno-v4","instrumental":true,"duration":45,"style":"ambient"}`,
			wantModel: "suno-v4",
			check: func(t *testing.T, m *service.MediaActivityMeta) {
				if m == nil || m.Instrumental == nil || !*m.Instrumental || m.DurationSec != 45 || m.Style != "ambient" {
					t.Fatalf("unexpected bgm meta: %+v", m)
				}
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/test", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			c.Request = req

			gotModel, gotMeta := peekRequestConfigBestEffort(c, tc.op)
			if gotModel != tc.wantModel {
				t.Fatalf("want model %q, got %q", tc.wantModel, gotModel)
			}
			tc.check(t, gotMeta)

			// Body must remain readable verbatim by downstream handlers.
			restored, err := io.ReadAll(c.Request.Body)
			if err != nil {
				t.Fatalf("failed reading restored body: %v", err)
			}
			if string(restored) != tc.body {
				t.Fatalf("body mismatch after peek: got %q", string(restored))
			}
			if strings.Contains(gotMeta.VoiceName, "secret") || strings.Contains(gotMeta.Style, "secret") {
				t.Fatalf("prompt leaked into meta: %+v", gotMeta)
			}
		})
	}
}

func TestUserUsageWalletScopeQueryParam(t *testing.T) {
	t.Parallel()
	repo := &userUsageRepoCapture{}
	router := newUserUsageRequestTypeTestRouter(repo)

	req := httptest.NewRequest(http.MethodGet, "/usage?wallet_scope=team", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || repo.listFilters.WalletScope != "team" {
		t.Fatalf("expected team 200, got code=%d scope=%q", rec.Code, repo.listFilters.WalletScope)
	}

	req = httptest.NewRequest(http.MethodGet, "/usage/stats?wallet_scope=personal", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || repo.statsFilters.WalletScope != "personal" {
		t.Fatalf("expected personal 200, got code=%d scope=%q", rec.Code, repo.statsFilters.WalletScope)
	}

	req = httptest.NewRequest(http.MethodGet, "/usage?wallet_scope=all", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || repo.listFilters.WalletScope != "" {
		t.Fatalf("expected all normalized to empty, got code=%d scope=%q", rec.Code, repo.listFilters.WalletScope)
	}

	req = httptest.NewRequest(http.MethodGet, "/usage?wallet_scope=bogus", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid wallet_scope, got %d", rec.Code)
	}
}
