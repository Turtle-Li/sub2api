package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type breakdownCut struct {
	ShotID     int               `json:"shot_id"`
	StartMS    int               `json:"start_ms"`
	EndMS      int               `json:"end_ms"`
	DurationMS int               `json:"duration_ms"`
	Transition string            `json:"transition_out_detected"`
	Keyframes  map[string]string `json:"keyframes_b64,omitempty"`
}
type breakdownMedia struct {
	SourceMeta   VideoBreakdownSourceMeta `json:"source_meta"`
	Shots        []breakdownCut           `json:"shots"`
	ContactSheet string                   `json:"contact_sheet_b64"`
	CoverThumb   string                   `json:"cover_thumb_b64"`
	Analysis     string                   `json:"analysis_480p_b64"`
	Transcript   string                   `json:"-"`
}

func (m *breakdownMedia) cuts() []breakdownCut {
	cuts := append([]breakdownCut(nil), m.Shots...)
	for i := range cuts {
		cuts[i].Keyframes = nil
	}
	return cuts
}

type breakdownFailure struct {
	Reason            string
	RetryableFailover bool
}

var breakdownHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Never propagate HTTP errors (they may include the private host), response bodies or headers.
func breakdownPost(ctx context.Context, endpoint, auth, key, contentType string, body io.Reader, contentLength, maxBytes int64, out any) *breakdownFailure {
	invalid := &breakdownFailure{"upstream_error", false}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, body)
	if err != nil {
		return invalid
	}
	if contentLength > 0 {
		req.ContentLength = contentLength
	}
	req.Header.Set("Content-Type", contentType)
	if key != "" {
		if auth == "x-goog-api-key" {
			req.Header.Set(auth, key)
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	resp, err := breakdownHTTP.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &breakdownFailure{"timeout", true}
		}
		return invalid
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == 429:
		return &breakdownFailure{"busy", true}
	case resp.StatusCode == 408 || resp.StatusCode == 504:
		return &breakdownFailure{"timeout", true}
	case resp.StatusCode >= 500:
		return &breakdownFailure{"upstream_error", true}
	case resp.StatusCode != 200:
		return invalid
	}
	reader := &io.LimitedReader{R: resp.Body, N: maxBytes + 1}
	dec := json.NewDecoder(reader)
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF || reader.N == 0 {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &breakdownFailure{"timeout", true}
		}
		return invalid
	}
	return nil
}

func breakdownExtension(data []byte) string {
	switch sniffMuseMedia(data) {
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/webm":
		return ".webm"
	}
	return ""
}

func (s *VideoBreakdownService) preprocess(ctx context.Context, in VideoBreakdownInput) (*breakdownMedia, *breakdownFailure) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for attempt := 0; ; attempt++ {
		m, fail := s.preprocessOnce(ctx, in)
		// Only an explicit busy response proves the single-worker lock refused
		// admission. Never replay an ambiguous timeout or provider submission.
		if fail == nil || fail.Reason != "busy" || attempt == 3 {
			return m, fail
		}
		delay := time.Second << attempt
		select {
		case <-ctx.Done():
			return nil, &breakdownFailure{"timeout", true}
		case <-time.After(delay + rand.N(delay/4)):
		}
	}
}

func (s *VideoBreakdownService) preprocessOnce(ctx context.Context, in VideoBreakdownInput) (*breakdownMedia, *breakdownFailure) {
	var src io.Reader = bytes.NewReader(in.File)
	size, ext := int64(len(in.File)), breakdownExtension(in.File)
	if in.FilePath != "" {
		f, err := os.Open(in.FilePath)
		if err != nil {
			return nil, &breakdownFailure{"invalid_input", false}
		}
		defer func() { _ = f.Close() }()
		src, size, ext = f, in.FileSize, in.extension
	}
	// Only buffer the multipart headers and trailer, not another copy of the upload.
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	if w.WriteField("detector", in.Detector) != nil {
		return nil, &breakdownFailure{"invalid_input", false}
	}
	_, err := w.CreateFormFile("file", "video"+ext)
	split := b.Len()
	if err != nil || w.Close() != nil {
		return nil, &breakdownFailure{"invalid_input", false}
	}
	body := io.MultiReader(bytes.NewReader(b.Bytes()[:split]), src, bytes.NewReader(b.Bytes()[split:]))
	totalLen := int64(b.Len()) + size
	var m breakdownMedia
	if fail := breakdownPost(ctx, s.cfg.PreprocessURL+"/v1/preprocess", "bearer", s.cfg.PreprocessAPIKey, w.FormDataContentType(), body, totalLen, 128<<20, &m); fail != nil {
		return nil, fail
	}
	if m.SourceMeta.DurationMS <= 0 || m.SourceMeta.DurationMS > s.cfg.MaxDurationSeconds*1000 || len(m.Shots) == 0 || m.ContactSheet == "" || len(m.ContactSheet) > 12<<20 {
		return nil, &breakdownFailure{"invalid_media", false}
	}
	if _, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(m.ContactSheet))); err != nil {
		return nil, &breakdownFailure{"invalid_media", false}
	}
	end := 0
	for i, c := range m.Shots {
		if c.ShotID != i+1 || c.StartMS != end || c.EndMS <= end || c.EndMS > m.SourceMeta.DurationMS || c.DurationMS != c.EndMS-c.StartMS {
			return nil, &breakdownFailure{"invalid_media", false}
		}
		end = c.EndMS
	}
	if end != m.SourceMeta.DurationMS {
		return nil, &breakdownFailure{"invalid_media", false}
	}
	return &m, nil
}

func postBreakdownJSON(ctx context.Context, p config.VideoBreakdownProviderConfig, path string, body, out any) *breakdownFailure {
	raw, err := json.Marshal(body)
	if err != nil {
		return &breakdownFailure{"invalid_input", false}
	}
	return breakdownPost(ctx, p.BaseURL+path, p.AuthMode, p.APIKey, "application/json", bytes.NewReader(raw), int64(len(raw)), 4<<20, out)
}
