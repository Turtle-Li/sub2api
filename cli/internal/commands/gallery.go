package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

const galleryUsage = `ttapi gallery list [--channel featured|all|video|image|drama|digital_human|canvas] [--tag TAG] [--ratio RATIO] [--q TEXT] [--sort featured|latest|popular] [--limit N] [--offset N]
ttapi gallery publish --source TYPE:ID --title TITLE --channel CHANNEL [--subtitle TEXT] [--tag TAG] [--hide-prompt] [--accept-guidelines]
ttapi gallery withdraw PUBLIC_ID`

func (a *App) cmdGallery(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 || isHelpArg(args[0]) {
		return helpOutput{text: galleryUsage}, nil
	}
	cmd := args[0]
	fs := flag.NewFlagSet("gallery "+cmd, flag.ContinueOnError)
	parse := func() (helpOutput, bool, error) { return parseFlagSet(fs, args[1:], galleryUsage) }
	api := a.api(profile)
	switch cmd {
	case "list":
		q := url.Values{}
		for _, k := range []string{"channel", "tag", "ratio", "q", "sort"} {
			fs.Func(k, k, func(v string) error { q.Set(k, v); return nil })
		}
		limit := fs.Int("limit", 24, "每页 1–60 条")
		offset := fs.Int("offset", 0, "跳过作品数")
		if h, shown, err := parse(); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 || *limit < 1 || *limit > 60 || *offset < 0 {
			return nil, errors.New(galleryUsage)
		}
		q.Set("limit", strconv.Itoa(*limit))
		q.Set("offset", strconv.Itoa(*offset))
		return api.doJSONGet(ctx, "/gallery/items", q)
	case "publish":
		source := fs.String("source", "", "video_job、image_job、canvas_export 或 digital_asset，后接冒号和 ID")
		title := fs.String("title", "", "标题")
		subtitle := fs.String("subtitle", "", "副标题")
		channel := fs.String("channel", "", "video、image、drama、digital_human 或 canvas")
		var tags stringListFlag
		fs.Var(&tags, "tag", "题材，可重复，最多三项")
		hide := fs.Bool("hide-prompt", false, "不公开提示词")
		accept := fs.Bool("accept-guidelines", false, "确认已同意画廊发布准则")
		if h, shown, err := parse(); shown || err != nil {
			return h, err
		}
		kind, id, ok := strings.Cut(*source, ":")
		if !ok || strings.TrimSpace(id) == "" || strings.TrimSpace(*title) == "" || fs.NArg() != 0 || len(tags) > 3 {
			return nil, errors.New(galleryUsage)
		}
		switch kind {
		case "video_job", "image_job", "canvas_export", "digital_asset":
		default:
			return nil, errors.New("不支持的画廊来源")
		}
		switch *channel {
		case "video", "image", "drama", "digital_human", "canvas":
		default:
			return nil, errors.New("请选择画廊发布频道")
		}
		for _, tag := range tags {
			if strings.TrimSpace(tag) == "" || utf8.RuneCountInString(tag) > 16 {
				return nil, errors.New("标签须为 1–16 个字符")
			}
		}
		body, err := json.Marshal(map[string]any{"source_type": kind, "source_id": id, "title": *title, "subtitle": *subtitle, "channel": *channel, "tags": tags, "prompt_public": !*hide, "accept_guidelines": *accept})
		if err != nil {
			return nil, err
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{Method: http.MethodPost, Path: "/gallery/publish", Body: body})
		return raw, err
	case "withdraw":
		if h, shown, err := parse(); shown || err != nil {
			return h, err
		}
		id := fs.Arg(0)
		if fs.NArg() != 1 || id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%\\") {
			return nil, errors.New(galleryUsage)
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{Method: http.MethodDelete, Path: "/gallery/items/" + url.PathEscape(id)})
		return raw, err
	default:
		return nil, errors.New(galleryUsage)
	}
}
