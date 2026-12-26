# VitaCore (`pavo`) 前端界面 (`web/`)

本目录为 VitaCore 的个人记忆、人格与共享知识档案库界面（Vite + React + TypeScript），通过 Go 后端挂载的 `/healthz`、`/mcp`（及 `/mcp/legacy`）与人类管理员专属的 `/admin/api/*` 接入。打开后输入运行期 `PAVO_ADMIN_API_KEY` 或 `PAVO_MEMORY_API_KEY`（或经 Cloudflare Access 自动登录）连接本机 `pavo` 实时数据。

## 八个房间、独立密匣与诊断抽屉

| 路径 | 房间 | 对应能力与 MCP 接口 |
| --- | --- | --- |
| `#/core` | **00 核** | L0–L3 四层同心核心画布、四大情境切档与标签筛选、五大家族引擎热插拔演示、服务端 200ms 召回熔断仪表（经 `/admin/api/runtime-mode` 的 `recall_fuse` 展示服务端真实召回耗时与降级状态，与 `/healthz` 连接往返延迟分开显示，避免外网/代理 RTT 误报熔断）、艾宾浩斯遗忘潮汐、`record_insight` 快捷写入 |
| `#/recall` | **01 回忆** | 混合召回与排名解释、时间线、跨会话观察、主题复盘、记忆流水、待审队列、Split-Prefix 预算与动态尾部预览、遗忘曲线实验台 |
| `#/time` | **02 时间** | 「经历与关联时间线」（人类管理员专属 `GET /admin/api/timeline`，默认按时间倒序游标分页加载、支持「最新在前 / 从早到晚」切换、节点类型筛选与点击展开两跳关系）、`query_graph` 与 `memory_briefing` 双时态演化泳道、`as_of` 时间切片游标、1–2 跳关系星座、`source_quotes` 证据抽屉、L1 心智模型（含 `memory://mental-models/{slug}`）及治理动作（完整 `record_insight`、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`） |
| `#/dream` | **03 梦** | 自动切入午夜梦墨主题；`dream_inspect`（支持按 `dream_run_id` 查询与 `memory://dreams/latest-diary`）、Light/REM/Deep 提案筛选与 Unified Diff、`dream_trigger` 与网页二次确认的 `dream_decide`。LLM 直接复用「记忆抽取」配置，启用时 REM 按情境标签归纳心智模型，QQ 假面对话按来源分别整理 |
| `#/graveyard` | **04 墓园** | `check_dead_ends` 死胡同四元组陈列、关键词预检与 `memory://graveyard/active` 资源查看 |
| `#/canon` | **05 假面** | 总览（动态展示实时 `PersonaOverview` 自定义章节、宪法条款、1..N 情境矩阵与服务端默认情境/客户端绑定切换 `/admin/api/runtime-mode`）、**编辑人格与宪法**（人类管理员专属 `/admin/api/persona`，支持条款表单、`modes.yaml` 情境表单、通用轻量/示例预设模板切换、YAML 源码编辑与热同步并实时刷新全页面）、**MCP 工具描述**（人类管理员专属 `/admin/api/mcp-tools`，为48 个原始工具、4 个精简入口与全局 `Instructions` 提供中文功能/场景/参数说明并支持在线覆写与一键还原） |
| `#/archive` | **06 档案** | 全部 18 个 `kb_*` 工具与 `kb://categories` / `kb://records/{code}`：分类动态 `field_schema`、安全阀 (`pending_review`) 与合并重编号、组合语法检索、`Cmd/Ctrl+K` 指令面板、关联图谱 SVG、`[[CODE]]` 双链 Markdown、时间线追加日志、Unified Diff 版本回滚、提案审批、回收站与 JSON/Markdown 批量导入导出 |
| `#/models` | **07 心智模型** | 搜索、查看对话来源与历史版本、修正内容、置顶或取消置顶。按 `#/models?run=<dream_run_id>` 查看本轮写入结果。 |
| `/vault/` | **08 密匣** | [浏览器加密、独立解锁、备份、受控使用](../docs/VAULT.md) |
| 顶栏右侧 | **系统与连接** | `/healthz` 延迟探测、`/mcp` 握手、精简与完整工具目录权限检查、`/mcp/legacy` 会话探测、管理员 `tenant_id` 覆写、`resources/read` 直读器与本机 CLI 能力边界说明 |

## 共享记忆和待审入口

在「核」切换工作或日常情境，默认可检索工作、生活、项目、知识和通用记忆。旧的 `work_isolated` 标识仍可使用。无痕情境不展示待审概况。切换情境不会改写历史记录或开启自动采集。

