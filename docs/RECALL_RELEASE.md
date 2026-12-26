# 时间线与修正链发布检查

## 独立 PG18 验证

- 使用已迁移的独立测试库，确认 pgvector、btree_gist、pg_trgm 和现用中文检索后端可用。设置 PAVO_MEMORY_TEST_DATABASE_URL 与 PAVO_DREAM_TEST_DATABASE_URL，避免连接正式数据。此版本没有新增表或迁移。
- 运行 `go test -race -count=1 ./internal/memory -run 'TestMemoryDB(ResumeCorrectionChain|LessonCorrection|Continuity|PracticeLinks|NamedProjectBeforeEventLimit)'` 和 `go test -race -count=1 ./internal/dream -run 'TestDreamDB|TestREM'`，确认没有因环境变量缺失而跳过。完整 E2E 需要单独确认默认连接也指向测试库后再运行 `make test`。
- 在测试库建立 A 被 B 修正、B 被 C 修正的链。只用 A 的关键词查询，核对普通 MCP、自动召回和启动简报都只提供 C。另测跨域、仅询问可见、遗忘、环和分叉。历史时段不应引入未来版本。
- 用两次会话跨日记录同一事项及干扰事项。重复同窗口 REM，检查源记录未改、没有额外总结行、证据可回查。核对审批前后、撤销、删除来源、无痕模式及预算耗尽。测量简报子查询和总召回耗时，确认 45ms 子预算和 200ms 降级。
- 在真实浏览器验证 REM 依据、重复点击、筛选切换、失效引用和窄屏显示。核对 CLI 和 HTTP Hook 对同一问题的明示与静默边界。

## 发布与回退

- 核准 main 提交，保存当前二进制、配置和数据库备份。执行 `make build-with-web`，确认目标架构和内嵌控制台。
- 用现有部署方式替换小主机网关及 Worker，重启并核对 /healthz、服务日志与积压任务。更新设备端二进制及已安装的 Hook，刷新控制台。
- 验证启动简报、项目问法、修正链、时间线、无痕和采集去重。异常时恢复旧二进制与 Hook，重启并检查健康状态。未核实前不审批新提案。
