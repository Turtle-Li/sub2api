# Model Dispatch Center · 独立控制面

SQLite v3 首次打开 v2 库时在单个事务中增量升级，保留历史发布、稳定时钟、配额和原待审卡，不重跑 v2 的旧状态转换。**旧程序不能直接复用升级后的数据库**；回退前保全升级前备份和后续审批事实，并与主站对账。`/readyz` 增加启动对账门禁；回环只读接口 `/api/video-availability` 区分声明档位、上游报价和仍需主站核验的可售路由。

**部署前置门禁：在国内 4C4G 节点落地前，必须按 `infra-credential-registry` 复核项目登记、目标主机、系统用户、已共存业务、端口、网络出口、备份权限与回滚控制路径。未有该服务的项目级授权与脱敏记录时停止。严禁改动已有服务、复用未经批准的凭据或直接部署工作分支。** 此目录仅提供离线构建与安装模板，不包含目标主机、生产路径映射或上线授权。

## 审批与防漂移

- 每个发布域在同一轮收集就绪项：一项沿用单卡，两项及以上合成批卡。新增且未去重的拦截原因随卡展示；仅有异常则合并通知。审批窗口不超过 4 小时，也不晚于最早到期的 Plan。
- 批卡的批准和跳过只作用于未决项，事件和决定一起入库。每项执行前重新读取主站和上游、按最新版本重新预检，只有目标模型、SKU、授权、价卡、有效倍率和预检结论未漂移才允许串行提交。未确定的写入只查事实，不重发；整批决策和核验结束才汇总回执。原生飞书支持执行后刷新，网关模式依赖回调返回的新卡与最终回执。
- 视频参考上限为零时，只有素材标记变化不会触发路由审批。原有仅无视频通道的档位沿用已批准覆盖范围；不向新档位或原本支持参考视频的档位放宽。该兼容仅用于控制面核验，不修改模型声明，不能绕过主站独立的逐档路由预检。

### CC 视频每日价格审核

默认开启 `VIDEO_DAILY_AUDIT_ENABLED=true`，每天上海时间 `VIDEO_DAILY_AUDIT_HOUR=9`（0–23）巡检一次。当天错过整点会补跑。仅可写且对账完成的主节点执行。开启时将本地 SQLite `meta` 中的 `daily_price_audit:force` 置为 `1` 可触发额外一次；成功后自动清除。查看 `daily_price_audit:last_date` 和 `daily_price_audit:last_summary` 确认结果。读取失败不记成功，下轮重试。

巡检按实时成本和分组倍率检查所有在售及灰度模型的曲线、30% 成本加价地板、分辨率倒挂、长片虚高、按秒恢复和纯按次步长。正常也发飞书摘要。人工卡或锁定卡只提醒。托管卡修复进入 L2，批准前不写价，证据变化需重新审批。原价倒挂或高于 3.60 倍的严重异常须经主站独立复算，修复后全档合规才可获得新增冷却豁免。单纯步长重平衡允许短片降、长片升，仍执行 24 小时调价及 7 天降价冷却。通道新增、缺失、恢复和暴涨沿用原有稳定性门禁。

### CC 视频停售、恢复与清理

- **停售不删配置**：连续至少 6 次有效采样且单档缺失满 1 小时、整模型缺失满 `DISPATCH_VIDEO_DELIST_CONFIRM_HOURS`（默认 6 小时），分别归档档位或下架整模型。`auto_unavailable` 独立于 L1，仅允许纯停售；不写售价、不删 SKU。单模型全通道连续缺失 3 次时通过飞书预警，通道恢复后解除并通知。巡检目录与上游瞬断各最多尝试 3 次，退避 2 秒、4 秒。普通停售及证据恢复撤销不推送，批量异常、资金、目录同步和真实任务事故仍告警。
- **恢复**：归档 SKU 回归后观察至少 6 次、满 1 小时，走 L2 恢复。沿用原型号、SKU 和安全原价；需调价时受 30% 加价地板、人工价卡、价锁及冷却约束。整模型恢复只恢复原授权，不扩大分组范围。
- **清理**：`VIDEO_ARCHIVE_RETENTION_DAYS` 默认 7 天，仅接受 7–90 的整数，超出范围拒绝启动。上游再现会重算连续缺失时间。到期仍未恢复，只发飞书 L2 确认，含清理的批卡必须逐项批准。同一模型逐档排队，其他档位到期不打断在途审批或活跃 SKU 的稳定计数。送达后用 SQLite `meta` 按模型、档位和归档时间去重，拒绝、过期或审批依据变化后保留配置，不按天重发。执行前重取上游与 Core 目录；证据变化、冲突或过期均拒绝清理。档位仅删除对应归档配置和价卡项；整模型仅永久归档并撤下公示。历史任务仍按原所有权、有效期和存储策略访问。
- **版本门禁**：无新增 SQL 迁移。先升级全部 Core gateway/worker 至注册表能力 3，再启用新版控制面；先核对现有显式租约配置。回退前关写、排空并核对待审与在途发布，保留 SQLite 审批事实；仍有 v3 数据时只能使用兼容二进制，或经独立审批与核验恢复兼容 revision 及其对应价卡，不得直接降级。

