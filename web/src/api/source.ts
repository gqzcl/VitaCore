import { VitaCoreMcpClient } from './mcpClient';
import {
  McpClientError,
  type AdminMemoriesSnapshot,
  type AdminMemoryCounts,
  type DreamInspectResult,
  type ForgetResult,
  type GraphQueryResult,
  type GraveyardEntry,
  type InsightResult,
  type KBAppendEntryResult,
  type KBCategory,
  type KBDeleteCategoryResult,
  type KBDeleteRecordResult,
  type KBEntryKind,
  type KBExportBundle,
  type KBFieldSchema,
  type KBGraphResult,
  type KBImportResult,
  type KBLinkResult,
  type KBListProposalsResult,
  type KBProposalStatus,
  type KBRecord,
  type KBRecordDetail,
  type KBRecordHistoryResult,
  type KBRecordWriteResult,
  type KBReviewProposalResult,
  type KBSearchResult,
  type KBTaxonomyResult,
  type KBWritePolicy,
  type MaskLessonReviewRequest,
  type MaskLessonReviewResponse,
  type MaskLessonsResponse,
  type MasksConfig,
  type McpResourceContent,
  type McpToolCatalog,
  type McpToolTestResult,
  type MemoryBriefing,
  type MemoryEditProposalRecord,
  type MemoryEditProposalResult,
  type MemoryEpisodeRecord,
  type MemoryItem,
  type MemoryUpdateResult,
  type PersonaContext,
  type PersonaMode,
  type PersonaOverview,
  type PersonaRepoState,
  type RecallOptions,
  type RecallPacket,
  type ReflectionOptions,
  type ReflectSynthesisResult,
  type RuntimeModeState,
  type SavePersonaResult,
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
import { normalizeMaskLessonsResponse, normalizeMasksConfig } from '../lib/masks';
import { lifeState, retention, strengthDays, type LifeState } from '../lib/forgetting';

export type SourceKind = 'live' | 'specimen';

export const ANONYMOUS_MOTE_TEXT = '潜意识线索（匿名点，不展示正文）';
export const EXPLICIT_ASK_ONLY_MOTE_TEXT = '需明确询问的记忆（不直接展示正文）';

const CORE_EPISODE_FETCH_LIMIT = 80;
const WORK_BLOCKED_SCOPES = new Set(['personal_life', 'diary']);
const VALID_EPISODE_TRUST_STATES = new Set(['verified', 'corroborated']);

export interface CoreSnapshot {
  motes: Mote[];
  graph: GraphQueryResult;
  graveyard: GraveyardEntry[];
  briefing: MemoryBriefing;
  mode?: PersonaMode;
  briefingError?: string;
  adminCounts?: AdminMemoryCounts | null;
  adminRestricted?: boolean;
  adminError?: string;
}

export interface CoreTideSummary {
  census: Record<LifeState, number>;
  visibleCount: number;
  ruleCount: number;
}

export interface CoreEmptyNotice {
  tone: 'empty' | 'muted' | 'error';
  title: string;
  detail: string;
  canRetry?: boolean;
  canOpenStream?: boolean;
}

export interface CoreEmptyStateInput {
  sourceKind: SourceKind;
  core: CoreSnapshot | null;
  mode: PersonaMode;
  visibleCount: number;
  isIncognito: boolean;
  isWorkIsolated: boolean;
  memCounts: AdminMemoryCounts | null;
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
  recall(query: string, mode: PersonaMode, options?: RecallOptions): Promise<RecallPacket>;
  graph(query: string, mode: PersonaMode, asOf?: string): Promise<GraphQueryResult>;
  deadEnds(query: string): Promise<GraveyardEntry[]>;
  dream(runId?: string): Promise<DreamInspectResult | null>;
  decideDream(runId: string, action: 'accept' | 'partial_accept' | 'reject', exclude: string[]): Promise<void>;
  triggerDream(from?: string, to?: string): Promise<string>;
  remember(summary: string, channel: 'explicit' | 'subconscious', scope: string): Promise<InsightResult>;
  rememberFull(input: RecordInsightInput): Promise<InsightResult>;
  proposeEdit(input: ProposeMemoryEditInput): Promise<MemoryEditProposalResult>;
  reflect(topic: string, mode: PersonaMode, options?: ReflectionOptions): Promise<ReflectSynthesisResult>;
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
  oauthOwner?(change?: {username: string; password: string} | null): Promise<{username: string; issuer: string}>;
  getMcpToolCatalog(): Promise<McpToolCatalog>;
  setMcpToolOverride(targetKey: string, description: string): Promise<McpToolCatalog>;
  resetMcpToolOverride(targetKey: string): Promise<McpToolCatalog>;
  getMasks(): Promise<MasksConfig>;
  saveMasks(payload: MasksConfig): Promise<MasksConfig>;
  getMaskLessons(): Promise<MaskLessonsResponse>;
  reviewMaskLesson(payload: MaskLessonReviewRequest): Promise<MaskLessonReviewResponse>;
  callToolRaw(name: string, args: Record<string, unknown>): Promise<McpToolTestResult>;

  // 记忆流水与待审队列 (/admin/api/memories*)
  adminMemories(filter?: {
    scope?: string;
    channel?: string;
    trust_state?: string;
    q?: string;
    limit?: number;
    include_quarantined?: boolean;
  }): Promise<AdminMemoriesSnapshot>;
  adminUpdateEpisode(payload: {
    episode_id: string;
    action?: 'update' | 'approve' | 'reject';
    summary_text?: string;
    scope_domain?: string;
    disclosure_channel?: string;
    importance_score?: number;
    arousal_score?: number;
    is_pinned?: boolean;
    reason?: string;
    create_tombstone?: boolean;
  }): Promise<MemoryEpisodeRecord>;
  adminDeleteEpisode(episodeId: string, tombstone: boolean, reason?: string): Promise<ForgetResult>;
  adminUpdateEdge(payload: {
    edge_id: string;
    action: 'approve' | 'reject' | 'update';
    allow_untrusted_bypass?: boolean;
    reason?: string;
    fact_sentence?: string;
    object_value?: string;
    is_object_entity?: boolean;
    scope_domain?: string;
  }): Promise<MemoryUpdateResult | Record<string, unknown>>;
  adminReviewProposal(proposalId: string, action: 'approve' | 'reject'): Promise<MemoryEditProposalRecord>;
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
    const resource = await this.client.readResource(`persona://l0/${encodeURIComponent(mode)}`);
    return JSON.parse(resource.text) as PersonaContext;
  }

  async core(mode: PersonaMode): Promise<CoreSnapshot> {
    const [b, g, d] = await Promise.allSettled([
      this.client.callTool<MemoryBriefing>('memory_briefing', { mode, tenant_id: this.t }),
      this.client.callTool<GraphQueryResult>('query_graph', { query_text: '我', mode, max_results: 40, tenant_id: this.t }),
      this.client.callTool<{ entries: GraveyardEntry[] | null }>('check_dead_ends', { query: '', max_results: 12, tenant_id: this.t }),
    ]);
    const graph: GraphQueryResult =
      g.status === 'fulfilled'
        ? { ...g.value.result, seed_entities: arr(g.value.result.seed_entities), edges: arr(g.value.result.edges) }
        : { seed_entities: [], edges: [] };
    if (b.status !== 'fulfilled') {
      const briefing: MemoryBriefing = {
        tenant_id: this.t ?? 'default',
        active_scopes: [],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      };
      const graveyard = d.status === 'fulfilled' ? arr(d.value.result.entries) : [];
      const briefingError = b.reason instanceof Error ? b.reason.message : String(b.reason || '记忆简报读取失败');
      return { motes: [], graph, graveyard, briefing, mode, briefingError };
    }

    const briefing = b.value.result;
    const graveyard = d.status === 'fulfilled' ? arr(d.value.result.entries) : arr(briefing.dead_ends);
    const effectiveScopes = resolveCoreEpisodeScopes(mode, briefing.active_scopes);
    const allowedSet = new Set(effectiveScopes);
    const seenIds = new Set<string>();
    const motes: Mote[] = [];

    if (allowedSet.size > 0) {
      arr(briefing.key_facts).forEach((f, i) => {
        if (!allowedSet.has(normalizeScope(f.scope_domain))) return;
        const mote = itemToMote(f, i);
        if (!mote || seenIds.has(mote.id)) return;
        seenIds.add(mote.id);
        motes.push(mote);
      });
      arr(briefing.mental_models).forEach((mm) => {
        if (!allowedSet.has(normalizeScope(mm.scope_domain)) || seenIds.has(mm.model_page_id)) return;
        seenIds.add(mm.model_page_id);
        const updatedTs = Date.parse(mm.updated_at);
        motes.push({
          id: mm.model_page_id,
          kind: 'mental_model',
          text: mm.title,
          scope: mm.scope_domain,
          channel: 'explicit',
          ageDays: Number.isFinite(updatedTs) ? Math.max(0, (Date.now() - updatedTs) / 86_400_000) : 0,
          importance: 0.8,
          arousal: 0.2,
          recallCount: mm.evidence_count,
          contradictions: 0,
          pinned: mm.is_pinned_briefing,
        });
      });
    }

    let adminCounts: AdminMemoryCounts | null | undefined;
    let adminRestricted = false;
    let adminError: string | undefined;

    if (effectiveScopes.length > 0) {
      try {
        const snap = await this.adminMemories({
          scope: effectiveScopes.length === 1 ? effectiveScopes[0] : undefined,
          limit: CORE_EPISODE_FETCH_LIMIT,
          include_quarantined: false,
        });
        adminCounts = snap.counts;
        for (const mote of selectVisibleEpisodeMotes(arr(snap.episodes), mode, effectiveScopes)) {
          if (seenIds.has(mote.id)) continue;
          seenIds.add(mote.id);
          motes.push(mote);
        }
      } catch (err) {
        if (err instanceof McpClientError && (err.kind === 'unauthorized' || err.kind === 'forbidden')) {
          adminRestricted = true;
          adminCounts = null;
        } else {
          adminError = err instanceof Error ? err.message : String(err || '情景记忆读取失败');
        }
      }
    }

    return {
      motes,
      graph,
      graveyard,
      briefing,
      mode,
      adminCounts,
      ...(adminRestricted ? { adminRestricted } : {}),
      ...(adminError ? { adminError } : {}),
    };
  }

  async recall(query: string, mode: PersonaMode, options: RecallOptions = {}) {
    const { result } = await this.client.callTool<RecallPacket>('recall_memory', {
      ...options,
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

  async reflect(topic: string, mode: PersonaMode, options: ReflectionOptions = {}) {
    const { result } = await this.client.callTool<ReflectSynthesisResult>('reflect_synthesis', {
      topic,
      mode,
      scopes: options.scopes,
      time_window: options.time_window,
      read_only: options.read_only ?? true,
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
    return this.client.getRuntimeMode(undefined, this.t);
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

  oauthOwner(change?: {username: string; password: string} | null) {
    return this.client.oauthOwner(change);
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

  async getMasks() {
    return normalizeMasksConfig(await this.client.getMasks());
  }

  async saveMasks(payload: MasksConfig) {
    return normalizeMasksConfig(await this.client.saveMasks(payload));
  }

  async getMaskLessons() {
    return normalizeMaskLessonsResponse(await this.client.getMaskLessons());
  }

  async reviewMaskLesson(payload: MaskLessonReviewRequest) {
    return this.client.reviewMaskLesson(payload);
  }

  async callToolRaw(name: string, args: Record<string, unknown>) {
    return this.client.callToolRaw(name, args);
  }

  async adminMemories(
    filter: {
      scope?: string;
      channel?: string;
      trust_state?: string;
      q?: string;
      limit?: number;
      include_quarantined?: boolean;
    } = {}
  ) {
    const snap = await this.client.getAdminMemories({ ...filter, tenant_id: this.t });
    return {
      ...snap,
      episodes: snap.episodes ?? [],
      edges: snap.edges ?? [],
      candidate_facts: snap.candidate_facts ?? [],
      candidate_episodes: snap.candidate_episodes ?? [],
      edit_proposals: snap.edit_proposals ?? [],
    };
  }

  async adminUpdateEpisode(payload: Parameters<VitaSource['adminUpdateEpisode']>[0]) {
    return this.client.updateAdminEpisode({ ...payload, tenant_id: this.t });
  }

  async adminDeleteEpisode(episodeId: string, tombstone: boolean, reason?: string) {
    return this.client.deleteAdminEpisode(episodeId, tombstone, this.t, reason);
  }

  async adminUpdateEdge(payload: Parameters<VitaSource['adminUpdateEdge']>[0]) {
    return this.client.updateAdminEdge({ ...payload, tenant_id: this.t });
  }

  async adminReviewProposal(proposalId: string, action: 'approve' | 'reject') {
    return this.client.reviewAdminProposal({ tenant_id: this.t, proposal_id: proposalId, action });
  }
}

function normalizeScope(scope: string | null | undefined): string {
  return (scope ?? '').trim().toLowerCase();
}

function normalizeScopes(scopes: readonly string[] | null | undefined): string[] {
  if (!Array.isArray(scopes)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of scopes) {
    const s = normalizeScope(raw);
    if (!s || seen.has(s)) continue;
    seen.add(s);
    out.push(s);
  }
  return out;
}

function isIncognitoMode(mode: PersonaMode): boolean {
  return mode.trim().toLowerCase() === 'incognito';
}

function isWorkMode(mode: PersonaMode): boolean {
  const m = mode.trim().toLowerCase();
  return m === 'work' || m.startsWith('work_');
}

export function resolveCoreEpisodeScopes(
  mode: PersonaMode,
  activeScopes: readonly string[] | null | undefined
): string[] {
  if (isIncognitoMode(mode)) return [];
  const scopes = normalizeScopes(activeScopes);
  if (scopes.length === 0) return [];
  if (isWorkMode(mode)) {
    return scopes.filter((s) => !WORK_BLOCKED_SCOPES.has(s));
  }
  return scopes;
}

function sanitizeMoteContent(
  content: string,
  channelRaw: string | null | undefined,
  policyRaw: string | null | undefined
): { channel: 'explicit' | 'subconscious'; text: string } | null {
  const policy = (policyRaw ?? '').trim().toLowerCase();
  const channel = (channelRaw ?? '').trim().toLowerCase();
  if (policy === 'do_not_mention') return null;
  if (policy === 'implicit_only' || channel === 'subconscious') {
    return { channel: 'subconscious', text: ANONYMOUS_MOTE_TEXT };
  }
  if (policy === 'explicit_ask_only') {
    return { channel: 'explicit', text: EXPLICIT_ASK_ONLY_MOTE_TEXT };
  }
  const text = content.trim();
  if (!text) return null;
  return { channel: 'explicit', text };
}

function clamp01(value: number | undefined, fallback: number): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.min(1, value)) : fallback;
}

export function episodeToMote(ep: MemoryEpisodeRecord, nowMs = Date.now()): Mote | null {
  if (!ep.episode_id) return null;
  const safe = sanitizeMoteContent(ep.summary_text ?? '', ep.disclosure_channel, ep.mention_policy);
  if (!safe) return null;
  const ts = Date.parse(ep.occurred_at || ep.created_at || '');
  const ageDays = Number.isFinite(ts) ? Math.max(0, (nowMs - ts) / 86_400_000) : 0;
  return {
    id: ep.episode_id,
    kind: 'episode',
    text: safe.text,
    scope: normalizeScope(ep.scope_domain) || 'general',
    channel: safe.channel,
    ageDays,
    importance: clamp01(ep.importance_score, 0.5),
    arousal: clamp01(ep.arousal_score, 0.2),
    recallCount: typeof ep.recall_count === 'number' && Number.isFinite(ep.recall_count) ? Math.max(0, ep.recall_count) : 0,
    contradictions:
      typeof ep.contradiction_cnt === 'number' && Number.isFinite(ep.contradiction_cnt)
        ? Math.max(0, ep.contradiction_cnt)
        : 0,
    pinned: Boolean(ep.is_pinned),
    estimated: false,
  };
}

export function selectVisibleEpisodeMotes(
  episodes: readonly MemoryEpisodeRecord[],
  mode: PersonaMode,
  activeScopes: readonly string[] | null | undefined,
  nowMs = Date.now()
): Mote[] {
  const allowed = new Set(resolveCoreEpisodeScopes(mode, activeScopes));
  if (allowed.size === 0) return [];
  const out: Mote[] = [];
  const seen = new Set<string>();
  for (const ep of episodes) {
    if (!ep || !ep.episode_id || seen.has(ep.episode_id)) continue;
    const trust = (ep.trust_state ?? '').trim().toLowerCase();
    const lifecycle = (ep.lifecycle_state ?? '').trim().toLowerCase();
    const scope = normalizeScope(ep.scope_domain);
    if (!VALID_EPISODE_TRUST_STATES.has(trust)) continue;
    if (lifecycle !== 'active') continue;
    if (!allowed.has(scope)) continue;
    const mote = episodeToMote(ep, nowMs);
    if (!mote) continue;
    seen.add(ep.episode_id);
    out.push(mote);
  }
  return out;
}

export function summarizeCoreTide(motes: readonly Mote[], blocked: readonly string[] = []): CoreTideSummary {
  const census: Record<LifeState, number> = { active: 0, deprioritised: 0, archived: 0, pinned: 0 };
  const blockedSet = new Set(blocked.map((s) => normalizeScope(s)));
  const blockAll = blockedSet.has('*');
  let ruleCount = 0;
  for (const m of motes) {
    if (m.kind === 'rule') {
      ruleCount++;
      continue;
    }
    if (blockAll || blockedSet.has(normalizeScope(String(m.scope)))) continue;
    census[lifeState(retention(m.ageDays, strengthDays(m)), m.pinned)]++;
  }
  const visibleCount = census.pinned + census.active + census.deprioritised + census.archived;
  return { census, visibleCount, ruleCount };
}

export function describeCoreEmptyState(input: CoreEmptyStateInput): CoreEmptyNotice | null {
  const { sourceKind, core, mode, visibleCount, isIncognito, isWorkIsolated, memCounts } = input;
  if (!core || (core.mode && core.mode !== mode)) return null;
  if (core.briefingError) {
    return {
      tone: 'error',
      title: '记忆核心读取失败',
      detail: `${core.briefingError}（未做跨范围兜底，请检查服务连接后重试）`,
      canRetry: true,
    };
  }
  if (isIncognito) {
    return {
      tone: 'muted',
      title: '无痕隐私模式',
      detail: '零召回、零落盘，当前会话不展示也不记录任何记忆。',
    };
  }
  if (visibleCount > 0) return null;

  const totalStored = memCounts ? memCounts.episodes_total + memCounts.edges_total : null;
  const pendingTotal = memCounts
    ? memCounts.pending_edges + memCounts.pending_episodes + memCounts.pending_proposals
    : 0;

  if (sourceKind === 'live' && core.adminError) {
    return {
      tone: 'error',
      title: '情景记忆加载失败',
      detail: `精简简报暂无可见事实，且近期 L2 情景读取失败：${core.adminError}`,
      canRetry: true,
    };
  }
  if (sourceKind === 'live' && isWorkIsolated) {
    return {
      tone: 'muted',
      title: '当前工作范围暂无可展示记忆',
      detail:
        totalStored !== null && totalStored > 0
          ? '个人生活域已硬性屏蔽，其他域或非活跃记录不会跨范围展示。'
          : '工作隔离态已屏蔽个人生活域；后续工作与项目记忆会沉淀到这里。',
      canOpenStream: Boolean(totalStored && totalStored > 0),
    };
  }
  if (sourceKind === 'live' && normalizeScopes(core.briefing.active_scopes).length === 0) {
    return {
      tone: 'muted',
      title: '当前情境未开放任何记忆域',
      detail: '激活作用域为空，未做跨范围兜底展示。',
    };
  }
  if (sourceKind === 'live' && (core.adminRestricted || totalStored === null)) {
    return {
      tone: 'muted',
      title: '当前简报暂无已确认事实或心智模型',
      detail: '非管理员视图仅展示精简简报；完整 L2 情景记录需管理员凭据，或前往「回忆」按主题检索。',
    };
  }
  if (totalStored !== null && totalStored > 0) {
    return {
      tone: 'muted',
      title: '当前视野暂无活跃记忆',
      detail:
        pendingTotal > 0
          ? `全库共存量 ${totalStored} 条（含 ${pendingTotal} 条待审），当前情境范围内暂无已生效的活跃记忆。`
          : `全库共存量 ${totalStored} 条，可能处于退潮/沉底、隔离或当前情境未开放的域，可前往「记忆流水」查看。`,
      canOpenStream: true,
    };
  }
  return {
    tone: 'empty',
    title: '她还没有记忆。',
    detail: '通过代理网关或 MCP 和她聊几句，Worker 会把对话异步沉淀到这里。',
  };
}

function itemToMote(f: MemoryItem, i: number): Mote | null {
  const safe = sanitizeMoteContent(f.content ?? '', f.disclosure_channel, f.mention_policy);
  if (!safe) return null;
  const score = Math.max(0, Math.min(1, f.score || 0.5));
  return {
    id: f.id || `live-${i}`,
    kind: (f.kind as Mote['kind']) || 'fact',
    text: safe.text,
    scope: normalizeScope(f.scope_domain) || 'general',
    channel: safe.channel,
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
  private spEpisodes: MemoryEpisodeRecord[] = SPECIMEN_MOTES.filter((m) => m.kind !== 'rule').map((m, idx) => ({
    episode_id: m.id,
    scope_domain: m.scope,
    thematic_scope: 'conversation',
    summary_text: m.text,
    source_session_id: `specimen-s${idx + 1}`,
    occurred_at: new Date(Date.now() - m.ageDays * 86_400_000).toISOString(),
    source_trust_tier: idx === 0 ? 'user_explicit' : 'assistant_derived',
    trust_state: 'verified',
    lifecycle_state: 'active',
    disclosure_channel: m.channel,
    mention_policy: 'proactive_ok',
    importance_score: m.importance,
    arousal_score: m.arousal,
    recall_count: m.recallCount,
    contradiction_cnt: m.contradictions,
    is_pinned: Boolean(m.pinned),
    created_at: new Date(Date.now() - m.ageDays * 86_400_000).toISOString(),
  }));
  private spCandidateEpisodes: MemoryEpisodeRecord[] = [
    {
      episode_id: 'sp-cand-ep-1',
      scope_domain: 'personal_life',
      thematic_scope: 'conversation',
      summary_text: '用户提到外部插件网页里建议下周换用浅焙豆，待确认是否采纳。',
      source_session_id: 'specimen-ext',
      occurred_at: new Date(Date.now() - 3_600_000).toISOString(),
      source_trust_tier: 'external_tool_untrusted',
      trust_state: 'quarantined',
      lifecycle_state: 'active',
      disclosure_channel: 'subconscious',
      mention_policy: 'implicit_only',
      importance_score: 0.4,
      arousal_score: 0.2,
      recall_count: 0,
      contradiction_cnt: 0,
      is_pinned: false,
      created_at: new Date(Date.now() - 3_600_000).toISOString(),
    },
  ];
  private spEdges = SPECIMEN_EDGES.map((e) => ({ ...e }));
  private spProposals: MemoryEditProposalRecord[] = [
    {
      proposal_id: 'sp-prop-1',
      scope_domain: 'personal_life',
      target_table: 'memory_episodes',
      target_id: SPECIMEN_MOTES[0]?.id,
      proposed_change: { summary_text: '早晨偏好手冲黑咖啡（已从拿铁调整，不加糖）。' },
      reason: '对话中用户提到最近改为只喝黑咖啡',
      source_trust_tier: 'assistant_derived',
      status: 'pending',
      created_at: new Date(Date.now() - 7_200_000).toISOString(),
    },
  ];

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
      mode,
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

  async recall(query: string, mode: PersonaMode, options: RecallOptions = {}): Promise<RecallPacket> {
    const started = performance.now();
    await sleep(25 + Math.random() * 50);
    const ov = this.admin.getPersonaOverview();
    const m = ov.modes.find((x) => x.id === mode) ?? ov.modes[0];
    const isIncognito = m?.isolation_policy === 'incognito' || mode === 'incognito';
    const q = tokenize(query);
    const allowed = this.allowedFor(mode);
    const ok = (scope: string) => allowed(scope) && (!options.scopes?.length || options.scopes.includes(scope));
    const range = options.time_window;
    const timeline = range && query === '时间线';
    const now = Date.now();
    const omitted: Record<string, number> = {};
    const scored = SPECIMEN_MOTES.filter((x) => x.kind !== 'graveyard')
      .filter((item) => {
        const timestamp = now - item.ageDays * 86400000;
        if (timeline && item.kind !== 'episode') return false;
        return !range || (timestamp < Date.parse(range.end) && (item.kind === 'fact' || timestamp >= Date.parse(range.start)));
      })
      .map((x) => {
        const r = retention(x.ageDays, strengthDays(x));
        const rel = timeline ? 1 : overlap(q, x.text);
        return { x, r, score: rel * (0.55 + 0.45 * r) };
      })
      .filter((s) => s.score > 0.04)
      .sort((a, b) => timeline ? a.x.ageDays - b.x.ageDays : b.score - a.score);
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
        ...(s.x.channel === 'explicit' && {
          [s.x.kind === 'fact' ? 'valid_from' : 'occurred_at']: new Date(now - s.x.ageDays * 86400000).toISOString(),
        }),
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
      time_window: range,
      graveyard_warnings: isIncognito || !ok('work') || range ? [] : graveyard,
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
    return { trust_state: 'verified', blocked_by_tombstone: false, redacted_secrets: 0 };
  }

  async rememberFull(input: RecordInsightInput): Promise<InsightResult> {
    await sleep(220);
    return {
      episode_id: 'sp-ep-new',
      edge_id: input.subject_entity && input.predicate ? 'sp-edge-new' : undefined,
      trust_state: 'verified',
      blocked_by_tombstone: false,
      redacted_secrets: 0,
    };
  }

  async proposeEdit(): Promise<MemoryEditProposalResult> {
    await sleep(220);
    return { proposal_id: 'sp-edit-1', status: 'pending', created_at: new Date().toISOString() };
  }

  async reflect(topic: string, mode: PersonaMode, options: ReflectionOptions = {}): Promise<ReflectSynthesisResult> {
    const packet = await this.recall(topic, mode, options);
    const evidence = packet.explicit_facts
      .filter((item) => item.content.toLowerCase().includes(topic.toLowerCase()))
      .map((item) => ({ ...item, source_trust_tier: '样本' }));
    return {
      topic,
      time_window: options.time_window,
      synthesized: evidence.length ? '样本只演示主题匹配。连接实时服务后可分析关系与分歧。' : '样本中没有匹配的明示记录。',
      rounds: [{ strategy: 'topic', added: evidence.length }],
      evidence,
      evidence_ids: evidence.map((item) => item.id),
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

  async getMasks() {
    await sleep(60);
    return this.admin.getMasks();
  }

  async saveMasks(payload: MasksConfig) {
    await sleep(80);
    return this.admin.saveMasks(payload);
  }

  async getMaskLessons() {
    await sleep(60);
    return this.admin.getMaskLessons();
  }

  async reviewMaskLesson(payload: MaskLessonReviewRequest) {
    await sleep(80);
    return this.admin.reviewMaskLesson(payload);
  }

  async adminMemories(
    filter: {
      scope?: string;
      channel?: string;
      trust_state?: string;
      q?: string;
      limit?: number;
      include_quarantined?: boolean;
    } = {}
  ): Promise<AdminMemoriesSnapshot> {
    await sleep(60);
    const scope = (filter.scope ?? '').trim().toLowerCase();
    const trust = (filter.trust_state ?? '').trim().toLowerCase();
    const q = (filter.q ?? '').trim().toLowerCase();
    const incQ = Boolean(filter.include_quarantined);
    const allEps = [...this.spEpisodes, ...this.spCandidateEpisodes];
    const episodes = allEps.filter(
      (e) =>
        (!scope || e.scope_domain === scope) &&
        (!filter.channel || (e.disclosure_channel ?? 'explicit') === filter.channel) &&
        (!trust || e.trust_state === trust) &&
        (!q || e.summary_text.toLowerCase().includes(q))
    );
    const edges = this.spEdges.filter(
      (e) =>
        e.trust_state !== 'rejected' &&
        (!scope || e.scope_domain === scope) &&
        (!filter.channel || (e.disclosure_channel ?? 'explicit') === filter.channel) &&
        (!trust || e.trust_state === trust) &&
        (!q || `${e.src_name}${e.predicate}${e.dst_name ?? ''}${e.literal_value ?? ''}${e.fact_sentence}`.toLowerCase().includes(q))
    );
    const candidate_facts = this.spEdges
      .filter((e) => (e.trust_state === 'candidate' || (incQ && e.trust_state === 'quarantined')) && (!scope || e.scope_domain === scope))
      .map((e) => ({
        ...e,
        conflicting_edges: e.conflict_flag
          ? this.spEdges.filter((o) => o.edge_id !== e.edge_id && o.predicate === e.predicate && o.trust_state === 'verified')
          : [],
      }));
    const candidate_episodes = this.spCandidateEpisodes.filter(
      (e) => (e.trust_state === 'candidate' || (incQ && e.trust_state === 'quarantined')) && (!scope || e.scope_domain === scope)
    );
    const edit_proposals = this.spProposals.filter((p) => !scope || p.scope_domain === scope);
    return {
      tenant_id: 'default',
      counts: {
        episodes_total: allEps.length,
        edges_total: this.spEdges.filter((e) => e.trust_state !== 'rejected').length,
        pending_edges: this.spEdges.filter((e) => e.trust_state === 'candidate').length,
        pending_episodes: this.spCandidateEpisodes.filter((e) => e.trust_state === 'candidate').length,
        pending_proposals: this.spProposals.filter((p) => p.status === 'pending').length,
        quarantined_total:
          allEps.filter((e) => e.trust_state === 'quarantined').length +
          this.spEdges.filter((e) => e.trust_state === 'quarantined').length,
      },
      episodes,
      edges,
      candidate_facts,
      candidate_episodes,
      edit_proposals,
    };
  }

  async adminUpdateEpisode(payload: Parameters<VitaSource['adminUpdateEpisode']>[0]): Promise<MemoryEpisodeRecord> {
    await sleep(80);
    const action = payload.action ?? 'update';
    if (action === 'reject') {
      this.spEpisodes = this.spEpisodes.filter((e) => e.episode_id !== payload.episode_id);
      this.spCandidateEpisodes = this.spCandidateEpisodes.filter((e) => e.episode_id !== payload.episode_id);
      return {
        episode_id: payload.episode_id,
        scope_domain: payload.scope_domain ?? 'general',
        thematic_scope: 'conversation',
        summary_text: payload.summary_text ?? '',
        source_session_id: 'specimen',
        occurred_at: new Date().toISOString(),
        source_trust_tier: 'user_explicit',
        trust_state: 'rejected',
        lifecycle_state: 'forgotten',
        disclosure_channel: 'explicit',
        mention_policy: 'proactive_ok',
        importance_score: 0.5,
        arousal_score: 0.2,
        recall_count: 0,
        contradiction_cnt: 0,
        is_pinned: false,
        created_at: new Date().toISOString(),
      };
    }
    const candIdx = this.spCandidateEpisodes.findIndex((e) => e.episode_id === payload.episode_id);
    if (candIdx >= 0) {
      const moved: MemoryEpisodeRecord = {
        ...this.spCandidateEpisodes[candIdx],
        summary_text: payload.summary_text ?? this.spCandidateEpisodes[candIdx].summary_text,
        scope_domain: payload.scope_domain ?? this.spCandidateEpisodes[candIdx].scope_domain,
        disclosure_channel: payload.disclosure_channel ?? this.spCandidateEpisodes[candIdx].disclosure_channel,
        is_pinned: payload.is_pinned ?? this.spCandidateEpisodes[candIdx].is_pinned,
        trust_state: 'verified',
      };
      this.spCandidateEpisodes.splice(candIdx, 1);
      this.spEpisodes = [moved, ...this.spEpisodes];
      return moved;
    }
    const idx = this.spEpisodes.findIndex((e) => e.episode_id === payload.episode_id);
    if (idx < 0) throw new Error('样本情景记录不存在');
    const updated: MemoryEpisodeRecord = {
      ...this.spEpisodes[idx],
      summary_text: payload.summary_text ?? this.spEpisodes[idx].summary_text,
      scope_domain: payload.scope_domain ?? this.spEpisodes[idx].scope_domain,
      disclosure_channel: payload.disclosure_channel ?? this.spEpisodes[idx].disclosure_channel,
      is_pinned: payload.is_pinned ?? this.spEpisodes[idx].is_pinned,
      trust_state: 'verified',
    };
    this.spEpisodes[idx] = updated;
    return updated;
  }

  async adminDeleteEpisode(episodeId: string): Promise<ForgetResult> {
    await sleep(80);
    this.spEpisodes = this.spEpisodes.filter((e) => e.episode_id !== episodeId);
    this.spCandidateEpisodes = this.spCandidateEpisodes.filter((e) => e.episode_id !== episodeId);
    return {
      episodes_forgotten: 1,
      edges_rejected: 0,
      rules_quarantined: 0,
      turns_erased: 0,
      jobs_cancelled: 0,
      session_forgotten: false,
    };
  }

  async adminUpdateEdge(payload: Parameters<VitaSource['adminUpdateEdge']>[0]) {
    await sleep(80);
    const idx = this.spEdges.findIndex((e) => e.edge_id === payload.edge_id);
    if (idx < 0) throw new Error('样本事实边不存在');
    if (payload.action === 'reject') {
      this.spEdges[idx] = { ...this.spEdges[idx], trust_state: 'rejected' };
      return { edge_id: payload.edge_id, new_trust_state: 'rejected' };
    }
    if (payload.action === 'approve') {
      this.spEdges[idx] = { ...this.spEdges[idx], trust_state: 'verified', conflict_flag: false };
      return { edge_id: payload.edge_id, new_trust_state: 'verified' };
    }
    this.spEdges[idx] = {
      ...this.spEdges[idx],
      fact_sentence: payload.fact_sentence ?? this.spEdges[idx].fact_sentence,
      literal_value: payload.object_value ?? this.spEdges[idx].literal_value,
      trust_state: 'verified',
      conflict_flag: false,
    };
    return {
      memory_id: payload.edge_id,
      previous_id: payload.edge_id,
      kind: 'fact',
      trust_state: 'verified',
      redacted_secrets: 0,
    };
  }

  async adminReviewProposal(proposalId: string, action: 'approve' | 'reject'): Promise<MemoryEditProposalRecord> {
    await sleep(80);
    const idx = this.spProposals.findIndex((p) => p.proposal_id === proposalId);
    if (idx < 0) throw new Error('样本提案不存在');
    const next: MemoryEditProposalRecord = {
      ...this.spProposals[idx],
      status: action === 'approve' ? 'accepted' : 'rejected',
      decided_at: new Date().toISOString(),
    };
    this.spProposals[idx] = next;
    return next;
  }

  async callToolRaw(name: string, args: Record<string, unknown>): Promise<McpToolTestResult> {
    const started = performance.now();
    const ov = this.admin.getPersonaOverview();
    const mode = typeof args.mode === 'string' && args.mode.trim() ? args.mode.trim() : ov.active_default_mode || 'casual_chat';
    let structured: unknown;
    let summary = '';
    switch (name) {
      case 'bootstrap_session': {
        const p = await this.persona(mode);
        const { static_shell, ...persona } = p;
        const memory = args.include_memory === false ? undefined : (await this.core(mode)).briefing;
        structured = {
          persona: { ...persona, static_shell: '' },
          compiled_shell: args.include_shell === false ? '' : static_shell,
          active_scopes: memory?.active_scopes ?? [],
          key_facts: memory?.key_facts ?? [],
          mental_models: memory?.mental_models ?? [],
          dead_ends: memory?.dead_ends ?? [],
        };
        summary = `会话上下文（${p.mode_label}）\n\n${p.display_name}\n\n${p.style_directive}`;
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
    const content = [{ type: 'text', text: summary }];
    return {
      toolName: name,
      mode: 'specimen',
      durationMs,
      isError: false,
      content,
      structuredContent: structured,
      rawEnvelope: {
        content,
        structuredContent: structured,
      },
    };
  }
}

export const SPECIMEN_TIMELINE = SPECIMEN_EDGES;
