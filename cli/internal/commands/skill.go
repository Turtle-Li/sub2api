package commands

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/skill"
)

func (a *App) skills(profile string) skill.Manager {
	m := skill.Manager{Profile: profile, Version: Version, HTTP: a.publicHTTPClient()}
	if a.Auth != nil && a.Auth.Store != nil {
		m.Dir = filepath.Dir(a.Auth.Store.Path())
	}
	return m
}

const skillUsage = `Usage:
  ttapi skill install (--host NAME | --path PATH) [--adopt] [--force] [--offline] [--base-url URL] [--json]
  ttapi skill sync [--force] [--base-url URL] [--json]
  ttapi skill status [--offline] [--base-url URL] [--json]
  ttapi skill uninstall (--host NAME | --path PATH | --all) [--force] [--json]

Hosts: ` + skill.Hosts + `.
Install targets one location. Sync explicitly approves updated names and descriptions.
Status never writes. Set TTAPI_SKILL_AUTOSYNC=0 to disable post-command updates.
`

func (a *App) cmdSkill(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 || hasLeadingHelpArg(args) {
		return helpOutput{text: skillUsage}, nil
	}
	op := args[0]
	fs := flag.NewFlagSet("skill "+op, flag.ContinueOnError)
	var o skill.Options
	switch op {
	case "install", "sync", "status", "uninstall":
	default:
		return nil, fmt.Errorf("unknown skill command %q (see ttapi skill --help)", op)
	}
	if op == "install" || op == "uninstall" {
		fs.StringVar(&o.Host, "host", "", skill.Hosts)
		fs.StringVar(&o.Path, "path", "", "Custom skill directory or .md file")
	}
	if op != "uninstall" {
		fs.StringVar(&o.Origin, "base-url", "", "Trusted server origin")
	} else {
		fs.BoolVar(&o.All, "all", false, "Remove all managed copies")
	}
	if op != "status" {
		fs.BoolVar(&o.Force, "force", false, "Allow replacing or removing local edits")
	}
	if op == "install" || op == "status" {
		fs.BoolVar(&o.Offline, "offline", false, "Do not contact the server")
	}
	if op == "install" {
		fs.BoolVar(&o.Adopt, "adopt", false, "Take over an unchanged published template")
	}
	if op == "sync" {
		fs.BoolVar(&o.PreserveIdentity, "preserve-identity", false, "Mark identity/frontmatter changes for explicit approval instead of overwriting")
	}
	if h, shown, err := parseFlagSet(fs, args[1:], "ttapi skill "+op+" [flags] [--json]", skillUsage); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected skill argument: %s", fs.Arg(0))
	}
	if err := a.requireAuth(); err != nil {
		return nil, err
	}
	m := a.skills(profile)
	// Explicit sync (including the updater child process) prefers the registered
	// owner. A fully offline install has no authority until a site is supplied.
	if op != "uninstall" && o.Origin == "" {
		if s, err := m.Load(); err == nil {
			o.Origin = s.Owner.Origin
		}
		if o.Origin == "" && op == "sync" {
			// Never bind an existing offline installation to an environment override
			// inherited by the update child. Use a saved profile or explicit --base-url.
			if creds, err := a.Auth.Store.Load(profile); err == nil {
				o.Origin = creds.BaseURL
			}
		} else if o.Origin == "" {
			o.Origin, _ = a.resolvePublicBaseURL(profile, "")
		}

	}
	if o.Origin != "" {
		base, err := auth.ValidateTrustedBaseURL(strings.TrimSpace(o.Origin))
		if err != nil {
			return nil, err
		}
		o.Origin = base
	}
	switch op {
	case "install":
		return m.Install(ctx, o)
	case "uninstall":
		return m.Uninstall(o)
	case "sync":
		return m.SyncWithOptions(ctx, o)
	default:
		report, err := m.Status(ctx, o.Origin, o.Offline, 0)
		if err == nil {
			a.skillNotices(report)
		}
		return report, err
	}
}
