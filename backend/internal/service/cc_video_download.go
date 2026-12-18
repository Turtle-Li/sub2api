package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

const ccVideoDBFallbackMaxBytes = 50_000_000

// These diagnostics are persisted and sent to Ops. Never include a URL, response
// body, proxy, local path or underlying transport error in the message.
type ccArchiveError struct {
	code, message string
	hard          bool
}

func (e ccArchiveError) Error() string { return e.message }

type ccVideoFile struct {
	*os.File
	size        int64
	contentType string
}
type ccIdleReader struct {
	body  io.Reader
	timer *time.Timer
	idle  time.Duration
}

func (r ccIdleReader) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	if n > 0 {
		r.timer.Reset(r.idle)
	}
	return n, err
}

func downloadCCVideo(ctx context.Context, open func(context.Context) (*http.Response, error), idle time.Duration) (*ccVideoFile, error) {
	ctx, cancel := context.WithTimeout(ctx, 240*time.Second)
	defer cancel()
	res, err := open(ctx)
	if err != nil {
		var failure ccArchiveError
		if errors.As(err, &failure) {
			return nil, failure
		}
		return nil, ccArchiveError{"upstream_temporary", "media request unavailable", false}
	}
	closeBody := sync.OnceFunc(func() { _ = res.Body.Close() })
	defer closeBody()
	if status := res.StatusCode; status != http.StatusOK {
		msg := fmt.Sprintf("media HTTP %d", status)
		if status >= 400 && status < 500 && status != 408 && status != 429 {
			return nil, ccArchiveError{"upstream_http_4xx", msg, status != 403 && status != 404}
		}
		return nil, ccArchiveError{"upstream_temporary", msg, false}
	}
	tooLarge := ccArchiveError{"too_large", "video exceeds archive size limit", true}
	if res.ContentLength > CCVideoArchiveMaxBytes {
		return nil, tooLarge
	}
	f, err := os.CreateTemp("", "sub2-cc-video-*")
	if err != nil {
		return nil, err
	}
	if err = os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
		}
	}()
	timer := time.AfterFunc(idle, func() { cancel(); closeBody() })
	n, err := io.Copy(f, io.LimitReader(ccIdleReader{res.Body, timer, idle}, CCVideoArchiveMaxBytes+1))
	timer.Stop()
	if n > CCVideoArchiveMaxBytes {
		return nil, tooLarge
	}
	if err != nil || ctx.Err() != nil || (res.ContentLength >= 0 && n != res.ContentLength) {
		return nil, ccArchiveError{"download_incomplete", "media transfer interrupted or length mismatch", false}
	}
	var head [12]byte
	if _, err = f.ReadAt(head[:], 0); err != nil {
		return nil, ccArchiveError{"not_video", "missing video header", true}
	}
	ct := sniffMuseMedia(head[:])
	switch ct {
	case "video/mp4", "video/quicktime", "video/webm":
	default:
		return nil, ccArchiveError{"not_video", "unsupported video container", true}
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	ok = true
	return &ccVideoFile{f, n, ct}, nil
}

func (f *ccVideoFile) dbBytes(limit int64) ([]byte, error) {
	if f.size > limit {
		return nil, ccArchiveError{"too_large", "video exceeds database archive limit", true}
	}
	b := make([]byte, f.size)
	if _, err := f.ReadAt(b, 0); err != nil {
		return nil, err
	}
	return b, nil
}
