import type {
  KBAppendEntryResult,
  KBCategory,
  KBDeleteCategoryResult,
  KBDeleteRecordResult,
  KBExportBundle,
  KBFieldSchema,
  KBGraphEdge,
  KBGraphNode,
  KBGraphResult,
  KBImportResult,
  KBLinkResult,
  KBListProposalsResult,
  KBRecord,
  KBRecordDetail,
  KBRecordEntry,
  KBRecordHistoryResult,
  KBRecordLink,
  KBRecordVersion,
  KBRecordWriteResult,
  KBReviewProposalResult,
  KBSearchMode,
  KBSearchResult,
  KBTaxonomyResult,
  KBWritePolicy,
  KBWriteProposal,
  PersonaMode,
} from '../api/types';
import { iso } from './specimen';

export interface KBSearchReq {
  query?: string;
  search_mode?: KBSearchMode;
  category_slug?: string;
  tags?: string[];
  status?: string;
  scope_domain?: string;
  metadata_filters?: Record<string, string>;
  deleted_mode?: 'active' | 'only_deleted' | 'all';
  include_body?: boolean;
  mode?: PersonaMode;
  sort_by?: string;
  limit?: number;
  offset?: number;
}

function blockedForMode(mode?: PersonaMode): Set<string> {
  if (!mode) return new Set();
  if (mode === 'incognito') return new Set(['*']);
  if (mode === 'work' || mode.startsWith('work_')) return new Set(['personal_life', 'diary']);
  return new Set();
}

function isHidden(scope: string, mode?: PersonaMode): boolean {
  const b = blockedForMode(mode);
  return b.has('*') || b.has(scope);
}

const DEFAULT_CATEGORIES: KBCategory[] = [
  {
    category_id: 'cat-tech',
    slug: 'tech',
    code_prefix: 'TECH',
    name: '技术资料',
    description: '架构决策、数据库内核约束与排障沉淀',
    field_schema: [
      { key: 'component', label: '核心组件', type: 'text', placeholder: '例如 pgvector / mcp' },
      { key: 'environment', label: '环境', type: 'enum', options: ['local', 'staging', 'prod'] },
      { key: 'severity', label: '重要级别', type: 'enum', options: ['low', 'medium', 'high', 'critical'] },
      { key: 'conclusion', label: '一句话结论', type: 'text' },
    ],
    agent_write_policy: 'direct',
    next_seq: 2,
    record_count: 1,
    created_at: iso(45),
    updated_at: iso(2),
  },
  {
    category_id: 'cat-projects',
    slug: 'projects',
    code_prefix: 'PROJ',
    name: '项目档案',
    description: '项目背景、里程碑、关键决策与复盘记录',
    field_schema: [
      { key: 'stage', label: '项目阶段', type: 'enum', options: ['planning', 'active', 'paused', 'completed'] },
      { key: 'owner', label: '负责人', type: 'text' },
      { key: 'repo_url', label: '仓库地址', type: 'url' },
    ],
    agent_write_policy: 'direct',
    next_seq: 2,
    record_count: 1,
    created_at: iso(60),
    updated_at: iso(1),
  },
  {
    category_id: 'cat-sop',
    slug: 'sop',
    code_prefix: 'SOP',
    name: '操作规程',
    description: '高风险操作检查清单、备份回滚与发版流程（受安全阀保护）',
    field_schema: [
      { key: 'target_system', label: '目标系统', type: 'text' },
      { key: 'risk_level', label: '风险等级', type: 'enum', options: ['low', 'medium', 'high'] },
      { key: 'verify_cmd', label: '验证命令', type: 'text' },
    ],
    agent_write_policy: 'pending_review',
    next_seq: 2,
    record_count: 1,
    created_at: iso(40),
    updated_at: iso(3),
  },
  {
    category_id: 'cat-events',
    slug: 'events',
    code_prefix: 'EVNT',
    name: '事件记录',
    description: '重要事件、会议纪要与时间线记录',
    field_schema: [
      { key: 'occurred_date', label: '发生日期', type: 'date' },
      { key: 'participants', label: '参与方', type: 'text' },
      { key: 'outcome', label: '结果 / 决议', type: 'text' },
    ],
    agent_write_policy: 'direct',
    next_seq: 2,
    record_count: 1,
    created_at: iso(30),
    updated_at: iso(5),
  },
  {
    category_id: 'cat-people',
    slug: 'people',
    code_prefix: 'PERS',
    name: '人物档案',
    description: '联系人、协作者、角色背景与沟通备忘',
    field_schema: [
      { key: 'role', label: '身份 / 角色', type: 'text' },
      { key: 'relationship', label: '关系', type: 'text' },
      { key: 'contact', label: '联系方式', type: 'text' },
    ],
    agent_write_policy: 'direct',
    next_seq: 2,
    record_count: 1,
    created_at: iso(50),
    updated_at: iso(9),
  },
  {
    category_id: 'cat-notes',
    slug: 'notes',
    code_prefix: 'NOTE',
    name: '通用笔记',
    description: '灵感想法、读书摘录与其他未归类档案',
    field_schema: [],
    agent_write_policy: 'direct',
    next_seq: 3,
    record_count: 1,
    created_at: iso(25),
    updated_at: iso(4),
  },
];

