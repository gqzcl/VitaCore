import { collectPendingDreams, type MaintenanceStatus, type PendingDream } from './maintenance';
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
  type KBSearchReq,
  type ReflectionOptions,
  type ReflectSynthesisResult,
  type RuntimeModeState,
  type SavePersonaResult,
} from './types';
import type { Mote } from '../data/model';
import { normalizeMaskLessonsResponse, normalizeMasksConfig } from '../lib/masks';
import { lifeState, retention, strengthDays, type LifeState } from '../lib/forgetting';

export const ANONYMOUS_MOTE_TEXT = '潜意识线索（匿名点，不展示正文）';
export const EXPLICIT_ASK_ONLY_MOTE_TEXT = '需明确询问的记忆（不直接展示正文）';

const CORE_EPISODE_FETCH_LIMIT = 80;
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
  sourceKind?: 'live';
  core: CoreSnapshot | null;
  mode: PersonaMode;
  visibleCount: number;
  isIncognito: boolean;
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
  tenantId: string;
  health(): Promise<{ ok: boolean; latencyMs: number }>;
  persona(mode: PersonaMode): Promise<PersonaContext>;
  core(mode: PersonaMode): Promise<CoreSnapshot>;
  recall(query: string, mode: PersonaMode, options?: RecallOptions): Promise<RecallPacket>;
  graph(query: string, mode: PersonaMode, asOf?: string): Promise<GraphQueryResult>;
  deadEnds(query: string): Promise<GraveyardEntry[]>;
  maintenance(): Promise<MaintenanceStatus>;
  pendingDreams(): Promise<PendingDream[]>;
  dream(runId?: string, humanDiary?: boolean): Promise<DreamInspectResult | null>;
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
  getMaskLessons(agent?: boolean): Promise<MaskLessonsResponse>;
  reviewMaskLesson(payload: MaskLessonReviewRequest, agent?: boolean): Promise<MaskLessonReviewResponse>;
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

const arr = <T,>(v: T[] | null | undefined): T[] => (Array.isArray(v) ? v : []);

/* ---------------------------------------------------------------- live -- */

export class LiveSource implements VitaSource {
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

  async maintenance() {
    return (await this.client.callTool<MaintenanceStatus>('maintenance_status', { tenant_id: this.t })).result;
  }

  pendingDreams() {
    return collectPendingDreams(async after => (await this.client.callTool<{
      runs: PendingDream[]; next_after_run_id?: string;
    }>('dream_list_pending', { after_run_id: after, limit: 100, tenant_id: this.t })).result);
  }

  async dream(runId?: string, humanDiary = false) {
    try {
      const { result } = await this.client.callTool<DreamInspectResult>('dream_inspect', {
        dream_run_id: runId?.trim() || undefined,
        tenant_id: this.t,
        include_human_diary: humanDiary || undefined,
      });
      return result?.run ? result : null;
    } catch (error) {
      if (!runId && error instanceof McpClientError && (error.kind === 'not_found' || /no rows|no dream/i.test(error.message))) return null;
      throw error;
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

  async getMaskLessons(agent = false) {
    if (agent) return normalizeMaskLessonsResponse((await this.client.callTool<MaskLessonsResponse>('mask_list_lessons', {})).result);
    return normalizeMaskLessonsResponse(await this.client.getMaskLessons());
  }

  async reviewMaskLesson(payload: MaskLessonReviewRequest, agent = false) {
    if (agent) {
      const { result } = await this.client.callTool<MaskLessonReviewRequest>('mask_review_lesson', { ...payload });
      return { ok: result.id === payload.id && result.status === payload.status };
    }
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


export function resolveCoreEpisodeScopes(
  mode: PersonaMode,
  activeScopes: readonly string[] | null | undefined
): string[] {
  if (isIncognitoMode(mode)) return [];
  return normalizeScopes(activeScopes).filter((tag) => tag !== 'diary');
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
  const { core, mode, visibleCount, isIncognito, memCounts } = input;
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

  if (core.adminError) {
    return {
      tone: 'error',
      title: '情景记忆加载失败',
      detail: `精简简报暂无可见事实，且近期 L2 情景读取失败：${core.adminError}`,
      canRetry: true,
    };
  }
  if (normalizeScopes(core.briefing.active_scopes).length === 0) {
    return {
      tone: 'muted',
      title: '没有可用的记忆标签',
      detail: '简报未返回可用标签，请检查当前情境。',
    };
  }
  if (core.adminRestricted || totalStored === null) {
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
          : `全库共存量 ${totalStored} 条，可能已退潮、被隔离或未匹配当前标签，可前往「记忆流水」查看。`,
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
