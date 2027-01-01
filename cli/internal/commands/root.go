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
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

// Version is overridden at release build time via -ldflags "-X ...Version=...".
var Version = "2.4.1"

// App wires dependencies so commands can be tested in-process without spawning binaries.
type App struct {
	Auth           *auth.Authenticator
	StoreErr       error
	EnvDetector    func() auth.EnvInfo
	Stdout         io.Writer
	Stderr         io.Writer
	HTTPClient     *http.Client
	ExecutablePath string
	Platform       string
	ExecSyncHook   func(context.Context, string, ...string) ([]byte, error)
	hints          client.ServerHints
	meta           *responseMeta
}

func (a *App) detectEnv() auth.EnvInfo {
	if a.EnvDetector != nil {
		return a.EnvDetector()
	}
	return auth.DetectLoginEnvironment()
}

func (a *App) requireAuth() error {
	if a.Auth != nil && a.Auth.Store != nil {
		return nil
	}
	if a.StoreErr != nil {
		return a.StoreErr
	}
	return errors.New("credential storage is unavailable; set TTAPI_CONFIG_DIR to an absolute writable directory")
}

type jsonEnvelope struct {
	OK    bool          `json:"ok"`
	Data  any           `json:"data,omitempty"`
	Error *errorBody    `json:"error,omitempty"`
	Meta  *responseMeta `json:"meta,omitempty"`
}

type errorBody struct {
	JobID          string   `json:"job_id,omitempty"`
	Code           string   `json:"code,omitempty"`
	Message        string   `json:"message"`
	StatusCode     int      `json:"status_code,omitempty"`
	RetryAfter     int      `json:"retry_after,omitempty"`
	RetryPolicy    string   `json:"retry_policy,omitempty"`
	OperationID    string   `json:"operation_id,omitempty"`
	ResourceID     string   `json:"resource_id,omitempty"`
	Alternatives   []string `json:"alternatives,omitempty"`
	AvailableSizes []string `json:"available_sizes,omitempty"`
}

// Execute parses args and runs the selected subcommand, returning a process exit code.
func (a App) Execute(ctx context.Context, args []string) int {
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
		if hasAnyHelpArg(rest[1:]) {
			data = helpOutput{text: "Usage:\n  ttapi version [--json]\n\nPrint the local TTAPI CLI version.\n"}
		} else {
			data = map[string]string{"version": Version}
		}
	case "skill":
		data, err = a.cmdSkill(ctx, profile, rest[1:])
	case "update":
		data, err = a.cmdUpdate(ctx, profile, jsonOut, rest[1:])
	case "guide":
		data, err = a.cmdGuide(ctx, profile, jsonOut, rest[1:])
	case "login":
		data, err = a.cmdLogin(ctx, profile, rest[1:])
	case "logout":
		if hasAnyHelpArg(rest[1:]) {
			data = helpOutput{text: "Usage:\n  ttapi logout [--profile NAME] [--json]\n\nRevoke and remove stored local CLI credentials.\n"}
		} else {
			data, err = a.cmdLogout(ctx, profile)
		}
	case "auth":
		data, err = a.cmdAuth(profile, rest[1:])
	case "doctor":
		data, err = a.cmdDoctor(ctx, profile, rest[1:])
	case "me":
		if hasAnyHelpArg(rest[1:]) {
			data = helpOutput{text: "Usage:\n  ttapi me [--profile NAME] [--json]\n\nShow current account identity, billing mode/team context, personal permanent/bonus balance, currency, and grant scopes.\n"}
		} else if authErr := a.requireAuth(); authErr != nil {
			err = authErr
		} else {
			data, err = a.api(profile).doJSONGet(ctx, "/me", nil)
		}
	case "capabilities":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdCapabilities(ctx, profile, rest[1:])
		}
	case "director":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdDirector(ctx, profile, rest[1:])
		}
	case "canvas":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdCanvas(ctx, profile, rest[1:])
		}
	case "image":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdImage(ctx, profile, rest[1:])
		}
	case "video":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdVideo(ctx, profile, rest[1:])
		}
	case "bgm":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdBGM(ctx, profile, rest[1:])
		}
	case "gallery":
		if authErr := a.requireAuth(); authErr != nil && len(rest) > 1 && !hasAnyHelpArg(rest[1:]) {
			err = authErr
			break
		}
		data, err = a.cmdGallery(ctx, profile, rest[1:])
	case "library":
		data, err = a.cmdLibrary(ctx, profile, jsonOut, rest[1:])
	case "breakdown":
		data, err = a.cmdBreakdown(ctx, profile, rest[1:])
	case "tools":
		data, err = a.cmdTools(ctx, profile, jsonOut, rest[1:])
	case "tts":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdTTS(ctx, profile, rest[1:])
		}
	case "voice":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdVoice(ctx, profile, rest[1:])
		}
	case "characters", "char":
		if authErr := a.requireAuth(); authErr != nil && len(rest) > 1 && !hasAnyHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdCharacters(ctx, profile, rest[1:])
		}
	case "assets":
		if authErr := a.requireAuth(); authErr != nil && !hasAnyHelpArg(rest[1:]) && !hasLeadingHelpArg(rest[1:]) {
			err = authErr
		} else {
			data, err = a.cmdAssets(ctx, profile, rest[1:])
		}
	default:
		err = fmt.Errorf("unknown command %q (run `ttapi --help`)", rest[0])
	}

	a.collectNotices(ctx, profile, jsonOut)
	switch rest[0] {
	case "doctor", "version", "auth", "logout", "login", "skill", "update", "guide":
	default:
		if a.hints.SkillRevision > 0 {
			defer a.skills(profile).AutoSync(ctx, a.hints)
		}
	}
	if err != nil {
		a.writeError(jsonOut, err)
		return 1
	}
	if h, ok := data.(helpOutput); ok {
		_, _ = io.WriteString(a.Stdout, h.text)
		return 0
	}
	a.writeSuccess(jsonOut, data)
	return 0
}

