package commands

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(v string) error {
	if trimmed := strings.TrimSpace(v); trimmed != "" {
		*s = append(*s, trimmed)
	}
	return nil
}

func (h *apiHelper) doJSON(ctx context.Context, opts client.RequestOptions) (json.RawMessage, http.Header, error) {
	return h.c.DoJSON(ctx, opts)
}

func generateUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func ensureIdempotencyKey(provided string) (string, error) {
	if k := strings.TrimSpace(provided); k != "" {
		return k, nil
	}
	id, err := generateUUIDv4()
	if err != nil {
		return "", fmt.Errorf("generate idempotency key: %w", err)
	}
	return "ttapi-" + id, nil
}

func readJSONFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return nil, fmt.Errorf("read JSON file %q: %w", path, err)
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("file %q does not contain valid JSON", path)
	}
	return raw, nil
}

// --- Canvas write subcommands ---

func (a *App) cmdCanvasWrite(ctx context.Context, api *apiHelper, subcmd string, args []string) (any, error) {
	switch subcmd {
	case "create":
		fs := flag.NewFlagSet("canvas create", flag.ContinueOnError)
		title := fs.String("title", "", "Canvas title")
		filePath := fs.String("file", "", "Optional JSON file containing CanvasCreate payload")
		if h, shown, err := parseFlagSet(fs, args, "ttapi canvas create (--title TEXT | --file JSON) [--json]"); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		var body []byte
		var err error
		if strings.TrimSpace(*filePath) != "" {
			body, err = readJSONFile(*filePath)
			if err != nil {
				return nil, err
			}
		} else {
			if strings.TrimSpace(*title) == "" {
				return nil, errors.New("usage: ttapi canvas create --title <title> [--file <json>]")
			}
			body, _ = json.Marshal(map[string]any{"title": strings.TrimSpace(*title)})
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/canvases",
			Body:   body,
		})
		return raw, err

	case "update":
		fs := flag.NewFlagSet("canvas update", flag.ContinueOnError)
		filePath := fs.String("file", "", "JSON file containing CanvasUpdate payload")
		if hasLeadingHelpArg(args) {
			return formatFlagHelp(fs, "ttapi canvas update <canvas_id> --file <update.json> [--json]"), nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: ttapi canvas update <canvas_id> --file <update.json>")
		}
		canvasID := args[0]
		if h, shown, err := parseFlagSet(fs, args[1:], "ttapi canvas update <canvas_id> --file <update.json> [--json]"); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		if strings.TrimSpace(*filePath) == "" {
			return nil, errors.New("--file <update.json> is required")
		}
		body, err := readJSONFile(*filePath)
		if err != nil {
			return nil, err
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPut,
			Path:   "/canvases/" + url.PathEscape(canvasID),
			Body:   body,
		})
		return raw, err

	case "duplicate":
		fs := flag.NewFlagSet("canvas duplicate", flag.ContinueOnError)
		title := fs.String("title", "", "Optional title for duplicated canvas")
		if hasLeadingHelpArg(args) {
			return formatFlagHelp(fs, "ttapi canvas duplicate <canvas_id> [--title <title>] [--json]"), nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: ttapi canvas duplicate <canvas_id> [--title <title>]")
		}
		canvasID := args[0]
		if h, shown, err := parseFlagSet(fs, args[1:], "ttapi canvas duplicate <canvas_id> [--title <title>] [--json]"); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		var body []byte
		if strings.TrimSpace(*title) != "" {
			body, _ = json.Marshal(map[string]any{"title": strings.TrimSpace(*title)})
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/canvases/" + url.PathEscape(canvasID) + "/duplicate",
			Body:   body,
		})
		return raw, err

	case "storyboard", "patch":
		fs := flag.NewFlagSet("canvas "+subcmd, flag.ContinueOnError)
		filePath := fs.String("file", "", "JSON payload file")
		usageLine := fmt.Sprintf("ttapi canvas %s <canvas_id> --file <payload.json> [--json]", subcmd)
		directorTip := "Tip: Use `ttapi director storyboard --prompt \"...\" --board-id <canvas_id> --apply --json` to let the site's AI Director plan and apply a validated graph_version=4 storyboard automatically."
		if hasLeadingHelpArg(args) {
			return formatFlagHelp(fs, usageLine, directorTip), nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, fmt.Errorf("usage: ttapi canvas %s <canvas_id> --file <payload.json>", subcmd)
		}
		canvasID := args[0]
		if h, shown, err := parseFlagSet(fs, args[1:], usageLine, directorTip); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		if strings.TrimSpace(*filePath) == "" {
			return nil, errors.New("--file <payload.json> is required")
		}
		body, err := readJSONFile(*filePath)
		if err != nil {
			return nil, err
		}
		suffix := "/storyboard"
		if subcmd == "patch" {
			suffix = "/director/patch"
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/canvases/" + url.PathEscape(canvasID) + suffix,
			Body:   body,
		})
		return raw, err

	case "bind":
		fs := flag.NewFlagSet("canvas bind", flag.ContinueOnError)
		nodeID := fs.String("node", "", "Target canvas node ID")
		reqID := fs.String("request-id", "", "Attempt request ID to bind")
		revision := fs.Int64("revision", 0, "Expected canvas revision")
		graphVersion := fs.Int("graph-version", 5, "Canvas graph protocol version (default: 5)")
		usageLine := "ttapi canvas bind <canvas_id> --node <node_id> --request-id <req_id> --revision <N> [--graph-version <V>]"
		if hasLeadingHelpArg(args) {
			return formatFlagHelp(fs, usageLine), nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: " + usageLine)
		}
		canvasID := args[0]
		if h, shown, err := parseFlagSet(fs, args[1:], usageLine); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		if strings.TrimSpace(*nodeID) == "" || strings.TrimSpace(*reqID) == "" || *revision <= 0 {
			return nil, errors.New("--node, --request-id, and positive --revision are required")
		}
		payload := map[string]any{
			"request_id": strings.TrimSpace(*reqID),
			"revision":   *revision,
		}
		if *graphVersion > 0 {
			payload["graph_version"] = *graphVersion
		}
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/canvases/" + url.PathEscape(canvasID) + "/nodes/" + url.PathEscape(*nodeID) + "/attempts",
			Body:   body,
		})
		return raw, err

	case "delete":
		fs := flag.NewFlagSet("canvas delete", flag.ContinueOnError)
		revision := fs.Int64("revision", 0, "Expected canvas revision")
		usageLine := "ttapi canvas delete <canvas_id> --revision <N> [--json]"
		if hasLeadingHelpArg(args) {
			return formatFlagHelp(fs, usageLine), nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: ttapi canvas delete <canvas_id> --revision <N>")
		}
		canvasID := args[0]
		if h, shown, err := parseFlagSet(fs, args[1:], usageLine); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		if *revision <= 0 {
			return nil, errors.New("positive --revision is required")
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodDelete,
			Path:   "/canvases/" + url.PathEscape(canvasID),
			Query:  url.Values{"revision": {fmt.Sprintf("%d", *revision)}},
		})
		return raw, err

	default:
		return nil, fmt.Errorf("unknown canvas subcommand %q (run `ttapi canvas --help`)", subcmd)
	}
}

