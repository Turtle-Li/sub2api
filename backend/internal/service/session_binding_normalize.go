package service

import (
	"strings"
	"unicode/utf8"
)

// NormalizeSessionBinding preserves the IP byte for byte and normalizes the UA
// identically for session issuance and introspection.
func NormalizeSessionBinding(ip, userAgent string) *SessionBinding {
	return &SessionBinding{IP: ip, UserAgent: normalizePersistentText(userAgent, 512)}
}

// normalizePersistentText bounds attacker-controlled metadata before it reaches
// logs or database columns while preserving valid UTF-8 content.
func normalizePersistentText(value string, maxBytes int) string {
	value = strings.TrimSpace(strings.ToValidUTF8(value, ""))
	if maxBytes <= 0 || len(value) <= maxBytes {
		return value
	}
	value = value[:maxBytes]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
}
