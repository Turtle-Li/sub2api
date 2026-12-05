package repository

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	batchImageCDNAuthKeyMinLen = 6
	batchImageCDNAuthKeyMaxLen = 32
	batchImageCDNRandBytes     = 8
)

// batchImageCDNSigner generates Tencent Cloud CDN Type-A (SHA-256) timestamped
// authentication URLs for private COS delivery objects.
//
// Formula (Tencent Cloud CDN Authentication TypeA with AuthAlgorithm=sha256):
//
//	url  = https://<host><uri>?sign=<timestamp>-<rand>-0-<sha256_hex>
//	hash = sha256(<uri>-<timestamp>-<rand>-0-<secret_key>)
//
// Tencent CDN considers a signed URL expired when timestamp + ExpireTime < now.
// Setting ExpireTime=0 on CDN (expireOffset=0) makes timestamp the exact expiry
// unix timestamp; if CDN has a non-zero ExpireTime, expireOffset subtracts it
// so every signed URL still expires at the exact caller-bounded deadline.
type batchImageCDNSigner struct {
	baseURL        string
	authKey        string
	expireOffset   time.Duration
	requiredPrefix string
	now            func() time.Time
	randHex        func() (string, error)
}

func newBatchImageCDNSigner(baseURL, authKey string, expireOffsetSeconds int, cosPrefix string) (*batchImageCDNSigner, error) {
	trimmedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmedBase == "" {
		return nil, errors.New("CDN delivery base URL is empty")
	}
	parsed, err := url.Parse(trimmedBase)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("CDN delivery base URL must be a bare HTTPS origin")
	}
	if !validBatchImageCDNAuthKey(authKey) {
		return nil, errors.New("CDN delivery auth key is invalid")
	}
	if expireOffsetSeconds < 0 || expireOffsetSeconds > 3600 {
		return nil, errors.New("CDN delivery expire offset is out of range")
	}
	cleanPrefix := strings.Trim(strings.TrimSpace(cosPrefix), "/")
	if cleanPrefix == "" || strings.Contains(cleanPrefix, "..") || strings.ContainsAny(cleanPrefix, "\\\r\n\x00?#") {
		return nil, errors.New("CDN delivery COS prefix is invalid")
	}
	return &batchImageCDNSigner{
		baseURL:        parsed.Scheme + "://" + parsed.Host,
		authKey:        authKey,
		expireOffset:   time.Duration(expireOffsetSeconds) * time.Second,
		requiredPrefix: cleanPrefix + "/",
		now:            time.Now,
		randHex:        defaultBatchImageCDNRandHex,
	}, nil
}

func validBatchImageCDNAuthKey(value string) bool {
	if len(value) < batchImageCDNAuthKeyMinLen || len(value) > batchImageCDNAuthKeyMaxLen {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

func defaultBatchImageCDNRandHex() (string, error) {
	var buf [batchImageCDNRandBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", errors.New("generate CDN auth nonce failed")
	}
	return hex.EncodeToString(buf[:]), nil
}

func (s *batchImageCDNSigner) SignGet(key string, expires time.Duration) (string, error) {
	if s == nil {
		return "", errors.New("CDN delivery signer is not configured")
	}
	if expires < time.Second {
		return "", errors.New("CDN delivery expiry is too short")
	}
	uri, err := s.canonicalURI(key)
	if err != nil {
		return "", err
	}
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	randFn := s.randHex
	if randFn == nil {
		randFn = defaultBatchImageCDNRandHex
	}
	nonce, err := randFn()
	if err != nil || nonce == "" {
		return "", errors.New("generate CDN auth nonce failed")
	}
	expiresAt := nowFn().Add(expires)
	ts := expiresAt.Unix() - int64(s.expireOffset/time.Second)
	if ts <= 0 {
		return "", errors.New("CDN delivery timestamp is invalid")
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d-%s-0-%s", uri, ts, nonce, s.authKey)))
	sig := hex.EncodeToString(sum[:])
	return fmt.Sprintf("%s%s?sign=%d-%s-0-%s", s.baseURL, uri, ts, nonce, sig), nil
}

func (s *batchImageCDNSigner) canonicalURI(rawKey string) (string, error) {
	if rawKey == "" || strings.TrimSpace(rawKey) != rawKey || strings.ContainsAny(rawKey, "\\\r\n\x00?#") {
		return "", errors.New("invalid CDN object key")
	}
	trimmed := strings.TrimPrefix(rawKey, "/")
	if trimmed == "" || !strings.HasPrefix(trimmed, s.requiredPrefix) {
		return "", errors.New("CDN object key is outside allowed prefix")
	}
	segments := strings.Split(trimmed, "/")
	escaped := make([]string, len(segments))
	for i, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", errors.New("invalid CDN object key segment")
		}
		escaped[i] = url.PathEscape(seg)
	}
	return "/" + strings.Join(escaped, "/"), nil
}
