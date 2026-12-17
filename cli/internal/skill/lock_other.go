//go:build !unix && !windows

package skill

import (
	"errors"
	"os"
)

func tryLock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() { f.Close(); os.Remove(path) }, nil
}

func syncDir(string) error { return nil }