func (a *App) api(profile string) *apiHelper {
	c := client.New(a.Auth, profile)
	c.ClientVersion = Version
	c.OnHints = a.observe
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

func (a *App) cmdCapabilities(ctx context.Context, profile string, args []string) (any, error) {
	fs := flag.NewFlagSet("capabilities", flag.ContinueOnError)
	module := fs.String("module", "", "Filter to one or more comma-separated modules (image,video,audio_tts,voice_clone,bgm,canvas,director,characters)")
	compact := fs.Bool("compact", false, "Request compact video pricing grid and emit single-line compact JSON")
	if h, shown, err := parseFlagSet(fs, args, "ttapi capabilities [--module NAME[,NAME...]] [--compact] [--json]",
		"Examples:\n  ttapi capabilities --module video --compact --json\n  ttapi capabilities --module audio_tts,voice_clone --json"); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected capabilities argument %q", fs.Arg(0))
	}
	q := url.Values{}
	if m := strings.TrimSpace(*module); m != "" {
		q.Set("module", m)
	}
	if *compact {
		q.Set("detail", "compact")
	}
	raw, err := a.api(profile).doJSONGet(ctx, "/capabilities", q)
	if err != nil {
		return nil, err
	}
	if *compact {
		return compactJSONOutput{data: raw}, nil
	}
	return raw, nil
}

