package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

// Version is overridden at release build time via -ldflags "-X ...Version=...".
var Version = "1.1.0"

// App wires dependencies so commands can be tested in-process without spawning binaries.
type App struct {
	Auth           *auth.Authenticator
	Stdout         io.Writer
	Stderr         io.Writer
	HTTPClient     *http.Client
	ExecutablePath string
	Platform       string
}

type jsonEnvelope struct {
	OK    bool       `json:"ok"`
	Data  any        `json:"data,omitempty"`
	Error *errorBody `json:"error,omitempty"`
}

type errorBody struct {
	Code        string `json:"code,omitempty"`
	Message     string `json:"message"`
	StatusCode  int    `json:"status_code,omitempty"`
	RetryAfter  int    `json:"retry_after,omitempty"`
	RetryPolicy string `json:"retry_policy,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
	ResourceID  string `json:"resource_id,omitempty"`
}

// Execute parses args and runs the selected subcommand, returning a process exit code.
func (a *App) Execute(ctx context.Context, args []string) int {
	profile, jsonOut, rest := extractGlobalFlags(args)
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
		a.printUsage()
		return 0
	}

	var (
		data any
		err  error
	)
	switch rest[0] {
	case "version":
		data = map[string]string{"version": Version}
	case "update":
		data, err = a.cmdUpdate(ctx, profile, rest[1:])
	case "guide":
		data, err = a.cmdGuide(ctx, profile, jsonOut, rest[1:])
	case "login":
		data, err = a.cmdLogin(ctx, profile, rest[1:])
	case "logout":
		data, err = a.cmdLogout(ctx, profile)
	case "auth":
		data, err = a.cmdAuth(profile, rest[1:])
	case "me":
		data, err = a.api(profile).doJSONGet(ctx, "/me", nil)
	case "capabilities":
		data, err = a.api(profile).doJSONGet(ctx, "/capabilities", nil)
	case "canvas":
		data, err = a.cmdCanvas(ctx, profile, rest[1:])
	case "image":
		data, err = a.cmdImage(ctx, profile, rest[1:])
	case "video":
		data, err = a.cmdVideo(ctx, profile, rest[1:])
	case "bgm":
		data, err = a.cmdBGM(ctx, profile, rest[1:])
	case "tts":
		data, err = a.cmdTTS(ctx, profile, rest[1:])
	case "voice":
		data, err = a.cmdVoice(ctx, profile, rest[1:])
	default:
		err = fmt.Errorf("unknown command %q (run `sub2 --help`)", rest[0])
	}

	if err != nil {
		a.writeError(jsonOut, err)
		return 1
	}
	a.writeSuccess(jsonOut, data)
	return 0
}

func (a *App) api(profile string) *apiHelper {
	c := client.New(a.Auth, profile)
	c.ClientVersion = Version
	c.NoticeOut = a.Stderr
	return &apiHelper{c: c}
}

type apiHelper struct {
	c *client.Client
}

func (h *apiHelper) doJSONGet(ctx context.Context, path string, query url.Values) (json.RawMessage, error) {
	raw, _, err := h.c.DoJSON(ctx, client.RequestOptions{
		Method: "GET",
		Path:   path,
		Query:  query,
	})
	return raw, err
}

func (a *App) cmdLogin(ctx context.Context, profile string, args []string) (any, error) {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	baseURL := fs.String("base-url", os.Getenv("SUB2_BASE_URL"), "Sub2 server base URL")
	scopesRaw := fs.String("scopes", "", "Comma- or space-separated scopes to request")
	deviceName := fs.String("device-name", "", "Human-readable device name shown in browser consent")
	noBrowser := fs.Bool("no-browser", false, "Print authorization URL without launching browser")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	var scopes []string
	if raw := strings.TrimSpace(*scopesRaw); raw != "" {
		for _, tok := range strings.Fields(strings.ReplaceAll(raw, ",", " ")) {
			if tok != "" {
				scopes = append(scopes, tok)
			}
		}
	}
	return a.Auth.Login(ctx, auth.LoginOptions{
		BaseURL:    *baseURL,
		Profile:    profile,
		Scopes:     scopes,
		DeviceName: *deviceName,
		NoBrowser:  *noBrowser,
		StatusOut:  a.Stderr,
	})
}

func (a *App) cmdLogout(ctx context.Context, profile string) (any, error) {
	if err := a.Auth.Logout(ctx, profile); err != nil {
		return nil, err
	}
	return map[string]any{"logged_out": true, "profile": profile}, nil
}

func (a *App) cmdAuth(profile string, args []string) (any, error) {
	if len(args) == 0 || args[0] != "status" {
		return nil, errors.New("usage: sub2 auth status")
	}
	creds, err := a.Auth.Store.Load(profile)
	if errors.Is(err, auth.ErrNotLoggedIn) {
		return map[string]any{"logged_in": false, "profile": profile}, nil
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if a.Auth.Now != nil {
		now = a.Auth.Now()
	}
	return map[string]any{
		"logged_in":         true,
		"profile":           profile,
		"base_url":          creds.BaseURL,
		"client_id":         creds.ClientID,
		"device_name":       creds.DeviceName,
		"scopes":            creds.Scopes,
		"access_expires_at": creds.AccessExpiresAt,
		"access_valid":      creds.IsAccessValid(now, 0),
	}, nil
}

func (a *App) cmdCanvas(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: sub2 canvas <list|get|director>")
	}
	api := a.api(profile)
	switch args[0] {
	case "list":
		return api.doJSONGet(ctx, "/canvases", nil)
	case "get":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: sub2 canvas get <canvas_id>")
		}
		return api.doJSONGet(ctx, "/canvases/"+url.PathEscape(args[1]), nil)
	case "director":
		return api.doJSONGet(ctx, "/canvases/director/capabilities", nil)
	case "export", "exports", "export-get", "export-download":
		return a.cmdCanvasExport(ctx, api, args[0], args[1:])
	default:
		return a.cmdCanvasWrite(ctx, api, args[0], args[1:])
	}
}

func (a *App) cmdImage(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: sub2 image <jobs|get|items|result-files|download>")
	}
	api := a.api(profile)
	switch args[0] {
	case "jobs":
		fs := flag.NewFlagSet("image jobs", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		limit := fs.Int("limit", 0, "Max jobs to return")
		if err := fs.Parse(args[1:]); err != nil {
			return nil, err
		}
		q := url.Values{}
		if *limit > 0 {
			q.Set("limit", fmt.Sprintf("%d", *limit))
		}
		return api.doJSONGet(ctx, "/image/jobs", q)
	case "get":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: sub2 image get <job_id>")
		}
		return api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(args[1]), nil)
	case "items":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: sub2 image items <job_id>")
		}
		return api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(args[1])+"/items", nil)
	case "result-files":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: sub2 image result-files <job_id>")
		}
		return api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(args[1])+"/result-files", nil)
	case "download":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: sub2 image download <job_id> [--item <custom_id>] --out <file>")
		}
		jobID := args[1]
		fs := flag.NewFlagSet("image download", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		itemID := fs.String("item", "", "Item custom_id to download")
		thumb := fs.Bool("thumbnail", false, "Download thumbnail instead of full image")
		outPath := fs.String("out", "", "Destination file path")
		if err := fs.Parse(args[2:]); err != nil {
			return nil, err
		}
		if strings.TrimSpace(*outPath) == "" {
			return nil, errors.New("--out <file> is required")
		}
		endpoint := "/image/jobs/" + url.PathEscape(jobID) + "/download"
		if strings.TrimSpace(*itemID) != "" {
			suffix := "/content"
			if *thumb {
				suffix = "/thumbnail"
			}
			endpoint = "/image/jobs/" + url.PathEscape(jobID) + "/items/" + url.PathEscape(*itemID) + suffix
		}
		n, ct, err := api.c.DownloadAuthenticated(ctx, endpoint, nil, *outPath)
		if err != nil && strings.TrimSpace(*itemID) != "" && !*thumb && isBatchImageArchiveClientRequired(err) {
			n, ct, err = downloadImageFromResultArchive(ctx, api.c, jobID, *itemID, *outPath)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"job_id": jobID, "item": *itemID, "path": *outPath, "bytes": n, "content_type": ct}, nil
	default:
		return a.cmdImageWrite(ctx, api, args[0], args[1:])
	}
}

func (a *App) cmdVideo(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: sub2 video <jobs|get|poster|download|quote|generate|create>")
	}
	api := a.api(profile)
	switch args[0] {
	case "jobs":
		return api.doJSONGet(ctx, "/video/jobs", nil)
	case "get":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: sub2 video get <job_id>")
		}
		return api.doJSONGet(ctx, "/video/jobs/"+url.PathEscape(args[1]), nil)
	case "poster", "download":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: sub2 video %s <job_id> --out <file>", args[0])
		}
		jobID := args[1]
		fs := flag.NewFlagSet("video "+args[0], flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		outPath := fs.String("out", "", "Destination file path")
		if err := fs.Parse(args[2:]); err != nil {
			return nil, err
		}
		if strings.TrimSpace(*outPath) == "" {
			return nil, errors.New("--out <file> is required")
		}
		suffix := "/content"
		if args[0] == "poster" {
			suffix = "/poster"
		}
		n, ct, err := api.c.DownloadAuthenticated(ctx, "/video/jobs/"+url.PathEscape(jobID)+suffix, nil, *outPath)
		if err != nil {
			return nil, err
		}
		return map[string]any{"job_id": jobID, "kind": args[0], "path": *outPath, "bytes": n, "content_type": ct}, nil
	default:
		return a.cmdVideoWrite(ctx, api, args[0], args[1:])
	}
}

func (a *App) cmdVoice(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: sub2 voice <list|get>")
	}
	api := a.api(profile)
	switch args[0] {
	case "list":
		return api.doJSONGet(ctx, "/voices", nil)
	case "get":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: sub2 voice get <voice_id>")
		}
		return api.doJSONGet(ctx, "/voices/"+url.PathEscape(args[1]), nil)
	default:
		return a.cmdVoiceWrite(ctx, api, args[0], args[1:])
	}
}

type plainTextOutput struct {
	text string
}

func (a *App) writeSuccess(jsonOut bool, data any) {
	if jsonOut {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(jsonEnvelope{OK: true, Data: data})
		return
	}
	if p, ok := data.(plainTextOutput); ok {
		_, _ = io.WriteString(a.Stdout, p.text)
		return
	}
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(data)
}

func (a *App) writeError(jsonOut bool, err error) {
	body := &errorBody{Message: err.Error()}
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		body.Code = apiErr.Code
		body.Message = apiErr.Message
		body.StatusCode = apiErr.StatusCode
		body.RetryAfter = apiErr.RetryAfter
		body.RetryPolicy = apiErr.RetryPolicy
		body.OperationID = apiErr.OperationID
		body.ResourceID = apiErr.ResourceID
	} else {
		var oauthErr *auth.OAuthError
		if errors.As(err, &oauthErr) {
			body.Code = oauthErr.Code
			body.StatusCode = oauthErr.StatusCode
		}
	}
	if jsonOut {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(jsonEnvelope{OK: false, Error: body})
		return
	}
	_, _ = fmt.Fprintf(a.Stderr, "Error: %s\n", err.Error())
}

func (a *App) printUsage() {
	_, _ = io.WriteString(a.Stdout, `Sub2 Creative CLI (`+Version+`)

Usage:
  sub2 [--profile NAME] [--json] <command> [args...]

Auth commands:
  sub2 login [--base-url URL] [--scopes s1,s2] [--device-name NAME] [--no-browser]
  sub2 logout
  sub2 auth status

Read & write commands:
  sub2 me
  sub2 capabilities
  sub2 canvas <list|get <id>|director|create|update <id>|duplicate <id>|storyboard <id>|patch <id>|bind <id>|delete <id>>
  sub2 image <jobs|get <id>|items <id>|result-files <id>|download <id>|quote|generate|cancel <id>>
  sub2 video <jobs|get <id>|poster <id>|download <id>|quote|generate|create>
  sub2 video <quote|generate|create> (--model ID --prompt TEXT --seconds N [--size WxH] | --file JSON)
      [--first-frame IMAGE [--last-frame IMAGE]] [--ref-image IMAGE] [--ref-audio AUDIO] [--ref-video VIDEO]
      Seedance 2.5 accepts files or public HTTP(S) URLs and can combine frames with references.
      References repeat in order; --ref aliases --ref-image. Create aliases generate; both accept --quote-id ID.
  sub2 bgm <catalog|quote|generate|get <asset_id>|download <asset_id>>
  sub2 canvas <export|exports|export-get|export-download> <canvas_id>
  sub2 tts <quote|generate>
  sub2 voice <list|get <voice_id>|quote|clone|update <voice_id>|delete <voice_id>>
  sub2 update [--base-url URL] [--check] [--force]
  sub2 guide [--base-url URL] [--out FILE]
  sub2 version
`)
}

// extractGlobalFlags pulls --profile and --json from anywhere in argv so agents
// can write either `sub2 --json me` or `sub2 me --json`.
func extractGlobalFlags(args []string) (string, bool, []string) {
	profile := auth.DefaultProfile
	jsonOut := false
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--json":
			jsonOut = true
		case arg == "--profile" && i+1 < len(args):
			profile = args[i+1]
			i++
		case strings.HasPrefix(arg, "--profile="):
			profile = strings.TrimPrefix(arg, "--profile=")
		default:
			rest = append(rest, arg)
		}
	}
	return profile, jsonOut, rest
}
