package coreclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
)

const (
	IntrospectTimeout = 3 * time.Second
	GrantTimeout      = 8 * time.Second
	SyncTimeout       = 10 * time.Second
)

type Client struct {
	origin *url.URL
	http   *http.Client
	keys   func() (config.Keys, error)
}

func New(cfg config.Config) (*Client, error) {
	origin, err := config.Origin(cfg.CoreBaseURL)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{origin: origin, keys: cfg.ReadOutbound, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type Introspection struct {
	Active               bool    `json:"active"`
	UserID               int64   `json:"user_id"`
	Role                 string  `json:"role"`
	MembershipLevel      int     `json:"membership_level"`
	TokenVersion         int64   `json:"token_version"`
	SessionID            string  `json:"session_id"`
	Concurrency          int     `json:"concurrency"`
	RestrictPublicGroups bool    `json:"restrict_public_groups"`
	AllowedGroups        []int64 `json:"allowed_groups"`
}

type HTTPError struct {
	Message string
	Status  int
	Code    string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("Core request returned HTTP %d", e.Status) }

func (c *Client) Introspect(ctx context.Context, token, clientIP, ua string) (Introspection, error) {
	var out Introspection
	if strings.TrimSpace(token) == "" {
		return out, errors.New("token required")
	}
	body, err := json.Marshal(struct {
		Token    string `json:"token"`
		ClientIP string `json:"client_ip"`
		UA       string `json:"user_agent"`
	}{token, clientIP, ua})
	if err != nil {
		return out, err
	}
	status, data, err := c.post(ctx, "/internal/v1/auth/introspect", "", body, IntrospectTimeout)
	if err != nil {
		return out, err
	}
	if status != http.StatusOK {
		var envelope struct {
			Code  string `json:"code"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &envelope)
		if envelope.Code == "" {
			envelope.Code = envelope.Error.Code
		}
		return out, &HTTPError{Status: status, Code: envelope.Code}
	}
	if err = json.Unmarshal(data, &out); err != nil || !out.Active || out.UserID <= 0 || (out.Role != "user" && out.Role != "admin") {
		return Introspection{}, errors.New("invalid Core introspection response")
	}
	return out, nil
}

// Grant and Sync expose independently bounded POST transports.
func (c *Client) Grant(ctx context.Context, path, idempotencyKey string, body []byte) (int, []byte, error) {
	if idempotencyKey == "" {
		return 0, nil, errors.New("grant requires idempotency key")
	}
	return c.post(ctx, path, idempotencyKey, body, GrantTimeout)
}
func (c *Client) Sync(ctx context.Context, path string, body []byte) (int, []byte, error) {
	return c.post(ctx, path, "", body, SyncTimeout)
}

func (c *Client) post(ctx context.Context, path, idempotencyKey string, body []byte, timeout time.Duration) (int, []byte, error) {
	return c.request(ctx, http.MethodPost, path, idempotencyKey, body, timeout)
}

func (c *Client) request(ctx context.Context, method, path, idempotencyKey string, body []byte, timeout time.Duration) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u, err := url.ParseRequestURI(path)
	if err != nil || u.IsAbs() || !strings.HasPrefix(u.Path, "/internal/v1/") || u.RequestURI() != path || u.RawPath != "" || strings.Contains(u.Path, "..") || strings.Contains(u.Path, "//") || strings.Contains(u.Path, `\`) {
		return 0, nil, errors.New("invalid Core route")
	}
	u.Scheme, u.Host = c.origin.Scheme, c.origin.Host
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	keys, err := c.keys()
	if err != nil {
		return 0, nil, err
	}
	if err = hmacauth.Sign(req, body, config.OutboundService, "", "", keys.Secret, time.Now()); err != nil {
		return 0, nil, err
	}
	req.GetBody = nil
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxRequestBody+1))
	if err != nil {
		return 0, nil, err
	}
	if len(raw) > config.MaxRequestBody {
		return 0, nil, errors.New("Core response exceeds size limit")
	}
	return resp.StatusCode, raw, nil
}
