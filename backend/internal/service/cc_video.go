package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
)

const CCVideoCreate GrokMediaEndpoint = "cc_video_create"

var (
	ccNativeID            = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	ccPublicID            = regexp.MustCompile(`^ccv_[a-f0-9]{32}$`)
	ErrCCInputUnavailable = errors.New("inline CC media inputs require private COS storage")
	errCCInvalid          = errors.New("invalid CC video model, duration, canvas or media")
	errCCUnconfirmed      = errors.New("CC video outcome unconfirmed; do not resubmit")
	errCCNotSent          = errors.New("CC video not dispatched")
)

func IsCCVideoTaskID(id string) bool { return ccPublicID.MatchString(id) }

type CCVideoRequest struct {
	Model   string      `json:"model"`
	Size    string      `json:"size"`
	Seconds int         `json:"seconds"`
	Prompt  string      `json:"prompt"`
	Media   CCMediaList `json:"media,omitempty"`
	QuoteID string      `json:"quote_id"`
}

func (r CCVideoRequest) hasVideo() bool { return r.Media.HasVideo() }

func (r CCVideoRequest) Info() GrokMediaRequestInfo {
	res, ratio := ccCanvas(r.Model, r.Size)
	info := GrokMediaRequestInfo{Model: r.Model, Prompt: r.Prompt, Size: r.Size, Resolution: res, AspectRatio: ratio, DurationSeconds: r.Seconds}
	for _, m := range r.Media {
		if m.Type == "first_frame" || m.Type == "last_frame" || m.Type == "reference_image" {
			info.InputImageURLs = append(info.InputImageURLs, m.URL)
		}
	}
	return info
}
func ParseCCVideoRequest(contentType string, body []byte) (*CCVideoRequest, error) {
	ct, _, err := mime.ParseMediaType(contentType)
	if err != nil || ct != "application/json" || len(body) > 24<<20 || !utf8.Valid(body) {
		return nil, errCCInvalid
	}
	if _, conflict := requestmodel.ConflictingField(contentType, body); conflict {
		return nil, errCCInvalid
	}
	r, err := parseCCFields(body)
	if err != nil || !ValidVideoStudioPrompt(r.Model, r.Prompt) || r.Seconds < 5 || r.Seconds > 30 || r.Media.Validate() != nil {
		return nil, errCCInvalid
	}
	return r, nil
}
func decodeCCMedia(value string) (string, []byte, error) {
	head, raw, _ := strings.Cut(value, ",")
	typ := strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")
	switch typ {
	case "image/png", "image/jpeg", "image/webp", "audio/mpeg", "audio/wav", "video/webm", "video/mp4":
	default:
		return "", nil, errCCInvalid
	}
	if len(raw) > base64.StdEncoding.EncodedLen(8<<20) {
		return "", nil, errCCInvalid
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) == 0 || len(b) > 8<<20 || !MatchesVideoStudioMediaType(b, typ) {
		return "", nil, errCCInvalid
	}
	return typ, b, nil
}

type ccInputStore interface {
	Put(context.Context, string, string, io.Reader, int64) error
	PresignGet(context.Context, string, string, time.Duration) (string, error)
	Delete(context.Context, []string) error
}

