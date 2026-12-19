# 2C 4G 独立知识库中台部署手册（WeKnora Lite + TTAPI 中转 + 五层防乱聊）

本目录用于在一台独立的 **`2C 4G` 轻量云服务器** 上部署 **腾讯 WeKnora Lite**，作为 TTAPI 官方客服及你后续所有知识库项目的统一向量检索中台（**与东京 Core 网关、硅谷 `sub2-ext`/渲染节点完全物理隔离**）。

## 为什么这套组合最适合 2C 4G？

- **零重型依赖**：使用 `DB_DRIVER=sqlite`（内置 `sqlite-vec` 向量 + `sqlite_fts5` 全文检索）与 `STREAM_MANAGER_TYPE=memory`，免装 PostgreSQL/ParadeDB、Redis、Elasticsearch 与 MinIO，平时常驻内存仅 **~250–450 MB**。
- **全走外部 API**：对话模型直接走你自己的 **TTAPI 中转**（`https://api.ttapi.cloud/v1`），中文 Embedding 与 Rerank 走外部 API（推荐 `BAAI/bge-m3` + `BAAI/bge-reranker-v2-m3`），完全不吃小机 CPU/内存。
- **按需扩展复杂文档**：纯 Markdown/文本知识无需 `docreader`；后续新项目需要上传复杂 PDF/Word/图片 OCR 时，只需加 `--profile docreader` 即可启用。

---

## 第一步：在 2C 4G 新机上一键拉起 WeKnora Lite

```bash
mkdir -p /opt/ttapi-kb/data/files && cd /opt/ttapi-kb
# 将本目录 docker-compose.yml、.env.example、Caddyfile.example 上传至此目录
cp .env.example .env
# 编辑 .env，填入 openssl rand 生成的 WEKNORA_JWT_SECRET 与 32 字节 WEKNORA_SYSTEM_AES_KEY
nano .env
# 授权数据目录给容器内 appuser (UID/GID 1000:1000)
chown -R 1000:1000 ./data

docker compose pull
docker compose up -d
docker compose ps
```

在宿主机上可按网络需求二选一：
- **推荐：全私网零暴露模式（免域名、免国内备案、零公网端口）**：在 `.env` 将 `WEKNORA_BIND_IP` 设为本机 Tailnet IP（例如 `100.70.222.94`），无需 Caddy 或域名。东京节点、本机 Mac、Agent MCP 直接走 Tailnet WireGuard（实测东京 ↔ 腾讯 4C8G 点对点直连仅 `54ms`）访问 `http://100.70.222.94:18080`；
- **公网回源模式**：保持 `WEKNORA_BIND_IP=127.0.0.1`，在宿主机使用 Caddy（见 `Caddyfile.example`）或独立 Cloudflare Tunnel 暴露，后台界面建议加 Cloudflare Access 保护。

### 多知识库隔离路由（同一中台服务多个独立项目）
在网关环境变量中通过 `WEKNORA_KB_ROUTES_JSON` 为每个 `kb_id` 绑定独立的 WeKnora KB ID 与只读白名单 Key（甚至不同的物理实例地址）：

```json
{
  "ttapi": { "kbId": "kb-00000001", "apiKey": "sk-ro-ttapi" },
  "project-b": { "kbId": "kb-00000002", "apiKey": "sk-ro-project-b" },
  "private-iso": { "baseUrl": "http://100.70.222.94:18180", "kbId": "kb-00000003", "apiKey": "sk-ro-private" }
}
```

---

## 第二步：在 WeKnora 后台配置 TTAPI 中转模型与 Embedding/Rerank

打开 `https://kb.ttapi.cloud` 完成管理员初始化后，在「模型管理」中配置三类外部 API 模型：

1. **对话模型（LLM）**
   - 协议类型：OpenAI Compatible
   - Base URL：`https://api.ttapi.cloud/v1`
   - API Key：在 TTAPI 控制台专门新建一把**带日消费上限 + 单 Key 限速**的客服专用 Key
   - 推荐模型：`deepseek-v4.1-flash`（0.2x 极速性价比之王）或 `gemini-3.5-flash` / `gpt-6-luna`（均为 TTAPI 线上真实上架模型）
