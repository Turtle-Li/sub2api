# TTAPI 画廊内部机器人自动点赞（Gallery Auto-Like）

用于在线上画廊冷启动阶段，对**真正观感较好、无明显 AI 崩坏**的作品进行**克制、自然、非均匀**的模拟社区点赞预热，避免画廊初期全员 `0` 赞导致的冷场感，同时确保：

- **零污染 `users` 表**：后端采用 `gallery_items.seed_like_count` + `gallery_bot_like_events` 独立审计流水表；真实用户点赞时重算公式为 `like_count = seed_like_count + COUNT(gallery_likes)`，两者互不覆写、随时可区分统计、随时可按单品一键回滚。
- **最小权限隔离**：仅需一枚仅勾选 **`gallery.auto_like`** 权限的 `adm_sc_` 细粒度管理员密钥，无法封禁用户、无法上下架作品、无法读取用户邮箱/余额或非公开 Prompt。
- **两级审美评审（每件作品只评一次）**：
  1. **L1 零成本硬过滤**：拦截被举报（后端已强制 `report_count = 0`）、测试/无意义标题（`test`、`111`、`测试` 等）、缺失封面/媒体地址的作品。
  2. **L2 多模态 VLM 视觉打分**：读取封面图（视频若宿主机安装 `ffmpeg`，额外抽前/中/后 3 帧拼图一起送检，防“封面党/中间崩坏”），调用轻量视觉模型（如站内 `gemini-2.5-flash`）按 `构图光影 40% + 无畸变崩坏 30% + 视觉吸引力 20% + 图文契合 10%` 打 `0–100` 分并持久化到 SQLite，**绝不重复烧费**；VLM 异常默认延迟至下轮重评，绝不盲点。
- **拟人分布与时间曲线（拒绝机械感）**：
  - **幂律留白**：`D(<55)` 恒 `0` 赞；`C(55–69)` 约 `74%` 保持 `0` 赞；`B(70–79)` 目标 `2–6` 赞（约 12% 留白）；`A(80–89)` 目标 `6–15` 赞；`S(>=90)` 目标 `12–26` 赞。
  - **防刷屏与新人激励**：同一作者 24h 内连发多件自动衰减；社区新人首帖达 B 档及以上优先获早期 1–2 赞正反馈。
  - **官方案例错峰冷启动**：14 条官方种子案例自动错开 `0–36h` 起跑并保留自然梯度。
  - **静默期 + 对数释放 + 作息波峰 + 自动退场**：新作品发布 `12–28` 分钟内绝不秒赞；按对数衰减曲线在 2–5 天内逐个 `+1` 滴灌；叠加北京时间作息权重（深夜几乎静默、午休/晚高峰活跃）；真实用户点赞起来后，单品与全站预算自动缩减退场。
- **服务端双重熔断**：后端强制校验 `GALLERY_SEED_LIKE_ENABLED` 总开关、单次 `delta ∈ [1, 3]`、单作品硬顶（默认 `45`）与每日全局硬顶（默认 `120`）。

---

## 快速部署步骤（Linux 服务器）

### 1. 签发最小权限 `adm_sc_` 密钥

登录 TTAPI 管理后台 → 系统设置 → 细粒度管理员密钥：
1. 新建密钥（如 `画廊自动点赞机器人`）；
2. **仅勾选**全局权限：`gallery.auto_like`（不要勾选 FullAccess 或其他任何权限）；
3. 可选填写运行机出口 IP 白名单；
4. 另准备一枚站内低成本多模态 API Key（用于调用 `gemini-2.5-flash` 做视觉打分）。

