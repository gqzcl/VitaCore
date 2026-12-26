# VitaCore (`pavo`)

[假面管理、QQ 插件配对与梦境审核](docs/MASKS.md)

> **PostgreSQL 18 单库驱动的跨模型个人 Agent 记忆、共享知识档案库与不可变人格内核**

![Go Version](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-18%20%2B%20pgvector-336791?logo=postgresql&logoColor=white)
![MCP Protocol](https://img.shields.io/badge/MCP-2026--07--28%20%2B%20Legacy%20%2B%20stdio-6B4FBB)
![Architecture](https://img.shields.io/badge/Deploy-Single%20Static%20Binary%20%2B%20Embedded%20Web-2EA44F)

**核心理念：换模型不换人。**  
在 Claude、GPT、Gemini、DeepSeek、Qwen 或本地模型之间任意切换时，底层推理模型只是可替换的无状态 CPU；**双时态个人记忆、防重踩坑墓地（Graveyard）、显式维护的知识档案库（KB）与 Git 托管的不可变 L0 人格** 始终由 **VitaCore (`pavo`)** 统一持有并精准投喂。

单个零依赖外部运行时组件（仅需 PostgreSQL 18 + 可选本地 Embedding 服务）的静态 Go 二进制 `pavo`，同时集成 **透明多协议网关、MCP Server、异步抽取/做梦 Worker、CLI 治理工具与内嵌个人 Web 管理台 (`/admin/`)**。

---

## 核心特色与设计亮点

- **数据驱动的 L0 人格与情境引擎 & 跨模型 6 桶编译器**
  - L0 配置（`persona-repo/`）托管于 Git 仓库与 PG 只读投影，支持在 `persona.ir.yaml` 自由定义通用工作原则、表达风格或自定义人格章节，并在 `modes.yaml` 定义 **1..N 个**自定义情境与正交的 `isolation_policy`（`full` / `work_isolated` / `incognito`），无需绑定特定角色设定。
  - **人类专属在线治理边界**：任何 Agent、MCP 工具或后台任务对 L0 保持**零写权限**；仅人类管理员可在 Web 管理台 `#/canon` 持 `PAVO_ADMIN_API_KEY` 通过 `/admin/api/persona` 在线编辑（表单/YAML/预设模板切换）并实时热同步至 PG18 与管理台全部页面，或通过 `pavo sync` 同步。
  - **Split-Prefix KV Cache 友好拓扑**：按 `Tools → L0 静态壳与模型补丁 → 静态基底 Anchors` 锁定缓存前缀断点；动态召回记忆、动态 Few-shot 与 A-Anchor 仅附着在最新用户消息尾部（`<vitacore_ephemeral>`），并在下轮自动剥离。
  - 集成滞回模态切档、模型家族校准补丁、切换模型时自动摘要旧异构回复的**跨模型历史净化器**，以及防长对话漂移的周期 A-Anchor。

- **PostgreSQL 18 单库全栈引擎（零多库同步）**
  - 全面利用 PG18 原生特性：`uuidv7()` 时间递增主键、显式 `STORED` `fts_tsv` 生成列、`halfvec` 按模型空间建部分表达式 HNSW 索引、`SET LOCAL hnsw.iterative_scan = relaxed_order`、`btree_gist` 排他事实防冲突，以及 `FOR UPDATE SKIP LOCKED` + `LISTEN/NOTIFY` 原生事务队列。
  - **混合 RRF 召回 + 时间回溯**：事件和事实都检索向量与词法，图谱最多扩散两跳。同一记忆跨路径累加排名，每路只计一次。可查「昨天发生了什么」「上周 部署」并用 `trace` 核对命中来源。保留双通道、日常遗忘衰减与 200ms 静态 L0 熔断。
  - **跨会话归纳与只读复盘**：自动标出多次出现的做法或结果。用 `pavo recall --reflect` 沿同一会话、图谱和明确因果陈述查找前后证据，区分先后、变化和矛盾。详情见[复盘示例](docs/MCP_AGENT.md#复盘和跨会话归纳)。

- **统一接入（MCP + Hooks + `/internal/*`）**
  - **轨道 A（MCP Server）**：同时暴露无状态 `POST /mcp`（MCP 2026-07-28 Streamable HTTP）、有状态 `/mcp/legacy` 与本地 `pavo mcp-stdio`，普通 Agent 默认通过 **15 个入口使用 44 项操作**（含只读虚拟 Markdown 文件系统 `memory_fs`），另有 4 项管理员操作、8 类只读资源/模板（含 `vitacore://fs/{+path}`），并原生支持 **Skills over MCP**（`io.modelcontextprotocol/skills`）。
  - **只读虚拟 Markdown 文件系统（`internal/vfs` + `pavo fs`）**：在 PostgreSQL 18 之上提供 `ls` / `read`（按行切片）/ `grep`（字面与 RE2 正则）探索 `/INDEX.md`、`/kb`、`/models`、`/memories` 与脱敏交互 `/sessions`，与 200ms 热路径解耦并复用全部隐私隔离边界。
  - **轨道 B（跨平台集成）**：内置 `/internal/recall`、`/internal/ingest`，开箱提供 Antigravity、Claude Code、Codex CLI Hooks 示例及 ChatGPT/Claude 历史归档冷同步脚本。

- **个人与 Agent 共享分类知识档案库 (`kb`)**
  - 统一档案卡片 + 分类动态 `field_schema` + 前缀编号（默认 `TECH`/`PROJ`/`SOP`/`EVNT`/`PERS`/`NOTE` 及自定义分类），同时支持结构化字段筛选、Markdown 正文与时间戳追加日志（`entries`）。
  - **渐进式检索**：默认仅返轻量摘要卡与片段，按需用 `kb_get_record` 拉取全量详情、双向关联图谱（Bounded BFS）、Unified Diff 版本对比与无损 `N+1` 回滚，支持分类合并重编号自动重定向（`kb_code_aliases`）与批量导入导出。
  - **8 路径写入安全阀**：所有写操作（含创建联动 `related_codes`、更新、追加、回滚、软删、恢复、链接管理、分类迁移）统一受分类策略（`direct` / `pending_review`）与人类审批门禁保护。

- **Light → REM → Deep 夜间离线做梦引擎**
  - 夜间定时或手动异步触发干跑，严格过滤非交互与已遗忘会话：Light 去重并更新共现 → REM 逐字回查 `conversation_turns` 引证核验 → Deep 执行结构性污点过滤、OpenClaw 多维晋升门控与加权艾宾浩斯遗忘。
  - [心智模型管理](web/README.md)可在梦境采纳后直达本轮写入结果，查看未置顶页面、修正正文、查看历史版本或置顶到简报。QQ 假面按对话来源分别归纳。
  - 高风险结论（晋升 L1 事实、L3 规则/死胡同墓地、`mental_models` 心智模型更新）全部以 `Unified Diff` 与人类只读日记 **`DREAMS.md`** 暂存待审，支持整批/部分采纳及**单事务完整快照回滚**。

- **纵深安全与隐私防护闭环**
  - **双级鉴权与会话绑定**：`PAVO_ADMIN_API_KEY`（人类管理员）与 `PAVO_MEMORY_API_KEY`（Agent）严格分权；非回环地址缺少密钥 `fail-closed` 拒绝启动；`/mcp/legacy` 强制主体绑定与逐包重新鉴权。
  - **统一记忆**。工作和生活共享同一租户的普通记忆与档案。保留来源和情境标签，默认跨标签检索，显式筛选先于排序。旧的 `work_isolated` 和工作工具标志只提示协作场景。无痕、提及策略、受众权限和人工日记仍单独校验。
  - **证据来源与血缘级联遗忘**：无源证据的 Agent `record_insight` 降级 `candidate`；`memory_forget` 会话遗忘同步级联删除心智模型并脱敏清理相关 Dream 提案、Diff 与日记；Memory Defense 入库前自动剥离密钥凭证。

- **内嵌个人管理台 Web UI (`/admin/`)**
  - 编译时一键内嵌至二进制（`make build-with-web`），默认运行期凭据仅驻留浏览器内存（本机回环地址可选记住），提供独立的 [08 密匣](docs/VAULT.md) 和 8 个交互房间（`00 核` / `01 回忆` / `02 时间` / `03 梦` / `04 墓园` / `05 假面` / `06 档案` / `07 心智模型`，昼/夜双主题）、L0 人格/宪法/情境可视化编辑与预设切换、服务端默认情境控制、全部 48 个原始 MCP 工具和 4 个精简入口的中文功能说明与描述实时覆写，以及知识档案库工作台（`Cmd/Ctrl + K` 指令面板、关联图谱与版本 Diff/回滚）。

---

## 系统架构总览

```mermaid
flowchart TB
    Clients["Chat Clients / IDE / Coding Agents<br/>Claude Code · Codex · Antigravity · Web UI"]
    subgraph Gateway["VitaCore Single Binary: pavo"]
        Internal["Internal Hooks API<br/>/internal/recall · /internal/ingest"]
        MCP["MCP Server<br/>Stateless /mcp · /mcp/legacy · stdio<br/>15 Agent Tools · 8 Resources"]
        Compiler["Cross-Model Compiler<br/>Split-Prefix KV · A-Anchor · Sanitizer"]
        Memory["Memory & KB & Dream Core<br/>A-MAC · Hybrid RRF · 8-Path KB Valve · Light/REM/Deep"]
        AdminWeb["Embedded Web Admin UI (/admin/)"]
    end
    GitL0[("Git L0 Persona Repo (:ro)<br/>persona-repo/")]
    PG18[("PostgreSQL 18 Single Core<br/>pgvector halfvec · Bitemporal<br/>SKIP LOCKED Jobs · KB · Vault")]
    Worker["Async Background Worker<br/>pavo worker + Nightly Dream Cron"]
    Embed["Local Embedding / LLM<br/>bge-m3-int8 (1024d) · Extraction LLM"]

    Clients --> Internal
    Clients --> MCP
    Clients --> AdminWeb
    Internal --> Compiler
    Internal --> Memory
    MCP --> Memory
    AdminWeb --> MCP
    GitL0 -->|Read-Only Sync| Compiler
    Memory --> PG18
    Compiler --> PG18
    Worker -->|SKIP LOCKED + NOTIFY| PG18
    Worker --> Embed
    Memory -.->|200ms Hard Timeout| Embed
```

### L0–L3 与知识档案库分层存储全景

| 层级 | 核心内容 | 权威存储 | 写入与审阅机制 | 上下文投喂位置 |
| :--- | :--- | :--- | :--- | :--- |
| **L0 不可变人格层** | Persona IR、不可变用户铁律、情境切档、基底锚点 | Git 仓库 (`:ro`) + PG 只读投影 | 仅人类 Git Commit/PR | **静态前缀区**（强 KV 缓存） |
| **L1 图谱与心智模型** | 实体、别名、双时态事实边 (`valid` + `system`)、`mental_models` | PostgreSQL 18 | Agent 无证据落 `candidate`；高信任或做梦审批转 `verified` | 静态模型 + 动态尾部 `<explicit_facts>` |
| **L2 情景记忆流** | 原始 `conversation_turns` 证据与自包含 `memory_episodes` | PostgreSQL 18 | 网关单事务入队；Worker 经 A-MAC + 墓碑过滤提炼；艾宾浩斯遗忘 | 动态尾部 `<subconscious_context>` |
| **L3 规则与死胡同墓地** | 可执行经验规则与避坑四元组（方法/失败原因/代价/替代方案） | PostgreSQL 18 | 跨 ≥3 会话做梦提炼 + 人类 Diff 审批或 `/bless` | 动态尾部高优先级置顶 |
| **共享知识档案库 (`kb`)** | 编号卡片、动态 JSONB 属性、Markdown 正文、时间线、图谱、版本 | PostgreSQL 18 (`0005–0007`) | 按分类 `direct` / `pending_review` 与 8 路径安全阀治理，支持无损回滚 | Agent 通过 `kb_*` MCP 渐进按需读取 |

---

## 快速开始

### 1. 环境准备

- **Go** `1.24+`
- **PostgreSQL 18**（需 `pgvector 0.8+`、`btree_gist`、`pg_trgm`；仓库内 `deploy/docker-compose.yml` 已开箱配好 `pgvector/pgvector:pg18`）
- **可选工具**：`goose` & `sqlc`（仅开发修改数据库 Schema 时需要）、`Node.js 20+`（仅编译前端时需要）
- **可选本地 Embedding**：推荐在宿主机 `127.0.0.1:11435` 运行 OpenAI 兼容的 `bge-m3-int8`（1024 维）；未启动或超时时自动平滑回退词法+图谱召回

### 2. 初始化配置与 PostgreSQL 18

```bash
git clone https://github.com/gqzcl/VitaCore.git
cd VitaCore
cp -n .env.example .env
# 如需在任意工作目录运行 pavo（如 Claude Code / Codex hooks），也可把配置放到 ~/.config/pavo/env 或设置 $PAVO_CONFIG
# 按需修改其中的 PAVO_MEMORY_API_KEY、PAVO_ADMIN_API_KEY 与 EXTRACTION / DREAM 模型密钥

make up        # 启动 PostgreSQL 18 容器
make migrate   # 执行 0001–0010 数据库迁移
```

若启用本机 Embedding 服务，可先用以下健康检查确认 `1024` 维向量输出正常：

```bash
curl -fsS http://127.0.0.1:11435/v1/embeddings \
  -H 'Content-Type: application/json' \
  -d '{"model":"bge-m3-int8","input":"VitaCore 本地嵌入检查"}'
```

### 3. 构建并启动（含内嵌 Web 管理台）

```bash
make build-with-web   # 打包 web/dist 并静态嵌入单二进制 bin/pavo
./bin/pavo sync       # 将 persona-repo/ L0 人格编译投影至 PostgreSQL
./bin/pavo serve      # 启动网关 (默认 http://127.0.0.1:8080，管理台 /admin/)
```

另开一个终端启动异步抽取与夜间做梦 Worker：

```bash
./bin/pavo worker
```

---

## 使用方式

### 方式一：通过 MCP 接入各类 Agent 与桌面客户端

[可选代码图谱](docs/CODEGRAPH.md)支持按 Git 提交找入口、追踪最多三层调用和分析影响范围。可按目录、测试文件和返回预算筛选，MCP 阅读时可用 `text_only` 避免双份结果。用 `pavo codegraph index` 生成可重建的 SQLite 缓存，可选 `--scip-go` 补充 Go 跨包调用。私有工作索引还可用 `--with-context` 附带受限的 Go 签名和函数片段。可选发布只读快照后，已连接的受信客户端可搜索各类 Git 已跟踪文本、按行阅读和核验项目记忆的代码依据。二进制与受保护文件只提供元数据。仅开放图谱时，工作服务或单独授权的 OAuth 客户端通过 `vitacore_read` 的 `code_graph` 操作按需查询。

需要 OAuth 的远程客户端请参阅 [MCP OAuth 2.1 授权、接入和撤销](docs/OAUTH.md)。

普通 Agent 默认看到 **15 个入口**，覆盖 44 项操作。先用 `bootstrap_session({})` 启动，再用 `vitacore_guide({})` 选操作。完整参数、预检与兼容接入示例见 [Agent 接入与写入指南](docs/MCP_AGENT.md)。

网页「核」的待审概况和手机待审角标都使用 `maintenance_status`。普通 Agent 可用 `vitacore_read({"action":"maintenance_status","params":{}})` 核对各队列。梦境按批次计数，假面课业、记忆和档案按条计数。

收到用户委托后，普通 Agent 可通过 `dream_list_pending`、`dream_inspect` 和 `dream_decide` 审核本租户梦境，另可用 `mask_list_lessons` 和 `mask_review_lesson` 审核假面课业，无需管理员密钥。详见[梦境审批](docs/MCP_AGENT.md#梦境审批)。

- **服务端默认情境与客户端绑定（模型免猜 `mode`）**：`mode` / `active_mode` 参数对模型均为可选项。未传时，服务端自动按「客户端连接绑定（`X-Pavo-Mode` 请求头、`/mcp?mode=<id>` 查询参数或 `pavo mcp-stdio --mode`） → 管理员持久化服务端默认情境（`PUT /admin/api/runtime-mode` / Web `#/canon`） → `modes.yaml` `default_mode`」顺序解析。工作和日常情境共享普通记忆，按需用 `scopes` 筛选。
- **在线微调 MCP 文案**：人类管理员可在 Web `#/canon` →「MCP 工具描述」查看每个工具的中文功能、适用场景与权限标注，并实时覆写/还原全局 `Instructions` 与工具描述（持久化于 PG18 `mcp_tool_overrides`，无需重启）。

- **无状态 Streamable HTTP（MCP 2026-07-28）**：`POST http://127.0.0.1:8080/mcp`（可按客户端绑定 `?mode=work_engineering` 或请求头 `X-Pavo-Mode`）
- **有状态兼容端点（MCP 2025-11-25）**：`http://127.0.0.1:8080/mcp/legacy`
- **本地 Stdio 直连**：工作场景可沿用以下启动方式，普通记忆仍跨标签可见。
  ```bash
  ./bin/pavo mcp-stdio --mode work_engineering --force-work-mode
  ```
  > `pavo mcp-stdio` 默认以 `--trust agent`（`assistant_derived`）运行；仅本人人工管理会话且确有需要时，才可显式传 `--trust admin` 或设置 `PAVO_STDIO_TRUST=admin`。

- **直接调用** · `bootstrap_session`、`recall_memory`、`memory_fs`、`record_insight`、`update_memory`、`commit_memory`、`memory_forget`、`kb_search`、`kb_get_record`。
- **[网页与移动端主动记忆](docs/MCP_AGENT.md#网页和移动端没有采集器时)** · 没有自动采集时，模型在答复前主动记下新偏好、决定或值得接续的讨论。没有会话编号可复用首次启动返回的 `fallback_session_id`。是否实际提交取决于客户端和模型的工具调用。
- **回顾一个主题** · `recall_memory` 会提示相关的当前档案，`memory_timeline` 支持 `events_only` 单看经历。参见[从一次回忆找到共同成果](docs/KNOWLEDGE_BASE.md#从一次回忆找到共同成果)。
- **按需调用** · `vitacore_guide` 按任务找入口、查参数或预检草稿，`vitacore_read` 扩展查询，`vitacore_write` 写档案或发起整理，`vitacore_manage` 审批梦境、管理关联与档案生命周期。例 `vitacore_read({"action":"kb_list_categories","params":{}})`。
- **整理一个主题** · 查看启动简报的整理提示，或用 `vitacore_read({"action":"memory_briefing","params":{"topic":"项目名"}})` 查看去重来源、发生时间和补录标记。参见[整理档案和修正经验](docs/KNOWLEDGE_BASE.md#整理档案和修正经验)。
- **兼容接入** · 原工具名仍可调用。`/mcp?profile=full`、`/mcp/legacy` 或 `mcp-stdio --profile full` 返回普通 Agent 的 44 个完整定义。管理员保留 48 个工具。人工日记仅管理员在非无痕情境读取。
- **只读资源**：`persona://l0/{mode}`、`memory://mental-models/{slug}`、`memory://dreams/latest-diary`、`memory://graveyard/active`、`kb://categories`、`kb://records/{code}`、`skill://{+path}`、`vitacore://fs/{+path}`
- **Skills over MCP（`io.modelcontextprotocol/skills`）**：默认随服务端发布 `vitacore-memory`、`vitacore-kb`、`vitacore-practices` 3 份可校验工作流技能（支持 `skills/list`、`skills/get`、`resources/directory/read` 与 `resources/read`），并可通过 `PAVO_SKILLS_DIR` 挂载人类只读自定义技能目录（增删改自动热更新，无需重启）。只支持工具调用时，可在精简目录用 `vitacore_guide({"skill":"vitacore-kb"})` 按需阅读内置技能。详情见 [Agent 接入与写入指南](docs/MCP_AGENT.md#skills-over-mcpio-modelcontextprotocolskills)。

### 方式二：使用 `pavo` CLI 与内嵌 Web 管理台

访问 `http://127.0.0.1:8080/admin/` 打开个人管理台（或开发态在 `web/` 下 `VITACORE_BACKEND_URL=http://127.0.0.1:8080 npm run dev`），填写管理凭据即可在浏览器内存会话内审阅做梦 `Unified Diff`、管理双时态图谱与操作知识档案库。

`pavo` 完整子命令速查：

| 命令 | 用途 | 常用示例 |
| :--- | :--- | :--- |
| `pavo serve` | 启动统一网关（MCP、`/internal/*`、`/admin/` 与 `/vault/`） | `./bin/pavo serve --listen 127.0.0.1:8080` |
| `pavo worker` | 运行异步记忆抽取、队列回收与夜间做梦调度 | `./bin/pavo worker` |
| `pavo mcp-stdio` | 以 stdio 运行 MCP Server（默认 `agent` 身份，支持 `--mode`/`--force-work-mode`/`--trust`） | `./bin/pavo mcp-stdio --mode work_engineering --force-work-mode` |
| `pavo doctor` | 一键自检配置路径、L0 仓库、PG18 迁移、Embedding、网关与冷启动耗时 | `./bin/pavo doctor`（或 `--json` / `--strict`） |
| `pavo hook` | 将内嵌 Hook 脚本安装到全局或项目目录并打印合并配置片段 | `./bin/pavo hook install --agent claude --global` |
| `pavo sync` | 从只读 Git `persona-repo/` 同步编译 L0 | `./bin/pavo sync` |
| `pavo export-persona` | 导出多客户端规则文件（支持 marker 安全合并） | `./bin/pavo export-persona --replace-markers` |
| `pavo recall` | 混合召回、时间回溯（`--from` 与 `--to` 配对）、排名解释；`--format ephemeral` 不注入诊断 | `./bin/pavo recall --scope work --trace "上周 部署"` |
| `pavo recall --reflect` | 按主题做只读复盘（支持 `--json`、显式时间窗口），不创建提案 | `./bin/pavo recall --scope work --reflect "连接失败"` |
| `pavo ingest` | 手动写入单轮对话进入异步抽取队列 | `./bin/pavo ingest --session s1 --scope work ...` |
| `pavo reembed` | 按模型空间增量补算/切换向量维度索引 | `./bin/pavo reembed --dry-run` |
| `pavo facts` | 审阅候选事实、设置实体别名与图谱查询 | `./bin/pavo facts pending` / `approve <id>` / `alias` |
| `pavo graveyard` | 检索历史死胡同教训四元组 | `./bin/pavo graveyard "docker"` |
| `pavo dream` | 手动触发离线做梦、审阅日记、采纳与单事务回滚 | `./bin/pavo dream --dry-run` / `accept <run-id>` / `rollback <run-id>` |
| `pavo forget` | 遗忘指定记忆、声明或整段会话（含级联清理与墓碑） | `./bin/pavo forget --session s1` |
| `pavo kb` | 知识档案库全功能 CLI（分类/检索/增改/追加/提案/diff/图谱/导入导出） | `./bin/pavo kb search "排错"` / `history TECH-0001` |

### 方式三：外部客户端 Hooks 与历史归档冷同步

- **跨项目配置发现**：`pavo` 按 `$PAVO_CONFIG` → `./.env` → `~/.config/pavo/env`（`$XDG_CONFIG_HOME/pavo/env`）顺序加载配置，并相对配置文件目录解析相对 `PAVO_PERSONA_REPO_DIR`，在任意工作目录均可直接启动。
- **[Codex 桌面远程采集](docs/REMOTE_CAPTURE.md)** · `pavo hook codex` 与 `pavo hook antigravity`（纯 Go · 零外部依赖，`CGO_ENABLED=0` 内置 `modernc.org/sqlite`）通过 HTTPS MCP 自动采集本机问答，支持 `capture_all` 智能排除列表、自动建议噪声过滤、不发正文的策略检查与 `--remote-config-dir --retry` 批量补投。macOS 安装脚本与 LaunchAgent 模板见 [`integrations/remote-capture/`](integrations/remote-capture/README.md)。
- **编码 Agent Hooks（`integrations/hooks/` + `pavo hook install`）**：支持 `pavo hook install --agent claude|codex|antigravity --global` 一键将脚本安装到 `~/.local/share/pavo/hooks/`；当设置 `PAVO_URL=http://127.0.0.1:8080` 时，Hook 优先走常驻网关 `/internal/recall` 避免冷启动超时，默认注入死胡同墓地警告并支持 `PAVO_HOOK_DEBUG=1` 写诊断日志。
  > Antigravity 的 `Stop` hook 缺少最终答复。需要自动采集时可单独启用 [桌面记录采集器](integrations/antigravity/capture.py) 与配套定时器。它等待顶层会话空闲且记录同步后，将完整问答交给 Worker。已由宿主采集的轮次无需再用 `commit_memory` 重交。
- **后台模型读取记忆**。在管理台启用「记忆抽取」后，抽取、成果复核和 REM 归纳共用该模型。Worker 会把精简人格、脱敏材料和同域相关记忆发给配置的接口。模型可按主题补查一次，可能带回档案摘要。无需另配 MCP 凭据。测试连接仍只发送虚构样例。详见[后台模型的只读上下文](docs/ARCHITECTURE.md#后台模型的只读上下文)。
- **合作成果复核**。启用抽取模型后，工作和项目中的单轮问答如被初筛或模型跳过，但助手报告了交付或验证结果，Worker 可结合本会话近期提问再判断一次。复核仅能生成注明助手报告的经历。管理台分流记录可查看“会话复核”原因。详见[异步摄入流程](docs/ARCHITECTURE.md)。
- **历史归档导入（`integrations/cold-sync/`）**：支持解析 ChatGPT 与 Claude 导出的离线归档 JSON，默认 `--dry-run` 预览确认后再导入。接入细节与注意事项详见 [INTEGRATION_PITFALLS.md](docs/INTEGRATION_PITFALLS.md)。

---

## 安全与生产部署建议

1. **双密钥分权**：务必分别配置高权限的 `PAVO_ADMIN_API_KEY`（仅本人持于 CLI / Web 管理台，用于审批知识库提案、硬删除、分类变更与跨租户操作）与常规 Agent 用的 `PAVO_MEMORY_API_KEY`。
2. **公网/局域网监听保护**：监听非回环地址（如 `0.0.0.0:8080`）时，网关要求必须配置 `PAVO_MEMORY_API_KEY`，未配置会在启动时直接失败退出。
3. **接入信任范围**。授权 MCP 客户端可检索当前租户的工作和生活记忆，包括原先设置 `PAVO_FORCE_WORK_MODE=true` 的客户端。仅向可信客户端授予记忆密钥或 OAuth 访问权。需要独立数据边界时应使用独立租户和独立凭据。
4. **L0 只读挂载**：容器或生产部署时请将 `persona-repo/` 以 `:ro` 只读方式挂载给 `pavo serve` 与 `pavo worker`。

---

## 目录结构与文档导航

```text
VitaCore/
├── AGENTS.md                        # 项目开发契约与工程铁律
├── cmd/pavo/                        # 单二进制 CLI 与子命令入口
├── docs/                            # 完整系统架构、KB 规范、阶段验收与人格设计文档
├── persona-repo/                    # Git 托管 L0 不可变人格仓库（运行时建议 :ro 挂载）
├── integrations/                    # 外部客户端 Hooks、远程采集模块与 ChatGPT/Claude 冷同步工具
├── deploy/docker-compose.yml        # PG18 + pgvector（含可选 PGroonga/ParadeDB）编排
├── internal/                        # 核心 Go 模块（core/config/app/httpauth/store/persona/mcp/oauth/vault/internalapi/memory/kb/vfs/dream/e2e）
└── web/                             # 本地个人管理台前端（Vite + React 19 + TypeScript）
```

详细设计与规格文档：

| 文档 | 内容说明 |
| :--- | :--- |
| [ARCHITECTURE.md](docs/ARCHITECTURE.md) | 总体系统架构、L0–L3 状态模型、PG18 引擎、双轨网关与安全演化（Schema `0001–0010`） |
| [KNOWLEDGE_BASE.md](docs/KNOWLEDGE_BASE.md) | 个人与 Agent 共享分类知识档案库 (`kb`) 详细设计、18 工具契约与 CLI/Web 使用手册 |
| [INTEGRATION_PITFALLS.md](docs/INTEGRATION_PITFALLS.md) | 跨平台接入（Hooks / Remote MCP / `export-persona`）与历史归档同步的工程避坑清单 |
| [web/README.md](web/README.md) | 管理台前端房间布局、运行期凭据边界与本地开发/构建说明 |
| [integrations/hooks/README.md](integrations/hooks/README.md) | Antigravity、Claude Code 与 Codex CLI 的 Hook 与 MCP 接入指南 |
| [integrations/remote-capture/README.md](integrations/remote-capture/README.md) | macOS 纯 Go 远程自动采集部署说明、安装脚本与 LaunchAgent 模板 |
| [integrations/cold-sync/README.md](integrations/cold-sync/README.md) | ChatGPT / Claude 离线归档冷同步导入与快捷指令脚本说明 |

---

## 开发与验证命令

```bash
make up               # 启动本地 PostgreSQL 18
make migrate          # 执行全部 SQL 迁移（0001–0010）
make sqlc             # 校验并生成 sqlc 数据访问代码
make check-hygiene    # 检查文档与迁移卫生约束
make test             # 运行全量 Go 测试（含 -race 竞态检测）
make build-with-web   # 构建前端并生成内嵌 Web 管理台的单一静态二进制 bin/pavo
```

### 会话习惯与实践回顾

迁移至 0014 后，MCP 可用 `set_practice` 逐项调整接续经历、检验经验和复核档案的启动提示。初始未启用。`link_memory` 支持记录经历的延续、实践支持与反例。无主题简报每天轮换一个档案复核位置。详见 [MCP 使用指南](docs/MCP_AGENT.md#逐步养成习惯)。

### 新会话如何接上最近的事

迁移至 0015 后，新会话调用 `bootstrap_session`，或在会话中用 `memory_briefing`，可读取当前可见的近期摘要、暂时印象和习惯试用状态。只有明确允许主动提及的摘要才进入这两个记忆栏目。更早的记忆仍可按主题查询。试用有截止时间，过期暂停提示，核对实际结果再决定是否保留。见 [简报与试用操作](docs/MCP_AGENT.md#近期记忆和印象)。

[委托模型领取和回交 REM 梦境](docs/DREAM_TASKS.md) · 工作和个人生活可共同参与每日选材，也可由本地 CLI 选定材料，MCP 回交后在「待审 → 梦境」审核。
