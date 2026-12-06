import { VitaCoreMcpClient } from './mcpClient';
import type {
  DreamInspectResult,
  ForgetResult,
  GraphQueryResult,
  GraveyardEntry,
  InsightResult,
  KBAppendEntryResult,
  KBCategory,
  KBDeleteCategoryResult,
  KBDeleteRecordResult,
  KBEntryKind,
  KBExportBundle,
  KBFieldSchema,
  KBGraphResult,
  KBImportResult,
  KBLinkResult,
  KBListProposalsResult,
  KBProposalStatus,
  KBRecord,
  KBRecordDetail,
  KBRecordHistoryResult,
  KBRecordWriteResult,
  KBReviewProposalResult,
  KBSearchResult,
  KBTaxonomyResult,
  KBWritePolicy,
  McpResourceContent,
  McpToolCatalog,
  McpToolTestResult,
  MemoryBriefing,
  MemoryEditProposalResult,
  MemoryItem,
  PersonaContext,
  PersonaMode,
  PersonaOverview,
  PersonaRepoState,
  RecallPacket,
  ReflectSynthesisResult,
  RuntimeModeState,
  SavePersonaResult,
} from './types';
import type { Mote } from '../data/model';
import {
  SPECIMEN_DREAM,
  SPECIMEN_EDGES,
  SPECIMEN_GRAVEYARD,
  SPECIMEN_MENTAL_MODELS,
  SPECIMEN_MOTES,
  SPECIMEN_NODES,
} from '../data/specimen';
import { SpecimenAdminStore } from '../data/specimenAdmin';
import { SpecimenKBStore, type KBSearchReq } from '../data/specimenKB';
import { retention, strengthDays } from '../lib/forgetting';

export type SourceKind = 'live' | 'specimen';

export interface CoreSnapshot {
  motes: Mote[];
  graph: GraphQueryResult;
  graveyard: GraveyardEntry[];
  briefing: MemoryBriefing;
}

export interface RecordInsightInput {
  summary: string;
  disclosure_channel: 'explicit' | 'subconscious';
  scope_domain: string;
  thematic_scope?: string;
  session_id?: string;
  importance_score?: number;
  arousal_score?: number;
  subject_entity?: string;
  predicate?: string;
  object_value?: string;
  is_object_entity?: boolean;
  valid_from?: string;
  valid_to?: string;
}

export interface ProposeMemoryEditInput {
  target_table: string;
  target_id?: string;
  scope_domain?: string;
  proposed_change: unknown;
  reason: string;
}

export interface ForgetMemoryInput {
  memory_id?: string;
  claim?: string;
  session_id?: string;
  scope_domain?: string;
  reason?: string;
}

export interface VitaSource {
  kind: SourceKind;
  tenantId: string;
  health(): Promise<{ ok: boolean; latencyMs: number }>;
  persona(mode: PersonaMode): Promise<PersonaContext>;
  core(mode: PersonaMode): Promise<CoreSnapshot>;
  recall(query: string, mode: PersonaMode): Promise<RecallPacket>;
  graph(query: string, mode: PersonaMode, asOf?: string): Promise<GraphQueryResult>;
  deadEnds(query: string): Promise<GraveyardEntry[]>;
  dream(runId?: string): Promise<DreamInspectResult | null>;
  decideDream(runId: string, action: 'accept' | 'partial_accept' | 'reject', exclude: string[]): Promise<void>;
  triggerDream(from?: string, to?: string): Promise<string>;
  remember(summary: string, channel: 'explicit' | 'subconscious', scope: string): Promise<InsightResult>;
  rememberFull(input: RecordInsightInput): Promise<InsightResult>;
  proposeEdit(input: ProposeMemoryEditInput): Promise<MemoryEditProposalResult>;
  reflect(topic: string, mode: PersonaMode, scopes?: string[]): Promise<ReflectSynthesisResult>;
  forget(input: ForgetMemoryInput): Promise<ForgetResult>;
  readResource(uri: string): Promise<McpResourceContent>;

