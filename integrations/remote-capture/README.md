# VitaCore 远程自动采集模块（纯 Go · 零外部依赖）

在无需本地 PostgreSQL 或 Python 的远程设备（如 MacBook）上，直接由单个静态 `pavo` 二进制（`CGO_ENABLED=0`，内置纯 Go `modernc.org/sqlite`）通过 HTTPS MCP 自动采集 **Codex** 与 **Antigravity** 的顶层纯文本问答。工作和生活共用采集授权，默认跨标签检索。详细服务端契约与 `capture.json` 说明见 [docs/REMOTE_CAPTURE.md](../../docs/REMOTE_CAPTURE.md)。

## 采集范围与来源标签

默认只匹配配置的目录。Codex 优先匹配 `chat_root` 下的 `YYYY-MM-DD/聊天目录`，标记为 `personal_life`。直属项目目录和 Antigravity 使用 `project_root`，标记为 `work`。Codex 在两种目录下都排除 `.git` 和 `qq-cat-sandbox`，包括指向它们的符号链接。旧标记 `#不记录` 和 `#private` 不会停采。

## 可选的扩大采集范围

在 `~/.config/pavo/capture.json` 中设置 `"capture_all": true`（并将 `project_root` 设为例如 `/Users/alex`）后，项目采集会扩展到根目录以外。未匹配 `chat_root` 的聊天也可能按 `work` 采集。以下目录按真实路径排除。

- 系统与临时目录：`/`、`/tmp`、`/private/tmp`、`/var`、`/private/var`（含 macOS `/private/var/folders/.../T/...` 基准测试沙箱）、`/etc`、`/private/etc`、`/System`、`/Library`、`/Applications`、`/usr`、`/bin`、`/sbin`、`/dev`、`/cores`、`/opt`。
- 敏感与内部目录：`~/.ssh`、`~/.gnupg`、`~/.aws`、`~/.kube`、`~/.docker`、`~/.password-store`、`~/.config/pavo`、`~/.config/vitacore-mobile`、`~/Library`、`~/.Trash`，以及路径中包含 `.git` 或 `qq-cat-sandbox` 的目录。
- 自动噪声过滤：`pavo hook codex` 与 `pavo hook antigravity` 静默跳过 Codex 内部 `# Overview` / `Generate 0 to 3 hyperpersonalized suggestions...` 自动建议提示词。
- 隐私与权限边界：计划模式、子代理与敏感凭证会被跳过或脱敏；每次暂存与投递均由服务端 `CaptureMeta` 复核策略。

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
