package shanghaidelivery

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	MaxFetchObjectBytes   = 300_000_000
	FetchObjectTTL        = 30 * time.Minute
	FetchObjectPutTimeout = 180 * time.Second
	maxFetchPendingBytes  = 1 << 30
)

type FetchRequest struct {
	SourceURL string `json:"source_url"`
	MaxBytes  int64  `json:"max_bytes"`
}
type FetchObjectReceipt struct {
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"content_type"`
	SHA256      string `json:"sha256"`
	MD5Base64   string `json:"md5_base64"`
	Published   bool   `json:"published"`
}

func (r FetchObjectReceipt) Valid() bool {
	md, err := base64.StdEncoding.DecodeString(r.MD5Base64)
	return r.Bytes >= 12 && r.Bytes <= MaxFetchObjectBytes && validID(r.SHA256) && err == nil && len(md) == md5.Size && (r.ContentType == "video/mp4" || r.ContentType == "video/quicktime" || r.ContentType == "video/webm")
}

func fetchFailure(w http.ResponseWriter, status int, e FetchError) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	writeJSON(w, e)
}

func (s *Server) fetchLock(id string) *sync.Mutex { return &s.fetchLocks[sha256.Sum256([]byte(id))[0]] }

// The private spool is owned by DynamicUser; only a validated lowercase hex ID
// may enter a path. The reaper takes the same shard as every request.
func (s *Server) withFetch(run func(http.ResponseWriter, *http.Request, string, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validID(id) {
			fetchFailure(w, 400, FetchError{Code: "invalid_url"})
			return
		}
		lock := s.fetchLock(id)
		if !lock.TryLock() {
			fetchFailure(w, 409, FetchError{Code: "upstream_temporary"})
			return
		}
		defer lock.Unlock()
		run(w, r, id, filepath.Join(s.Root, "fetch", id))
	}
}

func (s *Server) deleteFetch(w http.ResponseWriter, _ *http.Request, _, dir string) {
	if os.RemoveAll(dir) != nil { //nolint:gosec // G703: private path from withFetch.
		fetchFailure(w, 503, FetchError{Code: "spool_full"})
		return
	}
	w.WriteHeader(204)
}

func (s *Server) ReapFetchObjects(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.reapFetch(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) reapFetch(now time.Time) {
	root := filepath.Join(s.Root, "fetch")
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		lock := s.fetchLock(entry.Name())
		if !lock.TryLock() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if st, err := os.Stat(dir); err == nil && now.Sub(st.ModTime()) >= FetchObjectTTL { //nolint:gosec // G703: validated spool ID.
			_ = os.RemoveAll(dir) //nolint:gosec // G703: validated spool ID under private root.
		}
		lock.Unlock()
	}
}

func (s *Server) fetchUsageLocked() int64 {
	root := filepath.Join(s.Root, "fetch")
	entries, err := os.ReadDir(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return maxPendingBytes + 1
	}
	var n int64
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, "data.writing")); err == nil {
			n += MaxFetchObjectBytes
		}
		if st, err := os.Stat(filepath.Join(dir, "data")); err == nil {
			n += st.Size()
		}
	}
	return n
}

func (s *Server) startFetch(dir string) (*os.File, error) {
	s.capacity.Lock()
	defer s.capacity.Unlock()
	if s.fetchActive >= 3 || s.fetchUsageLocked()+MaxFetchObjectBytes > maxFetchPendingBytes || !s.reserveObjectLocked(MaxFetchObjectBytes) {
		return nil, errors.New("fetch capacity exhausted")
	}
	if err := os.MkdirAll(dir, 0700); err != nil { //nolint:gosec // G703: private path from withFetch.
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "data.writing"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600) //nolint:gosec // G703: private path from withFetch.
	if err == nil {
		s.fetchActive++
	}
	return f, err
}

func stagedReceipt(dir string) (FetchObjectReceipt, bool) {
	var receipt FetchObjectReceipt
	err := readState(dir, "meta.json", &receipt)
	st, statErr := os.Stat(filepath.Join(dir, "data")) //nolint:gosec // G703: private path from withFetch.
	return receipt, err == nil && receipt.Valid() && statErr == nil && st.Mode().IsRegular() && st.Size() == receipt.Bytes
}

func (s *Server) stageFetch(w http.ResponseWriter, r *http.Request, _, dir string) {
	var in FetchRequest
	if !readRequest(w, r, &in) || in.SourceURL == "" {
		fetchFailure(w, 400, FetchError{Code: "invalid_url"})
		return
	}
	if in.MaxBytes <= 0 || in.MaxBytes > MaxFetchObjectBytes {
		fetchFailure(w, 413, FetchError{Code: "too_large"})
		return
	}
	if receipt, ok := stagedReceipt(dir); ok {
		if receipt.Bytes > in.MaxBytes {
			fetchFailure(w, 413, FetchError{Code: "too_large"})
			return
		}
		writeJSON(w, receipt)
		return
	}
	_ = os.RemoveAll(dir) //nolint:gosec // G703: incomplete private path from withFetch, shard locked.
	f, err := s.startFetch(dir)
	if err != nil {
		fetchFailure(w, 503, FetchError{Code: "spool_full"})
		return
	}
	committed := false
	defer func() {
		_ = f.Close()
		if !committed {
			_ = os.RemoveAll(dir) //nolint:gosec // G703: incomplete spool under withFetch lock.
		}
		s.capacity.Lock()
		s.fetchActive--
		s.capacity.Unlock()
	}()
	ctx, cancel := context.WithTimeout(r.Context(), 240*time.Second)
	defer cancel()
	res, failure := s.openVideo(ctx, in.SourceURL)
	if res == nil {
		fetchFailure(w, 502, failure)
		return
	}
	defer func() { _ = res.Body.Close() }()
	receipt, code := streamVideo(ctx, cancel, res, f, in.MaxBytes)
	if code != "" {
		fetchFailure(w, 502, FetchError{Code: code})
		return
	}
	if f.Sync() != nil || f.Close() != nil || os.Rename(f.Name(), filepath.Join(dir, "data")) != nil || writeState(dir, "meta.json", receipt) != nil { //nolint:gosec // G703: private paths from withFetch.
		fetchFailure(w, 503, FetchError{Code: "spool_full"})
		return
	}
	committed = true
	writeJSON(w, receipt)
}

type fetchIdleReader struct {
	io.Reader
	timer *time.Timer
}

func (r fetchIdleReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.timer.Reset(45 * time.Second)
	}
	return n, err
}

func streamVideo(ctx context.Context, cancel context.CancelFunc, res *http.Response, f *os.File, limit int64) (FetchObjectReceipt, string) {
	var receipt FetchObjectReceipt
	if limit < 12 || res.ContentLength > limit {
		return receipt, "too_large"
	}
	timer := time.AfterFunc(45*time.Second, cancel)
	defer timer.Stop()
	sha, md := sha256.New(), md5.New() //nolint:gosec // G401: COS Content-MD5 transport checksum, not authentication.
	writer := io.MultiWriter(f, sha, md)
	body := fetchIdleReader{io.LimitReader(res.Body, limit+1), timer}
	var head [12]byte
	if _, err := io.ReadFull(body, head[:]); err != nil {
		if ctx.Err() != nil || res.ContentLength >= 12 {
			return receipt, "download_incomplete"
		}
		return receipt, "not_video"
	}
	receipt.ContentType = videoContainer(head)
	if receipt.ContentType == "" {
		return receipt, "not_video"
	}
	if _, err := writer.Write(head[:]); err != nil {
		return receipt, "spool_full"
	}
	receipt.Bytes = 12
	buf := make([]byte, 64<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			receipt.Bytes += int64(n)
			if receipt.Bytes > limit {
				return receipt, "too_large"
			}
			if _, e := writer.Write(buf[:n]); e != nil {
				return receipt, "spool_full"
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || ctx.Err() != nil {
			return receipt, "download_incomplete"
		}
	}
	if ctx.Err() != nil || res.ContentLength >= 0 && receipt.Bytes != res.ContentLength {
		return receipt, "download_incomplete"
	}
	receipt.SHA256 = hex.EncodeToString(sha.Sum(nil))
	receipt.MD5Base64 = base64.StdEncoding.EncodeToString(md.Sum(nil))
	return receipt, ""
}

func videoContainer(head [12]byte) string {
	if string(head[:4]) == "\x1a\x45\xdf\xa3" {
		return "video/webm"
	}
	if string(head[4:8]) != "ftyp" {
		return ""
	}
	switch string(head[8:]) {
	case "qt  ":
		return "video/quicktime"
	case "M4A ", "M4B ", "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1", "heif", "avif", "avis":
		return ""
	}
	if string(head[8:10]) == "3g" {
		return ""
	}
	return "video/mp4"
}

func AllowedFetchObjectKey(prefix, key string) bool {
	if !AllowedObjectKey(prefix, key) {
		return false
	}
	rel := strings.TrimPrefix(key, strings.Trim(prefix, "/")+"/")
	return strings.HasPrefix(rel, "video-studio/") || strings.HasPrefix(rel, "cc-private/")
}

func (s *Server) fetchDestination(raw, id string) (*url.URL, bool) {
	u, ok := s.objectDestination(raw, id)
	if !ok || strings.Contains(raw, "#") || !AllowedFetchObjectKey(s.ObjectPrefix, strings.TrimPrefix(u.Path, "/")) {
		return nil, false
	}
	q, err := url.ParseQuery(u.RawQuery)
	return u, err == nil && len(q["X-Amz-Algorithm"]) == 1 && len(q["X-Amz-Expires"]) == 1 && len(q["X-Amz-Signature"]) == 1
}

func (s *Server) publishFetch(w http.ResponseWriter, r *http.Request, id, dir string) {
	var in Publish
	if !readRequest(w, r, &in) {
		fetchFailure(w, 400, FetchError{Code: "invalid_url"})
		return
	}
	put, pok := s.fetchDestination(in.PutURL, id)
	head, hok := s.fetchDestination(in.HeadURL, id)
	if !pok || !hok || put.Path != head.Path {
		fetchFailure(w, 400, FetchError{Code: "invalid_url"})
		return
	}
	receipt, ok := stagedReceipt(dir)
	if !ok || !s.putFetch(r.Context(), dir, put, head, receipt) {
		fetchFailure(w, 502, FetchError{Code: "cos_put_failed"})
		return
	}
	receipt.Published = true
	if writeState(dir, "meta.json", receipt) != nil {
		fetchFailure(w, 503, FetchError{Code: "spool_full"})
		return
	}
	writeJSON(w, receipt)
}

func (s *Server) putFetch(ctx context.Context, dir string, put, head *url.URL, receipt FetchObjectReceipt) bool {
	ctx, cancel := context.WithTimeout(ctx, FetchObjectPutTimeout)
	defer cancel()
	client := *s.HTTP
	client.Timeout = FetchObjectPutTimeout
	client.CheckRedirect = noRedirect
	check := func() (bool, bool) {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, head.String(), nil) //nolint:gosec // G704: fetchDestination pins HTTPS COS host, key and signature.
		if err != nil {
			return false, false
		}
		res, err := client.Do(req) //nolint:gosec // G704: fetchDestination pins HTTPS COS host, key and signed query.
		if err != nil {
			return false, false
		}
		_ = res.Body.Close()
		digest := res.Header.Get("X-Cos-Meta-Sub2-Sha256")
		if digest == "" {
			digest = res.Header.Get("X-Amz-Meta-Sub2-Sha256")
		}
		return res.StatusCode == 200 && res.ContentLength == receipt.Bytes && res.Header.Get("Content-Type") == receipt.ContentType && digest == receipt.SHA256, res.StatusCode == 404
	}
	if match, missing := check(); !missing {
		return match
	}
	f, err := os.Open(filepath.Join(dir, "data")) //nolint:gosec // G703: private path from withFetch.
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, put.String(), f) //nolint:gosec // G704: fetchDestination pins HTTPS COS host, key and signature.
	if err != nil {
		return false
	}
	req.ContentLength = receipt.Bytes
	req.Header.Set("Content-Type", receipt.ContentType)
	req.Header.Set("Content-MD5", receipt.MD5Base64)
	req.Header.Set("X-Cos-Meta-Sub2-Sha256", receipt.SHA256)
	req.Header.Set("X-Cos-Forbid-Overwrite", "true")
	res, err := client.Do(req) //nolint:gosec // G704: fetchDestination pins HTTPS COS host, key and signed query.
	if err == nil {
		_ = res.Body.Close()
	}
	// Reconcile even a lost PUT acknowledgement, never replay a PUT here.
	match, _ := check()
	return match
}
