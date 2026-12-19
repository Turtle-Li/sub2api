# TTAPI / TT Cut 统一 AI 视频剪辑规范 v1.0（架构定稿）

> **状态**：架构规范定稿（v1.0，已通过 Antigravity 与 Codex `gpt-6.3-astra` 三轮联合评审拍板）
> **适用阶段**：现阶段**不立即启动剪辑器与桌面客户端开发**，优先冻结核心领域契约，用于指导当前 `ttapi` 媒体生成能力的元数据对齐，以及后续本地剪辑引擎（CLI/MCP）与自有桌面客户端的零返工落地。
> **对齐基准**：现有 [`cli/internal/commands/root.go`](../../cli/internal/commands/root.go)（`ttapi` v2.2.2）、云端拼装协议 [`backend/internal/service/creative_canvas_assembly.go`](../../backend/internal/service/creative_canvas_assembly.go) 与 [`backend/internal/canvasrender/protocol.go`](../../backend/internal/canvasrender/protocol.go)，以及桌面端 Tauri 2 + React 18 技术栈。

---

## 1. 定位、目标与核心架构原则

### 1.1 目标定位
对标 **ChatCut 的可用级 AI 结合剪辑能力**——不追求首版做成 Premiere / 达芬奇级专业非编，而是让 AI（Codex 等）与人类创作者围绕同一份本地可编辑工程，稳定完成 **2 分钟左右（及更长）的 AI 短片、广告、口播与图文混剪**，做到：
1. **知道自己在剪什么**（实测媒体属性、源抽帧、已解析时间轴）；
2. **知道每次修改会影响什么**（语义事务、试算影响分析、旁白与余量保护）；
3. **知道改完后画面与声音究竟是什么样**（合成抽帧拼图、连续片段预览、音画自动 QA 门禁）；
4. **能零返工交给人继续精修**（CLI、未来本地 MCP、未来自有客户端共享唯一工程与唯一编译器）。

### 1.2 总体架构：一核多端

```mermaid
flowchart TD
    Gen["上游 AI 媒体生成（ttapi director / video / image / tts / bgm）"] --> Canvas["Creative Canvas 云端画布（分镜 / 血缘 / 候选 Take）"]
    Canvas -->|"显式快照导入（不自动双向同步）"| Proj[".ttcut 本地工程（project.json 唯一权威真相源）"]
    Local["本地媒体 / 衍生素材"] --> Proj

    CLI["ttapi cut CLI"] --> Svc["唯一权威 Edit Service & Timeline Compiler"]
    MCP["未来本地 MCP Server（10-12 核心工具）"] --> Svc
    UI["未来自有桌面客户端（Tauri 2 + React）"] --> Svc
    Proj <-->|"单写入者 + 乐观锁 revision"| Svc

    Svc -->|"Resolved Render Plan"| LocalRender["出口 1：本地核心渲染器（确定性成片 MP4/MOV + QA）"]
    Svc -->|"能力投影 + 预检"| CloudV1["出口 2：现有云端 Canvas V1（轻量兼容）"]
    Svc -->|"适配器 + 兼容报告"| NLE["出口 3：外部 NLE（OTIO / SRT / 可选剪映草稿）"]
```

### 1.3 三条明确禁止的反模式
1. **禁止继续往 `CanvasAssemblySpec` 上堆字段**，将其演变成臃肿且无事务保护的非正式 NLE；
2. **禁止让 AI 直接维护全工程的绝对时间与原始 FFmpeg 滤镜串**，也禁止把 RFC 6902 JSON Patch 当作主要编辑面；
3. **禁止将剪映 MCP 或第三方外部客户端作为工程事实源或核心运行依赖**（仅作可选精修出口，随时失效不影响主链路）。

---

## 2. 系统边界与现有 V1（`CanvasAssemblySpec`）衔接规范

### 2.1 上下游职责边界
- **Creative Canvas（云端画布）**：创意与生成事实源，负责分镜编排、候选 Take、生成血缘、资产权限与轻量云端拼装；
- **`.ttcut`（本地剪辑工程）**：精剪事实源，负责多轨时间轴、精细裁剪、转场余量、音画混音、字幕版式、QA 证据与撤销历史；
- **导入是快照，不是动态引用**：从画布导入 `.ttcut` 时记录 `origin.canvas_id`、`canvas_revision` 与 `snapshot_digest`，同时固化每个镜头的 `node_id / take_id / video_id`。此后画布侧变更**绝不静默改动本地工程**，仅支持用户显式执行 `source diff` / `source update`；
- **画布连线不等于最终剪辑顺序**：若画布已保存 `assembly.clips`，导入标记 `ordering.source = "authored"`；若由节点位置与连线推导（见 [`cli/internal/commands/canvas_export_assembly.go`](../../cli/internal/commands/canvas_export_assembly.go)），必须标记 `ordering.source = "inferred", confidence = "needs_review"`，并列出未选中的候选 Take。

### 2.2 现有后端 V1 的 9 项隐性渲染语义（兼容红线）
核验 [`backend/internal/canvasrender/ffmpeg.go`](../../backend/internal/canvasrender/ffmpeg.go) 后，导入/回投 V1 必须还原**真实播放语义**而非机械复制字段：

