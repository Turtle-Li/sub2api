package hmacauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
)

const (
	ServiceHeader   = "X-Sub2-Service"
	TimestampHeader = "X-Sub2-Timestamp"
	NonceHeader     = "X-Sub2-Nonce"
	SignatureHeader = "X-Sub2-Signature"
	ActorHeader     = "X-Sub2-On-Behalf-Of"
	RejectedHeader  = "X-Sub2-HMAC-Rejected"
)

var (
	servicePattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,63}$`)
	timestampPattern       = regexp.MustCompile(`^[0-9]{10}$`)
	noncePattern           = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	signaturePattern       = regexp.MustCompile(`^v1=[0-9a-f]{64}$`)
	assertionHeaderPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

type fields struct {
	service, timestamp, nonce, actor, signature, assertion string
	hasAssertion                                           bool
}

func Canonical(method, uri, timestamp, nonce, service, actor string, body []byte) string {
	digest := sha256.Sum256(body)
	return strings.Join([]string{method, uri, timestamp, nonce, service, actor, hex.EncodeToString(digest[:])}, "\n")
}

func mac(canonical, secret string) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(m, canonical)
	return m.Sum(nil)
}

func Signature(canonical, secret string) string {
	return "v1=" + hex.EncodeToString(mac(canonical, secret))
}

func EncodeExtAssertion(a assertion.ExtAssertion) (string, string, error) {
	return assertion.EncodeExtAssertion(a)
}

func Sign(req *http.Request, body []byte, service, actor, rawAssertion, secret string, now time.Time) error {
	if !servicePattern.MatchString(service) || len(secret) < 32 || len(actor) > 64 || strings.ContainsAny(actor, "\r\n") || len(body) > config.MaxRequestBody {
		return errors.New("invalid HMAC signing parameters")
	}
	if rawAssertion != "" {
		if actor != assertion.Binding(rawAssertion) || len(rawAssertion) > assertion.MaxHeaderSize || !assertionHeaderPattern.MatchString(rawAssertion) {
			return errors.New("invalid assertion binding")
		}
	} else if strings.HasPrefix(actor, "a1:") {
		return errors.New("assertion required for a1 binding")
	}
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	nonce := base64.RawURLEncoding.EncodeToString(random[:])
	ts := strconv.FormatInt(now.Unix(), 10)
	if !timestampPattern.MatchString(ts) {
		return errors.New("invalid signing time")
	}
	req.Header.Set(ServiceHeader, service)
	req.Header.Set(TimestampHeader, ts)
	req.Header.Set(NonceHeader, nonce)
	req.Header.Set(ActorHeader, actor)
	req.Header.Del(assertion.Header)
	if rawAssertion != "" {
		req.Header.Set(assertion.Header, rawAssertion)
	}
	req.Header.Set(SignatureHeader, Signature(Canonical(req.Method, req.URL.RequestURI(), ts, nonce, service, actor, body), secret))
	return nil
}

func readFields(h http.Header) (fields, bool) {
	var f fields
	for _, field := range []struct {
		name string
		dest *string
	}{{ServiceHeader, &f.service}, {TimestampHeader, &f.timestamp}, {NonceHeader, &f.nonce}, {ActorHeader, &f.actor}, {SignatureHeader, &f.signature}, {assertion.Header, &f.assertion}} {
		v := h.Values(field.name)
		if len(v) > 1 {
			return f, false
		}
		if len(v) == 1 {
			*field.dest = v[0]
			if field.name == assertion.Header {
				f.hasAssertion = true
			}
		}
	}
	return f, servicePattern.MatchString(f.service) && timestampPattern.MatchString(f.timestamp) && noncePattern.MatchString(f.nonce) && signaturePattern.MatchString(f.signature) && len(f.actor) <= 64 && !strings.ContainsAny(f.actor, "\r\n") && (!f.hasAssertion || (len(f.assertion) <= assertion.MaxHeaderSize && assertionHeaderPattern.MatchString(f.assertion)))
}

func safeURI(req *http.Request) bool {
	p := strings.ToLower(req.URL.EscapedPath())
	return strings.HasPrefix(req.RequestURI, "/") && req.RequestURI == req.URL.RequestURI() && !strings.Contains(p, "..") && !strings.Contains(p, "//") && !strings.Contains(p, `\`) && !strings.Contains(p, "%2e") && !strings.Contains(p, "%2f") && !strings.Contains(p, "%5c")
}
