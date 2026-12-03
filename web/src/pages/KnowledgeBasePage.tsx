import React, { useCallback, useEffect, useRef, useState } from 'react';
import { VitaCoreMcpClient } from '../api/mcpClient';
import {
  KBDeleteRecordResult,
  KBRecord,
  KBReviewProposalResult,
  McpToolInfo,
  KBLinkResult,
  KBRecordDetail,
  KBRecordHistoryResult,
  KBRecordWriteResult,
  KBSearchResult,
  KBTaxonomyResult,
} from '../api/types';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { ErrorNotice } from '../components/ErrorNotice';
import { KBAttributeFields, KBMetadataEditor } from '../components/KBAttributeFields';
import { KBBundleModal } from '../components/KBBundleModal';
import { KBCategoryManager } from '../components/KBCategoryManager';
import { KBCommandPalette } from '../components/KBCommandPalette';
import { KBGraphView } from '../components/KBGraphView';
import { KBProposalsView } from '../components/KBProposalsView';
import { KBTimeline } from '../components/KBTimeline';
import { StatusBadge } from '../components/StatusBadge';
import { formatDateTime, formatNumber, safeJsonPretty } from '../utils/format';
import { KBMarkdown } from '../utils/kbMarkdown';
import { KBParsedQuery, KBQueryFilters, parseKBQuery } from '../utils/kbQueryParser';
import { isKBObject, readKBMetadata } from '../utils/kbSchema';

type InspectorTab = 'read' | 'edit' | 'history';
type Workspace = 'list' | 'graph' | 'proposals' | 'trash';
type RecordAction = 'trash' | 'restore' | 'purge';

interface SearchState extends KBQueryFilters {
  query: string;
  sort_by: string;
  deleted_mode: 'active' | 'only_deleted';
  offset: number;
}

const INITIAL_SEARCH: SearchState = {
  query: '', search_mode: 'hybrid', sort_by: 'relevance', deleted_mode: 'active', offset: 0,
};
const NO_TOOLS: McpToolInfo[] = [];

function quoteSearchText(query: string) {
  const parsed = parseKBQuery(query);
  return parsed.query === query && !parsed.code && !Object.keys(parsed.filters).length && !parsed.errors.length
    ? query
    : JSON.stringify(query);
}

export interface KnowledgeBasePageProps {
  client: VitaCoreMcpClient;
  tenantOverride: string;
  paletteRequest?: number;
  onPaletteClose?: () => void;
  tools?: McpToolInfo[];
}

const KB_STATUS_OPTIONS = [
  { value: '', label: '全部状态' },
  { value: 'active', label: '生效中 (active)' },
  { value: 'draft', label: '草稿 (draft)' },
  { value: 'deprecated', label: '已过时 (deprecated)' },
  { value: 'archived', label: '已归档 (archived)' },
];

const KB_SCOPE_OPTIONS = ['knowledge', 'work', 'project', 'general', 'personal_life'];

const KB_SEARCH_MODES = [
  { value: 'hybrid', label: '混合检索 (关键词+向量)' },
  { value: 'lexical', label: '关键词全文 (FTS+模糊)' },
  { value: 'semantic', label: '语义向量 (halfvec)' },
  { value: 'exact_code', label: '档案编号直达' },
] as const;

const KB_SORT_OPTIONS = [
  { value: 'relevance', label: '综合相关度' },
  { value: 'updated_desc', label: '最近更新' },
  { value: 'created_desc', label: '最新创建' },
  { value: 'code_asc', label: '档案编号升序' },
];

const KB_RELATION_OPTIONS = [
  { value: 'related', label: '相关 (related)' },
  { value: 'references', label: '引用 (references)' },
  { value: 'depends_on', label: '依赖 (depends_on)' },
  { value: 'supersedes', label: '替代 (supersedes)' },
  { value: 'part_of', label: '属于 (part_of)' },
];

const PAGE_SIZE = 15;

function splitTagsInput(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
}

function diffLineClass(line: string): string {
  if (line.startsWith('@@')) return 'vc-diff__line vc-diff__line--hunk';
  if (line.startsWith('+') && !line.startsWith('+++')) return 'vc-diff__line vc-diff__line--add';
  if (line.startsWith('-') && !line.startsWith('---')) return 'vc-diff__line vc-diff__line--del';
  return 'vc-diff__line';
}