  // 知识档案库 (kb) — 18 MCP 工具
  kbListCategories(): Promise<KBTaxonomyResult>;
  kbUpsertCategory(input: {
    slug: string;
    code_prefix?: string;
    name: string;
    description?: string;
    field_schema?: KBFieldSchema[];
    agent_write_policy?: KBWritePolicy;
  }): Promise<KBCategory>;
  kbDeleteCategory(input: { slug: string; target_slug?: string; renumber?: boolean }): Promise<KBDeleteCategoryResult>;
  kbSearch(req: KBSearchReq): Promise<KBSearchResult>;
  kbGetRecord(code: string, mode: PersonaMode, opts?: { include_versions?: boolean }): Promise<KBRecordDetail>;
  kbCreateRecord(input: {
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
  }): Promise<KBRecordWriteResult>;
  kbUpdateRecord(input: {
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
  }): Promise<KBRecordWriteResult>;
  kbAppendEntry(input: { record_code: string; entry_kind: KBEntryKind; entry_text: string }): Promise<KBAppendEntryResult>;
  kbDeleteRecord(code: string, hardDelete?: boolean): Promise<KBDeleteRecordResult>;
  kbRestoreRecord(code: string): Promise<KBRecord>;
  kbListProposals(status?: KBProposalStatus | '', mode?: PersonaMode): Promise<KBListProposalsResult>;
  kbReviewProposal(proposalId: string, action: 'approve' | 'reject', reviewNote?: string): Promise<KBReviewProposalResult>;
  kbRecordHistory(code: string, mode: PersonaMode, fromVer?: number, toVer?: number): Promise<KBRecordHistoryResult>;
  kbRollbackRecord(code: string, targetVersion: number, reason?: string): Promise<KBRecordWriteResult>;
  kbManageLinks(input: {
    action: 'add' | 'remove';
    src_code: string;
    dst_code: string;
    relation_type?: string;
    note?: string;
  }): Promise<KBLinkResult>;
  kbLinkGraph(req: { center_code?: string; category_slug?: string; mode?: PersonaMode }): Promise<KBGraphResult>;
  kbExportBundle(req: {
    category_slug?: string;
    status?: string;
    format?: 'json' | 'markdown';
    include_deleted?: boolean;
    mode?: PersonaMode;
  }): Promise<KBExportBundle>;
  kbImportBundle(req: {
    categories?: unknown[];
    items: unknown[];
    on_conflict?: 'skip' | 'update' | 'new_code';
    dry_run?: boolean;
  }): Promise<KBImportResult>;

  // 人类管理员直连配置 (/admin/api/*，仅 PAVO_ADMIN_API_KEY)
  getPersonaOverview(): Promise<PersonaOverview>;
  getRuntimeMode(): Promise<RuntimeModeState>;
  setRuntimeMode(mode: string): Promise<RuntimeModeState>;
  getPersonaRepo(): Promise<PersonaRepoState>;
  savePersonaRepo(payload: {
    files: Record<string, string>;
    sync_from_disk?: boolean;
    git_commit: boolean;
    commit_message?: string;
  }): Promise<SavePersonaResult>;
  getMcpToolCatalog(): Promise<McpToolCatalog>;
  setMcpToolOverride(targetKey: string, description: string): Promise<McpToolCatalog>;
  resetMcpToolOverride(targetKey: string): Promise<McpToolCatalog>;
  callToolRaw(name: string, args: Record<string, unknown>): Promise<McpToolTestResult>;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const arr = <T,>(v: T[] | null | undefined): T[] => (Array.isArray(v) ? v : []);

/* ---------------------------------------------------------------- live -- */

export class LiveSource implements VitaSource {
  kind: SourceKind = 'live';
  readonly tenantId: string;
  constructor(private client: VitaCoreMcpClient, tenantId = '') {
    this.tenantId = tenantId.trim();
  }

  private get t(): string | undefined {
    return this.tenantId || undefined;
  }

  async health() {
    const h = await this.client.checkHealth({ timeoutMs: 4000 });
    return { ok: h.ok, latencyMs: h.latencyMs };
  }

  async persona(mode: PersonaMode) {
    const { result } = await this.client.callTool<PersonaContext>('get_persona_context', { mode });
    return result;
  }

  async core(mode: PersonaMode): Promise<CoreSnapshot> {
    const [b, g, d] = await Promise.allSettled([
      this.client.callTool<MemoryBriefing>('memory_briefing', { mode, tenant_id: this.t }),
      this.client.callTool<GraphQueryResult>('query_graph', { query_text: '我', mode, max_results: 40, tenant_id: this.t }),
      this.client.callTool<{ entries: GraveyardEntry[] | null }>('check_dead_ends', { query: '', max_results: 12, tenant_id: this.t }),
    ]);
    const briefing: MemoryBriefing =
      b.status === 'fulfilled'
        ? b.value.result
        : { tenant_id: this.t ?? 'default', active_scopes: [], key_facts: [], mental_models: [], dead_ends: [] };
    const graph: GraphQueryResult = g.status === 'fulfilled' ? g.value.result : { seed_entities: [], edges: [] };
    const graveyard = d.status === 'fulfilled' ? arr(d.value.result.entries) : arr(briefing.dead_ends);
    const motes: Mote[] = [
      ...arr(briefing.key_facts).map((f, i) => itemToMote(f, i)),
      ...arr(briefing.mental_models).map<Mote>((mm) => ({
        id: mm.model_page_id,
        kind: 'mental_model',
        text: mm.title,
        scope: mm.scope_domain,
        channel: 'explicit',
        ageDays: (Date.now() - Date.parse(mm.updated_at)) / 86_400_000 || 0,
        importance: 0.8,
        arousal: 0.2,
        recallCount: mm.evidence_count,
        contradictions: 0,
        pinned: mm.is_pinned_briefing,
      })),
    ];
    return { motes, graph, graveyard, briefing };
  }

