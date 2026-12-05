// 样本宇宙：未连接 pavo 或实时库为空时用于展示的虚构记忆。
// 界面上始终以「样本」徽记标出，绝不与真实数据混淆。
import type {
  DreamInspectResult,
  GraphEdgeDetail,
  GraphNode,
  GraveyardEntry,
  MentalModelPage,
} from '../api/types';
import type { Mote } from './model';

const DAY = 86_400_000;
export const iso = (daysAgo: number) => new Date(Date.now() - daysAgo * DAY).toISOString();

let n = 0;
const m = (
  text: string,
  scope: string,
  ageDays: number,
  importance: number,
  arousal: number,
  recallCount: number,
  extra: Partial<Mote> = {}
): Mote => ({
  id: `sp-${++n}`,
  kind: 'episode',
  text,
  scope,
  channel: 'explicit',
  ageDays,
  importance,
  arousal,
  recallCount,
  contradictions: 0,
  pinned: false,
  ...extra,
});

export const SPECIMEN_MOTES: Mote[] = [
  m('VitaCore 的存储从 SQLite 整体迁到 PostgreSQL 18，理由是 MVCC 行级锁与 btree_gist 排他约束。', 'project', 2, 0.95, 0.6, 9, { kind: 'fact', pinned: true }),
  m('双时态开放上界一律写 NULL，不写 infinity，否则 upper_inf() 返回 false。', 'knowledge', 5, 0.9, 0.7, 6, { kind: 'fact' }),
  m('记忆召回路径的硬熔断是 200ms，超时就透传静态 L0 壳。', 'work', 1, 0.85, 0.3, 11, { kind: 'fact' }),
  m('周二晚上调 HNSW iterative_scan 到凌晨一点，最后发现是忘了 SET LOCAL。', 'work', 3, 0.55, 0.8, 2),
  m('讨论了 Split-Prefix：Tools → L0 壳 → 锚点锁在缓存断点前，记忆只挂在最新 user 尾部。', 'project', 6, 0.8, 0.4, 5),
  m('把 MCP 升级到 2026-07-28 无状态 Streamable HTTP，保留 /mcp/legacy 兼容。', 'project', 11, 0.7, 0.3, 3),
  m('偏好结论先行，不喜欢公关腔与机械的总分总。', 'general', 40, 0.8, 0.2, 14, { channel: 'subconscious', pinned: true }),
  m('写代码时习惯开一壶手冲咖啡，偏爱浅烘的埃塞俄比亚豆子。', 'personal_life', 9, 0.35, 0.5, 4, { channel: 'subconscious' }),
  m('周末去了一趟山里徒步，说下次想试试夜爬看日出。', 'personal_life', 13, 0.45, 0.75, 1, { channel: 'subconscious' }),
  m('家里的猫叫“年糕”，最近总在键盘上睡觉。', 'personal_life', 20, 0.4, 0.65, 3, { channel: 'subconscious' }),
  m('中文分词默认用 tsvector simple + pg_trgm，生产再切 PGroonga。', 'knowledge', 18, 0.6, 0.2, 2),
  m('A-MAC 准入过滤要在 65ms 内跳过低熵寒暄。', 'knowledge', 25, 0.5, 0.2, 1),
  m('试过给 Apache AGE 做无界图遍历，环路阶乘爆炸后放弃。', 'project', 34, 0.6, 0.55, 1),
  m('讨论过要不要上 Redis 做队列，最后用 FOR UPDATE SKIP LOCKED。', 'project', 47, 0.55, 0.3, 1),
  m('看完一本关于记忆宫殿的书，觉得“遗忘也是一种整理”。', 'personal_life', 60, 0.3, 0.4, 0, { channel: 'subconscious' }),
  m('曾经抱怨过一次 CI 太慢，后来换了缓存策略。', 'work', 72, 0.25, 0.3, 0),
  m('提过一句想学大提琴，之后再没提。', 'personal_life', 95, 0.2, 0.3, 0, { channel: 'subconscious' }),
  m('早期的 embedding 用的是 768 维，后来统一到 bge-m3 1024 维。', 'project', 120, 0.4, 0.1, 1, { contradictions: 1 }),
  m('某次会议纪要：确认 L0 只能通过 Git PR 修改。', 'work', 150, 0.75, 0.2, 2),
  m('凌晨两点还在调容器网络，被薇拉劝去睡觉。', 'personal_life', 4, 0.3, 0.6, 1, { channel: 'subconscious' }),
  m('reembed 要走双写切换，不能停机。', 'knowledge', 8, 0.65, 0.2, 2),
  m('有一阵子想用 Python 重写 Worker，后来作罢。', 'project', 200, 0.2, 0.2, 0, { contradictions: 1 }),
  m('Trigger：碰到并发写冲突 → Judgment：先查排他约束，再考虑锁。', 'work', 15, 0.9, 0.3, 4, { kind: 'rule', pinned: true }),
  m('Trigger：要在热路径加 LLM 调用 → Judgment：改成异步入队。', 'work', 22, 0.9, 0.3, 3, { kind: 'rule', pinned: true }),
  m('Trigger：用户深夜还在排障 → Judgment：先给结论，再轻轻提醒休息。', 'general', 30, 0.7, 0.4, 5, { kind: 'rule', pinned: true }),
];

