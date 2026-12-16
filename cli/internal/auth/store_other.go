//go:build !unix && !windows

package auth

import (
	"context"
	"os"
)

func lockFileContext(_ context.Context, _ *os.File) error { return nil }
func unlockFile(_ *os.File) error                         { return nil }
func syncDir(_ string) error                              { return nil }
func checkUnixOwnerAndMode(_ string, _ os.FileInfo, _ bool) error {
	return nil
}