| V1 现有隐性行为 | 导入 `.ttcut` 时的还原规则 | 回投 V1（`export canvas-v1`）的预检规则 |
|---|---|---|
| `fade` 挂在入场镜头 `clips[i]` 上（`i > 0`） | 转换为相邻片段 `c[i-1] -> c[i]` 之间的独立 `transition` 对象 | 仅主轨相邻片段且类型为受支持转场时映射，否则报降级/阻断 |
| `transition_ms == 0` 默认生效 `400ms` | 还原为显式 `400ms`（96,000 ticks），不可当成无转场 | 显式写出毫秒值，避免 `0` 触发隐式默认 |
| 转场时长被钳制为相邻较短镜头的 `40%` | 记录实际生效时长并标注来源钳制 | 超出 `40%` 时在兼容报告中告警 `approximate` |
| 有效转场 `<= 50ms` 退化为硬切 | 还原为硬切，不保留虚假转场时长 | `<= 50ms` 转场明确报告退化为硬切 |
| V1 转场为重叠式（缩短总时长） | 显式标注 `timing_mode: "overlap"`（例：4×30s + 3×0.4s = `118.8s`） | `.ttcut` 的 `preserve_cut` 回投 V1 时，必须报告时长变化或阻断 |
| V1 视频统一按 `30fps` 输出 | 保留原帧率语义；若强行对齐 V1 需提示重采样 | 非 30fps 工程提示帧率重新量化 |
| V1 旁白按所属镜头时长硬裁剪 | 保留完整旁白源素材；默认按旧版实际播放范围导入以忠实还原 V1，若要恢复完整旁白并重新编排镜头时长，须显式确认 | 跨镜头或超长旁白回投 V1 前触发 `DIALOGUE_WOULD_BE_TRUNCATED` |
| V1 旁白音量 `<= 0` 自动恢复为 `1.0` | 导入时按真实播放语义还原为正常音量 `1.0`（不可误还原成静音）；新工程表达静音必须显式设 `muted: true` | 静音旁白回投 V1 时须移除 `voiceover_audio_id` 而非填 `0` |
| V1 `align_climax` / `climax_shot_index` 位于顶层且为数组下标 | 转换为基于稳定 `item_id` 的对齐标记 | 回投时按当前启用的主轨镜头顺序重新计算 0 基下标 |

> **回投纪律**：`export canvas-v1` 默认先执行 `--dry-run` 输出投影与兼容报告，**不自动覆盖原画布**，更绝不因缺素材而隐式调用付费生成。

---

## 3. Timeline IR 核心模型与时间基准

### 3.1 混合故事线范式：Spine + Anchor + Track（单真相源）
将传统自由多轨与磁性故事线的优势合一，但严格分离三者职责，且**全工程只存一份权威时间描述**：
- **Spine（主故事线）**：决定叙事主干的片段顺序；主轨片段**不存储可独立编辑的绝对开始时间**，其最终位置由编译器按顺序、时长与转场规则唯一计算；
- **Anchor（锚定关系）**：决定非主轨元素“为什么出现在此刻”，避免“剪短第 2 镜 3 秒导致后续字幕/旁白/音效全线错位”；
- **Track（轨道）**：仅决定画面 Z 轴叠放顺序、声音混音路由（`dialogue / music / sfx / ambience`）、静音与锁定状态。

#### 五种 `placement` 模式（一个 Spine + 四类 Anchor）
| `placement.mode` | 分类 | 适用对象 | 调整主故事线时的行为 | v1 层级约束 |
|---|---|---|---|---|
| `spine` | 主故事线 | 主视频/主图文镜头 | 顺序排列，前段变动后段自动顺延（ripple） | 顶层主干 |
| `absolute` | 绝对锚定 | 全片 BGM、全局水印、固定片尾 | 绝对时间不动 | 独立于主干 |
| `item_edge` | 边缘锚定 | 旁白、产品贴片、镜头花字、B-Roll 覆层 | 跟随目标片段 `start` 或 `end` + `offset` | 允许挂载到 `spine` 镜头 |
| `source_time` | 源时间锚定 | ASR 字幕、台词高亮标注 | 绑定到目标片段（如旁白 `vo02`）的源时间点，随裁剪与平移自动重映射 | 允许挂载到旁白或镜头 |
| `cut` | 切点锚定 | 切点 SFX（whoosh）、闪白强调 | 跟随 `from_item -> to_item` 的切点位置 + `offset` | 绑定相邻主轨切点 |

**锚点安全规则（冻结）**：
- 严禁循环锚定；v1 限制锚定深度 `<= 2`（如 `主轨镜头 -> 附着旁白 -> 源时间字幕`）；
- 父片段被删除、拆分为二、调换顺序导致切点消失、或 `source_time` 落入被裁掉区间时，**严禁静默删除、静默漂移或随意重绑**；必须返回 `ANCHOR_ORPHANED` 及显式处理选项（跟随删除 / 转为 `absolute` / 重绑至左或右半段）。

### 3.2 黄金时间基：`240,000 ticks/s`
- **工程内部时间存储**：全部使用 `int64` 整数 **ticks**，固定 `ticks_per_second = 240000`；
- **精确无漂移覆盖**：1ms = `240`、24fps = `10,000`、25fps = `9,600`、30fps = `8,000`、50fps = `4,800`、60fps = `4,000`、23.976fps (`24000/1001`) = `10,010`、29.97fps (`30000/1001`) = `8,008`、59.94fps (`60000/1001`) = `4,004`、48kHz 单采样 = `5`；在 JS 安全整数内可无损表示超千年时长；
- **四条硬约束**：
  1. 区间统一使用左闭右开 `[start, end)`；
  2. 源素材原始探针保留原 `PTS + time_base`（应对 VFR 与非零起始时间戳），工程混音统一 48kHz（44.1kHz 解码重采样）；
  3. 帧边界量化必须采用**累计绝对位置映射**，严禁逐段独立四舍五入后相加；
  4. **绝不让 AI 手算 ticks**：所有 CLI/MCP 入参支持 `12.5s` / `375f` / `12500ms` / `00:00:12:15`，引擎负责精确换算并在返回体中同时给出 `resolved_start_frame`、`resolved_end_frame` 与 `resolved_duration_ms`。

