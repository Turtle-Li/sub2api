package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

const bgmAssetsPath = "/canvases/audio/assets/"

type bgmAssetResult struct {
	ID           string            `json:"id"`
	Status       string            `json:"status"`
	Kind         string            `json:"kind"`
	ErrorMessage string            `json:"error_message"`
	DurationMS   int               `json:"duration_ms"`
	MediaRef     *cliMediaAssetRef `json:"media_ref,omitempty"`
	Metadata     struct {
		EnergyCurve    []float64 `json:"energy_curve"`
		SiblingAssetID string    `json:"sibling_asset_id"`
		BGMMode        string    `json:"bgm_mode"`
		TakeLabel      string    `json:"take_label"`
	} `json:"metadata"`
}

func (a bgmAssetResult) submitResult(raw json.RawMessage, key string) map[string]any {
	result := map[string]any{"asset": raw, "asset_id": a.ID, "idempotency_key": key}
	if a.Metadata.BGMMode == "custom_dual" && a.Metadata.SiblingAssetID != "" {
		result["sibling_asset_id"] = a.Metadata.SiblingAssetID
	}
	return result
}

func (a *App) cmdBGM(ctx context.Context, profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: bgmHelpText}, nil
	}
	if len(args) == 0 {
		return nil, errors.New("usage: ttapi bgm <catalog|quote|generate|get|download>")
	}
	api := a.api(profile)
	switch args[0] {
	case "catalog":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi bgm catalog [--json]\n\nList available BGM models, preset tags, TTS models, and system voices.\n"}, nil
		}
		if len(args) != 1 {
			return nil, errors.New("usage: ttapi bgm catalog")
		}
		return api.doJSONGet(ctx, "/canvases/audio/catalog", nil)
	case "quote", "generate":
		return a.cmdBGMSubmit(ctx, api, args[0], args[1:])
	case "get":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi bgm get <asset_id> [--json]\n\nGet BGM asset generation status and energy curve analysis.\n"}, nil
		}
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi bgm get <asset_id>")
		}
		return api.doJSONGet(ctx, bgmAssetsPath+url.PathEscape(args[1]), nil)
	case "download":
		if hasLeadingHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi bgm download <asset_id> --out <file> [--json]\n\nFlags:\n  -out string\n    \tLocal output file\n"}, nil
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: ttapi bgm download <asset_id> --out <file>")
		}
		out, err := a.canvasDownload(ctx, api, "bgm download", bgmAssetsPath+url.PathEscape(args[1])+"/content", args[2:])
		if err != nil {
			return nil, err
		}
		if m, ok := out.(map[string]any); ok {
			p, _ := m["path"].(string)
			sha, _ := m["content_sha256"].(string)
			ct, _ := m["content_type"].(string)
			sz, _ := m["bytes"].(int64)
			m["asset_id"] = args[1]
			if ref := buildAudioAssetMediaRef(args[1], sha, ct, sz); ref != nil {
				m["media_ref"] = ref
			}
			if probe := probeLocalAudioFile(ctx, p); probe != nil {
				m["media_probe"] = probe
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unknown bgm subcommand %q (run `ttapi bgm --help`)", args[0])
	}
}