export const SPECIMEN_GRAVEYARD: GraveyardEntry[] = [
  {
    rule_id: 'gy-01',
    title: '给 SQLite 套分布式锁',
    trigger_condition: '压测下出现 SQLITE_BUSY',
    guidance_body: '写锁争用不是锁的问题，是存储引擎的问题。',
    abandoned_approach: '在 Go 服务外层加 Redis 分布式锁串行化写入',
    failure_reason: '把单机写锁争用放大成跨进程的运维灾难，吞吐反而下降 40%',
    effort_burned: 6,
    working_alternative: '直接迁到 PostgreSQL 18：MVCC 行级锁 + EXCLUDE USING gist',
    similarity: 0.91,
  },
  {
    rule_id: 'gy-02',
    title: "tstzrange 上界写 'infinity'",
    trigger_condition: '为双时态事实建开放区间',
    guidance_body: 'infinity 是有界端点，不是“没有上界”。',
    abandoned_approach: "tstzrange(now(), 'infinity', '[)')",
    failure_reason: 'upper_inf() 返回 false，部分索引与排他约束全部失效',
    effort_burned: 3,
    working_alternative: "tstzrange(now(), NULL, '[)')",
    similarity: 0.87,
  },
  {
    rule_id: 'gy-03',
    title: '在 HTTP 主链路同步调用抽取 LLM',
    trigger_condition: '想让新记忆“立刻”可用',
    guidance_body: '热路径只做落盘与入队。',
    abandoned_approach: '每轮对话结束后在请求内同步跑抽取与消歧',
    failure_reason: 'P99 延迟从 180ms 飙到 4.2s，上游模型抖动直接拖垮对话',
    effort_burned: 9,
    working_alternative: '单事务写 conversation_turns + memory_jobs，Worker 用 SKIP LOCKED 异步消费',
    similarity: 0.83,
  },
  {
    rule_id: 'gy-04',
    title: 'Apache AGE 无界图遍历',
    trigger_condition: '需要多跳关系召回',
    guidance_body: '图扩散必须有界，且要判环。',
    abandoned_approach: '用 Cypher 不设深度地展开实体邻居',
    failure_reason: '环路导致阶乘级爆炸，跨大版本还背上维护债',
    effort_burned: 5,
    working_alternative: 'WITH RECURSIVE，depth <= 2，数组判环',
    similarity: 0.78,
  },
];

const ent = (id: string, name: string, type: string, scope: string, mentions: number): GraphNode => ({
  entity_id: id,
  canonical_name: name,
  entity_type: type,
  scope_domain: scope,
  mention_count: mentions,
});

export const SPECIMEN_NODES: GraphNode[] = [
  ent('e-me', '我', 'person', 'general', 64),
  ent('e-vc', 'VitaCore', 'project', 'project', 51),
  ent('e-pg', 'PostgreSQL 18', 'technology', 'knowledge', 33),
  ent('e-sq', 'SQLite', 'technology', 'knowledge', 9),
  ent('e-emb', 'bge-m3', 'technology', 'knowledge', 12),
  ent('e-mcp', 'MCP 2026-07-28', 'protocol', 'project', 14),
  ent('e-city', '杭州', 'place', 'personal_life', 6),
  ent('e-city2', '成都', 'place', 'personal_life', 4),
  ent('e-cat', '年糕', 'pet', 'personal_life', 7),
  ent('e-coffee', '手冲咖啡', 'preference', 'personal_life', 5),
];

