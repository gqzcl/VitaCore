# Codex 桌面远程采集

网页和移动端直接用 [MCP 主动记忆](MCP_AGENT.md#网页和移动端没有采集器时)，无需安装采集器。需要保存 Codex 桌面的完整文本问答时，才为指定目录启用本文的钩子。只处理启用后配对成功的轮次，不扫描历史，不包含工具步骤、图片和推理。

## 准备

小主机运行新版 VitaCore 网关和 Worker，设备沿用 [HTTPS 设备接入](OAUTH.md#部署) 的 `/mcp` 地址和独立设备密钥。此钩子不接管浏览器的 OAuth 登录。Mac 上只需要同版 `pavo`，不需要 PostgreSQL、服务端的 `.env` 或管理密钥。可在仓库根目录构建 Apple Silicon 版本。

```sh
mkdir -p bin
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/pavo-darwin-arm64 ./cmd/pavo
```

将二进制放到 Mac 的 `~/.local/bin/pavo`。以下用 `/Users/alex` 演示，替换为实际绝对路径。先在设备上创建私有配置文件，只有本机账户可读写。不要把密钥放进提示词、钩子命令行、共享目录或 Git。

```sh
mkdir -p "$HOME/.config/pavo"
touch "$HOME/.config/pavo/capture.json"
chmod 600 "$HOME/.config/pavo/capture.json"
```

在设备本地编辑该文件。默认仅采集下方配置的目录，至少填写一个根目录。

```json
{
  "endpoint": "https://vita.example.org/mcp",
  "device_key": "<仅在设备本地填入>",
  "chat_root": "/Users/alex/Documents/Codex",
  "project_root": "/Users/alex/Code"
}
```

工作和生活共用同一套采集授权。同一租户默认跨标签检索，显式指定标签可缩小范围。标签记录来源，不提供访问隔离。**`#不记录` 和 `#private` 会作为正文保存**。要停采，请在提交问题前停用对应钩子或将目录移出采集范围。

- Codex 优先匹配 `chat_root` 下的 `YYYY-MM-DD/聊天目录`，标记为 `personal_life`。
- `project_root` 默认只匹配直属项目目录，标记为 `work`。Antigravity 使用这一项。配置时请避免两个根目录重叠。
- `capture_all` 默认关闭。配置了 `project_root` 并启用 `"capture_all": true` 后，项目采集将覆盖根目录以外的非排除目录，跳过系统、临时和敏感目录。此时仅删除 `chat_root` 仍可能把聊天标记为 `work` 并采集。只采集指定项目时应关闭此项。详见[排除列表](../integrations/remote-capture/README.md)。
- Codex 检查原始路径及解析符号链接后的路径，始终跳过含 `.git` 或 `qq-cat-sandbox` 目录的路径。计划模式、子代理和内部自动建议也不会触发采集。

## macOS 远程自动采集模块（纯 Go · 零外部依赖）

macOS 远程采集已完全收进 `pavo` 单二进制（`CGO_ENABLED=0`，使用纯 Go `modernc.org/sqlite` 读取 Antigravity 本地库，无需 Python）：

- Codex Hooks：`pavo hook codex --remote-config ~/.config/pavo/capture.json`
- Antigravity 扫描：`pavo hook antigravity --remote-config ~/.config/pavo/capture.json`（支持无工作区会话与短轮次，自动跳过临时/敏感目录与子代理，状态 `~/.local/state/pavo/agy.json` `version: 2`）
- 批量补投：`pavo hook codex --remote-config-dir ~/.config/pavo --retry`
- 模板与安装脚本见 [`integrations/remote-capture/`](../integrations/remote-capture/README.md)。

检查目录和服务端策略，不发送对话，不补投。

```sh
"$HOME/.local/bin/pavo" hook codex --remote-config "$HOME/.config/pavo/capture.json" --check
```

两个根目录都配置时，正常结果为 `{"personal_life":true,"work":true}`。只配置一项时仅返回对应标签。`false` 表示服务端拒绝采集。若无法确认授权，请检查端点、设备密钥和服务端版本。旧服务端未明确确认时，钩子不会暂存新问题。检查成功不代表客户端已启用钩子。

## 合并 Codex 钩子

把以下三个事件的命令合并到用户的 `~/.codex/hooks.json`，保留其他钩子。替换绝对路径，在客户端审核命令。同一目录不能同时使用本地版采集、旧 notify 或其他自动写回。

```json
{
  "hooks": {
    "UserPromptSubmit": [{"hooks": [{"type": "command", "command": "/Users/alex/.local/bin/pavo hook codex --remote-config /Users/alex/.config/pavo/capture.json", "timeout": 3}]}],
    "Stop": [{"hooks": [{"type": "command", "command": "/Users/alex/.local/bin/pavo hook codex --remote-config /Users/alex/.config/pavo/capture.json", "timeout": 4}]}],
    "Interrupt": [{"hooks": [{"type": "command", "command": "/Users/alex/.local/bin/pavo hook codex --remote-config /Users/alex/.config/pavo/capture.json", "timeout": 2}]}]
  }
}
```

远程钩子仅负责采集，召回和明确纠正由模型经常规 MCP 调用完成。以本轮钩子提示为准。已暂存时模型跳过 `commit_memory`，即使 HTTP 启动显示 `unconfirmed`。未经确认的轮次不要声称已采集。

## 补投与验收

Codex 与 Antigravity 采集器在 `codex` 通道使用 `codex:<会话标识>:<轮次标识>`。每个标识段只允许 1–100 个 ASCII 字母、数字、下划线或连字符。服务端在租户写锁内保留该 ID 首次写入的完整用户与助手问答。再次提交同一 ID 的成对问答，即使空白、附加说明或回答文本变化，也返回零新增，不再触发抽取。新轮次必须使用新的轮次标识，普通多轮会话请避开此格式。

本机回执仅保留 7 天。补录前请通过 `memory_fs` 核对原始会话 ID，缺少本地回执不能证明服务端漏采。补投必须沿用原 ID，不要用新 ID 绕过去重。

开始时无法确认权限则不暂存。已获准的轮次在提交时遇到网络错误会留在设备本地等待重试。每次尝试前都复核权限，明确拒绝时丢弃待提交内容。可手动补投。

```sh
"$HOME/.local/bin/pavo" hook codex --remote-config "$HOME/.config/pavo/capture.json" --retry
```

可选的 macOS 定时补投使用以下 LaunchAgent。保存为 `~/Library/LaunchAgents/io.vitacore.codex-retry.plist`，同样替换绝对路径。

```xml
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
  <key>Label</key><string>io.vitacore.codex-retry</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/alex/.local/bin/pavo</string>
    <string>hook</string><string>codex</string>
    <string>--remote-config</string><string>/Users/alex/.config/pavo/capture.json</string>
    <string>--retry</string>
  </array>
  <key>StartInterval</key><integer>300</integer>
</dict>
</plist>
```

```sh
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/io.vitacore.codex-retry.plist"
```

在授权目录里完成一轮含独特测试词的问答，检查提示、回执、`memory_fs` 的 `/sessions` 搜索和 Worker 处理后的召回。回执只统计新增条数，零条可能是重放或已遗忘。服务端有权过滤低价值对话。

- 本地状态在 `$XDG_STATE_HOME/pavo/codex/remote-*`，默认 `~/.local/state/pavo/codex/remote-*`。暂存与队列含清洗过的文本，定时补投会清理超过 24 小时的暂存、队列和超过七天的回执。更换目录、地址或设备密钥会切换队列，原队列不会自动转发或清理。
- 停用时移除三条对应命令，已安装定时器的再执行 `launchctl bootout "gui/$(id -u)/io.vitacore.codex-retry"`。检查剩余本地文件，按需单独处理。停用采集后模型仍可依授权主动写入。拒绝记录时应同时明确告知模型。

远程 Codex 采集成功暂存后，普通轮次只提示采集状态和避免重复提交。接续话题时提示模型按主题及时间查证，纠正时提示先核对目标再修订。明确要求不查询时不追加召回建议。远程采集器本身不额外发送提示词进行检索。