## 构建与运行

在本模块根目录使用 Go 1.27。无需 C 编译器即可构建 Linux 程序；本机竞态检测另需支持 race 的工具链。

```sh
go mod verify
go test -race ./...
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/dispatch-center
file dispatch-center
```

- `cmd/dispatch-center` 只启动本地 HTTP 服务、续约和 Watcher。`internal/mainclient` 负责全部九条冻结 API；`internal/store` 单连接 WAL 镜像。`internal/kernel` 做稳定窗口、风险门、审批发布及影子对账，不解析价格卡。`internal/plugins` 负责 CC 与 LLM 语义、计算和回读比对。协议以主仓冻结的 `MODEL_DISPATCH_CENTER_CONTRACTS.md` 为准。
- 选择一种运行方式。systemd：仅在获批目标上创建无登录用户/组 `model-dispatch`，安装二进制至 `/usr/local/bin/dispatch-center`（root 拥有，0755），复制 `deploy/systemd/model-dispatch-center.service` 至管理员 unit 目录。创建 root 拥有、服务用户可穿越的 `/etc/model-dispatch-center`；`install -m 0600 deploy/config/env.example /etc/model-dispatch-center/dispatch.env` 后由获准的秘密注入流程填充。Git 不保存 0600，必须在目标重新设定；单元会检查属主和权限。状态目录由 systemd 建立，限额见 unit。核验 `systemd-analyze verify` 后才可由运维按审批执行 daemon-reload 和 enable --now。回退先关主站写、停本服务，再换回兼容二进制，不回退主站数据库。
- 容器：`docker build --platform linux/amd64 -f deploy/Dockerfile -t model-dispatch-center:local .`。持久卷挂到 `/state`，给镜像内 dispatch 用户独占读写，覆盖 `SQLITE_PATH=/state/dispatch.db`。按独立节点限制 CPU 和内存，根文件系统只读；仅使用受保护的运行时注入，禁止将含密钥的 env 打入镜像。健康检查从进程环境读取 `HTTP_LISTEN_ADDR`。监听强制 loopback，反代需要同网络命名空间或获准的本机网络方案，不能靠端口映射对外开放。
- 非 systemd 可执行 `dispatch-center -env /受控路径/dispatch.env`，仅接受常规 0600 文件，每行 KEY=VALUE，环境优先；不执行 shell。不要把真实配置放进仓库。路径默认值以模板为准，必填项留空时启动失败。

## 配置和信任边界

