# TTAPI 画布与成片导出

含角色引用的画布使用 graph_version=5。角色锚点写入 note.character_ref，分镜 characters 省略时继承，传空数组时清空。

先查 `ttapi capabilities --module canvas --compact --json` 和 `ttapi canvas --help`。画布编辑本身不触发付费生成。
遇到 409 版本冲突，先 `canvas get` 刷新 `revision` 并核对他人的修改，不盲目覆盖。

## 导出 TT Cut v1.0 工程

CLI 2.3.2 起，`ttapi canvas export-ttcut "$canvas_id" --out ./film.ttcut --json` 写入 `project.json`。默认沿用画布画幅，缺省为 9:16，可用 `--aspect-ratio 16:9` 或 `1:1` 覆盖。帧率默认 30，另支持 24、25、60。优先读取已保存的镜头顺序，推断顺序时请复核候选 Take。

加 `--download-media` 将原片、配音、BGM 下载至 `assets/`，核对摘要后才标为 portable。默认 linked 仅保留受控资源路径，重新下载需登录且素材仍可用。未实测时长标为 estimated。此命令不提交生成或云端渲染。

分镜和视频节点可附加 `shot_size`（32 字）、`camera_move`（64 字）、`keyframe_prompt`（4000 字）和 `speaker`（64 字）。定帧描述与视频动作提示词分开填写。

## 建立与维护画布

```sh
ttapi canvas list --json
ttapi canvas create --title '分镜草稿' --json
ttapi canvas get "$canvas_id" --json
ttapi canvas patch "$canvas_id" --file ./patch.json --json
```

CLI 支持删除自己的画布（`ttapi canvas delete`，仅删画布本身，不删原图片与视频作品）及画布音频资产（`ttapi canvas audio-delete`）。执行前先查 `--help`，核实目标与影响并等用户明确确认。

## 分镜草稿：storyboard.json

可先用 `ttapi guide --topic director` 生成蓝图。手写时用当前画布的 `revision` 替换示例值。
分镜图 `graph_version` 至少为 3，含旁白 `narration` 或编排 `assembly` 时用 4。

```json
{
  "revision": 1,
  "graph_version": 4,
  "title": "极简黑色雕塑音箱概念广告",
  "shots": [
    { "title": "镜1 · 微距纹理", "prompt": "微距推轨掠过哑光黑金属微孔，仅自然环境声，no background music", "narration": "每一道纹理，都为纯粹而生。" },
    { "title": "镜2 · 静水涟漪", "prompt": "低角度弧轨推进，镜面黑水荡起同心涟漪，仅自然环境声，no background music", "narration": "听见低频，在静水间共振。" }
  ]
}
```

```sh
ttapi canvas storyboard "$canvas_id" --file ./storyboard.json --json
ttapi canvas get "$canvas_id" --json
```

`canvas bind` **仅用于提交新视频前**，为节点预占客户端生成的 `request_id`。提交时沿用这个 ID。
若 `ttapi video generate` 已完成，不要补做绑定；直接把已有 `video_id` 填入 `assembly.clips`。

```sh
ttapi canvas bind "$canvas_id" --node "$node_id" --request-id "$request_id" --revision "$revision" --json
```

## 逐镜组织声音

1. 每镜提示词写明「仅自然环境声与台词，不要背景音乐（no background music）」。无对白且 `supports_audio: true` 时，报价与生成都传 `--audio=false`。
2. 旁白按镜头分别合成，`tts generate --out ./voice.wav --board-id "$canvas_id"` 直存，或上传已有文件。把 `audio_asset_id` 填到节点或 `clips[i].voiceover_audio_id`。
3. 全片挂一首纯音乐 BGM，默认从 `0:00` 自然起播，结尾 2 秒渐弱。用 `ducking: true` 在旁白时压低配乐，避免人声被掩盖。
4. 挂载 BGM 时默认静音镜头原声，需保留轻微环境声用 `--video-volume 0.25`，保留对白等原声用 `--keep-video-audio`。不要叠加重复旁白。

```sh
ttapi canvas audio-upload --file ./voice_shot1.wav --board-id "$canvas_id" --kind tts --title '镜1旁白' --json
ttapi canvas audio-list --board-id "$canvas_id" --json
# 仅在确认删除后
ttapi canvas audio-delete "$audio_asset_id" --json
```

## 云端拼接：export.json

将占位符换成真实节点、视频、逐镜旁白和 BGM 资产 ID。`transition` 取 `none` 或 `fade`，作用于切入该镜的入场过渡，仅 `i > 0` 生效，`transition_ms` 单位为毫秒。

```json
{
  "assembly": {
    "aspect_ratio": "16:9",
    "resolution": "720p",
    "fit_mode": "cover",
    "align_climax": true,
    "climax_shot_index": 1,
    "clips": [
      { "node_id": "<node1_uuid>", "video_id": "<video1_uuid>", "enabled": true, "video_volume": 0, "voiceover_audio_id": "<tts1_asset_uuid>", "voiceover_volume": 1.0 },
      { "node_id": "<node2_uuid>", "video_id": "<video2_uuid>", "enabled": true, "video_volume": 0, "transition": "fade", "transition_ms": 500, "voiceover_audio_id": "<tts2_asset_uuid>", "voiceover_volume": 1.0 }
    ],
    "bgm": { "audio_id": "<bgm_asset_uuid>", "volume": 0.25, "fade_out_ms": 2000, "loop": true, "ducking": true }
  }
}
```

`--climax-shot` 是 `assembly.clips` 的 **0 基索引**，`1` 指第二镜。高潮对齐与手动起播偏移 `--bgm-start-offset-ms` 互斥。
按需要选一种导出方式；已提交时用原 `export_id` 查询和下载。

```sh
# 使用已有画布编排
ttapi canvas export "$canvas_id" --bgm-asset-id "$asset_id" --wait --out ./final.mp4 --json
# 或按文件编排并对齐第二镜高潮
ttapi canvas export "$canvas_id" --file ./export.json --bgm-asset-id "$asset_id" --climax-shot 1 --align-climax --wait --out ./final.mp4 --json
ttapi canvas exports "$canvas_id" --json
ttapi canvas export-get "$canvas_id" "$export_id" --json
ttapi canvas export-download "$canvas_id" "$export_id" --out ./finished.mp4 --json
```
