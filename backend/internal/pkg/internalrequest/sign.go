// Package internalrequest implements the shared, byte-exact service HMAC format.
package internalrequest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func Canonical(method, uri, timestamp, nonce, service, actor string, body []byte) string {
	digest := sha256.Sum256(body)
	return strings.Join([]string{method, uri, timestamp, nonce, service, actor, hex.EncodeToString(digest[:])}, "\n")
}

func Signature(canonical, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(mac, canonical)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

func Sign(req *http.Request, body []byte, service, secret, actor string, now time.Time) error {
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	nonce := base64.RawURLEncoding.EncodeToString(random[:])
	timestamp := strconv.FormatInt(now.Unix(), 10)
	req.Header.Set("X-Sub2-Service", service)
	req.Header.Set("X-Sub2-Timestamp", timestamp)
	req.Header.Set("X-Sub2-Nonce", nonce)
	if actor != "" {
		req.Header.Set("X-Sub2-On-Behalf-Of", actor)
	}
	req.Header.Set("X-Sub2-Signature", Signature(Canonical(req.Method, req.URL.RequestURI(), timestamp, nonce, service, actor, body), secret))
	req.GetBody = nil
	return nil
}
