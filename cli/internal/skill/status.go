package skill

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

type Copy struct {
	Path      string `json:"path"`
	Host      string `json:"host"`
	Revision  int    `json:"revision,omitempty"`
	Legacy    bool   `json:"legacy"`
	Adoptable bool   `json:"adoptable"`
}

type Report struct {
	State
	Unmanaged   []Copy `json:"unmanaged"`
	Duplicate   bool   `json:"duplicate"`
	Outdated    bool   `json:"outdated"`
	Latest      int    `json:"latest_revision"`
	RemoteError string `json:"remote_error,omitempty"`
}

// Status does not acquire a lock, initialize directories or persist its probes.
func (m Manager) Status(ctx context.Context, origin string, offline bool, latest int) (Report, error) {
	s, err := m.Load()
	if err != nil {
		return Report{}, err
	}
	if origin == "" {
		origin = s.Owner.Origin
	}
	embedded, err := Embedded("", "")
	if err != nil {
		return Report{}, err
	}
	r := Report{State: s, Unmanaged: []Copy{}, Latest: max(latest, s.Remote.Revision, embedded.Revision)}
	if !offline && origin != "" {
		d, e := m.Fetch(ctx, origin, "", "")
		if e == nil {
			e = d.parse(1)
		}
		if e != nil {
			r.RemoteError = e.Error()
		} else {
			r.record(d)
			r.Latest = max(r.Latest, d.Revision)
		}
	}
	count := 0
	for j := range r.Installs {
		i := &r.Installs[j]
		i.Status = i.inspect()
		if i.Status != "missing" {
			count++
		}
		if i.Revision < r.Latest {
			r.Outdated = true
		}
	}
	seen := map[string]bool{}
	scan := func(host, dir string) {
		for _, name := range []string{"ttapi-creative", "ttai-creative", "sub2-creative", "sub2api-creative", "sub2-cli", "sub2api-cli"} {
			path := filepath.Join(dir, "skills", name, "SKILL.md")
			if seen[path] || s.index(path) >= 0 {
				continue
			}
			seen[path] = true
			b, e := readFile(path, maxSize)
			if e != nil && e != errTooLarge {
				continue
			}
			rev := knownRevision(b, origin)
			adoptable := rev > 0
			if rev == 0 {
				d := Document{Bytes: b}
				if d.parse(1) == nil {
					rev = d.Revision
				}
			}
			legacy := name != "ttapi-creative" || (rev > 0 && rev < r.Latest) || strings.Contains(string(b), "v2.1.0 · AI 导演")
			r.Unmanaged = append(r.Unmanaged, Copy{path, host, rev, legacy, adoptable})
			count++
			if legacy {
				r.Outdated = true
			}
		}
	}
	if home, e := os.UserHomeDir(); e == nil {
		if resolvedHome, re := resolveAnchor(home); re == nil {
			home = resolvedHome
		}
		for _, h := range uniqueHosts {
			hostRoot := filepath.Join(home, hostDirs[h])
			if resolvedHost, re := resolveAnchor(hostRoot); re == nil {
				hostRoot = resolvedHost
			}
			scan(h, hostRoot)
		}
	}
	if wd, e := os.Getwd(); e == nil {
		if resolvedWD, re := resolveAnchor(wd); re == nil {
			wd = resolvedWD
		}
		scan("workspace", filepath.Join(wd, ".claude"))
	}
	r.Duplicate = count > 1
	return r, nil
}
