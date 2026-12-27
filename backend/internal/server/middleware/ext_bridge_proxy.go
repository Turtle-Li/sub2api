package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const extBridgeBodyLimit = 1 << 20

type ExtBridgeUserReader interface {
	GetByID(context.Context, int64) (*service.User, error)
}
type ExtBridgeRatesReader interface {
	GetByUserID(context.Context, int64) (map[int64]float64, error)
}

type ExtBridgeMembershipReader interface {
	Get(context.Context, int64) (*service.Membership, error)
}

type ExtBridgeSnapshot struct {
	RequestsTotal     map[int]uint64 `json:"requests_total"`
	CircuitState      string         `json:"circuit_state"`
	HMACRejectedTotal uint64         `json:"hmac_rejected_total"`
	LatencySeconds    float64        `json:"latency_seconds"`
}

type extBridgeCircuit struct {
	mu         sync.Mutex
	requests   map[int]uint64
	rejected   uint64
	latency    time.Duration
	failures   int
	openUntil  time.Time
	probe      bool
	generation uint64
}

func (s *extBridgeCircuit) begin(now time.Time) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.openUntil.IsZero() {
		if now.Before(s.openUntil) || s.probe {
			return 0, false
		}
		s.probe = true
	}
	return s.generation, true
}

func (s *extBridgeCircuit) record(status int, duration time.Duration, rejected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests[status]++
	s.latency += duration
	if rejected {
		s.rejected++
	}
}

func (s *extBridgeCircuit) finish(generation uint64, outcome int, now time.Time, cfg config.ExtBridgeConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return
	}
	probe := s.probe
	s.probe = false
	if outcome < 0 {
		return
	} // local errors did not test the remote service
	if outcome == 0 {
		s.failures = 0
		if probe {
			s.openUntil = time.Time{}
			s.generation++
		}
		return
	}
	s.failures++
	if probe || s.failures >= cfg.CircuitFailureThreshold {
		s.openUntil = now.Add(time.Duration(cfg.CircuitOpenSec) * time.Second)
		s.generation++
	}
}

type ExtBridgeProxy struct {
	cfg      config.ExtBridgeConfig
	origin   *url.URL
	client   *http.Client
	users    ExtBridgeUserReader
	members  ExtBridgeMembershipReader
	rates    ExtBridgeRatesReader
	circuits map[string]*extBridgeCircuit
	now      func() time.Time
}

func NewExtBridgeProxy(cfg config.ExtBridgeConfig, users ExtBridgeUserReader, members ExtBridgeMembershipReader, rates ExtBridgeRatesReader) *ExtBridgeProxy {
	origin, _ := cfg.TargetOrigin()
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.Proxy = nil
	transport.DisableCompression = true
	p := &ExtBridgeProxy{cfg: cfg, origin: origin, users: users, members: members, rates: rates, now: time.Now,
		client:   &http.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		circuits: make(map[string]*extBridgeCircuit, 3)}
	for _, name := range []string{"echo", "rewards", "channel_monitor_v3", "shop"} {
		p.circuits[name] = &extBridgeCircuit{requests: make(map[int]uint64)}
		p.circuits[name+":read"] = &extBridgeCircuit{requests: make(map[int]uint64)}
	}
	return p
}

func (p *ExtBridgeProxy) Snapshot(module string) ExtBridgeSnapshot {
	result := ExtBridgeSnapshot{CircuitState: "closed", RequestsTotal: make(map[int]uint64)}
	for _, key := range []string{module, module + ":read"} {
		s := p.circuits[key]
		if s == nil {
			continue
		}
		s.mu.Lock()
		for code, n := range s.requests {
			result.RequestsTotal[code] += n
		}
		result.HMACRejectedTotal += s.rejected
		result.LatencySeconds += s.latency.Seconds()
		if s.probe && result.CircuitState == "closed" {
			result.CircuitState = "half_open"
		} else if !s.probe && !s.openUntil.IsZero() {
			result.CircuitState = "open"
		}
		s.mu.Unlock()
	}
	return result
}

func (p *ExtBridgeProxy) ModuleState(module string) string { return p.cfg.ModuleState(module) }

