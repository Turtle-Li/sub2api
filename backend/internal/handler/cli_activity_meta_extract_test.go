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

func TestBuildVideoAndImageActivityMetaAndLargePayloadModelPeek(t *testing.T) {
	t.Parallel()

	// Large >64KiB payload with base64 reference image must still yield model via peekModelFieldFromRaw.
	largePadding := strings.Repeat("A", 80<<10)
	largeRaw := []byte(`{"model":"muse-video","seconds":30,"size":"16:9","references":["data:image/png;base64,` + largePadding + `"]}`)
	if got := peekModelFieldFromRaw(largeRaw); got != "muse-video" {
		t.Fatalf("expected muse-video from large payload, got %q", got)
	}

	// Video submission metadata extraction across modes.
	vm := buildVideoStudioActivityMeta(studioSubmission{
		Model:      "muse-video",
		Seconds:    30,
		Size:       "16:9",
		Prompt:     "barista",
		References: studioReferences{"data:image/png;base64,abc"},
	})
	if vm == nil || vm.DurationSec != 30 || vm.Resolution != "16:9" || vm.Mode != "image_to_video" || !vm.HasReferenceImage {
		t.Fatalf("unexpected muse ref video meta: %+v", vm)
	}

	vmExtend := buildVideoStudioActivityMeta(studioSubmission{
		Model:     "muse-video",
		Seconds:   15,
		Size:      "9:16",
		VideoMode: "extend",
	})
	if vmExtend == nil || vmExtend.Mode != "extend" || vmExtend.DurationSec != 15 {
		t.Fatalf("unexpected extend video meta: %+v", vmExtend)
	}

	vmFrames := buildVideoStudioActivityMeta(studioSubmission{
		Model:   "seedance-2.5",
		Seconds: 21,
		Size:    "720x1280",
		First:   "https://example.com/a.png",
		Last:    "https://example.com/b.png",
	})
	if vmFrames == nil || vmFrames.Mode != "first_last_frame" || vmFrames.DurationSec != 21 || vmFrames.Resolution != "720x1280" {
		t.Fatalf("unexpected frames video meta: %+v", vmFrames)
	}

	// Image submission metadata extraction.
	im := buildBatchImageActivityMeta(service.BatchImageSubmitRequest{
		Model:       "gemini-3.1-flash-image",
		ImageSize:   "2K",
		AspectRatio: "16:9",
		Items: []service.BatchImageSubmitItem{
			{Prompt: "scene 1", OutputCount: 2},
			{Prompt: "scene 2", ReferenceImages: []service.BatchImageReferenceInput{{ID: "r1"}}},
		},
	})
	if im == nil || im.ImageCount != 3 || im.Resolution != "2K" || im.AspectRatio != "16:9" || !im.HasReferenceImage || im.Mode != "image_to_image" {
		t.Fatalf("unexpected batch image meta: %+v", im)
	}

	// Response parser fallback captures model from data.model.
	parsed := parseCLIActivityResponse([]byte(`{"ok":true,"data":{"id":"job-1","model":"seedance-2.5","status":"queued"}}`))
	if parsed.resourceID != "job-1" || parsed.model != "seedance-2.5" {
		t.Fatalf("unexpected parsed response: %+v", parsed)
	}
}
