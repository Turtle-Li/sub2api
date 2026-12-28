# TTAPI AI 导演：从创意到分镜

可重复传 --character @标识。带角色的分镜使用 graph_version=5，授权信息由服务端写入。

先查 `ttapi capabilities --module director --compact --json` 和 `skill.agent_policy`。
导演仅用永久余额（团队成员优先走团队公账，个人余额为 0 属正常，以 `quote.billing` 为准）。输入、缓存、输出的每百万 token 价格和倍率以实时返回为准，报价是估算区间。
以下示例按任务选用，不要整段执行。每次生成、润色或咨询前先按相同参数 `quote` 或 `--dry-run`，结合估算区间与 `billing` 状态请用户确认费用后再提交。

## 从剧本拆出角色、场景和分场

CLI 2.3.2 起，`director breakdown` 对应 `script_breakdown`。选用 `--prompt` 或 UTF-8 `--file`，文件最多 64 KiB，正文最多 12,000 字。默认 `comic_drama`（AI 漫剧），也可用 `short_drama`（竖屏短剧）、`anime` 或 `cinematic`。每场默认 6 镜，可指定 1–8 镜。

```sh
ttapi director breakdown --file script.txt --preset comic_drama --shots 6 --dry-run --json
# 用户确认报价后再执行
ttapi director breakdown --file script.txt --preset comic_drama --shots 6 --out breakdown.json --json
```

`--out` 只保存拆解结果。核对角色和场景后，将选定的 `episodes[].storyboard_brief` 作为下一次 `director storyboard --prompt` 的输入，单独报价。只有 storyboard 支持 `--apply`。拆解不会创建角色卡或绑定声纹。

## 从一句话规划多镜头短片

用 `storyboard` 生成角色与画风锚点、逐镜提示词和旁白，以及 BGM、字幕、片尾包装参数。
先核对可用模型、风格预设和镜头数限制。省略 `--model` 使用当前默认模型；要切换模型，在报价和执行时都指定同一个可用 ID。

```sh
ttapi director capabilities --json
prompt='暴雨霓虹夜巷，黑风衣侦探发现发光怀表'
ttapi director quote --mode storyboard --prompt "$prompt" --preset cinematic --shots 4 --board-id "$canvas_id" --json
```

用户确认费用和目标画布后，用 `--board-id` 配合 `--apply` 原子写入已有画布：

```sh
ttapi director storyboard --prompt "$prompt" --preset cinematic --shots 4 --board-id "$canvas_id" --apply --json
```

如需先审阅，改用本地输出，不要再生成一遍。以下为指定模型的另一项任务：

```sh
ttapi director quote --mode storyboard --model "$director_model" --prompt '极简陶瓷咖啡杯清晨拉花广告' --preset commercial --shots 3 --json
# 确认后执行
ttapi director storyboard --model "$director_model" --prompt '极简陶瓷咖啡杯清晨拉花广告' --preset commercial --shots 3 --out ./storyboard.json --json
```

检查服务端校验后的 `graph_version: 4` 蓝图和 `storyboard_request`。手动落盘、绑定素材和成片模板见 `ttapi guide --topic canvas`。

## 优化提示词与诊断画布

`optimize` 可直接接收提示词，也可定位画布节点，结合脱敏后的设定便签统一画风。
`assist` 适合向导演询问节奏、转场或具体修改建议。每条命令独立报价，先加 `--dry-run` 预估，再经用户批准去掉该参数。

```sh
ttapi director optimize --prompt '咖啡杯特写' --action camera --board-id "$canvas_id" --dry-run --json
ttapi director optimize --board-id "$canvas_id" --node "$node_id" --action style --instruction '冷青电影色调' --dry-run --json
ttapi director assist --prompt '给当前画布第 2 镜增加情绪转折与运镜衔接建议' --board-id "$canvas_id" --dry-run --json
```

导演蓝图不代表已生成素材。生图、生视频、配音和配乐分别查能力、报价、确认后再提交。