  async recall(query: string, mode: PersonaMode) {
    const { result } = await this.client.callTool<RecallPacket>('recall_memory', {
      query,
      mode,
      include_graveyard: true,
      tenant_id: this.t,
    });
    return {
      ...result,
      explicit_facts: arr(result.explicit_facts),
      subconscious_hints: arr(result.subconscious_hints),
      graveyard_warnings: arr(result.graveyard_warnings),
      pinned_mental_models: arr(result.pinned_mental_models),
    };
  }

  async graph(query: string, mode: PersonaMode, asOf?: string) {
    const { result } = await this.client.callTool<GraphQueryResult>('query_graph', {
      query_text: query,
      mode,
      as_of: asOf,
      max_depth: 2,
      max_results: 60,
      tenant_id: this.t,
    });
    return { ...result, seed_entities: arr(result.seed_entities), edges: arr(result.edges) };
  }

  async deadEnds(query: string) {
    const { result } = await this.client.callTool<{ entries: GraveyardEntry[] | null }>('check_dead_ends', {
      query,
      max_results: 20,
      tenant_id: this.t,
    });
    return arr(result.entries);
  }

  async dream(runId?: string) {
    try {
      const { result } = await this.client.callTool<DreamInspectResult>('dream_inspect', {
        dream_run_id: runId?.trim() || undefined,
        tenant_id: this.t,
        include_human_diary: true,
      });
      return result?.run ? result : null;
    } catch {
      return null;
    }
  }

  async decideDream(runId: string, action: 'accept' | 'partial_accept' | 'reject', exclude: string[]) {
    await this.client.callTool('dream_decide', {
      dream_run_id: runId,
      tenant_id: this.t,
      action,
      exclude_proposal_ids: action === 'partial_accept' ? exclude : undefined,
    });
  }

  async triggerDream(from?: string, to?: string) {
    const { result } = await this.client.callTool<{ job_id: string }>('dream_trigger', {
      from: from?.trim() || undefined,
      to: to?.trim() || undefined,
      tenant_id: this.t,
    });
    return result.job_id;
  }

  async remember(summary: string, channel: 'explicit' | 'subconscious', scope: string) {
    return this.rememberFull({ summary, disclosure_channel: channel, scope_domain: scope });
  }

  async rememberFull(input: RecordInsightInput) {
    const { result } = await this.client.callTool<InsightResult>('record_insight', {
      ...input,
      valid_from: input.valid_from?.trim() || undefined,
      valid_to: input.valid_to?.trim() || undefined,
    });
    return result;
  }

  async proposeEdit(input: ProposeMemoryEditInput) {
    const { result } = await this.client.callTool<MemoryEditProposalResult>('propose_memory_edit', {
      ...input,
      tenant_id: this.t,
    });
    return result;
  }

  async reflect(topic: string, mode: PersonaMode, scopes?: string[]) {
    const { result } = await this.client.callTool<ReflectSynthesisResult>('reflect_synthesis', {
      topic,
      mode,
      scopes,
      tenant_id: this.t,
    });
    return result;
  }

  async forget(input: ForgetMemoryInput) {
    const { result } = await this.client.callTool<ForgetResult>('memory_forget', { ...input });
    return result;
  }

  async readResource(uri: string) {
    return this.client.readResource(uri);
  }

  async kbListCategories() {
    const { result } = await this.client.callTool<KBTaxonomyResult>('kb_list_categories', {
      tenant_id: this.t,
      tag_limit: 50,
    });
    return { ...result, categories: arr(result.categories), top_tags: arr(result.top_tags) };
  }

  async kbUpsertCategory(input: {
    slug: string;
    code_prefix?: string;
    name: string;
    description?: string;
    field_schema?: KBFieldSchema[];
    agent_write_policy?: KBWritePolicy;
  }) {
    const { result } = await this.client.callTool<KBCategory>('kb_upsert_category', {
      ...input,
      tenant_id: this.t,
    });
    return result;
  }

  async kbDeleteCategory(input: { slug: string; target_slug?: string; renumber?: boolean }) {
    const { result } = await this.client.callTool<KBDeleteCategoryResult>('kb_delete_category', {
      ...input,
      tenant_id: this.t,
    });
    return result;
  }

  async kbSearch(req: KBSearchReq) {
    const { result } = await this.client.callTool<KBSearchResult>('kb_search', {
      ...req,
      tenant_id: this.t,
    });
    return { ...result, items: arr(result.items) };
  }

  async kbGetRecord(code: string, mode: PersonaMode, opts?: { include_versions?: boolean }) {
    const { result } = await this.client.callTool<KBRecordDetail>('kb_get_record', {
      record_code: code,
      include_links: true,
      include_versions: opts?.include_versions ?? false,
      mode,
      tenant_id: this.t,
    });
    return {
      ...result,
      outgoing_links: arr(result.outgoing_links),
      incoming_links: arr(result.incoming_links),
      entries: arr(result.entries),
      versions: arr(result.versions),
    };
  }

  async kbCreateRecord(input: {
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
  }) {
    const { result } = await this.client.callTool<KBRecordWriteResult>('kb_create_record', {
      ...input,
      tenant_id: this.t,
    });
    return result;
  }

