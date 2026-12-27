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
	"unicode/utf8"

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
	cast := registerCharacterFlags(fs)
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
	usageLine := fmt.Sprintf("ttapi tts %s --model ID (--voice VOICE | --character ID) (--text TEXT | --text-file FILE)", sub)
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
	if strings.TrimSpace(*model) == "" || (strings.TrimSpace(*voice) == "" && len(cast.tokens) == 0) || spoken == "" {
		return nil, errors.New("请指定 --model、--voice 或 --character，以及 --text 或 --text-file")
	}

	payload := map[string]any{
		"model": strings.TrimSpace(*model),
		"voice": strings.TrimSpace(*voice),
		"input": spoken,
	}
	cast.apply(payload)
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
	raw, statusCode, headers, err := api.c.DoRawStrict(ctx, client.RequestOptions{
		Method:         http.MethodPost,
		Path:           "/audio/tts",
		Body:           body,
		IdempotencyKey: key,
	})
	opID := ""
	assetID := ""
	if headers != nil {
		opID = firstNonEmpty(headers.Get("X-TTAPI-Operation-Id"), headers.Get("X-TTAI-Operation-Id"), headers.Get("X-Sub2-Operation-Id"))
		assetID = firstNonEmpty(headers.Get("X-TTAPI-Audio-Asset-Id"), headers.Get("X-TTAI-Audio-Asset-Id"), headers.Get("X-Sub2-Audio-Asset-Id"))
	}
	if err != nil {
		// Once the server has already sent HTTP 200 or 206, generation/billing has likely
		// completed; preserve operation_id and instruct do_not_retry instead of dropping headers.
		if statusCode == http.StatusOK || statusCode == http.StatusPartialContent {
			errCode := "TTS_RESPONSE_READ_FAILED"
			errStatus := http.StatusBadGateway
			if statusCode == http.StatusPartialContent {
				errCode = "TTS_RESPONSE_UNEXPECTED_PARTIAL"
				errStatus = http.StatusPartialContent
			}
			return nil, buildPaidTTSPostBillingError(errCode, errStatus, opID, assetID, err.Error())
		}
		return nil, err
	}

	// Idempotent replays of completed TTS return JSON metadata (audio_replayable:false)
	// rather than binary audio; never overwrite the output audio file with JSON metadata.
	contentType := strings.ToLower(strings.TrimSpace(headers.Get("Content-Type")))
	mediaType := contentType
	if semi := strings.Index(mediaType, ";"); semi >= 0 {
		mediaType = strings.TrimSpace(mediaType[:semi])
	}
	isJSONContent := mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
	if strings.EqualFold(headers.Get("X-Idempotency-Replayed"), "true") || isJSONContent {
		var receiptMap map[string]any
		decodeErr := json.Unmarshal(raw, &receiptMap)
		data, _ := receiptMap["data"].(map[string]any)
		field := func(key string) string {
			nested, _ := data[key].(string)
			top, _ := receiptMap[key].(string)
			return firstNonEmpty(nested, top)
		}
		// Replays normally carry the operation ID in the body, not a header.
		if decodeErr == nil {
			opID = firstNonEmpty(opID, field("operation_id"))
		}
		if decodeErr == nil && isValidCLITTSReplayReceipt(receiptMap, opID) {
			if bid := strings.TrimSpace(*boardID); bid != "" {
				saveStatus := field("asset_save_status")
				replayedAssetID := field("audio_asset_id")
				if strings.EqualFold(saveStatus, "failed") || replayedAssetID == "" {
					saveErrMsg := firstNonEmpty(field("asset_save_error"), "canvas audio asset was not saved on original attempt")
					return nil, &client.APIError{
						StatusCode:  http.StatusPartialContent,
						Code:        "TTS_CANVAS_ASSET_SAVE_FAILED",
						Message:     fmt.Sprintf("replayed TTS operation %s was already billed (binary is not replayable), and saving to canvas %s failed (%s). Do NOT regenerate with a new key; upload the original local audio file via `ttapi canvas audio-upload --board-id %s --kind tts --file <path>`", opID, bid, saveErrMsg, bid),
						OperationID: opID,
						RetryPolicy: "do_not_retry",
					}
				}
			}
			return map[string]any{
				"replayed":        true,
				"idempotency_key": key,
				"receipt":         receiptMap,
			}, nil
		}
		// Never fall through to binary audio write when the server indicated a JSON/replayed response.
		return nil, buildPaidTTSPostBillingError("TTS_MALFORMED_REPLAY_RECEIPT", http.StatusBadGateway, opID, assetID, "server returned invalid JSON idempotency replay receipt")
	}

	if len(raw) == 0 {
		return nil, buildPaidTTSPostBillingError("TTS_EMPTY_AUDIO_RESPONSE", http.StatusBadGateway, opID, assetID, "server returned empty audio payload")
	}
	actualSHA := computeCLIBytesSHA256(raw)
	rawExpectedSHA := strings.TrimSpace(firstNonEmpty(headers.Get("X-TTAPI-Content-Sha256"), headers.Get("X-TTAI-Content-Sha256"), headers.Get("X-Sub2-Content-Sha256")))
	expectedSHA := normalizeCLISHA256(rawExpectedSHA)
	if rawExpectedSHA != "" && expectedSHA == "" {
		return nil, buildPaidTTSPostBillingError("MALFORMED_CONTENT_HASH", http.StatusBadGateway, opID, assetID, "server returned malformed X-TTAPI-Content-Sha256 header")
	}
	if expectedSHA != "" && actualSHA != expectedSHA {
		return nil, buildPaidTTSPostBillingError("CONTENT_HASH_MISMATCH", http.StatusBadGateway, opID, assetID, fmt.Sprintf("expected sha256 %s, got %s", expectedSHA, actualSHA))
	}
	if reason, ok := validateCLITTSAudioPayload(raw, mediaType, *format); !ok {
		return nil, buildPaidTTSPostBillingError("TTS_INVALID_AUDIO_PAYLOAD", http.StatusBadGateway, opID, assetID, reason)
	}
	var probe *cliMediaStreamProbe
	err = writeBytesAtomicChecked(*outPath, raw, func(tmpPath string) error {
		// Probe the exact bytes before publishing them. A missing probe is fine;
		// a positive finding that a shared container has no audio is not.
		probe = probeTTSFromServerHeadersOrBytes(ctx, headers, raw, tmpPath)
		if probe.HasAudio != nil && !*probe.HasAudio {
			return buildPaidTTSPostBillingError("TTS_INVALID_AUDIO_PAYLOAD", http.StatusBadGateway, opID, assetID, "media container has no audio stream")
		}
		return nil
	})
	if err != nil {
		if _, ok := err.(*client.APIError); ok {
			return nil, err
		}
		return nil, buildPaidTTSPostBillingError("TTS_OUTPUT_WRITE_FAILED", http.StatusInternalServerError, opID, assetID, fmt.Sprintf("failed to save local audio file: %v", err))
	}
	contentTypeResp := strings.TrimSpace(headers.Get("Content-Type"))
	timingSource := firstNonEmpty(headers.Get("X-TTAPI-Timing-Source"), headers.Get("X-TTAI-Timing-Source"), headers.Get("X-Sub2-Timing-Source"), cliTTSTimingSourceUnavailable)
	ttsTiming := &cliTTSTimingContract{
		Text:         spoken,
		TimingSource: timingSource,
	}
	if probe != nil && probe.Measured {
		if probe.ActualAudioDurationMS > 0 {
			ttsTiming.ActualDurationMS = int(probe.ActualAudioDurationMS)
		} else if probe.ActualDurationMS > 0 {
			ttsTiming.ActualDurationMS = int(probe.ActualDurationMS)
		}
	}
	var mediaRef *cliMediaAssetRef
	if assetID != "" {
		mediaRef = buildAudioAssetMediaRef(assetID, actualSHA, contentTypeResp, int64(len(raw)))
	} else if opID != "" {
		// Bare TTS without --board-id is not persisted on server; keep stable operation identity
		// with fetchable=false and never fabricate a download fetch_path.
		mediaRef = &cliMediaAssetRef{
			ResourceType:  "audio",
			ResourceID:    opID,
			TakeID:        opID,
			ContentSHA256: actualSHA,
			ByteSize:      int64(len(raw)),
			MimeType:      contentTypeResp,
			Fetchable:     false,
		}
	}
	res := map[string]any{
		"path":            *outPath,
		"bytes":           len(raw),
		"content_type":    contentTypeResp,
		"content_sha256":  actualSHA,
		"media_probe":     probe,
		"tts_timing":      ttsTiming,
		"operation_id":    opID,
		"billed_chars":    firstNonEmpty(headers.Get("X-TTAPI-Billed-Chars"), headers.Get("X-TTAI-Billed-Chars"), headers.Get("X-Sub2-Billed-Chars")),
		"char_source":     firstNonEmpty(headers.Get("X-TTAPI-Char-Source"), headers.Get("X-TTAI-Char-Source"), headers.Get("X-Sub2-Char-Source")),
		"idempotency_key": key,
	}
	if mediaRef != nil {
		res["media_ref"] = mediaRef
	}
	if assetID != "" {
		res["audio_asset_id"] = assetID
		res["asset_save_status"] = "completed"
	} else if bid := strings.TrimSpace(*boardID); bid != "" {
		saveErrMsg := firstNonEmpty(headers.Get("X-TTAPI-Audio-Asset-Error"), headers.Get("X-TTAI-Audio-Asset-Error"), headers.Get("X-Sub2-Audio-Asset-Error"))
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
	scope := fs.String("scope", "", "Ownership & billing scope: auto (default), team, or personal")
	var (
		filePath   = new(string)
		name       = new(string)
		language   = new(string)
		sampleText = new(string)
		dryRun     = new(bool)
		idempKey   = new(string)
	)
	usageLine := "ttapi voice quote --model ID [--scope auto|team|personal] [--json]"
	if !forceDryRun {
		filePath = fs.String("file", "", "Local audio sample file (WAV/MP3/M4A/OGG/FLAC, <=10 MiB)")
		name = fs.String("name", "", "Display name for the custom voice")
		language = fs.String("language", "", "Optional sample language (e.g. zh, en)")
		sampleText = fs.String("text", "", "Optional transcript of the audio sample")
		dryRun = fs.Bool("dry-run", false, "Quote enrollment cost and quota without uploading or enrolling")
		idempKey = fs.String("idempotency-key", "", "Explicit Idempotency-Key (auto-generated if omitted)")
		usageLine = "ttapi voice clone --model ID --file AUDIO_PATH [--name NAME] [--language LANG] [--text TRANSCRIPT] [--scope auto|team|personal]"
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
	normalizedScope := strings.ToLower(strings.TrimSpace(*scope))
	if normalizedScope != "" && normalizedScope != "auto" && normalizedScope != "team" && normalizedScope != "personal" {
		return nil, fmt.Errorf("invalid --scope %q (must be auto, team, or personal)", *scope)
	}

	if forceDryRun || *dryRun {
		payload := map[string]any{
			"target_model": strings.TrimSpace(*targetModel),
		}
		if normalizedScope != "" {
			payload["scope"] = normalizedScope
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
	if normalizedScope != "" {
		_ = mw.WriteField("scope", normalizedScope)
	}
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

func isValidCLITTSReplayReceipt(obj map[string]any, headerOpID string) bool {
	if len(obj) == 0 {
		return false
	}
	if obj["error"] != nil {
		return false
	}
	if codeNum, ok := obj["code"].(float64); ok && codeNum != 0 {
		return false
	}
	if codeStr, ok := obj["code"].(string); ok && strings.TrimSpace(codeStr) != "" && codeStr != "0" {
		return false
	}
	target := obj
	if dataMap, ok := obj["data"].(map[string]any); ok && dataMap != nil {
		target = dataMap
	}
	if target["error"] != nil {
		return false
	}
	completed := false
	for _, key := range []string{"status", "generation_status"} {
		if value, exists := target[key]; exists {
			status, _ := value.(string)
			if !strings.EqualFold(strings.TrimSpace(status), "completed") {
				return false
			}
			completed = true
		}
	}
	if !completed {
		return false
	}
	if replayable, exists := target["audio_replayable"]; exists {
		if b, ok := replayable.(bool); !ok || b {
			return false
		}
	}
	opFromBody, _ := target["operation_id"].(string)
	opFromTop, _ := obj["operation_id"].(string)
	assetFromBody, _ := target["audio_asset_id"].(string)
	operation := strings.TrimSpace(firstNonEmpty(headerOpID, opFromTop, opFromBody))
	for _, id := range []string{opFromTop, opFromBody} {
		if id = strings.TrimSpace(id); id != "" && id != operation {
			return false
		}
	}
	return operation != "" || strings.TrimSpace(assetFromBody) != ""
}

func validateCLITTSAudioPayload(raw []byte, mediaType, reqFormat string) (string, bool) {
	if len(raw) == 0 {
		return "empty audio payload", false
	}
	if strings.HasPrefix(mediaType, "text/") ||
		mediaType == "application/json" ||
		strings.HasSuffix(mediaType, "+json") ||
		mediaType == "application/xml" ||
		mediaType == "application/xhtml+xml" ||
		strings.HasSuffix(mediaType, "+xml") ||
		strings.HasPrefix(mediaType, "image/") || strings.HasPrefix(mediaType, "video/") {
		return fmt.Sprintf("server returned non-audio Content-Type %q", mediaType), false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "server returned whitespace-only non-audio payload", false
	}
	lowerPrefix := strings.ToLower(string(trimmed[:min(len(trimmed), 32)]))
	if strings.HasPrefix(lowerPrefix, "<html") ||
		strings.HasPrefix(lowerPrefix, "<!doctype") ||
		strings.HasPrefix(lowerPrefix, "<?xml") ||
		strings.HasPrefix(lowerPrefix, "<error") ||
		strings.HasPrefix(lowerPrefix, "<body") ||
		strings.HasPrefix(lowerPrefix, "<head") ||
		strings.HasPrefix(lowerPrefix, "<title") {
		return "server returned HTML/XML error document instead of audio", false
	}
	if (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed) {
		return "server returned JSON document instead of audio", false
	}
	// RIFF is shared by WAV, WebP and AVI. Its form type is required even if
	// the server labels the response audio/wav or the caller requested PCM.
	if bytes.HasPrefix(raw, []byte("RIFF")) && (len(raw) < 12 || string(raw[8:12]) != "WAVE") {
		return "server returned a non-WAVE RIFF payload", false
	}
	// Raw containerless PCM is only accepted when explicitly requested or declared.
	cleanFmt := strings.ToLower(strings.TrimSpace(reqFormat))
	if cleanFmt == "pcm" || mediaType == "audio/pcm" || mediaType == "audio/l16" {
		sniffed := http.DetectContentType(raw)
		if strings.HasPrefix(sniffed, "image/") || (strings.HasPrefix(sniffed, "text/") && utf8.Valid(raw)) {
			return "server returned an image or text instead of PCM samples", false
		}
		return "", true
	}
	if hasKnownAudioMagic(raw) {
		return "", true
	}
	return "server returned unrecognized non-audio binary payload", false
}

func hasKnownAudioMagic(b []byte) bool {
	if len(b) >= 4 {
		switch string(b[0:4]) {
		case "RIFF", "OggS", "fLaC":
			return true
		}
		// WebM / Matroska EBML header
		if b[0] == 0x1a && b[1] == 0x45 && b[2] == 0xdf && b[3] == 0xa3 {
			return true
		}
	}
	if len(b) >= 3 && string(b[0:3]) == "ID3" {
		return true
	}
	// MP4 / M4A container (....ftyp)
	if len(b) >= 8 && string(b[4:8]) == "ftyp" {
		return true
	}
	// MPEG audio (MP3) or ADTS AAC frame sync (11-bit 0x7FF)
	if len(b) >= 2 && b[0] == 0xff && (b[1]&0xe0) == 0xe0 {
		return true
	}
	return false
}

func buildPaidTTSPostBillingError(code string, statusCode int, opID, assetID, detail string) *client.APIError {
	var msg string
	if assetID != "" {
		msg = fmt.Sprintf("TTS post-generation error (operation_id=%s, audio_asset_id=%s): %s. Audio was already generated, billed, and saved on server; do NOT regenerate with a new key — download via `ttapi bgm download %s --out <file>` instead.", opID, assetID, detail, assetID)
	} else {
		msg = fmt.Sprintf("TTS post-generation error (operation_id=%s): %s. Audio was already generated and billed (bare binary stream is not replayable); do NOT regenerate with a new key.", opID, detail)
	}
	return &client.APIError{
		StatusCode:  statusCode,
		Code:        code,
		Message:     msg,
		OperationID: opID,
		ResourceID:  assetID,
		RetryPolicy: "do_not_retry",
	}
}

func writeBytesAtomic(outPath string, data []byte) error {
	return writeBytesAtomicChecked(outPath, data, nil)
}

func writeBytesAtomicChecked(outPath string, data []byte, check func(string) error) error {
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
	if check != nil {
		if err := check(tmpPath); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