interface RawLink {
  link_id: string;
  src_code: string;
  dst_code: string;
  relation_type: string;
  note: string;
  created_at: string;
}

export class SpecimenKBStore {
  private categories: KBCategory[];
  private records: KBRecord[];
  private entries = new Map<string, KBRecordEntry[]>();
  private versions = new Map<string, KBRecordVersion[]>();
  private links: RawLink[];
  private proposals: KBWriteProposal[];
  private aliases = new Map<string, string>(); // OLD_CODE -> NEW_CODE
  private seq = 100;

  constructor() {
    this.categories = structuredClone(DEFAULT_CATEGORIES);
    this.records = [
      {
        record_id: 'rec-tech-1',
        tenant_id: 'default',
        record_code: 'TECH-0001',
        category_slug: 'tech',
        title: 'PostgreSQL 18 双时态与 halfvec 索引铁律',
        summary: 'tsvector 必须显式 STORED；双时态开放上界写 NULL；检索事务内开启 hnsw.iterative_scan。',
        body_markdown:
          '# 核心约束\n\n- 全文 `tsvector` 生成列显式声明 `STORED`，否则 PG18 默认 `VIRTUAL` 不可建 GIN 索引。\n- 双时态区间一律写 `tstzrange(now(), NULL, \'[)\')`，**禁止写** `\'infinity\'`。\n- 向量列采用无固定维度 `halfvec`，查询事务内必设 `SET LOCAL hnsw.iterative_scan = relaxed_order;`。\n\n> 相关系统工程背景参见 [[PROJ-0001]] 与停机切换规程 [[SOP-0001]]。',
        tags: ['pg18', 'pgvector', 'bitemporal'],
        status: 'active',
        scope_domain: 'knowledge',
        source_actor: 'human',
        source_trust_tier: 'user_explicit',
        current_version: 2,
        metadata: {
          component: 'pgvector',
          environment: 'prod',
          severity: 'critical',
          conclusion: 'PG18 单库兜住向量、词法、图扩散与排他约束',
        },
        embedding_model: 'bge-m3',
        has_embedding: true,
        created_at: iso(40),
        updated_at: iso(2),
      },
      {
        record_id: 'rec-proj-1',
        tenant_id: 'default',
        record_code: 'PROJ-0001',
        category_slug: 'projects',
        title: 'VitaCore (pavo) 核心记忆系统',
        summary: '以 PostgreSQL 18 为唯一持久化核心的跨模型个人 Agent 记忆与人格系统。',
        body_markdown:
          '# 架构命题\n\n长期记忆、双时态关系图谱、避坑经验与不可变 L0 人格宪法是 Agent 的本体；底层大语言模型只是可热插拔的无状态 CPU。\n\n- 存储底座参考 [[TECH-0001]]\n- 重大迁移决策见 [[EVNT-0001]]',
        tags: ['vitacore', 'pavo', 'architecture'],
        status: 'active',
        scope_domain: 'project',
        source_actor: 'human',
        source_trust_tier: 'user_explicit',
        current_version: 1,
        metadata: {
          stage: 'active',
          owner: 'VitaCore Maintainer',
          repo_url: 'https://github.com/gqzcl/VitaCore',
        },
        embedding_model: 'bge-m3',
        has_embedding: true,
        created_at: iso(55),
        updated_at: iso(1),
      },
      {
        record_id: 'rec-sop-1',
        tenant_id: 'default',
        record_code: 'SOP-0001',
        category_slug: 'sop',
        title: 'bge-m3 1024d 无停机 Reembed 双写切换规程',
        summary: '变更 embedding 模型时通过 dry-run 预检与部分索引双写实现零停机切换。',
        body_markdown:
          '# 执行步骤\n\n1. 先执行 `./bin/pavo reembed --dry-run` 核对受影响行数。\n2. 确认无误后带 `--apply` 分批补算 `halfvec`。\n3. 检查 [[TECH-0001]] 中的部分 HNSW 索引状态。',
        tags: ['reembed', 'runbook', 'zero-downtime'],
        status: 'active',
        scope_domain: 'work',
        source_actor: 'human',
        source_trust_tier: 'user_explicit',
        current_version: 1,
        metadata: {
          target_system: 'pavo worker / pg18',
          risk_level: 'high',
          verify_cmd: './bin/pavo reembed --dry-run',
        },
        embedding_model: 'bge-m3',
        has_embedding: true,
        created_at: iso(35),
        updated_at: iso(3),
      },
      {
        record_id: 'rec-evnt-1',
        tenant_id: 'default',
        record_code: 'EVNT-0001',
        category_slug: 'events',
        title: '完成 SQLite → PostgreSQL 18 存储迁移评审',
        summary: '确认弃用单机 SQLite 外套分布式锁方案，全量切入 PG18 MVCC + btree_gist。',
        body_markdown:
          '# 决议摘要\n\n压测表明给 SQLite 套外部锁只会恶化尾延迟。全量迁入 PG18 后由数据库原生排他约束拦截并发冲突，详参 [[PROJ-0001]]。',
        tags: ['milestone', 'pg18', 'migration'],
        status: 'active',
        scope_domain: 'project',
        source_actor: 'human',
        source_trust_tier: 'user_explicit',
        current_version: 1,
        metadata: {
          occurred_date: iso(150).slice(0, 10),
          participants: '架构组',
          outcome: '全量切换 PostgreSQL 18',
        },
        embedding_model: 'bge-m3',
        has_embedding: true,
        created_at: iso(28),
        updated_at: iso(5),
      },
      {
        record_id: 'rec-pers-1',
        tenant_id: 'default',
        record_code: 'PERS-0001',
        category_slug: 'people',
        title: '薇塔（Vita）人格搭档备忘',
        summary: '日常偏爱手冲埃塞俄比亚浅烘豆子，深夜排障时先给结论再轻提醒休息。',
        body_markdown:
          '# 交互偏好\n\n- 工作态保持冷峻掌局、结论先行。\n- 日常态属于 `personal_life` 域，受 MemDrift 隔离保护。',
        tags: ['persona', 'preferences'],
        status: 'active',
        scope_domain: 'personal_life',
        source_actor: 'human',
        source_trust_tier: 'user_explicit',
        current_version: 1,
        metadata: {
          role: '个人长期搭档',
          relationship: '平等损友兼后盾',
          contact: 'L0 Git IR',
        },
        embedding_model: 'bge-m3',
        has_embedding: true,
        created_at: iso(48),
        updated_at: iso(9),
      },
      {
        record_id: 'rec-note-1',
        tenant_id: 'default',
        record_code: 'NOTE-0001',
        category_slug: 'notes',
        title: '关于“遗忘也是一种整理”的读书摘录',
        summary: '记忆宫殿如果只进不出，最终会被噪音淹没；退潮与沉底让重要的事情浮在水面。',
        body_markdown: '# 摘录\n\n留存度跌破 `0.25` 退潮，跌破 `0.08` 沉底归档，但原始证据行依然完整保存。',
        tags: ['reading', 'ebbinghaus'],
        status: 'draft',
        scope_domain: 'personal_life',
        source_actor: 'human',
        source_trust_tier: 'user_explicit',
        current_version: 1,
        metadata: {},
        embedding_model: 'bge-m3',
        has_embedding: true,
        created_at: iso(20),
        updated_at: iso(4),
      },
      {
        record_id: 'rec-note-2',
        tenant_id: 'default',
        record_code: 'NOTE-0002',
        category_slug: 'notes',
        title: '（废弃草稿）Redis 队列对比备忘',
        summary: '已采用 PG18 SKIP LOCKED + LISTEN/NOTIFY 替代外置 Redis 队列，此草稿移入回收站。',
        body_markdown: '# 废弃说明\n\n单库事务直接落盘 `conversation_turns` + `memory_jobs` 更可靠。',
        tags: ['deprecated', 'queue'],
        status: 'deprecated',
        scope_domain: 'work',
        source_actor: 'human',
        source_trust_tier: 'user_explicit',
        current_version: 1,
        metadata: {},
        embedding_model: 'bge-m3',
        has_embedding: false,
        created_at: iso(22),
        updated_at: iso(14),
        deleted_at: iso(10),
      },
    ];

    this.aliases.set('ARCH-0001', 'TECH-0001');

    this.entries.set('TECH-0001', [
      {
        entry_id: 'ent-1',
        record_id: 'rec-tech-1',
        entry_kind: 'milestone',
        entry_text: '生产库迁移至 PostgreSQL 18 并验证 STORED 全文索引生效',
        author_actor: 'human',
        source_trust_tier: 'user_explicit',
        created_at: iso(15),
      },
      {
        entry_id: 'ent-2',
        record_id: 'rec-tech-1',
        entry_kind: 'incident',
        entry_text: '排查召回空结果：确认检索事务内必须 SET LOCAL hnsw.iterative_scan = relaxed_order',
        author_actor: 'pavo-worker',
        source_trust_tier: 'assistant_derived',
        created_at: iso(2),
      },
    ]);

    this.versions.set('TECH-0001', [
      {
        version_id: 'ver-t1',
        record_id: 'rec-tech-1',
        version_no: 1,
        category_slug: 'tech',
        title: 'PostgreSQL 18 双时态索引规范',
        summary: 'tsvector 必须显式 STORED；双时态开放上界写 NULL。',
        body_markdown: '# 核心约束\n\n- 全文 `tsvector` 生成列显式声明 `STORED`。\n- 双时态区间写 `tstzrange(now(), NULL, \'[)\')`。',
        tags: ['pg18', 'bitemporal'],
        status: 'draft',
        scope_domain: 'knowledge',
        metadata: { component: 'pg18', environment: 'staging', severity: 'high' },
        change_note: '初版建档',
        editor_actor: 'human',
        source_trust_tier: 'user_explicit',
        created_at: iso(40),
      },
      {
        version_id: 'ver-t2',
        record_id: 'rec-tech-1',
        version_no: 2,
        category_slug: 'tech',
        title: 'PostgreSQL 18 双时态与 halfvec 索引铁律',
        summary: 'tsvector 必须显式 STORED；双时态开放上界写 NULL；检索事务内开启 hnsw.iterative_scan。',
        body_markdown: this.records[0].body_markdown!,
        tags: ['pg18', 'pgvector', 'bitemporal'],
        status: 'active',
        scope_domain: 'knowledge',
        metadata: this.records[0].metadata,
        change_note: '补充 halfvec 部分索引与 iterative_scan 约束',
        editor_actor: 'human',
        source_trust_tier: 'user_explicit',
        created_at: iso(2),
      },
    ]);

    this.links = [
      { link_id: 'lnk-1', src_code: 'PROJ-0001', dst_code: 'TECH-0001', relation_type: 'depends_on', note: '核心存储规范', created_at: iso(20) },
      { link_id: 'lnk-2', src_code: 'TECH-0001', dst_code: 'SOP-0001', relation_type: 'references', note: '向量切表流程', created_at: iso(18) },
      { link_id: 'lnk-3', src_code: 'EVNT-0001', dst_code: 'PROJ-0001', relation_type: 'part_of', note: '存储迁移里程碑', created_at: iso(15) },
    ];

    this.proposals = [
      {
        proposal_id: 'prop-sop-1',
        tenant_id: 'default',
        action_type: 'append',
        target_record_id: 'rec-sop-1',
        target_record_code: 'SOP-0001',
        category_slug: 'sop',
        proposed_payload: {
          record_code: 'SOP-0001',
          entry_kind: 'log',
          entry_text: '建议在 reembed --apply 前检查 pg_stat_activity 中无长事务阻塞索引重建。',
          author_actor: 'claude-agent',
        },
        change_note: 'sop 分类启用了 pending_review 安全阀，Agent 追加建议进入待审队列',
        proposer_actor: 'claude-agent',
        source_trust_tier: 'assistant_derived',
        status: 'pending',
        created_at: iso(0.5),
      },
    ];
  }