func (a *App) cmdLogin(ctx context.Context, profile string, args []string) (any, error) {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	baseURL := fs.String("base-url", auth.DefaultBaseURLFromEnv(), "TTAPI server base URL")
	scopesRaw := fs.String("scopes", "", "Comma- or space-separated scopes to request")
	preset := fs.String("preset", "full", "Login scope preset when --scopes is omitted (full, create, read)")
	deviceName := fs.String("device-name", "", "Human-readable device name shown in browser consent")
	noBrowser := fs.Bool("no-browser", false, "Print loopback authorization URL without launching browser")
	useDevice := fs.Bool("device", false, "Use RFC 8628 Device Flow (recommended for remote Linux / SSH / containers)")
	useLoopback := fs.Bool("loopback", false, "Force local browser loopback OAuth PKCE")
	noWait := fs.Bool("no-wait", false, "Start device login and exit immediately with verification URI and code (for AI agents)")
	complete := fs.Bool("complete", false, "Complete a pending device login started with --device --no-wait")
	waitFlag := fs.Bool("wait", false, "With --complete, poll until authorization finishes instead of checking once")
	cancelFlag := fs.Bool("cancel", false, "Cancel and remove any local pending device login")
	loginID := fs.String("login-id", "", "Optional pending login_id to bind --complete")
	if h, shown, err := parseFlagSet(fs, args,
		"ttapi login [--base-url URL] [--device | --loopback] [--preset full|create|read] [--scopes s1,s2] [--device-name NAME] [--no-browser] [--no-wait]\n  ttapi login --complete [--login-id ID] [--wait]\n  ttapi login --cancel",
		"Notes:\n  Default --preset full grants creative workflows plus deleting owned canvases and personal voices (use --preset create to exclude deletes, or --preset read for read-only).\n  On remote Linux / SSH / container / headless environments, `ttapi login` automatically selects Device Flow.\n  For AI agents on remote Linux, use two-phase login: `ttapi login --device --no-wait --json` then `ttapi login --complete --json`."); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected login argument %q", fs.Arg(0))
	}
	if err := a.requireAuth(); err != nil {
		return nil, err
	}

	// Mutually exclusive mode checks.
	if *useDevice && *useLoopback {
		return nil, errors.New("--device and --loopback cannot be used together")
	}
	if *cancelFlag && (*complete || *useDevice || *useLoopback || *noWait || *waitFlag || *noBrowser) {
		return nil, errors.New("--cancel cannot be combined with other login flags")
	}
	if *complete && (*useDevice || *useLoopback || *noWait || *noBrowser || strings.TrimSpace(*scopesRaw) != "" || strings.TrimSpace(*deviceName) != "") {
		return nil, errors.New("--complete cannot be combined with new login options")
	}
	if *waitFlag && !*complete {
		return nil, errors.New("--wait can only be used with --complete")
	}
	if *noWait && (*useLoopback || *noBrowser) {
		return nil, errors.New("--no-wait is only supported for Device Flow (use --device --no-wait)")
	}
	if *noBrowser && *useDevice {
		return nil, errors.New("--no-browser is for loopback login and cannot be combined with --device")
	}

	if *cancelFlag {
		cancelled, err := a.Auth.CancelDeviceLogin(ctx, profile)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"profile":   profile,
			"cancelled": cancelled,
			"note":      "Removed local pending device login only; already-approved grants can be revoked in Device Management.",
		}, nil
	}
	if *complete {
		return a.Auth.CompleteDeviceLogin(ctx, auth.DeviceCompleteOptions{
			Profile:   profile,
			LoginID:   strings.TrimSpace(*loginID),
			Wait:      *waitFlag,
			StatusOut: a.Stderr,
		})
	}

	var scopes []string
	if raw := strings.TrimSpace(*scopesRaw); raw != "" {
		for _, tok := range strings.Fields(strings.ReplaceAll(raw, ",", " ")) {
			if tok != "" {
				scopes = append(scopes, tok)
			}
		}
	}

	mode := "loopback"
	switch {
	case *useDevice || *noWait:
		mode = "device"
	case *useLoopback || *noBrowser:
		mode = "loopback"
	default:
		env := a.detectEnv()
		if env.RecommendedMode == "device" {
			mode = "device"
		}
	}

	if mode == "device" {
		pending, err := a.Auth.StartDeviceLogin(ctx, auth.DeviceLoginOptions{
			BaseURL:    *baseURL,
			Profile:    profile,
			Scopes:     scopes,
			Preset:     *preset,
			DeviceName: *deviceName,
			StatusOut:  a.Stderr,
		})
		if err != nil {
			return nil, err
		}
		if a.Stderr != nil {
			_, _ = fmt.Fprintf(a.Stderr,
				"Authorize this terminal in your browser:\n  1. Open: %s\n  2. Enter code: %s\n  3. Verify device %q and approve before %s\n",
				pending.VerificationURI, pending.UserCode, pending.DeviceName, pending.ExpiresAt.Local().Format(time.RFC3339))
		}
		if *noWait {
			return pending, nil
		}
		return a.Auth.CompleteDeviceLogin(ctx, auth.DeviceCompleteOptions{
			Profile:   profile,
			LoginID:   pending.LoginID,
			Wait:      true,
			StatusOut: a.Stderr,
		})
	}

	return a.Auth.Login(ctx, auth.LoginOptions{
		BaseURL:    *baseURL,
		Profile:    profile,
		Scopes:     scopes,
		Preset:     *preset,
		DeviceName: *deviceName,
		NoBrowser:  *noBrowser,
		StatusOut:  a.Stderr,
	})
}

