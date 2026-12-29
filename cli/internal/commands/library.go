package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

var libraryID = regexp.MustCompile(`^(skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}$`)
var libraryInstall = regexp.MustCompile(`^npx (skills(?:@latest)?) add ([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9][A-Za-z0-9._-]{0,99})(?: --skill ([A-Za-z0-9][A-Za-z0-9._-]{0,127}))?$`)

type libraryDetail struct {
	MediaBaseURL    string `json:"media_base_url"`
	ContentMarkdown string `json:"content_markdown"`
	Item            struct {
		ID        string         `json:"id"`
		MediaURLs map[string]any `json:"media_urls"`
	} `json:"item"`
	Handoff struct {
		RefID             string `json:"ref_id"`
		UpstreamInstall   string `json:"upstream_install"`
		ZeroInstallPrompt string `json:"zero_install_prompt"`
	} `json:"handoff"`
}

func (a *App) cmdLibrary(ctx context.Context, profile string, jsonOut bool, args []string) (any, error) {
	if len(args) == 0 || hasLeadingHelpArg(args) || hasAnyHelpArg(args) {
		return helpOutput{text: libraryHelpText}, nil
	}
	if err := a.requireAuth(); err != nil {
		return nil, err
	}
	api := a.api(profile)
	sub := args[0]
	args = args[1:]
	switch sub {
	case "meta":
		if len(args) != 0 {
			return nil, errors.New("usage: ttapi library meta [--json]")
		}
		return api.doJSONGet(ctx, "/library/meta", nil)
	case "search":
		q, err := librarySearchQuery(args)
		if err != nil {
			return nil, err
		}
		return api.doJSONGet(ctx, "/library/items", q)
	case "excluded":
		q := url.Values{}
		if len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "-") {
			return nil, errors.New("usage: ttapi library excluded [query] [--json]")
		}
		if len(args) == 1 {
			q.Set("q", strings.TrimSpace(args[0]))
		}
		return api.doJSONGet(ctx, "/library/excluded", q)
	case "recommend":
		body, err := libraryRecommendBody(args)
		if err != nil {
			return nil, err
		}
		raw, _, err := api.c.DoJSON(ctx, client.RequestOptions{Method: http.MethodPost, Path: "/library/recommend", Body: body})
		return raw, err
	case "show", "install", "fetch":
	default:
		return nil, fmt.Errorf("unknown library command %q (run ttapi library --help)", sub)
	}
	if len(args) == 0 || !libraryID.MatchString(args[0]) {
		return nil, errors.New("expected a library ref_id (skill:, ad:, aso:, guide: or dir:)")
	}
	id := args[0]
	fs := flag.NewFlagSet("library "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var host, out string
	var zero, dry, video bool
	switch sub {
	case "install":
		if !strings.HasPrefix(id, "skill:") {
			return nil, errors.New("install requires a skill:slug")
		}
		fs.StringVar(&host, "host", "auto", "target host")
		fs.BoolVar(&zero, "zero-prompt", false, "only print or save the prompt")
		fs.BoolVar(&dry, "dry-run", false, "preview only")
		fs.StringVar(&out, "out", "", "prompt file")
	case "fetch":
		fs.StringVar(&out, "out", "", "output directory")
		fs.BoolVar(&video, "include-video", false, "also download video")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return nil, err
	}
	if fs.NArg() != 0 {
		return nil, errors.New("unexpected arguments (run ttapi library --help)")
	}
	if sub == "install" {
		if host != "auto" && host != "codex" && host != "cursor" && host != "claude" {
			return nil, errors.New("--host must be auto, claude, codex or cursor")
		}
		if out != "" && !zero {
			return nil, errors.New("install --out requires --zero-prompt")
		}
	}
	if sub == "fetch" && strings.TrimSpace(out) == "" {
		return nil, errors.New("fetch requires --out DIR")
	}
	raw, err := api.doJSONGet(ctx, "/library/items/"+url.PathEscape(id), nil)
	if err != nil || sub == "show" {
		return raw, err
	}
	var d libraryDetail
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	if d.Item.ID != id || d.Handoff.RefID != id {
		return nil, errors.New("library response does not match requested ref_id")
	}
	if sub == "fetch" {
		return a.fetchLibrary(ctx, d, raw, out, video)
	}
	return a.installLibrary(ctx, d, host, out, zero, dry, jsonOut)
}