  private nextId(prefix: string) {
    return `${prefix}-${++this.seq}`;
  }

  private resolveRecord(ref: string): KBRecord | undefined {
    const upper = ref.trim().toUpperCase();
    const mapped = this.aliases.get(upper) ?? upper;
    return this.records.find((r) => r.record_code === mapped || r.record_id === ref.trim());
  }

  private refreshCounts() {
    this.categories.forEach((c) => {
      c.record_count = this.records.filter((r) => !r.deleted_at && r.category_slug === c.slug).length;
    });
  }

  listTaxonomy(): KBTaxonomyResult {
    this.refreshCounts();
    const tagMap = new Map<string, number>();
    this.records
      .filter((r) => !r.deleted_at)
      .forEach((r) => r.tags.forEach((t) => tagMap.set(t, (tagMap.get(t) ?? 0) + 1)));
    const top_tags = Array.from(tagMap.entries())
      .map(([tag, count]) => ({ tag, count }))
      .sort((a, b) => b.count - a.count);
    return { tenant_id: 'default', categories: structuredClone(this.categories), top_tags };
  }

  upsertCategory(input: {
    slug: string;
    code_prefix?: string;
    name: string;
    description?: string;
    field_schema?: KBFieldSchema[];
    agent_write_policy?: KBWritePolicy;
  }): KBCategory {
    const slug = input.slug.trim().toLowerCase();
    const now = new Date().toISOString();
    const existing = this.categories.find((c) => c.slug === slug);
    if (existing) {
      existing.name = input.name.trim() || existing.name;
      if (input.description !== undefined) existing.description = input.description;
      if (input.field_schema) existing.field_schema = input.field_schema;
      if (input.agent_write_policy) existing.agent_write_policy = input.agent_write_policy;
      if (input.code_prefix && existing.next_seq === 1) existing.code_prefix = input.code_prefix.toUpperCase();
      existing.updated_at = now;
      this.refreshCounts();
      return structuredClone(existing);
    }
    const created: KBCategory = {
      category_id: this.nextId('cat'),
      slug,
      code_prefix: (input.code_prefix || slug.slice(0, 4)).toUpperCase(),
      name: input.name.trim(),
      description: input.description ?? '',
      field_schema: input.field_schema ?? [],
      agent_write_policy: input.agent_write_policy ?? 'direct',
      next_seq: 1,
      record_count: 0,
      created_at: now,
      updated_at: now,
    };
    this.categories.push(created);
    return structuredClone(created);
  }

