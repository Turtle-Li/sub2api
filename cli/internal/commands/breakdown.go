package commands

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

const breakdownHelp = `ttapi breakdown models [--json]
ttapi breakdown quote --duration SEC [--model auto|ID] [--json]
ttapi breakdown analyze --file VIDEO [--model auto|ID] [--dry-run] [--wait] [--out DIR] [--json]
ttapi breakdown status JOB_ID [--out DIR] [--json]
ttapi breakdown clone JOB_ID --style faithful|organic|paid [--product TEXT] [--character TEXT] [--character-card ID|@handle] [--model VIDEO_MODEL] [--board-id ID --apply] [--json]
ttapi breakdown to-canvas JOB_ID [--board-id ID] [--title TEXT] [--json]
--dry-run validates locally without uploading. --out implies --wait for analyze. Clone only writes a board with --apply.`

var breakdownJobID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var breakdownShotFile = regexp.MustCompile(`^shot_[0-9]{2,6}\.md$`)

func (a *App) cmdBreakdown(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 || hasAnyHelpArg(args) {
		return helpOutput{text: breakdownHelp}, nil
	}
	cmd, args := args[0], args[1:]
	var id, file, model, out, style, product, character, characterCard, board, title string
	var duration float64
	var dry, wait, apply bool
	if cmd == "status" || cmd == "clone" || cmd == "to-canvas" {
		if len(args) == 0 || !breakdownJobID.MatchString(args[0]) {
			return nil, errors.New("expected a valid job ID")
		}
		id, args = args[0], args[1:]
	}
	f := flag.NewFlagSet("breakdown "+cmd, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	switch cmd {
	case "models":
	case "quote":
		f.Float64Var(&duration, "duration", 0, "seconds")
		f.StringVar(&model, "model", "auto", "analysis model")
	case "analyze":
		f.StringVar(&file, "file", "", "video")
		f.StringVar(&model, "model", "auto", "analysis model")
		f.BoolVar(&dry, "dry-run", false, "validate only")
		f.BoolVar(&wait, "wait", false, "wait for result")
		f.StringVar(&out, "out", "", "directory")
	case "status":
		f.StringVar(&out, "out", "", "directory")
	case "clone":
		f.StringVar(&style, "style", "", "style")
		f.StringVar(&product, "product", "", "product")
		f.StringVar(&character, "character", "", "character")
		f.StringVar(&characterCard, "character-card", "", "角色卡 ID 或 @handle")
		f.StringVar(&model, "model", "", "video model")
		f.StringVar(&board, "board-id", "", "existing board")
		f.BoolVar(&apply, "apply", false, "write to canvas")
	case "to-canvas":
		f.StringVar(&board, "board-id", "", "existing board")
		f.StringVar(&title, "title", "", "board title")
	default:
		return nil, errors.New(breakdownHelp)
	}
	if err := f.Parse(args); err != nil {
		return nil, err
	}
	if f.NArg() != 0 {
		return nil, errors.New(breakdownHelp)
	}
	if cmd == "quote" && (duration <= 0 || math.IsInf(duration, 0) || math.IsNaN(duration)) {
		return nil, errors.New("--duration must be positive and finite")
	}
	if cmd == "clone" && ((style != "paid" && style != "organic" && style != "faithful") || (board != "" && !apply)) {
		return nil, errors.New("use --style faithful|organic|paid; --board-id requires --apply")
	}
	if !dry {
		if err := a.requireAuth(); err != nil {
			return nil, err
		}
	}
	if cmd == "analyze" && dry {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 128<<20 {
			return nil, errors.New("expected a nonempty video file up to 128 MiB")
		}
		return map[string]any{"dry_run": true, "model": model, "size_bytes": info.Size(), "uploaded": false}, nil
	}
	api := a.api(profile)
	post := func(path string, payload any) (json.RawMessage, error) {
		body, e := json.Marshal(payload)
		if e != nil {
			return nil, e
		}
		raw, _, e := api.c.DoJSON(ctx, client.RequestOptions{Method: http.MethodPost, Path: path, Body: body})
		return raw, e
	}
	jobPath := "/video-breakdown/jobs/" + id
	switch cmd {
	case "models":
		return api.doJSONGet(ctx, "/video-breakdown/capabilities", nil)
	case "quote":
		return post("/video-breakdown/quote", map[string]any{"duration_seconds": duration, "model": model})
	case "clone":
		payload := map[string]string{"style": style, "target_product": product, "target_character": character, "preferred_video_model": model}
		if characterCard != "" {
			payload["target_character_card_id"] = characterCard
		}
		plan, e := post(jobPath+"/clone-plan", payload)
		if e != nil || !apply {
			return plan, e
		}
		var checked struct {
			JobID string            `json:"job_id"`
			Shots []json.RawMessage `json:"shots"`
		}
		if json.Unmarshal(plan, &checked) != nil || checked.JobID != id || len(checked.Shots) == 0 {
			return nil, errors.New("invalid clone plan")
		}
		return post(jobPath+"/to-canvas", map[string]any{"board_id": board, "clone_plan": plan})
	case "to-canvas":
		return post(jobPath+"/to-canvas", map[string]string{"board_id": board, "title": title})
	case "status":
		raw, e := api.doJSONGet(ctx, jobPath, nil)
		if e != nil {
			return nil, e
		}
		return api.breakdownResult(ctx, id, raw, false, out)
	}
	key, e := ensureIdempotencyKey("")
	if e != nil {
		return nil, e
	}
	opts, e := multipartRequest("/video-breakdown/jobs", map[string]string{"model": model, "idempotency_key": key}, toolUploadFile("file", file))
	if e != nil {
		return nil, e
	}
	opts.IdempotencyKey = key
	raw, header, e := api.c.DoJSON(ctx, opts)
	if e != nil {
		return nil, e
	}
	return api.pollBreakdownResult(ctx, "", raw, wait || out != "", out, header.Get("Retry-After"), sleepBreakdownPoll)
}

type breakdownResponse struct {
	ID         string            `json:"job_id"`
	Status     string            `json:"status"`
	VideoMD    string            `json:"video_md"`
	TimelineMD string            `json:"timeline_md"`
	Shots      map[string]string `json:"shot_markdowns"`
	Breakdown  json.RawMessage   `json:"breakdown"`
	Sheet      string            `json:"contact_sheet_b64"`
}

func (api *apiHelper) breakdownResult(ctx context.Context, id string, raw json.RawMessage, wait bool, out string) (json.RawMessage, error) {
	return api.pollBreakdownResult(ctx, id, raw, wait, out, "", sleepBreakdownPoll)
}

func breakdownPollDelay(attempt int, retryAfter string, now time.Time) time.Duration {
	const ceiling = 15 * time.Second
	if hint := strings.TrimSpace(retryAfter); hint != "" {
		if secs, err := strconv.ParseUint(hint, 10, 64); err == nil && secs > 0 {
			return time.Duration(min(secs, 15)) * time.Second
		}
		if date, err := http.ParseTime(hint); err == nil && date.After(now) {
			return min(date.Sub(now), ceiling)
		}
	}
	steps := [...]time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, ceiling}
	base := steps[min(attempt, len(steps)-1)]
	spread := base / 5
	return min(base-spread+rand.N(2*spread+1), ceiling)
}