### 2. 安装脚本与配置（零第三方 Python 依赖，Python 3.9+ 即可）

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin sub2gallerybot
sudo mkdir -p /opt/sub2api/gallery-auto-like /etc/sub2api-gallery-auto-like /var/lib/sub2api-gallery-auto-like
sudo cp deploy/gallery-auto-like/*.py /opt/sub2api/gallery-auto-like/
sudo cp deploy/gallery-auto-like/config.example.json /etc/sub2api-gallery-auto-like/config.json

# 写入受保护密钥文件（禁止将密钥写入 config.json）
sudo install -m 0600 -o sub2gallerybot -g sub2gallerybot /dev/null /etc/sub2api-gallery-auto-like/admin_key
sudo install -m 0600 -o sub2gallerybot -g sub2gallerybot /dev/null /etc/sub2api-gallery-auto-like/vlm_api_key
# 分别把 adm_sc_... 与 VLM API Key 写入上述两个文件

sudo chown -R sub2gallerybot:sub2gallerybot /etc/sub2api-gallery-auto-like /var/lib/sub2api-gallery-auto-like
sudo chmod 0600 /etc/sub2api-gallery-auto-like/config.json
```

编辑 `/etc/sub2api-gallery-auto-like/config.json`：
- 填写 `ttapi_base_url`（你的线上域名）与 `vlm.base_url`、`vlm.model`；
- 将 `strategy.seed_salt` 替换为随机字符串（例如 `openssl rand -hex 16`）；
- 如需视频 3 帧拼图评审，确认宿主机已安装 `ffmpeg`（未安装会自动安全降级为仅看封面图）。

### 3. 先演练验收，再启定时任务

```bash
# ① 只评审不点赞：先肉眼抽查 VLM 对画廊作品的打分、分档与理由是否符合预期
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --evaluate-only

# ② 完整干跑：预览本轮拟点赞作品与所有作品的进度面板（绝不写库）
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --dry-run

# ③ 正式手动跑一轮并核对状态
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --once
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --status
```

### 4. 启用 `systemd timer`（推荐）或 `cron`

```bash
sudo cp deploy/gallery-auto-like/gallery-auto-like.service /etc/systemd/system/
sudo cp deploy/gallery-auto-like/gallery-auto-like.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now gallery-auto-like.timer
systemctl list-timers gallery-auto-like.timer
journalctl -u gallery-auto-like.service -n 50 --no-pager
```

---

## 日常运维与应急回滚

```bash
# 查看线上机器人赞 vs 真实赞汇总 & 本地质量分档分布
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --status

# 对某个作品一键清零机器人赞（保留所有真实用户点赞）
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --reset-item <public_id> --reason "manual_cleanup"

# 将某个作品拉入本地忽略名单（不再补赞）
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --exclude <public_id>

# 调整 VLM Prompt 后重评单件作品
sudo -u sub2gallerybot python3 /opt/sub2api/gallery-auto-like/gallery_auto_like.py \
  --config /etc/sub2api-gallery-auto-like/config.json --re-evaluate <public_id>

# 一键彻底停用（无需动数据库）
sudo systemctl disable --now gallery-auto-like.timer
# 或服务端环境变量设 GALLERY_SEED_LIKE_ENABLED=false 实现服务端硬熔断
```

---

## Apple Silicon Mac Mini 本地按需 VLM 模式（零线上 API 消耗）

除远端 OpenAI/Gemini 接口外，`evaluator.py` 原生支持 `provider_format: "local_mlx"`，可通过 `mlx_vlm_score.py` 在 Apple Silicon（如 Office Mini）上按需拉起独立子进程运行本地 4-bit 量化视觉模型（如 `mlx-community/Qwen2.5-VL-3B-Instruct-4bit`）：

- **闲时 0 MB 显存/内存**：仅当有未评分新作品时加载模型，评完立即退出释放全部统一内存；
- **生产超分自动让路**：配置 `vlm.comfyui_queue_url`（如 `http://127.0.0.1:8188/queue`）后，若 ComfyUI 有运行中或排队任务，自动顺延到下个周期；
- **视频 3 帧拼图**：可通过 `vlm.ffmpeg_bin` 指定本机 `ffmpeg` 路径，离线提取视频前/中/后三帧与封面同评；
- **LaunchAgent 定时调度**：模板见 `com.turtleli.gallery-auto-like.plist.example`（每 900 秒运行 + `--jitter-seconds 360` 随机抖动，仅需 1 枚 `gallery.auto_like` 权限的 `adm_sc_` 密钥，无需任何站内 VLM API Key）。

