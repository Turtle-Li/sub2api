# 生图与视频管理：后台与报价接口

接续原管理员 `/admin/image-models`，不另建一个价卡系统。运营配置只针对已接入的模型；账户、上游 URL、渠道优先级、分组授权和新适配器仍各归原入口。H3 只有一条目录项，优先中转与回退不出现在用户界面。H3 Fast 不重新开放，可灵 3.0 与 Wan 3.0 各有自己的条目。此文件是本地接口交接，不代表已上线或已生成视频。

## 可独立保存的两类设置

### 工作台开关与官方原价

`GET /api/v1/admin/media-studio/model-policy` 返回面板 `data`：

```json
{
  "policy": {
    "revision": "<opaque-64-character-value>",
    "models": {"image": {}, "video": {}}
  },
  "video": {
    "enabled": true,
    "models": [{"id": "wan/wan3.0-video", "label": "万相 3.0", "group_id": 0, "dispatch_enabled": false, "price_storage": "video_model_prices", "price_tiers": ["480p", "720p", "1080p"], "official_price_tiers": ["480p", "720p", "1080p"]}]
  }
}
```

- 生图仍用现有目录和分组接口；工作台钱包分组取 `/admin/image-studio/wallet-group`。视频的 `group_id` 是配置关联（`0` 表示未固定）；Muse 未固定时仍可能使用已授权的独立 Muse 组。`dispatch_enabled` 只反映本地启动与路由设置，不表示分组存在、账号可用、已授权或实测成功。状态文案应把「工作台已暂停」「运行时未配置」「配置允许，未实测」区分开。
- 按 `policy.models[kind][id]` 叠加开关与原价；没有覆盖时默认为开启。只预填下列同口径参考价，可显式清空。不要使用历史订单、内部渠道或定价猜测作为候选模型。
- `PUT /api/v1/admin/media-studio/model-policy` 保存一项。提交 `{"expected_revision":"…","kind":"video","model":"wan/wan3.0-video","policy":{"disabled":false,"official_prices":{}}}`；`official_prices` 必传，空对象代表移除此模型全部官方原价；只改开关时带回现有原价。成功的 `data` 是新 `{revision, models}`，而不是再次套一层 `policy`。`409 MEDIA_STUDIO_POLICY_CHANGED` 要求重读再确认，不自动重放修改。
- 原价条目：`{"amount":0.30,"currency":"CNY","unit":"second","source_name":"阿里云百炼（华北 2 · 北京）","source_url":"https://help.aliyun.com/zh/model-studio/wan3-0-video","verified_on":"2026-11-22"}`。图片档位键 `1K/2K/4K`，单位 `image`。视频原价行读 `official_price_tiers`，**不取存本站价的 `price_tiers`**：两者在 H3 分别是官方 `768p` 和内部兼容 `720p`，在 Muse 分别是 `default`（可比整单参考，单位 `video`）和 `720p`。Wan 和可灵两组键相同，单位 `second`。`CNY`/`USD` 是**官方标价币种**。核实来源、版本、地区、档位和计费口径；不要录优惠期、进货价、未验证的币种换算或未计入必要条件的公开价。
- 仅全部权限管理员能读写。关闭模型从生图／视频工作台目录隐藏并拒绝相应新单；不会启用或阻断独立公开 API，不改账号、分组白名单或授权。历史任务、下载、对账及已存在幂等请求维持原契约。配置读失败时不放行新单。

### 本站实际计费的价格

读取既有 `GET /api/v1/admin/groups/:id`；用 `PUT` 同一个地址保存**原计费字段**，不把本站价放进 `official_prices`。提交打开编辑器时的**原始字符串** `expected_updated_at: group.updated_at`，不要转成浏览器时间对象而丢掉亚毫秒精度。`409 GROUP_CHANGED` 保留草稿并要求刷新。不同配置项分别保存，不能把只成功一部分描述为全部成功。

