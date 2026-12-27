package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

// APIError captures structured errors returned by TTAPI CLI endpoints.
type APIError struct {
	StatusCode     int      `json:"status_code"`
	Code           string   `json:"code,omitempty"`
	Message        string   `json:"message"`
	RetryAfter     int      `json:"retry_after,omitempty"`
	RetryPolicy    string   `json:"retry_policy,omitempty"`
	OperationID    string   `json:"operation_id,omitempty"`
	ResourceID     string   `json:"resource_id,omitempty"`
	Alternatives   []string `json:"alternatives,omitempty"`
	AvailableSizes []string `json:"available_sizes,omitempty"`
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("HTTP %d [%s]: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
}

// Client calls /api/v1/cli/v1/* endpoints using rotating CLI OAuth credentials.
type Client struct {
	Auth          *auth.Authenticator
	Profile       string
	HTTPClient    *http.Client
	ClientVersion string
	NoticeOut     io.Writer
	OnHints       func(ServerHints)
	noticePrinted bool
}

// New creates a CLI API client for the given profile.
func New(authenticator *auth.Authenticator, profile string) *Client {
	return &Client{
		Auth:    authenticator,
		Profile: profile,
		HTTPClient: &http.Client{
			Timeout: 150 * time.Second,
			// Never auto-follow redirects with our Bearer header attached.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Timeout: 150 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// RequestOptions configures an authenticated CLI API call.
type RequestOptions struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte
	// BodyFactory takes precedence over Body. Each authenticated attempt
	// receives a fresh stream, including the single retry after a 401.
	BodyFactory    func() (io.ReadCloser, error)
	ContentLength  int64
	ContentType    string
	IdempotencyKey string
}

// DoJSON sends an authenticated JSON request to /api/v1/cli/v1<path> and returns
// the raw response JSON (unwrapping `{"code":0,"data":...}` when present).
func (c *Client) DoJSON(ctx context.Context, opts RequestOptions) (json.RawMessage, http.Header, error) {
	resp, body, err := c.doAuthenticated(ctx, opts)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.Header, parseAPIError(resp.StatusCode, resp.Header, body)
	}
	return unwrapEnvelope(body), resp.Header, nil
}

// DoRaw sends an authenticated request and returns raw response bytes + headers
// (for binary endpoints). Rejects 206 Partial Content.
func (c *Client) DoRaw(ctx context.Context, opts RequestOptions) ([]byte, http.Header, error) {
	body, _, header, err := c.DoRawStrict(ctx, opts)
	return body, header, err
}

// DoRawStrict sends an authenticated request for paid binary endpoints (such as TTS).
// It rejects 206 Partial Content, validates Content-Length truncation, and preserves the
// received HTTP status code and response headers even if reading the response body fails.
func (c *Client) DoRawStrict(ctx context.Context, opts RequestOptions) ([]byte, int, http.Header, error) {
	resp, body, err := c.doAuthenticated(ctx, opts)
	if err != nil {
		if resp != nil {
			return nil, resp.StatusCode, resp.Header, err
		}
		return nil, 0, nil, err
	}
	if resp.StatusCode == http.StatusPartialContent {
		return nil, resp.StatusCode, resp.Header, &APIError{
			StatusCode: resp.StatusCode,
			Code:       "UNEXPECTED_PARTIAL_CONTENT",
			Message:    "received unexpected 206 Partial Content response",
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, resp.Header, parseAPIError(resp.StatusCode, resp.Header, body)
	}
	return body, resp.StatusCode, resp.Header, nil
}

// DownloadResult describes a completed streaming download and its verified digest.
type DownloadResult struct {
	Bytes         int64
	ContentType   string
	ContentSHA256 string
	ExpectedSHA   string
	Verified      bool
}

// DownloadAuthenticated downloads a binary artifact from an authenticated CLI API path
// into outPath using streaming I/O and atomic verified commit.
func (c *Client) DownloadAuthenticated(ctx context.Context, path string, query url.Values, outPath string) (int64, string, error) {
	res, err := c.DownloadAuthenticatedVerified(ctx, path, query, outPath)
	if err != nil {
		return 0, "", err
	}
	return res.Bytes, res.ContentType, nil
}

// DownloadAuthenticatedVerified downloads a binary artifact into outPath, preserving any
// server-declared X-TTAPI-Content-Sha256 from the initial authenticated hop across 302/303/307
// signed external redirects (without forwarding credentials or internal headers) and verifying
// byte length and SHA-256 BEFORE renaming over outPath.
func (c *Client) DownloadAuthenticatedVerified(ctx context.Context, path string, query url.Values, outPath string) (DownloadResult, error) {
	resp, err := c.doAuthenticatedStream(ctx, RequestOptions{
		Method: http.MethodGet,
		Path:   path,
		Query:  query,
	})
	if err != nil {
		return DownloadResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusSeeOther {
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		rawExpectedSHA := strings.TrimSpace(resp.Header.Get("X-TTAPI-Content-Sha256"))
		expectedSHA := normalizeSHA256Hex(rawExpectedSHA)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if rawExpectedSHA != "" && expectedSHA == "" {
			return DownloadResult{}, &APIError{
				StatusCode:  http.StatusBadGateway,
				Code:        "MALFORMED_CONTENT_HASH",
				Message:     "server returned malformed X-TTAPI-Content-Sha256 header on download redirect",
				RetryPolicy: "retry_download",
			}
		}
		if loc == "" {
			return DownloadResult{}, errors.New("redirect response missing Location header")
		}
		return c.DownloadExternalSignedURLVerified(ctx, loc, outPath, expectedSHA)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// Never read or echo bodies of unsupported 3xx redirects (e.g. 301/308),
		// because proxy/gateway HTML redirect pages often embed signed URLs.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return DownloadResult{}, &APIError{
			StatusCode:  resp.StatusCode,
			Code:        "UNSUPPORTED_DOWNLOAD_REDIRECT",
			Message:     fmt.Sprintf("download received unsupported HTTP %d redirect", resp.StatusCode),
			RetryPolicy: "do_not_retry",
		}
	}
	if resp.StatusCode == http.StatusPartialContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return DownloadResult{}, &APIError{
			StatusCode:  resp.StatusCode,
			Code:        "UNEXPECTED_PARTIAL_CONTENT",
			Message:     "full download received unexpected 206 Partial Content response",
			RetryPolicy: "retry_download",
		}
	}
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return DownloadResult{}, parseAPIError(resp.StatusCode, resp.Header, errBody)
	}
	rawExpectedSHA := strings.TrimSpace(resp.Header.Get("X-TTAPI-Content-Sha256"))
	expectedSHA := normalizeSHA256Hex(rawExpectedSHA)
	if rawExpectedSHA != "" && expectedSHA == "" {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return DownloadResult{}, &APIError{
			StatusCode:  http.StatusBadGateway,
			Code:        "MALFORMED_CONTENT_HASH",
			Message:     "server returned malformed X-TTAPI-Content-Sha256 header",
			RetryPolicy: "retry_download",
		}
	}
	n, actualSHA, err := writeFileAtomicVerified(outPath, resp.Body, resp.ContentLength, expectedSHA)
	if err != nil {
		return DownloadResult{}, err
	}
	return DownloadResult{
		Bytes:         n,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentSHA256: actualSHA,
		ExpectedSHA:   expectedSHA,
		Verified:      expectedSHA != "" && actualSHA == expectedSHA,
	}, nil
}

// DownloadExternalSignedURL downloads a signed object URL (such as private COS)
// without sending any TTAPI Authorization header and rejecting HTTP redirects.
func (c *Client) DownloadExternalSignedURL(ctx context.Context, targetURL string, outPath string) (int64, string, error) {
	res, err := c.DownloadExternalSignedURLVerified(ctx, targetURL, outPath, "")
	if err != nil {
		return 0, "", err
	}
	return res.Bytes, res.ContentType, nil
}

var errExternalRedirectForbidden = errors.New("redirects are forbidden for signed external downloads")

// DownloadExternalSignedURLVerified downloads a signed external object URL without forwarding
// any TTAPI credentials or internal headers, verifies expectedSHA (if non-empty) and Content-Length
// before committing outPath, rejects 206 Partial Content, and uses strictly sanitized error messages
// without echoing external response bodies or signed query strings.
func (c *Client) DownloadExternalSignedURLVerified(ctx context.Context, targetURL string, outPath string, expectedSHA string) (DownloadResult, error) {
	parsed, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return DownloadResult{}, errors.New("invalid signed download URL")
	}
	expectedSHA = normalizeSHA256Hex(expectedSHA)
	extClient := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errExternalRedirectForbidden
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("prepare external download (%s): invalid request", redactExternalURL(parsed))
	}
	resp, err := extClient.Do(req)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("download external object (%s): %s", redactExternalURL(parsed), classifyExternalTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusPartialContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return DownloadResult{}, &APIError{
			StatusCode:  resp.StatusCode,
			Code:        "UNEXPECTED_PARTIAL_CONTENT",
			Message:     "signed external download received unexpected 206 Partial Content response",
			RetryPolicy: "retry_download",
		}
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return DownloadResult{}, &APIError{
			StatusCode:  resp.StatusCode,
			Code:        "EXTERNAL_DOWNLOAD_FAILED",
			Message:     fmt.Sprintf("signed external download failed with HTTP %d (%s)", resp.StatusCode, redactExternalURL(parsed)),
			RetryPolicy: "retry_download",
		}
	}
	n, actualSHA, err := writeFileAtomicVerified(outPath, resp.Body, resp.ContentLength, expectedSHA)
	if err != nil {
		return DownloadResult{}, err
	}
	return DownloadResult{
		Bytes:         n,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentSHA256: actualSHA,
		ExpectedSHA:   expectedSHA,
		Verified:      expectedSHA != "" && actualSHA == expectedSHA,
	}, nil
}

