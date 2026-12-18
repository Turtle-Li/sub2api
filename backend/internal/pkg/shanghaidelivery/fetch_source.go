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

func publicFetchIPs(ips []netip.Addr) bool {
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || IsTailnetIP(ip) || ip.Zone() != "" || (ip.Is4() && ip.As4()[0] == 0) || (ip.Is6() && ip.As16()[0]&0xe0 != 0x20) {
			return false
		}
	}
	return len(ips) > 0
}

func dialVideo(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "443" || !ValidFetchHost(strings.ToLower(host)) {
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