  deleteCategory(input: { slug: string; target_slug?: string; renumber?: boolean }): KBDeleteCategoryResult {
    const idx = this.categories.findIndex((c) => c.slug === input.slug);
    if (idx < 0) throw new Error(`分类 ${input.slug} 不存在`);
    const moving = this.records.filter((r) => r.category_slug === input.slug);
    let aliases_created = 0;
    if (moving.length > 0) {
      if (!input.target_slug) throw new Error('分类下仍有档案，请指定目标迁移分类');
      const target = this.categories.find((c) => c.slug === input.target_slug);
      if (!target) throw new Error(`目标分类 ${input.target_slug} 不存在`);
      for (const r of moving) {
        r.category_slug = target.slug;
        if (input.renumber) {
          const old = r.record_code;
          const nextCode = `${target.code_prefix}-${String(target.next_seq++).padStart(4, '0')}`;
          this.aliases.set(old, nextCode);
          r.record_code = nextCode;
          this.links.forEach((l) => {
            if (l.src_code === old) l.src_code = nextCode;
            if (l.dst_code === old) l.dst_code = nextCode;
          });
          aliases_created++;
        }
      }
    }
    this.categories.splice(idx, 1);
    this.refreshCounts();
    return {
      deleted_slug: input.slug,
      target_slug: input.target_slug,
      migrated_records: moving.length,
      aliases_created,
    };
  }