2. **向量模型（Embedding）**
   - 推荐：`BAAI/bge-m3`（中英文检索精度顶级，硅基流动国内节点实测仅 `76ms` 且免费/超低价，或阿里云百炼 `text-embedding-v4`）
3. **精排模型（Rerank）**
   - 推荐：`BAAI/bge-reranker-v2-m3`（硅基流动国内节点极速直连，显著提升中文混合召回 Top-3 精度）

---

## 第三步：创建知识库与最小权限 API Key

1. 在 WeKnora 后台新建知识库（如 **`TTAPI 官方文档库`**），记下其 `knowledge_base_id`（例如 `kb-00000001`）。
   - *后续每个新项目只需在后台新建独立知识库或 Workspace，彻底隔离互不串库！*
2. 在「API 密钥管理」创建 **2 把最小权限密钥**（权限严格分离）：
   - **只读检索 Key（给 Cloudflare Pages 客服网关用）**：仅勾选 `retrieve` 权限 + 绑定 `TTAPI 官方文档库` 白名单；
   - **入库同步 Key（给本地/CI 同步脚本用）**：勾选 `ingest` 权限 + 绑定目标知识库白名单。

---

## 第四步：将 41 篇 TTAPI 文档同步切片与向量化

在本地 `docs-site/` 目录执行：

```bash
# 先预检清单（不发请求）
pnpm run kb:sync:weknora -- --dry-run

# 正式增量同步 41 篇文档进入 WeKnora 切片 + 向量化
WEKNORA_BASE_URL="https://kb.ttapi.cloud" \
WEKNORA_KB_ID="kb-00000001" \
WEKNORA_INGEST_API_KEY="sk-your-ingest-key" \
pnpm run kb:sync:weknora
```

同步完成后，你可以在 WeKnora 后台直观查看每一篇文档被切成的向量块、手动微调个别易错话术切片，并实时做召回命中测试。

---

## 第五步：接通 `docs.ttapi.cloud` 边缘 AI 客服与五层防乱聊

在 Cloudflare Pages（`docs.ttapi.cloud`）的 **Settings → Environment variables** 配置以下变量（密钥类全部勾选 Encrypted Secret）：

| 变量名 | 用途 |
| :--- | :--- |
| `WEKNORA_BASE_URL` | `https://kb.ttapi.cloud`（配置后自动切换为 WeKnora 真向量+混合+Rerank 检索；维护期间自动平滑回退本地引擎） |
| `WEKNORA_KB_ID` | `TTAPI 官方文档库` 的 KB ID |
| `WEKNORA_API_KEY` | 第三步创建的 **`retrieve` 只读白名单 Key** |
| `TTAPI_SUPPORT_API_KEY` | TTAPI 控制台专为客服创建的**限额 + 限速 API Key** |
| `TTAPI_SUPPORT_MODEL` | 默认 `deepseek-v4.1-flash`（0.2x），可按需切换 `gemini-3.5-flash` / `gpt-6-luna` |
| `TTAPI_SUPPORT_API_URL` | `https://api.ttapi.cloud/v1/chat/completions` |

### 已内置的五层防乱聊 / 防白嫖保护
1. **Origin 域白名单 + 每 IP 每分钟限 8 次**，防外部脚本盗刷。
2. **输入硬限 400 字 + 最多 3 轮历史 + 输出硬封顶 600 Token**，杜绝贴长文/长代码白嫖。
3. **零 Token 前置话题门禁**：写作文/小说/周报/贪吃蛇、翻译整段文字、算命、闲聊、Prompt 注入等在调用 LLM 前直接 0 成本礼貌拒答并引导至 Playground。
4. **Answerability Gate**：WeKnora 检索相似度低于阈值且无实时价格/状态意图时，绝不放行模型自由闲聊，直接礼貌转人工。
5. **TTAPI 专用限额 API Key 双保险**：即使极端恶意流量，也不会打穿账户预算。
