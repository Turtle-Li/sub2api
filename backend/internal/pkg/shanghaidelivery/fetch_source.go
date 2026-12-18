package shanghaidelivery

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var errBlockedIP = errors.New("non-public video destination")

func ValidFetchHost(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return strings.Trim(host, ".0123456789") != ""
}

func ParseFetchAllowedHosts(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	hosts := strings.Split(strings.ToLower(raw), ",")
	for i, h := range hosts {
		hosts[i] = strings.TrimSpace(h)
		if !ValidFetchHost(strings.TrimPrefix(hosts[i], ".")) {
			return nil, errors.New("invalid fetch host")
		}
	}
	return hosts, nil
}

func ParseFetchEnabled(raw string) (set bool, enabled bool, err error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "":
		return false, false, nil
	case "true", "1":
		return true, true, nil
	case "false", "0":
		return true, false, nil
	default:
		return false, false, errors.New("invalid fetch enabled flag")
	}
}

func (s *Server) fetchEnabled() bool {
	return s.FetchEnabled || len(s.FetchAllowedHosts) > 0
}

func blockedFetchHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || h == "localhost" || h == "metadata" {
		return true
	}
	for _, suffix := range []string{
		".localhost",
		".local",
		".localdomain",
		".internal",
		".arpa",
		".lan",
		".home",
		".ts.net",
		".corp",
		".intranet",
	} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

var blockedFetchPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:10::/28"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

func publicFetchIPs(ips []netip.Addr) bool {
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() ||
			ip.IsUnspecified() || IsTailnetIP(ip) || ip.Zone() != "" {
			return false
		}
		if ip.Is6() && ip.As16()[0]&0xe0 != 0x20 {
			return false
		}
		for _, prefix := range blockedFetchPrefixes {
			if prefix.Contains(ip) {
				return false
			}
		}
	}
	return len(ips) > 0
}

func dialVideo(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "443" || !ValidFetchHost(strings.ToLower(host)) || blockedFetchHost(host) {
		return nil, errBlockedIP
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if !publicFetchIPs(ips) {
		return nil, errBlockedIP
	}
	for _, ip := range ips {
		var conn net.Conn
		conn, err = (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func NewFetchHTTP() *http.Client {
	return &http.Client{CheckRedirect: noRedirect, Transport: &http.Transport{Proxy: nil, DialContext: dialVideo, DisableCompression: true, DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second, MaxResponseHeaderBytes: 64 << 10}}
}

type FetchError struct {
	Code string `json:"code"`
	Host string `json:"host,omitempty"`
}

func (e FetchError) Error() string { return e.Code }

func (s *Server) openVideo(ctx context.Context, raw string) (*http.Response, FetchError) {
	u, err := url.Parse(raw)
	if s.FetchHTTP == nil || s.FetchHTTP.Transport == nil {
		return nil, FetchError{Code: "upstream_temporary"}
	}
	for hop := 0; hop <= 3; hop++ {
		if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Host != u.Hostname() && u.Host != u.Hostname()+":443") || !ValidFetchHost(strings.ToLower(u.Hostname())) {
			return nil, FetchError{Code: "invalid_url"}
		}
		host := strings.ToLower(u.Hostname())
		if blockedFetchHost(host) {
			return nil, FetchError{Code: "ssrf_blocked"}
		}
		if len(s.FetchAllowedHosts) > 0 {
			allowed := false
			for _, h := range s.FetchAllowedHosts {
				if host == h || strings.HasPrefix(h, ".") && strings.HasSuffix(host, h) {
					allowed = true
					break
				}
			}
			if !allowed {
				return nil, FetchError{Code: "host_not_allowed", Host: host}
			}
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if e != nil {
			return nil, FetchError{Code: "invalid_url"}
		}
		// RoundTrip never parses or follows Location, nor does it apply a cookie jar.
		resp, e := s.FetchHTTP.Transport.RoundTrip(req)
		if errors.Is(e, errBlockedIP) {
			return nil, FetchError{Code: "ssrf_blocked"}
		}
		if e != nil {
			return nil, FetchError{Code: "upstream_temporary"}
		}
		if resp.StatusCode == http.StatusOK {
			return resp, FetchError{}
		}
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
			location := resp.Header.Get("Location")
			if location == "" {
				return nil, FetchError{Code: "invalid_url"}
			}
			u, err = u.Parse(location)
		default:
			if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 && resp.StatusCode != 429 {
				return nil, FetchError{Code: "upstream_http_4xx"}
			}
			return nil, FetchError{Code: "upstream_temporary"}
		}
	}
	return nil, FetchError{Code: "invalid_url"}
}