1. `MAIN_SITE_BASE_URL` 只能是 HTTPS 主站源，不附路径、查询或用户信息。`DISPATCH_API_KEY` 使用专属 adm_sc_ Scoped Key，显式授予 catalog.read、plan、apply.video、apply.llm_observe、apply.media_price（启用媒体渠道 L2 调价审批时必需）、probe.run 对应 dispatch 权限并限制来源 IP；禁止 FullAccess。`DISPATCH_HMAC_SECRET` 与飞书签名密钥不同且至少 32 字符，保持时钟同步。主站与 AI 请求直连、不继承系统代理、不跟随重定向。仅 `OUTBOUND_HTTP_PROXY` 作用于公有定价目录和厂商源；Kie.ai / GoodPut 价目监控与媒体调价支持通过 `KIE_HTTP_PROXY` 指定独立代理（未配时回退 `OUTBOUND_HTTP_PROXY`），并通过 `PRICE_WATCH_ENABLED`、`GOODPUT_WATCH_ENABLED`、`KIE_WATCH_ENABLED`、`MEDIA_PRICE_DISPATCH_ENABLED` 独立开关。启用 `MEDIA_PRICE_DISPATCH_ENABLED=true` 时，GoodPut 与 Kie.ai 受控媒体模型仅在真实成本击穿 30% 加价地板后经 `media.price` 域发起飞书 L2 审批卡片调价（不再对 `Variants` 档位数变动、外围起价波动或已接管的常规变动发重复纯文本提醒；模型下架、解析异常与连续采集失败仍发高危纯文本兜底）。
2. `AI_ANALYZER_BASE_URL` 为同一主站源加 `/v1`，只填限定 `AI_ANALYZER_MODEL` 的普通站点用户 Key（推荐主站 `gpt-6.3-astra` 搭配 `AI_ANALYZER_REASONING_EFFORT=medium` 与 `AI_PRICING_ADVISOR_ENABLED=true`，同时承担规格解析与定价策略顾问；所有 AI 定价建议必须经 Go `big.Rat` 确定性 30% 硬地板、单调性与分辨率阶梯护栏校验，未通过时自动安全回退确定性基线公式）。程序限制前缀和目标源；Key 归属、额度和 model ACL 必须由主站签发审核，不能仅靠字符串辨别。禁止存放上游 Key、主站 PG 连接或账户请求头。`RunProbe` 只允许固定结构发往 Broker；本服务不自动启动真实付费探针，不重试未确认的付费调用。预算、幂等与真实生效状态均以主站为准。
3. `HTTP_LISTEN_ADDR` 填已核准数字回环地址和空闲端口。`LEASE_TTL_SECONDS=180`（6–600 秒，Core `ttl_seconds` 允许 1–600 秒），每 TTL/3 核身份并续约，默认 60 秒；旧配置显式 30 秒仍优先，先升级 Core 再切新租约。`POLL_INTERVAL=10m`；Core 的 CC 目录独立每 5 分钟刷新，冷启动失败 30 秒重试，拒单可按需刷新，缓存 30 分钟失效。在本机用 `curl -fsS "http://$HTTP_LISTEN_ADDR/healthz"` 检查存活；`/readyz` 仅持租、可写、数据库可用时成功。`/api/status` 给出锚点和 L1 可用性，`/api/proposals` 为最近 100 条脱敏记录。仅将 POST `/webhooks/feishu/card` 经授权 TLS 入口转发，保留原始字节及签名头；不得暴露观测 API。
4. 飞书必须使用能产生应用回调的机器人/消息投递网关，`FEISHU_WEBHOOK_URL` 接收 interactive/text 消息并返回 code=0；普通只进不出的群 webhook 不能完成审批。配置 verification token、`FEISHU_APPROVER_ALLOWLIST`（逗号分隔 open_id）。原生 v2 加密卡片回调以 Encrypt Key 作为 `FEISHU_SIGNING_SECRET`，核验 X-Lark-Signature 后解密，或由受信应用网关验证飞书后转发明文 v2，使用 X-Lark-Request-Timestamp（Unix 秒）、X-Lark-Request-Nonce（16–128 字符）、X-Lark-Signature（HMAC-SHA256 小写 hex，输入为时间戳、换行、nonce、换行、原始 body）。只接受签名事件，窗口 60 秒。卡片只允许批准/拒绝，不支持表单或就地改价；任何改价都必须重新计算地板、生成新 Plan 和卡片。审批入库后异步发布，回调成功不代表已生效。以 verified 和主站目录为准。
5. `VIDEO_SKU_PATTERN` 可收窄命名白名单；默认识别 CC 的 sd / kling 家族带分辨率后缀。定价面按 data[].model_name、model_price、description（含 SKU 级时长约束如「最低10秒」）解析，已知 SKU 的单位和模式取自主站。单分辨率支持纯按秒、纯按次缓坡 (`base+step`) 及混合缓坡 (`min(per_sec*t, base+(t-min)*step)`，无硬封顶，长片单调缓坡增利)；按秒 SKU 缺失仅剩按次 SKU 时稳定观测后走 L2 切为纯按次计费，大降价稳定后同步刷新 `[baseline_cost_min, baseline_cost_max]` 并在虚高时打破只涨不降走 L2 降价审批。`VIDEO_FLOOR_MARKUP` 默认 `0.30`（不得低于 `0.30`），`VIDEO_DEFAULT_MARKUP` 默认 `0.80`，`VIDEO_REQUEST_BASE_MARKUP` 默认 `0.50`，`VIDEO_MAX_DURATION_MARKUP` 默认 `1.80`，`VIDEO_OVERPRICE_PER_SECOND_MARKUP` 默认 `1.50`，`VIDEO_OVERPRICE_REQUEST_MARKUP` 默认 `2.60`。`VIDEO_PRICE_BANDS` 为 JSON 数组，每条 `markup_rate` 不得低于地板；未命中时按秒 +80% 向上到分，纯按次/混合的起步加价率 `b` 分别为 0.50/0.80，`base` 按 `max((1+b)*C_req, 1.30/f_min*C_max)` 向上到角。多时长默认 `step` 按跨度均摊 `max(0.05, ceil_0.01((1.80-b)*C_req/(maxSec-minSec)))`，上限受 `step*minSec ≤ base` 约束。最低倍率下每秒检查 +30% 地板。主站 Plan 的版本、能力门、dry-run 及阻断项均不可绕过。
6. `LLM_ACCOUNT_REF` 填主站签发的 opaque ref，未配置则仅运行视频。`LLM_VENDOR_FEEDS` 为 owned_by 到已核验厂商官方公开 HTTPS JSON 价目表的映射；每个地址应返回数组，元素含 model、input_price_per_mtok、output_price_per_mtok（USD/百万 tokens）。公开目录按原始 source_url 主域去重，未注明原始出处的聚合报价仅供交叉检查，不计独立源；无官方证据、来源不足或冲突不自动放行。仅形成基准和 suggested_markup_rate，永不发送利润门字段。模板化接口不能直接解析任意官网 HTML，接入前须核对实际源格式。
7. 冻结 API 没有真实账单查询端点。`SHADOW_SAMPLES_PATH` 指向获准流程以原子替换方式提供的本地只读、脱敏 JSONL 文件。每行如 `{"id":"sample-a","domain":"video.cc","model":"canary-a","book_cost":1.00,"actual_cost":1.08}`；两者必须同币种同一订单，ID 全局唯一。只从受信的账单导出接收，禁止直接访问主站数据库。重复 ID 幂等，单条偏差绝对值 >10% 即锁定该域 L2 并告警；配置后文件缺失或非法时暂停该轮。按日轮换输入，保留 SQLite 事实。

