package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
)

func TestAnalyzeAudioRequiresSignatureAndSupportsMultipart(t *testing.T) {
	const secret = "test-render-secret"
	s := newRenderServer(secret, 1, 1, time.Second*20, "").routes()
	audio, _, _, ok := canvasrender.LoadPresetBGMBytes("", "bright-brand")
	if !ok {
		t.Fatal("fixture unavailable")
	}
	timestamp, signature := canvasrender.SignPayload(secret, time.Now(), audio)
	for _, wrapped := range []bool{false, true} {
		upload, contentType := audio, "application/octet-stream"
		if wrapped {
			var buf bytes.Buffer
			w := multipart.NewWriter(&buf)
			part, err := w.CreateFormFile("file", "music.wav")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = part.Write(audio)
			_ = w.Close()
			upload = buf.Bytes()
			contentType = w.FormDataContentType()
		}
		for _, valid := range []bool{false, true} {
			q := httptest.NewRequest("POST", "/analyze-audio", bytes.NewReader(upload))
			q.Header.Set("Content-Type", contentType)
			if valid {
				q.Header.Set(canvasrender.HeaderTimestamp, timestamp)
				q.Header.Set(canvasrender.HeaderSignature, signature)
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, q)
			if !valid {
				if rec.Code != 401 {
					t.Fatalf("unsigned request: %d", rec.Code)
				}
				continue
			}
			if rec.Code != 200 {
				t.Fatalf("valid request: %d %s", rec.Code, rec.Body.String())
			}
			var out canvasrender.AudioEnergyAnalysis
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.EnergyCurve) != 96 || out.DurationMS <= 0 {
				t.Fatalf("invalid analysis: %v", err)
			}
		}
	}
}