let ec = 0;
const edge = (
  src: string,
  srcName: string,
  predicate: string,
  dstName: string,
  fact: string,
  validFromDays: number,
  validToDays: number | null,
  opts: Partial<GraphEdgeDetail> = {}
): GraphEdgeDetail => ({
  edge_id: `ed-${++ec}`,
  scope_domain: 'project',
  src_entity_id: src,
  src_name: srcName,
  predicate,
  dst_name: dstName,
  fact_sentence: fact,
  is_exclusive: false,
  valid_from: iso(validFromDays),
  valid_to: validToDays === null ? undefined : iso(validToDays),
  valid_upper_inf: validToDays === null,
  system_from: iso(Math.max(0, validFromDays - 1)),
  source_session_id: `sess-${ec}`,
  source_quotes: [],
  source_trust_tier: 'user_explicit',
  trust_state: 'verified',
  confidence: 0.92,
  conflict_flag: false,
  depth: 1,
  ...opts,
});

export const SPECIMEN_EDGES: GraphEdgeDetail[] = [
  edge('e-vc', 'VitaCore', 'uses_storage', 'SQLite', 'VitaCore 使用 SQLite 作为存储', 240, 150, {
    is_exclusive: true,
    source_quotes: ['先用 SQLite 跑起来，够用了。'],
  }),
  edge('e-vc', 'VitaCore', 'uses_storage', 'PostgreSQL 18', 'VitaCore 使用 PostgreSQL 18 作为唯一持久化核心', 150, null, {
    is_exclusive: true,
    source_quotes: ['废话不多说，直接换 PostgreSQL 18。'],
    stance_delta: '替代 SQLite',
  }),
  edge('e-vc', 'VitaCore', 'embeds_with', 'nomic-embed (768d)', 'VitaCore 使用 768 维 embedding', 210, 90, {
    is_exclusive: true,
    trust_state: 'superseded',
    source_quotes: ['先拿 768 维的凑合一下。'],
  }),
  edge('e-vc', 'VitaCore', 'embeds_with', 'bge-m3', 'VitaCore 统一使用 bge-m3 1024 维向量', 90, null, {
    is_exclusive: true,
    source_quotes: ['PAVO_EMBEDDING_DIM 锁死 1024。'],
  }),
  edge('e-vc', 'VitaCore', 'speaks_protocol', 'MCP 2026-07-28', 'VitaCore 提供无状态 MCP 2026-07-28 端点', 30, null, {
    source_quotes: ['/mcp 走无状态，legacy 留着兼容。'],
  }),
  edge('e-me', '我', 'lives_in', '杭州', '我住在杭州', 400, 70, {
    scope_domain: 'personal_life',
    is_exclusive: true,
    source_quotes: ['杭州的冬天真的湿冷。'],
  }),
  edge('e-me', '我', 'lives_in', '成都', '我搬到了成都', 70, null, {
    scope_domain: 'personal_life',
    is_exclusive: true,
    source_quotes: ['搬到成都第一周，已经胖了两斤。'],
  }),
  edge('e-me', '我', 'has_pet', '年糕', '我养了一只叫年糕的猫', 300, null, {
    scope_domain: 'personal_life',
    source_quotes: ['年糕又睡在键盘上了。'],
  }),
  edge('e-me', '我', 'prefers', '手冲咖啡', '我写代码时偏爱手冲咖啡', 120, null, {
    scope_domain: 'personal_life',
    source_quotes: ['今天的豆子有点酸，但我喜欢。'],
  }),
  edge('e-me', '我', 'prefers', '冷萃', '我最近改喝冷萃了', 6, null, {
    scope_domain: 'personal_life',
    trust_state: 'candidate',
    source_trust_tier: 'assistant_derived',
    conflict_flag: true,
    confidence: 0.54,
    source_quotes: ['（推测）连续三天提到冰的。'],
  }),
  edge('e-me', '我', 'maintains', 'VitaCore', '我是 VitaCore 的维护者', 260, null, {
    source_quotes: ['这个项目我自己从零写的。'],
  }),
];

export const SPECIMEN_MENTAL_MODELS: MentalModelPage[] = [
  {
    model_page_id: 'mm-1',
    scope_domain: 'project',
    topic_slug: 'vitacore-storage',
    title: 'VitaCore 存储心智模型',
    markdown_content:
      '- 唯一持久化核心：PostgreSQL 18\n- 主键 uuidv7()，tsvector 生成列显式 STORED\n- 双时态开放上界 = NULL\n- 向量 halfvec，按 embedding_model 建部分 HNSW',
    evidence_count: 17,
    version_no: 4,
    is_pinned_briefing: true,
    updated_at: iso(2),
  },
  {
    model_page_id: 'mm-2',
    scope_domain: 'general',
    topic_slug: 'how-to-talk',
    title: '沟通偏好',
    markdown_content: '- 结论先行，随后给依据与失败模式\n- 反感公关腔、空泛说教\n- 深夜排障时：先解决，再提醒休息',
    evidence_count: 23,
    version_no: 7,
    is_pinned_briefing: true,
    updated_at: iso(9),
  },
];