### 3.3 `project.json` 核心结构示意（非全量 Schema）

```json
{
  "schema_version": "1.0",
  "project_id": "prj_01J...",
  "revision": 18,
  "origin": {
    "type": "ttapi_canvas",
    "canvas_id": "board_01",
    "canvas_revision": 42,
    "snapshot_digest": "sha256:..."
  },
  "timing_policy": {
    "master": "dialogue",
    "protect_dialogue": true,
    "max_video_rate_delta": 0.05,
    "max_freeze_ms": 500
  },
  "assets": {},
  "sequences": {
    "seq_main": {
      "width": 1920,
      "height": 1080,
      "fps": { "num": 30, "den": 1 },
      "ticks_per_second": 240000,
      "sample_rate": 48000,
      "color_space": "bt709",
      "safe_area": { "top": 0.05, "right": 0.05, "bottom": 0.12, "left": 0.05, "preset": "landscape_default" },
      "spine": ["c01", "c02", "c03", "c04"],
      "tracks": [
        { "id": "v_main", "kind": "video", "role": "primary", "order": 0, "locked": false },
        { "id": "v_overlay", "kind": "video", "role": "overlay", "order": 1, "locked": false },
        { "id": "t_sub", "kind": "caption", "role": "subtitle", "order": 2, "locked": false },
        { "id": "a_vo", "kind": "audio", "role": "dialogue", "locked": false },
        { "id": "a_sfx", "kind": "audio", "role": "sfx", "locked": false },
        { "id": "a_music", "kind": "audio", "role": "music", "locked": false }
      ],
      "items": {
        "c02": {
          "type": "video",
          "asset_id": "asset_video_02",
          "track_id": "v_main",
          "placement": { "mode": "spine" },
          "source_in": 48000,
          "duration": 7104000,
          "rate": 1.0,
          "audio_linked": true,
          "audio_gain_db": -96.0
        },
        "vo02": {
          "type": "audio",
          "asset_id": "asset_tts_02",
          "track_id": "a_vo",
          "placement": { "mode": "item_edge", "target_id": "c02", "edge": "start", "offset": 48000 },
          "source_in": 0,
          "duration": 6480000
        },
        "cap_02_01": {
          "type": "caption",
          "track_id": "t_sub",
          "placement": { "mode": "source_time", "target_id": "vo02", "source_in": 240000, "source_out": 960000 },
          "text": "每一道纹理，都为纯粹而生。",
          "style_ref": "style_bold_clean"
        }
      },
      "transitions": [
        {
          "id": "tr_01_02",
          "from": "c01",
          "to": "c02",
          "effect_id": "tt.transition.cross_dissolve",
          "version": 1,
          "timing_mode": "preserve_cut",
          "duration": 96000,
          "alignment": "center",
          "on_insufficient_handles": "error"
        }
      ]
    }
  }
}
```

---

## 4. `.ttcut` 工程包、单文件 SSOT 与混合资产契约

### 4.1 目录规范与原子提交协议（冻结）
v1 **冻结单文件 `project.json` 为唯一权威工程文档（SSOT）**，不拆成多个互相引用的权威 JSON，也**不以 SQLite 为主存储**（未来客户端可基于 `project.json` 建可重建的本地 SQLite 加速索引）。

```text
demo.ttcut/
├── project.json                # 唯一权威工程文档（含元信息、assets、sequences、styles、checkpoints 索引）
├── media/                      # 收集/归档后的原片（portable 或 cached 模式）
│   ├── originals/
│   ├── audio/
│   └── images/
├── derived/                    # 不可轻易删除的创作产物（外置大文件，以 path + sha256 被 project.json 引用）
│   ├── transcripts/            # 含人工修订的词级/句级字幕 JSON
│   ├── graphics/               # 烘焙透明动效 / 静态字卡
│   └── stills/                 # 抽帧参考图 / 定格帧
├── fonts/                      # 工程随包合法嵌入字体（可选）
├── history/
│   └── checkpoints/            # 不可变版本快照 rev_00018.json
└── reports/                    # 非权威产物（更新不递增工程 revision）
    ├── qa/
    └── compatibility/
```

可重建缓存（代理视频 `proxies/`、缩略图 `thumbnails/`、波形 `waveforms/`、探测缓存 `probe/`、临时渲染片段 `render/`）默认放系统缓存目录，清理不影响工程完整性。

**三步原子提交硬规则**：
1. 先持久化所有新外置依赖（如新修订字幕、烘焙文件）并校验其 `sha256`；
2. 将新 `project.json` 写入同目录临时文件 → `fsync` → 原子替换正式 `project.json`（并按策略写入 `history/checkpoints/`）；
3. 延迟 GC 清理无引用外置文件，**必须保护仍被有效 checkpoint 引用的旧文件**。
4. **严禁因更新 QA 报告、波形、代理或兼容报告而递增工程 `revision`**，否则质检动作本身会导致刚产出的 QA 报告过期失效。