  async kbUpdateRecord(input: {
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
  }) {
    const { result } = await this.client.callTool<KBRecordWriteResult>(
      'kb_update_record',
      { ...input, tenant_id: this.t },
      { keepEmptyArgs: ['tags', 'summary'] }
    );
    return result;
  }

  async kbAppendEntry(input: { record_code: string; entry_kind: KBEntryKind; entry_text: string }) {
    const { result } = await this.client.callTool<KBAppendEntryResult>('kb_append_entry', {
      ...input,
      tenant_id: this.t,
    });
    return result;
  }

  async kbDeleteRecord(code: string, hardDelete = false) {
    const { result } = await this.client.callTool<KBDeleteRecordResult>('kb_delete_record', {
      record_code: code,
      hard_delete: hardDelete || undefined,
      tenant_id: this.t,
    });
    return result;
  }

  async kbRestoreRecord(code: string) {
    const { result } = await this.client.callTool<KBRecord>('kb_restore_record', {
      record_code: code,
      tenant_id: this.t,
    });
    return result;
  }

  async kbListProposals(status?: KBProposalStatus | '', mode?: PersonaMode) {
    const { result } = await this.client.callTool<KBListProposalsResult>('kb_list_proposals', {
      status: status || undefined,
      active_mode: mode,
      tenant_id: this.t,
    });
    return { ...result, proposals: arr(result.proposals) };
  }

  async kbReviewProposal(proposalId: string, action: 'approve' | 'reject', reviewNote?: string) {
    const { result } = await this.client.callTool<KBReviewProposalResult>('kb_review_proposal', {
      proposal_id: proposalId,
      action,
      review_note: reviewNote?.trim() || undefined,
      tenant_id: this.t,
    });
    return result;
  }

  async kbRecordHistory(code: string, mode: PersonaMode, fromVer?: number, toVer?: number) {
    const { result } = await this.client.callTool<KBRecordHistoryResult>('kb_record_history', {
      record_code: code,
      compare_from_version: fromVer,
      compare_to_version: toVer,
      mode,
      tenant_id: this.t,
    });
    return { ...result, versions: arr(result.versions) };
  }

  async kbRollbackRecord(code: string, targetVersion: number, reason?: string) {
    const { result } = await this.client.callTool<KBRecordWriteResult>('kb_rollback_record', {
      record_code: code,
      target_version: targetVersion,
      reason: reason?.trim() || undefined,
      tenant_id: this.t,
    });
    return result;
  }

  async kbManageLinks(input: {
    action: 'add' | 'remove';
    src_code: string;
    dst_code: string;
    relation_type?: string;
    note?: string;
  }) {
    const { result } = await this.client.callTool<KBLinkResult>('kb_manage_links', {
      ...input,
      tenant_id: this.t,
    });
    return result;
  }

  async kbLinkGraph(req: { center_code?: string; category_slug?: string; mode?: PersonaMode }) {
    const { result } = await this.client.callTool<KBGraphResult>('kb_link_graph', {
      center_code: req.center_code?.trim() || undefined,
      category_slug: req.category_slug?.trim() || undefined,
      active_mode: req.mode,
      tenant_id: this.t,
    });
    return { ...result, nodes: arr(result.nodes), edges: arr(result.edges) };
  }

  async kbExportBundle(req: {
    category_slug?: string;
    status?: string;
    format?: 'json' | 'markdown';
    include_deleted?: boolean;
    mode?: PersonaMode;
  }) {
    const { result } = await this.client.callTool<KBExportBundle>('kb_export_bundle', {
      category_slug: req.category_slug || undefined,
      status: req.status || undefined,
      format: req.format ?? 'json',
      include_deleted: req.include_deleted,
      active_mode: req.mode,
      tenant_id: this.t,
    });
    return result;
  }

  async kbImportBundle(req: {
    categories?: unknown[];
    items: unknown[];
    on_conflict?: 'skip' | 'update' | 'new_code';
    dry_run?: boolean;
  }) {
    const { result } = await this.client.callTool<KBImportResult>('kb_import_bundle', {
      ...req,
      tenant_id: this.t,
    });
    return result;
  }

  async getPersonaOverview() {
    return this.client.getPersonaOverview();
  }

  async getRuntimeMode() {
    return this.client.getRuntimeMode();
  }

  async setRuntimeMode(mode: string) {
    return this.client.setRuntimeMode(mode);
  }

  async getPersonaRepo() {
    return this.client.getPersonaRepo();
  }

  async savePersonaRepo(payload: {
    files: Record<string, string>;
    sync_from_disk?: boolean;
    git_commit: boolean;
    commit_message?: string;
  }) {
    return this.client.savePersonaRepo(payload);
  }

  async getMcpToolCatalog() {
    return this.client.getMcpToolCatalog();
  }

  async setMcpToolOverride(targetKey: string, description: string) {
    return this.client.setMcpToolOverride(targetKey, description);
  }

  async resetMcpToolOverride(targetKey: string) {
    return this.client.resetMcpToolOverride(targetKey);
  }