- 生图工作台钱包：确切 `model_pricing`，币种字段 `CNY`、模式 `image`（兼容既有 `per_request`），每张基础价取 `per_request_price`，`intervals[].tier_label` (`1K/2K/4K`) 的 `per_request_price` 优先。不把 API 组的 `image_price_*` 冒充工作台价。旧生图分组默认价、共享白名单、绑定账号继续留在高级区域。
- Wan：只更新现有 `video_model_prices["wan/wan3.0-video"]` 各档每计费秒，不改组上通用 `video_price_*`。与 H3 共用 GoodPut 账号但独立绑定组、白名单和价卡；公开组按普通用户既有绑定规则准入，不需要逐人授权。价格编辑器不替代运行时接入。
- H3、可灵、Muse：独立分组的精确 `model_pricing` 视频卡（通常 `USD` 来源参考、`video` 模式）。`per_request_price` 在该模式是**每计费秒**；`intervals` 同档 `tier_label` 的 `per_request_price` 仅在该档已有或确需覆盖时更新。编辑器显示配置价与来源；现行回退价、倍率、用户折扣可能不同，不能把配置价标为最终扣费。H3 标准版、Muse 和 Wan 的配置记录及 H3/Fast 拆卡规则见 [GoodPut Wan 接入](../goodput-wan-video.md#h3-调价独立变更)。
- 不发送其他分组字段。提交价卡数组／映射时从当前读到的完整值合入，保留所有别的模型、细分档、倍率和顺序。如果目标与其它模型共用已有价卡，须把目标 ID 从共享卡拆出，保留其它 ID 和原字段；不能把整张 H3/Fast 共用卡改成 H3 新价。对不能安全解释的旧卡只展示并跳原分组高级配置。
- 调价只影响新报价，视频已有 `quote_id` 返回 `409` 后必须重新确认。已入账和已冻结订单继续使用原计费快照，不重新扣款。

## 用户侧价格展示

`/image-studio[/wallet]/batches/models` 的 `data[].official_prices` 以已报价图片档位为键，`/video-studio/models` 的 `items[].official_prices` 以**选中 `size`** (例如 `832x480`) 为键。两者都可能缺失。字段是同口径的官方人民币原价，和既有 `prices` / `size_quotes` / `quotes` 完全分离。USD 可备查但没有经确认的比较汇率，首版不进入用户折扣，不能使用结算兼容字段换汇或取进货价。

- 实付写作「点」。计算折扣使用文档确认的常规充值面值 `¥1 = 1 点`（不含赠送），不是说余额就是人民币。把这一口径放在价格说明中。官方原价用 `¥` 及真实单位，可点击来源或查看日期。
- 生图：取当前账号、模式、模型、分辨率的 `prices[size]` 实际单张报价。报价有区间如实显示；只有区间上端也低于原价才能承诺便宜，显示折扣区间或不打固定折数，不能拿最低价代表所有账号。
- 视频：选择了尺寸就用 `size_quotes[size][seconds]`；若 `size_quotes` 存在但当前尺寸或时长未报价，必须禁止确定，不能回落到 720p。只有没有尺寸专价表，或请求按契约明确省略 `size` 使用默认尺寸时，才用 `quotes[seconds]`。秒单价用确认金额 ÷ 计费时长，整单用确认金额；`unit=video` 不除秒数。自动时长不从未知成片秒数推价。保持真实报价冻结、失效重新确认和结算说明。
- 有 `comparison_material_modes` 时，只在当前材料模式列入其中才展示原价与折扣。H3 只对 `text`、`first_frame`、`first_last_frame` 提供可比原价，不用于 `references`；输入视频与超出免费张数的图片可能另计费。该字段由目录生成，不能写入管理员原价。
- 只有实际报价严格低于原价时标折扣。没有同档官方参考只显示本站价；齐价或高于原价不显示折扣或节省。示意：Wan 480p 原价 **¥0.30/秒**，实际报价 5 秒 **1.20 点**，本次 **0.24 点/秒（官方原价 8 折）**。不是线上售价，也不是让所有模型一律 8 折。百炼价目表目前另列限时 7 折，不能写成「比官网当前价便宜」。Wan 三个档只预填官方参考，不改原有本地计费配置稿或线上价。
- Wan 使用独立档位与尺寸，支持首帧和首尾帧；按 [本地接入契约](../goodput-wan-video.md) 选择参数。前端必须实现尺寸报价校验才允许开放该入口。本次不需要生成单来演示对比。

首批参考价（2026-11-22），只在工作台有同档真实报价时发布，不改变本站售价：

| 模型 | 原价 | 口径 |
| --- | --- | --- |
| [万相 2.7 标准](https://help.aliyun.com/zh/model-studio/wan2-7-image) / [Pro](https://help.aliyun.com/zh/model-studio/wan2-7-image-pro) | ¥0.20 / ¥0.50 每张 | 百炼北京 1K/2K |
| [Wan 3.0 标准](https://help.aliyun.com/zh/model-studio/wan3-0-video) | ¥0.30 / ¥0.60 / ¥1.20 每秒 | 百炼北京 480p/720p/1080p，不含输入视频；[价目表](https://help.aliyun.com/zh/model-studio/model-pricing)另列活动价 |
| [MiniMax H3 标准](https://platform.minimax.cn/docs/pricing/overview) | ¥0.50 每输出秒 | 中国大陆 768P，限文生、首帧、首尾帧；不是 Highspeed 或 Lite |

[火山方舟下线公告](https://docs.volcengine.com/docs/ark/model-deprecation-notice) 将 `doubao-seedream-5-0-lite-260128` 列入 2026-11-24 14:00（UTC+8）关停批次，不预填其历史价 ¥0.22/张，不修改其路由或替换模型。Seedream 5.0 Pro 官方价随参考图和输出像素变化，目前不预填。可灵未确认与接入的带声 720P 模式可比的官方原价，不借用其他渠道价。

## 前端实现

- 原管理入口 `/admin/image-models` 显示为「生图与视频管理」。生图目录用已绑定钱包组的 `/admin/groups/:id/image-models` 候选，不用普通用户目录反推管理员条目；未绑组时不读策略或候选。视频目录从管理接口读取，不重开 Fast，不暴露 H3 内部渠道。原生图钱包、共享分组与账号入口保留在默认收起的高级区。
- 模型行有「启停与原价」「编辑本站价」两个独立入口。政策保存只改此模型的工作台启停和显示参考，价卡保存只改对应分组的精确档位；没有有效固定组不可编辑本站价。暂停项留在目录，可原处恢复。切换媒体标签保留正在编辑的内容；切换同类编辑器、手动刷新或离开管理页时保护未保存草稿。
- `409` 时不自动重放。策略编辑器显式重读后合入已编辑字段、保留其他字段的新值；分组价卡合入已编辑档位。若重读后旧卡不可安全拆分，则保留草稿供查看，不提供写入。两个编辑面板的成功提示明确本次未改变另一类设置。
- 应用代码在 `codex/workbuddy-video-routing` 工作树。视频按当前尺寸和时长报价，缺档则禁止确认；图像对比只改 Sub2 宿主，固定上游画廊、任务与素材组件不变。集合根 `artifacts/media-management-gemini-20261122-workbench.html` 是 Gemini Neon High 的离线设计，不读写应用接口，不代表线上售价。

## 验证与回滚

2026-11-23 本地回归：管理页、视频与生图工作台 Vitest 32 个文件、321 项通过；`pnpm typecheck`、构建与相关 ESLint 通过。Go 默认和 `-tags=unit` 的相关回归以 `-race -shuffle=on -count=1` 通过，覆盖并发保存、目录与原价格式、只影响工作台新单及 WorkBuddy 路由和历史行为。

真实页面用回环夹具在 1440px 桌面、390px 手机及明暗主题核对：目录与高级区、Wan 尺寸与时长联动、缺价禁确认、齐价不打折、H3 参考图模式不显示原价、图片报价区间不误贴折扣。价卡保存验证 `GROUP_CHANGED` 人工重读、只改目标档以及 H3 与 Fast 拆价。策略保存验证生图暂停后恢复、跨标签保留草稿、`MEDIA_STUDIO_POLICY_CHANGED` 人工重读与字段合并，以及 Wan 官方原价变化只更新前台参考、不改本站价。复现脚本、屏幕截图和夹具见集合根 `artifacts/media-management-qa-20261123/`。生成请求为零，不代表已部署、生产价格已改或首尾帧效果实测。

回滚前若已有依赖这些新工作台停用开关的运营需求，应先停止新流量或恢复原配置策略，再使用不认识策略的旧版本；保留所有价卡、设置和订单数据。目录管理本身无需迁移。完整工作台还包含 [294：专用 Key](../../backend/migrations/294_studio_agent_keys.sql)、[295：WorkBuddy 任务](../../backend/migrations/295_workbuddy_video_jobs.sql)、[296：万相时长](../../backend/migrations/296_goodput_wan_video_durations.sql)、[297：WorkBuddy 账单复核](../../backend/migrations/297_workbuddy_video_review.sql)。不要替换已经发布的 291–293。
