package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	Method         string
	Path           string
	Query          url.Values
	Body           []byte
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
// (for binary endpoints such as TTS synthesis).
func (c *Client) DoRaw(ctx context.Context, opts RequestOptions) ([]byte, http.Header, error) {
	resp, body, err := c.doAuthenticated(ctx, opts)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.Header, parseAPIError(resp.StatusCode, resp.Header, body)
	}
	return body, resp.Header, nil
}

// DownloadAuthenticated downloads a binary artifact from an authenticated CLI API path
// into outPath using streaming I/O (never buffering large binaries in memory or silently
// truncating). If the server responds with a 302/307 redirect (e.g., short-lived signed
// COS URL), it fetches the redirect target WITHOUT forwarding any Authorization header
// and refuses further redirects.
func (c *Client) DownloadAuthenticated(ctx context.Context, path string, query url.Values, outPath string) (int64, string, error) {
	resp, err := c.doAuthenticatedStream(ctx, RequestOptions{
		Method: http.MethodGet,
		Path:   path,
		Query:  query,
	})
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusSeeOther {
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if loc == "" {
			return 0, "", errors.New("redirect response missing Location header")
		}
		return c.DownloadExternalSignedURL(ctx, loc, outPath)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return 0, "", parseAPIError(resp.StatusCode, resp.Header, errBody)
	}
	n, err := writeFileAtomic(outPath, resp.Body)
	if err != nil {
		return 0, "", err
	}
	if resp.ContentLength > 0 && n != resp.ContentLength {
		_ = os.Remove(outPath)
		return 0, "", fmt.Errorf("downloaded file truncated: expected %d bytes, got %d", resp.ContentLength, n)
	}
	return n, resp.Header.Get("Content-Type"), nil
}

// DownloadExternalSignedURL downloads a signed object URL (such as private COS)
// without sending any TTAPI Authorization header and rejecting HTTP redirects.
func (c *Client) DownloadExternalSignedURL(ctx context.Context, targetURL string, outPath string) (int64, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return 0, "", errors.New("invalid signed download URL")
	}
	extClient := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are forbidden for signed external downloads")
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := extClient.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("download external object: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return 0, "", &APIError{
			StatusCode: resp.StatusCode,
			Code:       "EXTERNAL_DOWNLOAD_FAILED",
			Message:    strings.TrimSpace(string(snippet)),
		}
	}
	n, err := writeFileAtomic(outPath, resp.Body)
	if err != nil {
		return 0, "", err
	}
	return n, resp.Header.Get("Content-Type"), nil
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
		return nil, nil, err
	}
	if len(raw) > maxBufferedBytes {
		return nil, nil, fmt.Errorf("response body exceeds %d MiB buffered limit", maxBufferedBytes>>20)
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
	if len(opts.Body) > 0 {
		bodyReader = bytes.NewReader(opts.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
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
		if code, ok := parsed["reason"].(string); ok && code != "" {
			apiErr.Code = code
		} else if code, ok := parsed["code"].(string); ok && code != "" {
			apiErr.Code = code
		} else if errObj, ok := parsed["error"].(map[string]any); ok {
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

func writeFileAtomic(outPath string, r io.Reader) (int64, error) {
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, fmt.Errorf("create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".ttapi-dl-*.tmp")
	if err != nil {
		return 0, fmt.Errorf("create temp download file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	n, err := io.Copy(tmp, r)
	if err != nil {
		_ = tmp.Close()
		return 0, fmt.Errorf("write download file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return 0, err
	}
	cleanup = false
	return n, nil
}