func (a *App) installLibrary(ctx context.Context, d libraryDetail, host, out string, zero, dry, jsonOut bool) (any, error) {
	result := map[string]any{"ref_id": d.Item.ID, "dry_run": dry, "host": host}
	if zero {
		prompt := d.Handoff.ZeroInstallPrompt
		if strings.TrimSpace(prompt) == "" {
			return nil, errors.New("no zero-install prompt available")
		}
		result["zero_install_prompt"] = prompt
		if out != "" {
			result["out"] = out
			if !dry {
				file, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					return nil, err
				}
				if _, err = file.WriteString(prompt); err != nil {
					file.Close()
					return nil, err
				}
				if err = file.Close(); err != nil {
					return nil, err
				}
			}
		} else if !jsonOut {
			return plainTextOutput{text: prompt + "\n"}, nil
		}
		return result, nil
	}
	match := libraryInstall.FindStringSubmatch(d.Handoff.UpstreamInstall)
	if match == nil || strings.Contains(d.Handoff.UpstreamInstall, "..") {
		return nil, errors.New("unsupported upstream installer; use --zero-prompt instead")
	}
	argv := []string{match[1], "add", match[2]}
	if match[3] != "" {
		argv = append(argv, "--skill", match[3])
	}
	if host != "auto" {
		agent := host
		if host == "claude" {
			agent = "claude-code"
		}
		argv = append(argv, "--agent", agent)
	}
	result["command"] = "npx " + strings.Join(argv, " ")
	if !dry {
		cmd := exec.CommandContext(ctx, "npx", argv...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, a.Stderr, a.Stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("skill installation failed: %w", err)
		}
	}
	return result, nil
}

func libraryRecommendBody(args []string) ([]byte, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return nil, errors.New("expected an idea (run ttapi library --help)")
	}
	idea := strings.TrimSpace(args[0])
	if n := utf8.RuneCountInString(idea); n < 2 || n > 400 {
		return nil, errors.New("idea must contain 2–400 characters")
	}
	fs := flag.NewFlagSet("library recommend", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	tab := fs.String("tab", "all", "catalog tab")
	limit := fs.Int("limit", 6, "number of recommendations")
	ai := fs.Bool("use-ai", false, "allow paid AI reranking")
	body := map[string]any{"idea": idea}
	for flagName, key := range map[string]string{"stack": "stack", "exclude-flag": "exclude_flags"} {
		var list []string
		fs.Func(flagName, "comma-separated values", func(value string) error {
			for _, part := range strings.Split(value, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					return errors.New("expected non-empty values")
				}
				list = append(list, part)
			}
			body[key] = list
			return nil
		})
	}
	if err := fs.Parse(args[1:]); err != nil {
		return nil, err
	}
	if fs.NArg() != 0 {
		return nil, errors.New("quote the idea as one argument")
	}
	switch *tab {
	case "all", "skills", "ads", "aso", "playbooks", "directions":
	default:
		return nil, errors.New("invalid library tab")
	}
	if *limit < 1 || *limit > 10 {
		return nil, errors.New("--limit must be 1–10")
	}
	body["tab"], body["limit"], body["use_ai"] = *tab, *limit, *ai
	return json.Marshal(body)
}

func librarySearchQuery(args []string) (url.Values, error) {
	fs := flag.NewFlagSet("library search", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	q := url.Values{}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		q.Set("q", args[0])
		args = args[1:]
	}
	tab := fs.String("tab", "skills", "catalog tab")
	for _, name := range []string{"cat", "tag", "tier", "badge", "kind"} {
		fs.Func(name, name, func(v string) error { q.Set(name, v); return nil })
	}
	w := fs.Bool("worth", false, "recommended skills or ads")
	ab := fs.Bool("ab", false, "has A/B media")
	limit := fs.Int("limit", 24, "page size")
	page := fs.Int("page", 1, "page number")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 1 || fs.NArg() == 1 && q.Has("q") {
		return nil, errors.New("expected at most one search query")
	}
	if fs.NArg() == 1 {
		q.Set("q", fs.Arg(0))
	}
	switch *tab {
	case "skills", "ads", "aso", "playbooks", "directions":
	default:
		return nil, errors.New("invalid library tab")
	}
	if *page < 1 || *limit < 1 || *limit > 100 {
		return nil, errors.New("--page must be positive and --limit must be 1–100")
	}
	if tier := q.Get("tier"); tier != "" && tier != "T1" && tier != "T2" {
		return nil, errors.New("--tier must be T1 or T2")
	}
	q.Set("tab", *tab)
	q.Set("page_size", strconv.Itoa(*limit))
	q.Set("page", strconv.Itoa(*page))
	if *ab {
		q.Set("ab_only", "1")
	}
	if *w {
		if q.Has("badge") || (*tab != "ads" && *tab != "skills") {
			return nil, errors.New("--worth requires skills or ads without --badge")
		}
		if *tab == "ads" {
			q.Set("badge", "worth")
		} else {
			q.Set("badge", "值得装")
		}
	}
	return q, nil
}