  search(req: KBSearchReq): KBSearchResult {
    const started = performance.now();
    const deletedMode = req.deleted_mode ?? 'active';
    const q = (req.query ?? '').trim().toLowerCase();
    const list = this.records
      .filter((r) => !isHidden(r.scope_domain, req.mode))
      .filter((r) => {
        if (deletedMode === 'active') return !r.deleted_at;
        if (deletedMode === 'only_deleted') return Boolean(r.deleted_at);
        return true;
      })
      .filter((r) => (!req.category_slug ? true : r.category_slug === req.category_slug))
      .filter((r) => (!req.status ? true : r.status === req.status))
      .filter((r) => (!req.scope_domain ? true : r.scope_domain === req.scope_domain))
      .filter((r) => (!req.tags?.length ? true : req.tags.every((t) => r.tags.includes(t))))
      .filter((r) => {
        if (!req.metadata_filters) return true;
        return Object.entries(req.metadata_filters).every(([k, v]) => String(r.metadata?.[k] ?? '') === v);
      })
      .map((r) => {
        if (!q) return { record: r, score: 0.5, match_source: 'browse' };
        const exact = r.record_code.toLowerCase() === q || this.aliases.get(q.toUpperCase()) === r.record_code;
        const hay = `${r.record_code} ${r.title} ${r.summary} ${r.body_markdown ?? ''} ${r.tags.join(' ')}`.toLowerCase();
        if (exact) return { record: r, score: 1.0, match_source: 'code_exact' };
        if (req.search_mode === 'exact_code') return null;
        if (!hay.includes(q)) return null;
        const score = r.title.toLowerCase().includes(q) ? 0.92 : 0.74;
        return { record: r, score, match_source: req.search_mode ?? 'hybrid' };
      })
      .filter((x): x is { record: KBRecord; score: number; match_source: string } => x !== null);

    if (req.sort_by === 'code_asc') list.sort((a, b) => a.record.record_code.localeCompare(b.record.record_code));
    else if (req.sort_by === 'updated_desc') list.sort((a, b) => Date.parse(b.record.updated_at) - Date.parse(a.record.updated_at));
    else list.sort((a, b) => b.score - a.score);

    const offset = req.offset ?? 0;
    const limit = req.limit ?? 20;
    const sliced = list.slice(offset, offset + limit);
    return {
      tenant_id: 'default',
      query: req.query ?? '',
      search_mode_used: !q ? 'browse' : req.search_mode ?? 'hybrid',
      degraded_semantic: false,
      total_count: list.length,
      total_is_exact: true,
      has_more: offset + sliced.length < list.length,
      latency_ms: Math.max(2, Math.round(performance.now() - started + 3)),
      items: sliced.map((hit) => ({
        record: req.include_body ? structuredClone(hit.record) : { ...structuredClone(hit.record), body_markdown: undefined },
        score: hit.score,
        match_source: hit.match_source,
        snippet: hit.record.summary || (hit.record.body_markdown ?? '').slice(0, 140),
      })),
    };
  }

  getRecord(ref: string, mode?: PersonaMode, includeVersions = false): KBRecordDetail {
    const upper = ref.trim().toUpperCase();
    const redirected = this.aliases.get(upper);
    const rec = this.resolveRecord(ref);
    if (!rec || isHidden(rec.scope_domain, mode)) {
      throw new Error(`未找到档案 ${ref}`);
    }
    const outgoing_links: KBRecordLink[] = [];
    const incoming_links: KBRecordLink[] = [];
    for (const l of this.links) {
      if (l.src_code === rec.record_code) {
        const peer = this.resolveRecord(l.dst_code);
        if (peer && !peer.deleted_at && !isHidden(peer.scope_domain, mode)) {
          outgoing_links.push({
            link_id: l.link_id,
            direction: 'outgoing',
            relation_type: l.relation_type,
            note: l.note,
            peer_record_id: peer.record_id,
            peer_record_code: peer.record_code,
            peer_title: peer.title,
            peer_category_slug: peer.category_slug,
            peer_status: peer.status,
            created_at: l.created_at,
          });
        }
      }
      if (l.dst_code === rec.record_code) {
        const peer = this.resolveRecord(l.src_code);
        if (peer && !peer.deleted_at && !isHidden(peer.scope_domain, mode)) {
          incoming_links.push({
            link_id: l.link_id,
            direction: 'incoming',
            relation_type: l.relation_type,
            note: l.note,
            peer_record_id: peer.record_id,
            peer_record_code: peer.record_code,
            peer_title: peer.title,
            peer_category_slug: peer.category_slug,
            peer_status: peer.status,
            created_at: l.created_at,
          });
        }
      }
    }
    const code_aliases = Array.from(this.aliases.entries())
      .filter(([, target]) => target === rec.record_code)
      .map(([old]) => old);
    return {
      record: structuredClone(rec),
      outgoing_links,
      incoming_links,
      entries: structuredClone(this.entries.get(rec.record_code) ?? []),
      versions: includeVersions ? structuredClone(this.versions.get(rec.record_code) ?? []) : undefined,
      code_aliases,
      redirected_from: redirected ? upper : undefined,
    };
  }

