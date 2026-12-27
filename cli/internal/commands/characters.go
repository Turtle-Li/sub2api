package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

type characterFlags struct {
	tokens                stringListFlag
	slots, mode, revision string
	noPrompt              bool
}

func registerCharacterFlags(fs *flag.FlagSet) *characterFlags {
	f := new(characterFlags)
	fs.Var(&f.tokens, "character", "角色卡 ID 或 @handle，可重复，最多 4 个")
	fs.StringVar(&f.slots, "character-slots", "", "逗号分隔的角色素材槽位")
	fs.StringVar(&f.mode, "character-mode", "", "auto、prompt 或 refs")
	fs.StringVar(&f.revision, "character-revision", "", "报价返回的角色版本")
	fs.BoolVar(&f.noPrompt, "no-character-prompt", false, "跳过角色提示词")
	return f
}
func (f *characterFlags) apply(body map[string]any) {
	if len(f.tokens) > 0 {
		body["characters"] = []string(f.tokens)
	}
	if f.slots != "" {
		body["character_slots"] = splitCSVTags(f.slots)
	}
	if f.mode != "" {
		body["character_mode"] = f.mode
	}
	if f.revision != "" {
		body["character_revision"] = f.revision
	}
	if f.noPrompt {
		body["no_character_prompt"] = true
	}
}
func (f *characterFlags) active() bool {
	return len(f.tokens) > 0 || f.slots != "" || f.mode != "" || f.revision != "" || f.noPrompt
}

const characterUsage = `ttapi characters (别名 char)
  list [--scope personal|team|team_shared] [--q 关键词] [--limit 数量]
  get <da_cc_ID|@handle>
  resolve <da_cc_ID|@handle> ... [--target image|video|tts|director] [--model ID] [--character-slots portrait,front]
  create --name 名称 [--handle 标识] [--portrait 图片] [--front 图片] [--side 图片] [--back 图片] [--sheet 图片] [--plate 视频]
  assemble --name 名称 [--turnaround 资产ID] [--plate-asset 资产ID] [--voice 声纹ID]
  update <da_cc_ID> [--name 名称] [--appearance 外观] [--style-tags 标签]
  upload <da_cc_ID> --slot 槽位 --file 文件
  delete <da_cc_ID>
`

