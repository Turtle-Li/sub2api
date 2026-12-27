# TTAPI 角色卡

先运行 `ttapi characters list --json` 查看本人可用的角色。团队共享卡不自动授予绑定素材和声纹的使用权。
`char` 是 `characters` 的别名。使用 `ttapi capabilities --module characters --json` 查询能力，角色列表按当前用户实时读取。

## 如何选择

| 需求 | 操作 |
| --- | --- |
| 从本地图片建卡 | `characters create` 支持 --portrait、--front、--side、--back、--sheet、--plate |
| 复用已有三视图、底片、声纹 | `characters assemble --name 名称 --turnaround ID --plate-asset ID --voice ID` |
| 查看角色可用性和图序 | `characters resolve` 查看 ready_for、blocking、merged.references 和 dropped |
| 只用文字或只用参考图 | 选择 --character-mode prompt 或 refs，默认 auto。--no-character-prompt 跳过角色提示词 |
| 调整或补传 | `characters update` 或 `characters upload ID --slot front --file 文件` |
| 删除指定角色 | 经用户确认后执行 `characters delete ID` |
| AI 导演分镜 | `director storyboard --character @青` 写入 v5 角色锚点与分镜引用 |
| 爆款复刻 | `breakdown clone JOB --style organic --character-card @青`，旧参数 --character 仅表示文本 |

## 三个标准用法

1. 建卡并核对素材

```sh
ttapi char create --name 青 --handle 青 --portrait portrait.png --front front.png --appearance "黑发，白色外套" --json
ttapi char get @青 --json
```

2. 多角色参考图报价

```sh
ttapi char resolve @青 @林 --target image --character-slots portrait,front --json
ttapi image quote --model "$IMAGE_MODEL" --prompt "二人在码头相遇" --character @青 --character @林 --json
```

3. 数字人和配音分别报价

```sh
ttapi video quote --model nova --character @青 --ref-audio speech.wav --json
ttapi tts quote --model "$TTS_MODEL" --character @青 --text "你好" --json
```

Echo 用视频底片，Nova 用人像。数字人只接受一个主体，必须显式指定驱动音频，不自动合成配音。显式 --voice 优先。
报价后核对费用与 resolved_characters。获准提交时保留原参数并用 --character-revision 传回 character_revision。最多 4 个角色，检查 prompt_truncated 和图序。不要自动重放状态不明的付费请求。

## 错误处理

| 错误码 | 处理 |
| --- | --- |
| CHARACTER_NOT_FOUND | 核对身份、空间与授权 |
| CHARACTER_HANDLE_AMBIGUOUS | 从 candidates 选择 da_cc_ ID |
| CHARACTER_CHANGED | 重新报价并核对变更 |
| voice_inaccessible | 重新获得声纹授权，或显式选择其他可用声音 |
| plate_inaccessible / turnaround_inaccessible | 检查源资产的团队共享权限 |
