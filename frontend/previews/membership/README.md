# 会员界面本地预览

从 frontend 目录运行 `pnpm exec vite --config previews/membership/vite.config.ts`，打开
`http://127.0.0.1:5197/previews/membership/index.html?view=<场景>`；窄屏用 `narrow.html?view=<场景>`（390px iframe）。

场景：`member`（白银 460→黄金，92% 即将升级）、`member-zero`、`member-gold`、`member-platinum`、`member-diamond`、`member-star`、`member-top`（王者满级）、`member-topopen`（黄金为已开放最高级）、`member-levelup`（上次看到白银，本次一次性升级庆祝）、`member-manual`、`admin-self`（管理员测试）、
`summary`（个人资料/充值页摘要）、`rules`（后台等级规则）、`user-dialog`（用户管理里的单用户调整）。加 `&dark=1` 看深色。

使用真实组件，接口由本地夹具替代：等级规则发布一律被拒绝，单用户指定只改内存状态，不连接任何服务。
夹具里的参考并发 8 与说明文字只是示例，不是默认配置。

查看日常页头头像时，从 frontend 目录运行 `pnpm exec vite --config previews/membership-shell/vite.config.ts`，打开
`http://127.0.0.1:5198/previews/membership-shell/index.html?level=1`。可选 `level=0` 至 `6`、`level=none`（无等级数据），或加 `&dark=1`。该预览同样使用本地夹具，不读写真实账户。
