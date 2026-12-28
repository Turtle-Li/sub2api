package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

const directorHelpText = `Usage:
  ttapi director <subcommand> [flags]

Subcommands:
  capabilities    List live AI Director models, synced rate multiplier, presets, and hints
  quote           Zero-charge preflight cost estimate (permanent balance only)
  breakdown       Split a script into characters, scenes and episodes (comic_drama | short_drama)
  storyboard      Plan a graph_version=4 multi-shot storyboard blueprint (supports --board-id + --apply)
  optimize        Polish or expand an image/video prompt (can read canvas notes & target node)
  assist          Ask the AI Director for shot advice, camera movement, or canvas diagnostics

Notes:
  - Uses the site's internal keyless AI Director wallet (permanent balance only, synced pay-as-you-go rate).
  - Defaults automatically to the newest flagship text model; pass --model ID to pick any open model.
  - Pass --dry-run on breakdown/storyboard/optimize/assist to run a zero-charge quote without spending balance.

Examples:
  ttapi director capabilities --json
  ttapi director breakdown --file script.txt --preset comic_drama --shots 6 --dry-run --json
  ttapi director quote --mode storyboard --prompt "暴雨霓虹夜巷发现发光怀表" --shots 4 --json
  ttapi director storyboard --prompt "暴雨霓虹夜巷发现发光怀表" --preset cinematic --shots 4 --board-id <id> --apply --json
  ttapi director optimize --prompt "极简陶瓷咖啡杯清晨特写" --action camera --json
  ttapi director assist --prompt "给当前画布第2镜增加情绪转折建议" --board-id <id> --json
`

func (a *App) cmdDirector(ctx context.Context, profile string, args []string) (any, error) {
	if hasLeadingHelpArg(args) {
		return helpOutput{text: directorHelpText}, nil
	}
	if len(args) == 0 {
		return nil, errors.New("usage: ttapi director <capabilities|quote|breakdown|storyboard|optimize|assist>")
	}
	api := a.api(profile)
	switch args[0] {
	case "capabilities":
		if hasAnyHelpArg(args[1:]) {
			return helpOutput{text: "Usage:\n  ttapi director capabilities [--json]\n\nFetch live AI Director models, synced rate multiplier, presets, and agent hints.\n"}, nil
		}
		return api.doJSONGet(ctx, "/director/capabilities", nil)
	case "quote":
		return a.cmdDirectorExec(ctx, api, "", true, args[1:])
	case "breakdown":
		return a.cmdDirectorExec(ctx, api, "script_breakdown", false, args[1:])
	case "storyboard":
		return a.cmdDirectorExec(ctx, api, "storyboard", false, args[1:])
	case "optimize", "polish":
		return a.cmdDirectorExec(ctx, api, "optimize", false, args[1:])
	case "assist", "assistant":
		return a.cmdDirectorExec(ctx, api, "assistant", false, args[1:])
	default:
		return nil, fmt.Errorf("unknown director subcommand %q (run `ttapi director --help`)", args[0])
	}
}

