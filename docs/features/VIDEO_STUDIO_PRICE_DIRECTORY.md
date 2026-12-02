# 生视频工作台：共享价卡与个人报价

管理员仍在原来的分组价格编辑器保存一次。`groups.model_pricing`、`video_model_prices`、原有分组档位及倍率仍是计费依据；不另设 JSON 文件，不双写零售价。所有用户共用的是**模型与基础价卡**，不是 `GET /api/v1/video-studio/models` 的完整响应。

| 何时 | 服务端做什么 |
| --- | --- |
| 升级、已有分组 | 迁移 `303_video_studio_price_directory.sql` 在安装触发器的同一事务回填 Postgres 读表。旧应用在灰度期间照常写原表，也会更新读表。 |
| 改价、改分组状态或白名单 | 数据库在同一事务更新或删除该组的价卡；事务回滚则旧卡仍有效。内容没变不改版本。管理员编辑分组成功后，处理保存的实例会预热变更项；实例启动时也预热。 |
| 普通用户、切号或另一实例首读 | 一次查询校验有效用户、分组授权、私人倍率及价卡版本。命中只返回版本和个人字段，未命中在**同一条查询**取已生成的卡，不扫描完整账号、不重建价目表。第二次查询批量检查分组绑定、映射、可调度状态与配额。 |
| 显示与提交 | 视频显示开关及官方参考价单独从共享设置核对版本。按用户、钱包/Key、倍率与币种在内存展开各档时长，生成个人 `quote_id`。提交重新核对价格；旧报价返回 `409`，不占款、不下单。 |

应用进程内最多保留 64 张解码卡，每卡上限 128 KiB；超限仍可直接读取持久读表。L1 未预热、服务重启或管理员经另一个实例修改都不依赖用户重建或等 TTL。每次读取以当次数据库可见版本为准。存储错误不会降级为上次个人报价。目录不携带上游密钥，不缓存用户余额、授权、最终报价或 `quote_id`；HTTP 仍为 `private, no-store`。Agent 必须有当前有效且一致的用户/分组绑定，不能继承仅工作台网页可用的共享授权。历史成片、订单、账本及无限画布无变更。

## 验证与口径

从 `backend/` 执行。所有生成网关均为本地替身，数据库/Redis 为临时测试容器：

```sh
go test -tags unit ./internal/service ./internal/handler -run 'TestVideoStudioDirectoryMatchesPerJobBilling|TestVideoDisplayDirectoryChecksPeerSaveAndOutageBeforeServing|TestVideoStudioSavedPriceInvalidatesPreviouslyIssuedQuoteBeforeReservation'
CI=1 SUB2API_TEST_POSTGRES_IMAGE=postgres:16-alpine go test -tags integration -count=1 -v ./internal/repository -run 'TestVideoCatalogue|TestStudioAgent|TestVideoStudio|TestWorkBuddyVideo|TestGoodPut(Wan|Video)'
```

四模型隔离夹具的数据库读次数（价目服务，不含 HTTP 鉴权与独立显示策略查询）：首用户 **28 → 至多 3**，同用户再次和第二用户分别 **23 → 2、27 → 2**，空进程缓存及跨实例改价后均 2 次。计数包含夹具中首次加载的计费设置；不是 SLA 或生产响应时间。HTTP 验收另记录全部请求从发出到响应头以及完整响应耗时、状态码、可见模型与实际报价；只查目录即可，勿为测缓存发付费生成单。

## 发布与回退

迁移只新增派生表、函数、触发器，不改旧计费字段，不追溯冻结或已结算订单。按既有连接安全灰度流程；候选迁移/预检失败不切流。若需回退，确认当前兼容性和结算门禁，再用原受控流程恢复上一镜像，保留派生表和触发器供旧版写入。不要删除迁移记录、重置用户报价或手动清全站缓存。若要新增工作台模型或改变基础价来源，同时更新目录投影（新迁移）和全档计费对照测试。