  async callToolRaw(name: string, args: Record<string, unknown>) {
    return this.client.callToolRaw(name, args);
  }
}

function itemToMote(f: MemoryItem, i: number): Mote {
  const score = Math.max(0, Math.min(1, f.score || 0.5));
  return {
    id: f.id || `live-${i}`,
    kind: (f.kind as Mote['kind']) || 'fact',
    text: f.content,
    scope: f.scope_domain,
    channel: f.disclosure_channel === 'subconscious' ? 'subconscious' : 'explicit',
    ageDays: (1 - score) * 60,
    importance: score,
    arousal: 0.3,
    recallCount: 1,
    contradictions: 0,
    pinned: false,
    estimated: true,
  };
}

/* ------------------------------------------------------------ specimen -- */

function tokenize(s: string) {
  const lower = s.toLowerCase();
  const words = lower.match(/[a-z0-9_.]+/g) ?? [];
  const han = (lower.match(/[\u4e00-\u9fff]/g) ?? []).join('');
  const bigrams: string[] = [];
  for (let i = 0; i < han.length - 1; i++) bigrams.push(han.slice(i, i + 2));
  return new Set([...words, ...bigrams, ...(han.length === 1 ? [han] : [])]);
}

function overlap(q: Set<string>, text: string) {
  if (q.size === 0) return 0;
  const t = tokenize(text);
  let hit = 0;
  q.forEach((w) => t.has(w) && hit++);
  return hit / q.size;
}

export class SpecimenSource implements VitaSource {
  kind: SourceKind = 'specimen';
  readonly tenantId = 'default';
  private kb = new SpecimenKBStore();
  private admin = new SpecimenAdminStore();

  private allowedFor(mode: PersonaMode) {
    const ov = this.admin.getPersonaOverview();
    const m = ov.modes.find((x) => x.id === mode) ?? ov.modes[0];
    const blocked = m?.blocked_domains ?? [];
    const iso = m?.isolation_policy;
    return (scope: string) => {
      if (iso === 'incognito' || blocked.includes('*')) return false;
      if (iso === 'work_isolated' && (scope === 'personal_life' || scope === 'diary')) return false;
      if (blocked.includes(scope)) return false;
      return true;
    };
  }

  async health() {
    await sleep(60);
    return { ok: true, latencyMs: 18 + Math.round(Math.random() * 30) };
  }

  async persona(mode: PersonaMode): Promise<PersonaContext> {
    const ov = this.admin.getPersonaOverview();
    const m = ov.modes.find((x) => x.id === mode) ?? ov.modes[0];
    return {
      persona_id: ov.persona_id,
      display_name: ov.display_name,
      playful_short_name: ov.playful_short_name ?? '',
      git_commit_sha: ov.git_commit_sha,
      canonical_hash: ov.canonical_hash,
      active_mode: m?.id ?? mode,
      mode_label: m?.label ?? mode,
      style_directive: m?.style_directive ?? '',
      allowed_domains: m?.allowed_domains ?? [],
      blocked_domains: m?.blocked_domains ?? [],
      tilde_allowed: m?.tilde_allowed ?? false,
      playful_self_allowed: m?.playful_self_allowed ?? false,
      static_shell: '## L0 人格\n（样本模式：连接 pavo 后显示真实编译壳）',
      immutable_rule_ids: ov.rules.map((r) => r.id),
      read_only_l0: true,
    };
  }

  async core(mode: PersonaMode): Promise<CoreSnapshot> {
    await sleep(120);
    const ov = this.admin.getPersonaOverview();
    const m = ov.modes.find((x) => x.id === mode) ?? ov.modes[0];
    const ok = this.allowedFor(mode);
    return {
      motes: SPECIMEN_MOTES,
      graph: { seed_entities: SPECIMEN_NODES, edges: SPECIMEN_EDGES.filter((e) => ok(e.scope_domain)) },
      graveyard: SPECIMEN_GRAVEYARD,
      briefing: {
        tenant_id: 'default',
        active_scopes: m?.allowed_domains ?? [],
        key_facts: [],
        mental_models: SPECIMEN_MENTAL_MODELS.filter((x) => ok(x.scope_domain)),
        dead_ends: SPECIMEN_GRAVEYARD,
      },
    };
  }

