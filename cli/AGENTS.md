# TTAPI CLI Guardrails

本目录实现 `ttapi` 跨平台命令行工具（OAuth PKCE / RFC 8628 Device Flow、图像/视频/数字人/配音/声纹/BGM/画布 CLI 工作流）。

## 红线规则
1. **三处版本号同步（CI 硬门禁）**：只要修改 `cli/cmd/`、`cli/internal/`、`cli/skills/` 或 `cli/go.mod`，必须同步更新以下 3 处版本号并通过检查脚本：
   - `cli/VERSION`
   - `cli/internal/commands/root.go`（`Version` 常量）
   - `backend/internal/handler/cli_release.go`（`LatestVersion`）
2. **路由契约禁止静默 404 回退**：CLI 通过 `doJSONGet` / `DoJSON` 调用的每一条 `/api/v1/cli/v1/*` 路由，必须在 `backend/internal/server/routes/cli.go` 真实注册（由后端 `architecture_guard_test.go` 机械校验）。禁止新增未注册路径再靠陈旧硬编码列表兜底。
3. **本地缓存隐私边界**：磁盘缓存文件必须保持 `0600`（Windows 继承私有目录 ACL），仅允许缓存无用户态的模型能力元数据，严禁写入凭据、报价、请求体或鉴权头。

## 改动后必跑校验
```bash
bash cli/check-version-bump.sh fork/main
cd cli && go test -race ./... && go vet ./...
cd ../backend && go test -count=1 ./internal/server/routes -run 'TestArchitectureGuard|TestCLI'
```

> 总控索引见 `docs/operations/PROJECT_FEATURE_TREE_AND_GUARDRAILS.md`。
