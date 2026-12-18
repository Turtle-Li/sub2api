// Package skill manages explicitly registered creative guides independently of OAuth storage.
package skill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
)

type Manager struct {
	Dir, Profile, Version string
	HTTP                  *http.Client
}

type Owner struct {
	Profile string `json:"profile"`
	Origin  string `json:"origin"`
}

type Remote struct {
	Revision      int       `json:"revision"`
	MinRevision   int       `json:"min_revision"`
	Version       string    `json:"version"`
	ETag          string    `json:"etag"`
	CheckedAt     time.Time `json:"checked_at"`
	NextAttemptAt time.Time `json:"next_attempt_at"`
	FailCount     int       `json:"fail_count"`
}

type Install struct {
	Host           string    `json:"host"`
	Path           string    `json:"path"`
	Revision       int       `json:"revision"`
	SHA            string    `json:"written_sha256"`
	Name           string    `json:"frontmatter_name"`
	Description    string    `json:"frontmatter_description"`
	FrontmatterSHA string    `json:"frontmatter_sha256,omitempty"`
	ExtraTopKeys   []string  `json:"extra_frontmatter_keys,omitempty"`
	Status         string    `json:"status"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type State struct {
	Schema   int       `json:"schema"`
	Owner    Owner     `json:"owner"`
	Remote   Remote    `json:"remote"`
	Installs []Install `json:"installs"`
}

const (
	managed  = "managed"
	modified = "modified_locally"
	Approval = "approval_required"
)

func (s State) MinRevision() int {
	if len(s.Installs) == 0 {
		return 0
	}
	n := s.Installs[0].Revision
	for _, i := range s.Installs {
		n = min(n, i.Revision)
	}
	return n
}

// MinManagedRevision returns the lowest revision among installs that are still
// eligible for automatic updates (excluding locally modified or missing copies).
func (s State) MinManagedRevision() int {
	n := 0
	for _, i := range s.Installs {
		if i.Status == modified || i.Status == "missing" {
			continue
		}
		if n == 0 || i.Revision < n {
			n = i.Revision
		}
	}
	return n
}

func (s State) index(path string) int {
	for j, i := range s.Installs {
		if i.Path == path {
			return j
		}
	}
	targetInfo, err := os.Stat(path)
	if err != nil {
		return -1
	}
	for j, i := range s.Installs {
		if existingInfo, e := os.Stat(i.Path); e == nil && os.SameFile(targetInfo, existingInfo) {
			return j
		}
	}
	return -1
}

func (m Manager) statePath() string {
	if m.Dir == "" {
		return ""
	}
	dir := m.Dir
	if resolved, err := resolveAnchor(dir); err == nil {
		dir = resolved
	}
	return filepath.Join(dir, "skill-state.json")
}

func (m Manager) Load() (State, error) {
	b, err := readFile(m.statePath(), 2<<20)
	if errors.Is(err, os.ErrNotExist) {
		return State{Schema: 1, Installs: []Install{}}, nil
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if json.Unmarshal(b, &s) != nil || s.Schema != 1 {
		return State{}, errors.New("invalid skill-state.json")
	}
	if s.Owner.Origin != "" {
		origin, e := auth.ValidateTrustedBaseURL(s.Owner.Origin)
		if e != nil || origin != s.Owner.Origin {
			return State{}, errors.New("invalid skill owner origin")
		}
	}
	seen := make(map[string]bool, len(s.Installs))
	for _, i := range s.Installs {
		if !filepath.IsAbs(i.Path) || filepath.Clean(i.Path) != i.Path || !strings.EqualFold(filepath.Ext(i.Path), ".md") || i.Revision < 1 || len(i.SHA) != 64 || strings.Trim(i.SHA, "0123456789abcdef") != "" || seen[i.Path] {
			return State{}, errors.New("invalid managed skill entry")
		}
		seen[i.Path] = true
	}
	return s, nil
}

func (m Manager) save(s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if len(b) >= 2<<20 {
		return errors.New("skill state is full")
	}
	return atomicWrite(m.statePath(), append(b, '\n'), 0600)
}

func (m Manager) owned(origin string) (State, error) {
	s, err := m.Load()
	if err != nil {
		return s, err
	}
	if origin != "" {
		origin, err = auth.ValidateTrustedBaseURL(origin)
		if err != nil {
			return s, err
		}
	}
	if len(s.Installs) == 0 {
		s.Owner = Owner{m.Profile, origin}
		s.Remote = Remote{}
		return s, nil
	}
	if s.Owner.Profile != m.Profile {
		return s, errors.New("managed skills belong to another profile")
	}
	if s.Owner.Origin == "" {
		s.Owner.Origin = origin
	} else if origin != "" && !strings.EqualFold(s.Owner.Origin, origin) {
		return s, errors.New("managed skills belong to another origin")
	}
	return s, nil
}

func (s *State) record(d Document) {
	sum := hash(d.Bytes)
	s.Remote = Remote{Revision: d.Revision, MinRevision: d.Hints.SkillMinRevision, Version: sum[:12], ETag: `"` + sum + `"`, CheckedAt: time.Now().UTC()}
}

func (i Install) inspect() string {
	b, err := readFile(i.Path, maxSize)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "missing"
	case errors.Is(err, errTooLarge):
		return modified
	case err != nil:
		return "unsafe_or_unreadable"
	case hash(b) != i.SHA:
		return modified
	case i.Status == Approval:
		return Approval
	default:
		return managed
	}
}

func (i *Install) write(d Document) error {
	if err := atomicWrite(i.Path, d.Bytes, 0644); err != nil {
		return err
	}
	i.Name, i.Description, i.FrontmatterSHA, i.ExtraTopKeys, i.SHA, i.Revision, i.Status, i.UpdatedAt = d.Name, d.Description, d.FrontmatterSHA, append([]string(nil), d.ExtraTopKeys...), hash(d.Bytes), d.Revision, managed, time.Now().UTC()
	return nil
}

func (i Install) identityChanged(d Document) bool {
	if i.FrontmatterSHA != "" && d.FrontmatterSHA != "" {
		return i.FrontmatterSHA != d.FrontmatterSHA
	}
	return d.Name != i.Name || d.Description != i.Description || len(d.ExtraTopKeys) > 0
}

type Options struct {
	Host, Path, Origin                           string
	Adopt, Force, Offline, All, PreserveIdentity bool
}

func (m Manager) Install(ctx context.Context, o Options) (State, error) {
	host, path, err := Target(o.Host, o.Path)
	if err != nil {
		return State{}, err
	}
	if err = checkPath(path); err != nil {
		return State{}, err
	}
	unlock, err := m.lock(ctx, true)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	s, err := m.owned(o.Origin)
	if err != nil {
		return s, err
	}
	var d Document
	if !o.Offline && s.Owner.Origin != "" {
		d, err = m.Fetch(ctx, s.Owner.Origin, "", "")
		if err == nil {
			if err = d.parse(s.Remote.Revision); err != nil {
				return s, err
			}
			if err = d.rejectUnrenderedPlaceholder(); err != nil {
				d = Document{}
			}
		}
		if err != nil && !errors.Is(err, errUnavailable) {
			// Invalid content is not an offline condition: leave existing copies alone.
			return s, err
		}
	}
	if d.Bytes == nil {
		d, err = Embedded("", s.Owner.Origin)
		if err != nil {
			return s, err
		}
	}
	idx := s.index(path)
	if idx >= 0 && s.Installs[idx].Revision > d.Revision {
		return s, errors.New("refusing to downgrade installed skill")
	}
	b, err := readFile(path, maxSize)
	if !errors.Is(err, os.ErrNotExist) {
		if err != nil && !(errors.Is(err, errTooLarge) && o.Force) {
			return s, err
		}
		if !o.Force && (idx < 0 || s.Installs[idx].SHA != hash(b)) && !(o.Adopt && knownRevision(b, s.Owner.Origin) > 0) {
			if idx >= 0 {
				s.Installs[idx].Status = modified
				if err = m.save(s); err != nil {
					return s, err
				}
			}
			return s, errors.New("modified_locally or unmanaged file; use --adopt for a published template or --force to replace")
		}
	}
	if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return s, err
	}
	i := Install{Host: host, Path: path}
	if err = i.write(d); err != nil {
		return s, err
	}
	if idx < 0 {
		s.Installs = append(s.Installs, i)
	} else {
		s.Installs[idx] = i
	}
	if d.Hints.Origin != "" {
		s.record(d)
	}
	return s, m.save(s)
}

func (m Manager) Uninstall(o Options) (State, error) {
	var path string
	var err error
	if o.All {
		if o.Host != "" || o.Path != "" {
			return State{}, errors.New("--all cannot be combined with --path or --host")
		}
	} else {
		_, path, err = Target(o.Host, o.Path)
		if err != nil {
			return State{}, err
		}
	}
	unlock, err := m.lock(context.Background(), true)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	s, err := m.owned("")
	if err != nil {
		return s, err
	}
	if !o.All && s.index(path) < 0 {
		return s, errors.New("not a managed skill")
	}
	var failures []error
	keep := make([]Install, 0, len(s.Installs))
	for _, i := range s.Installs {
		if o.All || i.Path == path {
			i.Status = i.inspect()
			switch {
			case i.Status == "missing":
				continue
			case i.Status == "unsafe_or_unreadable" || i.Status == modified && !o.Force:
				failures = append(failures, fmt.Errorf("%s: %s", i.Path, i.Status))
			default:
				if err = os.Remove(i.Path); err == nil {
					// Clean up empty ttapi-creative / legacy ttai-creative directory without touching non-empty custom dirs.
					base := filepath.Base(filepath.Dir(i.Path))
					if base == "ttapi-creative" || base == "ttai-creative" {
						_ = os.Remove(filepath.Dir(i.Path))
					}
					continue
				}
				failures = append(failures, err)
			}
		}
		keep = append(keep, i)
	}
	s.Installs = keep
	return s, errors.Join(append(failures, m.save(s))...)
}