func (a *App) cmdLogout(ctx context.Context, profile string) (any, error) {
	if err := a.requireAuth(); err != nil {
		return nil, err
	}
	if err := a.Auth.Logout(ctx, profile); err != nil {
		return nil, err
	}
	return map[string]any{"logged_out": true, "profile": profile}, nil
}

func (a *App) cmdAuth(profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: authHelpText}, nil
	}
	if len(args) == 0 || args[0] != "status" {
		return nil, errors.New("usage: ttapi auth status")
	}
	if hasAnyHelpArg(args[1:]) {
		return helpOutput{text: "Usage:\n  ttapi auth status [--profile NAME] [--json]\n\nShow local OAuth login status, pending device login, scopes, access token validity, and refresh capability.\n"}, nil
	}
	if err := a.requireAuth(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if a.Auth.Now != nil {
		now = a.Auth.Now()
	}
	var pendingSummary map[string]any
	if pending, pendErr := a.Auth.Store.LoadPending(profile); pendErr == nil && now.Before(pending.ExpiresAt) {
		pendingSummary = map[string]any{
			"login_id":         pending.LoginID,
			"base_url":         pending.BaseURL,
			"verification_uri": pending.VerificationURI,
			"user_code":        pending.UserCode,
			"device_name":      pending.DeviceName,
			"expires_at":       pending.ExpiresAt,
		}
	}

	creds, err := a.Auth.Store.Load(profile)
	if errors.Is(err, auth.ErrNotLoggedIn) {
		out := map[string]any{
			"logged_in":         false,
			"can_refresh":       false,
			"server_verified":   false,
			"refresh_uncertain": false,
			"profile":           profile,
		}
		if pendingSummary != nil {
			out["pending_login"] = pendingSummary
		}
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	recovering := creds.RefreshRecoveryPending(now)
	refreshUncertain := creds.IsRefreshUncertain(now)
	out := map[string]any{
		"logged_in":         true,
		"profile":           profile,
		"base_url":          creds.BaseURL,
		"client_id":         auth.DisplayClientID(creds.ClientID),
		"device_name":       creds.DeviceName,
		"scopes":            creds.Scopes,
		"access_expires_at": creds.AccessExpiresAt,
		"access_valid":      creds.IsAccessValid(now, 0),
		"can_refresh":       strings.TrimSpace(creds.RefreshToken) != "" && !refreshUncertain,
		"refresh_uncertain": refreshUncertain,
		"server_verified":   false,
	}
	if recovering {
		out["refresh_recovery_pending"] = true
	}
	if pendingSummary != nil {
		out["pending_login"] = pendingSummary
	}
	return out, nil
}

func (a *App) cmdCanvas(ctx context.Context, profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: canvasHelpText}, nil
	}
	if len(args) == 0 {
		return nil, errors.New("usage: ttapi canvas <list|get|director|create|update|duplicate|storyboard|patch|bind|delete|audio-upload|audio-list|audio-delete|export|exports|export-get|export-download|export-ttcut>")
	}
	api := a.api(profile)
	switch args[0] {
	case "list":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi canvas list [--json]\n\nList owned creative canvases.\n"}, nil
		}
		return api.doJSONGet(ctx, "/canvases", nil)
	case "get":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi canvas get <canvas_id> [--json]\n\nFetch canvas document and latest revision.\n"}, nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi canvas get <canvas_id>")
		}
		return api.doJSONGet(ctx, "/canvases/"+url.PathEscape(args[1]), nil)
	case "director":
		if len(args) > 1 && !isHelpArg(args[1]) {
			return a.cmdDirector(ctx, profile, args[1:])
		}
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi canvas director [--json]\n  ttapi director <capabilities|quote|breakdown|storyboard|optimize|assist> [flags]\n\nFetch canvas director capabilities, or invoke the AI Director directly via `ttapi director ...`.\n"}, nil
		}
		return api.doJSONGet(ctx, "/canvases/director/capabilities", nil)
	case "audio-upload", "audio-list", "audio-delete":
		return a.cmdCanvasAudio(ctx, api, args[0], args[1:])
	case "export-ttcut":
		return a.cmdCanvasExportTTCut(ctx, api, args[1:])
	case "export", "exports", "export-get", "export-download":
		return a.cmdCanvasExport(ctx, api, args[0], args[1:])
	default:
		return a.cmdCanvasWrite(ctx, api, args[0], args[1:])
	}
}