  async recall(query: string, mode: PersonaMode): Promise<RecallPacket> {
    const started = performance.now();
    await sleep(25 + Math.random() * 50);
    const ov = this.admin.getPersonaOverview();
    const m = ov.modes.find((x) => x.id === mode) ?? ov.modes[0];
    const isIncognito = m?.isolation_policy === 'incognito' || mode === 'incognito';
    const q = tokenize(query);
    const ok = this.allowedFor(mode);
    const omitted: Record<string, number> = {};
    const scored = SPECIMEN_MOTES.filter((x) => x.kind !== 'graveyard')
      .map((x) => {
        const r = retention(x.ageDays, strengthDays(x));
        const rel = overlap(q, x.text);
        return { x, r, score: rel * (0.55 + 0.45 * r) };
      })
      .filter((s) => s.score > 0.04)
      .sort((a, b) => b.score - a.score);
    const items: MemoryItem[] = [];
    for (const s of scored) {
      if (!ok(String(s.x.scope))) {
        omitted.scope_blocked = (omitted.scope_blocked ?? 0) + 1;
        continue;
      }
      if (s.r < 0.08 && !s.x.pinned) {
        omitted.archived = (omitted.archived ?? 0) + 1;
        continue;
      }
      items.push({
        id: s.x.id,
        kind: s.x.kind,
        content: s.x.text,
        scope_domain: String(s.x.scope),
        disclosure_channel: s.x.channel,
        mention_policy: s.x.channel === 'subconscious' ? 'silent_calibration' : 'may_mention',
        score: Math.min(0.99, s.score),
        token_estimate: Math.ceil(s.x.text.length * 0.9),
      });
    }
    const top = items.slice(0, 9);
    const graveyard: MemoryItem[] = SPECIMEN_GRAVEYARD.map((g) => ({
      g,
      s: overlap(q, `${g.title} ${g.trigger_condition} ${g.abandoned_approach} ${g.working_alternative}`),
    }))
      .filter((v) => v.s > 0.05)
      .slice(0, 2)
      .map((v) => ({
        id: v.g.rule_id,
        kind: 'graveyard',
        content: `${v.g.title} —— ${v.g.failure_reason}。改用：${v.g.working_alternative}`,
        scope_domain: 'work',
        disclosure_channel: 'explicit',
        mention_policy: 'warn',
        score: v.s,
        token_estimate: 60,
      }));
    if (items.length > top.length) omitted.budget = items.length - top.length;
    const explicit = top.filter((i) => i.disclosure_channel === 'explicit');
    const sub = top.filter((i) => i.disclosure_channel === 'subconscious');
    const included = [...top, ...graveyard].reduce((a, i) => a + i.token_estimate, 0);
    return {
      explicit_facts: mode === 'incognito' ? [] : explicit,
      subconscious_hints: mode === 'incognito' ? [] : sub,
      graveyard_warnings: isIncognito ? [] : graveyard,
      pinned_mental_models: SPECIMEN_MENTAL_MODELS.filter((x) => ok(x.scope_domain)).map((x) => x.title),
      included_tokens: isIncognito ? 0 : included,
      omitted_diagnostics: omitted,
      latency_ms: Math.round(performance.now() - started),
      degraded: false,
    };
  }

  async graph(query: string, mode: PersonaMode, asOf?: string): Promise<GraphQueryResult> {
    await sleep(80);
    const ok = this.allowedFor(mode);
    const t = asOf ? Date.parse(asOf) : Date.now();
    const q = query.trim();
    const edges = SPECIMEN_EDGES.filter((e) => ok(e.scope_domain))
      .filter((e) => {
        const from = Date.parse(e.valid_from);
        const to = e.valid_to ? Date.parse(e.valid_to) : Infinity;
        return from <= t && t < to;
      })
      .filter((e) => !q || q === '我' || `${e.src_name}${e.dst_name}${e.fact_sentence}`.includes(q));
    return { seed_entities: SPECIMEN_NODES, edges };
  }

  async deadEnds(query: string) {
    await sleep(70);
    const q = tokenize(query);
    if (q.size === 0) return SPECIMEN_GRAVEYARD;
    return SPECIMEN_GRAVEYARD.map((g) => ({
      ...g,
      similarity: overlap(q, `${g.title}${g.trigger_condition}${g.abandoned_approach}${g.failure_reason}`),
    }))
      .filter((g) => g.similarity > 0)
      .sort((a, b) => b.similarity - a.similarity);
  }

  async dream(runId?: string) {
    await sleep(100);
    if (runId && runId.trim() && runId.trim() !== SPECIMEN_DREAM.run.dream_run_id) {
      return null;
    }
    return SPECIMEN_DREAM;
  }

  async decideDream() {
    await sleep(300);
  }

  async triggerDream() {
    await sleep(300);
    return 'specimen-job';
  }

  async remember(): Promise<InsightResult> {
    await sleep(220);
    return { trust_state: 'candidate', blocked_by_tombstone: false, redacted_secrets: 0 };
  }

  async rememberFull(input: RecordInsightInput): Promise<InsightResult> {
    await sleep(220);
    return {
      episode_id: 'sp-ep-new',
      edge_id: input.subject_entity && input.predicate ? 'sp-edge-new' : undefined,
      trust_state: 'candidate',
      blocked_by_tombstone: false,
      redacted_secrets: 0,
    };
  }

  async proposeEdit(): Promise<MemoryEditProposalResult> {
    await sleep(220);
    return { proposal_id: 'sp-edit-1', status: 'pending', created_at: new Date().toISOString() };
  }

  async reflect(topic: string): Promise<ReflectSynthesisResult> {
    await sleep(260);
    return {
      topic,
      synthesized: `（样本反思）关于「${topic}」：多条证据指向同一个原则——热路径绝不阻塞，结论必须可回溯到原始对话。`,
      evidence_ids: ['sp-1', 'sp-3'],
      staged_proposal_id: 'sp-reflect-1',
    };
  }