func (a *App) cmdBGMSubmit(ctx context.Context, api *apiHelper, sub string, args []string) (any, error) {
	isQuote := sub == "quote"
	f := flag.NewFlagSet("bgm "+sub, flag.ContinueOnError)
	model := f.String("model", "", "BGM model from the catalog (defaults to latest live catalog model)")
	tag := f.String("preset-tag", "", "Curated scene preset")
	prompt := f.String("prompt", "", "Custom music direction")
	mode := f.String("mode", "auto", "auto, preset_pool (standard instrumental presets only), or custom_dual (A/B)")
	mood := f.String("mood", "", "Mood hint")
	duration := f.Int("duration-sec", 0, "Requested music duration in seconds")
	instrumental := f.Bool("instrumental", true, "Instrumental music (use --instrumental=false for vocals)")
	lyrics := f.String("lyrics", "", "Optional lyrics when requesting vocals")
	gender := f.String("vocal-gender", "", "Vocal preference: m or f (omit for automatic selection)")
	board := f.String("board-id", "", "Associate an owned canvas")
	title := f.String("title", "", "Asset title")
	var (
		dry      = new(bool)
		wait     = new(bool)
		interval = new(time.Duration)
		out      = new(string)
		keyFlag  = new(string)
	)
	*interval = 5 * time.Second
	if !isQuote {
		dry = f.Bool("dry-run", false, "Get a quote without submitting")
		wait = f.Bool("wait", false, "Wait for a completed asset")
		interval = f.Duration("poll-interval", 5*time.Second, "Status poll interval")
		out = f.String("out", "", "Download the completed first take to this path (implies --wait)")
		keyFlag = f.String("idempotency-key", "", "Reuse the same key for retries of the same request")
	}
	usageLine := fmt.Sprintf("ttapi bgm %s (--preset-tag TAG | --prompt TEXT | --instrumental=false --lyrics TEXT) [--vocal-gender m|f] [--model ID] [--mode auto|preset_pool|custom_dual]", sub)
	if h, shown, err := parseFlagSet(f, args, usageLine); shown || err != nil {
		return h, err
	}
	if (isQuote || *dry) && strings.TrimSpace(*out) != "" {
		return nil, errors.New("--out cannot be combined with --dry-run")
	}
	vocalGender := strings.ToLower(strings.TrimSpace(*gender))
	if vocalGender != "" && vocalGender != "m" && vocalGender != "f" {
		return nil, errors.New("invalid --vocal-gender: use m or f, or omit it")
	}
	lyricsOnly := !*instrumental && strings.TrimSpace(*lyrics) != ""
	if f.NArg() != 0 || (strings.TrimSpace(*tag) == "" && strings.TrimSpace(*prompt) == "" && !lyricsOnly) {
		return nil, errors.New("provide --preset-tag, --prompt, or --instrumental=false with --lyrics")
	}
	switch *mode {
	case "auto", "preset_pool", "custom_dual":
	default:
		return nil, errors.New("invalid --mode")
	}
	if *interval <= 0 || *duration < 0 || *duration > 360 {
		return nil, errors.New("invalid poll interval or requested duration")
	}
	payload := map[string]any{"preset_tag": *tag, "prompt": *prompt, "mode": *mode, "mood": *mood, "duration_sec": *duration, "instrumental": *instrumental, "lyrics": *lyrics, "vocal_gender": vocalGender, "board_id": *board, "title": *title}
	if m := strings.TrimSpace(*model); m != "" {
		payload["model"] = m
	}
	body, _ := json.Marshal(payload)
	opts := client.RequestOptions{Method: http.MethodPost, Path: "/audio/bgm", Body: body}
	if isQuote || *dry {
		opts.Path += "/quote"
		raw, _, err := api.doJSON(ctx, opts)
		return raw, err
	}
	key, err := ensureIdempotencyKey(*keyFlag)
	if err != nil {
		return nil, err
	}
	opts.IdempotencyKey = key
	raw, _, err := api.doJSON(ctx, opts)
	if err != nil {
		return nil, err
	}
	var asset bgmAssetResult
	if json.Unmarshal(raw, &asset) != nil || asset.ID == "" {
		return nil, errors.New("BGM submission returned no asset id")
	}
	if !*wait && *out == "" {
		return asset.submitResult(raw, key), nil
	}
	assetPath := bgmAssetsPath + url.PathEscape(asset.ID)
	waitCtx, cancel := context.WithTimeout(ctx, 22*time.Minute)
	defer cancel()
	for asset.Status != "completed" && asset.Status != "failed" {
		timer := time.NewTimer(*interval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return nil, fmt.Errorf("waiting for BGM asset %s (use bgm get): %w", asset.ID, waitCtx.Err())
		case <-timer.C:
		}
		raw, err = api.doJSONGet(waitCtx, assetPath, nil)
		if err != nil {
			return nil, fmt.Errorf("poll BGM asset %s: %w", asset.ID, err)
		}
		var next bgmAssetResult
		if json.Unmarshal(raw, &next) != nil || next.ID != asset.ID {
			return nil, fmt.Errorf("invalid response for BGM asset %s", asset.ID)
		}
		asset = next
	}
	if asset.Status == "failed" {
		return nil, fmt.Errorf("BGM asset %s failed: %s", asset.ID, asset.ErrorMessage)
	}
	result := asset.submitResult(raw, key)
	if *out != "" {
		dl, err := api.c.DownloadAuthenticatedVerified(ctx, assetPath+"/content", nil, *out)
		if err != nil {
			return nil, fmt.Errorf("download completed BGM asset %s: %w", asset.ID, err)
		}
		result["path"] = *out
		result["bytes"] = dl.Bytes
		result["content_type"] = dl.ContentType
		result["content_sha256"] = dl.ContentSHA256
		if ref := mergeAudioAssetMediaRef(asset.MediaRef, asset.ID, dl.ContentSHA256, dl.ContentType, dl.Bytes); ref != nil {
			result["media_ref"] = ref
		}
		if probe := probeLocalAudioFile(ctx, *out); probe != nil {
			result["media_probe"] = probe
		}
	}
	return result, nil
}