func (a *App) cmdImage(ctx context.Context, profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: imageHelpText}, nil
	}
	if len(args) == 0 {
		return nil, errors.New("usage: ttapi image <jobs|get|items|result-files|download|quote|generate|cancel>")
	}
	api := a.api(profile)
	switch args[0] {
	case "jobs":
		fs := flag.NewFlagSet("image jobs", flag.ContinueOnError)
		limit := fs.Int("limit", 0, "Max jobs to return")
		if h, shown, err := parseFlagSet(fs, args[1:], "ttapi image jobs [--limit N] [--json]"); shown || err != nil {
			return h, err
		}
		q := url.Values{}
		if *limit > 0 {
			q.Set("limit", fmt.Sprintf("%d", *limit))
		}
		return api.doJSONGet(ctx, "/image/jobs", q)
	case "get":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi image get <job_id> [--json]\n\nFetch status and metadata for an image job.\n"}, nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi image get <job_id>")
		}
		return api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(args[1]), nil)
	case "items":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi image items <job_id> [--json]\n\nList individual output items of an image job.\n"}, nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi image items <job_id>")
		}
		return api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(args[1])+"/items", nil)
	case "result-files":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi image result-files <job_id> [--json]\n\nList downloadable result archive files for an image job.\n"}, nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi image result-files <job_id>")
		}
		return api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(args[1])+"/result-files", nil)
	case "download":
		fs := flag.NewFlagSet("image download", flag.ContinueOnError)
		itemID := fs.String("item", "", "Item custom_id to download")
		imageIndex := fs.Int("image-index", 0, "Output image index for multi-output items (requires --item)")
		thumb := fs.Bool("thumbnail", false, "Download thumbnail instead of full image (requires --item)")
		outPath := fs.String("out", "", "Destination file path")
		if hasLeadingHelpArg(args[1:]) {
			return formatFlagHelp(fs, "ttapi image download <job_id> [--item <custom_id>] [--image-index <n>] [--thumbnail] --out <file>"), nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi image download <job_id> [--item <custom_id>] [--image-index <n>] --out <file>")
		}
		jobID := args[1]
		if h, shown, err := parseFlagSet(fs, args[2:], "ttapi image download <job_id> [--item <custom_id>] [--image-index <n>] [--thumbnail] --out <file>"); shown || err != nil {
			return h, err
		}
		if strings.TrimSpace(*outPath) == "" {
			return nil, errors.New("--out <file> is required")
		}
		cleanItem := strings.TrimSpace(*itemID)
		if *imageIndex < 0 {
			return nil, errors.New("--image-index must be >= 0")
		}
		if *thumb && cleanItem == "" {
			return nil, errors.New("--thumbnail requires --item <custom_id>")
		}
		if *imageIndex > 0 && cleanItem == "" {
			return nil, errors.New("--image-index requires --item <custom_id>")
		}
		if *imageIndex > 0 && *thumb {
			return nil, errors.New("--thumbnail cannot be combined with --image-index > 0")
		}
		endpoint := "/image/jobs/" + url.PathEscape(jobID) + "/download"
		var query url.Values
		if cleanItem != "" {
			suffix := "/content"
			if *thumb {
				suffix = "/thumbnail"
			} else if *imageIndex > 0 {
				query = url.Values{"image_index": {strconv.Itoa(*imageIndex)}}
			}
			endpoint = "/image/jobs/" + url.PathEscape(jobID) + "/items/" + url.PathEscape(cleanItem) + suffix
		}
		fromArchive := false
		dl, err := api.c.DownloadAuthenticatedVerified(ctx, endpoint, query, *outPath)
		if err != nil && cleanItem != "" && !*thumb && isBatchImageArchiveClientRequired(err) {
			dl, err = downloadImageFromResultArchiveVerified(ctx, api.c, jobID, cleanItem, *imageIndex, *outPath)
			fromArchive = err == nil
		}
		if err != nil {
			return nil, err
		}
		res := map[string]any{
			"job_id":         jobID,
			"item":           cleanItem,
			"path":           *outPath,
			"bytes":          dl.Bytes,
			"content_type":   dl.ContentType,
			"content_sha256": dl.ContentSHA256,
		}
		if cleanItem == "" {
			if ref := buildImageArchiveMediaRef(jobID, dl.ContentSHA256, dl.ContentType, dl.Bytes); ref != nil {
				res["media_ref"] = ref
			}
		} else {
			if *imageIndex > 0 {
				res["image_index"] = *imageIndex
			}
			if ref := buildImageMediaRef(jobID, cleanItem, *imageIndex, dl.ContentSHA256, dl.ContentType, dl.Bytes, *thumb, fromArchive); ref != nil {
				res["media_ref"] = ref
			}
			if !*thumb {
				if probe := probeLocalImageFile(*outPath); probe != nil {
					res["media_probe"] = probe
				}
			}
		}
		return res, nil
	default:
		return a.cmdImageWrite(ctx, api, args[0], args[1:])
	}
}