首页从 `maintenance_status` 读取统计。梦境按批次，其余按条计数。若读取失败，点击「刷新」重试。

- 「梦境」打开 `#/dream?pending=1`。分页读取待审批次，按编号加载所选详情。普通记忆凭据即可核对提案并提交整批决定，只有管理员可读取人工日记。
- 「假面」打开 `#/canon?lessons=1`。普通记忆凭据可提炼或驳回待审课业，管理员可配置假面和撤回已采纳课业。
- 「记忆」进入回忆的待审队列，「档案」打开 `#/archive?view=proposals`。审批记忆候选、修订和档案提案需要管理员权限。

## 回忆与复盘

- **回忆 → 召回实验**：按需选择情境标签，输入「上周 部署」或指定相对日期基准。指定区间时按浏览器本地时间填写起止（含起点、不含终点），仅填关键词，留空则看事件时间线。「解释排名」显示明示结果的分路名次、RRF 与调制系数，不进入动态尾部。跨会话观察旁的编号可定位支持它的事件。
- **回忆 → 主题复盘**：输入原文短语，日期另选区间。默认只读，查看各轮新增证据、分歧、时间与因果陈述，点击编号核对来源。也可从「时间 → 治理动作」进入。每租户每服务实例每分钟一次，暂存会另做一次复盘，不是保存上次结果。
- **回忆 → 待审队列**：选择「复盘并尝试暂存提案」并确认后，符合条件的结果才会进入队列。采纳时重新核对证据，若已变更，请驳回过时草稿并重新复盘。采纳后可在提案卡查看独立模型的资源 URI，不会覆盖同名模型或自动置顶。

## 梦境审阅

采纳心智模型后，点「查看写入结果」查看本轮写入的页面。页面按当前状态展示，点击「查看来源梦境」核对原提案。驳回项不会写入，已回滚的版本也不会留在列表。没有结果时请确认是否处于工作或无痕情境。

「心智模型」列出可见范围内的所有页面，支持按标题、正文和假面名搜索。「时间 → 简报置顶」只显示进入简报的页面。修正或置顶会增加版本号并保留旧内容，再次整轮回滚原梦境时会触发后续修改保护。遇到版本冲突，请复制要保留的修改，取消编辑并刷新后再核对。

打开「梦」先读提案卡片。心智模型会将标题与正文保存为后续回答可参考的主题页。核对是否误解原意或遗漏适用条件，更新已有页面时展开「原版本」对照。「查看依据」列出相关引文与跨会话观察，来源轮次编号不同于召回事件编号。日记仅供人阅读。其他提案会说明要验证的事实、适用的规则、要降低优先级或归档的记忆、共同出现次数的变化。

- 默认勾选本轮待审项。点击「已勾选」改为「将驳回」，可再次点击恢复。阶段筛选只改变显示范围。提交前回到全部提案，确认框会逐项列出结果。
- 提交会结束整轮。全选为 `accept`，部分勾选为 `partial_accept`，未勾选项通过 `exclude_proposal_ids` 传递并被驳回。取消全选后只能提交 `reject`。取消确认不会提交。
- 「技术详情」与「原始差异」保留原始字段和整轮差异。按运行编号查询可复核历史结果。回滚仍使用 `pavo dream rollback <run-id>`，受目标后续修改检查约束。

