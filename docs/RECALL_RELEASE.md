# 时间线与修正链发布检查

## 一键验收

先核对 GitHub main 与本机 HEAD。旧只读工作区可能仍指向 14cfc66，文件已更新，勿直接 reset 或覆盖本地修改。建议在小主机用干净的 main 检出，安装 Go、race 所需 C 工具链、Python 3 和 Node 依赖（在 web 目录执行 npm ci）。

```bash
# 默认只执行定向 race、三档预算契约回放、前端和 Hook 测试
bash scripts/verify_recall_release.sh

# 仅限可丢弃的独立 PG18 测试库。会执行 goose up 和测试写入
RECALL_TEST_DSN='postgres://tester@127.0.0.1:5432/vitacore_test?sslmode=disable' \
  bash scripts/verify_recall_release.sh --pg-test
```

默认不迁移、不读取生产 DATABASE_URL、不更新回放样本、不重启服务。逐步输出 PASS、FAIL 或 SKIP，失败即退出。第二种模式需要 psql、goose 和专用测试账号，使用 .pgpass 提供密码。URI 只接受单主机和以 _test 结尾的库名，可选 sslmode，禁止内嵌密码。脚本先只读核实实际库名和 PG18 版本，再跑离线检查、迁移、七项记忆集成测试和旧版摘要归组回归。库名无法证明物理隔离，先确认账号与实例均为测试专用。完整数据库、性能与真机验收仍按下文执行。

## 离线回放与误归组抽检

- 从仓库根目录运行下列命令。固定样本从查询结果行开始，覆盖 REM 草稿、召回打包、启动简报、Hook 渲染及前端渲染。它不检验真实 SQL、网络传输或设备端注入。

```sh
go test -race -count=1 ./internal/insight ./internal/dream ./internal/memory ./internal/mcp -run 'Test(Thread|REMResume|Resume)'
python3 integrations/hooks/test_hooks.py
(cd web && npm test && npm run build -- --base=/admin/)
```

- 对照 `web/testdata/resume.json`。八天的 #417 从分页定位丢失到尝试、失败、修正、验证与待办。完整视图应有七步，归组依据含相同工单。1500、720、210 三档按项目估算器核算材料预算。最紧档可以省略时间线，仍须保留“定位测试通过”和“待部署后验证窄屏”。检查 Hook 明示与静默通道均无旧方案甲、乙。另测 180 token 长日志和 360 字简报，不得截掉“失败，未发布”中的否定。仅在有意修改契约时单独设置 VITACORE_UPDATE_REPLAY=1 运行 TestResumeContract，审查差异并取消变量后重跑。
- 抽检同项目同功能的不同工单、不同文件、不同任务对象、桥接两组的模糊记录和超过 60 天的记录，应分开。再检查跨多天相同工单能合并、证据编号对应原文。对比阈值 75 两侧，记录误并与漏并，重点看重复使用的宽泛事项名。
- 浏览器按 320、375 像素和桌面宽度检查长标题、缺失字段、展开收起、重复定位高亮、筛选后失效、减少动态效果。核对 A→B→C 顺序，环和分叉不得伪装为线性修正链。

## 写入闭环

- 用 vitacore_guide 预检缺少锚点的项目草稿，核实返回建议且不写库。对照原始 turns，确认提交只排队，检查 lesson 的 ID、可信状态和 hints。测试含凭证的场景仅用模拟值。
- TestMemoryDBWriteCandidates 验证同域候选排除仅询问、跨域及已修正记录。候选读取只针对已验证且可主动提及的明示经验，限最近 24 条、最多返回 3 个 ID，25ms 超时即省略。无候选不保证唯一。模拟阻塞时确认写入仍成功。
- 对同域经验用 corrects 从新版指向前版，再用混排问句核对 MCP、简报、Hook。原位 update_memory 不会额外生成经验链。核查旧客户端忽略新增字段后仍可读回执。

## 独立 PG18 验证