// --- Image quote / generate / cancel ---

func (a *App) cmdImageWrite(ctx context.Context, api *apiHelper, subcmd string, args []string) (any, error) {
	switch subcmd {
	case "quote":
		return a.cmdImageSubmit(ctx, api, args, true)
	case "generate":
		return a.cmdImageSubmit(ctx, api, args, false)
	case "cancel":
		if hasAnyHelpArg(args) {
			return helpOutput{text: "Usage:\n  ttapi image cancel <job_id> [--json]\n\nCancel an in-flight image job.\n"}, nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: ttapi image cancel <job_id>")
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/image/jobs/" + url.PathEscape(args[0]) + "/cancel",
		})
		return raw, err
	default:
		return nil, fmt.Errorf("unknown image subcommand %q (run `ttapi image --help`)", subcmd)
	}
}

func (a *App) cmdImageSubmit(ctx context.Context, api *apiHelper, args []string, forceDryRun bool) (any, error) {
	sub := "generate"
	if forceDryRun {
		sub = "quote"
	}
	fs := flag.NewFlagSet("image "+sub, flag.ContinueOnError)
	cast := registerCharacterFlags(fs)
	filePath := fs.String("file", "", "Raw BatchImageSubmitRequest JSON file")
	model := fs.String("model", "", "Image model ID")
	prompt := fs.String("prompt", "", "Single-item image prompt")
	taskName := fs.String("task-name", "", "Optional descriptive task name")
	imageSize := fs.String("size", "1K", "Image size tier (1K, 2K, 4K)")
	aspectRatio := fs.String("aspect-ratio", "", "Optional aspect ratio (e.g. 16:9)")
	format := fs.String("format", "", "Output format (png, jpeg, jpg, webp, gif, svg)")
	lane := fs.String("lane", "", "Image processing lane (realtime or economy)")
	quality := fs.String("quality", "", "GPT Image quality (auto, low, medium, high, xhigh, max)")
	complexity := fs.String("complexity", "", "GPT Image 2.5/2.6 complexity (low, medium, high)")
	background := fs.String("background", "", "GPT Image background (auto, opaque, transparent)")
	frameCount := fs.Int("frame-count", 0, "GPT Image 2.6 GIF frames (2-16)")
	frameDuration := fs.Int("frame-duration-ms", 0, "GPT Image 2.6 GIF frame duration (20-2000 ms)")
	outputCount := fs.Int("count", 1, "Output count for single prompt (1-4)")
	var refs stringListFlag
	fs.Var(&refs, "ref", "Local reference image path (repeatable)")
	var (
		dryRun       = new(bool)
		idempKey     = new(string)
		wait         = new(bool)
		outPath      = new(string)
		outDir       = new(string)
		pollInterval = new(time.Duration)
	)
	*pollInterval = 15 * time.Second
	if !forceDryRun {
		dryRun = fs.Bool("dry-run", false, "Quote only without creating a job or debiting balance")
		idempKey = fs.String("idempotency-key", "", "Explicit Idempotency-Key (auto-generated if omitted)")
		wait = fs.Bool("wait", false, "Poll until job completes")
		outPath = fs.String("out", "", "Download single generated image to this file (implies --wait)")
		outDir = fs.String("out-dir", "", "Download all generated images into this directory (implies --wait)")
		pollInterval = fs.Duration("poll-interval", 15*time.Second, "Polling interval when --wait is enabled")
	}
	usageLine := fmt.Sprintf("ttapi image %s [--lane realtime|economy] (--model ID --prompt TEXT [--size 1K|2K|4K] [--aspect-ratio RATIO] [--format FORMAT] [--quality LEVEL] [--complexity LEVEL] [--background MODE] [--frame-count N] [--frame-duration-ms MS] [--count N] [--ref IMAGE] [--out FILE | --out-dir DIR] | --file JSON)", sub)
	if h, shown, err := parseFlagSet(fs, args, usageLine); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments %v (put all flags before or without stray args)", fs.Args())
	}

	options := make(map[string]any)
	switch v := strings.ToLower(strings.TrimSpace(*lane)); v {
	case "":
	case "realtime", "economy":
		options["lane"] = v
	default:
		return nil, errors.New("invalid --lane: expected realtime or economy")
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "frame-count":
			options["frame_count"] = *frameCount
		case "frame-duration-ms":
			options["frame_duration_ms"] = *frameDuration
		case "format":
			options["response_mime_type"] = map[string]string{
				"png": "image/png", "jpeg": "image/jpeg", "jpg": "image/jpeg",
				"webp": "image/webp", "gif": "image/gif", "svg": "image/svg+xml",
			}[strings.ToLower(strings.TrimSpace(*format))]
		}
	})
	if mime, supplied := options["response_mime_type"]; supplied && mime == "" {
		return nil, errors.New("invalid --format: expected png, jpeg, jpg, webp, gif or svg")
	}
	for key, value := range map[string]string{"quality": *quality, "complexity": *complexity, "background": *background} {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			options[key] = value
		}
	}

	isDryRun := forceDryRun || *dryRun
	outFile := strings.TrimSpace(*outPath)
	dirPath := strings.TrimSpace(*outDir)
	if outFile != "" && dirPath != "" {
		return nil, errors.New("cannot specify both --out and --out-dir")
	}
	if isDryRun && (outFile != "" || dirPath != "") {
		return nil, errors.New("--out and --out-dir cannot be combined with --dry-run")
	}
	if outFile != "" || dirPath != "" {
		*wait = true
	}
	var body []byte
	var payload map[string]any
	var err error
	if strings.TrimSpace(*filePath) != "" {
		body, err = readJSONFile(*filePath)
		if err != nil {
			return nil, err
		}
		if cast.active() || len(options) > 0 {
			if json.Unmarshal(body, &payload) != nil || payload == nil {
				return nil, errors.New("图片请求必须是 JSON 对象")
			}
		}
	} else {
		if strings.TrimSpace(*model) == "" || strings.TrimSpace(*prompt) == "" {
			return nil, errors.New("either --file <json> or both --model and --prompt are required")
		}
		item := map[string]any{
			"custom_id":    "img_001",
			"prompt":       strings.TrimSpace(*prompt),
			"output_count": *outputCount,
		}
		if len(refs) > 0 {
			encodedRefs := make([]map[string]any, 0, len(refs))
			for idx, refPath := range refs {
				if isDigitalAssetURI(refPath) {
					encodedRefs = append(encodedRefs, map[string]any{
						"id":   fmt.Sprintf("ref_%d", idx+1),
						"type": "reference",
						"data": strings.TrimSpace(refPath),
					})
					continue
				}
				mimeType, b64, refErr := encodeLocalImageReference(refPath)
				if refErr != nil {
					return nil, refErr
				}
				encodedRefs = append(encodedRefs, map[string]any{
					"id":        fmt.Sprintf("ref_%d", idx+1),
					"type":      "reference",
					"mime_type": mimeType,
					"data":      b64,
				})
			}
			item["reference_images"] = encodedRefs
		}
		payload = map[string]any{
			"model":      strings.TrimSpace(*model),
			"image_size": strings.TrimSpace(*imageSize),
			"items":      []map[string]any{item},
		}
		if strings.TrimSpace(*taskName) != "" {
			payload["task_name"] = strings.TrimSpace(*taskName)
		}
		if strings.TrimSpace(*aspectRatio) != "" {
			payload["aspect_ratio"] = strings.TrimSpace(*aspectRatio)
		}
	}

	if payload != nil {
		for key, value := range options {
			payload[key] = value
		}
		if cast.active() {
			cast.apply(payload)
		}
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	if isDryRun {
		quoteBody, qErr := lightweightImageQuoteBody(body)
		if qErr != nil {
			return nil, qErr
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/image/jobs/quote",
			Body:   quoteBody,
		})
		return raw, err
	}

	key, err := ensureIdempotencyKey(*idempKey)
	if err != nil {
		return nil, err
	}
	raw, _, err := api.doJSON(ctx, client.RequestOptions{
		Method:         http.MethodPost,
		Path:           "/image/jobs",
		Body:           body,
		IdempotencyKey: key,
	})
	if err != nil {
		return nil, err
	}
	if !*wait {
		return raw, nil
	}
	var receipt struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.ID == "" {
		return raw, nil
	}
	finalRaw, err := a.pollJobUntilTerminal(ctx, api, "/image/jobs/"+url.PathEscape(receipt.ID), *pollInterval)
	if err != nil {
		return nil, err
	}
	if failErr := inspectImageWaitFailure(ctx, api, receipt.ID, finalRaw); failErr != nil {
		return nil, failErr
	}
	if outFile != "" || dirPath != "" {
		return downloadImageJobOutputs(ctx, api, receipt.ID, finalRaw, outFile, dirPath)
	}
	return finalRaw, nil
}

