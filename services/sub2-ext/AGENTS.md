# sub2-ext Microservice Guardrails

本目录是部署在**硅谷节点**的独立外围微服务，独立拥有并托管以下 3 个完整业务域：
- `shop`（自营商城）
- `rewards`（签到/任务/农场/转盘/75 张藏卡）
- `channel_monitor_v3`（模型状态页 `/status` 与故障页 `/incidents`）

## 红线规则
1. **改对地方**：Core（`backend/`）已在 Phase 3 删除这 3 个模块的旧本地业务实现，只保留 `ext_bridge` 代理与钱包账本内部接口；涉及商城、藏卡/奖励、状态页功能必须改在 `services/sub2-ext/`。
2. **零 Core 业务依赖**：严禁在 `services/sub2-ext/` 中 import `backend/` 下的任何包，保持完全独立 Go Module 边界。
3. **跨区发布顺序与镜像构建**：必须基于干净源码（`git archive`）构建 `linux/amd64` 镜像；涉及跨区协议或新接口变更时，**先发布硅谷 `sub2-ext`（含前向 SQL 迁移），再发布东京 Core**。
4. **模型白名单防漂移**：更新 Core 模型列表后，同步检查 `internal/monitorv3/allowlist_openai.go` 是否需要对齐（避免状态页规范化漏匹配）。

## 改动后必跑校验
```bash
cd services/sub2-ext
go test -race ./...
go vet ./...
```

> 总控索引与双端发布 SOP 见 `docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md` §6。
