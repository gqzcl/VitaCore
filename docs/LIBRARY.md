# 收藏室

管理台 → 记忆空间 → 收藏室（`/admin/#library`）。先保存一个链接，再由人或当前连接的模型补上摘要。保存操作不联网、不运行仓库代码，也不调用模型。未能访问来源时可以保留待整理状态，请勿根据标题虚构摘要。

## 查找收藏

搜索框下方按类型、合集、状态分组。每组点选一项，跨组条件同时生效。点组内「全部」取消这一项，「清除筛选」保留搜索词。用「筛选」收起或展开条件，收起时继续应用已选条件。回收站位于状态行。

## 保存资源

来源链接可用于任意类型，脚本可作为源码快照保存。未指定类型时默认归为「其他」（`other`），旧类型 `link` 和 `script` 也按「其他」展示和筛选。

- 文章、视频和网站填写来源链接。原文、正式摘要、个人备注和使用说明分别保存。正文支持 Markdown，外部图片不会自动加载。
- Skill、插件和工具填写仓库 URL、分支或 Tag、Commit SHA、许可证。路径留空表示仓库，填相对目录或文件可单独收藏组件。版本由提交者记录，服务端不核对上游。
- 只填来源即为引用。保存快照时，选取所需文本文件或目录，检查清单后保存。浏览器选多个文件使用文件名，选择目录保留相对路径。模型也可以读取授权来源后提交文件内容。仓库引用不会触发克隆或自动安装。
- 用逗号分隔标签、合集。同一条目可以出现在多个合集。新建默认待整理，完成后可改为已整理。回收站支持恢复。查看历史版本可对照原文和快照，恢复会产生新版本。

普通 Agent 和管理员共用当前租户的数据。**已授权客户端可以主动查询原文、备注、历史和文件**。仅本地整理不等于限制云端访问。不要保存密钥或带签名的私有链接。回收、替换和回滚都保留历史。收藏室工具的 MCP 审计不记录输入与输出正文，客户端聊天记录另行管理。

## MCP 示例

调用 `library_write` 新建，返回 `code` 与 `version`。仓库快照示例使用虚构资源。

```json
{"action":"save","patch":{"title":"视频笔记","kind":"skill","repository":"https://example.org/tools","ref":"main","path":"skills/notes","collections":["视频"],"tags":["笔记"]},"files":[{"path":"skills/notes/SKILL.md","content":"# 示例说明"}]}
```

调用 `library_read` 检索和查看。把示例编号换为新建回执中的编号。

```json
{"action":"search","query":"笔记","collection":"视频","processing_status":"pending","limit":10}
```

```json
{"action":"get","code":"LIB-0001"}
```

调用 `library_write` 局部更新。用最新版本号，冲突后重新读取并合并。未提交的字段保持原值，数组与 metadata 整体替换。

```json
{"action":"update","code":"LIB-0001","expected_version":1,"patch":{"summary":"示例说明","processing_status":"organized"}}
```

| 工具操作 | 参数和行为 |
|---|---|
| library_read · list / search | query 按字面匹配编号、标题、正文、备注、标签与来源等，无向量调用。kind、tag、collection、processing_status 精确筛选。trashed 默认 false。offset 从 0 开始，limit 默认 20、最大 50，more 表示还有下一页 |
| get / files / read_file | 必填 code，可指定 version。get 返回 data 与文件清单，files 仅列清单及版本信息。read_file 另传 path，offset、limit 按 Unicode 码点计数，默认 4096、最多 16384，后续沿用 version 和 next_offset |
| history / collections | history 按 code 倒序返回 30 条版本记录，collections 列出使用中的合集，每次最多 100 个。都支持 offset |
| library_write · save / update | patch 支持 title、kind、url、repository、path、ref、commit、license、description、summary、original、notes、usage、metadata 对象及整理字段。save 可带 files。其余写入均需 code 和 expected_version |
| organize | patch 仅允许 tags、collections 字符串数组与 processing_status（pending 或 organized） |
| snapshot | files 是完整的新清单，空数组清空快照。可同时提交 patch 更新来源版本 |
| trash / restore | 软删除、恢复。restore 可指定 target_version 恢复旧版数据、来源和文件 |

## 部署与边界

先运行 Goose 迁移 0024，再发布带管理台的二进制并重连 MCP 客户端。PostgreSQL 18 中 library_items 保存当前数据和检索文本，library_versions 保存历史与文件清单，library_blobs 按租户和 SHA-256 去重。合集用条目内数组表示，回滚时同步恢复。每条数据最多 256 KiB，每份快照最多 64 个 UTF-8 文本文件，单个 128 KiB、合计 512 KiB。暂不提供压缩包、二进制文件或 Git 历史归档。

启动只提示工具名。收藏记录不写入知识档案、记忆任务、梦境或自动召回。用户在对话中另行讨论资源时，仍沿用该客户端的会话采集规则。