### 4.2 混合资产寻址、路径安全与零凭据红线
`assets[id]` 必须彻底分离五个维度：**逻辑身份 (`id`)**、**云端血缘 (`origin: provider/resource_type/resource_id/take_id`)**、**字节内容 (`content_sha256` 64 位小写十六进制 + `byte_size`)**、**物理位置列表 (`locations[]`: `project_relative / local_abs / cloud`)**、以及**实测探针 (`media_probe`: 实测流时长、有理数 fps、`is_vfr`/`vfr_suspected`、流起始时间 `stream_start_time_ms`、分辨率、旋转、色域、`has_audio`、采样率、声道)**。

- **三种工程携带模式**：`linked`（轻量链接）、`cached`（本地缓存供离线预览）、`portable`（收集全部原片与不可再生依赖，可整包迁移）；
- **严格区分离线状态**：必须显式报告 `offline.openable`、`offline.previewable` 与 `offline.renderable`（列出 `missing_originals` 和 `missing_fonts`）；**严禁在最终成片导出时未经授权用代理视频替代原片**；
- **工程包路径安全红线**：
  - 工程内所有 `project_relative` 路径必须经过规范化与边界校验，**严格拒绝 `..` 相对路径越界、符号链接逃逸到工程根目录之外，以及未经当前会话显式授权的外部绝对路径读取**；
  - 工程内记录的 `fetch_path` 仅允许作为白名单内的逻辑资源引用，必须由受控客户端经已配置的官方 API 根地址与当前鉴权上下文解析，**绝不可被当作任意 URL 发起 SSRF / 任意网络请求**；
- **零凭据落盘红线**：`.ttcut` 内**绝不保存**临时签名 URL、API Key、OAuth Token、Cookie 或账号凭据；云端资产下载时由当前登录态的 `ttapi` 实时鉴权解析（绝不向外部签名 URL 转发 `Authorization`、Cookie 或内部头）。

---

## 5. AI 视频特化编辑原语规范

### 5.1 坏帧隔离：`usable_range` 与 `excluded_ranges`
AI 生成视频常见首尾起幅僵硬或末尾形变。资产层引入非破坏性的质量标记：
- `usable_range: { start_frame, end_frame_exclusive, status: "unreviewed" | "auto_flagged" | "reviewed" }`；
- `excluded_ranges[]` 标明原因（如 `unstable_opening`、`generation_artifact`）；
- **物理余量 ≠ 创作可用余量**：引擎计算转场 handles、自动扩展片段或提取下镜续生参考帧时，**严禁悄悄吞回已标记为 `excluded_ranges` 的坏帧**。

### 5.2 转场双模式与音画解耦（冻结）
转场必须显式区分两种截然不同的时间语义，**绝不允许自动静默切换**：
1. **`preserve_cut`（切点保持式，默认推荐）**：消耗相邻片段在 `usable_range` 内、尚未进入可见区的干净余量（handles），**保持总时长与后续字幕/旁白位置完全不变**；
   - **奇数帧居中转场的余量分配（冻结）**：`alignment == "center"` 且总帧数 `N` 为奇数时，固定按 `outgoing_tail_frames = floor(N/2)`（从前镜可见尾之后取出的尾余量）与 `incoming_head_frames = N - floor(N/2)`（从后镜可见首之前取出的首余量，多 1 帧落在入场镜）确定性分配；例如 5 帧居中转场（`N=5`）在原切点 `T` 处占 `[T-3, T+2)`，后镜提供切点前 `3` 帧首余量 `[T-3, T)`、前镜提供切点后 `2` 帧尾余量 `[T, T+2)`，保证跨引擎帧边界完全一致；
2. **`overlap`（重叠式）**：直接重叠两段已选中可见画面，**会缩短总时长**，需显式选择并触发全轨联动重算；
   - **`overlap` 下 `cut` 锚点位置定义（冻结）**：默认锚定在重叠区中点 `overlap_start + floor(overlap_duration_frames / 2)`（确保切点音效如 whoosh 自然落在视觉交汇峰值）。

**满时长镜头处理闭环**：
- 若 4×30s 原片未留余量而直接申请 `preserve_cut`，返回 `INSUFFICIENT_HANDLES`（列出 `requested_frames / available_centered_frames` 及建议：`shorten_transition` / `trim_to_create_handles` / `use_overlap` / `dip_to_black` / `use_hard_cut`）；
- 若显式改用 `overlap`，必须在 `plan` 阶段重新校验全部旁白与字幕：发生截断报 `DIALOGUE_WOULD_BE_TRUNCATED`，发生两段旁白意外重叠报 `DIALOGUE_OVERLAP`；
- **画、声、SFX 解耦**：画面转场（如 12 帧溶解）、原声短交叉淡化（如 4 帧）、旁白完整性（不自动交叉淡化）、以及切点 SFX（如切点前 3 帧切入 whoosh）为独立语义对象，不可用一个模糊的 `transition: fade` 捆绑决定所有音轨。

### 5.3 换生成 Take 契约：`replace_asset`
重生成某镜头后替换素材是 AI 剪辑超高频操作，必须满足以下硬规则：
- 默认**仅替换指定的单个片段实例**（不隐式批量替换同资产的其他实例）；
- 仅提供两档显式时长策略 `duration_policy`：
  - `keep_timeline_duration`（**默认**）：保持时间轴占位不变，若新 Take 可用长度不足则直接报错，绝不静默缩短或补黑屏；
  - `adopt_source`：显式采用新素材时长，并触发主轨 ripple 与全锚点冲突重算；