func (c *Client) doAuthenticated(ctx context.Context, opts RequestOptions) (*http.Response, []byte, error) {
	resp, err := c.doAuthenticatedStream(ctx, opts)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	const maxBufferedBytes = 256 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBufferedBytes+1))
	if err != nil {
		return resp, nil, err
	}
	if len(raw) > maxBufferedBytes {
		return resp, nil, fmt.Errorf("response body exceeds %d MiB buffered limit", maxBufferedBytes>>20)
	}
	if resp.ContentLength >= 0 && int64(len(raw)) != resp.ContentLength {
		return resp, nil, fmt.Errorf("response body truncated: expected %d bytes, got %d", resp.ContentLength, len(raw))
	}
	return resp, raw, nil
}

func (c *Client) doAuthenticatedStream(ctx context.Context, opts RequestOptions) (*http.Response, error) {
	creds, err := c.Auth.EnsureAccessToken(ctx, c.Profile, false)
	if err != nil {
		return nil, err
	}
	resp, err := c.execStreamOnce(ctx, creds, opts)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		// One serialized force-refresh attempt if the access token expired mid-flight,
		// strictly verifying server & login session continuity to avoid cross-account retries.
		refreshed, refreshErr := c.Auth.EnsureAccessTokenForFailed(ctx, c.Profile, creds.BaseURL, creds.SessionID, creds.AccessToken)
		if refreshErr != nil {
			return resp, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return c.execStreamOnce(ctx, refreshed, opts)
	}
	return resp, nil
}