## 灰度、故障处置与迁移

- 默认 `EXECUTION_MODE=l2`。确定主站身份后由 JWT 管理员开放 writes，保持主站 L1 关闭。首次成功视频轮询开始计时；间断超过两倍轮询周期加一分钟会重置观察期。先跑满 14 天，核实同家族测试模型完整链路、零误报、无未处理回滚、影子偏差 <10%。人工签字后才由负责人启用主站 L1 并将此服务改为 l1 重启；缺少影子样本或被冻结时不能自动执行。第一阶段 L1 只允许已有受管视频涨价申请自动发布，依然要求 Plan 同意；新模型、降价、人工价格卡、LLM 不自动放权。公共白名单和 canary 转正不在本阶段自动化范围。
- 新增逻辑模型不设每日数量上限（仍须通过稳定窗口并强制走 L2 人工审批）。批量熔断及影子异常写入 `freeze:<domain>`，暴涨 SKU 单独隔离；`halt:<domain>` 停止该域全部新发布。人为解除前先关写、停服务，备份并核主站最新版本、财务样本和根因，由负责人复核后仅处理对应本地冻结记录，重新从 L2 开始。禁止删库重置身份。审批和提交中断后自动按原幂等键查主站事实，不重放写入；CAS 冲突撤销旧计划，事件唤醒后读最新目录重算。仅当视频发布事实及当前指针均匹配时请求围栏补偿；冲突不退化为普通回滚，LLM 异常不回滚视频。
- AWS 迁移：预填已复核 `EXPECTED_SITE_INSTANCE_ID`，留空仅首次握手自动锚定。管理员关 L1 及 writes，确认 readiness 退出，记录最后版本并排空在途发布。迁移主站真相源及持久身份/租约账本，旧主站保持只读；仅切换主站地址、同源 AI 地址或 DNS。对比 identity、注册表与价格卡；新站恢复 writes，调度中心自动按 last_registry_revision 增量对账、重获租约，再全量读取。身份不符一律拒发。回退时先冻结新站写并确认唯一权威，再按同一流程反向切换；不得同时打开两个站点写权限。

## SQLite 连续备份与恢复演练

使用 Litestream 0.5 的单 replica 配置。把 `deploy/litestream/litestream.yml` 安装至独立受控配置目录；给 Litestream 独立注入 SQLITE_PATH、LITESTREAM_BUCKET/PREFIX/REGION/ENDPOINT，COS 采用获批 S3 兼容端点。存储凭据只给备份进程，不能共享控制面 env。以能访问状态目录的独立受控进程运行 `litestream replicate -config "$LITESTREAM_CONFIG"`。监控复制延迟和留存，定期在有 sqlite3、可信 EXPECTED_SITE_INSTANCE_ID 的恢复环境执行 `deploy/scripts/backup-verify.sh`。只恢复至新临时目录并检查完整性、外键、身份及审批表，不覆盖在线库。正式恢复另需审批：冻结主站写入，停服务和备份，保全原 DB/WAL/SHM，恢复为新文件并校验权限与锚点；从 L2 对账，禁止盲目重放审批。
