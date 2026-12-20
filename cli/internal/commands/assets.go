package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func (a *App) cmdAssets(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 || isHelpArg(args[0]) {
		return helpOutput{text: `Usage:
  ttapi assets list [--type TYPE] [--scope all|personal|team|team_shared] [--q TEXT] [--limit N] [--json]
  ttapi assets get <asset_id> [--json]
  ttapi assets resolve <asset_id> [--slot SLOT] [--ttl SECONDS] [--json]
  ttapi assets ephemeral [--kind image|video|tts|bgm] [--limit N] [--json]
  ttapi assets promote (--from-image JOB_ID [--item CUSTOM_ID] [--index N] | --from-video JOB_ID | --from-audio ASSET_ID) [flags]
  ttapi assets create --type TYPE --name NAME [--file PATH --slot SLOT] [--scope personal|team] [--team-id ID] [--json]
  ttapi assets upload <asset_id> --slot SLOT --file PATH [--title TEXT] [--json]
  ttapi assets delete <asset_id> [--json]

Manage personal, team-owned, and member-shared persistent digital assets
(voices, character turnarounds, digital human plates, saved reference media, and audio).
Persistent assets never expire with the 7/14-day temporary cloud cleanup, but are subject to a
strict per-tier count cap. Use --asset <existing_id> with 'promote' or 'upload' to attach multiple
views (e.g. front/side/back) onto one asset without consuming extra persistent count slots.
Pass returned asset_uri (e.g. asset://da_dh_xxx#plate_video) directly into
ttapi image/video --ref / --ref-image / --ref-video without re-uploading.
`}, nil
	}
	api := a.api(profile)
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("assets list", flag.ContinueOnError)
		assetType := fs.String("type", "", "Filter by type: voice|character_turnaround|digital_human_plate|audio_asset|reference_media")
		scope := fs.String("scope", "all", "Filter by access scope: all|personal|team|team_shared")
		q := fs.String("q", "", "Search by name, description, or ID")
		limit := fs.Int("limit", 50, "Max items to return (1-200)")
		if h, shown, err := parseFlagSet(fs, args[1:], "ttapi assets list [--type TYPE] [--scope all|personal|team|team_shared] [--q TEXT] [--limit N] [--json]"); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		params := url.Values{}
		if v := strings.TrimSpace(*assetType); v != "" {
			params.Set("type", v)
		}
		if v := strings.ToLower(strings.TrimSpace(*scope)); v != "" && v != "all" {
			if v != "personal" && v != "team" && v != "team_shared" {
				return nil, fmt.Errorf("invalid --scope %q (must be all, personal, team, or team_shared)", *scope)
			}
			params.Set("scope", v)
		}
		if v := strings.TrimSpace(*q); v != "" {
			params.Set("q", v)
		}
		if *limit > 0 {
			params.Set("limit", strconv.Itoa(*limit))
		}
		return api.doJSONGet(ctx, "/assets", params)

	case "ephemeral":
		fs := flag.NewFlagSet("assets ephemeral", flag.ContinueOnError)
		kind := fs.String("kind", "", "Filter by kind: image|video|tts|bgm")
		limit := fs.Int("limit", 40, "Max items to return (1-200)")
		if h, shown, err := parseFlagSet(fs, args[1:], "ttapi assets ephemeral [--kind image|video|tts|bgm] [--limit N] [--json]"); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		params := url.Values{}
		if v := strings.ToLower(strings.TrimSpace(*kind)); v != "" && v != "all" {
			switch v {
			case "image", "video", "tts", "bgm", "audio":
				params.Set("kind", v)
			default:
				return nil, fmt.Errorf("invalid --kind %q (must be image, video, tts, or bgm)", *kind)
			}
		}
		if *limit > 0 {
			params.Set("limit", strconv.Itoa(*limit))
		}
		return api.doJSONGet(ctx, "/assets/ephemeral", params)

	case "get":
		fs := flag.NewFlagSet("assets get", flag.ContinueOnError)
		if hasLeadingHelpArg(args[1:]) {
			return formatFlagHelp(fs, "ttapi assets get <asset_id> [--json]"), nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi assets get <asset_id>")
		}
		assetID := strings.TrimSpace(args[1])
		if h, shown, err := parseFlagSet(fs, args[2:], "ttapi assets get <asset_id> [--json]"); shown || err != nil {
			return h, err
		}
		return api.doJSONGet(ctx, "/assets/"+url.PathEscape(assetID), nil)

	case "resolve":
		fs := flag.NewFlagSet("assets resolve", flag.ContinueOnError)
		slot := fs.String("slot", "", "Optional slot name (e.g. plate_video, front, reference_image)")
		ttl := fs.Int("ttl", 300, "Signed URL TTL in seconds (capped at 900)")
		if hasLeadingHelpArg(args[1:]) {
			return formatFlagHelp(fs, "ttapi assets resolve <asset_id> [--slot SLOT] [--ttl SECONDS] [--json]"), nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi assets resolve <asset_id> [--slot SLOT] [--ttl SECONDS]")
		}
		assetID := strings.TrimSpace(args[1])
		if h, shown, err := parseFlagSet(fs, args[2:], "ttapi assets resolve <asset_id> [--slot SLOT] [--ttl SECONDS] [--json]"); shown || err != nil {
			return h, err
		}
		body, _ := json.Marshal(map[string]any{
			"slot":        strings.TrimSpace(*slot),
			"ttl_seconds": *ttl,
		})
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/assets/" + url.PathEscape(assetID) + "/resolve",
			Body:   body,
		})
		return raw, err

	case "promote":
		fs := flag.NewFlagSet("assets promote", flag.ContinueOnError)
		fromImage := fs.String("from-image", "", "Temporary image job ID (batch_id) to save permanently")
		itemID := fs.String("item", "", "Optional image item custom_id within --from-image (defaults to first successful item)")
		imageIndex := fs.Int("index", 0, "Optional output image index within --from-image item (default 0)")
		fromVideo := fs.String("from-video", "", "Temporary video job ID to save permanently")
		fromAudio := fs.String("from-audio", "", "Temporary TTS/BGM audio asset ID to save permanently")
		existingAsset := fs.String("asset", "", "Optional existing persistent asset_id to append a new slot (saves persistent count quota)")
		assetType := fs.String("type", "", "Target persistent type: character_turnaround|digital_human_plate|audio_asset|reference_media")
		slot := fs.String("slot", "", "Optional target slot (e.g. front, side, back, plate_video, portrait_image, reference_image, reference_video, audio_file)")
		name := fs.String("name", "", "Name for the persistent asset (or slot title when using --asset)")
		description := fs.String("description", "", "Optional description")
		tagsCSV := fs.String("tags", "", "Optional comma-separated tags")
		scope := fs.String("scope", "personal", "Target space when creating a new asset: personal|team")
		teamID := fs.Int64("team-id", 0, "Target team ID (required when --scope team)")
		usage := "ttapi assets promote (--from-image JOB_ID [--item CUSTOM_ID] [--index N] | --from-video JOB_ID | --from-audio ASSET_ID) [--asset EXISTING_ID] [--type TYPE] [--slot SLOT] [--name NAME] [--scope personal|team] [--team-id ID] [--json]"
		if h, shown, err := parseFlagSet(fs, args[1:], usage); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		sourceKind, sourceID := "", ""
		sources := 0
		if v := strings.TrimSpace(*fromImage); v != "" {
			sourceKind, sourceID = "batch_image", v
			sources++
		}
		if v := strings.TrimSpace(*fromVideo); v != "" {
			sourceKind, sourceID = "video_studio", v
			sources++
		}
		if v := strings.TrimSpace(*fromAudio); v != "" {
			sourceKind, sourceID = "canvas_audio", v
			sources++
		}
		if sources != 1 {
			return nil, errors.New("specify exactly one source: --from-image <job_id>, --from-video <job_id>, or --from-audio <asset_id>")
		}
		cleanScope := strings.ToLower(strings.TrimSpace(*scope))
		if cleanScope == "" {
			cleanScope = "personal"
		}
		if cleanScope != "personal" && cleanScope != "team" {
			return nil, fmt.Errorf("invalid --scope %q (must be personal or team)", *scope)
		}
		if cleanScope == "team" && strings.TrimSpace(*existingAsset) == "" && *teamID <= 0 {
			return nil, errors.New("--team-id is required when --scope team")
		}
		payload := map[string]any{
			"source_kind":       sourceKind,
			"source_id":         sourceID,
			"item_id":           strings.TrimSpace(*itemID),
			"image_index":       *imageIndex,
			"target_asset_id":   strings.TrimSpace(*existingAsset),
			"target_asset_type": strings.ToLower(strings.TrimSpace(*assetType)),
			"slot":              strings.ToLower(strings.TrimSpace(*slot)),
			"name":              strings.TrimSpace(*name),
			"description":       strings.TrimSpace(*description),
			"tags":              splitCSVTags(*tagsCSV),
			"target_space":      cleanScope,
			"team_id":           *teamID,
		}
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/assets/ephemeral/promote",
			Body:   body,
		})
		return raw, err

	case "create":
		fs := flag.NewFlagSet("assets create", flag.ContinueOnError)
		assetType := fs.String("type", "", "Persistent asset type: character_turnaround|digital_human_plate|audio_asset|reference_media")
		name := fs.String("name", "", "Asset display name (required)")
		description := fs.String("description", "", "Optional description")
		tagsCSV := fs.String("tags", "", "Optional comma-separated tags")
		scope := fs.String("scope", "personal", "Target space: personal|team")
		teamID := fs.Int64("team-id", 0, "Target team ID (required when --scope team)")
		filePath := fs.String("file", "", "Optional local file to upload immediately into --slot")
		slot := fs.String("slot", "", "Slot name when --file is provided (e.g. front, plate_video, portrait_image, reference_image, audio_file)")
		usage := "ttapi assets create --type TYPE --name NAME [--description TEXT] [--tags t1,t2] [--scope personal|team] [--team-id ID] [--file PATH --slot SLOT] [--json]"
		if h, shown, err := parseFlagSet(fs, args[1:], usage); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		cleanType := strings.ToLower(strings.TrimSpace(*assetType))
		if cleanType == "" || strings.TrimSpace(*name) == "" {
			return nil, errors.New("--type and --name are required")
		}
		cleanScope := strings.ToLower(strings.TrimSpace(*scope))
		if cleanScope == "" {
			cleanScope = "personal"
		}
		if cleanScope != "personal" && cleanScope != "team" {
			return nil, fmt.Errorf("invalid --scope %q (must be personal or team)", *scope)
		}
		if cleanScope == "team" && *teamID <= 0 {
			return nil, errors.New("--team-id is required when --scope team")
		}
		cleanFile := strings.TrimSpace(*filePath)
		cleanSlot := strings.ToLower(strings.TrimSpace(*slot))
		if cleanFile != "" && cleanSlot == "" {
			cleanSlot = defaultSlotForCLIAssetType(cleanType)
		}
		body, _ := json.Marshal(map[string]any{
			"scope":       cleanScope,
			"team_id":     *teamID,
			"asset_type":  cleanType,
			"name":        strings.TrimSpace(*name),
			"description": strings.TrimSpace(*description),
			"tags":        splitCSVTags(*tagsCSV),
		})
		createdRaw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/assets",
			Body:   body,
		})
		if err != nil || cleanFile == "" {
			return createdRaw, err
		}
		var created struct {
			AssetID string `json:"asset_id"`
			ID      string `json:"id"`
		}
		_ = json.Unmarshal(createdRaw, &created)
		publicID := firstNonEmpty(created.AssetID, created.ID)
		if publicID == "" {
			return createdRaw, nil
		}
		if _, upErr := uploadDigitalAssetFile(ctx, api, publicID, cleanSlot, cleanFile, strings.TrimSpace(*name)); upErr != nil {
			return nil, fmt.Errorf("asset %s created, but file upload failed: %w", publicID, upErr)
		}
		return api.doJSONGet(ctx, "/assets/"+url.PathEscape(publicID), nil)

	case "upload":
		fs := flag.NewFlagSet("assets upload", flag.ContinueOnError)
		slot := fs.String("slot", "", "Target slot name (required, e.g. front, side, back, plate_video, portrait_image, reference_image, audio_file)")
		filePath := fs.String("file", "", "Local media file path (required)")
		title := fs.String("title", "", "Optional display title for this file slot")
		usage := "ttapi assets upload <asset_id> --slot SLOT --file PATH [--title TEXT] [--json]"
		if hasLeadingHelpArg(args[1:]) {
			return formatFlagHelp(fs, usage), nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: " + usage)
		}
		assetID := strings.TrimSpace(args[1])
		if h, shown, err := parseFlagSet(fs, args[2:], usage); shown || err != nil {
			return h, err
		}
		if strings.TrimSpace(*slot) == "" || strings.TrimSpace(*filePath) == "" {
			return nil, errors.New("--slot and --file are required")
		}
		return uploadDigitalAssetFile(ctx, api, assetID, strings.ToLower(strings.TrimSpace(*slot)), strings.TrimSpace(*filePath), strings.TrimSpace(*title))

	case "delete":
		fs := flag.NewFlagSet("assets delete", flag.ContinueOnError)
		usage := "ttapi assets delete <asset_id> [--json]"
		if hasLeadingHelpArg(args[1:]) {
			return formatFlagHelp(fs, usage), nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: " + usage)
		}
		assetID := strings.TrimSpace(args[1])
		if h, shown, err := parseFlagSet(fs, args[2:], usage); shown || err != nil {
			return h, err
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodDelete,
			Path:   "/assets/" + url.PathEscape(assetID),
		})
		return raw, err

	default:
		return nil, fmt.Errorf("unknown assets subcommand %q (expected: list, get, resolve, ephemeral, promote, create, upload, delete)", args[0])
	}
}

func uploadDigitalAssetFile(ctx context.Context, api *apiHelper, assetID, slot, filePath, title string) (json.RawMessage, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open asset file %q: %w", filePath, err)
	}
	defer func() { _ = f.Close() }()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("slot", slot); err != nil {
		return nil, err
	}
	if title != "" {
		if err := mw.WriteField("title", title); err != nil {
			return nil, err
		}
	}
	part, err := mw.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, f); err != nil {
		return nil, fmt.Errorf("read asset file %q: %w", filePath, err)
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	raw, _, err := api.doJSON(ctx, client.RequestOptions{
		Method:      http.MethodPost,
		Path:        "/assets/" + url.PathEscape(assetID) + "/items",
		Body:        buf.Bytes(),
		ContentType: mw.FormDataContentType(),
	})
	return raw, err
}

func splitCSVTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func defaultSlotForCLIAssetType(assetType string) string {
	switch assetType {
	case "character_turnaround":
		return "front"
	case "digital_human_plate":
		return "plate_video"
	case "audio_asset":
		return "audio_file"
	default:
		return "reference_image"
	}
}
