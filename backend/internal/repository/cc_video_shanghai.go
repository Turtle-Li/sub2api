package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
)

var errFetchUnavailable = errors.New("shanghai video relay unavailable")

func (s *batchImageCOSDeliveryStore) fetchControl(ctx context.Context, key, suffix string, input any, timeout time.Duration) (shanghaidelivery.FetchObjectReceipt, error) {
	var receipt shanghaidelivery.FetchObjectReceipt
	if s.shanghaiRelayURL == "" || s.shanghaiHTTP == nil || !shanghaidelivery.AllowedFetchObjectKey(s.deliveryPrefix, key) {
		return receipt, errFetchUnavailable
	}
	verb := http.MethodPost
	var body io.Reader
	if input == nil {
		verb = http.MethodDelete
	} else {
		payload, err := json.Marshal(input)
		if err != nil {
			return receipt, errFetchUnavailable
		}
		body = bytes.NewReader(payload)
	}
	endpoint := s.shanghaiRelayURL + "/v1/fetch-objects/" + shanghaidelivery.ObjectID(key) + suffix
	req, err := http.NewRequestWithContext(ctx, verb, endpoint, body)
	if err != nil {
		return receipt, errFetchUnavailable
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *s.shanghaiHTTP
	client.Timeout = timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req) //nolint:gosec // G704: validated private controller origin and hex object ID only.
	if err != nil {
		if verb != http.MethodDelete {
			slog.Warn("cc_video.shanghai_fetch_fallback", "stage", shanghaiFetchStage(suffix), "reason", "transport_error")
		}
		return receipt, errFetchUnavailable
	}
	defer func() { _ = res.Body.Close() }()
	if verb == http.MethodDelete && res.StatusCode == 204 {
		return receipt, nil
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 4096))
	if res.StatusCode != 200 {
		var failure shanghaidelivery.FetchError
		if decoder.Decode(&failure) == nil {
			switch failure.Code {
			case "ssrf_blocked", "invalid_url", "too_large", "not_video":
				return receipt, shanghaidelivery.FetchError{Code: failure.Code}
			case "host_not_allowed":
				if !shanghaidelivery.ValidFetchHost(failure.Host) {
					failure.Host = ""
				}
				slog.Warn("cc_video.shanghai_host_not_allowed", "host", failure.Host)
				return receipt, failure
			}
		}
		if res.StatusCode == 404 || res.StatusCode == 405 {
			s.shanghaiFetchUnsupportedUntil.Store(time.Now().Add(batchImageCOSShanghaiNotFoundBackoff).Unix())
		}
		if verb != http.MethodDelete {
			slog.Warn("cc_video.shanghai_fetch_fallback", "stage", shanghaiFetchStage(suffix), "status", res.StatusCode, "code", sanitizeShanghaiFetchFallbackCode(failure.Code))
		}
		return receipt, errFetchUnavailable
	}
	if decoder.Decode(&receipt) != nil || !receipt.Valid() {
		if verb != http.MethodDelete {
			slog.Warn("cc_video.shanghai_fetch_fallback", "stage", shanghaiFetchStage(suffix), "reason", "invalid_receipt")
		}
		return receipt, errFetchUnavailable
	}
	return receipt, nil
}

func shanghaiFetchStage(suffix string) string {
	if suffix == "/publish" {
		return "publish"
	}
	return "stage"
}

func sanitizeShanghaiFetchFallbackCode(code string) string {
	switch code {
	case "upstream_temporary", "upstream_http_4xx", "cos_put_failed", "spool_full", "busy":
		return code
	default:
		return "unknown"
	}
}

func (s *batchImageCOSDeliveryStore) FetchAndPutCCVideoViaShanghai(ctx context.Context, key, target string) (shanghaidelivery.FetchObjectReceipt, error) {
	var empty shanghaidelivery.FetchObjectReceipt
	if time.Now().Unix() < s.shanghaiFetchUnsupportedUntil.Load() {
		return empty, errFetchUnavailable
	}
	staged, err := s.fetchControl(ctx, key, "", shanghaidelivery.FetchRequest{SourceURL: target, MaxBytes: shanghaidelivery.MaxFetchObjectBytes}, 270*time.Second)
	if err != nil {
		return empty, err
	}
	const ttl = 180 * time.Second
	put, err := s.PresignPut(ctx, key, ttl)
	if err != nil {
		return empty, errFetchUnavailable
	}
	head, err := s.PresignHead(ctx, key, ttl)
	if err != nil {
		return empty, errFetchUnavailable
	}
	published, err := s.fetchControl(ctx, key, "/publish", shanghaidelivery.Publish{PutURL: put, HeadURL: head}, 200*time.Second)
	if err != nil {
		return empty, err
	}
	staged.Published = true
	if published != staged {
		return empty, errFetchUnavailable
	}
	return published, nil
}

func (s *batchImageCOSDeliveryStore) AckShanghaiFetchObject(ctx context.Context, key string) error {
	_, err := s.fetchControl(ctx, key, "", nil, 5*time.Second)
	return err
}