  createRecord(input: {
    category_slug?: string;
    record_code?: string;
    title: string;
    summary?: string;
    body_markdown: string;
    tags?: string[];
    status?: string;
    scope_domain?: string;
    metadata?: Record<string, unknown>;
    related_codes?: string[];
    change_note?: string;
  }): KBRecordWriteResult {
    const slug = (input.category_slug || 'notes').toLowerCase();
    const cat = this.categories.find((c) => c.slug === slug);
    if (!cat) throw new Error(`未知分类 ${slug}`);
    const now = new Date().toISOString();
    const code = (input.record_code?.trim() || `${cat.code_prefix}-${String(cat.next_seq++).padStart(4, '0')}`).toUpperCase();
    const rec: KBRecord = {
      record_id: this.nextId('rec'),
      tenant_id: 'default',
      record_code: code,
      category_slug: slug,
      title: input.title.trim(),
      summary: input.summary?.trim() ?? '',
      body_markdown: input.body_markdown,
      tags: input.tags ?? [],
      status: input.status || 'active',
      scope_domain: input.scope_domain || 'knowledge',
      source_actor: 'human',
      source_trust_tier: 'user_explicit',
      current_version: 1,
      metadata: input.metadata ?? {},
      embedding_model: 'bge-m3',
      has_embedding: true,
      created_at: now,
      updated_at: now,
    };
    this.records.unshift(rec);
    this.versions.set(code, [
      {
        version_id: this.nextId('ver'),
        record_id: rec.record_id,
        version_no: 1,
        category_slug: rec.category_slug,
        title: rec.title,
        summary: rec.summary,
        body_markdown: rec.body_markdown ?? '',
        tags: [...rec.tags],
        status: rec.status,
        scope_domain: rec.scope_domain,
        metadata: structuredClone(rec.metadata),
        change_note: input.change_note || '创建档案',
        editor_actor: 'human',
        source_trust_tier: 'user_explicit',
        created_at: now,
      },
    ]);
    let links_created = 0;
    for (const dst of input.related_codes ?? []) {
      const peer = this.resolveRecord(dst);
      if (peer && peer.record_code !== code) {
        this.links.push({
          link_id: this.nextId('lnk'),
          src_code: code,
          dst_code: peer.record_code,
          relation_type: 'related',
          note: '',
          created_at: now,
        });
        links_created++;
      }
    }
    this.refreshCounts();
    return { record: structuredClone(rec), redacted_secrets: 0, embedded: true, links_created };
  }

  updateRecord(input: {
    record_code: string;
    category_slug?: string;
    title?: string;
    summary?: string;
    body_markdown?: string;
    tags?: string[];
    status?: string;
    scope_domain?: string;
    metadata?: Record<string, unknown>;
    change_note?: string;
    expected_version?: number;
  }): KBRecordWriteResult {
    const rec = this.resolveRecord(input.record_code);
    if (!rec) throw new Error(`未找到档案 ${input.record_code}`);
    if (input.expected_version !== undefined && rec.current_version !== input.expected_version) {
      throw new Error(`版本冲突：当前为 v${rec.current_version}，传入 expected_version=v${input.expected_version}`);
    }
    const now = new Date().toISOString();
    if (input.category_slug !== undefined) rec.category_slug = input.category_slug;
    if (input.title !== undefined) rec.title = input.title;
    if (input.summary !== undefined) rec.summary = input.summary;
    if (input.body_markdown !== undefined) rec.body_markdown = input.body_markdown;
    if (input.tags !== undefined) rec.tags = input.tags;
    if (input.status !== undefined) rec.status = input.status;
    if (input.scope_domain !== undefined) rec.scope_domain = input.scope_domain;
    if (input.metadata !== undefined) rec.metadata = input.metadata;
    rec.current_version += 1;
    rec.updated_at = now;
    const vers = this.versions.get(rec.record_code) ?? [];
    vers.push({
      version_id: this.nextId('ver'),
      record_id: rec.record_id,
      version_no: rec.current_version,
      category_slug: rec.category_slug,
      title: rec.title,
      summary: rec.summary,
      body_markdown: rec.body_markdown ?? '',
      tags: [...rec.tags],
      status: rec.status,
      scope_domain: rec.scope_domain,
      metadata: structuredClone(rec.metadata),
      change_note: input.change_note || '更新档案',
      editor_actor: 'human',
      source_trust_tier: 'user_explicit',
      created_at: now,
    });
    this.versions.set(rec.record_code, vers);
    this.refreshCounts();
    return { record: structuredClone(rec), redacted_secrets: 0, embedded: true };
  }

  appendEntry(input: { record_code: string; entry_kind: KBRecordEntry['entry_kind']; entry_text: string }): KBAppendEntryResult {
    const rec = this.resolveRecord(input.record_code);
    if (!rec) throw new Error(`未找到档案 ${input.record_code}`);
    const now = new Date().toISOString();
    const entry: KBRecordEntry = {
      entry_id: this.nextId('ent'),
      record_id: rec.record_id,
      entry_kind: input.entry_kind || 'log',
      entry_text: input.entry_text.trim(),
      author_actor: 'human',
      source_trust_tier: 'user_explicit',
      created_at: now,
    };
    const arr = this.entries.get(rec.record_code) ?? [];
    arr.push(entry);
    this.entries.set(rec.record_code, arr);
    rec.updated_at = now;
    return { record_code: rec.record_code, entry, redacted_secrets: 0 };
  }