export const KnowledgeBasePage: React.FC<KnowledgeBasePageProps> = ({
  client,
  tenantOverride,
  paletteRequest = 0,
  onPaletteClose = () => {},
  tools = NO_TOOLS,
}) => {
  const tenantArg = tenantOverride.trim() || undefined;

  const [taxonomy, setTaxonomy] = useState<KBTaxonomyResult | null>(null);
  const [taxonomyError, setTaxonomyError] = useState<unknown>(null);
  const [showCatManager, setShowCatManager] = useState(false);
  const [showBundle, setShowBundle] = useState(false);
  const [workspace, setWorkspace] = useState<Workspace>('list');
  const [graphRevision, setGraphRevision] = useState(0);
  const [graphCenter, setGraphCenter] = useState<string>();
  const [recordActionBusy, setRecordActionBusy] = useState(false);
  const [recordActionError, setRecordActionError] = useState<unknown>(null);
  const [purgeRecord, setPurgeRecord] = useState<KBRecord | null>(null);
  const [recordMessage, setRecordMessage] = useState('');

  const [queryInput, setQueryInput] = useState('');
  const [draft, setDraft] = useState<SearchState>(INITIAL_SEARCH);
  const [tagsInput, setTagsInput] = useState('');
  const [offset, setOffset] = useState(0);
  const appliedSearch = useRef<SearchState>(INITIAL_SEARCH);
  const searchRead = useRef<AbortController | null>(null);
  const detailRead = useRef<AbortController | null>(null);
  const historyRead = useRef<AbortController | null>(null);
  const readerRef = useRef<HTMLElement>(null);

  const searchProperties = tools.find((tool) => tool.name === 'kb_search')?.inputSchema?.properties;
  const supportsBodyOption = !isKBObject(searchProperties) || Object.hasOwn(searchProperties, 'include_body');
  const categoryProperties = tools.find((tool) => tool.name === 'kb_upsert_category')?.inputSchema?.properties;
  const schemaSupported = !isKBObject(categoryProperties) || Object.hasOwn(categoryProperties, 'field_schema');

  const [searchLoading, setSearchLoading] = useState(false);
  const [searchError, setSearchError] = useState<unknown>(null);
  const [searchResult, setSearchResult] = useState<KBSearchResult | null>(null);

  // Selected dossier & inspector state
  const [selectedCode, setSelectedCode] = useState('');
  const [inspectorTab, setInspectorTab] = useState<InspectorTab>('read');
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<unknown>(null);
  const [detail, setDetail] = useState<KBRecordDetail | null>(null);
  const [copiedUri, setCopiedUri] = useState('');

  // Editor form state (supports create & update)
  const [editMode, setEditMode] = useState<'create' | 'update'>('create');
  const [formCode, setFormCode] = useState('');
  const [formCategory, setFormCategory] = useState('tech');
  const [formTitle, setFormTitle] = useState('');
  const [formSummary, setFormSummary] = useState('');
  const [formBody, setFormBody] = useState('');
  const [formStatus, setFormStatus] = useState('active');
  const [formScope, setFormScope] = useState('knowledge');
  const [formTags, setFormTags] = useState('');
  const [formMetadata, setFormMetadata] = useState('{}');
  const [formRelated, setFormRelated] = useState('');
  const [formNote, setFormNote] = useState('');
  const [formPreview, setFormPreview] = useState(false);
  const [formBusy, setFormBusy] = useState(false);
  const [formError, setFormError] = useState<unknown>(null);
  const [writeBanner, setWriteBanner] = useState<KBRecordWriteResult | null>(null);

  // Bidirectional link state
  const [linkDstCode, setLinkDstCode] = useState('');
  const [linkRelType, setLinkRelType] = useState('related');
  const [linkNote, setLinkNote] = useState('');
  const [linkBusy, setLinkBusy] = useState(false);

  // Version history, diff & rollback state
  const [historyLoading, setHistoryLoading] = useState(false);
  const [historyResult, setHistoryResult] = useState<KBRecordHistoryResult | null>(null);
  const [diffFrom, setDiffFrom] = useState<number>(0);
  const [diffTo, setDiffTo] = useState<number>(0);
  const [rollbackTarget, setRollbackTarget] = useState<number | null>(null);
  const [rollbackReason, setRollbackReason] = useState('');
  const [rollbackBusy, setRollbackBusy] = useState(false);

  const loadTaxonomy = useCallback(async () => {
    setTaxonomyError(null);
    try {
      const res = await client.callTool<KBTaxonomyResult>('kb_list_categories', {
        tenant_id: tenantArg,
        tag_limit: 24,
      });
      setTaxonomy(res.result);
    } catch (err) {
      setTaxonomyError(err);
    }
  }, [client, tenantArg]);

  const runSearch = useCallback(async (overrides: Partial<SearchState> = {}) => {
    searchRead.current?.abort();
    const controller = new AbortController();
    searchRead.current = controller;
    setSearchLoading(true);
    setSearchError(null);
    setSearchResult(null);

    const criteria = { ...appliedSearch.current, ...overrides };
    appliedSearch.current = criteria;
    setOffset(criteria.offset);
    try {
      const { result } = await client.callTool<KBSearchResult>('kb_search', {
        ...criteria,
        tenant_id: tenantArg,
        include_body: supportsBodyOption ? false : undefined,
        deleted_mode: criteria.deleted_mode === 'only_deleted' ? 'only_deleted' : undefined,
        limit: PAGE_SIZE,
      }, { signal: controller.signal });
      if (controller.signal.aborted) return;
      if ((result.items ?? []).some(({ record }) =>
        (criteria.deleted_mode === 'only_deleted') !== Boolean(record.deleted_at)
      )) {
        throw new Error('MCP 返回了与当前回收站筛选不符的档案。');
      }
      if (criteria.offset > 0 && criteria.offset >= result.total_count) {
        const lastPage = Math.max(0, Math.ceil(result.total_count / PAGE_SIZE) - 1) * PAGE_SIZE;
        void runSearch({ offset: lastPage });
        return;
      }
      setSearchResult(result);
    } catch (err) {
      if (!controller.signal.aborted) setSearchError(err);
    } finally {
      if (!controller.signal.aborted) setSearchLoading(false);
    }
  }, [client, tenantArg, supportsBodyOption]);

  const loadHistory = useCallback(
    async (code: string, fromVer?: number, toVer?: number) => {
      if (!code) return;
      historyRead.current?.abort();
      const controller = new AbortController();
      historyRead.current = controller;
      setHistoryLoading(true);
      setDetailError(null);
      try {
        const res = await client.callTool<KBRecordHistoryResult>('kb_record_history', {
          tenant_id: tenantArg,
          record_code: code,
          compare_from_version: fromVer && fromVer > 0 ? fromVer : undefined,
          compare_to_version: toVer && toVer > 0 ? toVer : undefined,
        }, { signal: controller.signal });
        if (controller.signal.aborted) return;
        setHistoryResult(res.result);
        if (res.result.compare_from) setDiffFrom(res.result.compare_from);
        if (res.result.compare_to) setDiffTo(res.result.compare_to);
      } catch (err) {
        if (!controller.signal.aborted) setDetailError(err);
      } finally {
        if (!controller.signal.aborted) setHistoryLoading(false);
      }
    },
    [client, tenantArg]
  );

  const openRecord = useCallback(
    async (code: string, targetTab: InspectorTab = 'read') => {
      const normalized = code.trim().toUpperCase();
      if (!normalized) return;
      detailRead.current?.abort();
      historyRead.current?.abort();
      const controller = new AbortController();
      detailRead.current = controller;
      setHistoryResult(null);
      setHistoryLoading(false);
      setDetail(null);
      setSelectedCode(normalized);
      setInspectorTab('read');
      setDetailLoading(true);
      setDetailError(null);
      try {
        const res = await client.callTool<KBRecordDetail>('kb_get_record', {
          tenant_id: tenantArg,
          record_code: normalized,
          include_links: true,
          include_versions: false,
        }, { signal: controller.signal });
        if (controller.signal.aborted) return;
        setDetail(res.result);
        setSelectedCode(res.result.record.record_code);
        setInspectorTab(targetTab);
        if (targetTab === 'edit') {
          populateEditorFromRecord(res.result);
        } else if (targetTab === 'history') {
          void loadHistory(res.result.record.record_code);
        }
      } catch (err) {
        if (!controller.signal.aborted) setDetailError(err);
      } finally {
        if (!controller.signal.aborted) setDetailLoading(false);
      }
    },
    [client, tenantArg, loadHistory]
  );

  useEffect(() => { void loadTaxonomy(); }, [loadTaxonomy]);
  useEffect(() => {
    void runSearch();
    return () => searchRead.current?.abort();
  }, [runSearch]);
  useEffect(() => () => {
    detailRead.current?.abort();
    historyRead.current?.abort();
  }, []);

  const populateEditorFromRecord = (d: KBRecordDetail) => {
    const r = d.record;
    setEditMode('update');
    setFormCode(r.record_code);
    setFormCategory(r.category_slug);
    setFormTitle(r.title);
    setFormSummary(r.summary);
    setFormBody(r.body_markdown ?? '');
    setFormStatus(r.status);
    setFormScope(r.scope_domain);
    setFormTags((r.tags ?? []).join(', '));
    setFormMetadata(safeJsonPretty(r.metadata ?? {}));
    setFormRelated('');
    setFormNote('');
    setFormPreview(false);
    setFormError(null);
  };

  const startCreateNew = () => {
    detailRead.current?.abort();
    setDetailLoading(false);
    if (appliedSearch.current.deleted_mode === 'only_deleted') {
      setQueryInput('');
      void runSearch({ deleted_mode: 'active', query: '', search_mode: draft.search_mode, offset: 0 });
    }
    setWorkspace('list');
    setEditMode('create');
    setInspectorTab('edit');
    setFormCode('');
    setFormCategory(draft.category_slug || taxonomy?.categories?.[0]?.slug || 'tech');
    setFormTitle('');
    setFormSummary('');
    setFormBody('');
    setFormStatus('active');
    setFormScope(draft.scope_domain || 'knowledge');
    setFormTags('');
    setFormMetadata('{}');
    setFormRelated('');
    setFormNote('页面新建档案');
    setFormPreview(false);
    setFormError(null);
    setWriteBanner(null);
  };

  const openRecordInReader = async (code: string) => {
    await openRecord(code);
    window.requestAnimationFrame(() => readerRef.current?.focus());
  };

  const applySearch = (
    parsed: KBParsedQuery,
    base: SearchState = draft,
    pane: Workspace = workspace,
  ) => {
    if (parsed.errors.length) {
      setSearchError(new Error(parsed.errors.join(' ')));
      return;
    }
    if (parsed.code && pane !== 'trash') {
      setSearchError(null);
      setQueryInput(quoteSearchText(appliedSearch.current.query));
      void openRecordInReader(parsed.code);
      return;
    }
    if (pane === 'trash' && parsed.query && !/^[a-z0-9][a-z0-9_-]{1,31}$/i.test(parsed.query)) {
      setSearchError(new Error('回收站支持按档案编号查找，也可使用分类、标签和属性筛选。'));
      return;
    }
    const category = parsed.filters.category_slug ?? base.category_slug;
    const metadata = category === base.category_slug ? base.metadata_filters : undefined;
    const criteria: SearchState = {
      ...base,
      ...parsed.filters,
      query: parsed.code ?? parsed.query,
      tags: [...new Set([...(base.tags ?? []), ...(parsed.filters.tags ?? [])])],
      metadata_filters: { ...metadata, ...parsed.filters.metadata_filters },
      deleted_mode: pane === 'trash' ? 'only_deleted' : 'active',
      offset: 0,
    };
    if (!Object.keys(criteria.metadata_filters ?? {}).length) criteria.metadata_filters = undefined;
    setDraft(criteria);
    setTagsInput((criteria.tags ?? []).join(', '));
    setQueryInput(pane === 'trash' && parsed.code ? parsed.code : quoteSearchText(criteria.query));
    void runSearch(pane === 'trash' ? { ...criteria, search_mode: 'exact_code' } : criteria);
  };

  const handleSubmitSearch = (event: React.FormEvent) => {
    event.preventDefault();
    applySearch(parseKBQuery(queryInput));
  };

  const handleClearFilters = () => {
    setDraft(INITIAL_SEARCH);
    setTagsInput('');
    setQueryInput('');
    void runSearch({
      ...INITIAL_SEARCH,
      category_slug: undefined, status: undefined, scope_domain: undefined,
      tags: undefined, mode: undefined, metadata_filters: undefined,
      deleted_mode: workspace === 'trash' ? 'only_deleted' : 'active',
    });
  };

  const updateDraft = (overrides: Partial<SearchState>) => {
    const next = { ...draft, ...overrides };
    setDraft(next);
    return next;
  };

  const handleCategoryChange = (slug: string) => {
    setGraphCenter(undefined);
    const next = updateDraft({ category_slug: slug || undefined, metadata_filters: undefined });
    if (workspace === 'graph') {
      void runSearch({ category_slug: next.category_slug, metadata_filters: undefined, offset: 0 });
    } else {
      applySearch(parseKBQuery(queryInput), next);
    }
  };

  const handleTagChipClick = (tag: string) => {
    const existing = draft.tags ?? [];
    const tags = existing.includes(tag) ? existing.filter((item) => item !== tag) : [...existing, tag];
    setTagsInput(tags.join(', '));
    const next = updateDraft({ tags });
    applySearch(parseKBQuery(queryInput), next);
  };

  const handleWorkspaceChange = (next: Workspace) => {
    if (next === workspace) return;
    setWorkspace(next);
    setRecordActionError(null);
    setRecordMessage('');
    if (next === 'trash' || appliedSearch.current.deleted_mode === 'only_deleted') {
      setQueryInput('');
      void runSearch({
        deleted_mode: next === 'trash' ? 'only_deleted' : 'active',
        query: '', search_mode: draft.search_mode, offset: 0,
      });
    }
  };

  const handlePaletteSubmit = (parsed: KBParsedQuery) => {
    setWorkspace('list');
    onPaletteClose();
    if (parsed.code && appliedSearch.current.deleted_mode === 'only_deleted') {
      void runSearch({ deleted_mode: 'active', query: '', search_mode: draft.search_mode, offset: 0 });
    }
    applySearch(parsed, {
      ...INITIAL_SEARCH, category_slug: undefined, status: undefined, tags: undefined, scope_domain: undefined,
      mode: undefined, metadata_filters: undefined,
    }, 'list');
  };

  const refreshArchives = () => {
    void loadTaxonomy();
    void runSearch();
    setGraphRevision((version) => version + 1);
  };

  const handleCategoryChanged = (removed?: string, target?: string) => {
    void loadTaxonomy();
    setGraphRevision((version) => version + 1);
    if (removed && draft.category_slug === removed) {
      updateDraft({ category_slug: target, metadata_filters: undefined });
    }
    if (removed && appliedSearch.current.category_slug === removed) {
      void runSearch({ category_slug: target, metadata_filters: undefined, offset: 0 });
    } else {
      void runSearch();
    }
    if (removed && detail?.record.category_slug === removed) void openRecord(detail.record.record_code);
  };

  const handleRecordAction = async (action: RecordAction, record: KBRecord) => {
    if (recordActionBusy) return;
    setRecordActionBusy(true);
    setRecordActionError(null);
    setRecordMessage('');
    const args = { tenant_id: tenantArg, record_id: record.record_id, record_code: record.record_code };
    try {
      if (action === 'restore') {
        const { result } = await client.callTool<KBRecord>('kb_restore_record', args);
        setRecordMessage(`已恢复 ${result.record_code}。`);
      } else {
        const { result } = await client.callTool<KBDeleteRecordResult>('kb_delete_record', { ...args, hard_delete: action === 'purge' });
        if (result.pending_review) {
          setRecordMessage(`已提交移入回收站提案 ${result.staged_proposal_id ?? ''}，待管理员审核。`.trim());
          refreshArchives();
          return;
        }
        setRecordMessage(result.hard_delete ? `已彻底清除 ${result.record_code}。` : `已将 ${result.record_code} 移入回收站。`);
      }
      if (detail?.record.record_id === record.record_id && action === 'trash') {
        setDetail((current) => current?.record.record_id === record.record_id ? null : current);
        setSelectedCode((current) => current === record.record_code ? '' : current);
        setGraphCenter((current) => current === record.record_code ? undefined : current);
        setWriteBanner(null);
      }
      refreshArchives();
    } catch (err) {
      setRecordActionError(err);
    } finally {
      setPurgeRecord(null);
      setRecordActionBusy(false);
    }
  };

  const handleReviewed = (result: KBReviewProposalResult) => {
    if (result.proposal.status !== 'approved') return;
    const matchesOpen = Boolean(detail && (
      result.applied?.record.record_id === detail.record.record_id ||
      result.applied_log?.record_code === detail.record.record_code ||
      result.proposal.target_record_id === detail.record.record_id ||
      result.proposal.target_record_code === detail.record.record_code
    ));
    if (result.proposal.action_type === 'delete' && detail && matchesOpen) {
      const { record_id, record_code } = detail.record;
      setDetail((current) => current?.record.record_id === record_id ? null : current);
      setSelectedCode((current) => current === record_code ? '' : current);
      setGraphCenter((current) => current === record_code ? undefined : current);
      setWriteBanner(null);
      refreshArchives();
      return;
    }
    refreshArchives();
    if (detail && matchesOpen) {
      void openRecord(detail.record.record_code);
    }
  };

  const handleSaveRecord = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormBusy(true);
    setFormError(null);
    setWriteBanner(null);

    try {
      const parsedMeta = readKBMetadata(formMetadata);
      if (!formBody.trim()) throw new Error('请填写 Markdown 正文。');
      if (editMode === 'create') {
        const res = await client.callTool<KBRecordWriteResult>('kb_create_record', {
          tenant_id: tenantArg,
          record_code: formCode.trim() || undefined,
          category_slug: formCategory,
          title: formTitle.trim(),
          summary: formSummary.trim(),
          body_markdown: formBody,
          tags: splitTagsInput(formTags),
          status: formStatus,
          scope_domain: formScope.trim() || 'knowledge',
          metadata: parsedMeta,
          related_codes: splitTagsInput(formRelated),
          change_note: formNote.trim() || '页面创建档案',
          editor_actor: 'web_admin',
        });
        setWriteBanner(res.result);
        if (!res.result.pending_review) {
          setGraphRevision((version) => version + 1);
          await Promise.all([
            loadTaxonomy(),
            runSearch({ offset: 0 }),
            openRecord(res.result.record.record_code, 'read'),
          ]);
        }
      } else if (detail) {
        const res = await client.callTool<KBRecordWriteResult>('kb_update_record', {
          tenant_id: tenantArg,
          record_code: detail.record.record_code,
          category_slug: formCategory,
          title: formTitle.trim(),
          summary: formSummary.trim(),
          body_markdown: formBody,
          tags: splitTagsInput(formTags),
          status: formStatus,
          scope_domain: formScope.trim() || 'knowledge',
          metadata: parsedMeta,
          change_note: formNote.trim() || '页面更新档案',
          editor_actor: 'web_admin',
          expected_version: detail.record.current_version,
        }, { keepEmptyArgs: ['summary', 'tags'] });
        setWriteBanner(res.result);
        if (!res.result.pending_review) {
          refreshArchives();
          await openRecord(res.result.record.record_code, 'read');
        }
      }
    } catch (err) {
      setFormError(err);
    } finally {
      setFormBusy(false);
    }
  };

  const handleManageLink = async (
    action: 'add' | 'remove',
    srcCode: string,
    dstCode: string,
    relationType: string
  ) => {
    setLinkBusy(true);
    setDetailError(null);
    try {
      const { result } = await client.callTool<KBLinkResult>('kb_manage_links', {
        tenant_id: tenantArg,
        action,
        src_code: srcCode,
        dst_code: dstCode.trim().toUpperCase(),
        relation_type: relationType,
        note: action === 'add' ? linkNote.trim() : undefined,
      });
      if (action === 'add') {
        setLinkDstCode('');
        setLinkNote('');
      }
      if (result.pending_review) {
        setRecordMessage(`已提交关联变更提案 ${result.staged_proposal_id ?? ''}，待管理员审核。`.trim());
        refreshArchives();
        return;
      }
      setGraphRevision((version) => version + 1);
      await openRecord(srcCode, 'read');
    } catch (err) {
      setDetailError(err);
    } finally {
      setLinkBusy(false);
    }
  };

  const handleConfirmRollback = async () => {
    if (!detail || rollbackTarget === null) return;
    setRollbackBusy(true);
    setDetailError(null);
    try {
      const res = await client.callTool<KBRecordWriteResult>('kb_rollback_record', {
        tenant_id: tenantArg,
        record_code: detail.record.record_code,
        target_version: rollbackTarget,
        reason: rollbackReason.trim() || undefined,
        editor_actor: 'web_admin',
      });
      setRollbackTarget(null);
      setRollbackReason('');
      setWriteBanner(res.result);
      await Promise.all([
        runSearch(),
        openRecord(res.result.record.record_code, 'history'),
      ]);
    } catch (err) {
      setDetailError(err);
    } finally {
      setRollbackBusy(false);
    }
  };

  const handleCopyMcpUri = async (code: string) => {
    const uri = `kb://records/${code}`;
    try {
      await navigator.clipboard.writeText(uri);
      setCopiedUri(uri);
      setTimeout(() => setCopiedUri(''), 1800);
    } catch {
      setCopiedUri(uri);
    }
  };

  const categories = taxonomy?.categories ?? [];
  const filterFields = categories.find((category) => category.slug === draft.category_slug)?.field_schema ?? [];
  const editorFields = categories.find((category) => category.slug === formCategory)?.field_schema ?? [];
  const items = searchResult?.items ?? [];
  const totalCount = searchResult?.total_count ?? 0;
  const totalPages = Math.max(1, Math.ceil(totalCount / PAGE_SIZE));
  const currentPage = Math.floor(offset / PAGE_SIZE) + 1;

  return (
    <div className="vc-kb-page">
      <div className="vc-page-head">
        <div>
          <h2>知识档案库</h2>
        </div>
        <div className="vc-actions">
          <button
            type="button"
            className="vc-btn vc-btn--primary"
            onClick={startCreateNew}
          >
            + 新建档案
          </button>
          <button
            type="button"
            className="vc-btn vc-btn--secondary"
            onClick={() => setShowCatManager((prev) => !prev)}
            aria-expanded={showCatManager}
          >
            {showCatManager ? '收起分类管理' : '分类管理'}
          </button>
          <button type="button" className="vc-btn vc-btn--secondary" onClick={() => setShowBundle(true)} aria-haspopup="dialog">
            导入与导出
          </button>
          <button type="button" className="vc-btn vc-btn--secondary" onClick={refreshArchives} disabled={searchLoading}>
            刷新索引
          </button>
        </div>
      </div>

      {writeBanner && (
        <div className="vc-alert vc-alert--ok" role="status">
          <div className="vc-alert__title">
            {writeBanner.pending_review
              ? `已提交待审提案 ${writeBanner.staged_proposal_id ?? ''}`
              : `档案 ${writeBanner.record.record_code} 已保存为 v${writeBanner.record.current_version}`}
          </div>
          {!writeBanner.pending_review && (
            <div className="vc-alert__body">
              {writeBanner.embedded ? '已生成向量索引' : '已保留词法索引'}
              {writeBanner.redacted_secrets > 0 && ` · 已脱敏 ${writeBanner.redacted_secrets} 处`}
              {Boolean(writeBanner.links_created) && ` · 已建立 ${writeBanner.links_created} 条关联`}
            </div>
          )}
        </div>
      )}

      <ErrorNotice error={taxonomyError} title="加载分类失败" />
      {showCatManager && (
        <KBCategoryManager client={client} tenant={tenantArg} categories={categories} schemaSupported={schemaSupported} onChanged={handleCategoryChanged} />
      )}

      <div className="vc-kb-workspaces" role="group" aria-label="知识档案库视图">
        {([
          ['list', '列表索引'],
          ['graph', '关联网络图谱'],
          ['proposals', '待审提案'],
          ['trash', '回收站'],
        ] as const).map(([view, label]) => (
          <button key={view} type="button" className="vc-tab" aria-pressed={workspace === view}
            disabled={recordActionBusy} onClick={() => handleWorkspaceChange(view)}>
            {label}
          </button>
        ))}
      </div>

      <ErrorNotice error={recordActionError} title="档案操作失败" />
      {recordMessage && <div className="vc-alert vc-alert--ok" role="status">{recordMessage}</div>}

      {(workspace === 'list' || workspace === 'trash') && (
        <section className="vc-card">
          <form className="vc-kb-search-form" onSubmit={handleSubmitSearch}>
            <div className="vc-kb-searchbar">
              <label className="vc-kb-searchbar__query">
                <span className="vc-field-label">{workspace === 'trash' ? '按编号查找回收站' : '检索档案'}</span>
                <input className="vc-input" value={queryInput} onChange={(event) => setQueryInput(event.target.value)}
                  placeholder={workspace === 'trash' ? '例如 TECH-0001' : 'TECH-0001 或 cat:tech tag:pg18 双时态'} />
              </label>
              {workspace === 'list' && <label className="vc-kb-searchbar__mode">
                <span className="vc-field-label">检索方式</span>
                <select className="vc-select" value={draft.search_mode} onChange={(event) => {
                  const mode = KB_SEARCH_MODES.find((option) => option.value === event.target.value);
                  if (mode) updateDraft({ search_mode: mode.value });
                }}>
                  {KB_SEARCH_MODES.map((mode) => <option key={mode.value} value={mode.value}>{mode.label}</option>)}
                </select>
              </label>}
              <div className="vc-kb-searchbar__actions">
                <button type="submit" className="vc-btn vc-btn--primary" disabled={searchLoading}>{searchLoading ? '检索中…' : '执行检索'}</button>
                <button type="button" className="vc-btn vc-btn--secondary" onClick={handleClearFilters}>重置条件</button>
              </div>
            </div>
            <div className="vc-form-grid">
              <label className="vc-field">
                <span className="vc-field-label">分类筛选</span>
                <select className="vc-select" value={draft.category_slug ?? ''} onChange={(event) => handleCategoryChange(event.target.value)}>
                  <option value="">全部分类</option>
                  {draft.category_slug && !categories.some((category) => category.slug === draft.category_slug) && <option>{draft.category_slug}</option>}
                  {categories.map((category) => <option key={category.slug} value={category.slug}>[{category.code_prefix}] {category.name} ({category.record_count})</option>)}
                </select>
              </label>
              <label className="vc-field">
                <span className="vc-field-label">状态筛选</span>
                <select className="vc-select" value={draft.status ?? ''} onChange={(event) => {
                  const next = updateDraft({ status: event.target.value || undefined });
                  applySearch(parseKBQuery(queryInput), next);
                }}>
                  {KB_STATUS_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                </select>
              </label>
              <label className="vc-field">
                <span className="vc-field-label">作用域</span>
                <select className="vc-select" value={draft.scope_domain ?? ''} onChange={(event) => {
                  const next = updateDraft({ scope_domain: event.target.value || undefined });
                  applySearch(parseKBQuery(queryInput), next);
                }}>
                  <option value="">全部作用域</option>
                  {draft.scope_domain && !KB_SCOPE_OPTIONS.includes(draft.scope_domain) && <option>{draft.scope_domain}</option>}
                  {KB_SCOPE_OPTIONS.map((scope) => <option key={scope}>{scope}</option>)}
                </select>
              </label>
              <label className="vc-field">
                <span className="vc-field-label">标签交集</span>
                <input className="vc-input" value={tagsInput} onChange={(event) => {
                  setTagsInput(event.target.value);
                  updateDraft({ tags: splitTagsInput(event.target.value) });
                }} placeholder="多个标签用逗号分隔" />
              </label>
              <label className="vc-field">
                <span className="vc-field-label">排序方式</span>
                <select className="vc-select" value={draft.sort_by} onChange={(event) => {
                  const next = updateDraft({ sort_by: event.target.value });
                  applySearch(parseKBQuery(queryInput), next);
                }}>
                  {KB_SORT_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                </select>
              </label>
            </div>
            {filterFields.length > 0 && (
              <fieldset className="vc-kb-fieldset">
                <legend>分类属性筛选</legend>
                <KBAttributeFields
                  filter fields={filterFields} value={draft.metadata_filters ?? {}}
                  onChange={(field, value) => {
                    const filters = { ...draft.metadata_filters, [field.key]: value };
                    if (!value) delete filters[field.key];
                    updateDraft({ metadata_filters: filters });
                  }}
                />
              </fieldset>
            )}
            {(draft.mode || Object.keys(draft.metadata_filters ?? {}).length > 0) && (
              <div className="vc-actions" aria-label="已填写的指令筛选条件">
                {draft.mode && (
                  <button type="button" className="vc-kb-chip vc-mono" aria-label={`清除人格模式 ${draft.mode}`} onClick={() => {
                    const next = updateDraft({ mode: undefined });
                    applySearch(parseKBQuery(queryInput), next);
                  }}>mode:{draft.mode} <span aria-hidden="true">×</span></button>
                )}
                {Object.entries(draft.metadata_filters ?? {}).map(([key, value]) => (
                  <button type="button" className="vc-kb-chip vc-mono" key={key} aria-label={`清除属性筛选 ${key}`} onClick={() => {
                    const filters = { ...draft.metadata_filters };
                    delete filters[key];
                    const next = updateDraft({ metadata_filters: filters });
                    applySearch(parseKBQuery(queryInput), next);
                  }}>attr:{key}={value} <span aria-hidden="true">×</span></button>
                ))}
              </div>
            )}
          </form>
          {categories.length > 0 && (
            <div className="vc-kb-chips" aria-label="快捷分类">
              <button type="button" className={`vc-kb-chip ${!draft.category_slug ? 'vc-kb-chip--active' : ''}`} onClick={() => handleCategoryChange('')}>全部分类</button>
              {categories.map((category) => (
                <button key={category.slug} type="button" className={`vc-kb-chip ${draft.category_slug === category.slug ? 'vc-kb-chip--active' : ''}`}
                  onClick={() => handleCategoryChange(category.slug === draft.category_slug ? '' : category.slug)}>
                  <span className="vc-mono">{category.code_prefix}</span> {category.name}
                </button>
              ))}
            </div>
          )}
          {(taxonomy?.top_tags?.length ?? 0) > 0 && (
            <div className="vc-kb-chips" aria-label="高频标签">
              {taxonomy?.top_tags.map((tag) => (
                <button key={tag.tag} type="button" className={`vc-kb-chip ${draft.tags?.includes(tag.tag) ? 'vc-kb-chip--active' : ''}`} onClick={() => handleTagChipClick(tag.tag)}>
                  #{tag.tag} ({tag.count})
                </button>
              ))}
            </div>
          )}
          {searchResult && (
            <div className="vc-kb-telemetry" aria-live="polite">
              <span>共命中 <strong>{searchResult.total_count}</strong> 条档案</span>
              <code className="vc-code-inline">{searchResult.search_mode_used}</code>
              <span>{searchResult.latency_ms} ms</span>
              {searchResult.degraded_semantic && <span className="vc-badge vc-badge--warn">已降级为词法检索</span>}
            </div>
          )}
          <ErrorNotice error={searchError} title="知识库检索失败" />
        </section>
      )}

      {workspace === 'proposals' && <KBProposalsView client={client} tenant={tenantArg} onReviewed={handleReviewed} />}
      {workspace === 'graph' && (
        <div className="vc-kb-graph-toolbar">
          <label className="vc-field">
            <span className="vc-field-label">图谱分类</span>
            <select className="vc-select" value={draft.category_slug ?? ''} onChange={(event) => handleCategoryChange(event.target.value)}>
              <option value="">全部分类</option>
              {categories.map((category) => <option key={category.slug} value={category.slug}>{category.name}</option>)}
            </select>
          </label>
          {draft.mode && <code className="vc-code-inline">mode:{draft.mode}</code>}
        </div>
      )}
      {workspace !== 'proposals' && (
      <div className={`vc-kb-workspace vc-kb-workspace--${workspace}`}>
        {workspace === 'graph' ? (
          <KBGraphView
            client={client} tenant={tenantArg} category={draft.category_slug} mode={draft.mode}
            center={graphCenter} revision={graphRevision} selectedCode={selectedCode}
            onCenterChange={setGraphCenter} onOpenRecord={(code) => void openRecordInReader(code)}
          />
        ) : (
        <section className="vc-card vc-kb-list-pane" aria-busy={searchLoading}>
          <div className="vc-card__head">
            <h3 className="vc-card__title">{workspace === 'trash' ? '回收站' : '档案索引'} ({totalCount})</h3>
            {totalCount > PAGE_SIZE && (
              <div className="vc-actions">
                <button
                  type="button"
                  className="vc-btn vc-btn--secondary vc-btn--sm"
                  disabled={offset === 0 || searchLoading}
                  onClick={() => {
                    const next = Math.max(0, offset - PAGE_SIZE);
                    void runSearch({ offset: next });
                  }}
                >
                  上一页
                </button>
                <span className="vc-small vc-muted">
                  {currentPage} / {totalPages}
                </span>
                <button
                  type="button"
                  className="vc-btn vc-btn--secondary vc-btn--sm"
                  disabled={offset + PAGE_SIZE >= totalCount || searchLoading}
                  onClick={() => {
                    const next = offset + PAGE_SIZE;
                    void runSearch({ offset: next });
                  }}
                >
                  下一页
                </button>
              </div>
            )}
          </div>

          {items.length === 0 ? (
            <div className="vc-empty">
              {searchLoading
                ? '正在检索知识档案…'
                : workspace === 'trash' ? '回收站中没有匹配档案。' : '暂无匹配档案。'}
            </div>
          ) : (
            <div className="vc-list">
              {items.map((hit) => {
                const rec = hit.record;
                if (workspace === 'trash') {
                  return (
                    <article className="vc-kb-trash-item" key={rec.record_id}>
                      <div className="vc-kb-trash-item__info">
                        <div className="vc-actions">
                          <code className="vc-kb-code">{rec.record_code}</code>
                          <StatusBadge status="deleted" />
                          <time className="vc-small vc-muted" dateTime={rec.deleted_at}>{formatDateTime(rec.deleted_at)}</time>
                        </div>
                        <strong>{rec.title}</strong>
                        {(hit.snippet || rec.summary) && <p className="vc-kb-item__snippet">{hit.snippet || rec.summary}</p>}
                      </div>
                      <div className="vc-actions">
                        <button type="button" className="vc-btn vc-btn--secondary vc-btn--sm" disabled={recordActionBusy}
                          aria-label={`恢复 ${rec.record_code}`} onClick={() => void handleRecordAction('restore', rec)}>恢复</button>
                        <button type="button" className="vc-btn vc-btn--danger vc-btn--sm" disabled={recordActionBusy}
                          aria-label={`彻底清除 ${rec.record_code}`} onClick={() => setPurgeRecord(rec)}>彻底清除</button>
                      </div>
                    </article>
                  );
                }
                const active = selectedCode === rec.record_code && inspectorTab !== 'edit'
                  ? true
                  : selectedCode === rec.record_code && editMode === 'update';
                return (
                  <button
                    key={rec.record_id}
                    type="button"
                    className={`vc-kb-item ${active ? 'vc-kb-item--selected' : ''}`}
                    onClick={() => void openRecordInReader(rec.record_code)}
                  >
                    <div className="vc-kb-item__top">
                      <span className="vc-kb-code">{rec.record_code}</span>
                      <div className="vc-actions">
                        <span className="vc-badge vc-badge--neutral">{rec.category_slug}</span>
                        <StatusBadge status={rec.status} />
                        <span className="vc-badge vc-badge--info">v{rec.current_version}</span>
                      </div>
                    </div>
                    <div className="vc-kb-item__title">{rec.title}</div>
                    {(hit.snippet || rec.summary) && <div className="vc-kb-item__snippet">{hit.snippet || rec.summary}</div>}
                    <div className="vc-kb-item__foot">
                      <div className="vc-actions">
                        {(rec.tags ?? []).slice(0, 4).map((t) => (
                          <span key={t} className="vc-kb-tag">
                            #{t}
                          </span>
                        ))}
                      </div>
                      <span className="vc-small vc-muted">
                        <StatusBadge status={hit.match_source} />
                        {hit.score > 0 ? ` · ${formatNumber(hit.score, 3)}` : ''} ·{' '}
                        {formatDateTime(rec.updated_at)}
                      </span>
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </section>
        )}

        {workspace !== 'trash' && <section className="vc-card vc-kb-detail-pane" ref={readerRef} tabIndex={-1} aria-label="档案详情">
          <div className="vc-tabs" role="tablist" aria-label="档案操作视图">
            <button
              type="button"
              role="tab"
              aria-selected={inspectorTab === 'read'}
              className={`vc-tab ${inspectorTab === 'read' ? 'vc-tab--active' : ''}`}
              onClick={() => setInspectorTab('read')}
              disabled={!detail && inspectorTab !== 'read'}
            >
              阅读档案
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={inspectorTab === 'edit'}
              className={`vc-tab ${inspectorTab === 'edit' ? 'vc-tab--active' : ''}`}
              disabled={detailLoading || Boolean(detail?.record.deleted_at)}
              onClick={() => {
                if (inspectorTab === 'edit') return;
                if (detail) {
                  populateEditorFromRecord(detail);
                } else if (!detail) {
                  startCreateNew();
                }
                setInspectorTab('edit');
              }}
            >
              {editMode === 'update' && detail ? `编辑 ${detail.record.record_code}` : '新建档案'}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={inspectorTab === 'history'}
              className={`vc-tab ${inspectorTab === 'history' ? 'vc-tab--active' : ''}`}
              onClick={() => {
                setInspectorTab('history');
                if (detail) void loadHistory(detail.record.record_code);
              }}
              disabled={!detail}
            >
              版本历史与回滚
            </button>
          </div>

          <ErrorNotice error={detailError} title="档案操作失败" />

          {inspectorTab === 'read' && (
            <>
              {detailLoading ? (
                <div className="vc-empty">正在读取档案详情…</div>
              ) : !detail ? (
                <div className="vc-empty">
                  在左侧点击任意档案即可查阅正文、双向关联与历史版本；或点击右上角“+ 新建档案”录入新记录。
                </div>
              ) : (
                <div className="vc-kb-dossier">
                  <div className="vc-kb-dossier__head">
                    <div>
                      <div className="vc-actions">
                        <span className="vc-kb-code">{detail.record.record_code}</span>
                        <span className="vc-badge vc-badge--neutral">{detail.record.category_slug}</span>
                        <StatusBadge status={detail.record.status} />
                        <span className="vc-badge vc-badge--info">
                          v{detail.record.current_version}
                        </span>
                        <span className="vc-badge vc-badge--neutral">
                          scope: {detail.record.scope_domain}
                        </span>
                      </div>
                      <h3 className="vc-kb-dossier__title">{detail.record.title}</h3>
                    </div>
                    <div className="vc-actions">
                      <button type="button" className="vc-btn vc-btn--ghost vc-btn--sm" disabled={recordActionBusy}
                        onClick={() => void handleRecordAction('trash', detail.record)}>移入回收站</button>
                      <button
                        type="button"
                        className="vc-btn vc-btn--secondary vc-btn--sm"
                        onClick={() => void handleCopyMcpUri(detail.record.record_code)}
                      >
                        {copiedUri === `kb://records/${detail.record.record_code}`
                          ? '已复制 MCP URI'
                          : '复制 MCP URI'}
                      </button>
                      <button
                        type="button"
                        className="vc-btn vc-btn--primary vc-btn--sm"
                        onClick={() => {
                          populateEditorFromRecord(detail);
                          setInspectorTab('edit');
                        }}
                      >
                        编辑此档案
                      </button>
                    </div>
                  </div>

                  <div className="vc-meta-row">
                    <span>录入/修订者：{detail.record.source_actor}</span>
                    <span>信任层级：{detail.record.source_trust_tier}</span>
                    <span>
                      向量：{detail.record.has_embedding ? detail.record.embedding_model : '未嵌入'}
                    </span>
                    <span>创建：{formatDateTime(detail.record.created_at)}</span>
                    <span>更新：{formatDateTime(detail.record.updated_at)}</span>
                  </div>

                  {detail.redirected_from && (
                    <div className="vc-alert vc-alert--info" role="status">
                      旧编号 <code className="vc-code-inline">{detail.redirected_from}</code> 已指向 <code className="vc-code-inline">{detail.record.record_code}</code>。
                    </div>
                  )}
                  {(detail.code_aliases?.length ?? 0) > 0 && (
                    <p className="vc-small vc-muted">旧编号 {detail.code_aliases?.join('、')}</p>
                  )}
                  {(detail.record.tags?.length ?? 0) > 0 && (
                    <div className="vc-actions">
                      {detail.record.tags.map((tag) => (
                        <button
                          key={tag}
                          type="button"
                          className="vc-kb-tag vc-kb-tag--clickable"
                          onClick={() => handleTagChipClick(tag)}
                        >
                          #{tag}
                        </button>
                      ))}
                    </div>
                  )}

                  {detail.record.summary && (
                    <div className="vc-alert vc-alert--info">
                      <div className="vc-alert__title">档案摘要</div>
                      <div className="vc-alert__body">{detail.record.summary}</div>
                    </div>
                  )}

                  <div className="vc-kb-dossier__body">
                    <KBMarkdown
                      content={detail.record.body_markdown ?? ''}
                      onSelectCode={(code) => void openRecord(code, 'read')}
                    />
                  </div>

                  <KBTimeline
                    key={detail.record.record_id} client={client} tenant={tenantArg} detail={detail}
                    onSelectCode={(code) => void openRecord(code)}
                    onAppend={(entry) => setDetail((current) => {
                      if (!current || current.record.record_id !== entry.record_id || current.entries?.some((item) => item.entry_id === entry.entry_id)) return current;
                      return { ...current, entries: [...(current.entries ?? []), entry] };
                    })}
                  />

                  {detail.record.metadata && Object.keys(detail.record.metadata).length > 0 && (
                    <details className="vc-details">
                      <summary>结构化元数据 (metadata JSON)</summary>
                      <pre className="vc-pre">{safeJsonPretty(detail.record.metadata)}</pre>
                    </details>
                  )}

                  {/* Bidirectional Links */}
                  <div className="vc-kb-links">
                    <div className="vc-card__head">
                      <h4 className="vc-card__title">
                        双向档案关联 ({detail.outgoing_links.length + detail.incoming_links.length})
                      </h4>
                    </div>

                    {detail.outgoing_links.length > 0 && (
                      <div className="vc-list">
                        <div className="vc-small vc-muted">引用 / 指向 (Outgoing)</div>
                        {detail.outgoing_links.map((lnk) => (
                          <div key={lnk.link_id} className="vc-kb-link-row">
                            <div className="vc-actions">
                              <span className="vc-badge vc-badge--info">{lnk.relation_type}</span>
                              <button
                                type="button"
                                className="vc-kb-ref-link"
                                onClick={() => void openRecord(lnk.peer_record_code, 'read')}
                              >
                                {lnk.peer_record_code}
                              </button>
                              <span>{lnk.peer_title}</span>
                              <StatusBadge status={lnk.peer_status} />
                              {lnk.note && <span className="vc-small vc-muted">({lnk.note})</span>}
                            </div>
                            <button
                              type="button"
                              className="vc-btn vc-btn--ghost vc-btn--sm"
                              disabled={linkBusy}
                              onClick={() =>
                                void handleManageLink(
                                  'remove',
                                  detail.record.record_code,
                                  lnk.peer_record_code,
                                  lnk.relation_type
                                )
                              }
                            >
                              移除
                            </button>
                          </div>
                        ))}
                      </div>
                    )}

                    {detail.incoming_links.length > 0 && (
                      <div className="vc-list">
                        <div className="vc-small vc-muted">反向引用 (Incoming Backlinks)</div>
                        {detail.incoming_links.map((lnk) => (
                          <div key={lnk.link_id} className="vc-kb-link-row">
                            <div className="vc-actions">
                              <span className="vc-badge vc-badge--purple">{lnk.relation_type}</span>
                              <button
                                type="button"
                                className="vc-kb-ref-link"
                                onClick={() => void openRecord(lnk.peer_record_code, 'read')}
                              >
                                {lnk.peer_record_code}
                              </button>
                              <span>{lnk.peer_title}</span>
                              <StatusBadge status={lnk.peer_status} />
                            </div>
                          </div>
                        ))}
                      </div>
                    )}

                    <form
                      className="vc-kb-link-form"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void handleManageLink(
                          'add',
                          detail.record.record_code,
                          linkDstCode,
                          linkRelType
                        );
                      }}
                    >
                      <input
                        className="vc-input vc-input--sm"
                        value={linkDstCode}
                        onChange={(e) => setLinkDstCode(e.target.value)}
                        placeholder="目标档案编号（如 PROJ-0001）"
                        required
                      />
                      <select
                        className="vc-select"
                        value={linkRelType}
                        onChange={(e) => setLinkRelType(e.target.value)}
                      >
                        {KB_RELATION_OPTIONS.map((opt) => (
                          <option key={opt.value} value={opt.value}>
                            {opt.label}
                          </option>
                        ))}
                      </select>
                      <input
                        className="vc-input vc-input--sm"
                        value={linkNote}
                        onChange={(e) => setLinkNote(e.target.value)}
                        placeholder="关联说明（可选）"
                      />
                      <button
                        type="submit"
                        className="vc-btn vc-btn--secondary vc-btn--sm"
                        disabled={linkBusy || !linkDstCode.trim()}
                      >
                        {linkBusy ? '处理中…' : '添加关联'}
                      </button>
                    </form>
                  </div>
                </div>
              )}
            </>
          )}

          {inspectorTab === 'edit' && (
            <form className="vc-kb-editor" onSubmit={handleSaveRecord}>
              <div className="vc-card__head">
                <h4 className="vc-card__title">
                  {editMode === 'create'
                    ? '新建知识档案卡片'
                    : `更新档案 ${detail?.record.record_code}（当前 v${detail?.record.current_version}）`}
                </h4>
                {editMode === 'update' && (
                  <button
                    type="button"
                    className="vc-btn vc-btn--ghost vc-btn--sm"
                    onClick={startCreateNew}
                  >
                    改为新建模式
                  </button>
                )}
              </div>

              <ErrorNotice error={formError} title="保存档案失败" />

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="kb-form-cat" className="vc-field-label">
                    所属分类
                  </label>
                  <select
                    id="kb-form-cat"
                    className="vc-select"
                    value={formCategory}
                    onChange={(e) => setFormCategory(e.target.value)}
                  >
                    {(taxonomy?.categories ?? []).map((cat) => (
                      <option key={cat.slug} value={cat.slug}>
                        [{cat.code_prefix}] {cat.name}
                      </option>
                    ))}
                  </select>
                </div>

                {editMode === 'create' && (
                  <div className="vc-field">
                    <label htmlFor="kb-form-code" className="vc-field-label">
                      档案编号（留空自动递增生成）
                    </label>
                    <input
                      id="kb-form-code"
                      className="vc-input"
                      value={formCode}
                      onChange={(e) => setFormCode(e.target.value.toUpperCase())}
                      placeholder="例如 TECH-0099"
                    />
                  </div>
                )}

                <div className="vc-field">
                  <label htmlFor="kb-form-status" className="vc-field-label">
                    档案状态
                  </label>
                  <select
                    id="kb-form-status"
                    className="vc-select"
                    value={formStatus}
                    onChange={(e) => setFormStatus(e.target.value)}
                  >
                    {KB_STATUS_OPTIONS.filter((o) => o.value !== '').map((opt) => (
                      <option key={opt.value} value={opt.value}>
                        {opt.label}
                      </option>
                    ))}
                  </select>
                </div>

                <div className="vc-field">
                  <label htmlFor="kb-form-scope" className="vc-field-label">
                    作用域 (Scope Domain)
                  </label>
                  <select
                    id="kb-form-scope"
                    className="vc-select"
                    value={formScope}
                    onChange={(e) => setFormScope(e.target.value)}
                  >
                    {KB_SCOPE_OPTIONS.map((sc) => (
                      <option key={sc} value={sc}>
                        {sc}
                      </option>
                    ))}
                  </select>
                </div>
              </div>

              <div className="vc-field">
                <label htmlFor="kb-form-title" className="vc-field-label">
                  档案标题
                </label>
                <input
                  id="kb-form-title"
                  className="vc-input"
                  value={formTitle}
                  onChange={(e) => setFormTitle(e.target.value)}
                  placeholder="简洁明确的档案标题"
                  required
                />
              </div>

              <div className="vc-field">
                <label htmlFor="kb-form-summary" className="vc-field-label">
                  一句话摘要（便于快速扫描与检索匹配）
                </label>
                <input
                  id="kb-form-summary"
                  className="vc-input"
                  value={formSummary}
                  onChange={(e) => setFormSummary(e.target.value)}
                  placeholder="概括这条档案的核心结论或用途"
                />
              </div>

              <div className="vc-field">
                <label htmlFor="kb-form-tags" className="vc-field-label">
                  标签（逗号分隔）
                </label>
                <input
                  id="kb-form-tags"
                  className="vc-input"
                  value={formTags}
                  onChange={(e) => setFormTags(e.target.value)}
                  placeholder="pg18, architecture, runbook"
                />
              </div>

              <div className="vc-field">
                <div className="vc-card__head">
                  <label htmlFor="kb-form-body" className="vc-field-label">
                    Markdown 正文（支持使用 [[TECH-0001]] 引用其他档案）
                  </label>
                  <button
                    type="button"
                    className="vc-btn vc-btn--ghost vc-btn--sm"
                    onClick={() => setFormPreview((p) => !p)}
                  >
                    {formPreview ? '返回编辑' : '预览排版'}
                  </button>
                </div>
                {formPreview ? (
                  <div className="vc-kb-preview-box">
                    <KBMarkdown content={formBody} />
                  </div>
                ) : (
                  <textarea
                    id="kb-form-body"
                    className="vc-textarea vc-textarea--mono vc-kb-body-input"
                    value={formBody}
                    onChange={(e) => setFormBody(e.target.value)}
                    placeholder="# 背景与结论&#10;..."
                    required
                  />
                )}
              </div>

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="kb-form-note" className="vc-field-label">
                    版本变更备注
                  </label>
                  <input
                    id="kb-form-note"
                    className="vc-input"
                    value={formNote}
                    onChange={(e) => setFormNote(e.target.value)}
                    placeholder="记录本次创建或修改的原因"
                  />
                </div>
                {editMode === 'create' && (
                  <div className="vc-field">
                    <label htmlFor="kb-form-related" className="vc-field-label">
                      初始关联档案编号（逗号分隔，可选）
                    </label>
                    <input
                      id="kb-form-related"
                      className="vc-input"
                      value={formRelated}
                      onChange={(e) => setFormRelated(e.target.value.toUpperCase())}
                      placeholder="TECH-0001, PROJ-0002"
                    />
                  </div>
                )}
              </div>

              <KBMetadataEditor fields={editorFields} raw={formMetadata} onChange={setFormMetadata} />

              <div className="vc-actions">
                <button type="submit" className="vc-btn vc-btn--primary" disabled={formBusy}>
                  {formBusy
                    ? '写入中…'
                    : editMode === 'create'
                      ? '写入档案库 (生成 v1)'
                      : `提交更新 (生成 v${(detail?.record.current_version ?? 0) + 1})`}
                </button>
                {detail && (
                  <button
                    type="button"
                    className="vc-btn vc-btn--secondary"
                    onClick={() => setInspectorTab('read')}
                  >
                    取消
                  </button>
                )}
              </div>
            </form>
          )}

          {inspectorTab === 'history' && detail && (
            <div className="vc-kb-history">
              <div className="vc-card__head">
                <h4 className="vc-card__title">
                  {detail.record.record_code} 版本时间线与回滚
                </h4>
                <button
                  type="button"
                  className="vc-btn vc-btn--secondary vc-btn--sm"
                  disabled={historyLoading}
                  onClick={() => void loadHistory(detail.record.record_code, diffFrom, diffTo)}
                >
                  {historyLoading ? '加载中…' : '刷新历史'}
                </button>
              </div>

              {historyResult && (
                <>
                  <div className="vc-kb-diff-controls">
                    <select
                      className="vc-select"
                      aria-label="对比起始版本"
                      value={diffFrom}
                      onChange={(e) => setDiffFrom(Number(e.target.value))}
                    >
                      <option value={0}>选择起始版本</option>
                      {historyResult.versions.map((v) => (
                        <option key={v.version_id} value={v.version_no}>
                          v{v.version_no} ({v.change_note || '无备注'})
                        </option>
                      ))}
                    </select>
                    <span className="vc-muted">→</span>
                    <select
                      className="vc-select"
                      aria-label="对比目标版本"
                      value={diffTo}
                      onChange={(e) => setDiffTo(Number(e.target.value))}
                    >
                      <option value={0}>选择目标版本</option>
                      {historyResult.versions.map((v) => (
                        <option key={v.version_id} value={v.version_no}>
                          v{v.version_no} ({v.change_note || '无备注'})
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      className="vc-btn vc-btn--secondary vc-btn--sm"
                      disabled={historyLoading || diffFrom <= 0 || diffTo <= 0}
                      onClick={() => void loadHistory(detail.record.record_code, diffFrom, diffTo)}
                    >
                      计算 Diff
                    </button>
                  </div>

                  {historyResult.unified_diff ? (
                    <div className="vc-diff" aria-label="版本 Unified Diff">
                      {historyResult.unified_diff.split('\n').map((line, i) => (
                        <div key={i} className={diffLineClass(line)}>
                          {line || ' '}
                        </div>
                      ))}
                    </div>
                  ) : (
                    <div className="vc-empty">
                      {historyResult.versions.length < 2
                        ? '当前仅存在 v1 初始版本，暂无差异可对比。'
                        : '所选两个版本内容完全一致，或点击版本行“对比当前”查看差异。'}
                    </div>
                  )}

                  <div className="vc-list">
                    {historyResult.versions.map((ver) => {
                      const isCurrent = ver.version_no === historyResult.current_version;
                      return (
                        <div key={ver.version_id} className="vc-item-card">
                          <div className="vc-item-card__top">
                            <div className="vc-actions">
                              <span className="vc-badge vc-badge--info">v{ver.version_no}</span>
                              {isCurrent && <span className="vc-badge vc-badge--ok">当前版本</span>}
                              {ver.rolled_back_from_version && (
                                <span className="vc-badge vc-badge--purple">
                                  回滚自 v{ver.rolled_back_from_version}
                                </span>
                              )}
                              <strong>{ver.title}</strong>
                            </div>
                            <div className="vc-actions">
                              {!isCurrent && (
                                <>
                                  <button
                                    type="button"
                                    className="vc-btn vc-btn--ghost vc-btn--sm"
                                    onClick={() => {
                                      setDiffFrom(ver.version_no);
                                      setDiffTo(historyResult.current_version);
                                      void loadHistory(
                                        detail.record.record_code,
                                        ver.version_no,
                                        historyResult.current_version
                                      );
                                    }}
                                  >
                                    对比当前
                                  </button>
                                  <button
                                    type="button"
                                    className="vc-btn vc-btn--danger vc-btn--sm"
                                    onClick={() => {
                                      setRollbackReason(`从 v${historyResult.current_version} 回滚至 v${ver.version_no}`);
                                      setRollbackTarget(ver.version_no);
                                    }}
                                  >
                                    回滚到此版本
                                  </button>
                                </>
                              )}
                            </div>
                          </div>
                          <div className="vc-meta-row">
                            <span>操作者：{ver.editor_actor}</span>
                            <span>信任层：{ver.source_trust_tier}</span>
                            <span>状态：{ver.status}</span>
                            <span>时间：{formatDateTime(ver.created_at)}</span>
                          </div>
                          {ver.change_note && (
                            <div className="vc-small">变更说明：{ver.change_note}</div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </>
              )}
            </div>
          )}
        </section>}
      </div>
      )}

      {paletteRequest > 0 && <KBCommandPalette onClose={onPaletteClose} onSubmit={handlePaletteSubmit} />}
      {showBundle && <KBBundleModal client={client} tenant={tenantArg} categories={categories}
        initialCategory={draft.category_slug ?? ''} onClose={() => setShowBundle(false)} onImported={refreshArchives} />}
      <ConfirmDialog
        open={purgeRecord !== null}
        title="彻底清除档案"
        actionLabel="彻底清除"
        impactItems={[
          `目标档案 ${purgeRecord?.record_code ?? ''} ${purgeRecord?.title ?? ''}`,
          '永久清除档案及其版本、时间线和关联。此操作无法撤销。',
        ]}
        danger busy={recordActionBusy}
        onConfirm={() => { if (purgeRecord) void handleRecordAction('purge', purgeRecord); }}
        onCancel={() => setPurgeRecord(null)}
      />

      <ConfirmDialog
        open={rollbackTarget !== null}
        title={`确认无损回滚 ${detail?.record.record_code ?? ''}`}
        actionLabel={`回滚至 v${rollbackTarget ?? ''}`}
        danger
        busy={rollbackBusy}
        warningText="回滚不会删除任何历史记录，而是将目标版本的全部字段与正文作为最新版本号 (N+1) 写入档案。"
        impactItems={[
          `目标档案：${detail?.record.record_code ?? ''} (${detail?.record.title ?? ''})`,
          `回滚目标：v${rollbackTarget ?? ''} → 将生成新版本 v${(detail?.record.current_version ?? 0) + 1}`,
          `原因备注：${rollbackReason || '无'}`,
        ]}
        onConfirm={() => void handleConfirmRollback()}
        onCancel={() => {
          if (!rollbackBusy) setRollbackTarget(null);
        }}
      />
    </div>
  );
};