func (p *ExtBridgeProxy) Middleware(module string, authenticated bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch p.cfg.ModuleState(module) {
		case "core":
			c.Next()
		case "frozen":
			switch c.Request.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				c.Next()
			default:
				AbortWithError(c, http.StatusServiceUnavailable, "MAINTENANCE_WINDOW", "Module is read-only during maintenance")
			}
		case "ext":
			key := module
			if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
				key += ":read"
			}
			p.forward(c, p.circuits[key], authenticated, module == service.ExtMonitorV3Module, module == "shop")
		default:
			extBridgeUnavailable(c)
		}
	}
}

func extBridgeUnavailable(c *gin.Context) {
	AbortWithError(c, http.StatusServiceUnavailable, "EXT_BRIDGE_UNAVAILABLE", "Extension service unavailable")
}

func stripExtBridgeHeaders(header http.Header, request bool) {
	for name, values := range header {
		if strings.EqualFold(name, "Connection") {
			for _, v := range values {
				for token := range strings.SplitSeq(v, ",") {
					header.Del(strings.TrimSpace(token))
				}
			}
		}
	}
	for name := range header {
		lower := strings.ToLower(name)
		remove := false
		switch lower {
		case "connection", "keep-alive", "proxy-connection", "proxy-authenticate", "proxy-authorization", "te", "trailer", "trailers", "transfer-encoding", "upgrade":
			remove = true
		}
		if request {
			remove = remove || strings.HasPrefix(lower, "x-sub2-") || strings.HasPrefix(lower, "x-forwarded-") || lower == "forwarded" || lower == "authorization" || lower == "cookie" || lower == "x-api-key" || lower == "host"
		} else {
			remove = remove || lower == "set-cookie" || strings.HasPrefix(lower, "x-sub2-")
		}
		if remove {
			delete(header, name)
		}
	}
}

func (p *ExtBridgeProxy) assertion(c *gin.Context, ctx context.Context, authenticated bool) (ExtAssertion, error) {
	a := ExtAssertion{V: 1, ClientIP: SecurityClientIP(c), TotalRecharged: "0.00"}
	digest := sha256.Sum256([]byte(c.Request.UserAgent()))
	a.UASHA256 = hex.EncodeToString(digest[:])
	if !authenticated {
		return a, nil
	}
	subject, ok := GetAuthSubjectFromContext(c)
	role, _ := GetUserRoleFromContext(c)
	if !ok || subject.UserID <= 0 || role == "" || p.users == nil || p.members == nil || p.rates == nil {
		return a, errors.New("missing identity dependencies")
	}
	u, err := p.users.GetByID(ctx, subject.UserID)
	if err != nil || u == nil || !u.IsActive() || u.Role != role {
		return a, errors.New("identity unavailable")
	}
	m, err := p.members.Get(ctx, subject.UserID)
	if err != nil || m == nil || m.TotalRecharged < 0 || math.IsNaN(m.TotalRecharged) || math.IsInf(m.TotalRecharged, 0) {
		return a, errors.New("membership unavailable")
	}
	a.Authed = true
	a.UserID = subject.UserID
	a.Role = role
	a.RestrictedAdmin = adminaccess.RestrictedFromContext(ctx) != nil
	a.AllowedGroupIDs = u.AllowedGroups
	a.GroupRates, err = p.rates.GetByUserID(ctx, subject.UserID)
	if err != nil {
		return a, errors.New("group rates unavailable")
	}
	a.MembershipLevel = m.Level
	a.TotalRecharged = formatExtRecharge(m.TotalRecharged)
	for _, tier := range m.Tiers {
		if tier.Level == m.Level {
			a.MembershipTierName = tier.DisplayName
			break
		}
	}
	return a, nil
}

// Keep the existing membership snapshot precision; pad whole or single-decimal
// values to cents without rounding figures that have additional decimal places.
func formatExtRecharge(value float64) string {
	text := strconv.FormatFloat(value, 'f', -1, 64)
	_, fraction, ok := strings.Cut(text, ".")
	if !ok {
		return text + ".00"
	}
	if len(fraction) == 1 {
		return text + "0"
	}
	return text
}

func signExtBridgeRequest(method, uri string, headers internalAuthHeaders, body []byte, secret string) string {
	return internalrequest.Signature(canonicalInternalRequest(method, uri, headers, body), secret)
}