  async forget(): Promise<ForgetResult> {
    await sleep(260);
    return {
      episodes_forgotten: 1,
      edges_rejected: 1,
      rules_quarantined: 0,
      turns_erased: 2,
      jobs_cancelled: 0,
      tombstone_id: 'sp-tomb-1',
      session_forgotten: true,
    };
  }

  async readResource(uri: string): Promise<McpResourceContent> {
    await sleep(60);
    if (uri === 'memory://dreams/latest-diary') {
      return { uri, mimeType: 'text/markdown', text: SPECIMEN_DREAM.narrative_diary ?? '' };
    }
    if (uri === 'memory://graveyard/active') {
      return {
        uri,
        mimeType: 'text/markdown',
        text: SPECIMEN_GRAVEYARD.map((g) => `## ${g.rule_id} ${g.title}\n- 走不通：${g.abandoned_approach}\n- 改走：${g.working_alternative}`).join('\n\n'),
      };
    }
    if (uri.startsWith('memory://mental-models/')) {
      const slug = uri.slice('memory://mental-models/'.length);
      const mm = SPECIMEN_MENTAL_MODELS.find((m) => m.topic_slug === slug);
      if (!mm) throw new Error(`样本心智模型 ${slug} 不存在`);
      return { uri, mimeType: 'text/markdown', text: `# ${mm.title}\n\n${mm.markdown_content}` };
    }
    if (uri === 'kb://categories') {
      return { uri, mimeType: 'application/json', text: JSON.stringify(this.kb.listTaxonomy(), null, 2) };
    }
    if (uri.startsWith('kb://records/')) {
      const code = uri.slice('kb://records/'.length);
      const detail = this.kb.getRecord(code, 'casual_chat');
      return { uri, mimeType: 'text/markdown', text: `# ${detail.record.record_code} ${detail.record.title}\n\n${detail.record.body_markdown ?? ''}` };
    }
    return { uri, mimeType: 'text/plain', text: `（样本资源 ${uri}：连接真实 pavo 后可读取实时内容）` };
  }

  async kbListCategories() {
    await sleep(60);
    return this.kb.listTaxonomy();
  }
  async kbUpsertCategory(input: Parameters<VitaSource['kbUpsertCategory']>[0]) {
    await sleep(80);
    return this.kb.upsertCategory(input);
  }
  async kbDeleteCategory(input: Parameters<VitaSource['kbDeleteCategory']>[0]) {
    await sleep(80);
    return this.kb.deleteCategory(input);
  }
  async kbSearch(req: KBSearchReq) {
    await sleep(50);
    return this.kb.search(req);
  }
  async kbGetRecord(code: string, mode: PersonaMode, opts?: { include_versions?: boolean }) {
    await sleep(50);
    return this.kb.getRecord(code, mode, opts?.include_versions);
  }
  async kbCreateRecord(input: Parameters<VitaSource['kbCreateRecord']>[0]) {
    await sleep(80);
    return this.kb.createRecord(input);
  }
  async kbUpdateRecord(input: Parameters<VitaSource['kbUpdateRecord']>[0]) {
    await sleep(80);
    return this.kb.updateRecord(input);
  }
  async kbAppendEntry(input: Parameters<VitaSource['kbAppendEntry']>[0]) {
    await sleep(60);
    return this.kb.appendEntry(input);
  }
  async kbDeleteRecord(code: string, hardDelete = false) {
    await sleep(60);
    return this.kb.deleteRecord(code, hardDelete);
  }
  async kbRestoreRecord(code: string) {
    await sleep(60);
    return this.kb.restoreRecord(code);
  }
  async kbListProposals(status?: KBProposalStatus | '', mode?: PersonaMode) {
    await sleep(60);
    return this.kb.listProposals(status, mode);
  }
  async kbReviewProposal(proposalId: string, action: 'approve' | 'reject', reviewNote?: string) {
    await sleep(80);
    return this.kb.reviewProposal(proposalId, action, reviewNote);
  }
  async kbRecordHistory(code: string, mode: PersonaMode, fromVer?: number, toVer?: number) {
    await sleep(50);
    return this.kb.history(code, mode, fromVer, toVer);
  }
  async kbRollbackRecord(code: string, targetVersion: number, reason?: string) {
    await sleep(80);
    return this.kb.rollback(code, targetVersion, reason);
  }
  async kbManageLinks(input: Parameters<VitaSource['kbManageLinks']>[0]) {
    await sleep(60);
    return this.kb.manageLinks(input);
  }
  async kbLinkGraph(req: Parameters<VitaSource['kbLinkGraph']>[0]) {
    await sleep(60);
    return this.kb.linkGraph(req);
  }
  async kbExportBundle(req: Parameters<VitaSource['kbExportBundle']>[0]) {
    await sleep(60);
    return this.kb.exportBundle(req);
  }
  async kbImportBundle(req: Parameters<VitaSource['kbImportBundle']>[0]) {
    await sleep(80);
    return this.kb.importBundle(req);
  }

