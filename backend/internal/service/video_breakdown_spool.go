package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
)

// Count actual bytes before writing each chunk. Queued jobs and uploads still
// being parsed share one budget, even across different HTTP entry points.
type breakdownSpool struct {
	limit int64
	used  atomic.Int64
}

var breakdownUploads = breakdownSpool{limit: 512 << 20}

type breakdownUploadWriter struct {
	file     *os.File
	spool    *breakdownSpool
	reserved int64
	limit    int64
}

func (w *breakdownUploadWriter) reserve(n int64) error {
	if n > w.limit-w.reserved {
		return ErrBreakdownTooLarge
	}
	for {
		used := w.spool.used.Load()
		if n > w.spool.limit-used {
			return ErrBreakdownUnavailable
		}
		if w.spool.used.CompareAndSwap(used, used+n) {
			break
		}
	}
	w.reserved += n
	return nil
}

func (w *breakdownUploadWriter) Write(p []byte) (int, error) {
	if err := w.reserve(int64(len(p))); err != nil {
		return 0, err
	}
	written, err := w.file.Write(p)
	if err != nil {
		return written, ErrBreakdownUnavailable
	}
	return written, nil
}

func (w *breakdownUploadWriter) cleanup() func() {
	return sync.OnceFunc(func() {
		if err := os.Remove(w.file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("video breakdown temporary file removal failed", "bytes", w.reserved)
		}
		w.spool.used.Add(-w.reserved)
	})
}

// StageFile transfers ownership to the input. The parser releases it on an
// invalid multipart tail, otherwise SubmitJob assumes ownership.
func (in *VideoBreakdownInput) StageFile(r io.Reader, limit int64) error {
	return breakdownUploads.stage(in, r, limit)
}

func (s *breakdownSpool) stage(in *VideoBreakdownInput, r io.Reader, limit int64) error {
	if in.FilePath != "" || limit <= 0 {
		return ErrBreakdownInput
	}
	f, err := os.CreateTemp("", "sub2-breakdown-*")
	if err != nil {
		return ErrBreakdownUnavailable
	}
	w := &breakdownUploadWriter{file: f, spool: s, limit: limit}
	release := w.cleanup()
	staged := false
	defer func() {
		if !staged {
			_ = f.Close()
			release()
		}
	}()
	hash := sha256.New()
	if _, err = io.Copy(io.MultiWriter(w, hash), io.LimitReader(r, limit+1)); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return ErrBreakdownUnavailable
	}
	in.FilePath, in.FileSize, in.FileSHA256 = f.Name(), w.reserved, hex.EncodeToString(hash.Sum(nil))
	in.release = release
	staged = true
	return nil
}

// FilePath is an owned temporary upload, never a client-supplied path. Direct
// Go callers can hand off a pre-hashed file without bypassing the disk limit.
func (in *VideoBreakdownInput) prepareFile(limit int64) error {
	f, err := os.Open(in.FilePath)
	if err != nil {
		return ErrBreakdownUnavailable
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ErrBreakdownInput
	}
	if in.release == nil {
		w := &breakdownUploadWriter{file: f, spool: &breakdownUploads, limit: limit}
		in.release = w.cleanup()
		if err := w.reserve(info.Size()); err != nil {
			return err
		}
	}
	if info.Size() != in.FileSize || len(in.FileSHA256) != 2*sha256.Size {
		return ErrBreakdownInput
	}
	var header [512]byte
	n, err := f.ReadAt(header[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return ErrBreakdownUnavailable
	}
	in.extension = breakdownExtension(header[:n])
	return nil
}

func (in *VideoBreakdownInput) ReleaseFile() {
	if in.release != nil {
		in.release()
	}
	in.File = nil
}