func downloadSingleImageItem(ctx context.Context, c *client.Client, jobID, itemID, destPath string) (int64, string, error) {
	dl, _, err := downloadSingleImageItemVerified(ctx, c, jobID, itemID, 0, destPath)
	if err != nil {
		return 0, "", err
	}
	return dl.Bytes, dl.ContentType, nil
}

func downloadSingleImageItemVerified(ctx context.Context, c *client.Client, jobID, itemID string, imageIndex int, destPath string) (client.DownloadResult, bool, error) {
	endpoint := "/image/jobs/" + url.PathEscape(jobID) + "/download"
	var query url.Values
	if strings.TrimSpace(itemID) != "" {
		endpoint = "/image/jobs/" + url.PathEscape(jobID) + "/items/" + url.PathEscape(itemID) + "/content"
		if imageIndex > 0 {
			query = url.Values{"image_index": {strconv.Itoa(imageIndex)}}
		}
	}
	dl, err := c.DownloadAuthenticatedVerified(ctx, endpoint, query, destPath)
	fromArchive := false
	if err != nil && strings.TrimSpace(itemID) != "" && isBatchImageArchiveClientRequired(err) {
		dl, err = downloadImageFromResultArchiveVerified(ctx, c, jobID, itemID, imageIndex, destPath)
		fromArchive = err == nil
	}
	return dl, fromArchive, err
}

func imageExtensionFromMeta(fileExt, mimeType string) string {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(fileExt), "."))
	switch ext {
	case "png", "jpg", "jpeg", "webp", "gif", "svg":
		if ext == "jpeg" {
			return ".jpg"
		}
		return "." + ext
	}
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if idx := strings.Index(mt, ";"); idx > 0 {
		mt = strings.TrimSpace(mt[:idx])
	}
	switch mt {
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	default:
		return ".png"
	}
}

func sanitizeImageItemFilename(customID string, idx int) string {
	raw := strings.TrimSpace(customID)
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteByte('_')
		}
	}
	name := strings.Trim(b.String(), "_-")
	if name == "" {
		return fmt.Sprintf("img_%03d", idx+1)
	}
	if len(name) > 80 {
		name = name[:80]
	}
	return name
}