- 默认保留原 `item_id`、轨道、画面变换、滤镜效果及 `item_edge` 挂点，重新校验源入点、变速映射与相邻 handles；
- **内容不继承铁律（精确作用域）**：**即使新 Take 与旧 Take 完全等长，也不得默认继承直接绑定到被替换源素材的 `source_time` 锚点、该源自身的 ASR 字幕映射与视觉跟踪数据**（时长相同不代表画面内容相同），必须提示重新确认或显式指定迁移策略；但**绑定在独立旁白（`vo02`）上的 `source_time` 字幕不受画面换 Take 影响**，保持完好；
- 新 Take 的 `usable_range` 沿用其自身已有审核状态，否则重置为 `unreviewed`，**绝不继承旧 Take 的坏帧区间**。

### 5.4 音画对齐策略（`timing_policy`）与旁白保护
- 工程级声明 `timing_policy.master`: `"dialogue" | "picture" | "music"` 与独立开关 `protect_dialogue: true/false`；
- **只要 `protect_dialogue == true`（不论 `master` 取何值），任何编辑或导出都严禁截断受保护的旁白**；
- 当画面比旁白短（例：镜 2 仅 29.2s，旁白 30.0s）时，按优先级提供非破坏性修复建议：**1) 恢复安全余量 → 2) 借用相邻镜头切点做 J/L-cut → 3) 插入 B-Roll 或产品图文补画面 → 4) 有限恒定变速（默认 ≤5%）→ 5) 末尾安全帧短暂定格（默认 ≤500ms）→ 6) 仍不足则报错报告缺口，绝不剪断最后一句话，也绝不自动触发付费重生成**。

---

## 6. 唯一权威编译器、能力族分级与跨端一致性

### 6.1 唯一编译管线
CLI、未来本地 MCP 与未来 Tauri 桌面端必须共用同一权威编译管线，严禁“前端 UI 算一套时间、CLI 算另一套、渲染器再猜一套”：

```mermaid
flowchart LR
    IR["Timeline IR (project.json)"] --> Val["结构与引用校验"]
    Val --> Probe["素材解析与实测 Probe"]
    Probe --> Solve["Spine + Anchor 绝对时间求解"]
    Solve --> Map["源时间/变速/帧边界累计映射"]
    Map --> Check["余量/旁白保护/冲突校验"]
    Check --> Neg["效果能力协商与降级"]
    Neg --> Plan["Resolved Render Plan (只读派生产物)"]
    Plan --> Out["预览 / 本地渲染 / QA / 外部适配"]
```

### 6.2 能力族声明与五态降级契约
Shader 能力与 HTML/Web 动效能力是正交维度，不设为线性包含层级，统一按**能力族**声明：
- **`core`（v1 必选）**：剪切、缩放、`cover/contain`、透明度/裁剪/旋转、恒定变速、定格、基础转场（硬切/交叉溶解/淡入淡出/精选 `xfade` 预设）、图片 Ken Burns、多轨混音/淡化/BGM 闪避、基础字幕与可信内置字卡模板；
- **`baked_media`（v1 基础支持）**：已预渲染的带 Alpha 透明通道视频或图片序列覆层；
- **`shader`（v1.5 预留）**：GLSL Shader 转场与像素滤镜（如 GL Transitions）；
- **`motion`（v1.5 预留）**：确定性 HTML/CSS/GSAP 或 React 透明动效层（**v1 明确禁止执行 AI 写入工程的任意不可信 JS**；v1.5 启用时必须沙箱化：按帧号求值、无墙钟、固定随机种子、无网络无宿主文件访问、带超时与缓存契约）。

每个效果节点声明 `requires[]` 与有序 `fallback[]`（`bake` / `substitute`），编译协商产出 5 类明确状态：`native` / `baked` / `approximate` / `omitted` / `blocked`，受导出策略 `strict` / `allow-bake` / `best-effort` 约束。**无论何种策略，绝不静默改动旁白完整性、主时间轴时长、字幕文本、有效素材版本与标记为必须保留的品牌元素。**

### 6.3 跨端字体、字幕排版与可重复渲染边界
- **字体与排版确定性**：工程仅引用注册的**逻辑字体 ID**（绑定字体版本、`sha256` 摘要、字重、明确回退链与可分发许可，支持合法随包嵌入 `fonts/`）。**跨端换行必须由权威引擎输出确定分行、字号、行高与文字边界框**，客户端 UI 与渲染后端不得各自重新折行；安全区使用归一化四边距（`top/right/bottom/left`）按画幅与平台预设配置并支持用户覆盖；缺字/缺字体必报，最终精确排版以目标渲染器字幕预览为准。
- **可重复渲染四级承诺**：v1 强制保证 **(1) 时间语义一致**（切点、帧数、字幕与音轨起止）与 **(2) 布局与内容一致**（文字、分行、叠放、素材版本）；为 **(3) 视觉与声音近似一致** 提供可测 QA 指标；**不承诺跨设备/跨硬件编码器字节级一致**。
- **v1 色彩与媒体硬边界**：首版明确限定输出 **SDR、Rec.709、常用横竖屏比例（16:9 / 9:16 / 1:1 / 4:5）、常用标准帧率与 48kHz 音频**；遇 HDR/特殊色域素材明确提示转换或阻断，绝不静默偏色输出。

---

## 7. 面向 AI（Codex）的操作面规范：CLI 与 MCP 同源

### 7.1 交互设计原则
AI 既不应每次重写几千行 `project.json`，也不应靠逐条调用上百次零碎工具完成粗剪。最优范式是：**局部可读快照 + 语义快捷命令 + 事务性批处理（`plan` → `apply`）**。

