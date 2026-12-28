# 知识库维护台 · kb-wiki-maintainer

只接入持续变化、需要跨页整理的大型知识库。**默认注册表为空**，没有定时扫描、后台写入或远端建库。独立进程、端口与卷，不改变 TTAPI、文档站、小型知识库或 WeKnora 的启动方式。Node.js ≥22、Git ≥2.28，无需安装 npm 包。界面离线可用，AI 编译及远端检索仍需对应服务。

## 本机运行

在本目录执行（默认回环地址，数据写入 `./data`）：

```sh
node --test test/*.test.mjs   # 或 npm test；临时目录、真实 Git、两个回环模拟服务
for f in src/*.mjs test/*.mjs; do node --check "$f" || exit 1; done
npm start
# 另一终端：curl -fsS http://127.0.0.1:18083/health
```

打开 `http://127.0.0.1:18083/` → 接入大型知识库 → 设置规范 → 投喂 → 审校 → 发布。在没有模型密钥时也能人工维护和做本地巡检。接入既有 WeKnora 只绑定 ID，**不反向导入、不接管旧文章**。优先使用空的专属远端库；已有同内容文档须先人工核准迁移，避免重复向量。每个远端 ID 只能同时绑定一个本地库。

### 配置

模板见 `.env.example`，本地可用 `node --env-file=.env src/server.mjs`；生产密钥从受保护运行环境注入，禁止写入仓库、素材、日志、页面或请求中的 KB 配置。

| 变量 | 默认 / 用法 |
| --- | --- |
| `WIKI_BIND_IP`、`WIKI_PORT` | `127.0.0.1`、`18083`；Compose 只映射一个宿主地址，容器监听 `18083` |
| `WIKI_DATA_DIR` | 本地 `./data`，容器固定 `/data`；仅限单实例独占、本机可信文件系统 |
| `WIKI_ADMIN_TOKEN` | 空则完全开放。共享网络、Tailnet 必须设置长随机令牌，限可信管理者；建议 TLS 及 ACL |
| `WEKNORA_BASE_URL` | `http://weknora-app:8080` |
| `WEKNORA_INGEST_API_KEY`、`WEKNORA_KB_KEYS_JSON` | 列库使用默认密钥；读写依次取 `weknora_api_key_env` 指向的环境变量、JSON 中本地 ID、远端 ID、默认密钥。仅向容器提供最小必需权限 |
| `WIKI_LLM_BASE_URL`、`WIKI_LLM_API_KEY` | `https://ds.turtleligpt.com/v1`，另注入模型密钥；服务追加 `/chat/completions` |
| `WIKI_LLM_MODEL`、`WIKI_LLM_TIMEOUT_MS` | `deepseek-v4.1-flash`、`90000`，可按库改模型 |
| `WIKI_MAX_BODY_BYTES`、`WIKI_MAX_DELETE_AUTO_MERGE` | `4194304` 字节、`3` 页 |
| `WIKI_MEM_LIMIT`、`WIKI_CPUS` | `256m`、`0.5`，仅 Compose |

## 数据和发布

`registry.json` 登记本地 ID；每个 `wikis/<kb_id>/` 都是独立 Git 仓库：

- `kb.json` 白名单元数据、`SCHEMA.md` 规范、`raw/` 不覆盖的原文和 JSON 元数据、`wiki/` 页面、`index.md` 目录、`log.md` 变更记录。目录和日志只读，自动生成。
- `.proposals/` 草案、`.lint/` 报告、`.sync-state.json` 路径 → SHA-256/远端 ID 映射和短暂的 `.transaction` 恢复标记不入 Git。必须备份**整个数据卷**，不能只备份 Git。不要直接编辑卷或启动多个副本。
- 每库写入串行。审批校验基线，版本变化则拒绝旧草案。一次发布先生成内容提交，再在日志提交里记录真实内容 SHA，最后一次性移动分支；`commit_sha` 是包含日志的版本，`content_sha` 是内容版本。回滚恢复目标页面、目录、规范与当时日志并追加回滚记录，不回退素材、绑定或 Git 历史。归档移动到 `archive/`，不删除远端或向量。
- 投喂先保留原文。标题和摘录可发送给 WeKnora；原文、备注、规范、截取的目录及相关页会发送给配置的模型，请先确认数据授权。单次素材最多 80000 字符，规范 16000，目录取前 16000，页面上下文每批最多 48000，默认 12 页。更大素材分批处理。巡检逐批执行，可能产生多次推理费用；本地结构检查免费。超大 diff 仅预览，须核实完整正文。
- 人工审校为默认。自动发布仅适合可信素材；删除超过配置页数**或**超过全库 30%、涉及未读全文的旧页都会暂停。巡检修复始终待审。投喂 `dryRun` 仍留存原文、调用模型和保存待审草案；对账 `dryRun` 不发远端请求也不写状态。
- 只同步 `wiki/**/*.md`，按 `title + '\n' + 带 SOURCE_URL/WIKI_PATH/CATEGORY/UPDATED_AT 头的正文` 哈希跳过未改页。先删失效文档，再逐页先删旧后建新，最后新增；删除 404 视为成功。每步落盘，`force` 重建所有已跟踪页面。**本地提交与远端并非分布式事务**：查看 `sync.failed/errors`，修复权限或网络后重跑对账，不重复审批。无可靠创建回执的 `unconfirmed` 条目禁止盲重放：停维护台、备份卷、核实远端；确认已创建则补齐实际 `weknora_id` 并去掉标记，确认未创建才移除该条，然后重新预览。已有跟踪记录禁止换绑；不要直接更换 WeKnora 实例或租户。