func (a *App) cmdDirectorExec(ctx context.Context, api *apiHelper, fixedMode string, isQuote bool, args []string) (any, error) {
	subName := fixedMode
	if fixedMode == "script_breakdown" {
		subName = "breakdown"
	}
	if isQuote {
		subName = "quote"
	}
	fs := flag.NewFlagSet("director "+subName, flag.ContinueOnError)
	cast := registerCharacterFlags(fs)

	var modeFlag *string
	if fixedMode == "" {
		modeFlag = fs.String("mode", "storyboard", "Director mode: storyboard | script_breakdown | optimize | assistant")
	}
	var file string
	if fixedMode == "script_breakdown" || isQuote {
		fs.StringVar(&file, "file", "", "UTF-8 script file, up to 64 KiB (breakdown only)")
	}
	model := fs.String("model", "", "Optional model ID (omit to use the site's newest default model)")
	prompt := fs.String("prompt", "", "Creative brief, prompt to optimize, or director question")
	instruction := fs.String("instruction", "", "Extra polish instruction (optimize mode)")
	action := fs.String("action", "expand", "Polish action (optimize mode): expand | camera | style | custom")
	preset := fs.String("preset", "", "Style: comic_drama | short_drama | cinematic | commercial | anime | vlog")
	shots := fs.Int("shots", 0, "Shot count 1-8 (storyboard or per breakdown episode)")
	var narration optionalBoolFlag
	fs.Var(&narration, "narration", "Include shot narration lines (storyboard mode, default true)")
	boardID := fs.String("board-id", "", "Optional canvas board ID for context or --apply")
	nodeID := fs.String("node", "", "Optional target canvas node ID (optimize / assist mode)")
	sourceNodeID := fs.String("source-node", "", "Optional source media node ID for storyboard continuation")
	sourceEdgeRole := fs.String("source-edge-role", "", "Optional source edge role: first_frame | reference")
	applyFlag := fs.Bool("apply", false, "Apply generated storyboard directly to --board-id (storyboard mode; requires canvas:write)")
	maxOut := fs.Int("max-output-tokens", 0, "Optional max output token cap (0 uses mode default)")
	outFile := fs.String("out", "", "Optional file path to save breakdown JSON, storyboard_request JSON or optimized text")
	idemKey := fs.String("idempotency-key", "", "Optional 8-128 char ASCII idempotency key (auto-generated when omitted)")
	dryRun := fs.Bool("dry-run", false, "Run a zero-charge quote instead of executing")

	var usageLine string
	var notes []string
	switch {
	case isQuote:
		usageLine = "ttapi director quote --mode <script_breakdown|storyboard|optimize|assistant> --prompt TEXT [flags] [--json]"
		notes = []string{"Zero-charge preflight quote. Always billed from permanent balance only."}
	case fixedMode == "script_breakdown":
		usageLine = "ttapi director breakdown (--prompt TEXT | --file SCRIPT.txt) [--preset comic_drama|short_drama|anime|cinematic] [--shots 1-8] [--model ID] [--dry-run] [--out FILE] [--idempotency-key KEY] [--json]"
		notes = []string{"Up to 12000 characters. Defaults to comic_drama and 6 shots per episode. Does not apply to a board."}
	case fixedMode == "storyboard":
		usageLine = "ttapi director storyboard --prompt TEXT [--preset cinematic|commercial|anime|vlog|comic_drama|short_drama] [--shots 1-8] [--model ID] [--board-id ID [--apply]] [--out FILE] [--json]"
		notes = []string{
			"Produces a validated blueprint (graph_version=5 with characters) + storyboard_request (anchors, shots, narration, packaging).",
			"Pass --board-id <id> --apply to write directly into a creative canvas, or --out storyboard.json to save for review.",
		}
	case fixedMode == "optimize":
		usageLine = "ttapi director optimize (--prompt TEXT | --board-id ID --node NODE_ID) [--action expand|camera|style|custom] [--instruction TEXT] [--model ID] [--json]"
		notes = []string{"Automatically loads scrubbed canvas note anchors when --board-id is supplied."}
	default:
		usageLine = "ttapi director assist --prompt TEXT [--board-id ID] [--node NODE_ID] [--model ID] [--json]"
		notes = []string{"Provides concise, actionable shot and canvas direction."}
	}

	if h, shown, err := parseFlagSet(fs, args, usageLine, notes...); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	mode := fixedMode
	if mode == "" && modeFlag != nil {
		mode = strings.TrimSpace(*modeFlag)
	}
	if mode == "" {
		mode = "storyboard"
	}

	if mode == "breakdown" || mode == "drama" {
		mode = "script_breakdown"
	}
	if file != "" {
		if mode != "script_breakdown" || strings.TrimSpace(*prompt) != "" {
			return nil, errors.New("use --file instead of --prompt for breakdown only")
		}
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		const limit = 64 << 10
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil {
			return nil, err
		}
		if len(data) > limit {
			return nil, errors.New("script exceeds 64 KiB")
		}
		*prompt = strings.TrimPrefix(string(data), "\ufeff")
	}
	if mode == "script_breakdown" {
		if !utf8.ValidString(*prompt) || utf8.RuneCountInString(strings.TrimSpace(*prompt)) > 12000 {
			return nil, errors.New("script must be valid UTF-8 and at most 12000 characters")
		}
		shotsSpecified := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "shots" {
				shotsSpecified = true
			}
		})
		if shotsSpecified && (*shots < 1 || *shots > 8) {
			return nil, errors.New("--shots must be 1-8")
		}
		if strings.TrimSpace(*preset) == "" {
			*preset = "comic_drama"
		}
	} else if mode == "storyboard" && *preset == "" {
		*preset = "cinematic"
	}
	reqBody := map[string]any{
		"mode": mode,
	}
	cast.apply(reqBody)
	if m := strings.TrimSpace(*model); m != "" {
		reqBody["model"] = m
	}
	if p := strings.TrimSpace(*prompt); p != "" {
		reqBody["prompt"] = p
	}
	if ins := strings.TrimSpace(*instruction); ins != "" {
		reqBody["instruction"] = ins
	}
	if mode == "optimize" {
		if act := strings.TrimSpace(*action); act != "" {
			reqBody["action"] = act
		}
	}
	if mode == "storyboard" || mode == "script_breakdown" {
		if pre := strings.TrimSpace(*preset); pre != "" {
			reqBody["preset"] = pre
		}
		if *shots > 0 {
			reqBody["shot_count"] = *shots
		}
		if mode == "storyboard" && narration.set {
			reqBody["include_narration"] = narration.value
		}
	}
	if bid := strings.TrimSpace(*boardID); bid != "" {
		reqBody["board_id"] = bid
	}
	if nid := strings.TrimSpace(*nodeID); nid != "" {
		reqBody["node_id"] = nid
	}
	if snid := strings.TrimSpace(*sourceNodeID); snid != "" {
		reqBody["source_node_id"] = snid
	}
	if role := strings.TrimSpace(*sourceEdgeRole); role != "" {
		reqBody["source_edge_role"] = role
	}
	if *applyFlag {
		if mode != "storyboard" {
			return nil, errors.New("--apply is only supported with storyboard mode")
		}
		if strings.TrimSpace(*boardID) == "" {
			return nil, errors.New("--board-id is required when using --apply")
		}
		reqBody["apply"] = true
	}
	if *maxOut > 0 {
		reqBody["max_output_tokens"] = *maxOut
	}

	hasTarget := mode == "optimize" && strings.TrimSpace(*boardID) != "" && strings.TrimSpace(*nodeID) != ""
	if strings.TrimSpace(*prompt) == "" && !hasTarget {
		return nil, fmt.Errorf("usage: %s", usageLine)
	}

	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	quoteMode := isQuote || *dryRun
	if quoteMode && strings.TrimSpace(*outFile) != "" {
		return nil, errors.New("--out cannot be combined with quote or --dry-run")
	}
	if quoteMode {
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/director/quote",
			Body:   encoded,
		})
		return raw, err
	}

	key, err := ensureIdempotencyKey(*idemKey)
	if err != nil {
		return nil, err
	}
	raw, _, err := api.doJSON(ctx, client.RequestOptions{
		Method:         http.MethodPost,
		Path:           "/director/run",
		Body:           encoded,
		IdempotencyKey: key,
	})
	if err != nil {
		return nil, err
	}

	if dst := strings.TrimSpace(*outFile); dst != "" {
		if err := saveDirectorOutput(dst, mode, raw); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

func saveDirectorOutput(path, mode string, raw json.RawMessage) error {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parsed); err == nil {
		if mode == "storyboard" || mode == "script_breakdown" {
			key := "storyboard_request"
			if mode == "script_breakdown" {
				key = "breakdown"
			}
			if reqJSON, ok := parsed[key]; ok && len(reqJSON) > 0 {
				var pretty any
				if json.Unmarshal(reqJSON, &pretty) == nil {
					if formatted, err := json.MarshalIndent(pretty, "", "  "); err == nil {
						return os.WriteFile(path, append(formatted, '\n'), 0o600)
					}
				}
				return os.WriteFile(path, reqJSON, 0o600)
			}
		}
		if mode == "optimize" {
			if optRaw, ok := parsed["optimized_prompt"]; ok {
				var s string
				if json.Unmarshal(optRaw, &s) == nil && s != "" {
					return os.WriteFile(path, []byte(s+"\n"), 0o644)
				}
			}
		}
		if mode == "assistant" {
			if replyRaw, ok := parsed["reply"]; ok {
				var s string
				if json.Unmarshal(replyRaw, &s) == nil && s != "" {
					return os.WriteFile(path, []byte(s+"\n"), 0o644)
				}
			}
		}
	}
	if mode == "script_breakdown" {
		return errors.New("director result is missing breakdown")
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}