- **CLI 命名空间（融入 `ttapi` 现有架构）**：统一挂载于 `ttapi cut <group> <action> --json`，沿用 `ttapi` 统一的 JSON 信封（`ok / data / error / meta`）与 `ttapi capabilities --module cut --compact --json` 动态能力发现：
  - `project`（`create / inspect / verify / collect / checkpoint / undo / redo`）
  - `assets`（`import / list / inspect / fetch / relink / frames / waveform`）
  - `timeline`（`inspect / diff / validate / plan / apply`）
  - `clip` / `transition` / `audio` / `caption`（底层全部编译为同源语义操作，不维护重复业务逻辑）
  - `preview`（`frames / contact-sheet / range / audio / cuts`）
  - `qa`（`run / inspect`）
  - `export`（`preflight / render / status`）
- **未来本地 MCP（12 个稳定工具，而非机械镜像 CLI）**：`get_capabilities`、`read_project`、`browse_assets`、`inspect_asset`、`read_timeline`、`plan_edit`、`apply_edit`、`preview_timeline`、`run_qa`、`edit_history`、`export_project`、`track_progress`。

### 7.2 事务、乐观锁、幂等与并发所有权
- **原子批处理**：`plan` 与 `apply` 共用同一编译校验器；`plan` 必须返回**影响分析**（`duration_delta_frames`、`affected_items`、`affected_captions`、`orphaned_items`、`warnings`、`qa_windows`）；`apply` 整批原子成功或全部回滚；批次内支持对前一步新建/拆分产生的片段做临时引用；
- **幂等优先于乐观锁冲突校验（冻结）**：
  - 提交必传 `base_revision` 与 `request_id`；
  - **引擎必须先检查 `request_id` 幂等记录，再检查 `base_revision`**——若 `request_id` 已存在且请求载荷完全一致，直接幂等返回原成功回执（防止提交成功但响应丢失后重试被误报 `REVISION_CONFLICT`）；若 `request_id` 已存在但载荷不同，立刻拒绝；仅当为新请求时再校验 `base_revision`，不匹配报 `REVISION_CONFLICT`；
  - **撤销（`undo`）与重做（`redo`）必须单调递增产生新的 `revision`**，绝不回退版本号，以免破坏乐观锁与 QA 报告绑定；
- **本地单写入者并发模型**：同一 `.ttcut` 同一时刻仅有一个权威写入者——客户端未打开时由 CLI 持文件锁独占写入；未来桌面客户端打开工程时由客户端内置本地服务充当唯一写入者，CLI/MCP 通过受控本地接口提交操作，无需复杂的 CRDT 自动合并；
- **安全与费用权限分级**：明确区分 `read / edit / render_local / network_fetch / upload / generate_paid / publish` 七级权限。**读取、校验、预览、QA、转码、兼容预检一律严禁隐式触发上传或付费生成**，完全继承现有 `ttapi` 资金与报价确认红线。

### 7.3 标准结构化错误码（延续 `ttapi` `retry_policy` 风格）
严禁让 AI 去解析 FFmpeg 原始 stderr 猜错因。规范冻结核心错误码：

| 错误码 | 触发场景 | 建议 `retry_policy` / 下一步 |
|---|---|---|
| `REVISION_CONFLICT` | 新请求的 `base_revision` 落后于最新工程版本 | `refresh_then_replan`（附最新 revision 与变更 ID） |
| `ASSET_MISSING` / `ASSET_HASH_MISMATCH` | 原片缺失或字节校验不一致 | `fetch_or_relink` |
| `SOURCE_RANGE_INVALID` | 入出点越界或落入已标记坏帧区 | `adjust_range`（附 `usable_range`） |
| `INSUFFICIENT_HANDLES` | `preserve_cut` 余量不足 | `choose_fallback`（附可用帧数与选项） |
| `ANCHOR_ORPHANED` | 父片段删除/拆分导致附着失效 | `resolve_anchor`（附受影响附着列表） |
| `TRACK_LOCKED` / `ITEM_COLLISION` | 轨道已锁或同轨同层重叠冲突 | `unlock_or_relocate` |
| `DIALOGUE_WOULD_BE_TRUNCATED` / `DIALOGUE_OVERLAP` | 操作会截断或撞车受保护旁白 | `adjust_timing`（附具体旁白 ID 与缺口帧数） |
| `CAPABILITY_UNSUPPORTED` / `EXPORT_LOSS_REQUIRES_APPROVAL` | 渲染器缺能力或导出存在降级损失 | `approve_fallback_or_switch_target` |
| `QA_NOT_CURRENT` | 引用过期 QA 报告作为当前交付依据 | `rerun_qa` |
| `RENDER_FAILED` | 底层编解码或系统资源异常 | `inspect_diagnostic`（附结构化阶段与节点 ID） |

---

## 8. 防盲剪与 Visual QA 质检协议

**这是 AI 剪辑从“盲拼玩具”跨越到“可用生产力”的核心分水岭。**

### 8.1 四层观察能力
1. **源素材观察**（`assets frames --strategy survey`）：均匀抽帧 + 首尾密集抽帧，先标定 `usable_range` 再下刀；
2. **时间轴观察**（`timeline inspect --range`）：按区间读取解析后的绝对起止帧、层叠关系、空隙、转场覆盖与字幕落点；
3. **合成画面观察**（`preview frames / contact-sheet`）：对经过裁剪、叠加、字幕与动效**合成后**的真实画面抽帧，支持在独立标注图上叠加帧号/时间码/安全区/归一化网格，同时保留无标注原图以防污染审美判断；
4. **连续音画观察**（`preview range --with-audio`）：输出局部 3–5 秒带音频短视频片段，用于验证运动连贯、转场顺滑、口型与闪避自然度。

