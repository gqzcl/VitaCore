# VitaCore (`pavo`) 知识档案库 (`kb`) 后续演进路线图与待做清单

本文档统一记录**当前刻意暂缓、留作后续演进参考**的知识档案库增强项（包含 P2、P3 阶段提案以及 [KNOWLEDGE_BASE.md](KNOWLEDGE_BASE.md) 原第 7 节中尚未实施的 2 项）。

> 已在 v2 落地的能力（渐进式披露、时间线追加日志、动态分类 `field_schema` + 属性筛选、`Cmd/Ctrl + K` 指令面板、写入安全阀与提案审批、软删除回收站、批量导入导出、SVG 关联图谱与暗色终端主题、分类合并重编号与旧编号别名重定向）见 [KNOWLEDGE_BASE.md](KNOWLEDGE_BASE.md)。

---

## 一、P2：长文档检索精度与智能录入体验

### 1. 长文档切片向量化 (`kb_record_chunks`)
- **背景与痛点**：当前 `kb_records` 将整篇档案（`record_code + title + summary + body_markdown`，截断 6,000 字符）压成单个 1024 维 `halfvec` 向量。短卡片效果良好，但几千字以上的长技术方案或排障记录会产生“语义稀释”，中后段细节召回率下降。
- **后续方案**：
  - 新增 `kb_record_chunks` 表（`chunk_id`、`record_id`、`chunk_index`、`heading_path`、`chunk_text`、`embedding halfvec` + 部分 HNSW 索引），按 Markdown 标题/段落边界切分入库；
  - 检索时先在切片级做 `halfvec` 向量召回，再按 `record_id` 聚合 RRF 得分，并直接以最匹配的切片作为 `snippet` 返回；
  - 同步在 `pavo reembed` 中增加 `kb_record_chunks` 表支持。

### 2. AI 辅助“速记 / 剪藏”自动归档
- **背景与痛点**：遇到零散聊天摘录、报错堆栈或临时灵感时，人工填写标题、分类、标签与结构化 `metadata` 仍有一定心智负担。
- **后续方案**：
  - 在 Web「知识档案库」页提供极简「AI 速记归档」入口（可选能力，强依赖配置 `PAVO_EXTRACTION_*` LLM）；
  - 丢入一段原始文本后，后端抽取接口结合现有 `kb_categories` 的 `field_schema`，自动草拟 `category_slug`、`title`、`summary`、`tags`、`metadata` 与正文整理稿；
  - **人工确认后才落盘**：在编辑器中预填草稿，由用户核对无误后点击保存建档；未配置 LLM 时按钮置灰并降级为纯手动录入。

---

## 二、P3：与 L1–L3 记忆系统的跨层联动

### 1. 档案与 L1 图谱 / L3 墓地的弱关联联查
- **设计边界**：为防止自动抽取记忆的冲突合并、会话清理或遗忘机制污染显式档案的稳定性，**禁止**在数据库层面让 `kb_records` 与 `kg_entities` 建强外键。
- **后续方案**：
  - 通过弱关联表或按实体的 `canonical_name` / `aliases` 与 `scope_domain` 在只读详情接口中顺带聚合：查看某项目或技术档案时，在侧边辅助区展示相关的 L1 已验证事实边与 L3 死胡同墓地（`experience_rules` `rule_kind = 'graveyard'`）避坑提示。

### 2. 与离线做梦引擎 (`DreamEngine`) 的双向闭环
- **后续方案**：
  - **上行引用**：夜间 REM/Deep 阶段综合 `mental_models` 时，可将标记为 `status = 'active'` 且高信任的权威档案作为高可信参考信源（只读引用，不反向覆盖档案）；
  - **下行沉淀**：当 `DreamEngine` 发现跨多次交互复现、适合永久留存为独立文档的体系化经验时，可自动生成一条 `kb_write_proposals` 待审提案，等待用户在「待审提案」页一键建档。

---

## 三、其余暂缓基础能力（原 `KNOWLEDGE_BASE.md` §7-3 / §7-5 与 P2-4）

### 1. 对话代理热路径自动联动召回 KB（原 §7-3）
- **现状**：目前 `/v1/chat/completions`、`/v1/responses`、`/anthropic/v1/messages` 代理与 `recall_memory` 仅召回 L0–L3 记忆（严格受 200ms 硬超时与 Bucket 5 预算约束），Agent 需在需要查阅资料时显式调用 `kb_search`。
- **后续评估点**：若未来希望在透明代理热路径自动注入强匹配档案的轻量索引卡（标题 + 编号 + `summary`），需确保：
  1. 严格复用 `200ms` 超时预算且仅注入极简索引卡（绝不把长文灌入 Bucket 5）；
  2. 通过独立开关或头部（例如 `X-KB-Auto-Recall: true`）显式开启，并维持 `MemDrift`（`work_*` 屏蔽 `personal_life`）与 `incognito` 隔离。

### 2. 图片与二进制文件附件托管（原 §7-5）
- **现状**：当前知识档案库仅支持纯文本与 Markdown 内容（含代码块与链接）。
- **后续方案**：如需在档案中嵌入架构图、截图或 PDF 附件，需补充受鉴权与严格白名单 MIME/CSP 保护的本地文件存储目录（或对象存储）、`kb_attachments` 元数据表以及预览清理策略，防止在严格 CSP 下引入未受控的外部资源风险。

### 3. 批量导入单事务原子化与 `dry_run` 发号漂移（P2-4，暂缓说明）
- **现状**：`ImportBundle`（[internal/kb/portability.go](../internal/kb/portability.go)）当前按条目逐条独立事务落库，单条失败仅记录到对应 `KBImportItemResult.Error` 而不回滚已成功条目；同时 `dry_run = true` 仅基于快照读取当下 `next_seq` 推算预演编号，并发写入时可能与正式落盘编号产生漂移。
- **后续方案**：
  - 如需支持“整包全有或全无”的严格事务语义，可在导入入口增加 `atomic: bool` 选项：先在事务外批量计算所有条目向量，再在单个 PostgreSQL 事务内依次完成分类校验、发号入库与双向关联建边；
  - 文档与前端结果页需持续明确 `dry_run` 的编号分配仅作参考预估，不预占真实 `kb_categories.next_seq`。