  deleteRecord(code: string, hardDelete = false): KBDeleteRecordResult {
    const rec = this.resolveRecord(code);
    if (!rec) throw new Error(`未找到档案 ${code}`);
    if (hardDelete) {
      this.records = this.records.filter((r) => r.record_code !== rec.record_code);
      this.links = this.links.filter((l) => l.src_code !== rec.record_code && l.dst_code !== rec.record_code);
      this.refreshCounts();
      return { record_id: rec.record_id, record_code: rec.record_code, hard_delete: true };
    }
    const now = new Date().toISOString();
    rec.deleted_at = now;
    this.refreshCounts();
    return { record_id: rec.record_id, record_code: rec.record_code, hard_delete: false, deleted_at: now };
  }

  restoreRecord(code: string): KBRecord {
    const rec = this.resolveRecord(code);
    if (!rec) throw new Error(`未找到档案 ${code}`);
    rec.deleted_at = undefined;
    rec.updated_at = new Date().toISOString();
    this.refreshCounts();
    return structuredClone(rec);
  }

  listProposals(status?: string, mode?: PersonaMode): KBListProposalsResult {
    const filtered = this.proposals.filter((p) => {
      if (status && p.status !== status) return false;
      const target = p.target_record_code ? this.resolveRecord(p.target_record_code) : undefined;
      if (target && isHidden(target.scope_domain, mode)) return false;
      if (mode === 'incognito') return false;
      return true;
    });
    return { tenant_id: 'default', proposals: structuredClone(filtered) };
  }

  reviewProposal(proposalId: string, action: 'approve' | 'reject', reviewNote?: string): KBReviewProposalResult {
    const prop = this.proposals.find((p) => p.proposal_id === proposalId);
    if (!prop) throw new Error(`未找到提案 ${proposalId}`);
    prop.status = action === 'approve' ? 'approved' : 'rejected';
    prop.review_note = reviewNote;
    prop.decided_at = new Date().toISOString();
    let applied_log: KBAppendEntryResult | undefined;
    if (action === 'approve' && prop.action_type === 'append' && prop.target_record_code) {
      const payload = prop.proposed_payload as { entry_kind?: KBRecordEntry['entry_kind']; entry_text?: string };
      applied_log = this.appendEntry({
        record_code: prop.target_record_code,
        entry_kind: payload.entry_kind ?? 'log',
        entry_text: payload.entry_text ?? prop.change_note,
      });
    }
    return { proposal: structuredClone(prop), applied_log };
  }

  history(code: string, mode?: PersonaMode, fromVer?: number, toVer?: number): KBRecordHistoryResult {
    const rec = this.resolveRecord(code);
    if (!rec || isHidden(rec.scope_domain, mode)) throw new Error(`未找到档案 ${code}`);
    const versions = this.versions.get(rec.record_code) ?? [];
    const to = toVer || rec.current_version;
    const from = fromVer || Math.max(1, to - 1);
    const vFrom = versions.find((v) => v.version_no === from);
    const vTo = versions.find((v) => v.version_no === to);
    const unified_diff =
      vFrom && vTo && from !== to
        ? [
            `--- ${rec.record_code} v${from}`,
            `+++ ${rec.record_code} v${to}`,
            ...(vFrom.title !== vTo.title ? [`- title: ${vFrom.title}`, `+ title: ${vTo.title}`] : []),
            ...(vFrom.status !== vTo.status ? [`- status: ${vFrom.status}`, `+ status: ${vTo.status}`] : []),
            ...vFrom.body_markdown.split('\n').map((l) => `- ${l}`),
            ...vTo.body_markdown.split('\n').map((l) => `+ ${l}`),
          ].join('\n')
        : '';
    return {
      record_id: rec.record_id,
      record_code: rec.record_code,
      current_version: rec.current_version,
      versions: structuredClone(versions),
      compare_from: from,
      compare_to: to,
      unified_diff,
    };
  }

  rollback(code: string, targetVersion: number, reason?: string): KBRecordWriteResult {
    const rec = this.resolveRecord(code);
    if (!rec) throw new Error(`未找到档案 ${code}`);
    const target = (this.versions.get(rec.record_code) ?? []).find((v) => v.version_no === targetVersion);
    if (!target) throw new Error(`版本 v${targetVersion} 不存在`);
    const res = this.updateRecord({
      record_code: rec.record_code,
      category_slug: target.category_slug,
      title: target.title,
      summary: target.summary,
      body_markdown: target.body_markdown,
      tags: [...target.tags],
      status: target.status,
      scope_domain: target.scope_domain,
      metadata: structuredClone(target.metadata),
      change_note: reason || `回滚至 v${targetVersion}`,
    });
    const vers = this.versions.get(rec.record_code);
    if (vers?.length) vers[vers.length - 1].rolled_back_from_version = targetVersion;
    return res;
  }