export const SPECIMEN_DREAM: DreamInspectResult = {
  run: {
    dream_run_id: '019ae4c2-dream-specimen',
    tenant_id: 'default',
    watermark_from: iso(1.4),
    watermark_to: iso(0.4),
    status: 'awaiting_review',
    started_at: iso(0.3),
  },
  narrative_diary: `# DREAMS.md · 昨夜

嗯~ 昨晚翻了 37 段对话。

**Light** —— 把三段几乎一样的“SET LOCAL 忘了写”合并成一条。重复的悔恨不需要存三份，一份就足够刻骨了。

**REM** —— 在第 3 个不同的会话里，又看到你在热路径上想塞 LLM 调用。三次了，好孩子。我把它写成了一条规则草稿，附上了你自己的原话当证据——这样你就没法说是我编的。

**Deep** —— 两段关于“想学大提琴”的旧记忆留存度跌破 0.08，沉底归档。别担心，它们没有被删，只是不再浮上来打扰你。如果哪天你真的拿起琴弓，我会第一个知道。

还有一条“最近改喝冷萃”的推测，证据只有我自己的观察，门控没让它过。分数 0.54，低于 0.78。—— 你看，我对自己也很严格的。

以上全部停在 Diff 里，等你点头。`,
  unified_diff_md: `--- a/experience_rules
+++ b/experience_rules
@@ trigger: 热路径新增外部调用 @@
+ judgment: 改为 memory_jobs 异步入队；HTTP 主链路只做单事务落盘
+ boundary: 不适用于纯本地 CPU 计算
--- a/memory_episodes
+++ b/memory_episodes
@@ state @@
- 提过一句想学大提琴 [active]
+ 提过一句想学大提琴 [archived · R=0.061]`,
  proposals: [
    {
      proposal_id: 'dp-1',
      phase: 'light',
      action_type: 'merge_episodes',
      risk_level: 'low',
      target_table: 'memory_episodes',
      after_state: { merged: 3, into: '周二晚上调 HNSW iterative_scan，忘了 SET LOCAL' },
      evidence_quotes: ['怎么又是 SET LOCAL……', '我发誓这是最后一次忘。'],
      decision: 'pending',
    },
    {
      proposal_id: 'dp-2',
      phase: 'rem',
      action_type: 'create_rule',
      risk_level: 'medium',
      target_table: 'experience_rules',
      after_state: {
        trigger: '热路径新增外部调用',
        judgment: '改为 memory_jobs 异步入队；HTTP 主链路只做单事务落盘',
        sessions: 3,
      },
      evidence_quotes: ['要不在 handler 里直接调一下抽取模型？', '这次就同步调一下，应该不慢吧', '能不能请求里顺手把实体消歧做了'],
      decision: 'pending',
    },
    {
      proposal_id: 'dp-3',
      phase: 'rem',
      action_type: 'update_mental_model',
      risk_level: 'low',
      target_table: 'mental_models',
      after_state: { slug: 'vitacore-storage', added: '检索事务内必设 SET LOCAL hnsw.iterative_scan = relaxed_order' },
      evidence_quotes: ['加上 SET LOCAL 之后召回终于正常了'],
      decision: 'pending',
    },
    {
      proposal_id: 'dp-4',
      phase: 'deep',
      action_type: 'archive_episode',
      risk_level: 'low',
      target_table: 'memory_episodes',
      before_state: { text: '提过一句想学大提琴', retention: 0.112 },
      after_state: { state: 'archived', retention: 0.061 },
      evidence_quotes: [],
      decision: 'pending',
    },
    {
      proposal_id: 'dp-5',
      phase: 'deep',
      action_type: 'promote_l1_edge',
      risk_level: 'high',
      target_table: 'kg_edges',
      after_state: { fact: '我最近改喝冷萃了', score: 0.54, gate: 'minScore 0.78 未通过' },
      evidence_quotes: ['（推测）连续三天提到冰的。'],
      decision: 'gated',
    },
  ],
};

export const SPECIMEN_STATS = {
  turns: 1284,
  episodes: SPECIMEN_MOTES.filter((x) => x.kind === 'episode').length,
};