func sleepBreakdownPoll(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (api *apiHelper) pollBreakdownResult(ctx context.Context, id string, raw json.RawMessage, wait bool, out, retryAfter string, sleep func(context.Context, time.Duration) error) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	for attempt := 0; ; attempt++ {
		var result breakdownResponse
		if json.Unmarshal(raw, &result) != nil || !breakdownJobID.MatchString(result.ID) || id != "" && result.ID != id {
			return nil, errors.New("invalid breakdown response")
		}
		id = result.ID
		switch result.Status {
		case "completed":
			if out != "" {
				if e := result.export(out); e != nil {
					return nil, fmt.Errorf("export job %s: %w", id, e)
				}
			}
			return raw, nil
		case "failed":
			if wait || out != "" {
				return nil, fmt.Errorf("breakdown job %s failed; check status", id)
			}
			return raw, nil
		case "queued", "preprocessing", "transcribing", "analyzing":
			if !wait {
				if out != "" {
					return nil, fmt.Errorf("job %s is not completed", id)
				}
				return raw, nil
			}
		default:
			return nil, errors.New("unknown breakdown status")
		}
		if err := sleep(ctx, breakdownPollDelay(attempt, retryAfter, time.Now())); err != nil {
			return nil, fmt.Errorf("waiting for %s: %w", id, err)
		}
		var e error
		var headers http.Header
		raw, headers, e = api.c.DoJSON(ctx, client.RequestOptions{Method: http.MethodGet, Path: "/video-breakdown/jobs/" + id})
		if e != nil {
			return nil, fmt.Errorf("status %s: %w", id, e)
		}
		retryAfter = headers.Get("Retry-After")
	}
}

func (r breakdownResponse) export(dir string) error {
	sheet, e := base64.StdEncoding.DecodeString(r.Sheet)
	if e != nil || len(sheet) == 0 || r.VideoMD == "" || r.TimelineMD == "" || len(r.Breakdown) == 0 || len(r.Shots) == 0 {
		return errors.New("incomplete breakdown export")
	}
	files := map[string][]byte{"VIDEO.md": []byte(r.VideoMD), "timeline.md": []byte(r.TimelineMD), "breakdown.json": r.Breakdown, "contact_sheet.jpg": sheet}
	for name, md := range r.Shots {
		if !breakdownShotFile.MatchString(name) {
			return errors.New("invalid shot filename")
		}
		files[filepath.Join("shots", name)] = []byte(md)
	}
	shots := filepath.Join(dir, "shots")
	if e = os.MkdirAll(shots, 0700); e != nil {
		return e
	}
	if info, e := os.Lstat(shots); e != nil || !info.IsDir() {
		return errors.New("shots must be a directory, not a symlink")
	}
	for name, b := range files {
		if e = writeBytesAtomic(filepath.Join(dir, name), b); e != nil {
			return e
		}
	}
	return nil
}
