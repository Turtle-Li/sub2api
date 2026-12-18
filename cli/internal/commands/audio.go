package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func (a *App) cmdTTS(ctx context.Context, profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: ttsHelpText}, nil
	}
	if len(args) == 0 {
		return nil, errors.New("usage: ttapi tts <voices|quote|generate> [flags]")
	}
	api := a.api(profile)
	switch args[0] {
	case "voices":
		return a.cmdTTSVoices(ctx, api, args[1:])
	case "quote":
		return a.cmdTTSSubmit(ctx, api, args[1:], true)
	case "generate":
		return a.cmdTTSSubmit(ctx, api, args[1:], false)
	default:
		return nil, fmt.Errorf("unknown tts subcommand %q (run `ttapi tts --help`)", args[0])
	}
}

func (a *App) cmdTTSVoices(ctx context.Context, api *apiHelper, args []string) (any, error) {
	fs := flag.NewFlagSet("tts voices", flag.ContinueOnError)
	if h, shown, err := parseFlagSet(fs, args, "ttapi tts voices [--json]",
		"Lists built-in system voices and your enrolled custom voices."); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected tts voices argument %q", fs.Arg(0))
	}

	rawCaps, err := api.doJSONGet(ctx, "/capabilities", url.Values{"module": {"audio_tts"}})
	if err != nil {
		return nil, err
	}
	var caps struct {
		Modules struct {
			AudioTTS struct {
				DefaultModel      string            `json:"default_model"`
				SystemVoices      json.RawMessage   `json:"system_voices"`
				Models            json.RawMessage   `json:"models"`
				CharCountingRules map[string]string `json:"char_counting_rules"`
			} `json:"audio_tts"`
		} `json:"modules"`
	}
	_ = json.Unmarshal(rawCaps, &caps)

	systemVoices := any([]any{})
	if len(caps.Modules.AudioTTS.SystemVoices) > 0 && string(caps.Modules.AudioTTS.SystemVoices) != "null" {
		systemVoices = caps.Modules.AudioTTS.SystemVoices
	}
	models := any([]any{})
	if len(caps.Modules.AudioTTS.Models) > 0 && string(caps.Modules.AudioTTS.Models) != "null" {
		models = caps.Modules.AudioTTS.Models
	}

	// Best-effort fetch of custom voices (do not fail system voice listing if voice:read scope is absent).
	customVoices := any([]any{})
	customNote := ""
	if rawVoices, vErr := api.doJSONGet(ctx, "/voices", nil); vErr == nil && len(rawVoices) > 0 {
		var wrapper struct {
			Items json.RawMessage `json:"items"`
		}
		if json.Unmarshal(rawVoices, &wrapper) == nil && len(wrapper.Items) > 0 && string(wrapper.Items) != "null" {
			customVoices = wrapper.Items
		} else {
			customVoices = rawVoices
		}
	} else if vErr != nil {
		customNote = vErr.Error()
	}

	out := map[string]any{
		"default_model": caps.Modules.AudioTTS.DefaultModel,
		"system_voices": systemVoices,
		"custom_voices": customVoices,
		"models":        models,
	}
	if len(caps.Modules.AudioTTS.CharCountingRules) > 0 {
		out["char_counting_rules"] = caps.Modules.AudioTTS.CharCountingRules
	}
	if customNote != "" {
		out["custom_voices_note"] = customNote
	}
	return out, nil
}

