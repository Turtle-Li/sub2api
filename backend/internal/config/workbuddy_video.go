package config

import (
	"net/url"
	"strings"
)

// WorkBuddyVideoOrigin is the exact operator-approved relay, not a request URL.
func WorkBuddyVideoOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return ""
	}
	switch strings.TrimSuffix(u.Path, "/") {
	case "", "/v1":
		return u.Scheme + "://" + u.Host
	default:
		return ""
	}
}