### 8.2 自动采样计划与双重判定分离
- **默认采样点**：片头（第 1/2/5 帧、0.5s、1s）、片尾（倒数 1/2/5 帧、结束前 0.5s）、每个硬切（前后 3–5 帧及相邻帧）、每个转场（前/起/25%/50%/75%/终/后）、字幕极值帧（最长行/双行/最密集/样式切换）、花字与定格入退点，以及**最近一次修改影响的 `qa_windows` 优先复检**；
- **确定性自动检测（可作硬门禁）**：素材缺失、非预期黑帧/空隙、字幕越界、帧冻结候选、音频削波、总响度（LUFS）与真峰值（dBTP，目标值随导出配置而定）、静默区间、旁白截断、成片时长偏差；支持与工程创作意图比对，不把有意的黑场/定格一刀切误报；
- **AI / 人工判断（标注覆盖范围与依据）**：人脸/手部崩坏、主体一致性、字幕是否遮挡关键前景、转场美学与叙事节奏。

### 8.3 质检产物身份绑定（按 `scope` 精确约束）
每份 QA 报告必须显式标注 `scope: "timeline_preflight" | "preview" | "final_output"`，按阶段绑定身份指纹，防止拿旧报告宣称新版本已验收：
- 所有 `scope` 必绑：`project_revision + assets_digest + render_profile`；
- 编译通过后必绑：`compiled_plan_digest`（编译失败的 `timeline_preflight` 允许缺省）；
- 仅 `final_output` 强制绑定：`output_file_sha256`（仅 `final_output` 可证明最终交付文件本身已验收）。

---

## 9. 多出口适配与剪映定位规范

- **唯一原则**：`.ttcut` 保存完整创作意图；所有外部出口均为基于 `Resolved Render Plan` 的**单向适配器**，导出前必须输出标准**兼容报告（Compatibility Report）**；
- **区分两类保真**：兼容报告必须同时披露 `visual_fidelity`（视觉保真）与 `editability`（可编辑性）——例如将动态花字烘焙为透明视频导入剪映，属于 `visual_fidelity: "preserved", editability: "lost"`，绝不可宣称“无损工程转换”；
- **外部出口矩阵**：
  - **本地核心渲染器（MP4/MOV + 分轨 WAV + SRT/VTT）**：主交付出口，零外部客户端依赖；
  - **Canvas V1**：轻量云端兼容投影（按第 2.2 节逐项预检）；
  - **OTIO**：标准跨软件时间轴结构交换；
  - **剪映草稿 / 剪映 MCP**：明确降级为**可选人工精修出口**；适配器必须声明实测兼容的剪映版本，并报告缺失字体、外链原片转移需求及已烘焙项。即便剪映协议变更或完全不可用，核心 AI 剪辑与成片交付 100% 不受影响。

---

## 10. v1 / v1.5 / Non-Goals 边界与主验收场景

### 10.1 能力分期清单

| 级别 | 范围定义 |
|---|---|
| **v1 Must（必选核心）** | 单主序列 + 稳定 ID + `240,000 ticks/s`；Spine/Anchor/Track 与五种 `placement`；单文件 `project.json` SSOT 与三步原子提交；本地/云端混合资产 + 实测 probe + 路径安全 + 离线检查/收集；`usable_range` 坏帧标记、`trim/split/move/replace_asset`、`preserve_cut/overlap` 转场与 handles 保护、恒定变速、定格、基础变换/`cover/contain`、图片 Ken Burns、内置字卡模板；多轨独立音频、J/L-cut、淡化、BGM 循环与闪避、切点 SFX、旁白保护；SRT 导入导出、源时间字幕、确定性排版与安全区；CLI 语义事务（`plan/apply` + 幂等优先 + 乐观锁 + 撤销/检查点）、四层观察与 Visual QA 报告、本地核心导出与 Canvas V1 预检。 |
| **v1.5 Reserved（预留扩展槽）** | GLSL Shader 转场/滤镜（`shader` 能力族）；沙箱化确定性 HTML/CSS/GSAP 或 React 动效（`motion` 能力族）；贝塞尔关键帧曲线与变速曲线；音频自动卡点标记；智能视觉选镜；基于词级时间戳的文字驱动剪辑；多序列；OTIO 与剪映草稿适配器；Tauri 客户端 GPU/WebCodecs 实时预览与本地 MCP 双向事件联动；视觉追踪/抠像衍生资产。 |
| **Non-Goals（明确不做）** | Premiere/达芬奇级专业调色与全 HDR/广色域首版支持；专业 DAW 与 VST 插件生态；节点式合成与 3D 粒子引擎；执行 AI 写入的任意不可信脚本；云端多人实时协同（CRDT）；与所有第三方 NLE 双向无损互转；跨硬件字节级逐像素一致；在剪辑引擎里重写 AI 生成调度器；未经显式确认自动付费重生成或上传本地素材。 |

