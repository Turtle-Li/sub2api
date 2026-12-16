//go:build windows

package auth

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var (
	modKernel32      = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = modKernel32.NewProc("LockFileEx")
	procUnlockFileEx = modKernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	defaultLockTimeout      = 10 * time.Second
)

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
		var overlapped syscall.Overlapped
		r1, _, err := procLockFileEx.Call(
			uintptr(f.Fd()),
			uintptr(lockfileExclusiveLock|lockfileFailImmediately),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&overlapped)),
		)
		if r1 != 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("acquire credential lock timed out: %w", ctx.Err())
		case <-time.After(backoff):
			if backoff < 200*time.Millisecond {
				backoff *= 2
			}
			_ = err
		}
	}
}

func unlockFile(f *os.File) error {
	var overlapped syscall.Overlapped
	r1, _, err := procUnlockFileEx.Call(
		uintptr(f.Fd()),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if r1 == 0 {
		return err
	}
	return nil
}

func syncDir(_ string) error { return nil }

func checkUnixOwnerAndMode(_ string, _ os.FileInfo, _ bool) error { return nil }