func (p *ExtBridgeProxy) signedBridgeRequest(c *gin.Context, ctx context.Context, method string, parsed *url.URL, body []byte, authenticated, copyHeaders bool) (*http.Request, error) {
	if p.origin == nil {
		return nil, errors.New("extension origin unavailable")
	}
	keys, err := p.cfg.ReadBridgeKeys()
	if err != nil {
		return nil, err
	}
	identity, err := p.assertion(c, ctx, authenticated)
	if err != nil {
		return nil, err
	}
	assertion, actor, err := EncodeExtAssertion(identity)
	if err != nil || len(assertion) > 32<<10 {
		return nil, errors.New("extension identity assertion unavailable")
	}
	target := *parsed
	target.Scheme = p.origin.Scheme
	target.Host = p.origin.Host
	outgoing, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if copyHeaders {
		outgoing.Header = c.Request.Header.Clone()
		stripExtBridgeHeaders(outgoing.Header, true)
		outgoing.Header.Del("Content-Length")
	}
	outgoing.Header.Set(ExtAssertionHeader, assertion)
	if err := internalrequest.Sign(outgoing, body, p.cfg.BridgeServiceName, keys.Secret, actor, p.now()); err != nil {
		return nil, err
	}
	return outgoing, nil
}

func (p *ExtBridgeProxy) forward(c *gin.Context, s *extBridgeCircuit, authenticated, noStore, shopHeaders bool) {
	if noStore {
		c.Header("Cache-Control", "no-store")
	}
	if s == nil || p.origin == nil {
		extBridgeUnavailable(c)
		return
	}
	started := p.now()
	rejected := false
	defer func() { s.record(c.Writer.Status(), p.now().Sub(started), rejected) }()
	gen, ok := s.begin(started)
	if !ok {
		extBridgeUnavailable(c)
		return
	}
	outcome := -1
	defer func() { s.finish(gen, outcome, p.now(), p.cfg) }()
	original := c.Request
	var body []byte
	if original.Body != nil {
		limited := http.MaxBytesReader(c.Writer, original.Body, extBridgeBodyLimit-1)
		defer func() { _ = limited.Close() }()
		var err error
		body, err = io.ReadAll(limited)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				AbortWithError(c, 413, "PAYLOAD_TOO_LARGE", "Extension request body is too large")
			} else {
				AbortWithError(c, 400, "INVALID_REQUEST", "Cannot read request body")
			}
			return
		}
	}
	uri := original.RequestURI
	parsed, err := url.ParseRequestURI(uri)
	if err != nil || !strings.HasPrefix(uri, "/") || parsed.IsAbs() || parsed.RequestURI() != uri || invalidInternalPath(parsed.EscapedPath()) {
		AbortWithError(c, 400, "INVALID_REQUEST", "Invalid extension request URI")
		return
	}
	ctx, cancel := context.WithTimeout(original.Context(), time.Duration(p.cfg.TimeoutSec)*time.Second)
	defer cancel()
	outgoing, err := p.signedBridgeRequest(c, ctx, original.Method, parsed, body, authenticated, true)
	if err != nil {
		extBridgeUnavailable(c)
		return
	}
	resp, err := p.client.Do(outgoing)
	if err != nil {
		if original.Context().Err() == nil {
			outcome = 1
		}
		extBridgeUnavailable(c)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	rejected = (resp.StatusCode == 401 || resp.StatusCode == 403) && resp.Header.Get("X-Sub2-HMAC-Rejected") != ""
	businessPending := resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get("X-Sub2-Ext-NonInfra-503") == "1"
	stripExtBridgeHeaders(resp.Header, false)
	for name, values := range resp.Header {
		if shopHeaders {
			switch http.CanonicalHeaderKey(name) {
			case "Cache-Control", "Pragma", "X-Content-Type-Options":
				continue // The Core shop route's fixed security headers take precedence.
			}
		}
		c.Writer.Header()[name] = slices.Clone(values)
	}
	if noStore {
		c.Header("Cache-Control", "no-store")
	}
	c.Status(resp.StatusCode)
	c.Writer.WriteHeaderNow()
	outcome = 0
	if resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
		outcome = 1
	}
	bodyReader := &extResponseReader{Reader: resp.Body}
	_, copyErr := io.Copy(c.Writer, bodyReader)
	if businessPending && copyErr == nil {
		outcome = 0
	}
	if bodyReader.failed && original.Context().Err() == nil && resp.StatusCode/100 != 4 {
		outcome = 1
	}
	c.Abort()
}

// Distinguish a failed upstream read from a downstream client disconnect.
type extResponseReader struct {
	io.Reader
	failed bool
}

func (r *extResponseReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		r.failed = true
	}
	return n, err
}
