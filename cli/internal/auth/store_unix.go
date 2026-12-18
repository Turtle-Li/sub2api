//go:build unix

package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const defaultLockTimeout = 10 * time.Second

func lockFileContext(ctx context.Context, f *os.File) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultLockTimeout)
		defer cancel()
	}
	backoff := 20 * time.Millisecond
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			select {
			case <-ctx.Done():
				return fmt.Errorf("acquire credential lock timed out after waiting for another ttapi process: %w", ctx.Err())
			case <-time.After(backoff):
				if backoff < 200*time.Millisecond {
					backoff *= 2
				}
				continue
			}
		}
		switch {
		case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.ENOTSUP), errors.Is(err, syscall.EOPNOTSUPP):
			return fmt.Errorf("filesystem does not support flock advisory locking (set TTAPI_CONFIG_DIR to a local writable directory): %w", err)
		case errors.Is(err, syscall.ENOLCK):
			return fmt.Errorf("no file locks available on credential storage filesystem: %w", err)
		case errors.Is(err, syscall.EROFS):
			return fmt.Errorf("credential storage filesystem is read-only (mount a writable TTAPI_CONFIG_DIR): %w", err)
		case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
			return fmt.Errorf("permission denied acquiring credential lock: %w", err)
		default:
			return fmt.Errorf("acquire credential lock: %w", err)
		}
	}
}

func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = d.Close() }()
	_ = d.Sync()
	return nil
}

func checkUnixOwnerAndMode(path string, info os.FileInfo, isDir bool) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	uid := os.Geteuid()
	if uid >= 0 && int(st.Uid) != uid {
		return fmt.Errorf("unsafe ownership on %s (owned by uid %d, current euid %d)", path, st.Uid, uid)
	}
	perm := info.Mode().Perm()
	if isDir {
		if perm&0o022 != 0 {
			return fmt.Errorf("unsafe group/world-writable permissions %04o on credential directory %s (expected 0700)", perm, path)
		}
	} else {
		if perm&0o077 != 0 {
			return fmt.Errorf("unsafe permissions %04o on credential file %s (expected 0600)", perm, path)
		}
	}
	return nil
}