type libraryFile struct {
	name, src string
	limit     int64
}

func libraryFiles(d libraryDetail, video, allowTestServer bool) ([]libraryFile, error) {
	var files []libraryFile
	seen := map[string]bool{}
	for _, key := range []string{"thumb", "on_img", "off_img", "icon", "cover", "thumbs", "shots", "slides", "images", "preview_images", "on_clip", "off_clip", "loop", "video"} {
		value := d.Item.MediaURLs[key]
		values, _ := value.([]any)
		if str, ok := value.(string); ok {
			values = []any{str}
		}
		for idx, v := range values {
			src, _ := v.(string)
			if src == "" || seen[src] {
				continue
			}
			u, err := url.Parse(src)
			if err != nil {
				return nil, errors.New("invalid library media URL")
			}
			ext := strings.ToLower(path.Ext(u.Path))
			limit := int64(32 << 20)
			switch ext {
			case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif":
			case ".mp4", ".webm", ".mov":
				if !video {
					continue
				}
				limit = 256 << 20
			default:
				continue
			}
			if !libraryMediaAllowed(d.MediaBaseURL, u, allowTestServer) {
				return nil, errors.New("unsafe library media URL: expected same-origin HTTPS under media_base_url")
			}
			seen[src] = true
			// Neither the URL basename nor a catalog-supplied key becomes a filename.
			name := key + ext
			if len(values) > 1 {
				name = fmt.Sprintf("%s-%02d%s", key, idx+1, ext)
			}
			files = append(files, libraryFile{name, src, limit})
			if len(files) > 64 {
				return nil, errors.New("too many library references")
			}
		}
	}
	return files, nil
}

func libraryMediaAllowed(rawBase string, u *url.URL, allowTestServer bool) bool {
	base, err := url.Parse(rawBase)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) || u.User != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme != "https" || !publicVideoURL(u.String()) {
		if !allowTestServer || !net.ParseIP(u.Hostname()).IsLoopback() || (u.Scheme != "http" && u.Scheme != "https") {
			return false
		}
	}
	return strings.HasPrefix(u.Path, strings.TrimRight(base.Path, "/")+"/") && path.Clean(u.Path) == u.Path &&
		!strings.ContainsAny(u.Path, "\\%\x00\r\n") && !strings.Contains(strings.ToLower(u.EscapedPath()), "%2f")
}

func (a *App) fetchLibrary(ctx context.Context, d libraryDetail, raw json.RawMessage, out string, video bool) (any, error) {
	files, err := libraryFiles(d, video, a.HTTPClient != nil)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(out)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var written []string
	complete := false
	defer func() {
		if !complete {
			for _, name := range written {
				_ = root.Remove(name)
			}
		}
	}()
	write := func(name string, r io.Reader, limit int64) error {
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		written = append(written, name)
		n, err := io.Copy(f, io.LimitReader(r, limit+1))
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if n > limit {
			return fmt.Errorf("library file too large: %s", name)
		}
		return closeErr
	}
	if err = write("meta.json", bytes.NewReader(raw), int64(len(raw))); err != nil {
		return nil, err
	}
	if err = write("report.md", strings.NewReader(d.ContentMarkdown), 1<<20); err != nil {
		return nil, err
	}
	// Never reuse the authenticated API client, send cookies, or follow a redirect.
	c := http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if a.HTTPClient != nil {
		c.Transport = a.HTTPClient.Transport
	}
	for _, file := range files {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, file.src, nil)
		if err != nil {
			return nil, errors.New("invalid media request")
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, fmt.Errorf("failed to download %s", file.name)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("download %s: HTTP %d", file.name, resp.StatusCode)
		}
		err = write(file.name, resp.Body, file.limit)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	complete = true
	return map[string]any{"ref_id": d.Item.ID, "out": out, "files": written}, nil
}