func downloadImageJobOutputs(ctx context.Context, api *apiHelper, jobID string, finalRaw json.RawMessage, outFile, outDir string) (any, error) {
	itemsRaw, err := api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(jobID)+"/items", nil)
	if err != nil {
		return nil, fmt.Errorf("fetch image job items for download: %w", err)
	}
	type imageJobItem struct {
		CustomID      string             `json:"custom_id"`
		Status        string             `json:"status"`
		MimeType      string             `json:"mime_type"`
		FileExtension string             `json:"file_extension"`
		ImageCount    int                `json:"image_count"`
		MediaRefs     []cliMediaAssetRef `json:"media_refs"`
	}
	var itemsResp struct {
		Data []imageJobItem `json:"data"`
	}
	if err := json.Unmarshal(itemsRaw, &itemsResp); err != nil {
		return nil, fmt.Errorf("decode image job items: %w", err)
	}
	type imageOutputTarget struct {
		item        imageJobItem
		outputIndex int
		multiOutput bool
	}
	var targets []imageOutputTarget
	for _, it := range itemsResp.Data {
		st := strings.ToLower(strings.TrimSpace(it.Status))
		if (st == "succeeded" || st == "success" || st == "result_available") && strings.TrimSpace(it.CustomID) != "" {
			if len(it.MediaRefs) > 0 {
				multi := len(it.MediaRefs) > 1
				for _, ref := range it.MediaRefs {
					idx := 0
					if ref.OutputIndex != nil {
						if *ref.OutputIndex < 0 {
							continue
						}
						idx = *ref.OutputIndex
					}
					targets = append(targets, imageOutputTarget{item: it, outputIndex: idx, multiOutput: multi})
				}
			} else if it.ImageCount > 1 {
				for idx := 0; idx < it.ImageCount; idx++ {
					targets = append(targets, imageOutputTarget{item: it, outputIndex: idx, multiOutput: true})
				}
			} else {
				targets = append(targets, imageOutputTarget{item: it, outputIndex: 0, multiOutput: false})
			}
		}
	}
	if outFile != "" {
		if len(targets) > 1 {
			return nil, fmt.Errorf("image job %s produced %d images; use --out-dir <dir> instead of --out <file>", jobID, len(targets))
		}
		itemID := ""
		outputIdx := 0
		if len(targets) == 1 {
			itemID = targets[0].item.CustomID
			outputIdx = targets[0].outputIndex
		}
		dl, fromArchive, dlErr := downloadSingleImageItemVerified(ctx, api.c, jobID, itemID, outputIdx, outFile)
		if dlErr != nil {
			return nil, dlErr
		}
		dlEntry := map[string]any{
			"job_id":         jobID,
			"item":           itemID,
			"path":           outFile,
			"bytes":          dl.Bytes,
			"content_type":   dl.ContentType,
			"content_sha256": dl.ContentSHA256,
		}
		if strings.TrimSpace(itemID) == "" {
			if ref := buildImageArchiveMediaRef(jobID, dl.ContentSHA256, dl.ContentType, dl.Bytes); ref != nil {
				dlEntry["media_ref"] = ref
			}
		} else {
			if outputIdx > 0 {
				dlEntry["image_index"] = outputIdx
			}
			if ref := buildImageMediaRef(jobID, itemID, outputIdx, dl.ContentSHA256, dl.ContentType, dl.Bytes, false, fromArchive); ref != nil {
				dlEntry["media_ref"] = ref
			}
			if probe := probeLocalImageFile(outFile); probe != nil {
				dlEntry["media_probe"] = probe
			}
		}
		return map[string]any{
			"job":      finalRaw,
			"download": dlEntry,
		}, nil
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("image job %s has no downloadable succeeded items", jobID)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create output directory %q: %w", outDir, err)
	}
	existing, readErr := os.ReadDir(outDir)
	if readErr != nil {
		return nil, fmt.Errorf("read output directory %q: %w", outDir, readErr)
	}
	used := make(map[string]struct{}, len(targets)+len(existing))
	for _, entry := range existing {
		used[strings.ToLower(entry.Name())] = struct{}{}
	}
	downloads := make([]map[string]any, 0, len(targets))
	for i, target := range targets {
		it := target.item
		base := sanitizeImageItemFilename(it.CustomID, i)
		if target.multiOutput {
			base = fmt.Sprintf("%s_%d", base, target.outputIndex)
		}
		ext := imageExtensionFromMeta(it.FileExtension, it.MimeType)
		dest, dl, fromArchive, dlErr := downloadSingleImageItemExclusiveVerified(ctx, api.c, jobID, it.CustomID, target.outputIndex, outDir, base, ext, used)
		if dlErr != nil {
			return nil, fmt.Errorf("download image item %q (index %d): %w", it.CustomID, target.outputIndex, dlErr)
		}
		entry := map[string]any{
			"job_id":         jobID,
			"item":           it.CustomID,
			"path":           dest,
			"bytes":          dl.Bytes,
			"content_type":   dl.ContentType,
			"content_sha256": dl.ContentSHA256,
		}
		if target.multiOutput || target.outputIndex > 0 {
			entry["image_index"] = target.outputIndex
		}
		if ref := buildImageMediaRef(jobID, it.CustomID, target.outputIndex, dl.ContentSHA256, dl.ContentType, dl.Bytes, false, fromArchive); ref != nil {
			entry["media_ref"] = ref
		}
		if probe := probeLocalImageFile(dest); probe != nil {
			entry["media_probe"] = probe
		}
		downloads = append(downloads, entry)
	}
	return map[string]any{
		"job":       finalRaw,
		"downloads": downloads,
	}, nil
}

// publishExclusiveFile moves src to dest without ever overwriting an existing
// file, even under concurrent CLI runs targeting the same directory.
func publishExclusiveFile(src, dest string) error {
	if err := os.Link(src, dest); err == nil {
		_ = os.Remove(src)
		return nil
	} else if errors.Is(err, os.ErrExist) {
		return err
	}
	// Fallback for filesystems that do not support hard links: O_CREATE|O_EXCL.
	dstFile, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	srcFile, err := os.Open(src)
	if err != nil {
		_ = dstFile.Close()
		_ = os.Remove(dest)
		return err
	}
	_, copyErr := io.Copy(dstFile, srcFile)
	_ = srcFile.Close()
	syncErr := dstFile.Sync()
	closeErr := dstFile.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(dest)
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	_ = os.Remove(src)
	return nil
}

func downloadSingleImageItemExclusive(ctx context.Context, c *client.Client, jobID, itemID, outDir, base, ext string, used map[string]struct{}) (string, int64, string, error) {
	dest, dl, _, err := downloadSingleImageItemExclusiveVerified(ctx, c, jobID, itemID, 0, outDir, base, ext, used)
	if err != nil {
		return "", 0, "", err
	}
	return dest, dl.Bytes, dl.ContentType, nil
}