func (a *App) cmdTTSSubmit(ctx context.Context, api *apiHelper, args []string, forceDryRun bool) (any, error) {
	sub := "generate"
	if forceDryRun {
		sub = "quote"
	}
	fs := flag.NewFlagSet("tts "+sub, flag.ContinueOnError)
	model := fs.String("model", "", "TTS model ID (e.g. qwen-audio-3.1-tts-plus)")
	text := fs.String("text", "", "Spoken text input")
	textFile := fs.String("text-file", "", "Optional UTF-8 file containing spoken text")
	voice := fs.String("voice", "", "Built-in voice name (e.g. Cherry, alloy) or enrolled custom voice_id")
	format := fs.String("format", "", "Optional audio format (e.g. mp3, wav)")
	speed := fs.Float64("speed", 0, "Optional speech speed multiplier")
	instructions := fs.String("instructions", "", "Optional style/delivery instructions")
	var (
		outPath  = new(string)
		boardID  = new(string)
		title    = new(string)
		dryRun   = new(bool)
		idempKey = new(string)
	)
	if !forceDryRun {
		outPath = fs.String("out", "", "Output audio file path (required for non-dry-run)")
		boardID = fs.String("board-id", "", "Optional owned canvas ID to save this speech directly as a canvas audio asset")
		title = fs.String("title", "", "Optional canvas audio asset title when --board-id is set")
		dryRun = fs.Bool("dry-run", false, "Quote only without synthesizing or debiting balance")
		idempKey = fs.String("idempotency-key", "", "Explicit Idempotency-Key (auto-generated if omitted)")
	}
	usageLine := fmt.Sprintf("ttapi tts %s --model ID --voice VOICE (--text TEXT | --text-file FILE)", sub)
	if !forceDryRun {
		usageLine += " --out FILE [--board-id CANVAS_ID] [--title TEXT] [--dry-run]"
	}
	if h, shown, err := parseFlagSet(fs, args, usageLine, "Tip: run `ttapi tts voices --json` to list built-in and custom voices."); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments %v (check flag order so --dry-run is not ignored)", fs.Args())
	}

	spoken := strings.TrimSpace(*text)
	if spoken == "" && strings.TrimSpace(*textFile) != "" {
		rawText, err := os.ReadFile(strings.TrimSpace(*textFile))
		if err != nil {
			return nil, fmt.Errorf("read text file: %w", err)
		}
		spoken = strings.TrimSpace(string(rawText))
	}
	if strings.TrimSpace(*model) == "" || strings.TrimSpace(*voice) == "" || spoken == "" {
		return nil, errors.New("--model, --voice, and (--text or --text-file) are required")
	}

	payload := map[string]any{
		"model": strings.TrimSpace(*model),
		"voice": strings.TrimSpace(*voice),
		"input": spoken,
	}
	if f := strings.TrimSpace(*format); f != "" {
		payload["response_format"] = f
	}
	if *speed > 0 {
		payload["speed"] = *speed
	}
	if inst := strings.TrimSpace(*instructions); inst != "" {
		payload["instructions"] = inst
	}
	if bid := strings.TrimSpace(*boardID); bid != "" {
		payload["board_id"] = bid
	}
	if t := strings.TrimSpace(*title); t != "" {
		payload["title"] = t
	}
	body, _ := json.Marshal(payload)

	if forceDryRun || *dryRun {
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/audio/tts/quote",
			Body:   body,
		})
		return raw, err
	}

	if strings.TrimSpace(*outPath) == "" {
		return nil, errors.New("--out <file> is required when generating audio (or pass --dry-run)")
	}
	key, err := ensureIdempotencyKey(*idempKey)
	if err != nil {
		return nil, err
	}
	raw, headers, err := api.c.DoRaw(ctx, client.RequestOptions{
		Method:         http.MethodPost,
		Path:           "/audio/tts",
		Body:           body,
		IdempotencyKey: key,
	})
	if err != nil {
		return nil, err
	}

	// Idempotent replays of completed TTS return JSON metadata (audio_replayable:false)
	// rather than binary audio; never overwrite the output audio file with JSON metadata.
	contentType := strings.ToLower(strings.TrimSpace(headers.Get("Content-Type")))
	if strings.EqualFold(headers.Get("X-Idempotency-Replayed"), "true") || strings.HasPrefix(contentType, "application/json") {
		var env struct {
			Data struct {
				OperationID     string `json:"operation_id"`
				AudioAssetID    string `json:"audio_asset_id"`
				AssetSaveStatus string `json:"asset_save_status"`
				AssetSaveError  string `json:"asset_save_error"`
			} `json:"data"`
			OperationID     string `json:"operation_id"`
			AudioAssetID    string `json:"audio_asset_id"`
			AssetSaveStatus string `json:"asset_save_status"`
			AssetSaveError  string `json:"asset_save_error"`
		}
		if json.Unmarshal(raw, &env) == nil {
			if bid := strings.TrimSpace(*boardID); bid != "" {
				saveStatus := firstNonEmpty(env.Data.AssetSaveStatus, env.AssetSaveStatus)
				assetID := firstNonEmpty(env.Data.AudioAssetID, env.AudioAssetID)
				if strings.EqualFold(saveStatus, "failed") || assetID == "" {
					saveErrMsg := firstNonEmpty(env.Data.AssetSaveError, env.AssetSaveError, "canvas audio asset was not saved on original attempt")
					opID := firstNonEmpty(env.Data.OperationID, env.OperationID, headers.Get("X-TTAPI-Operation-Id"), headers.Get("X-TTAPI-Operation-Id"), headers.Get("X-Sub2-Operation-Id"))
					return nil, &client.APIError{
						StatusCode:  http.StatusPartialContent,
						Code:        "TTS_CANVAS_ASSET_SAVE_FAILED",
						Message:     fmt.Sprintf("replayed TTS operation %s was already billed (binary is not replayable), and saving to canvas %s failed (%s). Do NOT regenerate with a new key; upload the original local audio file via `ttapi canvas audio-upload --board-id %s --kind tts --file <path>`", opID, bid, saveErrMsg, bid),
						OperationID: opID,
						RetryPolicy: "do_not_retry",
					}
				}
			}
		}
		var meta any
		if json.Unmarshal(raw, &meta) == nil {
			return map[string]any{
				"replayed":        true,
				"idempotency_key": key,
				"receipt":         meta,
			}, nil
		}
	}

	if err := writeBytesAtomic(*outPath, raw); err != nil {
		return nil, err
	}
	opID := firstNonEmpty(headers.Get("X-TTAPI-Operation-Id"), headers.Get("X-TTAPI-Operation-Id"), headers.Get("X-Sub2-Operation-Id"))
	res := map[string]any{
		"path":            *outPath,
		"bytes":           len(raw),
		"content_type":    headers.Get("Content-Type"),
		"operation_id":    opID,
		"billed_chars":    firstNonEmpty(headers.Get("X-TTAPI-Billed-Chars"), headers.Get("X-TTAPI-Billed-Chars"), headers.Get("X-Sub2-Billed-Chars")),
		"char_source":     firstNonEmpty(headers.Get("X-TTAPI-Char-Source"), headers.Get("X-TTAPI-Char-Source"), headers.Get("X-Sub2-Char-Source")),
		"idempotency_key": key,
	}
	if assetID := firstNonEmpty(headers.Get("X-TTAPI-Audio-Asset-Id"), headers.Get("X-TTAPI-Audio-Asset-Id"), headers.Get("X-Sub2-Audio-Asset-Id")); assetID != "" {
		res["audio_asset_id"] = assetID
		res["asset_save_status"] = "completed"
	} else if bid := strings.TrimSpace(*boardID); bid != "" {
		saveErrMsg := firstNonEmpty(headers.Get("X-TTAPI-Audio-Asset-Error"), headers.Get("X-TTAPI-Audio-Asset-Error"), headers.Get("X-Sub2-Audio-Asset-Error"))
		if saveErrMsg == "" {
			saveErrMsg = "server did not return audio_asset_id"
		}
		return nil, &client.APIError{
			StatusCode:  http.StatusPartialContent,
			Code:        "TTS_CANVAS_ASSET_SAVE_FAILED",
			Message:     fmt.Sprintf("TTS audio was generated and saved locally to %s (operation_id=%s), but saving to canvas %s failed (%s). Do NOT regenerate; upload the local file instead with `ttapi canvas audio-upload --board-id %s --kind tts --file %s`", *outPath, opID, bid, saveErrMsg, bid, *outPath),
			OperationID: opID,
			RetryPolicy: "do_not_retry",
		}
	}
	return res, nil
}

