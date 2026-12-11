# 移动箱唛目录与打印

中心和节点目录协议版本为 2，智能搜索仍走 `/api/box-labels?search_mode=smart`，详情使用箱计划 ID。中心、节点和 Android 必须依次升级；旧目录需要全量同步。节点不能将旧版或缺少完整详情的目录声称为 v2。

| 文件 | 用途 |
| --- | --- |
| `edge-backend/internal/catalog/store.go` | 完整详情持久化、编码索引回填、轻量列表覆盖保护、同步确认时间 |
| `edge-backend/internal/catalog/box_label_search.go` | 产品/SKU/箱唛精确与前缀搜索、多级目标解析、版本检查 |
| `edge-backend/internal/catalog/print_lease.go` | 中心签名租约、设备证明、时间与持久化防重放验证 |
| `edge-backend/internal/catalog/syncer.go` | 可信目录公钥持久化、心跳确认快照仍为最新版本 |
| `edge-backend/cmd/fscm-edge/main.go` | 智能查询路由、设备授权、同步时间响应头 |
| `edge-backend/cmd/fscm-edge/label_print_web.go` | 直打授权、快照/映射/模板预检、只查询任务模式 |
| `edge-backend/internal/printing/service.go` | 厂家箱唛 1–100 份、持久化幂等查询 |
| `src/Fscm.Edge.Win/Models/BoxLabelSummary.cs`、`ManufacturerBoxMark.cs` | WPF 缓存序列化保留新增目录及打印快照字段 |
| `internal/catalog/*_test.go`、`internal/printing/service_test.go`、`cmd/fscm-edge/direct_print_test.go` | 搜索、混箱、索引升级、签名、重放、任务核对和份数回归 |
| `tests/Fscm.Edge.Win.UnitTests/BoxLabelSummaryTests.cs` | Windows 模型扩展字段往返序列化 |

离线打印需要中心预发的节点设备租约（8 小时、包含 `edge.print`）、设备签名、完整有效快照、局域网节点和可用打印机。公钥首次必须从已认证的中心注册/心跳获取。节点会拒绝映射目标、快照内容发生变化或超过 8 小时未确认同步的提交。

`POST /edge/print-jobs/direct` 支持 `lookup_only=true` 和原 `idempotency_key`，经过相同鉴权后只返回任务 ID/状态或明确未找到，不创建任务。超时重试使用同一个持久化幂等键；接口接收回执不能当作设备出纸回执。

验证命令：在 `edge-backend` 执行 `go test ./internal/catalog ./internal/printing ./cmd/fscm-edge`。Windows 模型测试要求 .NET 10 SDK；真实打印需另行指定测试箱唛、打印机和节点。


## 本次验证（2026-09-06）

`go test -p 1 ./internal/catalog ./internal/printing ./cmd/fscm-edge` 全部通过（Go 1.25.0，Windows）。`git diff --check` 和变更文件 UTF-8 检查通过。

`dotnet test tests/Fscm.Edge.Win.UnitTests/Fscm.Edge.Win.UnitTests.csproj --filter FullyQualifiedName~BoxLabelSummaryTests -m:1` 实际执行失败：本机只有 .NET SDK 8.0.408，项目目标 .NET 10，错误 NETSDK1045。未连接测试打印机进行真实出纸验证。