func downloadSingleImageItemExclusiveVerified(ctx context.Context, c *client.Client, jobID, itemID string, imageIndex int, outDir, base, ext string, used map[string]struct{}) (string, client.DownloadResult, bool, error) {
	tmpFile, err := os.CreateTemp(outDir, ".ttapi-img-*")
	if err != nil {
		return "", client.DownloadResult{}, false, err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	dl, fromArchive, dlErr := downloadSingleImageItemVerified(ctx, c, jobID, itemID, imageIndex, tmpPath)
	if dlErr != nil {
		return "", client.DownloadResult{}, false, dlErr
	}
	for seq := 1; ; seq++ {
		filename := base + ext
		if seq > 1 {
			filename = fmt.Sprintf("%s_%d%s", base, seq, ext)
		}
		lower := strings.ToLower(filename)
		if _, taken := used[lower]; taken {
			continue
		}
		dest := filepath.Join(outDir, filename)
		if err := publishExclusiveFile(tmpPath, dest); err != nil {
			if errors.Is(err, os.ErrExist) {
				used[lower] = struct{}{}
				continue
			}
			return "", client.DownloadResult{}, false, err
		}
		used[lower] = struct{}{}
		return dest, dl, fromArchive, nil
	}
}

func inspectImageWaitFailure(ctx context.Context, api *apiHelper, jobID string, finalRaw json.RawMessage) error {
	var summary struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		ItemCount    int    `json:"item_count"`
		SuccessCount int    `json:"success_count"`
		FailCount    int    `json:"fail_count"`
		Error        *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(finalRaw, &summary); err != nil {
		return nil
	}
	if summary.ID != "" {
		jobID = summary.ID
	}
	st := strings.ToLower(strings.TrimSpace(summary.Status))
	noSuccessfulOutput := summary.SuccessCount == 0 && (summary.FailCount > 0 || summary.ItemCount > 0)
	isFailedStatus := st == "failed" || st == "cancelled" || st == "canceled" || st == "expired" || st == "output_deleted"
	if !isFailedStatus && !(st == "completed" && noSuccessfulOutput) {
		return nil
	}

	errCode := "IMAGE_GENERATION_FAILED"
	errMsg := fmt.Sprintf("image job %s finished with status %q (success=%d, failed=%d)", jobID, st, summary.SuccessCount, summary.FailCount)
	if summary.Error != nil {
		if c := strings.TrimSpace(summary.Error.Code); c != "" {
			errCode = c
		}
		if m := strings.TrimSpace(summary.Error.Message); m != "" {
			errMsg = m
		}
	}
	if (summary.Error == nil || strings.TrimSpace(summary.Error.Message) == "") && jobID != "" && api != nil {
		if itemsRaw, itemErr := api.doJSONGet(ctx, "/image/jobs/"+url.PathEscape(jobID)+"/items", nil); itemErr == nil {
			var itemsResp struct {
				Data []struct {
					CustomID string `json:"custom_id"`
					Status   string `json:"status"`
					Error    *struct {
						Code    string `json:"code"`
						Message string `json:"message"`
					} `json:"error"`
				} `json:"data"`
			}
			if json.Unmarshal(itemsRaw, &itemsResp) == nil {
				for _, it := range itemsResp.Data {
					if it.Error != nil && (strings.TrimSpace(it.Error.Code) != "" || strings.TrimSpace(it.Error.Message) != "") {
						if c := strings.TrimSpace(it.Error.Code); c != "" {
							errCode = c
						}
						if m := strings.TrimSpace(it.Error.Message); m != "" {
							errMsg = fmt.Sprintf("image job %s failed (%s: %s)", jobID, errCode, m)
						}
						break
					}
				}
			}
		}
	}
	return &client.APIError{
		Code:        errCode,
		Message:     errMsg,
		ResourceID:  jobID,
		RetryPolicy: "do_not_retry",
	}
}

func encodeLocalImageReference(path string) (string, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("read reference image %q: %w", path, err)
	}
	if len(raw) == 0 {
		return "", "", fmt.Errorf("reference image %q is empty", path)
	}
	if len(raw) > 10<<20 {
		return "", "", fmt.Errorf("reference image %q exceeds 10MB limit", path)
	}
	ct := http.DetectContentType(raw)
	if ct == "application/octet-stream" {
		if extMime := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); extMime != "" {
			ct = extMime
		}
	}
	switch ct {
	case "image/png", "image/jpeg", "image/webp":
		if err := validateDecodedImageBytes(raw, ct); err != nil {
			return "", "", fmt.Errorf("invalid reference image %q: %w", path, err)
		}
	default:
		return "", "", fmt.Errorf("unsupported reference image MIME %q for %q (allowed: PNG, JPEG, WebP)", ct, path)
	}
	return ct, base64.StdEncoding.EncodeToString(raw), nil
}

// --- Video quote / generate ---

func (a *App) cmdVideoWrite(ctx context.Context, api *apiHelper, subcmd string, args []string) (any, error) {
	switch subcmd {
	case "quote":
		return a.cmdVideoSubmit(ctx, api, subcmd, args, true)
	case "generate", "create":
		return a.cmdVideoSubmit(ctx, api, subcmd, args, false)
	default:
		return nil, fmt.Errorf("unknown video subcommand %q (run `ttapi video --help`)", subcmd)
	}
}