type requestStream struct {
	io.Reader
	close func() error
}

func (s requestStream) Close() error { return s.close() }

func (c *Client) execStreamOnce(ctx context.Context, creds auth.ProfileCredentials, opts RequestOptions) (*http.Response, error) {
	method := opts.Method
	if method == "" {
		method = http.MethodGet
	}
	fullURL := auth.NormalizeBaseURL(creds.BaseURL) + "/api/v1/cli/v1" + opts.Path
	if len(opts.Query) > 0 {
		fullURL += "?" + opts.Query.Encode()
	}
	var bodyReader io.Reader
	if opts.BodyFactory != nil {
		body, err := opts.BodyFactory()
		if err != nil {
			return nil, err
		}
		if body == nil {
			return nil, errors.New("request body factory returned a nil stream")
		}
		// net/http may close asynchronously. Also close on malformed requests
		// or early responses before opening another stream for an auth retry.
		stream := requestStream{Reader: body, close: sync.OnceValue(body.Close)}
		defer func() { _ = stream.Close() }()
		bodyReader = stream
	} else if len(opts.Body) > 0 {
		bodyReader = bytes.NewReader(opts.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if opts.BodyFactory != nil && opts.ContentLength > 0 {
		req.ContentLength = opts.ContentLength
	}
	req.Header.Set("Authorization", "Bearer "+creds.AccessToken)
	req.Header.Set("Accept", "application/json")
	if v := strings.TrimSpace(c.ClientVersion); v != "" {
		req.Header.Set("X-TTAPI-CLI-Version", v)
		req.Header.Set("User-Agent", "ttapi-cli/"+v)
	}
	if opts.ContentType != "" {
		req.Header.Set("Content-Type", opts.ContentType)
	} else if len(opts.Body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(opts.IdempotencyKey) != "" {
		req.Header.Set("Idempotency-Key", strings.TrimSpace(opts.IdempotencyKey))
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		// Go's net/http parses Location headers before invoking CheckRedirect and embeds
		// the raw Location string (which may carry signed query parameters) into the error.
		if strings.Contains(err.Error(), "Location header") {
			return nil, errors.New("invalid signed download URL")
		}
		return nil, err
	}
	if c.OnHints != nil {
		c.OnHints(ParseHints(req.URL.Scheme+"://"+req.URL.Host, resp.Header))
	}
	c.maybePrintVersionNotice(resp.Header)
	return resp, nil
}

func firstHeaderValue(header http.Header, names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(header.Get(name)); v != "" {
			return v
		}
	}
	return ""
}

func (c *Client) maybePrintVersionNotice(header http.Header) {
	if c.noticePrinted || c.NoticeOut == nil || strings.TrimSpace(c.ClientVersion) == "" {
		return
	}
	if minVer := firstHeaderValue(header, "X-TTAPI-CLI-Min-Version", "X-TTAI-CLI-Min-Version", "X-Sub2-CLI-Min-Version"); minVer != "" {
		if cmp, ok := CompareSemver(c.ClientVersion, minVer); ok && cmp < 0 {
			c.noticePrinted = true
			_, _ = fmt.Fprintf(c.NoticeOut, "Warning: ttapi CLI %s is below server minimum %s. Run 'ttapi update' to upgrade.\n", c.ClientVersion, minVer)
			return
		}
	}
	if latest := firstHeaderValue(header, "X-TTAPI-CLI-Latest", "X-TTAI-CLI-Latest", "X-Sub2-CLI-Latest"); latest != "" {
		if cmp, ok := CompareSemver(c.ClientVersion, latest); ok && cmp < 0 {
			c.noticePrinted = true
			_, _ = fmt.Fprintf(c.NoticeOut, "Notice: a newer ttapi CLI (%s) is available (current: %s). Run 'ttapi update' to upgrade.\n", latest, c.ClientVersion)
		}
	}
}

// CompareSemver compares two semantic versions (e.g. "1.0.0", "v1.1.0", "1.1.0-rc1").
func CompareSemver(a, b string) (int, bool) {
	pa, oka := parseSemver(a)
	pb, okb := parseSemver(b)
	if !oka || !okb {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1, true
		}
		if pa[i] > pb[i] {
			return 1, true
		}
	}
	return 0, true
}

func parseSemver(raw string) ([3]int, bool) {
	var out [3]int
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "v"))
	if s == "" {
		return out, false
	}
	if idx := strings.IndexAny(s, "+-"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func unwrapEnvelope(raw []byte) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`)
	}
	var env struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &env); err == nil && env.Code != nil && *env.Code == 0 && len(env.Data) > 0 {
		return env.Data
	}
	return json.RawMessage(trimmed)
}

func parseAPIError(status int, header http.Header, body []byte) *APIError {
	// Never parse or echo any JSON/HTML body on 3xx redirects (e.g. 301/308),
	// because gateways or proxies may embed signed URLs inside redirect payloads.
	if status >= 300 && status < 400 {
		return &APIError{
			StatusCode:  status,
			Code:        "UNSUPPORTED_REDIRECT",
			Message:     fmt.Sprintf("HTTP %d redirect", status),
			RetryPolicy: "do_not_retry",
		}
	}
	apiErr := &APIError{
		StatusCode: status,
		Message:    http.StatusText(status),
	}
	if ra := strings.TrimSpace(header.Get("Retry-After")); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
			apiErr.RetryAfter = secs
		} else if until, err := http.ParseTime(ra); err == nil && until.After(time.Now()) {
			apiErr.RetryAfter = int(time.Until(until)/time.Second) + 1
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err == nil {
		for key, dst := range map[string]*[]string{"alternatives": &apiErr.Alternatives, "available_sizes": &apiErr.AvailableSizes} {
			items, _ := parsed[key].([]any)
			for _, item := range items {
				if value, ok := item.(string); ok {
					*dst = append(*dst, value)
				}
			}
		}
		if seconds, ok := parsed["retry_after"].(float64); ok && apiErr.RetryAfter == 0 && seconds > 0 {
			apiErr.RetryAfter = int(seconds)
		}
		if errObj, ok := parsed["error"].(map[string]any); ok {
			if t, ok := errObj["type"].(string); ok && t != "" {
				apiErr.Code = t
			}
			if c, ok := errObj["code"].(string); ok && c != "" {
				apiErr.Code = c
			}
			if m, ok := errObj["message"].(string); ok && m != "" {
				apiErr.Message = m
			}
		} else if errStr, ok := parsed["error"].(string); ok && errStr != "" {
			apiErr.Code = errStr
		}
		if code, ok := parsed["reason"].(string); ok && code != "" {
			apiErr.Code = code
		} else if code, ok := parsed["code"].(string); ok && code != "" {
			apiErr.Code = code
		}
		if msg, ok := parsed["message"].(string); ok && msg != "" {
			apiErr.Message = msg
		}
		if desc, ok := parsed["error_description"].(string); ok && desc != "" {
			apiErr.Message = desc
		}
		if rp, ok := parsed["retry_policy"].(string); ok && rp != "" {
			apiErr.RetryPolicy = rp
		}
		if opID, ok := parsed["operation_id"].(string); ok && opID != "" {
			apiErr.OperationID = opID
		}
		if resID, ok := parsed["resource_id"].(string); ok && resID != "" {
			apiErr.ResourceID = resID
		}
		if meta, ok := parsed["metadata"].(map[string]any); ok {
			if apiErr.RetryPolicy == "" {
				if rp, ok := meta["retry_policy"].(string); ok && rp != "" {
					apiErr.RetryPolicy = rp
				}
			}
			if apiErr.OperationID == "" {
				if opID, ok := meta["operation_id"].(string); ok && opID != "" {
					apiErr.OperationID = opID
				}
			}
			if apiErr.ResourceID == "" {
				if resID, ok := meta["resource_id"].(string); ok && resID != "" {
					apiErr.ResourceID = resID
				}
			}
		}
	} else if s := strings.TrimSpace(string(body)); s != "" {
		apiErr.Message = s
	}
	if apiErr.RetryPolicy == "" {
		switch {
		case (status == http.StatusConflict || status == http.StatusServiceUnavailable) && strings.TrimSpace(apiErr.ResourceID) != "":
			apiErr.RetryPolicy = "poll_only"
		case status == http.StatusTooManyRequests:
			apiErr.RetryPolicy = "retry_after_delay"
		case status == http.StatusConflict:
			apiErr.RetryPolicy = "do_not_retry"
		case status >= 500:
			apiErr.RetryPolicy = "poll_only"
		default:
			apiErr.RetryPolicy = "do_not_retry"
		}
	}
	return apiErr
}

func normalizeSHA256Hex(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) != 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return s
}

func redactExternalURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	cp := *u
	cp.RawQuery = ""
	cp.Fragment = ""
	cp.User = nil
	return cp.String()
}

func classifyExternalTransportError(err error) string {
	switch {
	case err == nil:
		return "unknown transport error"
	case errors.Is(err, errExternalRedirectForbidden):
		return errExternalRedirectForbidden.Error()
	case errors.Is(err, context.Canceled):
		return "request canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	default:
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return "request timed out"
		}
		return "network transport error"
	}
}

func writeFileAtomicVerified(outPath string, r io.Reader, expectedBytes int64, expectedSHA string) (int64, string, error) {
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, "", fmt.Errorf("create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".ttapi-dl-*.tmp")
	if err != nil {
		return 0, "", fmt.Errorf("create temp download file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	hasher := sha256.New()
	n, err := io.Copy(tmp, io.TeeReader(r, hasher))
	if err != nil {
		_ = tmp.Close()
		return 0, "", fmt.Errorf("write download file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return 0, "", err
	}
	if expectedBytes >= 0 && n != expectedBytes {
		return 0, "", &APIError{
			Code:        "DOWNLOAD_TRUNCATED",
			Message:     fmt.Sprintf("downloaded file size mismatch: expected %d bytes, got %d", expectedBytes, n),
			RetryPolicy: "retry_download",
		}
	}
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && actualSHA != expectedSHA {
		return 0, "", &APIError{
			Code:        "CONTENT_HASH_MISMATCH",
			Message:     fmt.Sprintf("downloaded file SHA-256 mismatch: expected %s, got %s", expectedSHA, actualSHA),
			RetryPolicy: "retry_download",
		}
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return 0, "", err
	}
	cleanup = false
	return n, actualSHA, nil
}