  async getPersonaOverview() {
    await sleep(40);
    return this.admin.getPersonaOverview();
  }

  async getRuntimeMode() {
    await sleep(40);
    return this.admin.getRuntimeMode();
  }

  async setRuntimeMode(mode: string) {
    await sleep(60);
    return this.admin.setRuntimeMode(mode);
  }

  async getPersonaRepo() {
    await sleep(60);
    return this.admin.getPersonaRepo();
  }

  async savePersonaRepo(payload: Parameters<VitaSource['savePersonaRepo']>[0]) {
    await sleep(100);
    return this.admin.savePersonaRepo(payload);
  }

  async getMcpToolCatalog() {
    await sleep(60);
    return this.admin.getMcpToolCatalog();
  }

  async setMcpToolOverride(targetKey: string, description: string) {
    await sleep(80);
    return this.admin.setMcpToolOverride(targetKey, description);
  }

  async resetMcpToolOverride(targetKey: string) {
    await sleep(80);
    return this.admin.resetMcpToolOverride(targetKey);
  }

  async callToolRaw(name: string, args: Record<string, unknown>): Promise<McpToolTestResult> {
    const started = performance.now();
    const ov = this.admin.getPersonaOverview();
    const mode = typeof args.mode === 'string' && args.mode.trim() ? args.mode.trim() : ov.active_default_mode || 'casual_chat';
    let structured: unknown;
    let summary = '';
    switch (name) {
      case 'get_persona_context':
        structured = await this.persona(mode);
        summary = `Persona ${ov.display_name} (${mode})`;
        break;
      case 'bootstrap_session': {
        const p = await this.persona(mode);
        const coreSnap = await this.core(mode);
        structured = { persona: p, briefing: coreSnap.briefing };
        summary = `Bootstrapped session in mode ${mode}`;
        break;
      }
      case 'recall_memory':
        structured = await this.recall(String(args.query ?? 'PostgreSQL 存储'), mode);
        summary = 'Recall completed (specimen simulation)';
        break;
      case 'memory_briefing':
        structured = (await this.core(mode)).briefing;
        summary = `Briefing for mode ${mode}`;
        break;
      case 'query_graph':
        structured = await this.graph(String(args.query_text ?? '我'), mode, typeof args.as_of === 'string' ? args.as_of : undefined);
        summary = 'Graph query completed (specimen simulation)';
        break;
      case 'check_dead_ends':
        structured = { entries: await this.deadEnds(String(args.query ?? '')) };
        summary = 'Dead ends checked (specimen simulation)';
        break;
      case 'dream_inspect':
        structured = await this.dream(typeof args.dream_run_id === 'string' ? args.dream_run_id : undefined);
        summary = 'Dream run inspected (specimen simulation)';
        break;
      case 'kb_list_categories':
        structured = await this.kbListCategories();
        summary = 'Listed KB categories (specimen simulation)';
        break;
      case 'kb_search':
        structured = await this.kbSearch({
          query: typeof args.query === 'string' ? args.query : '',
          category_slug: typeof args.category_slug === 'string' ? args.category_slug : undefined,
          mode,
        });
        summary = 'KB search completed (specimen simulation)';
        break;
      case 'kb_get_record':
        structured = await this.kbGetRecord(String(args.record_code ?? 'TECH-0001'), mode);
        summary = 'Loaded KB record (specimen simulation)';
        break;
      case 'kb_list_proposals':
        structured = await this.kbListProposals(
          typeof args.status === 'string' ? (args.status as KBProposalStatus) : 'pending',
          mode
        );
        summary = 'Listed KB proposals (specimen simulation)';
        break;
      case 'kb_link_graph':
        structured = await this.kbLinkGraph({
          center_code: typeof args.center_code === 'string' ? args.center_code : undefined,
          category_slug: typeof args.category_slug === 'string' ? args.category_slug : undefined,
          mode,
        });
        summary = 'Loaded KB link graph (specimen simulation)';
        break;
      default:
        structured = {
          specimen_simulation: true,
          tool: name,
          received_arguments: args,
          note: '样本模式未连接到真实 PostgreSQL 18，请在右上角「连接 pavo」后对该工具执行真实 MCP 调用。',
        };
        summary = `样本模式：已模拟回显 ${name} 参数；连接真实 pavo 后可实测完整执行结果。`;
    }
    const durationMs = Math.max(1, Math.round(performance.now() - started));
    const jsonText = JSON.stringify(structured, null, 2);
    return {
      toolName: name,
      mode: 'specimen',
      durationMs,
      isError: false,
      content: [
        { type: 'text', text: summary },
        { type: 'text', text: jsonText },
      ],
      structuredContent: structured,
      rawEnvelope: {
        content: [
          { type: 'text', text: summary },
          { type: 'text', text: jsonText },
        ],
        structuredContent: structured,
      },
    };
  }
}

export const SPECIMEN_TIMELINE = SPECIMEN_EDGES;