func (a *App) cmdCharacters(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 || isHelpArg(args[0]) {
		return helpOutput{text: characterUsage}, nil
	}
	cmd, rest := args[0], args[1:]
	api := a.api(profile)
	if cmd == "upload" || cmd == "delete" {
		if len(rest) > 0 && !isHelpArg(rest[0]) && !strings.HasPrefix(rest[0], "da_cc_") {
			return nil, errors.New("请指定 da_cc_ 角色卡 ID")
		}
		return a.cmdAssets(ctx, profile, args)
	}
	get := func(token string) (json.RawMessage, error) {
		key := token
		var query url.Values
		if strings.ContainsAny(token, "/?#%") || token == "." || token == ".." {
			key = "by-ref"
			query = url.Values{"ref": {token}}
		}
		return api.doJSONGet(ctx, "/assets/"+url.PathEscape(key)+"/character-bundle", query)
	}
	fs := flag.NewFlagSet("characters "+cmd, flag.ContinueOnError)
	parse := func() (any, bool, error) { return parseFlagSet(fs, rest, characterUsage) }
	switch cmd {
	case "list":
		scope := fs.String("scope", "all", "访问范围")
		fs.StringVar(scope, "space", "all", "访问范围")
		query := fs.String("q", "", "名称或标识")
		limit := fs.Int("limit", 50, "结果数量")
		if h, shown, err := parse(); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, errors.New(characterUsage)
		}
		return api.doJSONGet(ctx, "/assets/characters", url.Values{"space": {*scope}, "q": {*query}, "limit": {strconv.Itoa(*limit)}})
	case "get":
		if len(rest) == 1 && isHelpArg(rest[0]) {
			return helpOutput{text: characterUsage}, nil
		}
		if len(rest) != 1 {
			return nil, errors.New(characterUsage)
		}
		return get(rest[0])
	case "resolve":
		flags := registerCharacterFlags(fs)
		for len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			flags.tokens = append(flags.tokens, rest[0])
			rest = rest[1:]
		}
		target := fs.String("target", "image", "目标用途")
		model := fs.String("model", "", "模型 ID")
		budget := fs.Int("prompt-limit-bytes", 8192, "提示词字节上限")
		limit := fs.Int("max-references", 0, "参考图数量")
		fs.StringVar(&flags.slots, "slots", "", "逗号分隔的角色槽位")
		if h, shown, err := parse(); shown || err != nil {
			return h, err
		}
		flags.tokens = append(flags.tokens, fs.Args()...)
		if len(flags.tokens) == 0 || len(flags.tokens) > 4 {
			return nil, errors.New("请指定 1 至 4 个角色")
		}
		payload := map[string]any{"target": *target, "model": *model, "prompt_limit_bytes": *budget, "max_references": *limit}
		flags.apply(payload)
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{Method: http.MethodPost, Path: "/assets/characters/resolve", Body: body})
		return raw, err
	case "create", "assemble", "update":
	default:
		return nil, errors.New(characterUsage)
	}
	id := ""
	if cmd == "update" && len(rest) > 0 && !isHelpArg(rest[0]) {
		id, rest = rest[0], rest[1:]
	}
	name := fs.String("name", "", "角色名")
	description := fs.String("description", "", "描述")
	tags := fs.String("tags", "", "标签")
	scope := fs.String("scope", "personal", "personal 或 team")
	fs.StringVar(scope, "space", "personal", "存储空间")
	team := fs.Int64("team-id", 0, "团队 ID")
	specKeys := map[string]string{"handle": "handle", "role-title": "role_title", "gender": "gender", "age-range": "age_range", "appearance": "appearance_prompt", "appearance-prompt": "appearance_prompt", "negative": "negative_prompt", "negative-prompt": "negative_prompt", "personality": "personality", "voice": "bound_voice_id", "voice-id": "bound_voice_id", "voice-asset": "bound_voice_asset_id", "voice-style": "voice_style_instruction", "turnaround": "bound_turnaround_asset_id", "plate-asset": "bound_plate_asset_id", "style-tags": "style_tags", "default-slots": "default_reference_slots"}
	if cmd != "create" {
		specKeys["plate"] = "bound_plate_asset_id"
	}
	for k, v := range specKeys {
		fs.String(k, "", v)
	}
	slots := []string{"portrait", "front", "side", "back", "sheet", "plate"}
	files := map[string]*string{}
	if cmd == "create" {
		for _, k := range slots {
			files[k] = fs.String(k, "", "本地素材路径")
		}
	}
	if h, shown, err := parse(); shown || err != nil {
		return h, err
	}
	if fs.NArg() != 0 {
		return nil, errors.New(characterUsage)
	}
	spec := map[string]any{}
	payload := map[string]any{}
	if cmd == "update" {
		if !strings.HasPrefix(id, "da_cc_") {
			return nil, errors.New("请指定 da_cc_ 角色卡 ID")
		}
		raw, err := get(id)
		if err != nil {
			return nil, err
		}
		var b struct {
			Asset struct {
				Spec map[string]any `json:"spec"`
			} `json:"asset"`
			Missing []string `json:"missing_bindings"`
		}
		if err = json.Unmarshal(raw, &b); err != nil {
			return nil, err
		}
		if b.Asset.Spec != nil {
			spec = b.Asset.Spec
		}
		if len(b.Missing) > 0 {
			return nil, errors.New("存在不可见的绑定，无法安全替换角色设定")
		}
	} else {
		if strings.TrimSpace(*name) == "" {
			return nil, errors.New("请指定 --name")
		}
		payload["space"], payload["team_id"] = *scope, *team
		for _, path := range files {
			if *path != "" {
				if info, err := os.Stat(*path); err != nil || !info.Mode().IsRegular() {
					return nil, fmt.Errorf("无法读取素材 %s", *path)
				}
			}
		}
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "name":
			payload["name"] = *name
		case "description":
			payload["description"] = *description
		case "tags":
			payload["tags"] = splitCSVTags(*tags)
		}
		if key := specKeys[f.Name]; key != "" {
			v := f.Value.String()
			if key == "style_tags" || key == "default_reference_slots" {
				spec[key] = splitCSVTags(v)
			} else {
				spec[key] = v
			}
			if key == "bound_voice_id" {
				delete(spec, "bound_voice_asset_id")
				delete(spec, "bound_voice_name")
			}
			payload["spec"] = spec
		}
	})
	if cmd == "update" {
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{Method: http.MethodPatch, Path: "/assets/" + url.PathEscape(id), Body: body})
		return raw, err
	}
	body, _ := json.Marshal(payload)
	raw, _, err := api.doJSON(ctx, client.RequestOptions{Method: http.MethodPost, Path: "/assets/characters/assemble", Body: body})
	if err != nil {
		return nil, err
	}
	var b struct {
		Asset struct {
			ID string `json:"id"`
		} `json:"asset"`
	}
	if json.Unmarshal(raw, &b) != nil || b.Asset.ID == "" {
		return nil, errors.New("建卡响应缺少角色 ID")
	}
	uploaded := false
	for _, slot := range slots {
		path := files[slot]
		if path == nil || *path == "" {
			continue
		}
		if slot == "plate" {
			slot = "plate_video"
		}
		if _, err = uploadDigitalAssetFile(ctx, api, b.Asset.ID, slot, *path, *name); err != nil {
			return nil, fmt.Errorf("已创建 %s，上传 %s 失败，可用 characters upload 补传：%w", b.Asset.ID, slot, err)
		}
		uploaded = true
	}
	if uploaded {
		return get(b.Asset.ID)
	}
	return raw, nil
}