func (a *App) cmdVoiceWrite(ctx context.Context, api *apiHelper, subcmd string, args []string) (any, error) {
	switch subcmd {
	case "quote":
		return a.cmdVoiceEnroll(ctx, api, args, true)
	case "clone", "enroll":
		return a.cmdVoiceEnroll(ctx, api, args, false)
	case "update":
		fs := flag.NewFlagSet("voice update", flag.ContinueOnError)
		name := fs.String("name", "", "New voice display name")
		desc := fs.String("description", "", "New voice description")
		usageLine := "ttapi voice update <voice_id> [--name NAME] [--description DESC] [--json]"
		if hasLeadingHelpArg(args) {
			return formatFlagHelp(fs, usageLine), nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: ttapi voice update <voice_id> [--name NAME] [--description DESC]")
		}
		voiceID := args[0]
		if h, shown, err := parseFlagSet(fs, args[1:], usageLine); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
		}
		payload := map[string]any{}
		if v := strings.TrimSpace(*name); v != "" {
			payload["name"] = v
		}
		if v := strings.TrimSpace(*desc); v != "" {
			payload["description"] = v
		}
		if len(payload) == 0 {
			return nil, errors.New("provide at least --name or --description")
		}
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPatch,
			Path:   "/voices/" + url.PathEscape(voiceID),
			Body:   body,
		})
		return raw, err
	case "delete":
		if hasAnyHelpArg(args) {
			return helpOutput{text: "Usage:\n  ttapi voice delete <voice_id> [--json]\n\nDelete or disable a custom voice.\n"}, nil
		}
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: ttapi voice delete <voice_id>")
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodDelete,
			Path:   "/voices/" + url.PathEscape(args[0]),
		})
		return raw, err
	default:
		return nil, fmt.Errorf("unknown voice subcommand %q (run `ttapi voice --help`)", subcmd)
	}
}

