---
id: guide-security
title: 密钥安全与使用边界
category: 快速开始
module: guide
summary: 保护你的 TTAPI API 密钥、CLI OAuth 令牌与账号资产的安全最佳实践及防泄露红线。
keywords:
  - API Key 安全
  - 令牌泄露
  - 吊销密钥
  - OAuth 安全
  - 权限预设
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 密钥安全与使用边界

API 密钥与 CLI 授权令牌直接关联你的账户余额、订阅额度与创作资产。请遵循以下安全实践。

## API 密钥管理原则

1. **按设备与场景拆分密钥**：建议为每台电脑、每个项目或脚本创建独立 API 密钥，并设置清晰的备注名称。一旦某台设备遗失或配置泄露，可精准禁用单把密钥而不影响其他环境。
2. **善用消费上限与有效期**：面向测试环境或第三方客户端的密钥，建议在创建时配置消费额度上限（Quota）与过期时间。
3. **严禁公开分享**：
   - 不要把 API 密钥提交到 Git 仓库、公开代码片段或群聊截图。
   - 不要分享包含密钥的 `ccswitch://` 一键导入链接。
   - 联系客服排障截图前，请务必遮挡完整密钥字符串。

## CLI 授权与令牌保护红线

使用 [TTAPI CLI](/cli/) 时，本地通过 OAuth PKCE 或 RFC 8628 Device Flow 签发独立令牌（`ttapi_at_*` / `ttapi_rt_*` / `ttapi_dc_*`），默认以 `0600` 权限保存在本机配置目录：

- **禁止**读取、打印、上传或复制 `credentials.json`、`device-pending.json` 到聊天窗口、日志或镜像中。
- **禁止**在多台服务器或 Docker 镜像间打包复用同一份凭据文件；每台实例请独立执行授权登录。
- **按需缩小权限范围**：如果只需要 Agent 查询或生成而不允许删除画布/声纹，登录时使用 `--preset create`；纯只读场景使用 `--preset read`。
- **禁止转发令牌到外部下载链接**：下载成片或图片请直接使用 `ttapi image/video/bgm/canvas download` 命令，不要手动把 `Authorization` 头附带到 COS 或签名 URL 请求中。

## 怀疑密钥泄露怎么办？

1. 立即登录 [API 密钥管理页](https://ttapi.cloud/keys) 禁用或删除疑似泄露的密钥。
2. 如涉及 CLI 授权泄露，在控制台 [CLI 连接管理](https://ttapi.cloud/settings/cli) 或本机执行 `ttapi logout` 立即吊销会话。
3. 如涉及 MCP 客户端授权，在 [MCP 管理页](https://ttapi.cloud/settings/mcp) 一键撤销对应客户端授权。
4. 前往 [使用记录](https://ttapi.cloud/usage) 核对近期异常调用。
