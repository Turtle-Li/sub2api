package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
	"github.com/Wei-Shaw/sub2api/cli/internal/skill"
)

type Notice struct {
	Code          string `json:"code"`
	Level         string `json:"level"`
	Message       string `json:"message"`
	Action        string `json:"action,omitempty"`
	Revision      int    `json:"revision,omitempty"`
	LocalRevision int    `json:"local_revision,omitempty"`
	MinRevision   int    `json:"min_revision,omitempty"`
}

type responseMeta struct {
	Notices []Notice `json:"notices,omitempty"`
}

func (a *App) notice(n Notice) {
	if a.meta == nil {
		a.meta = &responseMeta{}
	}
	for _, old := range a.meta.Notices {
		if old.Code == n.Code {
			return
		}
	}
	a.meta.Notices = append(a.meta.Notices, n)
}

func (a *App) observe(h client.ServerHints) {
	if a.hints.Origin != "" && !strings.EqualFold(a.hints.Origin, h.Origin) {
		a.hints = client.ServerHints{}
	}
	a.hints.Origin = h.Origin
	if cmp, ok := client.CompareSemver(Version, h.MinVersion); ok && cmp < 0 {
		a.hints.MinVersion = h.MinVersion
	}
	if cmp, ok := client.CompareSemver(Version, h.Latest); ok && cmp < 0 {
		a.hints.Latest = h.Latest
	}
	if h.SkillRevision >= a.hints.SkillRevision {
		a.hints.SkillRevision = h.SkillRevision
		a.hints.SkillVersion = h.SkillVersion
	}
	a.hints.SkillMinRevision = max(a.hints.SkillMinRevision, h.SkillMinRevision)
}

func (a *App) skillNotices(r skill.Report) {
	local := r.MinRevision()
	revision := r.Latest
	minimum := r.Remote.MinRevision
	for _, c := range r.Unmanaged {
		if c.Adoptable {
			a.notice(Notice{Code: "SKILL_ADOPT_AVAILABLE", Level: "info", Message: "A published skill can be managed.", Action: "ttapi skill install --help", Revision: revision, LocalRevision: c.Revision})
			break
		}
	}
	if local == 0 {
		return
	}
	n := Notice{Level: "info", Revision: revision, LocalRevision: local, MinRevision: minimum, Action: "ttapi guide"}
	if r.Owner.Origin == "" {
		n.Code, n.Message, n.Action = "SKILL_UPDATED", "Managed skill is not bound to a server origin yet; sync to receive updates.", "ttapi skill sync"
		a.notice(n)
	} else if local < minimum {
		n.Code, n.Level, n.Message = "SKILL_BREAKING", "warn", "The installed skill is below the server minimum."
		a.notice(n)
	} else if local < revision {
		n.Code, n.Message = "SKILL_UPDATED", "A newer creative guide is available."
		a.notice(n)
	}
	for _, i := range r.Installs {
		if i.Status == skill.Approval {
			n.Code, n.Level, n.Message, n.Action = "SKILL_UPDATE_APPROVAL_REQUIRED", "warn", "Review changed skill identity before syncing.", "ttapi skill sync"
			a.notice(n)
			break
		}
	}
}

func (a *App) collectNotices(ctx context.Context, profile string, jsonOut bool) {
	h := a.hints
	if h.MinVersion != "" {
		a.notice(Notice{Code: "CLI_UPDATE_REQUIRED", Level: "warn", Message: "CLI is below the server minimum.", Action: "ttapi update"})
	} else if h.Latest != "" {
		a.notice(Notice{Code: "CLI_UPDATE_AVAILABLE", Level: "info", Message: "A newer ttapi CLI is available.", Action: "ttapi update"})
	}
	if h.SkillRevision > 0 || h.SkillMinRevision > 0 {
		if r, err := a.skills(profile).Status(ctx, h.Origin, true, h.SkillRevision); err == nil && (len(r.Installs) == 0 || (r.Owner.Profile == profile && (r.Owner.Origin == "" || strings.EqualFold(r.Owner.Origin, h.Origin)))) {
			r.Remote.MinRevision = max(r.Remote.MinRevision, h.SkillMinRevision)
			a.skillNotices(r)
		}
	}
	if !jsonOut && a.meta != nil && a.Stderr != nil {
		for _, n := range a.meta.Notices {
			fmt.Fprintf(a.Stderr, "%s: %s %s\n", n.Code, n.Message, n.Action)
		}
	}
}
