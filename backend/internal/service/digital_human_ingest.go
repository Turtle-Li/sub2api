package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/google/uuid"
)

const DigitalHumanUploadPrefix = "/api/v1/digital-human/upload/"
const DigitalHumanUploadMaxBytes = shanghaidelivery.MaxObjectBytes
const dhTicketTTL = 3 * time.Hour

var dhUploadSlots = make(chan struct{}, 2)
var dhSpoolMu sync.Mutex

type dhUploadTicket struct {
	UserID   int64  `json:"user_id"`
	JobID    string `json:"job_id"`
	Attempt  int    `json:"attempt"`
	StageKey string `json:"stage_key"`
	MaxBytes int64  `json:"max_bytes"`
	Exp      int64  `json:"exp"`
	JTI      string `json:"jti"`
}
type DigitalHumanUploadReceipt struct {
	ContentType string `json:"-"`
	OK          bool   `json:"ok"`
	StageKey    string `json:"stage_key"`
	Bytes       int64  `json:"bytes"`
	SHA256      string `json:"sha256"`
}
type dhUploadLedger interface {
	ClaimDigitalHumanUpload(context.Context, string, int64, string, string) (time.Time, bool, error)
	FinishDigitalHumanUpload(context.Context, string, time.Time, DigitalHumanUploadReceipt) error
	DigitalHumanUploadDigest(context.Context, string) (DigitalHumanUploadReceipt, error)
}

func dhTicketMAC(secret, payload string) string {
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(h, payload)
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func (s *MediaCloudService) signDigitalHumanUpload(uid int64, job, filename string, attempt int) (string, string, error) {
	c := s.cfg.DigitalHuman
	if !c.TokyoIngestReady() || !s.DigitalAssetObjectStoreEnabled() || uid <= 0 || !dhJobID.MatchString(job) || strings.Contains(job, "..") || attempt <= 0 {
		return "", "", ErrMediaCloudUnavailable
	}
	key := fmt.Sprintf("%s/u%d/%s/%s", s.digitalHumanStagingPrefix(), uid, job, filename)
	t := dhUploadTicket{uid, job, attempt, key, DigitalHumanUploadMaxBytes, time.Now().Add(dhTicketTTL).Unix(), uuid.NewString()}
	b, _ := json.Marshal(t)
	payload := base64.RawURLEncoding.EncodeToString(b)
	return key, strings.TrimRight(c.TokyoIngestBaseURL, "/") + DigitalHumanUploadPrefix + payload + "." + dhTicketMAC(c.TokyoIngestSecret, payload), nil
}
func (s *MediaCloudService) verifyDigitalHumanUpload(raw string) (dhUploadTicket, bool) {
	var t dhUploadTicket
	if s == nil || s.cfg == nil || !s.cfg.DigitalHuman.TokyoIngestReady() || len(raw) > 4096 || s.objectStore == nil {
		return t, false
	}
	payload, mac, ok := strings.Cut(raw, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(dhTicketMAC(s.cfg.DigitalHuman.TokyoIngestSecret, payload))) {
		return t, false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	now := time.Now()
	if err != nil || json.Unmarshal(b, &t) != nil || t.UserID <= 0 || !dhJobID.MatchString(t.JobID) || strings.Contains(t.JobID, "..") || t.Attempt <= 0 || t.Exp <= now.Unix() || t.Exp > now.Add(dhTicketTTL).Unix() || t.MaxBytes <= 0 || t.MaxBytes > DigitalHumanUploadMaxBytes || uuid.Validate(t.JTI) != nil {
		return t, false
	}
	prefix := fmt.Sprintf("%s/u%d/%s/attempt_", s.digitalHumanStagingPrefix(), t.UserID, t.JobID)
	tail, ok := strings.CutPrefix(t.StageKey, prefix)
	return t, ok && !strings.ContainsAny(tail, "/\\") && !strings.Contains(tail, "..") && strings.Contains(tail, fmt.Sprintf("_a%d_", t.Attempt)) && strings.HasSuffix(tail, ".mp4")
}

// Count abandoned files as well as active uploads. Reserve a whole object for
// every partially written file so simultaneous readers cannot oversubscribe.
func dhUploadTemp() (*os.File, error) {
	dhSpoolMu.Lock()
	defer dhSpoolMu.Unlock()
	dir := filepath.Join(os.TempDir(), "sub2-dh-ingest")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("unsafe upload spool")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	total := int64(DigitalHumanUploadMaxBytes)
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("invalid upload spool")
		}
		if strings.HasPrefix(entry.Name(), "video-") && time.Since(info.ModTime()) > dhTicketTTL+time.Hour {
			if os.Remove(filepath.Join(dir, entry.Name())) == nil {
				continue
			}
		}
		reserved := info.Size()
		if reserved < DigitalHumanUploadMaxBytes {
			reserved = DigitalHumanUploadMaxBytes
		}
		total += reserved
		if total > 2<<30 {
			return nil, errors.New("upload spool full")
		}
	}
	return os.CreateTemp(dir, "video-*")
}

func (s *OpenAIGatewayService) IngestDigitalHumanUpload(ctx context.Context, raw string, body io.Reader, size int64) (DigitalHumanUploadReceipt, int) {
	var empty DigitalHumanUploadReceipt
	t, ok := s.mediaCloud.verifyDigitalHumanUpload(raw)
	if !ok {
		return empty, http.StatusForbidden
	}
	if size > t.MaxBytes {
		return empty, http.StatusRequestEntityTooLarge
	}
	ledger, ok := s.digitalHumanVideoJobs().(dhUploadLedger)
	if !ok {
		return empty, http.StatusServiceUnavailable
	}
	select {
	case dhUploadSlots <- struct{}{}:
		defer func() { <-dhUploadSlots }()
	default:
		return empty, http.StatusTooManyRequests
	}
	f, err := dhUploadTemp()
	if err != nil {
		return empty, http.StatusServiceUnavailable
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(body, t.MaxBytes+1))
	if n > t.MaxBytes {
		return empty, http.StatusRequestEntityTooLarge
	}
	if err != nil || ctx.Err() != nil || size >= 0 && n != size || time.Now().Unix() >= t.Exp {
		return empty, http.StatusBadRequest
	}
	var head [12]byte
	if _, err = f.ReadAt(head[:], 0); err != nil {
		return empty, http.StatusUnsupportedMediaType
	}
	ct := shanghaidelivery.VideoContainer(head)
	if ct == "" {
		return empty, http.StatusUnsupportedMediaType
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return empty, http.StatusServiceUnavailable
	}
	putCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	lease, claimed, err := ledger.ClaimDigitalHumanUpload(putCtx, t.JTI, t.UserID, t.JobID, t.StageKey)
	if err != nil {
		return empty, http.StatusServiceUnavailable
	}
	if !claimed {
		return empty, http.StatusConflict
	}
	receipt := DigitalHumanUploadReceipt{OK: true, ContentType: ct, StageKey: t.StageKey, Bytes: n, SHA256: hex.EncodeToString(hash.Sum(nil))}
	if err = s.mediaCloud.objectStore.Put(putCtx, t.StageKey, ct, f, n); err != nil {
		receipt = empty
	}
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if ledger.FinishDigitalHumanUpload(finish, t.JTI, lease, receipt) != nil || !receipt.OK {
		return empty, http.StatusBadGateway
	}
	return receipt, http.StatusOK
}
