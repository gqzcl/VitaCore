# VitaCore 远程自动采集模块（纯 Go · 零外部依赖）

在无需本地 PostgreSQL 或 Python 的远程设备（如 MacBook）上，直接由单个静态 `pavo` 二进制（`CGO_ENABLED=0`，内置纯 Go `modernc.org/sqlite`）通过 HTTPS MCP 自动采集 **Codex** 与 **Antigravity** 的顶层纯文本问答，统一写入 `work` 域。详细服务端契约与 `capture.json` 说明见 [docs/REMOTE_CAPTURE.md](../../docs/REMOTE_CAPTURE.md)。

## 采集策略（默认开启 + 智能排除）

在 `~/.config/pavo/capture.json` 中设置 `"capture_all": true`（并将 `project_root` 设为例如 `/Users/alex`）后，不再维护目录白名单，改为按真实路径（先解析符号链接）排除系统、临时与敏感目录：

- 系统与临时目录：`/`、`/tmp`、`/private/tmp`、`/var`、`/private/var`（含 macOS `/private/var/folders/.../T/...` 基准测试沙箱）、`/etc`、`/private/etc`、`/System`、`/Library`、`/Applications`、`/usr`、`/bin`、`/sbin`、`/dev`、`/cores`、`/opt`。
- 敏感与内部目录：`~/.ssh`、`~/.gnupg`、`~/.aws`、`~/.kube`、`~/.docker`、`~/.password-store`、`~/.config/pavo`、`~/.config/vitacore-mobile`、`~/Library`、`~/.Trash`，以及路径中包含 `.git` 或 `qq-cat-sandbox` 的目录。
- 自动噪声过滤：`pavo hook codex` 与 `pavo hook antigravity` 静默跳过 Codex 内部 `# Overview` / `Generate 0 to 3 hyperpersonalized suggestions...` 自动建议提示词。
- 隐私与权限边界：开头加 `#private` / `#不记录` 或包含拒绝记录短语的轮次不采集；计划模式、子代理与敏感凭证会被跳过或脱敏；每次暂存与投递均由服务端 `CaptureMeta` 复核策略。

## 命令与文件说明

- **Codex Hooks**：直接调用 `~/.local/bin/pavo hook codex --remote-config ~/.config/pavo/capture.json`（无需 `route.py`）。
- **Antigravity 扫描**：`~/.local/bin/pavo hook antigravity --remote-config ~/.config/pavo/capture.json`（无需 `agy.py`），直接复用同一 `codexcapture.Store` 与 HTTPS MCP 会话，状态文件兼容 `~/.local/state/pavo/agy.json`（`version: 2`）。支持无工作区会话、任意非排除目录、多工作区会话与短轮次；跳过纯临时/敏感目录会话与子代理；策略隔离时推进游标不重投，临时网络故障保留游标下次重试。
- **定时补投**：`~/.local/bin/pavo hook codex --remote-config-dir ~/.config/pavo --retry`（无需 `retry.py`），扫描目录下所有 `*.json`（优先 `capture.json`）并清理过期队列与回执。
- `install-macos.sh`：编译当前架构的静态 `pavo` 到 `~/.local/bin/pavo` 并重启已加载的 LaunchAgent。
- `launchd/*.plist.example`：macOS LaunchAgent 模板（替换 `/Users/alex` 为实际主目录）。

## 验证与停用

```sh
go test -v -race ./internal/codexcapture/... ./cmd/pavo/...
"$HOME/.local/bin/pavo" hook codex --remote-config "$HOME/.config/pavo/capture.json" --check
```

停用时在 Codex 设置中移除对应 Hooks，并执行：

```sh
launchctl bootout "gui/$(id -u)/io.vitacore.agy"
launchctl bootout "gui/$(id -u)/io.vitacore.codex-retry"
```

随后把对应 plist 移出 `~/Library/LaunchAgents`。