func (a *App) cmdVoiceEnroll(ctx context.Context, api *apiHelper, args []string, forceDryRun bool) (any, error) {
	sub := "clone"
	if forceDryRun {
		sub = "quote"
	}
	fs := flag.NewFlagSet("voice "+sub, flag.ContinueOnError)
	targetModel := fs.String("model", "", "Target TTS model for the cloned voice (e.g. qwen-audio-3.1-tts-plus)")
	var (
		filePath   = new(string)
		name       = new(string)
		language   = new(string)
		sampleText = new(string)
		dryRun     = new(bool)
		idempKey   = new(string)
	)
	usageLine := "ttapi voice quote --model ID [--json]"
	if !forceDryRun {
		filePath = fs.String("file", "", "Local audio sample file (WAV/MP3/M4A/OGG/FLAC, <=10 MiB)")
		name = fs.String("name", "", "Display name for the custom voice")
		language = fs.String("language", "", "Optional sample language (e.g. zh, en)")
		sampleText = fs.String("text", "", "Optional transcript of the audio sample")
		dryRun = fs.Bool("dry-run", false, "Quote enrollment cost and quota without uploading or enrolling")
		idempKey = fs.String("idempotency-key", "", "Explicit Idempotency-Key (auto-generated if omitted)")
		usageLine = "ttapi voice clone --model ID --file AUDIO_PATH [--name NAME] [--language LANG] [--text TRANSCRIPT]"
	}
	if h, shown, err := parseFlagSet(fs, args, usageLine); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments %v (check flag order so --dry-run is not ignored)", fs.Args())
	}

	if strings.TrimSpace(*targetModel) == "" {
		return nil, errors.New("--model is required (e.g. --model qwen-audio-3.1-tts-plus)")
	}

	if forceDryRun || *dryRun {
		payload := map[string]any{
			"target_model": strings.TrimSpace(*targetModel),
		}
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/voices/enroll/quote",
			Body:   body,
		})
		return raw, err
	}

	if strings.TrimSpace(*filePath) == "" {
		return nil, errors.New("--model and --file <audio_path> are required (or pass --dry-run)")
	}
	sampleBytes, err := os.ReadFile(strings.TrimSpace(*filePath))
	if err != nil {
		return nil, fmt.Errorf("read audio sample %q: %w", *filePath, err)
	}
	if len(sampleBytes) == 0 {
		return nil, errors.New("audio sample file is empty")
	}
	if len(sampleBytes) > 10<<20 {
		return nil, errors.New("audio sample file exceeds 10 MiB limit")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("target_model", strings.TrimSpace(*targetModel))
	_ = mw.WriteField("provider", "dashscope")
	if v := strings.TrimSpace(*name); v != "" {
		_ = mw.WriteField("name", v)
	}
	if v := strings.TrimSpace(*language); v != "" {
		_ = mw.WriteField("language", v)
	}
	if v := strings.TrimSpace(*sampleText); v != "" {
		_ = mw.WriteField("text", v)
	}
	part, err := mw.CreateFormFile("file", filepath.Base(*filePath))
	if err != nil {
		return nil, fmt.Errorf("create multipart audio field: %w", err)
	}
	if _, err := part.Write(sampleBytes); err != nil {
		return nil, fmt.Errorf("write multipart audio bytes: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("finalize multipart form: %w", err)
	}

	key, err := ensureIdempotencyKey(*idempKey)
	if err != nil {
		return nil, err
	}
	raw, _, err := api.doJSON(ctx, client.RequestOptions{
		Method:         http.MethodPost,
		Path:           "/voices",
		Body:           buf.Bytes(),
		ContentType:    mw.FormDataContentType(),
		IdempotencyKey: key,
	})
	return raw, err
}

func writeBytesAtomic(outPath string, data []byte) error {
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".ttapi-audio-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp audio file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
