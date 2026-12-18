package skill

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrBusy = errors.New("SKILL_STATE_BUSY: another ttapi process is updating skill state; retry shortly")

const Hosts = "claude-code (claude), codex, cursor, openclaw, antigravity, agents"

var hostDirs = map[string]string{
	"claude-code": ".claude",
	"codex":       ".codex",
	"cursor":      ".cursor",
	"openclaw":    ".openclaw",
	"antigravity": filepath.Join(".gemini", "config"),
	"agents":      ".agents",
}
var uniqueHosts = []string{"claude-code", "codex", "cursor", "openclaw", "antigravity", "agents"}

// resolveAnchor canonicalizes an explicitly trusted user/system anchor (such as
// HOME, --path, or config dir) by resolving symlinks up to the deepest existing
// ancestor, then preserving any not-yet-created suffix. Subsequent checks enforce
// strict no-symlink invariants on the canonical path.
func resolveAnchor(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	var tail []string
	cur := abs
	for {
		if _, err := os.Lstat(cur); err == nil {
			real, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return filepath.Clean(real), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func Target(host, path string) (string, string, error) {
	if host == "claude" {
		host = "claude-code"
	}
	if host != "" && path != "" {
		return "", "", errors.New("choose either --host or --path")
	}
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		home, err = resolveAnchor(home)
		if err != nil {
			return "", "", err
		}
		dir, ok := hostDirs[host]
		if !ok {
			var found []string
			for _, h := range uniqueHosts {
				p := filepath.Join(home, hostDirs[h])
				if info, e := os.Stat(p); e == nil && info.IsDir() {
					found = append(found, p)
				}
			}
			return "", "", fmt.Errorf("select --path or --host (%s); detected directories: %v", Hosts, found)
		}
		hostRoot, err := resolveAnchor(filepath.Join(home, dir))
		if err != nil {
			return "", "", err
		}
		path = filepath.Join(hostRoot, "skills", "ttapi-creative", "SKILL.md")
	} else {
		host = "custom"
		// Check Lstat first so an explicit symlink to a file is preserved for checkPath to reject.
		lfi, lerr := os.Lstat(path)
		isLeafSymlink := lerr == nil && lfi.Mode()&os.ModeSymlink != 0
		if !isLeafSymlink {
			if fi, err := os.Stat(path); (err == nil && fi.IsDir()) || !strings.EqualFold(filepath.Ext(path), ".md") {
				path = filepath.Join(path, "SKILL.md")
			}
		}
		absRaw, err := filepath.Abs(path)
		if err != nil {
			return "", "", err
		}
		parent, err := resolveAnchor(filepath.Dir(absRaw))
		if err != nil {
			return "", "", err
		}
		path = filepath.Join(parent, filepath.Base(absRaw))
	}
	abs, err := filepath.Abs(path)
	return host, filepath.Clean(abs), err
}

// Walk from the filesystem root, including every pre-existing ancestor. A missing
// component is allowed for install, never a link, device, pipe or socket.
func checkPath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("expected clean absolute skill path")
	}
	var parts []string
	for p := path; ; p = filepath.Dir(p) {
		parts = append(parts, p)
		if p == filepath.Dir(p) {
			break
		}
	}
	for i := len(parts) - 1; i >= 0; i-- {
		fi, err := os.Lstat(parts[i])
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if (i > 0 && !fi.IsDir()) || (i == 0 && !fi.Mode().IsRegular()) || fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe path (link or unexpected type): %s", parts[i])
		}
	}
	return nil
}

func readFile(path string, limit int64) ([]byte, error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errTooLarge
	}
	return b, err
}

func atomicWrite(path string, b []byte, mode os.FileMode) error {
	if err := checkPath(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".ttapi-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = checkPath(path); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

func writable(path string) bool {
	if checkPath(path) != nil {
		return false
	}
	dir := filepath.Dir(path)
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm()&0222 == 0 {
		return false
	}
	if fi, err = os.Lstat(path); err == nil && fi.Mode().Perm()&0222 == 0 {
		return false
	}
	f, err := os.CreateTemp(dir, ".ttapi-probe-*")
	if err != nil {
		return false
	}
	closeErr := f.Close()
	return os.Remove(f.Name()) == nil && closeErr == nil
}

func (m Manager) lock(ctx context.Context, wait bool) (func(), error) {
	stateFile := m.statePath()
	path := stateFile + ".lock"
	if err := checkPath(path); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(stateFile), 0700); err != nil {
		return nil, err
	}
	if !wait {
		return tryLock(path)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		unlock, err := tryLock(path)
		if err == nil {
			return unlock, nil
		}
		if !errors.Is(err, ErrBusy) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, ErrBusy
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