func (a *App) cmdVideoSubmit(ctx context.Context, api *apiHelper, subcmd string, args []string, forceDryRun bool) (any, error) {
	fs := flag.NewFlagSet("video "+subcmd, flag.ContinueOnError)
	cast := registerCharacterFlags(fs)
	filePath := fs.String("file", "", "VideoStudio JSON payload file")
	var first, last string
	for name, dst := range map[string]*string{"first-frame": &first, "last-frame": &last} {
		fs.Func(name, "Frame image file or public HTTP(S) URL (mixing with references depends on model capabilities)", func(value string) error {
			if *dst != "" || value == "" {
				return fmt.Errorf("--%s requires one nonempty image", name)
			}
			*dst = value
			return nil
		})
	}
	var refs []videoReference
	for _, name := range []string{"ref", "ref-image", "ref-audio", "ref-video", "ref-file"} {
		fs.Func(name, "Local file or public HTTP(S) URL (repeatable, in input order; --ref-file accepts PDF for muse-video)", func(path string) error {
			kind := strings.TrimPrefix(name, "ref-")
			if name == "ref" {
				kind = "image"
			}
			refs = append(refs, videoReference{kind, path})
			return nil
		})
	}
	model := fs.String("model", "", "Video model ID")
	prompt := fs.String("prompt", "", "Video prompt (optional for digital human models)")
	seconds := fs.Int("seconds", 0, "Optional target duration in seconds (digital human: 5-180s, auto-detected from audio when omitted)")
	size := fs.String("size", "", "Output size or ratio (Nova: 540p/720p/1080p; Aria: 1080p; Echo: original; Pulse/Aura: WxH)")
	cropMode := fs.String("crop-mode", "", "Optional digital human crop: avatar_square (square Pulse/Aura only) or none; omit for Echo/Nova/Aria")
	videoMode := fs.String("video-mode", "", "Optional Muse reference video mode: edit (edit @Video1 without continuing) or extend (continue from @Video1 tail frame)")
	var audioFlag optionalBoolFlag
	fs.Var(&audioFlag, "audio", "Optional audio toggle (--audio=true or --audio=false; omit to use model default)")
	var (
		requestID    = new(string)
		quoteID      = new(string)
		idempKey     = new(string)
		dryRun       = new(bool)
		wait         = new(bool)
		outPath      = new(string)
		pollInterval = new(time.Duration)
	)
	*pollInterval = 15 * time.Second
	if !forceDryRun {
		requestID = fs.String("request-id", "", "Explicit lowercase UUID request_id (auto-generated if omitted)")
		quoteID = fs.String("quote-id", "", "Explicit quote_id from prior quote (auto-fetched if omitted)")
		idempKey = fs.String("idempotency-key", "", "Explicit Idempotency-Key (auto-generated if omitted)")
		dryRun = fs.Bool("dry-run", false, "Quote only without creating a job or debiting balance")
		wait = fs.Bool("wait", false, "Poll until video job completes")
		outPath = fs.String("out", "", "Download completed video to this path (implies --wait)")
		pollInterval = fs.Duration("poll-interval", 15*time.Second, "Polling interval when --wait is enabled")
	}
	usageLine := fmt.Sprintf("ttapi video %s (--model ID [--prompt TEXT] [--seconds N] [--size WxH|RATIO|RESOLUTION] [--audio=false] | --file JSON)", subcmd)
	if h, shown, err := parseFlagSet(fs, args, usageLine); shown || err != nil {
		return h, err
	}

	isDryRun := forceDryRun || *dryRun
	if isDryRun && strings.TrimSpace(*outPath) != "" {
		return nil, errors.New("--out cannot be combined with --dry-run")
	}
	if strings.TrimSpace(*outPath) != "" {
		*wait = true
	}
	payload := map[string]any{}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected video argument %q", fs.Arg(0))
	}
	if strings.TrimSpace(*filePath) != "" {
		rawFile, err := readJSONFile(*filePath)
		if err != nil {
			return nil, err
		}
		if len(rawFile) > 24<<20 || !utf8.Valid(rawFile) {
			return nil, errors.New("video payload must be valid UTF-8 and at most 24 MiB")
		}
		if err := json.Unmarshal(rawFile, &payload); err != nil {
			return nil, fmt.Errorf("decode video payload file: %w", err)
		}
		if payload == nil {
			return nil, errors.New("video payload must be a JSON object")
		}
	} else {
		trimmedModel := strings.TrimSpace(*model)
		trimmedPrompt := strings.TrimSpace(*prompt)
		if trimmedModel == "" || (!isDigitalHumanCLIModel(trimmedModel) && trimmedPrompt == "") {
			return nil, errors.New("either --file <json> or both --model and --prompt are required (prompt is optional for echo, pulse, aura, nova or aria)")
		}
		payload["model"] = trimmedModel
		if trimmedPrompt != "" || !isDigitalHumanCLIModel(trimmedModel) {
			payload["prompt"] = trimmedPrompt
		}
		if *seconds < 0 {
			return nil, errors.New("--seconds cannot be negative")
		}
		if *seconds > 0 {
			payload["seconds"] = *seconds
		}
		if strings.TrimSpace(*size) != "" {
			payload["size"] = strings.TrimSpace(*size)
		}
	}
	if cm := strings.ToLower(strings.TrimSpace(*cropMode)); cm != "" {
		modelName, _ := payload["model"].(string)
		if !isDigitalHumanCLIModel(modelName) {
			return nil, errors.New("--crop-mode is only supported for digital human models (echo, pulse, aura, nova, aria)")
		}
		if cm != "avatar_square" && cm != "none" {
			return nil, errors.New("--crop-mode must be avatar_square or none")
		}
		if _, exists := payload["crop_mode"]; exists {
			return nil, errors.New("crop_mode already specified by --file")
		}
		payload["crop_mode"] = cm
	}
	if mode := strings.ToLower(strings.TrimSpace(*videoMode)); mode != "" {
		if _, exists := payload["video_mode"]; exists {
			return nil, errors.New("video_mode already specified by --file")
		}
		payload["video_mode"] = mode
	}
	if audioFlag.set {
		payload["audio"] = audioFlag.value
	}

	modelID, _ := payload["model"].(string)
	if canonical := canonicalDigitalHumanModel(modelID); canonical != modelID {
		modelID = canonical
		payload["model"] = canonical
	}
	cast.apply(payload)
	limits := api.videoLimits(ctx, modelID)
	if err := limits.validateDuration(payload, strings.TrimSpace(*filePath) != ""); err != nil {
		return nil, err
	}
	if err := limits.addVideoMedia(payload, first, last, refs); err != nil {
		return nil, err
	}
	request := func(path, key string, data map[string]any) (json.RawMessage, error) {
		body, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		if len(body) > 24<<20 {
			return nil, errors.New("video payload exceeds the 24 MiB Studio request limit")
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   path, IdempotencyKey: key, Body: body,
		})
		return raw, videoRequestError(err)
	}

	// Obtain quote_id automatically if not explicitly provided.
	resolvedQuoteID := strings.TrimSpace(*quoteID)
	if existing, ok := payload["quote_id"].(string); resolvedQuoteID == "" && ok {
		resolvedQuoteID = strings.TrimSpace(existing)
	}
	if isDryRun || resolvedQuoteID == "" {
		quotePayload, qErr := lightweightVideoQuotePayload(payload)
		if qErr != nil {
			return nil, qErr
		}
		quoteRaw, err := request("/video/jobs/quote", "", quotePayload)
		if isDryRun {
			return quoteRaw, err
		}
		if err != nil {
			var apiErr *client.APIError
			if errors.As(err, &apiErr) {
				return nil, apiErr
			}
			return nil, fmt.Errorf("fetch video quote before submit: %w", err)
		}
		var qResp struct {
			CharacterRevision string `json:"character_revision"`
			QuoteID           string `json:"quote_id"`
			PricingRevision   string `json:"pricing_revision"`
			DurationSeconds   int    `json:"duration_seconds"`
			Billing           *struct {
				Sufficient       *bool  `json:"sufficient"`
				InsufficientCode string `json:"insufficient_code"`
				Message          string `json:"message"`
			} `json:"billing"`
		}
		if err := json.Unmarshal(quoteRaw, &qResp); err != nil {
			return nil, fmt.Errorf("decode video quote: %w", err)
		}
		if _, ok := payload["character_revision"]; !ok && qResp.CharacterRevision != "" {
			payload["character_revision"] = qResp.CharacterRevision
		}
		if isDigitalHumanCLIModel(modelID) && qResp.DurationSeconds > 0 {
			if _, hasSec := payload["seconds"]; !hasSec {
				payload["seconds"] = qResp.DurationSeconds
			}
		}
		if qResp.Billing != nil && qResp.Billing.Sufficient != nil && !*qResp.Billing.Sufficient {
			code := strings.TrimSpace(qResp.Billing.InsufficientCode)
			if code == "" {
				code = "INSUFFICIENT_BALANCE"
			}
			status := http.StatusPaymentRequired
			if code == "TEAM_MODEL_FORBIDDEN" {
				status = http.StatusForbidden
			}
			msg := strings.TrimSpace(qResp.Billing.Message)
			if msg == "" {
				msg = "当前可用余额或额度不足，无法提交本次视频生成任务。"
			}
			return nil, &client.APIError{
				StatusCode:  status,
				Code:        code,
				Message:     msg,
				RetryPolicy: "do_not_retry",
			}
		}
		resolvedQuoteID = strings.TrimSpace(qResp.QuoteID)
		if resolvedQuoteID == "" {
			resolvedQuoteID = strings.TrimSpace(qResp.PricingRevision)
		}
		if resolvedQuoteID == "" {
			return nil, errors.New("video quote did not return a valid quote_id or pricing_revision")
		}
	}
	payload["quote_id"] = resolvedQuoteID

	resolvedReqID := strings.TrimSpace(*requestID)
	if existing, ok := payload["request_id"].(string); resolvedReqID == "" && ok {
		resolvedReqID = strings.TrimSpace(existing)
	}
	if resolvedReqID == "" {
		u, err := generateUUIDv4()
		if err != nil {
			return nil, err
		}
		resolvedReqID = u
	}
	payload["request_id"] = resolvedReqID

	key, err := ensureIdempotencyKey(*idempKey)
	if err != nil {
		return nil, err
	}
	raw, err := request("/video/jobs", key, payload)
	var pollJobID string
	if err != nil {
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) && (transientJobRead(err) || ctx.Err() != nil) {
			return nil, videoPollError(resolvedReqID)
		}
		if apiErr != nil && apiErr.RetryPolicy == "poll_only" && apiErr.ResourceID == "" {
			apiErr.ResourceID = resolvedReqID
			return nil, apiErr
		}
		if *wait && errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusConflict || apiErr.StatusCode == http.StatusServiceUnavailable) &&
			strings.EqualFold(strings.TrimSpace(apiErr.RetryPolicy), "poll_only") &&
			strings.TrimSpace(apiErr.ResourceID) != "" {
			pollJobID = strings.TrimSpace(apiErr.ResourceID)
			if a.Stderr != nil {
				_, _ = fmt.Fprintf(a.Stderr, "ttapi notice: submission returned %d poll_only; polling existing job %s without resubmitting\n", apiErr.StatusCode, pollJobID)
			}
		} else {
			return nil, err
		}
	}
	if pollJobID == "" {
		var receipt struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &receipt); err != nil || receipt.ID == "" {
			return nil, videoPollError(resolvedReqID)
		}
		pollJobID = receipt.ID
	}
	if !*wait {
		return raw, nil
	}
	if a.Stderr != nil {
		_, _ = fmt.Fprintf(a.Stderr, "ttapi video job_id=%s\n", pollJobID)
	}
	finalRaw, err := a.pollJobUntilTerminal(ctx, api, "/video/jobs/"+url.PathEscape(pollJobID), *pollInterval)
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) {
			apiErr.ResourceID, apiErr.RetryPolicy = pollJobID, "poll_only"
			return nil, apiErr
		}
		return nil, videoPollError(pollJobID)
	}
	if failErr := inspectVideoWaitFailure(pollJobID, finalRaw); failErr != nil {
		return nil, failErr
	}
	if strings.TrimSpace(*outPath) != "" {
		retryWait := 5 * time.Second
		if *pollInterval > 0 && *pollInterval < retryWait {
			retryWait = *pollInterval
		}
		dl, dlErr := a.downloadVideoContentWhenReadyVerified(ctx, api.c, pollJobID, *outPath, retryWait, 60)
		if dlErr != nil {
			return nil, dlErr
		}
		dlEntry := map[string]any{
			"path":           *outPath,
			"bytes":          dl.Bytes,
			"content_type":   dl.ContentType,
			"content_sha256": dl.ContentSHA256,
		}
		if ref := buildVideoMediaRef(pollJobID, dl.ContentSHA256, dl.ContentType, dl.Bytes, false); ref != nil {
			dlEntry["media_ref"] = ref
		}
		if probe := probeLocalMediaWithFFprobe(ctx, *outPath); probe != nil {
			dlEntry["media_probe"] = probe
		}
		return map[string]any{
			"job":           finalRaw,
			"download":      dlEntry,
			"request_id":    resolvedReqID,
			"pricing_quote": resolvedQuoteID,
		}, nil
	}
	return finalRaw, nil
}