完整的排名、复盘与审批流程请使用已连接本机服务的管理员凭据。参数及证据边界见 [MCP 指南](../docs/MCP_AGENT.md#复盘和跨会话归纳)。

## 本地开发

在仓库根目录启动 PostgreSQL 18 与已构建的后端：

```bash
./bin/pavo serve
```

另开终端启动 Vite 开发服务器：

```bash
cd web
npm ci
npm run dev
```

访问 `http://127.0.0.1:5173/`（可通过 `VITACORE_BACKEND_URL` 调整代理目标）。页面启用严格 CSP，禁止内联脚本（`hmr: false`），修改源码后手动刷新即可。

## Go 同源托管

在仓库根目录执行：

```bash
make build-with-web
./bin/pavo serve
```

访问 `http://127.0.0.1:8080/admin/`。点击顶栏右侧「未连接 pavo」按钮，输入 `PAVO_ADMIN_API_KEY`（解锁管理员全部 48 个工具、知识库提案审批、分类管理、硬删除与正式批量导入）或 `PAVO_MEMORY_API_KEY`。

## 验证前端

```bash
cd web
npm run test
npm run build
```

构建产物输出至 `web/dist/`。

## 安全与凭据边界

- **运行期凭据边界**：默认仅保存于 `VitaCoreMcpClient` 实例内存字段，不写入 `sessionStorage`、Cookie 或 URL 参数；当访问本机回环地址（`localhost` / `127.0.0.1` / `[::1]`）且用户显式勾选「记住凭据」时，才会写入本机 `localStorage`（非回环地址自动禁用持久化）。
- **L0 物理只读与人工治理通道**：Agent、MCP 工具与夜间做梦引擎对 L0 保持零写权限；`#/canon` 下的 L0 编辑、服务端默认情境切换与 MCP 工具描述覆写通过独立 `/admin/api/persona`、`/admin/api/runtime-mode` 与 `/admin/api/mcp-tools` 路由严格校验 `PAVO_ADMIN_API_KEY`（拒绝 `PAVO_MEMORY_API_KEY`），经编译验证写入 `persona-repo/` 并热同步后立即同步刷新管理页全局展示。
- **高危写入确认**：`record_insight`（实时/精细写入）、`propose_memory_edit`、`reflect_synthesis`、`memory_forget`、`dream_decide`、`kb_review_proposal`、`kb_rollback_record`、`kb_delete_record(hard_delete)`、`kb_delete_category`、`kb_import_bundle(dry_run: false)`、写入 L0 `persona-repo/` 与实盘覆写/恢复 MCP 工具文案均需 `ConfirmDialog` 二次确认后才会发出调用。

## 记忆抽取

使用管理员凭据登录，在右上角 pavo 状态按钮打开「记忆抽取」，也可直接访问 `/admin/?settings=extraction`。本地规则不调用外部聊天模型。LLM 模式支持 OpenAI 兼容的 Chat Completions 和 JSON Output，可填服务根地址、以 /v1 结尾的地址或完整 /chat/completions URL。DeepSeek Flash 预设使用非思考模式。

- 「测试抽取」只提交一条虚构的读书笔记样例，校验结构化响应，不保存设置、不写记忆。测试会产生一次模型请求。
- 「保存并启用」后，当前服务租户的 Worker 从下次抽取及夜间做梦（Dream）开始共用该配置（不再读取 `PAVO_DREAM_*` LLM 环境变量）。该接口会收到精简人格、脱敏材料及同标签的相关旧记忆。抽取、成果复核和 REM 各可请求一次补查，可能附带同标签档案摘要并产生额外调用费用。启用前请核对接收方。模型不可用或输出无效时，抽取退回本地规则，Dream 该域不回退为单句切词模板。已处理的历史对话不会自动重跑。
- 接口地址不变时，密钥留空表示保留。更换地址需重新输入密钥。切回本地规则可选择同时清除已保存的抽取密钥。管理台设置优先于环境配置，不改写 .env。
- 设置保存在 PostgreSQL 的 runtime_settings，按租户使用 AES-GCM 加密。网关与 Worker 需配置相同的高熵 PAVO_ADMIN_API_KEY。轮换管理员密钥后需在管理台重新填写抽取配置。接口仅返回是否配置密钥，浏览器不持久化抽取密钥。

### OAuth 登录

在本机「假面 → OAuth 登录」设置、重置或关闭远程授权用的独立账号。需要管理员密钥。见 [授权指南](../docs/OAUTH.md)。

远程管理需使用[独立管理域名与 Cloudflare Access](../docs/INTEGRATION_PITFALLS.md#独立管理域名与-cloudflare-access)。GitHub 验证通过后，打开或刷新页面会自动连接 pavo，管理员密钥只在服务器端使用。点击顶栏 pavo 可以查看权限或退出 Access。密匣入口保留在管理域名，可直接创建、解锁和恢复。

召回实验以明示结果为主列，关联内的编号可定位证据。相关档案显示编号和版本，排名依据按需展开。切换标签、时段、预算或排名解释会清空旧结果并忽略迟到响应。尾部示意只演示当前结果的组织方式，实际 Hook 另有自动筛选和预算。降级时请重试，不能据此判定没有记忆。

REM 提案的“查看依据”可展示跨会话时间线。召回实验中的时间线只引用本次可展示的记录。点击编号会再次核对当前结果和页面目标，重复点击时重新定位，筛选变化时旧目标失效。若有引用缺失，页面显示提示，不跳到其他记录。

时间线默认收起，优先显示有来源的结果和后续。展开可按步骤核对证据与归组依据，分数仅反映归组信号强度。经历页仅对当前可见的无分叉、无环修正链给出线性顺序。离线渲染测试与 Go 共用 testdata/resume.json，更新方式见 docs/RECALL_RELEASE.md。