func (a *App) cmdVideo(ctx context.Context, profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: videoHelpText}, nil
	}
	if len(args) == 0 {
		return nil, errors.New("usage: ttapi video <jobs|get|poster|download|quote|generate|create>")
	}
	api := a.api(profile)
	switch args[0] {
	case "jobs":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi video jobs [--json]\n\nList recent video generation jobs.\n"}, nil
		}
		return api.doJSONGet(ctx, "/video/jobs", nil)
	case "get":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi video get <job_id> [--json]\n\nFetch video job status and details.\n"}, nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi video get <job_id>")
		}
		return api.doJSONGet(ctx, "/video/jobs/"+url.PathEscape(args[1]), nil)
	case "poster", "download":
		fs := flag.NewFlagSet("video "+args[0], flag.ContinueOnError)
		outPath := fs.String("out", "", "Destination file path")
		usageLine := fmt.Sprintf("ttapi video %s <job_id> --out <file>", args[0])
		if hasLeadingHelpArg(args[1:]) {
			return formatFlagHelp(fs, usageLine), nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, fmt.Errorf("usage: %s", usageLine)
		}
		jobID := args[1]
		if h, shown, err := parseFlagSet(fs, args[2:], usageLine); shown || err != nil {
			return h, err
		}
		if strings.TrimSpace(*outPath) == "" {
			return nil, errors.New("--out <file> is required")
		}
		var (
			dl  client.DownloadResult
			err error
		)
		isPoster := args[0] == "poster"
		if isPoster {
			dl, err = api.c.DownloadAuthenticatedVerified(ctx, "/video/jobs/"+url.PathEscape(jobID)+"/poster", nil, *outPath)
		} else {
			dl, err = a.downloadVideoContentWhenReadyVerified(ctx, api.c, jobID, *outPath, 5*time.Second, 20)
		}
		if err != nil {
			return nil, err
		}
		res := map[string]any{
			"job_id":         jobID,
			"kind":           args[0],
			"path":           *outPath,
			"bytes":          dl.Bytes,
			"content_type":   dl.ContentType,
			"content_sha256": dl.ContentSHA256,
		}
		if ref := buildVideoMediaRef(jobID, dl.ContentSHA256, dl.ContentType, dl.Bytes, isPoster); ref != nil {
			res["media_ref"] = ref
		}
		if isPoster {
			if probe := probeLocalImageFile(*outPath); probe != nil {
				res["media_probe"] = probe
			}
		} else if probe := probeLocalMediaWithFFprobe(ctx, *outPath); probe != nil {
			res["media_probe"] = probe
		}
		return res, nil
	default:
		return a.cmdVideoWrite(ctx, api, args[0], args[1:])
	}
}