func isVideoContentNotReady(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) &&
		apiErr.StatusCode == http.StatusConflict &&
		strings.EqualFold(strings.TrimSpace(apiErr.Code), "video_not_ready")
}

// downloadVideoContentWhenReady retries read-only video content downloads when a
// freshly completed job is still finalizing its COS archive (409 video_not_ready).
func (a *App) downloadVideoContentWhenReady(ctx context.Context, c *client.Client, jobID, outPath string, retryInterval time.Duration, maxAttempts int) (int64, string, error) {
	dl, err := a.downloadVideoContentWhenReadyVerified(ctx, c, jobID, outPath, retryInterval, maxAttempts)
	if err != nil {
		return 0, "", err
	}
	return dl.Bytes, dl.ContentType, nil
}

func (a *App) downloadVideoContentWhenReadyVerified(ctx context.Context, c *client.Client, jobID, outPath string, retryInterval time.Duration, maxAttempts int) (client.DownloadResult, error) {
	endpoint := "/video/jobs/" + url.PathEscape(jobID) + "/content"
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	pending := &client.APIError{StatusCode: 409, Code: "VIDEO_ARCHIVE_PENDING", ResourceID: jobID, RetryPolicy: "poll_only", Message: fmt.Sprintf("请勿重复生成，请运行 ttapi video download %s --out %q", jobID, outPath)}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if retryInterval <= 0 {
		retryInterval = 2 * time.Second
	}
	for attempt := 1; ; attempt++ {
		dl, err := c.DownloadAuthenticatedVerified(ctx, endpoint, nil, outPath)
		if err == nil {
			return dl, nil
		}
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && strings.EqualFold(apiErr.Code, "video_delivery_delayed") {
			return client.DownloadResult{}, videoDelayedError(jobID)
		}
		if !isVideoContentNotReady(err) && !transientJobRead(err) {
			if errors.As(err, &apiErr) {
				apiErr.ResourceID, apiErr.RetryPolicy = jobID, "poll_only"
				if apiErr.Code == "EXTERNAL_DOWNLOAD_FAILED" {
					apiErr.Message = "视频存储暂时无法下载"
				}
				apiErr.Message += "；" + pending.Message
				return client.DownloadResult{}, apiErr
			}
			return client.DownloadResult{}, &client.APIError{Code: "VIDEO_DOWNLOAD_FAILED", ResourceID: jobID, RetryPolicy: "poll_only", Message: "视频下载失败，请检查网络与输出路径；" + pending.Message}
		}
		if a.Stderr != nil && isVideoContentNotReady(err) {
			_, _ = fmt.Fprintf(a.Stderr, "视频 %s 正在归档，请勿重复生成（%d/%d）\n", jobID, attempt, maxAttempts)
		}
		if attempt >= maxAttempts {
			return client.DownloadResult{}, pending
		}
		delay := min(retryInterval*time.Duration(attempt), 5*time.Second)
		if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
			delay = time.Duration(min(apiErr.RetryAfter, 300)) * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return client.DownloadResult{}, pending
		case <-timer.C:
		}
	}
}