- 使用已迁移的独立测试库，确认 pgvector、btree_gist、pg_trgm 和现用中文检索后端可用。设置 PAVO_MEMORY_TEST_DATABASE_URL 与 PAVO_DREAM_TEST_DATABASE_URL，避免连接正式数据。此版本没有新增表或迁移。
- 在测试库执行 `SELECT show_trgm('咖啡 乌龙茶');`，确认能生成中文三元组。若返回 `{}`，检查数据库的 `LC_CTYPE`。在 macOS 上可用 `en_US.UTF-8` 初始化独立测试库，单用 `C` 会导致中文多词召回测试漏匹配。
- 运行 `go test -race -count=1 ./internal/memory -run 'TestMemoryDB(WriteCandidates|ResumeCorrectionChain|LessonCorrection|Continuity|PracticeLinks|NamedProjectBeforeEventLimit|ProjectTermsBeforeLimit)'` 和 `go test -race -count=1 ./internal/dream -run 'TestDreamDB|TestREM'`，确认没有因环境变量缺失而跳过。完整 E2E 需要单独确认默认连接也指向测试库后再运行 `make test`。
- 用项目名加空格和短提交号或中文事项查询，例如 `OrchidCore 2b8cd91`、`OrchidCore 第五轮`。在默认词法后端，同一正文中同时命中两项的记录应在候选截断前优先，向量与图谱混排后仍能保留。加入 30 条以上仅命中项目名的干扰项，核对普通召回与自动召回在 210 token 预算下仍返回目标。项目后缀、过长的提交号、其他标签及静默材料不能冒充精确明示命中。时间窗和历史时点查询维持原排序。
- 在测试库建立 A 被 B 修正、B 被 C 修正的链。只用 A 的关键词查询，核对普通 MCP、自动召回和启动简报都只提供 C。再让 D 修正 C。仅命中 A 时，修正链查询应省略这条超出两跳的分支。命中 B 时可以返回 D。另测跨域、仅询问可见、遗忘、环和分叉。历史时段不应引入未来版本。
- 用两次会话跨日记录同一事项及干扰事项。重复同窗口 REM，检查源记录未改、没有额外总结行、证据可回查。核对审批前后、撤销、删除来源、无痕模式及预算耗尽。测量简报子查询和总召回耗时，确认 45ms 子预算和 200ms 降级。
- 在真实浏览器验证 REM 依据、重复点击、筛选切换、失效引用和窄屏显示。核对 CLI 和 HTTP Hook 对同一问题的明示与静默边界。

- 在独立测试库运行 `go test -race -count=1 -v ./internal/dream -run '^TestDreamDBSummaryLegacyGrouping$'`，确认两个子测试均执行。它模拟旧版把同日两条摘要合成一份无时间线的待审提案。新版审批时重算所引摘要的分组。同一工单仍可通过并回滚，不同工单应返回 `summary grouping changed since review`，原提案保持待审且不写入心智模型。这项检查仅适用于含 `summary_digest` 的独立摘要提案。LLM 综合提案及引文提案分别沿用各自的证据校验。
- 跨版本复核时，用旧版在独立测试库生成待审样本，换新版检查同一提案。另测来源改写、删除及收紧提及权限。若来源或分组变化导致校验失败，重新整理并人工核对，勿跳过校验。检查完整 Go 普通与 race 两轮的失败及跳过清单，确认库依赖测试实际执行。

## 发布与回退

- 核准 main 提交，保存当前二进制、配置和数据库备份。执行 `make build-with-web`，确认目标架构和内嵌控制台。
- 用现有部署方式替换小主机网关及 Worker，重启并核对 /healthz、服务日志与积压任务。更新设备端二进制及已安装的 Hook，刷新控制台。
- 验证启动简报、项目问法、修正链、时间线、无痕和采集去重。异常时恢复旧二进制与 Hook，重启并检查健康状态。未核实前不审批新提案。
