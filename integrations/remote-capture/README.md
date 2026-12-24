# VitaCore 远程自动采集模块（macOS Codex + Antigravity）

在无需本地 PostgreSQL 的远程设备（如 MacBook）上，通过 HTTPS MCP 自动采集 **Codex** 与 **Antigravity** 的顶层纯文本问答，统一写入 `work` 域。详细服务端契约与 `capture.json` 说明见 [docs/REMOTE_CAPTURE.md](../../docs/REMOTE_CAPTURE.md)。

## 采集策略（默认开启 + 智能排除）

在 `~/.config/pavo/capture.json` 中设置 `"capture_all": true`（并将 `project_root` 设为例如 `/Users/alex`）后，不再维护目录白名单，改为按真实路径（先解析符号链接）排除系统、临时与敏感目录：

- 系统与临时目录：`/`、`/tmp`、`/private/tmp`、`/var`、`/private/var`（含 macOS `/private/var/folders/.../T/...` 基准测试沙箱）、`/etc`、`/private/etc`、`/System`、`/Library`、`/Applications`、`/usr`、`/bin`、`/sbin`、`/dev`、`/cores`、`/opt`。
- 敏感与内部目录：`~/.ssh`、`~/.gnupg`、`~/.aws`、`~/.kube`、`~/.docker`、`~/.password-store`、`~/.config/pavo`、`~/.config/vitacore-mobile`、`~/Library`、`~/.Trash`，以及路径中包含 `.git` 或 `qq-cat-sandbox` 的目录。
- 自动噪声过滤：`pavo hook codex` 静默跳过 Codex 内部 `# Overview` / `Generate 0 to 3 hyperpersonalized suggestions...` 自动建议提示词。
- 隐私与权限边界：开头加 `#private` / `#不记录` 或包含拒绝记录短语的轮次不采集；计划模式、子代理与敏感凭证会被跳过或脱敏；每次暂存与投递均由服务端 `CaptureMeta` 复核策略。

## 文件说明

- `route.py`：Codex Hooks 统一路由入口，共享 `is_denied_path` 排除列表并解析 `pavo` 可执行文件（`PAVO_BIN` → `~/.local/bin/pavo` → `~/.local/bin/pavo-mac` → 仓库 `bin/pavo`）。
- `agy.py`：Antigravity 游标式扫描器（状态 `~/.local/state/pavo/agy.json`，`version: 2`）。支持无工作区会话、任意非排除目录、多工作区会话及短轮次（无需先抓到 `RUNNING` 状态），自动跳过纯临时/敏感目录会话与子代理；策略隔离时推进游标不重投，临时网络故障时保留游标等待重试。
- `retry.py`：对 `~/.config/pavo/*.json`（优先 `capture.json`）逐一执行 `pavo hook codex --retry` 并清理过期队列与回执。
- `install-macos.sh`：构建当前架构的 macOS `pavo` 二进制到 `~/.local/bin/pavo`（同时建立 `pavo-mac` 软链接），并把 `~/.local/lib/pavo/{route.py,agy.py,retry.py}` 软链接到本目录，避免改动 `~/.codex/hooks.json` 命令路径而重新触发 Codex Hook 审批。
- `launchd/*.plist.example`：macOS LaunchAgent 模板（替换 `/Users/alex` 为实际主目录）。
- `test_remote_capture.py`：零网络依赖的合成回归测试。

## 验证与停用

```sh
python3 -m unittest discover -v -s integrations/remote-capture
```

查看当前远程策略（不上传正文）：

```sh
"$HOME/.local/bin/pavo" hook codex --remote-config "$HOME/.config/pavo/capture.json" --check
```

停用时在 Codex 设置中移除对应 Hooks，并执行：

```sh
launchctl bootout "gui/$(id -u)/io.vitacore.agy"
launchctl bootout "gui/$(id -u)/io.vitacore.codex-retry"
```

随后把对应 plist 移出 `~/Library/LaunchAgents`。