func (a *App) cmdVoice(ctx context.Context, profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: voiceHelpText}, nil
	}
	if len(args) == 0 {
		return nil, errors.New("usage: ttapi voice <list|get|quote|clone|update|delete>")
	}
	api := a.api(profile)
	switch args[0] {
	case "list":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi voice list [--json]\n\nList your enrolled custom voices.\n"}, nil
		}
		return api.doJSONGet(ctx, "/voices", nil)
	case "get":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi voice get <voice_id> [--json]\n\nFetch details for a custom voice.\n"}, nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi voice get <voice_id>")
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
	compact := false
	if c, ok := data.(compactJSONOutput); ok {
		compact = true
		data = c.data
	}
	if jsonOut {
		enc := json.NewEncoder(a.Stdout)
		if !compact {
			enc.SetIndent("", "  ")
		}
		_ = enc.Encode(jsonEnvelope{Meta: a.meta, OK: true, Data: data})
		return
	}
	if p, ok := data.(plainTextOutput); ok {
		_, _ = io.WriteString(a.Stdout, p.text)
		return
	}
	enc := json.NewEncoder(a.Stdout)
	if !compact {
		enc.SetIndent("", "  ")
	}
	_ = enc.Encode(data)
}

func (a *App) writeError(jsonOut bool, err error) {
	body := &errorBody{Message: err.Error()}
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		body.Code = apiErr.Code
		body.StatusCode = apiErr.StatusCode
		body.RetryAfter = apiErr.RetryAfter
		body.RetryPolicy = apiErr.RetryPolicy
		body.OperationID = apiErr.OperationID
		body.ResourceID = apiErr.ResourceID
		if strings.EqualFold(apiErr.Code, "video_delivery_delayed") {
			body.JobID = apiErr.ResourceID
		}
		body.Alternatives, body.AvailableSizes = apiErr.Alternatives, apiErr.AvailableSizes
		if apiMsg := strings.TrimSpace(apiErr.Message); apiMsg != "" {
			rawMsg := err.Error()
			apiStr := apiErr.Error()
			switch {
			case rawMsg == apiStr:
				body.Message = apiMsg
			case strings.HasSuffix(rawMsg, apiStr):
				body.Message = strings.TrimSuffix(rawMsg, apiStr) + apiMsg
			default:
				body.Message = rawMsg
			}
		}
	} else {
		var oauthErr *auth.OAuthError
		switch {
		case errors.As(err, &oauthErr):
			body.Code = oauthErr.Code
			body.StatusCode = oauthErr.StatusCode
		case errors.Is(err, auth.ErrDeviceFlowUnsupported):
			body.Code = "DEVICE_FLOW_UNSUPPORTED"
		case errors.Is(err, auth.ErrRefreshUncertain):
			body.Code = "REFRESH_UNCERTAIN"
		case errors.Is(err, auth.ErrUnsafeStorage):
			body.Code = "UNSAFE_STORAGE"
		case errors.Is(err, auth.ErrNoPendingLogin):
			body.Code = "NO_PENDING_LOGIN"
		case errors.Is(err, auth.ErrPendingMismatch):
			body.Code = "PENDING_LOGIN_MISMATCH"
		case errors.Is(err, auth.ErrProfileChanged):
			body.Code = "PROFILE_CHANGED"
		case errors.Is(err, auth.ErrLoginConflict):
			body.Code = "LOGIN_CONFLICT"
		}
	}
	if jsonOut {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(jsonEnvelope{Meta: a.meta, OK: false, Error: body})
		return
	}
	if body.Code != "" && isFriendlyBillingErrorCode(body.Code) {
		_, _ = fmt.Fprintf(a.Stderr, "Error [%s]: %s\n", body.Code, body.Message)
		return
	}
	_, _ = fmt.Fprintf(a.Stderr, "Error: %s\n", err.Error())
}