## HTTP API

JSON 请求和响应；错误形如 `{ "error": "说明" }`。启用令牌后，除首页、健康检查、登录/退出和登录状态外，均需 `Authorization: Bearer …`、`X-Wiki-Token` 或登录返回的 `HttpOnly; SameSite=Strict` 会话 Cookie。`kb_id` 格式 `[a-z0-9][a-z0-9_-]{1,48}`；页面路径相对 `wiki/`，如 `guide/start.md`，查询参数须 URL 编码。

| 路径 | 方法 / 请求字段 |
| --- | --- |
| `/`、`/health`、`/api/auth/status` | GET 控制台、健康、登录状态 |
| `/api/auth/login`、`/api/auth/logout` | POST `{token}`、POST 退出 |
| `/api/weknora/kbs` | GET `{kbs,warning?}`，无列库权限时可手填 ID |
| `/api/kbs` | GET 列表；POST `{kb_id,name,description?,weknora_kb_id?,weknora_api_key_env?,docs_origin?,publish_mode?:manual或auto,auto_sync_weknora?,llm_model?,max_context_pages?,schema?}` |
| `/api/kbs/:kbId` | GET 配置和同步摘要；PATCH 可变配置；DELETE `{confirm:true}` 归档 |

以下路径相对 `/api/kbs/:kbId`：

| 路径 | 方法 / 请求字段 |
| --- | --- |
| `/pages`、`/page?path=…` | GET 目录、GET 正文、DELETE 页面；PUT `/page` `{path,content,title?,summary?,category?,commitMessage?,syncWeKnora?}` |
| `/schema`、`/index`、`/log`、`/raw` | GET，素材加 `?name=…` 读取原文；PUT `/schema` `{content,commitMessage?,syncWeKnora?}` |
| `/ingest` | POST `{sourceTitle,sourceContent,sourceMeta?,note?,dryRun?}` |
| `/proposals`、`/proposals/:id` | GET 列表或详情；POST 详情后缀 `/approve` `{syncWeKnora?}` 或 `/reject` `{reason?}` |
| `/lint`、`/lint/:id` | GET 列表或详情；POST `/lint` `{scopePaths?,generateFixProposal?}` |
| `/sync` | POST `{dryRun?,force?}`；只对已绑定库执行 |
| `/history?limit=50`、`/rollback` | GET 最近 1–200 条；POST `{targetSha,syncWeKnora?}`，回滚默认同步 |

## 本机 CLI（供管理员与 AI 代理托管操作）

源码位于 `cli/kb-wiki.mjs`（零第三方依赖），可软链为 `~/.local/bin/kb-wiki`，默认读取本机隔离凭据 `~/.config/kb-wiki-maintainer/.env`（`0600`，含 `KB_WIKI_BASE_URL` 与 `KB_WIKI_ADMIN_TOKEN`）：

```sh
kb-wiki health
kb-wiki weknora-kbs
kb-wiki add-kb <kb_id> --name "<名称>" --weknora-kb-id "<id>" --schema-file ./SCHEMA.md
kb-wiki ingest <kb_id> --title "<标题>" --file ./doc.md
kb-wiki proposal <kb_id> <proposal_id>
kb-wiki approve <kb_id> <proposal_id>
kb-wiki lint <kb_id> --fix
kb-wiki sync <kb_id> --dry-run
kb-wiki rollback <kb_id> <target_sha>
```

## 4C8G 独立部署与撤回（另行授权）

1. 目标 `srv-image-124222154203`。发布前按项目与 Registry 核实主机、批准的 main 版本、目录、维护锁及回滚人。确认现有外部网络 **实际名称** 为 `weknora-net` 且能解析 `weknora-app`，不重启或修改 WeKnora。只部署本目录，备份原镜像和停写后的完整 `data/`。
2. 预建 `data/`，属主 UID/GID `1000:1000`、权限 `0700`。由授权运行环境提供独立 `.env`（`0600`），不要复用包含无关凭据的整份宿主环境。默认回环；仅在令牌及 ACL 生效后可改绑 `100.70.222.94`，不绑定公网。共享 Docker 网络的其他容器也能访问此服务。
3. 在批准的窗口执行 `docker compose config -q`、`docker compose build`、`docker compose up -d --no-deps kb-wiki-maintainer`，检查 `docker compose ps` 及所绑地址的 `/health`、未登录 API 返回 401。先用隔离测试库人工审校、预览对账，确认无误再启用同步。
4. 撤回服务：`docker compose stop kb-wiki-maintainer`，保留数据卷，切回已验证镜像并 `docker compose up -d --no-build --no-deps kb-wiki-maintainer`。内容回退优先用版本页回滚并核对远端；旧备份可能缺少新向量 ID，不能直接覆盖当前同步状态。禁止对共享栈执行 `down -v`。
