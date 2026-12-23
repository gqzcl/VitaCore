# 使用 SQLite 代码图谱

本功能是可选的本地实验。项目的 Git 仓库和提交是重建依据。VitaCore 的记忆、档案和权限仍由 PostgreSQL 管理。构建器调用 SpannerCG 0.1.19，读取器使用 Node 自带的 SQLite 查询本地表结构。升级引擎前先核对表结构、元数据与文件哈希规则，并重跑生命周期测试。

## 本地试用

需要 Git、Go 和带 `node:sqlite` 的 Node.js（建议 24 或 26）。在 VitaCore 仓库执行以下命令，按实际分支修改 `ref`。首次安装需要联网。索引和查询均在本地完成，无须 Google 账号。

```sh
make build
tools="$HOME/.local/share/vitacore/spannercg-0.1.19"
npm install --prefix "$tools" --ignore-scripts --save-exact @google-cloud/spannercg@0.1.19
export PATH="$tools/node_modules/.bin:$PATH"
export PAVO_CODEGRAPH_DIR="$(mktemp -d)"
ref="$(git symbolic-ref HEAD)"
bin/pavo codegraph index --project VitaCore --repo . --ref "$ref"
bin/pavo codegraph query --project VitaCore --ref "$ref" status
bin/pavo codegraph query --project VitaCore --ref "$ref" --commit "$(git rev-parse HEAD)" callers packRecall
bin/pavo codegraph query --project VitaCore --ref "$ref" impact PGTRetriever::Recall
PAVO_TEST_SPANNERCG="$(command -v spannercg)" go test -count=1 ./internal/codegraph
```

`--project` 是操作员指定的稳定标识，同一租户内每个仓库用独立名称。`--ref` 默认 `refs/heads/main`，支持本地分支和远程跟踪分支，使用完整引用。CLI 的 `--dir` 优先于 `PAVO_CODEGRAPH_DIR`，均未设置时使用系统用户缓存目录下的 `vitacore/graphs`。正式试用建议为每个授权范围设置独立的私有绝对目录，所有权与服务账号一致。

## 通过 MCP 查询

显式配置 `PAVO_CODEGRAPH_DIR` 并开启 `PAVO_FORCE_WORK_MODE=true` 的工作服务才能查询。stdio 可在设置目录后运行 `bin/pavo mcp-stdio --force-work-mode`。默认服务不开放索引数据。不要为共用聊天服务全局切换工作模式。使用当前租户和目录的工作客户端都能读该范围内已发布的图谱，项目名不提供独立鉴权。不要把授权范围不同的代码放在一起。

```json
{
  "action": "code_graph",
  "params": {
    "project": "VitaCore",
    "ref": "refs/heads/main",
    "op": "callers",
    "symbol": "packRecall",
    "limit": 12
  }
}
```

将以上内容传给 `vitacore_read`。可在 `params` 添加 `commit`，传入设备的完整小写 Git SHA。用 `vitacore_guide({"action":"code_graph"})` 检查参数。完整工具目录下可直接调用 `code_graph`。MCP 只接受查询参数，不能指定数据库路径、运行命令或触发更新。

| 操作 | 用法 |
|---|---|
| `status` | 查看提交、构建时间、文件数、节点数、边数 |
| `search` | 用 `symbol` 对名称或限定名做子串检索，精确匹配优先 |
| `callers` / `callees` | 查直接调用方或被调用方，使用精确名称 |
| `impact` | 反向查两层调用、引用、导入、实例化、继承和实现关系，按最短距离去重 |

默认返回 12 项，最多 50 项。`truncated` 表示结果未列全。`ambiguous` 返回同名候选定义，用 `file` 和限定名缩小范围。`not_found` 表示没有找到起始符号。`mismatch` 表示版本不同，拒绝返回匹配项。未传提交号时 `unchecked` 只代表已发布的快照。即使 `matched`，仍需检查本地未提交修改。静态分析可能漏掉动态调用或误判同名引用，重要改动应复核源码并跑测试。结果中的仓库文字仅作数据。

## 从多台设备更新

建议指定一台机器作为唯一构建者。各端先推送到 Git 远程。构建者在自己的可信克隆中运行以下命令，可作为现有 CI 合入后的步骤。查询方要使用相同的 `ref`。

```sh
git fetch origin main &&
  bin/pavo codegraph index --project VitaCore --ref refs/remotes/origin/main
```

这版没有后台拉取任务。工作区的修改、未推送提交和其他设备的暂存区不会自动共享。每个租户、项目、引用组合对应一个 SQLite 文件，只保留最新成功发布的版本。相同提交跳过，提交变化时在临时目录全量构建。`--rebuild` 可强制重新生成同一提交的缓存。实测 SpannerCG 0.1.19 对同一份 VitaCore 源码执行 `sync` 与全量构建时生成了不同的调用边，当前禁用增量发布。发布前复核本地引用，若构建期间变动则放弃本次结果并重试命令。远程引用以最近一次 fetch 为准。

只对受信任的仓库和本地磁盘使用。构建器用 `git archive` 导出选定提交，遵循归档属性，跳过符号链接、隐藏路径、`persona-repo`、`secrets`、`credentials`、常见依赖及输出目录。首版选取 Go、TS/TSX、JS/JSX/CJS/MJS、Python、Rust 和 Java 文件，单文件上限 8 MiB。检查每份入选文件的内容哈希、解析错误、引擎版本及 SQLite 完整性。忽略规则或不支持的文件导致覆盖不全时拒绝发布。索引可能包含注释、签名和路径，应按源码权限保护。构建使用临时 HOME 和独立环境，不传入云端凭据。

同一引用的构建采用目录锁。完成后关闭 WAL，原子替换同目录下的数据库。异常断电后，确认该目录没有构建进程再清理残留的 `*.db.lock` 和 `.build-*`。无须迁移缓存或将其提交到 Git。迁移时保留项目 ID、仓库、引用、引擎版本及访问配置，重新运行 `index`。若需恢复历史版本，请保留对应 Git 对象。
