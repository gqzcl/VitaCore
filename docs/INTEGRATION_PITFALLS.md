# VitaCore (`pavo`) 跨平台接入与防踩坑工程规范

QQ 假面使用[独立的本机配对凭据](MASKS.md)，禁止复用管理密钥或桌面 MCP 凭据。主人私聊须跳过桌面自动采集，避免写入默认空间。

本文档说明如何将 VitaCore 接入 Antigravity、Claude Code、Codex CLI、Remote MCP 云端助手、浏览器脚本或移动端快捷指令，保护 L0 只读边界、多端隔离、KV-Cache 稳定性和公网安全。

---

## 1. 统一会话与客户端更新

HTTP 使用 `/mcp`，stdio 使用 `pavo mcp-stdio`。首次调用 `bootstrap_session({})`。人格资源为 `persona://l0/current`。管理页通过只读 `GET /admin/api/runtime-status` 获取召回遥测。

这是一次不兼容更新。同步更新网关、Worker、管理页、Hook 和其他客户端，重新加载工具目录。移除工具参数 `mode`、`active_mode`、`has_work_tools`，连接参数 `?mode=`、请求头 `X-Pavo-Mode`、`X-Pavo-Force-Work-Mode` 及相关 CLI 选项。旧的隐私标记不再阻止采集。升级前请停用不希望继续采集的目录。自定义工具文案由管理员手动核对。

同一租户默认跨标签召回。可用 `scopes` 或档案的 `scope_domain` 缩小结果范围。人工日记、密匣的共享别名与浏览器授权、项目发布、角色权限和受众限制分别由对应资源校验。原有表与历史数据可继续使用。

---

## 2. 导出人格时禁止静默覆盖宿主机全局规则文件

- **问题风险**：开发者通常会在全局 `~/.gemini/GEMINI.md`、`~/.claude/CLAUDE.md` 或项目 `AGENTS.md` 中编写项目规范、工作流要求或个人禁用清单。如果 `pavo sync` 或导出命令直接整文件覆写目标路径，极易误删人类维护的其他重要规则。
- **工程铁律**：
  - `pavo sync` 仅负责校验只读 `persona-repo/` 并原子激活 PostgreSQL 投影快照，**绝不写入宿主机或工作区外部规则文件**。
  - 多目标导出拆分为显式命令 **`pavo export-persona`**：
    1. 默认输出到标准输出或独立文件（例如 `--out .agents/rules/vitacore-persona.md`）；
    2. 如需嵌入已有 `GEMINI.md` / `CLAUDE.md` / `AGENTS.md`，必须使用 `--replace-markers` 配合 `<!-- VITACORE:BEGIN -->` 与 `<!-- VITACORE:END -->` 标记块做局部增量替换，完整保留标记块之外的全部原有内容。

---

## 3. 公网暴露 Remote MCP 的路径与鉴权隔离

- **问题风险**：本机 `pavo serve` 单二进制同时挂载了轻量记忆接口（`/internal/*`）、个人管理台（`/admin/`）、密匣（`/vault/`）和 MCP（`/mcp`、`/mcp/legacy`）。若通过 Cloudflare Tunnel、Tailscale Funnel 或反向代理把整个 `127.0.0.1:8080` 直接暴露到公网，会把管理台和局部内网接口一并暴露。
- **工程铁律**：
  - **路径白名单**：按需逐条增加 [OAuth](OAUTH.md) 和[密匣](VAULT.md) 的限定路径。基础 MCP 公网反代/隧道层**仅允许转发 `/mcp`**（及按需 `/mcp/legacy`）；**严禁暴露 `/admin/`、`/admin/api/*`、`/internal/recall` 与 `/internal/ingest`**。
  - **强制鉴权**：只要开启公网转发，服务端必须配置强随机 `PAVO_MEMORY_API_KEY`（绝不裸奔无鉴权开放个人记忆库），使用 HTTPS 传输，且客户端凭据只能填入平台安全凭据配置栏（禁止发进对话内容）。
  - **严格 CORS 白名单**：`/mcp` 与 `/internal/*` 的 CORS `Access-Control-Allow-Origin` **禁止使用通配符 `*`**，仅精确回显 `PAVO_ALLOWED_ORIGINS` 白名单内匹配的 Origin。

---

## 4. 浏览器扩展或 Hook 注入 `<vitacore_ephemeral>` 的去重与观感防线

- **问题风险**：通过本地 Agent Hooks 或浏览器扩展向大模型注入 `<vitacore_ephemeral>` 记忆块与开场锚点时：
  1. 聊天历史里如果连续保留每轮注入的 `<vitacore_ephemeral>`，下一轮回流写入时会导致记忆自我污染与数据库重复放大；
  2. 直接拼接到网页聊天框可见 DOM 中发送，会导致用户聊天记录界面充斥系统标签，影响阅读观感。
