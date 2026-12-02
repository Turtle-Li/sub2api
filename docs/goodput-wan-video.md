# GoodPut Wan 3.0 标准版接入

## 参数与价卡

使用 GoodPut 标准版 `wan/wan3.0-video`，不直连百炼，不接 Prime。复用异步 `POST /v1/videos`、`GET /v1/videos/{id}` 和 `/content`。见 [GoodPut 模型卡](https://goodputai.cn/zh-CN/models/wan/wan3.0-video)、[Videos API](https://goodputai.cn/zh-CN/docs/video-generation) 和 [百炼参数参考](https://docs.bailian.console.aliyun.com/zh/model-studio/wan3-video-generation-api-reference)。

- 文生不传 `media`；图生用 `first_frame`；首尾帧使用 `media: [{"type":"first_frame","url":"…"},{"type":"last_frame","url":"…"}]`。首尾各最多一张，尾帧不能单独提交。公网 URL 或内联图片均可，Sub2 整份请求最大 8 MiB。`input_reference` 是 API 的首帧简写，进入 GoodPut 前统一成 `media.first_frame`。
- `seconds` 支持 2–30 整秒，默认 5，不开放智能时长。`size` 默认 `1280x720`；480P/720P/1080P 各接受横、竖、方、4:3、3:4 的推荐尺寸。帧输入时实际画幅跟随输入图，`size` 仍选择计费档位。`seed` 可选 0–2147483647；API 和工作台均接受可选布尔 `audio`、`prompt_extend`、`watermark`；省略时沿用渠道默认值，不影响尺寸秒数报价。见[工作台参数契约](../backend/dev-docs/video-studio-optional-parameters.md)。首版不接通用参考素材，特别是不接会额外计费的输入视频。

以下为 2026-12-02 保存的价格，均为每计费秒；工作台以当前用户目录中相应尺寸的确认为准：

| 标准版档位 | [百炼原价](https://help.aliyun.com/zh/model-studio/wan3-0-video) | GoodPut 进货成本上限 | 本站 1× 售价 | 5 个计费秒的本站价 |
| --- | ---: | ---: | ---: | ---: |
| 480P | 0.30 | 0.15 | 0.33 | 1.65 |
| 720P | 0.60 | 0.30 | 0.67 | 3.35 |
| 1080P | 1.20 | 0.60 | 1.33 | 6.65 |

本站售价按标准 H3 的售价与成本上限之比（0.20 ÷ 0.09，约 2.22 倍）逐档取到分。只调整精确模型的售价，不调整用户倍率，也不放宽派单成本上限。

万相在用户工作台只展示已确认的本站报价。上表的百炼价仅供运营对照，不作为第二行价格、折扣或缺档时的替代值。例如标准倍率 720P 显示 0.67 点/秒，5 秒最高冻结 3.35 点；切换清晰度或时长后使用对应档位的报价。

## 分组与结算

- H3 与标准万相共用已有的 GoodPut 视频账号 **#256**，不复制上游 Key。账号映射只允许 `minimax/h3`、`minimax/h3-fast`、`wan/wan3.0-video`（或其非空子集）精确同名，不得使用别名或通配符。下游仍分组：#46 的 H3 白名单不加万相；**#48 `Wan 3.0 视频`** 只允许 `wan/wan3.0-video`，独立使用本组 `video_model_prices` 三档售价，不回落到上游成本、组通用价或其他模型价格。
- #48 按公开 `standard` 钱包组配置。普通用户在工作台使用自己的钱包；需要 API 时自行在「管理生视频 Key」勾选此渠道，不需要逐人加白或由管理员代发 Key。已有公开组限制、账号状态、余额、报价确认及原任务归属不变。部署兼容[迁移 296](../backend/migrations/296_goodput_wan_video_durations.sql)和混合账号映射的版本后，按[发布流程](../deploy/README.md)保留 #256 的原绑定、追加 #48，配置 `gateway.goodput_video_wan_group_id` 和 `gateway.goodput_video_wan_enabled`。用普通身份同时读工作台报价和 Key 渠道；保存价卡、账号发现和真实履约是不同证据。
- 工作台后端以 `provider: "wan"`、`label: "万相 3.0"` 发布参数。`size_quotes[size][seconds]` 是指定尺寸的报价；省略 `size` 时才用 `quotes[seconds]`（720P）。`quote_id` 绑定整张价格表、用户、分组和币种；提交重新校验该尺寸的金额。不认识 `size_quotes` 的旧页面不可开放 Wan 入口。前端接线由项目指定执行方完成：登记 Wan 模型、按已选尺寸显示报价，并在模型、尺寸或价格变更时要求重新确认；本次不改前端。
- 只向 GoodPut 派发一次。640×480 和 832×480 等同档画幅共享每秒价，结算只信完成回执 `usage.duration_seconds` 和 `usage.SR`（示例为数字 `480`），两者必须在报价范围内且分辨率档位与原单一致。缺少用量、档位不同或超报价时保留冻结进入审核，允许原授权取片，不自动扣款、退款或重发。明确失败释放冻结。历史任务用原价快照。
- 停新单与回退二进制是两步：先关万相新单，保留组、账号、原回执及账本，处理在途/待核单并保留交付窗口。优先回退到同样支持混合映射的制品；如须回退到不支持它的版本，排空后先在兼容版本上恢复 #256 的原 H3 映射和绑定、核对 #46，再恢复旧组准入和启动配置。混合映射存在时不可直接让旧版本接流；不要覆盖并发变更或回滚数据库。

## H3 调价（独立变更）

更新既有 #46 分组的 `model_pricing`，将配置稿 `h3.model_pricing_entry` 合入为精确 `minimax/h3` 价卡，计费模式为 `video`。每单位是一个计费秒；`per_request_price: 0.20` 是旧字段名，不表示整单 0.20。保持卡片 `currency: "USD"`（标准 OpenAI 钱包参考价单位），1× 时 5 个计费秒扣 1.00 点；不修改分组倍率或个别用户的倍率。

先读取并保留原 `model_pricing`。如旧卡同时包含 `minimax/h3` 与 Fast，仅从旧卡移除 `minimax/h3`，保留 Fast 的其他字段和分组通用价；不能将整列价卡替换成单条，也不能只改 `video_price_720p`。保存应走现有分组管理更新，触发鉴权快照失效。不改分组授权、账号映射、WorkBuddy 优先或 GoodPut 兜底，不重算历史订单。回滚只恢复原 `model_pricing`，并确认期间没有需要保留的并发改动。

2026-12-02 线上读回：标准 H3 新报价为 5 秒 1.00 CNY、10 秒 2.00 CNY，Fast 仍为 0.15/计费秒。另在 Muse #27 单独调整视频价卡与旧 720P 回退价至 0.10/计费秒；工作台目前按固定 6 个计费秒报价、结算，即 0.60 CNY/次，不按成片实长计费。上述改价未触发生成，也未重算历史订单；Wan 未做付费实单验证。