### 10.2 v1 唯一主验收场景（4×30 秒 AI 短片端到端）
- **输入**：4 段约 30s AI 生成视频 + 1 条完整或 4 段独立 TTS 旁白 + 1 首 BGM + 2 张产品图 + 字幕 + 若干可选 SFX；
- **端到端工作流**：从 Canvas 快照或生成 ID 建工程 → `survey` 抽帧标定 `usable_range` → 设 `protect_dialogue=true` 排布主故事线 → 裁掉首尾崩坏帧 → 施加自然转场、J/L-cut 与必要图文/定格补齐 → 配 BGM 闪避与切点 SFX → 挂源时间字幕与重点花字 → `preview` 抽帧拼图 + 连续音画复核 → 仅局部修正问题片段并复检受影响窗口 → 导出最终 MP4 + SRT + QA 报告 + 可续编 `.ttcut` → 未来客户端打开仍可逐轨精修。
- **11 条硬验收指标**：
  1. 剪短第 2 镜后，附着内容正确跟随、后续主轨自动顺延；
  2. `absolute` 锚定的 BGM 不被误移动；
  3. 无未知来源黑场空隙；
  4. 零旁白被截断或意外重叠；
  5. 绝不复用已标记为坏帧的源区间；
  6. `preserve_cut` 转场绝不偷偷改变总时长；
  7. 字幕与旁白不发生整体漂移；
  8. QA 报告真实绑定最终导出文件指纹；
  9. 未来客户端打开后仍保留全部非破坏性片段与挂点；
  10. 全流程零依赖剪映正常运行；
  11. 全流程零未经授权的付费生成或凭据泄露。

---

## 11. 冻结清单与“现阶段生成端”前置对齐指南

### 11.1 现在应冻结 vs 推迟至开发期决定

| 现在立即冻结（改造成本最高） | 推迟至实际开发期再决定（不阻塞当下） |
|---|---|
| Canvas 与 `.ttcut` 的上下游边界与快照语义 | 核心引擎最终用 Go 还是 Rust 实现 |
| `240,000 ticks/s` 时间基与 `[start, end)` 区间规则 | FFmpeg 具体编解码参数与滤镜图拼接细节 |
| 单文件 `project.json` SSOT、三步原子提交、缓存不增 revision | 代理编码格式与缩略图缓存策略 |
| `Spine / Anchor / Track` 语义与锚点失效规则 | Tauri 桌面端时间轴 UI 与 WebCodecs/GPU 预览实现 |
| `usable_range`、`preserve_cut/overlap` handles、`replace_asset` 语义 | Shader 与动效运行时最终选型（WebGL/wgpu/HyperFrames） |
| `protect_dialogue` 旁白保护与独立音轨语义 | 本地服务 IPC 机制（UDS / Named Pipe / localhost HTTP） |
| 语义事务、幂等优先于乐观锁、`revision` 单调递增、标准错误码 | 剪映特定版本号的草稿字段适配 |
| QA 分级身份绑定、字体确定性排版与兼容报告结构 | 全部 CLI 快捷子命令的最终细粒度参数名 |
| 7 级权限、路径逃逸防护与零隐式付费生成红线、4×30s 主验收场景 | 长期工程加速的分片并行渲染策略 |

### 11.2 现阶段生成端前置元数据对齐契约（P0 已立项落地）
在暂不开发剪辑器与桌面客户端的窗口期，优先在 `sub2api` 后端与 `ttapi` CLI 对齐以下 **P0** 元数据契约，统一字段命名为 `content_sha256`、`media_probe`、`media_ref`、`tts_timing`，按**资源生命周期与实际可得性诚实返回**（裸 TTS、未归档或已过期/删除媒体绝不承诺永久可重下载；任何未知值绝不冒充实测）：

| 优先级 | 对齐项 | 具体契约要求 | 边界与诚实红线 |
|---|---|---|---|
| **P0-1** | **不可变资产身份、血缘与摘要（`media_ref` + `content_sha256`）** | 按资源可得性稳定暴露 `resource_type`、`resource_id`、`take_id`（图片采用 `batch_id + custom_id + output_index` 复合身份）、血缘字段（`batch_id` / `node_id` / `sibling_asset_id` / `parent_resource_id`）、64 位小写十六进制 `content_sha256` 与 `byte_size`；仅在当前已持久化且未过期/未删除时提供受控 `fetch_path` | 摘要必须绑定实际交付的同一份字节；已过期/已删除/裸流资源保留稳定身份但不暴露有效 `fetch_path`；外部下载响应绝不泄露签名 URL |
| **P0-2** | **实测媒体流探针（`media_probe`）** | 落盘或下载探测实际流属性：`measured`（显式 bool 不省略）、`duration_source`（`probed`/`estimated`/`unavailable`）、`actual_duration_ms`、`actual_video_duration_ms`、`actual_audio_duration_ms`、`width`、`height`、`rotation`、`fps_num` / `fps_den`、`is_vfr` / `vfr_suspected`（`*bool`）、`has_audio`（`*bool`）、`audio_sample_rate`、`audio_channels` | 绝不用请求参数、容器时长或缩略图尺寸冒充轨道/原图实测值；缺少可靠证据时保持字段未知或 `measured: false`；元数据探针失败绝不影响生成、计费、归档与幂等状态 |
| **P0-3** | **TTS 时间对齐契约（`tts_timing`）** | 持久化画布 TTS 与 CLI TTS 统一提供 `text`、`actual_duration_ms`（仅实测时）、`timing_source`（`provider_word`/`provider_sentence`/`asr`/`unavailable`）及预留 `sentences[]` / `words[]` | 暂不支持时间戳的上游显式返回 `timing_source: "unavailable"`，严禁伪造均匀切分；裸 TTS 校验异常时仅引导保留 `operation_id` 与 `do_not_retry`，严禁触发再次付费生成 |
| **P1（可后补）** | **首尾帧提取、波形、节拍与视觉质量分** | 原片按 P0-1/P0-2 可靠获取后可在本地随时确定性重建 | 不阻塞现阶段开发 |