- **工程铁律**：
  - 所有注入链路统一使用 `<vitacore_ephemeral>...</vitacore_ephemeral>` 包裹（其中 `explicit_facts` 与 `graveyard_warnings` 附带 `<item id kind scope>` 可操作属性以便修正/遗忘，而 `subconscious_context` 不透出 ID）；`/internal/ingest`、`pavo ingest` 与后台 `MemoryDefense` 在清洗阶段强制调用 `StripEphemeralBlocks` 剥离全部瞬态标签后再做链式去重哈希与抽取，确保**零回环再摄入**。
  - 浏览器前端代理优先拦截请求载荷而非污染可见输入框 DOM；本地 Agent Hooks（`pavo_recall.sh`）强制 200ms 硬超时熔断并在异常或超时时静默返回空字符串且退出码为 `0`，推荐设置 `PAVO_URL` 走常驻 `/internal/recall` 避免冷启动超时，并可设 `PAVO_HOOK_DEBUG=1` 排查问题。
  - Claude Code（`Stop`）与 Codex（`notify`）支持自动回写；Antigravity 的 `Stop` 不含回复正文，可单独启用[本机增量采集](../integrations/hooks/README.md#agy-capture)，与召回 Hook 相互独立。

---

## 5. 不要把复盘接到每轮召回的 Hook 上

每轮注入用 `/internal/recall` 或 `pavo recall --format ephemeral`，保持 200 ms 超时。需要核对前因后果时再单独发起[只读复盘](MCP_AGENT.md#复盘和跨会话归纳)。复盘最多耗时 2 秒，同一服务实例内每个租户每分钟限一次，包含只读请求。CLI 的 `--reflect` 始终只读；MCP 的 `reflect_synthesis` 要显式传 `read_only: true`，否则可能创建待审提案。

- **查上周的事件**：普通召回能识别「上周 连接失败」。复盘会把整个 `topic` 当作字面短语，不解析相对日期。把主题写成「连接失败」，另传 `time_window`；CLI 用成对的 `--from`、`--to`（含起点，不含终点）。
- **复盘只返回一轮**：若 `rounds[0].strategy` 为 `topic` 且 `added` 为 `0`，说明首轮没有可用于扩展的显式证据，并非超时。先检查允许的域和时间窗口，再用原记录中连续出现的短语查询。普通召回的语义命中或静默线索不保证能进入复盘。
- **核对排名**：单独运行 `pavo recall --scope work --trace '上周 连接失败'`。`--reflect` 不可与 `--trace`、`--query-timestamp`、`--graveyard`、`--budget` 或 `--format ephemeral` 同用。

## 远程 MCP 客户端

需要 OAuth 的客户端请见 [OAuth 接入与排错](OAUTH.md)。静态设备密钥不能用作 OAuth 客户端密钥。

## 独立管理域名与 Cloudflare Access

管理台使用专用域名和独立反代端口。MCP 和密匣原有域名继续拒绝管理路径。部署参考 [管理台反代示例](../deploy/admin-relay.nginx.example)。升级已有管理台时，同步示例中的精确路径白名单。除 `/admin/api/mental-models` 外，总览、对话、梦境、运行记录与经验库分别需要 `/admin/api/` 下的 `overview`、`sessions`、`dreams`、`activity` 和 `experience`。只在管理域名放行，保留原有 Access 校验，`/admin/api/oauth-owner` 仍限制在本机。

梦境列表能打开，但「刷新进度」或「让模型审核」返回 404 时，检查反代是否漏掉了子路径。单批建议需要 `POST /admin/api/dreams/review`，批量审核与进度分别需要 `POST` 和 `GET /admin/api/dreams/review-all`。按示例更新白名单，通过 `nginx -t` 后重载。登录后只读验证 `GET /admin/api/dreams/review-all?page=1` 返回 200 和审核进度。请勿通过发起真实审核来测试连通性。

1. 先在 Cloudflare Access 新建 Self-hosted 应用，覆盖整个管理域名，不填路径。只选 GitHub 登录。Allow 策略同时要求 GitHub 登录方式和所有者邮箱，按策略 ID 核实，避免同名策略混用。不要添加仅邮箱或 Everyone 的放行规则。
2. 保持 pavo 监听回环，配置不同的强随机管理员密钥和记忆密钥。向原有 `PAVO_ALLOWED_ORIGINS` 追加精确 HTTPS 管理来源。配置 `PAVO_ACCESS_TEAM`（团队短名）、`PAVO_ACCESS_AUDIENCE`（该管理应用的 64 位 AUD）、`PAVO_ACCESS_ORIGIN`（例如 `https://vitacore.example.org`，无尾斜杠）并重启网关。该应用放行的每个用户都会获得管理员权限，不得与访客或普通 MCP 客户端共享策略。
3. 在宿主机网络的 Nginx 中加载示例，替换管理域名、来源正则、网桥及 cloudflared 容器地址。需要 http_sub_module 在管理页插入自动连接提示，该标记不提供权限。原站 Host 固定为本地网关，保留 Origin 和 Sec-Fetch-Site，禁止转发客户端密钥、Cookie 和自定义认证头。仅向指定 API 传递隧道断言。不要记录请求头。
4. 在 Tunnel 里添加管理域名，转发到专用网桥监听端口。开启 [Protect with Access](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/origin-parameters/#access)，指定团队名和该应用唯一的 AUD。容器 IP 变化后需同步更新 allow。pavo 还会从团队的 `/cdn-cgi/access/certs` 获取公钥，独立验证签名、签发者、受众、有效期、用户主体、邮箱和应用令牌类型。只在同源请求通过检查后向内部处理器提供本机管理员身份。禁用此功能时删除三项 Access 配置及相关反代。
5. 未登录时检查根路径、静态资源、管理接口、健康检查和 MCP 均经 Access。登录后检查刷新自动连接、管理员工具列表，以及同域 /vault/ 可创建或恢复密匣。密匣仍需独立主密码或恢复码。OAuth 所有者设置只在本机管理。回退时先删除管理域名的 Tunnel 路由及对应 DNS，再撤掉端口、允许来源和 Access 应用。
