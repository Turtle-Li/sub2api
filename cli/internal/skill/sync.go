package skill

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func (m Manager) Sync(ctx context.Context, origin string, force bool) (State, error) {
	return m.SyncWithOptions(ctx, Options{Origin: origin, Force: force})
}

func (m Manager) SyncWithOptions(ctx context.Context, o Options) (State, error) {
	unlock, err := m.lock(ctx, true)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	s, err := m.owned(o.Origin)
	if err != nil || len(s.Installs) == 0 {
		return s, err
	}
	if s.Owner.Origin == "" {
		return s, errors.New("missing server base URL for managed skill sync: log in with `ttapi login` or pass --base-url")
	}
	return m.refresh(ctx, s, 0, o.Force, o.PreserveIdentity)
}

// AutoSync runs only after the command's output is complete. It never waits on
// another updater and cannot change the command's result or append to stdout.
func (m Manager) AutoSync(ctx context.Context, h client.ServerHints) {
	if os.Getenv("TTAPI_SKILL_AUTOSYNC") == "0" || os.Getenv("TTAI_SKILL_AUTOSYNC") == "0" || h.SkillRevision <= 0 || ctx.Err() != nil {
		return
	}
	origin, err := auth.ValidateTrustedBaseURL(h.Origin)
	if err != nil {
		return
	}
	eligible := func() (State, bool) {
		s, err := m.Load()
		if err != nil || len(s.Installs) == 0 || s.Owner.Profile != m.Profile || !strings.EqualFold(s.Owner.Origin, origin) {
			return s, false
		}
		minManaged := s.MinManagedRevision()
		if minManaged == 0 || minManaged >= h.SkillRevision || time.Now().Before(s.Remote.NextAttemptAt) {
			return s, false
		}
		return s, true
	}
	s, ok := eligible()
	if !ok || !writable(m.statePath()) {
		return
	}
	hasWritableCandidate := false
	for _, i := range s.Installs {
		if i.Status == modified || i.Status == "missing" || i.Revision >= h.SkillRevision {
			continue
		}
		if writable(i.Path) {
			hasWritableCandidate = true
			break
		}
	}
	if !hasWritableCandidate {
		return
	}
	unlock, err := m.lock(ctx, false)
	if err != nil {
		return
	}
	defer unlock()
	s, ok = eligible()
	if !ok {
		return
	}
	// The lock protects only our writers. Check local edits once here to avoid
	// unnecessary network calls, and again after the request before replacing.
	pending, changed := false, false
	for j := range s.Installs {
		i := &s.Installs[j]
		if i.Status == modified || i.Status == "missing" || i.Revision >= h.SkillRevision {
			continue
		}
		status := i.inspect()
		if status != i.Status {
			i.Status = status
			changed = true
		}
		if status != managed && !(status == Approval && s.Remote.Revision < h.SkillRevision) {
			continue
		}
		if !writable(i.Path) {
			continue
		}
		pending = true
	}
	if !pending {
		if changed {
			_ = m.save(s)
		}
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	_, _ = m.refresh(ctx, s, h.SkillRevision, false, true)
}

func (s *State) backoff() {
	s.Remote.FailCount++
	delay := 30 * time.Minute
	switch s.Remote.FailCount {
	case 1:
		delay = 5 * time.Minute
	case 2:
		delay = 15 * time.Minute
	}
	s.Remote.CheckedAt = time.Now().UTC()
	s.Remote.NextAttemptAt = s.Remote.CheckedAt.Add(delay)
}

func (m Manager) refresh(ctx context.Context, s State, trigger int, force, preserveIdentity bool) (State, error) {
	auto := trigger > 0
	etag := ""
	minimum := max(s.Remote.Revision, trigger)
	oldest := s.MinManagedRevision()
	if oldest == 0 {
		oldest = s.MinRevision()
	}
	for _, i := range s.Installs {
		minimum = max(minimum, i.Revision)
		// A newer copy elsewhere is not a cache for an older local file.
		if auto && i.Status != modified && i.Status != "missing" && i.Revision == oldest {
			etag = `"` + i.SHA + `"`
		}
	}
	d, err := m.Fetch(ctx, s.Owner.Origin, "", etag)
	if err == nil {
		err = d.parse(minimum)
	}
	if err == nil {
		err = d.rejectUnrenderedPlaceholder()
	}
	if err != nil {
		if auto {
			s.backoff()
			return s, errors.Join(err, m.save(s))
		}
		return s, err
	}
	var failures []error
	for j := range s.Installs {
		i := &s.Installs[j]
		if auto && i.Revision >= trigger {
			continue
		}
		i.Status = i.inspect()
		if i.Status == "unsafe_or_unreadable" {
			failures = append(failures, errors.New("unsafe or unreadable skill: "+i.Path))
			continue
		}
		if !force && (i.Status == modified || i.Status == "missing") {
			continue
		}
		if auto && !writable(i.Path) {
			failures = append(failures, errors.New("read-only skill path: "+i.Path))
			continue
		}
		if (auto || preserveIdentity) && i.identityChanged(d) {
			i.Status = Approval
			continue
		}
		if err = i.write(d); err != nil {
			failures = append(failures, err)
		}
	}
	previous := s.Remote.FailCount
	s.record(d)
	if auto && len(failures) > 0 {
		s.Remote.FailCount = previous
		s.backoff()
	}
	return s, errors.Join(append(failures, m.save(s))...)
}
