# Shanghai Delivery Guardrails

本目录实现东京 Core 与上海腾讯云中继节点（`srv-image-124222154203`，`/opt/sub2api-image-delivery/image-delivery`）之间的对象推送与视频直拉协议。

## 红线规则
1. **禁止再加二级子目录或静态窄 MIME 白名单**：对象 Key 仅校验 `deliveryPrefix` 边界与路径安全（无 `..`/空段/控制字符），MIME 仅校验格式合法性与安全黑名单；新业务目录（如 `digital-human-staging/`、`digital-assets/` 等）必须自动走中继。
2. **禁止硬编码生产桶名、地域或 CDN 域名**：COS Host 与允许直拉主机全部由运行时环境变量/配置推导并做 SSRF/HTTPS 安全校验。
3. **跨节点发布顺序（强制）**：修改本目录或 `backend/cmd/image-delivery/` 后，**必须先编译并更新上海节点 `image-delivery` 二进制，再蓝绿发布东京 Core**，严禁先发 Core 导致新协议或新目录被旧中继拒收。
4. **安全护栏保留**：Tailnet 来源 IP 绑定、公网 IP/重定向 SSRF 校验、视频直拉魔数与 443 端口校验属于安全边界，不可随意放宽。

## 改动后必跑校验
```bash
cd backend
go test -race -count=1 ./internal/pkg/shanghaidelivery/... ./cmd/image-delivery
go test -race -tags=unit -count=1 -run 'Test(Shanghai|BatchImageCOS|CCVideoLargeUpload)' ./internal/repository
go build ./cmd/image-delivery
```

> 总控索引见 `docs/operations/PROJECT_FEATURE_TREE_AND_GUARDRAILS.md`。