func transientJobRead(err error) bool {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == 408 || apiErr.StatusCode == 429 || apiErr.StatusCode >= 500
	}
	var transport *url.Error
	return errors.As(err, &transport) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded)
}

func videoDelayedError(id string) *client.APIError {
	return &client.APIError{StatusCode: 409, Code: "video_delivery_delayed", ResourceID: id, RetryPolicy: "poll_only", RetryAfter: 300, Message: fmt.Sprintf("视频已生成，费用冻结中，尚未扣款。切勿重新生成。请稍后运行 ttapi video get %s 或 ttapi video download %s --out <path>", id, id)}
}

func videoPollError(id string) *client.APIError {
	return &client.APIError{StatusCode: 409, Code: "VIDEO_JOB_UNCERTAIN", ResourceID: id, RetryPolicy: "poll_only", Message: fmt.Sprintf("任务状态待核对，请勿重复生成，请运行 ttapi video get %s --json", id)}
}

func inspectVideoWaitFailure(jobID string, finalRaw json.RawMessage) error {
	var summary struct {
		ID            string `json:"id"`
		Status        string `json:"status"`
		State         string `json:"state"`
		BillingReview bool   `json:"billing_review"`
		Error         *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		ErrorMessage string `json:"error_message"`
	}
	if err := json.Unmarshal(finalRaw, &summary); err != nil {
		return fmt.Errorf("invalid video job response for %s: %w", jobID, err)
	}
	if summary.ID != "" {
		jobID = summary.ID
	}
	st := strings.ToLower(firstNonEmpty(summary.Status, summary.State))
	switch st {
	case "completed", "succeeded":
		if summary.BillingReview {
			return videoBillingReviewError(jobID)
		}
		return nil
	case "uncertain", "review":
		return &client.APIError{
			StatusCode:  http.StatusConflict,
			Code:        "VIDEO_JOB_UNCERTAIN",
			Message:     fmt.Sprintf("video job %s is %s (billing_review=%v); do not resubmit, check status later with `ttapi video get %s --json`", jobID, st, summary.BillingReview, jobID),
			ResourceID:  jobID,
			RetryPolicy: "poll_only",
		}
	default:
		code := "VIDEO_GENERATION_FAILED"
		msg := fmt.Sprintf("video job %s ended with status %q", jobID, st)
		if summary.Error != nil {
			if c := strings.TrimSpace(summary.Error.Code); c != "" {
				code = c
			}
			if m := strings.TrimSpace(summary.Error.Message); m != "" {
				msg = m
			}
		} else if m := strings.TrimSpace(summary.ErrorMessage); m != "" {
			msg = m
		}
		return &client.APIError{
			Code:        code,
			Message:     msg,
			ResourceID:  jobID,
			RetryPolicy: "do_not_retry",
		}
	}
}

func videoBillingReviewError(jobID string) *client.APIError {
	err := videoPollError(jobID)
	err.Message = "视频结算待核对（billing_review=true）；" + err.Message
	return err
}

func (a *App) pollJobUntilTerminal(ctx context.Context, api *apiHelper, path string, interval time.Duration) (json.RawMessage, error) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	failures := 0
	for {
		raw, err := api.doJSONGet(ctx, path, nil)
		if err != nil {
			if !strings.HasPrefix(path, "/video/jobs/") || ctx.Err() != nil || !transientJobRead(err) || failures >= 5 {
				return nil, err
			}
			failures++
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(min(interval<<(failures-1), 15*time.Second)):
				continue
			}
		}
		failures = 0
		var state struct {
			Phase         string `json:"phase"`
			ReviewReason  string `json:"review_reason"`
			Status        string `json:"status"`
			State         string `json:"state"`
			BillingReview bool   `json:"billing_review"`
		}
		if err := json.Unmarshal(raw, &state); err != nil {
			return nil, fmt.Errorf("invalid job status JSON from %s: %w", path, err)
		}
		st := strings.ToLower(firstNonEmpty(state.Status, state.State))
		if strings.HasPrefix(path, "/video/jobs/") && (state.Phase == "delivery_delayed" || state.ReviewReason == "archive_stalled" || st == "archive_stalled") {
			id, _ := url.PathUnescape(strings.TrimPrefix(path, "/video/jobs/"))
			return nil, videoDelayedError(id)
		}
		if state.BillingReview && strings.HasPrefix(path, "/video/jobs/") && (st == "completed" || st == "succeeded") {
			id, _ := url.PathUnescape(strings.TrimPrefix(path, "/video/jobs/"))
			return nil, videoBillingReviewError(id)
		}
		switch st {
		case "completed", "succeeded", "failed", "cancelled", "canceled", "expired", "review", "uncertain", "output_deleted":
			return raw, nil
		case "":
			return nil, fmt.Errorf("missing job status in response from %s", path)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
