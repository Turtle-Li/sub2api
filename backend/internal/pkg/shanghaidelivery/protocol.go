package shanghaidelivery

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mime"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	ControlPort      = "18486"
	IngressPort      = "18488"
	MaxImage         = 48 << 20
	MaxObjectBytes   = 300_000_000
	PutTimeout       = 30 * time.Second
	ObjectPutTimeout = 90 * time.Second
	TicketTTL        = 20 * time.Minute
	ObjectPutHeader  = "X-Sub2-Put-URL"
)

var tailnetIPv4 = netip.MustParsePrefix("100.64.0.0/10")

func ObjectPutTimeoutForSize(size int64) time.Duration {
	if size <= 100_000_000 {
		return ObjectPutTimeout
	}
	return ObjectPutTimeout + time.Duration((min(size, int64(MaxObjectBytes))-100_000_000)*90/200_000_000)*time.Second
}

func IsTailnetIP(ip netip.Addr) bool { return tailnetIPv4.Contains(ip) }

func ValidateControlURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.Port() != ControlPort || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("shanghaidelivery: control must be a Tailnet IPv4 origin on port " + ControlPort)
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !IsTailnetIP(ip) {
		return errors.New("shanghaidelivery: control address is not a Tailnet IPv4 address")
	}
	return nil
}

func SlotID(key string) string {
	stem := key
	if index := strings.LastIndexByte(key, '.'); index > strings.LastIndexByte(key, '/') {
		stem = key[:index]
	}
	sum := sha256.Sum256([]byte(stem))
	return hex.EncodeToString(sum[:])
}

// ObjectID hashes the full object key (including any extension) so distinct
// objects in the same folder (e.g. video.mp4 and poster.jpg) get unique IDs.
func ObjectID(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimPrefix(strings.TrimSpace(key), "/")))
	return hex.EncodeToString(sum[:])
}

type ObjectReceipt struct {
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"content_type"`
	SHA256      string `json:"sha256"`
	MD5Base64   string `json:"md5_base64"`
}

// AllowedObjectMIME validates and normalizes a Content-Type header to a
// canonical lowercase "type/subtype" without imposing a static media allowlist.
func AllowedObjectMIME(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 128 || strings.ContainsAny(raw, "\r\n\x00") {
		return "", false
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", false
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	typ, sub, ok := strings.Cut(mediaType, "/")
	if !ok || typ == "" || sub == "" || strings.Contains(sub, "/") {
		return "", false
	}
	return mediaType, true
}

func validObjectSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// AllowedObjectKey reports whether raw key is a canonical relative object key
// strictly scoped under objectPrefix (when configured) without path traversal
// or unsafe characters. No static subprefix allowlist is enforced so new media
// lanes work automatically through the private Shanghai relay.
func AllowedObjectKey(objectPrefix, key string) bool {
	if key == "" || strings.TrimSpace(key) != key || strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return false
	}
	if path.Clean(key) != key {
		return false
	}
	for _, seg := range strings.Split(key, "/") {
		if !validObjectSegment(seg) {
			return false
		}
	}
	prefix := strings.Trim(strings.TrimSpace(objectPrefix), "/")
	if prefix == "" {
		return true
	}
	want := prefix + "/"
	return strings.HasPrefix(key, want) && len(key) > len(want)
}

func validID(id string) bool {
	if len(id) != sha256.Size*2 || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

type Image struct {
	Bytes     int64  `json:"bytes"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	MimeType  string `json:"mime_type"`
	SHA256    string `json:"sha256"`
	MD5Base64 string `json:"md5_base64"`
}

type Slot struct {
	Image        *Image     `json:"image,omitempty"`
	Published    bool       `json:"published"`
	MiniExpires  *time.Time `json:"mini_expires,omitempty"`
	MiniJobID    string     `json:"mini_job_id,omitempty"`
	MiniFailed   bool       `json:"mini_failed,omitempty"`
	CloudClaimed bool       `json:"cloud_claimed,omitempty"`
}

type Prepare struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type Grant struct {
	URL string `json:"url"`
}

type MiniJob struct {
	ID string `json:"id"`
}

func (j MiniJob) Valid() bool {
	if len(j.ID) != 36 || j.ID[8] != '-' || j.ID[13] != '-' || j.ID[18] != '-' || j.ID[23] != '-' {
		return false
	}
	hexID := strings.ReplaceAll(j.ID, "-", "")
	if len(hexID) != 32 || hexID != strings.ToLower(hexID) {
		return false
	}
	_, err := hex.DecodeString(hexID)
	return err == nil
}

const (
	CancelFallbackVerified = "fallback_cos_verified"
	CancelBatchAborted     = "direct_batch_aborted"
	CancelStageFailed      = "stage_failed"
	CancelStale            = "stale_cleanup"
)

type CancelSlot struct {
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`
	ExpectedBytes  int64  `json:"expected_bytes,omitempty"`
	Reason         string `json:"reason"`
	HeadURL        string `json:"head_url,omitempty"`
}

func (c CancelSlot) validReason() bool {
	switch c.Reason {
	case CancelFallbackVerified, CancelBatchAborted, CancelStageFailed, CancelStale:
		return true
	}
	return false
}

type CancelError struct {
	Code string `json:"code"`
}

type Publish struct {
	PutURL  string `json:"put_url"`
	HeadURL string `json:"head_url"`
}

func Extension(mime string) string {
	switch mime {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	default:
		return ""
	}
}

func ValidDimensions(w, h int) bool {
	return w > 0 && h > 0 && w <= 8192 && h <= 8192 && int64(w)*int64(h) <= 33554432
}