  manageLinks(input: { action: 'add' | 'remove'; src_code: string; dst_code: string; relation_type?: string; note?: string }): KBLinkResult {
    const src = this.resolveRecord(input.src_code);
    const dst = this.resolveRecord(input.dst_code);
    if (!src || !dst) throw new Error('关联两端的档案编号必须存在');
    if (src.record_code === dst.record_code) throw new Error('禁止自环关联');
    const rel = input.relation_type || 'related';
    if (input.action === 'add') {
      const exists = this.links.some((l) => l.src_code === src.record_code && l.dst_code === dst.record_code && l.relation_type === rel);
      if (!exists) {
        this.links.push({
          link_id: this.nextId('lnk'),
          src_code: src.record_code,
          dst_code: dst.record_code,
          relation_type: rel,
          note: input.note ?? '',
          created_at: new Date().toISOString(),
        });
      }
      return { action: 'add', src_code: src.record_code, dst_code: dst.record_code, relation_type: rel, affected: exists ? 0 : 1 };
    }
    const before = this.links.length;
    this.links = this.links.filter(
      (l) => !(l.src_code === src.record_code && l.dst_code === dst.record_code && (!input.relation_type || l.relation_type === rel))
    );
    return { action: 'remove', src_code: src.record_code, dst_code: dst.record_code, relation_type: rel, affected: before - this.links.length };
  }

  linkGraph(req: { center_code?: string; category_slug?: string; mode?: PersonaMode }): KBGraphResult {
    const visible = this.records.filter(
      (r) => !r.deleted_at && !isHidden(r.scope_domain, req.mode) && (!req.category_slug || r.category_slug === req.category_slug)
    );
    const visibleCodes = new Set(visible.map((r) => r.record_code));
    let edges: KBGraphEdge[] = this.links
      .filter((l) => visibleCodes.has(l.src_code) && visibleCodes.has(l.dst_code))
      .map((l) => ({ link_id: l.link_id, src_code: l.src_code, dst_code: l.dst_code, relation_type: l.relation_type, note: l.note }));
    if (req.center_code) {
      const center = this.resolveRecord(req.center_code)?.record_code ?? req.center_code.toUpperCase();
      edges = edges.filter((e) => e.src_code === center || e.dst_code === center);
    }
    const nodes: KBGraphNode[] = visible.map((r) => ({
      record_id: r.record_id,
      record_code: r.record_code,
      category_slug: r.category_slug,
      title: r.title,
      status: r.status,
      scope_domain: r.scope_domain,
    }));
    return { tenant_id: 'default', nodes, edges };
  }

  exportBundle(req: { category_slug?: string; status?: string; format?: 'json' | 'markdown'; include_deleted?: boolean; mode?: PersonaMode }): KBExportBundle {
    const recs = this.records.filter(
      (r) =>
        !isHidden(r.scope_domain, req.mode) &&
        (req.include_deleted || !r.deleted_at) &&
        (!req.category_slug || r.category_slug === req.category_slug) &&
        (!req.status || r.status === req.status)
    );
    return {
      schema_version: '1.0',
      tenant_id: 'default',
      format: req.format ?? 'json',
      exported_at: new Date().toISOString(),
      categories: structuredClone(this.categories),
      records: recs.map((r) => ({
        record: structuredClone(r),
        entries: structuredClone(this.entries.get(r.record_code) ?? []),
        outgoing_links: this.getRecord(r.record_code, req.mode).outgoing_links,
      })),
    };
  }

  importBundle(req: { categories?: unknown[]; items: unknown[]; on_conflict?: string; dry_run?: boolean }): KBImportResult {
    let created = 0;
    let updated = 0;
    let skipped = 0;
    const items = (req.items ?? []).map((raw, index) => {
      const obj = (raw ?? {}) as Record<string, unknown>;
      const code = typeof obj.record_code === 'string' ? obj.record_code.toUpperCase() : '';
      const existing = code ? this.resolveRecord(code) : undefined;
      if (existing) {
        if (req.on_conflict === 'update') {
          if (!req.dry_run) {
            this.updateRecord({
              record_code: existing.record_code,
              title: typeof obj.title === 'string' ? obj.title : existing.title,
              summary: typeof obj.summary === 'string' ? obj.summary : existing.summary,
              body_markdown: typeof obj.body_markdown === 'string' ? obj.body_markdown : existing.body_markdown,
            });
          }
          updated++;
          return { index, record_code: existing.record_code, action: 'updated' as const };
        }
        if (req.on_conflict !== 'new_code') {
          skipped++;
          return { index, record_code: existing.record_code, action: 'skipped' as const };
        }
      }
      const nextCode = code && !existing ? code : `NOTE-${String(this.categories.find((c) => c.slug === 'notes')?.next_seq ?? 99).padStart(4, '0')}`;
      if (!req.dry_run) {
        this.createRecord({
          category_slug: typeof obj.category_slug === 'string' ? obj.category_slug : 'notes',
          record_code: existing && req.on_conflict === 'new_code' ? undefined : code || undefined,
          title: typeof obj.title === 'string' && obj.title ? obj.title : '导入档案',
          summary: typeof obj.summary === 'string' ? obj.summary : '',
          body_markdown: typeof obj.body_markdown === 'string' ? obj.body_markdown : typeof obj.markdown_content === 'string' ? obj.markdown_content : '',
        });
      }
      created++;
      return { index, record_code: nextCode, action: 'created' as const };
    });
    return {
      tenant_id: 'default',
      dry_run: Boolean(req.dry_run),
      categories_upserted: req.categories?.length ?? 0,
      created,
      updated,
      skipped,
      failed: 0,
      items,
    };
  }
}
