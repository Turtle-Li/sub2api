# Deploy & Runtime Guardrails

本目录管理东京生产 Core 蓝绿发布、单副本 Worker 同步、`runtime-guard` 自愈与自动部署安装器。

## 红线规则
1. **冻结文件禁止擅改**：`deploy/aws-candidate/Caddyfile` 与 `deploy/aws-candidate/compose.proxy.yml` 属于冻结边缘配置，未经专项授权与独立 Caddy 发布评审严禁修改。
2. **新增非敏感环境变量走声明式透传**：在 `/etc/sub2api-autodeploy.env` 中使用 `SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS`（支持 `FEATURE_*`、`GATEWAY_*`、`SERVER_*`、`DIGITAL_HUMAN_*`、`VIDEO_STUDIO_*`、`CC_VIDEO_*`、`MEDIA_*`、`CANVAS_*`、`CLI_*`、`BATCH_IMAGE_*`、`BILLING_*`、`CONCURRENCY_*`、`RATE_LIMIT_*`、`LIBRARY_*` 等非敏感业务命名空间）；严禁将密钥/Token/Key/Vault/Socket、本地路径（如 `LIBRARY_LOCAL_DIR`）或已有受管配置列入透传。
3. **请求体三项上限**：`SERVER_MAX_REQUEST_BODY_SIZE`、`GATEWAY_MAX_BODY_SIZE`、`GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES` 直接设置（不要放进透传列表），遵循“发布值 > 源容器值 > 128 MiB 下限”；注意独立 Caddy 模板发布器仍校验 128 MiB 边缘契约。
4. **共享挂载契约与 Worker 边界**：`sub2api-blue-green-release.sh` 与 `sub2api-runtime-guard.sh` 共用 `deploy/sub2api-runtime-mount-contract.sh`，必须通过 `install-autodeploy.sh` 同步安装；`sub2api-worker-release.sh` 禁止继承 Gateway 专用 Vault env。
5. **发布权限铁律**：仅允许从 `main`（`fork/main`）发布生产；Push 不等于部署授权，严禁未经用户明确确认执行远程 SSH 写操作或触发线上发布。

## 改动后必跑校验
```bash
bash -n deploy/*.sh
shellcheck -x -P deploy -S warning deploy/sub2api-blue-green-release.sh deploy/sub2api-runtime-guard.sh deploy/sub2api-runtime-mount-contract.sh deploy/sub2api-worker-release.sh deploy/install-autodeploy.sh
bash deploy/tests/blue-green-external-runtime-mock-test.sh
bash deploy/tests/install-autodeploy-runtime-mode-test.sh
bash deploy/tests/phase4-blue-green-worker-test.sh
```

> 总控索引见 `docs/operations/PROJECT_FEATURE_TREE_AND_GUARDRAILS.md`。