func isFriendlyBillingErrorCode(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "TEAM_BALANCE_INSUFFICIENT", "TEAM_BUDGET_EXCEEDED", "TEAM_MODEL_FORBIDDEN", "INSUFFICIENT_BALANCE":
		return true
	default:
		return false
	}
}

func (a *App) printUsage() {
	_, _ = io.WriteString(a.Stdout, `TTAPI Creative CLI (`+Version+`)

Usage:
  ttapi [--profile NAME] [--json] <command> [args...]

Auth & diagnostic commands:
  ttapi login [--base-url URL] [--device | --loopback] [--preset full|create|read] [--scopes s1,s2] [--device-name NAME] [--no-wait]
  ttapi login --complete [--login-id ID] [--wait]
  ttapi login --cancel
  ttapi logout
  ttapi auth status
  ttapi doctor [--base-url URL] [--offline] [--check-storage]

Read & write commands:
  ttapi me
  ttapi capabilities [--module NAME] [--compact]
  ttapi director <capabilities|quote|breakdown|storyboard|optimize|assist> [flags]
      Plan storyboards (graph_version=5 with characters) (--board-id <id> --apply), polish prompts, or get director advice (permanent balance only).
  ttapi canvas <list|get <id>|director|create|update <id>|duplicate <id>|storyboard <id>|patch <id>|bind <id>|delete <id>>
  ttapi canvas <audio-upload|audio-list|audio-delete <asset_id>>
  ttapi canvas <export|exports|export-get|export-download|export-ttcut> <canvas_id>
  ttapi image <jobs|get <id>|items <id>|result-files <id>|download <id>|quote|generate|cancel <id>>
  ttapi image <quote|generate> --model ID --prompt TEXT [--size 1K|2K|4K] [--aspect-ratio RATIO]
      [--format png|jpeg|jpg|webp|gif|svg] [--quality LEVEL] [--complexity LEVEL] [--background MODE]
      [--frame-count N] [--frame-duration-ms MS]
  ttapi video <jobs|get <id>|poster <id>|download <id>|quote|generate|create>
  ttapi video <quote|generate|create> (--model ID --prompt TEXT --seconds N [--size WxH|RATIO] [--audio=false] | --file JSON)
      [--first-frame IMAGE [--last-frame IMAGE]] OR [--ref-image IMAGE] [--ref-audio AUDIO] [--ref-video VIDEO]
      Seedance accepts files or public HTTP(S) URLs. Use frames OR references, never both (including --file media).
      References repeat in order; --ref aliases --ref-image. Create aliases generate; both accept --quote-id ID.
  ttapi bgm <catalog|quote|generate|get <asset_id>|download <asset_id>>
  ttapi tts <voices|quote|generate>
  ttapi voice <list|get <voice_id>|quote|clone|update <voice_id>|delete <voice_id>>
  ttapi characters (char) <list|get|resolve|create|assemble|update|upload|delete> [flags]
  ttapi assets <list|get <id>|resolve <id>|ephemeral|promote|create|upload <id>|delete <id>> [flags]
  ttapi skill <install|sync|status|uninstall> [--host NAME | --path PATH] [flags]
  ttapi update [--base-url URL] [--check] [--force] [--no-skill-sync]
  ttapi guide [--topic director|media|digital_human|audio|canvas|tools|library|breakdown|characters | --list-topics] [--offline] [--base-url URL] [--out FILE]
  ttapi gallery <list|publish|withdraw> [flags] [--json]
  ttapi library <meta|search|show|install|fetch> [flags] [--json]
  ttapi tools <quota|remove-bg|inpaint|face-restore|transcribe> [flags] [--json]
  ttapi breakdown <models|quote|analyze|status|clone|to-canvas> [flags] [--json]
  ttapi version

Run 'ttapi <command> --help' or 'ttapi <command> <subcommand> --help' for detailed flags.
`)
}

// extractGlobalFlags pulls --profile and --json from anywhere in argv so agents
// can write either `ttapi --json me` or `ttapi me --json`.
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