func (s *OpenAIGatewayService) ccStore() ccInputStore {
	if s.mediaCloud == nil {
		return nil
	}
	store, _ := s.mediaCloud.objectStore.(ccInputStore)
	return store
}
func ccInputKeys(j DurableVideoJob) []string {
	keys := make([]string, j.CCInputCount)
	for i := range keys {
		keys[i] = fmt.Sprintf("cc-private/inputs/%s/%d", j.ID, i)
	}
	return keys
}
func cleanupCCInputs(ctx context.Context, store ccInputStore, j DurableVideoJob) error {
	if j.CCInputCount == 0 {
		return nil
	}
	if store == nil {
		return ErrCCInputUnavailable
	}
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return store.Delete(clean, ccInputKeys(j))
}
func (r CCVideoRequest) body(ctx context.Context, j DurableVideoJob, store ccInputStore) ([]byte, error) {
	p := j.CCPlan
	media := append(CCMediaList(nil), r.Media...)
	keys := ccInputKeys(j)
	n := 0
	for i, m := range media {
		if !strings.HasPrefix(m.URL, "data:") {
			continue
		}
		if store == nil || n >= len(keys) {
			return nil, ErrCCInputUnavailable
		}
		typ, b, err := decodeCCMedia(m.URL)
		if err != nil {
			return nil, err
		}
		key := keys[n]
		n++
		if store.Put(ctx, key, typ, bytes.NewReader(b), int64(len(b))) != nil {
			return nil, ErrCCInputUnavailable
		}
		signed, err := store.PresignGet(ctx, key, "", time.Hour)
		if err != nil || !strings.HasPrefix(signed, "https://") {
			return nil, ErrCCInputUnavailable
		}
		media[i].URL = signed
	}
	input := map[string]any{"prompt": r.Prompt}
	if len(media) > 0 {
		input["media"] = media
	}
	return json.Marshal(map[string]any{"model": p.UpstreamModel, "input": input, "parameters": map[string]any{"duration": p.Seconds, "ratio": p.Ratio, "resolution": p.Resolution}})
}

type ccReceipt struct {
	ID     string `json:"task_id"`
	Status string `json:"status"`
	URL    string `json:"object"`
}

func decodeCCReceipt(reader io.Reader, expected string) (ccReceipt, error) {
	var r ccReceipt
	b, err := io.ReadAll(io.LimitReader(reader, 256<<10+1))
	if err != nil || len(b) > 256<<10 || json.Unmarshal(b, &r) != nil || expected != "" && r.ID != "" && r.ID != expected {
		return ccReceipt{}, errCCUnconfirmed
	}
	if r.Status == "FAILED" || strings.HasPrefix(r.Status, "FAILED:") {
		if r.URL != "" {
			return ccReceipt{}, errCCUnconfirmed
		}
		r.Status = "FAILED"
		return r, nil
	}
	if expected == "" && !ccNativeID.MatchString(r.ID) {
		return ccReceipt{}, errCCUnconfirmed
	}
	switch r.Status {
	case "SUCCEEDED":
		if expected != "" && (!strings.HasPrefix(r.URL, "https://") || !goodPutVideoMediaURL(r.URL, "video")) {
			return ccReceipt{}, errCCUnconfirmed
		}
		return r, nil
	case "PENDING", "RUNNING":
		return r, nil
	}
	return ccReceipt{}, errCCUnconfirmed
}
func (s *OpenAIGatewayService) sendCC(ctx context.Context, a *Account, native string, body []byte) (ccReceipt, error) {
	if !a.supportsCCVideo() || a.IsShadow() || native != "" && !ccNativeID.MatchString(native) || !runtimegate.SharedWorkAllowed() || ctx.Err() != nil {
		return ccReceipt{}, errCCNotSent
	}
	if _, err := s.validateUpstreamBaseURL(CCVideoOrigin); err != nil {
		return ccReceipt{}, errCCNotSent
	}
	proxy, err := ResolveAccountProxyURL(a)
	if err != nil {
		return ccReceipt{}, errCCNotSent
	}
	token := strings.TrimSpace(a.GetCredential("api_key"))
	if token == "" {
		return ccReceipt{}, errCCNotSent
	}
	target, method := CCVideoOrigin+"/v1/videos", http.MethodPost
	if native != "" {
		method = http.MethodGet
		target += "/" + native
	} else if len(body) == 0 {
		return ccReceipt{}, errCCNotSent
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(ctx))
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return ccReceipt{}, errCCNotSent
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpUpstream.Do(req, proxy, a.ID, a.Concurrency)
	if err != nil {
		return ccReceipt{}, errCCUnconfirmed
	}
	defer func() { _ = resp.Body.Close() }()
	if native == "" {
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
			// A rejection must be explicit. A conflicting receipt is not a safe refund.
			result, decodeErr := decodeCCReceipt(resp.Body, "")
			if decodeErr == nil && result.Status == "FAILED" && result.ID == "" {
				return result, nil
			}
			return ccReceipt{}, errCCUnconfirmed
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ccReceipt{}, errCCUnconfirmed
	}
	return decodeCCReceipt(resp.Body, native)
}
