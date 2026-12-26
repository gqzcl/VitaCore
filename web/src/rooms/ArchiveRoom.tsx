import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { VitaCtx } from '../App';
import type {
  KBCategory,
  KBEntryKind,
  KBGraphResult,
  KBProposalStatus,
  KBRecordDetail,
  KBRecordHistoryResult,
  KBRecordWriteResult,
  KBSearchHit,
  KBSearchMode,
  KBTagCount,
  KBWriteProposal,
  PersonaMode,
} from '../api/types';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { BundleModal } from '../components/kb/BundleModal';
import { CategoryManagerModal } from '../components/kb/CategoryManagerModal';
import { KBGraphSVG } from '../components/kb/KBGraphSVG';
import { RecordEditorModal } from '../components/kb/RecordEditorModal';
import { SCOPES, tagLabel } from '../data/model';
import { KBMarkdown } from '../lib/kbMarkdown';
import { parseKBQuery } from '../lib/kbQueryParser';
import { batchPurgeRecords } from '../lib/kbTrashBatch';

type ViewTab = 'list' | 'graph' | 'proposals' | 'trash';
type DetailTab = 'body' | 'entries' | 'history';

type PendingConfirm =
  | { kind: 'purge'; code: string; title: string }
  | { kind: 'batch-purge'; items: Array<{ code: string; title: string }> }
  | { kind: 'proposal'; proposal: KBWriteProposal; action: 'approve' | 'reject'; note: string }
  | { kind: 'rollback'; code: string; version: number; reason: string };

const ENTRY_KINDS: Array<{ id: KBEntryKind; label: string }> = [
  { id: 'log', label: '日志 log' },
  { id: 'note', label: '笔记 note' },
  { id: 'milestone', label: '里程碑 milestone' },
  { id: 'incident', label: '事故 incident' },
];

const RELATIONS = ['related', 'references', 'depends_on', 'supersedes', 'part_of'];
const PAGE_SIZE_OPTIONS = [10, 20, 30, 50] as const;
const DEFAULT_PAGE_SIZE = 10;

function buildPageItems(current: number, total: number): Array<number | 'ellipsis'> {
  if (total <= 7) {
    return Array.from({ length: total }, (_, i) => i + 1);
  }
  const items: Array<number | 'ellipsis'> = [1];
  const winStart = Math.max(2, current - 1);
  const winEnd = Math.min(total - 1, current + 1);
  if (winStart > 2) items.push('ellipsis');
  for (let p = winStart; p <= winEnd; p++) items.push(p);
  if (winEnd < total - 1) items.push('ellipsis');
  items.push(total);
  return items;
}

function fmtTime(iso?: string) {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getFullYear()}.${String(d.getMonth() + 1).padStart(2, '0')}.${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

function fmtDate(iso?: string) {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getFullYear()}.${String(d.getMonth() + 1).padStart(2, '0')}.${String(d.getDate()).padStart(2, '0')}`;
}

export function ArchiveRoom({ ctx }: { ctx: VitaCtx }) {
  const { source, mode } = ctx;

  const [categories, setCategories] = useState<KBCategory[]>([]);
  const [topTags, setTopTags] = useState<KBTagCount[]>([]);
  const [view, setView] = useState<ViewTab>(() => window.location.hash === '#/archive?view=proposals' ? 'proposals' : 'list');

  // 检索与筛选条件
  const [rawQuery, setRawQuery] = useState('');
  const [submittedQuery, setSubmittedQuery] = useState('');
  const [searchMode, setSearchMode] = useState<KBSearchMode | ''>('');
  const [sortBy, setSortBy] = useState('relevance');
  const [catFilter, setCatFilter] = useState('');
  const [tagFilter, setTagFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [scopeFilter, setScopeFilter] = useState('');
  const [attrFilters, setAttrFilters] = useState<Record<string, string>>({});

  // 列表结果与分页
  const [hits, setHits] = useState<KBSearchHit[]>([]);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState<number>(DEFAULT_PAGE_SIZE);
  const [totalCount, setTotalCount] = useState(0);
  const [totalIsExact, setTotalIsExact] = useState(true);
  const [hasMore, setHasMore] = useState(false);
  const [latencyMs, setLatencyMs] = useState(0);
  const [degradedSemantic, setDegradedSemantic] = useState(false);
  const [searchModeUsed, setSearchModeUsed] = useState('browse');
  const [listBusy, setListBusy] = useState(false);

  // 图谱 / 提案 / 回收站
  const [graphData, setGraphData] = useState<KBGraphResult | null>(null);
  const [graphError, setGraphError] = useState('');
  const [graphCenter, setGraphCenter] = useState('');
  const [centerInput, setCenterInput] = useState('');
  const graphSeq = useRef(0);
  const [pendingCount, setPendingCount] = useState(0);
  const proposalSeq = useRef(0);
  const [proposals, setProposals] = useState<KBWriteProposal[]>([]);
  const [propStatus, setPropStatus] = useState<KBProposalStatus | ''>('pending');
  const [reviewNotes, setReviewNotes] = useState<Record<string, string>>({});
  const [trashHits, setTrashHits] = useState<KBSearchHit[]>([]);
  const [trashTotal, setTrashTotal] = useState(0);
  const [selectedTrashCodes, setSelectedTrashCodes] = useState<string[]>([]);
  const selectAllTrashRef = useRef<HTMLInputElement>(null);

  // 档案详情抽屉
  const [detail, setDetail] = useState<KBRecordDetail | null>(null);
  const [detailLoadingCode, setDetailLoadingCode] = useState<string | null>(null);
  const [detailTab, setDetailTab] = useState<DetailTab>('body');
  const [history, setHistory] = useState<KBRecordHistoryResult | null>(null);
  const [cmpFrom, setCmpFrom] = useState<number>(1);
  const [cmpTo, setCmpTo] = useState<number>(2);
  const [rollbackReason, setRollbackReason] = useState('');
  const [rawResource, setRawResource] = useState<string | null>(null);

  const historySeqRef = useRef(0);
  const searchSeqRef = useRef(0);
  const detailSeqRef = useRef(0);
  const mainRef = useRef<HTMLElement>(null);

  // 详情页行内表单
  const [entryKind, setEntryKind] = useState<KBEntryKind>('log');
  const [entryText, setEntryText] = useState('');
  const [linkDst, setLinkDst] = useState('');
  const [linkRel, setLinkRel] = useState('related');
  const [linkNote, setLinkNote] = useState('');

  // 弹窗与反馈
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingRec, setEditingRec] = useState<KBRecordDetail['record'] | null>(null);
  const [catMgrOpen, setCatMgrOpen] = useState(false);
  const [bundleOpen, setBundleOpen] = useState(false);
  const [confirm, setConfirm] = useState<PendingConfirm | null>(null);
  const [actionBusy, setActionBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [err, setErr] = useState('');

  const parsedQuery = useMemo(() => parseKBQuery(submittedQuery), [submittedQuery]);
  const categoryMap = useMemo(() => new Map(categories.map((c) => [c.slug, c])), [categories]);

  const closeDetail = useCallback(() => {
    detailSeqRef.current += 1;
    setDetail(null);
    setDetailLoadingCode(null);
    setRawResource(null);
    setHistory(null);
  }, []);

  const loadTaxonomy = useCallback(async () => {
    try {
      const res = await source.kbListCategories();
      setCategories(res.categories);
      setTopTags(res.top_tags);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  }, [source]);

  const openRecord = useCallback(
    async (code: string, opts?: { preserveTab?: boolean }) => {
      const seq = ++detailSeqRef.current;
      setErr('');
      setRawResource(null);
      setDetailLoadingCode(code);
      if (!opts?.preserveTab) {
        setHistory(null);
        setDetailTab('body');
      }
      try {
        const res = await source.kbGetRecord(code, mode);
        if (seq !== detailSeqRef.current) return;
        setDetail(res);
      } catch (e) {
        if (seq !== detailSeqRef.current) return;
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        if (seq === detailSeqRef.current) {
          setDetailLoadingCode(null);
        }
      }
    },
    [source, mode]
  );

  const runSearch = useCallback(
    async (targetPage = page) => {
      const seq = ++searchSeqRef.current;
      const safePage = Math.max(1, targetPage);
      const offset = (safePage - 1) * pageSize;
      setListBusy(true);
      setErr('');
      try {
        const parsed = parseKBQuery(submittedQuery);
        if (parsed.code) {
          void openRecord(parsed.code);
        }
        const effectiveMode: PersonaMode = parsed.filters.mode ?? mode;
        const cleanAttrs = Object.fromEntries(
          Object.entries({ ...attrFilters, ...(parsed.filters.metadata_filters ?? {}) }).filter(([, v]) => v.trim())
        );
        const tags = Array.from(new Set([...(parsed.filters.tags ?? []), ...(tagFilter ? [tagFilter] : [])]));

        const res = await source.kbSearch({
          query: parsed.code ? parsed.code : parsed.query,
          search_mode: parsed.code ? 'exact_code' : (searchMode || parsed.filters.search_mode || undefined),
          category_slug: parsed.filters.category_slug ?? (catFilter || undefined),
          tags: tags.length ? tags : undefined,
          status: parsed.filters.status ?? (statusFilter || undefined),
          scope_domain: parsed.filters.scope_domain ?? (scopeFilter || undefined),
          metadata_filters: Object.keys(cleanAttrs).length ? cleanAttrs : undefined,
          deleted_mode: 'active',
          sort_by: sortBy,
          limit: pageSize,
          offset,
          mode: effectiveMode,
        });

        if (seq !== searchSeqRef.current) return;
        if (safePage > 1 && res.items.length === 0) {
          const fallbackPage = Math.max(1, Math.ceil(res.total_count / pageSize));
          setPage(fallbackPage);
          return;
        }
        setHits(res.items);
        setTotalCount(res.total_count);
        setTotalIsExact(res.total_is_exact !== false);
        setHasMore(Boolean(res.has_more));
        setLatencyMs(res.latency_ms);
        setDegradedSemantic(res.degraded_semantic);
        setSearchModeUsed(res.search_mode_used);
      } catch (e) {
        if (seq !== searchSeqRef.current) return;
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        if (seq === searchSeqRef.current) {
          setListBusy(false);
        }
      }
    },
    [submittedQuery, mode, attrFilters, tagFilter, searchMode, catFilter, statusFilter, scopeFilter, sortBy, page, pageSize, source, openRecord]
  );

  const selectCategory = useCallback(
    (slug: string) => {
      setCatFilter(slug);
      setAttrFilters({});
      setPage(1);
      setView('list');
      closeDetail();
      const parsed = parseKBQuery(submittedQuery);
      if (parsed.code || parsed.filters.category_slug) {
        setRawQuery('');
        setSubmittedQuery('');
      }
    },
    [submittedQuery, closeDetail]
  );

  const toggleTag = useCallback(
    (tag: string) => {
      setTagFilter((cur) => (cur === tag ? '' : tag));
      setPage(1);
      setView('list');
      closeDetail();
      const parsed = parseKBQuery(submittedQuery);
      if (parsed.code) {
        setRawQuery('');
        setSubmittedQuery('');
      }
    },
    [submittedQuery, closeDetail]
  );

  const clearAllFilters = useCallback(() => {
    setCatFilter('');
    setTagFilter('');
    setStatusFilter('');
    setScopeFilter('');
    setAttrFilters({});
    setRawQuery('');
    setSubmittedQuery('');
    setPage(1);
    setView('list');
    closeDetail();
  }, [closeDetail]);

  const goToPage = useCallback((nextPage: number) => {
    setPage(Math.max(1, nextPage));
    const el = mainRef.current;
    if (el) {
      const rect = el.getBoundingClientRect();
      if (rect.top < 72) {
        window.scrollTo({ top: Math.max(0, window.scrollY + rect.top - 76), behavior: 'smooth' });
      }
    }
  }, []);

  const loadProposals = useCallback(async () => {
    const seq = ++proposalSeq.current;
    try {
      const res = await source.kbListProposals(propStatus, mode);
      if (seq !== proposalSeq.current) return;
      setProposals(res.proposals ?? []);
      if (propStatus === 'pending') setPendingCount(res.proposals?.length ?? 0);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  }, [source, propStatus, mode]);

  const loadTrash = useCallback(async () => {
    try {
      const res = await source.kbSearch({ deleted_mode: 'only_deleted', sort_by: 'updated_desc', limit: 100, mode });
      setTrashHits(res.items);
      setTrashTotal(res.total_count);
      const validCodes = new Set(res.items.map((h) => h.record.record_code));
      setSelectedTrashCodes((prev) => prev.filter((code) => validCodes.has(code)));
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  }, [source, mode]);

  const loadGraph = useCallback(async () => {
    const seq = ++graphSeq.current;
    setGraphError('');
    try {
      const res = await source.kbLinkGraph({
        center_code: graphCenter || undefined,
        category_slug: catFilter || undefined,
        mode,
      });
      if (seq === graphSeq.current) setGraphData(res);
    } catch (e) {
      if (seq !== graphSeq.current) return;
      setGraphData(null);
      setGraphError(e instanceof Error ? e.message : String(e));
    }
  }, [source, graphCenter, catFilter, mode]);

  useEffect(() => {
    closeDetail();
    setPage(1);
    setSelectedTrashCodes([]);
  }, [source, mode, closeDetail]);

  useEffect(() => {
    if (!detail && !detailLoadingCode) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !editorOpen && !catMgrOpen && !bundleOpen && !confirm) {
        closeDetail();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [detail, detailLoadingCode, editorOpen, catMgrOpen, bundleOpen, confirm, closeDetail]);

  useEffect(() => {
    void loadTaxonomy();
  }, [loadTaxonomy]);

  useEffect(() => {
    void runSearch(page);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source, mode, submittedQuery, catFilter, tagFilter, statusFilter, scopeFilter, searchMode, sortBy, attrFilters, page, pageSize]);

  useEffect(() => {
    if (view === 'proposals') void loadProposals();
    if (view === 'trash') void loadTrash();
    if (view === 'graph') void loadGraph();
  }, [view, loadProposals, loadTrash, loadGraph]);

  // 初次加载待审提案计数
  useEffect(() => {
    let active = true;
    source
      .kbListProposals('pending', mode)
      .then((r) => { if (active) setPendingCount(r.proposals?.length ?? 0); })
      .catch(() => {});
    return () => { active = false; };
  }, [source, mode]);

  // 响应全局 Cmd/Ctrl+K 跳转意图
  useEffect(() => {
    if (!ctx.pendingArchiveIntent) return;
    const intent = ctx.pendingArchiveIntent;
    ctx.clearArchiveIntent();
    setPage(1);
    setView('list');
    if (intent.code) {
      setRawQuery(intent.code);
      setSubmittedQuery(intent.code);
      void openRecord(intent.code);
    } else if (intent.query !== undefined) {
      setRawQuery(intent.query);
      setSubmittedQuery(intent.query);
    }
  }, [ctx, openRecord]);

  const loadHistory = async (code: string, fromV?: number, toV?: number) => {
    const request = ++historySeqRef.current;
    const detailSeq = detailSeqRef.current;
    try {
      const res = await source.kbRecordHistory(code, mode, fromV, toV);
      if (request !== historySeqRef.current || detailSeq !== detailSeqRef.current) return;
      setHistory(res);
      setCmpFrom(res.compare_from ?? Math.max(1, res.current_version - 1));
      setCmpTo(res.compare_to ?? res.current_version);
    } catch (e) {
      if (request !== historySeqRef.current || detailSeq !== detailSeqRef.current) return;
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const refreshAll = async (focusCode?: string) => {
    await Promise.all([loadTaxonomy(), runSearch(page)]);
    if (view === 'proposals') await loadProposals();
    if (view === 'trash') await loadTrash();
    if (view === 'graph') await loadGraph();
    if (focusCode) await openRecord(focusCode);
  };

  const handleSaved = (res: KBRecordWriteResult) => {
    if (res.pending_review) {
      setNotice(`已进入待审提案队列 (${res.staged_proposal_id})，等待人类管理员审批。`);
      void loadProposals();
    } else {
      setNotice(
        `已保存档案 ${res.record.record_code} (v${res.record.current_version})${res.redacted_secrets ? ` · 脱敏 ${res.redacted_secrets} 处` : ''}`
      );
      void refreshAll(res.record.record_code);
    }
  };

  const appendEntry = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!detail || !entryText.trim()) return;
    setActionBusy(true);
    setErr('');
    try {
      const res = await source.kbAppendEntry({
        record_code: detail.record.record_code,
        entry_kind: entryKind,
        entry_text: entryText.trim(),
      });
      setEntryText('');
      if (res.pending_review) {
        setNotice(`时间线追加已暂存提案 (${res.staged_proposal_id})，等待审批。`);
      } else {
        setNotice(`已追加至 ${res.record_code} 时间线。`);
        await openRecord(detail.record.record_code, { preserveTab: true });
      }
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
    } finally {
      setActionBusy(false);
    }
  };

  const manageLink = async (action: 'add' | 'remove', dstCode: string, relType = linkRel) => {
    if (!detail || !dstCode.trim()) return;
    setActionBusy(true);
    setErr('');
    try {
      const res = await source.kbManageLinks({
        action,
        src_code: detail.record.record_code,
        dst_code: dstCode.trim().toUpperCase(),
        relation_type: relType,
        note: linkNote.trim() || undefined,
      });
      if (action === 'add') {
        setLinkDst('');
        setLinkNote('');
      }
      if (res.pending_review) {
        setNotice(`关联变更受安全阀保护，已入提案 (${res.staged_proposal_id})。`);
      } else {
        setNotice(`${action === 'add' ? '已建立' : '已移除'} ${res.src_code} → ${res.dst_code} (${res.relation_type})`);
        await openRecord(detail.record.record_code);
      }
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
    } finally {
      setActionBusy(false);
    }
  };

  const softDelete = async (code: string) => {
    setActionBusy(true);
    setErr('');
    try {
      const res = await source.kbDeleteRecord(code, false);
      if (res.pending_review) {
        setNotice(`软删除已入待审提案 (${res.staged_proposal_id})。`);
      } else {
        setNotice(`已将 ${res.record_code} 移入回收站。`);
        setDetail(null);
        await refreshAll();
      }
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
    } finally {
      setActionBusy(false);
    }
  };

  const restoreRecord = async (code: string) => {
    setActionBusy(true);
    setErr('');
    try {
      const rec = await source.kbRestoreRecord(code);
      setSelectedTrashCodes((prev) => prev.filter((c) => c !== rec.record_code));
      setNotice(`已从回收站恢复 ${rec.record_code}。`);
      await refreshAll(rec.record_code);
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
    } finally {
      setActionBusy(false);
    }
  };

  const runConfirmed = async () => {
    if (!confirm) return;
    setActionBusy(true);
    setErr('');
    try {
      if (confirm.kind === 'purge') {
        const res = await source.kbDeleteRecord(confirm.code, true);
        setSelectedTrashCodes((prev) => prev.filter((c) => c !== res.record_code));
        setNotice(`已永久清除档案 ${res.record_code}。`);
        setConfirm(null);
        await refreshAll();
      } else if (confirm.kind === 'batch-purge') {
        setNotice('');
        const res = await batchPurgeRecords(
          confirm.items.map((it) => it.code),
          (code) => source.kbDeleteRecord(code, true)
        );
        setConfirm(null);
        if (res.succeeded.length > 0) {
          const removed = new Set(res.succeeded);
          setSelectedTrashCodes((prev) => prev.filter((c) => !removed.has(c)));
        }
        if (res.failed.length === 0) {
          setNotice(`已批量永久清除 ${res.succeeded.length} 条档案（${res.succeeded.join('、')}）。`);
        } else {
          if (res.succeeded.length > 0) {
            setNotice(`已清除 ${res.succeeded.length} 条档案（${res.succeeded.join('、')}），另有 ${res.failed.length} 条未清除。`);
          }
          const detailMsg = res.failed.map((f) => `${f.code}: ${f.message}`).join('；');
          setErr(
            res.abortedByAuth
              ? `批量清除因缺少管理员凭据中止：${detailMsg}`
              : `部分档案清除失败：${detailMsg}`
          );
        }
        await refreshAll();
      } else if (confirm.kind === 'proposal') {
        const res = await source.kbReviewProposal(confirm.proposal.proposal_id, confirm.action, confirm.note);
        setNotice(`提案 ${res.proposal.proposal_id} 已${confirm.action === 'approve' ? '批准执行' : '驳回'}。`);
        setConfirm(null);
        await refreshAll(res.applied?.record.record_code ?? res.applied_log?.record_code);
      } else if (confirm.kind === 'rollback') {
        const res = await source.kbRollbackRecord(confirm.code, confirm.version, confirm.reason);
        setConfirm(null);
        if (res.pending_review) {
          setNotice(`回滚提案已暂存 (${res.staged_proposal_id})，等待审批。`);
        } else {
          setNotice(`已无损回滚 ${res.record.record_code} 至 v${confirm.version}（生成 v${res.record.current_version}）。`);
          await refreshAll(res.record.record_code);
          await loadHistory(res.record.record_code);
        }
      }
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
      setConfirm(null);
    } finally {
      setActionBusy(false);
    }
  };

  const activeCategory = categories.find((c) => c.slug === catFilter);

  const trashCodeSet = useMemo(() => new Set(selectedTrashCodes), [selectedTrashCodes]);
  const visibleTrashCodes = useMemo(() => trashHits.map((h) => h.record.record_code), [trashHits]);
  const selectedTrashItems = useMemo(
    () => trashHits.filter((h) => trashCodeSet.has(h.record.record_code)),
    [trashHits, trashCodeSet]
  );
  const allTrashSelected = visibleTrashCodes.length > 0 && selectedTrashItems.length === visibleTrashCodes.length;
  const someTrashSelected = selectedTrashItems.length > 0 && !allTrashSelected;

  useEffect(() => {
    if (selectAllTrashRef.current) {
      selectAllTrashRef.current.indeterminate = someTrashSelected;
    }
  }, [someTrashSelected]);

  const toggleTrashSelect = (code: string) => {
    setSelectedTrashCodes((prev) =>
      prev.includes(code) ? prev.filter((c) => c !== code) : [...prev, code]
    );
  };

  const toggleSelectAllTrash = () => {
    if (allTrashSelected) {
      setSelectedTrashCodes([]);
    } else {
      setSelectedTrashCodes(visibleTrashCodes);
    }
  };

  const totalArchives = categories.reduce((s, c) => s + c.record_count, 0);
  const hasActiveAttrs = Object.values(attrFilters).some((v) => v.trim());
  const hasActiveFilters = Boolean(catFilter || tagFilter || statusFilter || scopeFilter || submittedQuery.trim() || hasActiveAttrs);
  const drawerOpen = Boolean(detail || detailLoadingCode);

  return (
    <div className="archive-room">
      <header className="room-head">
        <div>
          <div className="eyebrow">KB · 个人与 Agent 共享知识档案库 · 跨标签检索</div>
          <h1>显式整理的知识，人与 Agent 同源维护</h1>
          <p className="lead">
            每篇档案自带发号器编号、动态属性模板、Markdown 双链、时间线追加日志与不可变版本 Diff；受保护分类自动触发写入安全阀，绝不绕过人类审批。
          </p>
        </div>
        <div className="archive-head-actions">
          <div className="archive-stats">
            <span><b>{categories.length}</b> 分类</span>
            <span><b>{totalArchives}</b> 档案</span>
            <span><b>{pendingCount}</b> 待审</span>
          </div>
          <div className="archive-btns">
            <button type="button" className="btn-ghost" onClick={() => setCatMgrOpen(true)}>
              分类与安全阀
            </button>
            <button type="button" className="btn-ghost" onClick={() => setBundleOpen(true)}>
              导入 / 导出
            </button>
            <button
              type="button"
              className="btn-ink"
              onClick={() => {
                setEditingRec(null);
                setEditorOpen(true);
              }}
            >
              + 新建档案
            </button>
          </div>
        </div>
      </header>

      <div className="kb-toolbar">
        <form
          className="kb-search-form"
          onSubmit={(e) => {
            e.preventDefault();
            setPage(1);
            setSubmittedQuery(rawQuery);
            setView('list');
          }}
        >
          <input
            value={rawQuery}
            onChange={(e) => setRawQuery(e.target.value)}
            placeholder="检索关键词、编号 (TECH-0001) 或组合语法：cat:tech tag:pg18 attr:environment=prod"
            aria-label="检索知识档案库"
          />
          <select value={searchMode} onChange={(e) => { setSearchMode(e.target.value as KBSearchMode | ''); setPage(1); }} aria-label="检索模式">
            <option value="">自动模式</option>
            <option value="hybrid">hybrid · 混合 RRF</option>
            <option value="lexical">lexical · 词法/trgm</option>
            <option value="semantic">semantic · 向量语义</option>
            <option value="exact_code">exact_code · 精确编号</option>
          </select>
          <select value={sortBy} onChange={(e) => { setSortBy(e.target.value); setPage(1); }} aria-label="排序">
            <option value="relevance">相关度</option>
            <option value="updated_desc">最近更新</option>
            <option value="created_desc">最新创建</option>
            <option value="code_asc">编号升序</option>
          </select>
          <button type="submit" className="btn-ink" disabled={listBusy}>
            {listBusy ? '检索中…' : '检索'}
          </button>
          <button type="button" className="btn-ghost" onClick={ctx.openPalette} title="Cmd/Ctrl+K">
            ⌘K
          </button>
        </form>

        <div className="kb-view-tabs" role="tablist" aria-label="档案库视图">
          <button type="button" role="tab" aria-selected={view === 'list'} className={view === 'list' ? 'on' : ''} onClick={() => setView('list')}>
            索引列表 ({totalCount})
          </button>
          <button type="button" role="tab" aria-selected={view === 'graph'} className={view === 'graph' ? 'on' : ''} onClick={() => setView('graph')}>
            关联图谱
          </button>
          <button type="button" role="tab" aria-selected={view === 'proposals'} className={view === 'proposals' ? 'on' : ''} onClick={() => setView('proposals')}>
            待审提案 ({pendingCount})
          </button>
          <button type="button" role="tab" aria-selected={view === 'trash'} className={view === 'trash' ? 'on' : ''} onClick={() => setView('trash')}>
            回收站
          </button>
        </div>
      </div>

      {parsedQuery.errors.length > 0 && <div className="err-box">{parsedQuery.errors.join(' ')}</div>}
      {notice && <div className="notice-box">{notice}</div>}
      {err && <div className="err-box">{err}</div>}

      <div className="kb-workspace">
        <aside className="kb-rail">
          <div className="rail-block">
            <div className="sec-mini-h">
              <span>分类目录</span>
              {catFilter && (
                <button type="button" className="link" onClick={() => selectCategory('')}>
                  清除
                </button>
              )}
            </div>
            <div className="cat-list">
              <button type="button" className={catFilter === '' ? 'on' : ''} onClick={() => selectCategory('')}>
                <span>全部档案</span>
                <b>{totalArchives}</b>
              </button>
              {categories.map((c) => (
                <button
                  type="button"
                  key={c.slug}
                  className={catFilter === c.slug ? 'on' : ''}
                  onClick={() => selectCategory(c.slug)}
                >
                  <span>
                    <code>{c.code_prefix}</code> {c.name}
                    {c.agent_write_policy === 'pending_review' && <i className="valve-dot" title="pending_review 安全阀" />}
                  </span>
                  <b>{c.record_count}</b>
                </button>
              ))}
            </div>
          </div>

          {topTags.length > 0 && (
            <div className="rail-block">
              <div className="sec-mini-h">
                <span>高频标签</span>
                {tagFilter && <button type="button" className="link" onClick={() => toggleTag('')}>清除</button>}
              </div>
              <div className="tag-cloud">
                {topTags.slice(0, 18).map((t) => (
                  <button
                    type="button"
                    key={t.tag}
                    className={tagFilter === t.tag ? 'on' : ''}
                    onClick={() => toggleTag(t.tag)}
                  >
                    #{t.tag} <small>{t.count}</small>
                  </button>
                ))}
              </div>
            </div>
          )}

          <div className="rail-block">
            <div className="sec-mini-h"><span>状态与情境标签</span></div>
            <div className="rail-selects">
              <select value={statusFilter} onChange={(e) => { setStatusFilter(e.target.value); setPage(1); setView('list'); }} aria-label="状态过滤">
                <option value="">全部状态</option>
                <option value="active">active</option>
                <option value="draft">draft</option>
                <option value="deprecated">deprecated</option>
                <option value="archived">archived</option>
              </select>
              <select value={scopeFilter} onChange={(e) => { setScopeFilter(e.target.value); setPage(1); setView('list'); }} aria-label="情境标签过滤">
                <option value="">全部情境标签</option>
                {SCOPES.map((s) => (
                  <option key={s.id} value={s.id}>{s.label}</option>
                ))}
              </select>
            </div>
          </div>

          {activeCategory && activeCategory.field_schema && activeCategory.field_schema.length > 0 && (
            <div className="rail-block">
              <div className="sec-mini-h"><span>{activeCategory.name}属性筛选</span></div>
              <div className="rail-attrs">
                {activeCategory.field_schema.map((f) => (
                  <label key={f.key}>
                    <span>{f.label}</span>
                    {f.type === 'enum' ? (
                      <select
                        value={attrFilters[f.key] ?? ''}
                        onChange={(e) => {
                          setAttrFilters((p) => ({ ...p, [f.key]: e.target.value }));
                          setPage(1);
                        }}
                      >
                        <option value="">不限</option>
                        {(f.options ?? []).map((o) => (
                          <option key={o} value={o}>{o}</option>
                        ))}
                      </select>
                    ) : (
                      <input
                        value={attrFilters[f.key] ?? ''}
                        placeholder={f.placeholder || f.key}
                        onChange={(e) => {
                          setAttrFilters((p) => ({ ...p, [f.key]: e.target.value }));
                          setPage(1);
                        }}
                      />
                    )}
                  </label>
                ))}
              </div>
            </div>
          )}
        </aside>

        <section ref={mainRef} className="kb-main">
          {view === 'list' && (
            <>
              <div className="kb-active-bar">
                <div className="kb-active-filters">
                  {activeCategory ? (
                    <span className="kb-filter-chip on">
                      <code>{activeCategory.code_prefix}</code> {activeCategory.name}
                      <button type="button" aria-label="清除分类筛选" onClick={() => selectCategory('')}>×</button>
                    </span>
                  ) : (
                    <span className="kb-filter-chip">全部档案</span>
                  )}
                  {tagFilter && (
                    <span className="kb-filter-chip on">
                      #{tagFilter}
                      <button type="button" aria-label="清除标签筛选" onClick={() => toggleTag('')}>×</button>
                    </span>
                  )}
                  {statusFilter && (
                    <span className="kb-filter-chip on">
                      状态: {statusFilter}
                      <button type="button" aria-label="清除状态筛选" onClick={() => { setStatusFilter(''); setPage(1); }}>×</button>
                    </span>
                  )}
                  {scopeFilter && (
                    <span className="kb-filter-chip on">
                      情境标签: {SCOPES.find((s) => s.id === scopeFilter)?.label ?? scopeFilter}
                      <button type="button" aria-label="清除情境标签筛选" onClick={() => { setScopeFilter(''); setPage(1); }}>×</button>
                    </span>
                  )}
                  {submittedQuery.trim() && (
                    <span className="kb-filter-chip on">
                      检索: {submittedQuery.trim()}
                      <button type="button" aria-label="清除检索关键词" onClick={() => { setRawQuery(''); setSubmittedQuery(''); setPage(1); }}>×</button>
                    </span>
                  )}
                  {hasActiveFilters && (
                    <button type="button" className="link" onClick={clearAllFilters}>
                      重置筛选
                    </button>
                  )}
                </div>
                <span className="kb-meta-summary">
                  共 {totalCount}{totalIsExact ? '' : '+'} 条 · 模式 <code>{searchModeUsed}</code> · {latencyMs}ms
                  {degradedSemantic && <em className="red"> · 向量降级为词法</em>}
                </span>
              </div>
              {hits.length === 0 ? (
                <div className="dream-empty">
                  <h3>没有匹配的档案</h3>
                  <p>试着放宽筛选条件，或点击右上角「+ 新建档案」沉淀第一条记录。</p>
                </div>
              ) : (
                <>
                  <div className="kb-card-grid">
                    {hits.map((h) => {
                      const sel = detail?.record.record_code === h.record.record_code;
                      const cat = categoryMap.get(h.record.category_slug);
                      return (
                        <button
                          type="button"
                          key={h.record.record_id}
                          className={`kb-hit-card ${sel ? 'on' : ''}`}
                          onClick={() => void openRecord(h.record.record_code)}
                        >
                          <div className="kb-hit-body">
                            <div className="kb-hit-top">
                              <code className="kb-code-pill">{h.record.record_code}</code>
                              {cat && <span className="chip">{cat.name}</span>}
                              <span className="badge">{h.record.status}</span>
                              <span className="mono dim">v{h.record.current_version}</span>
                              <span className="mono dim ml-auto">
                                {h.match_source === 'browse'
                                  ? fmtDate(h.record.updated_at)
                                  : `${h.match_source} · ${h.score.toFixed(2)}`}
                              </span>
                            </div>
                            <h4>{h.record.title}</h4>
                            <p>{h.snippet || h.record.summary || '（无摘要）'}</p>
                          </div>
                          <div className="kb-hit-foot">
                            <span className="chip">{tagLabel(h.record.scope_domain)}</span>
                            {h.record.tags.slice(0, 4).map((t) => (
                              <span key={t} className="tag-mini">#{t}</span>
                            ))}
                            <span className="kb-card-cta ml-auto">查看详情 →</span>
                          </div>
                        </button>
                      );
                    })}
                  </div>
                  {(() => {
                    const totalPages = Math.max(page, Math.ceil(totalCount / pageSize));
                    const rangeStart = (page - 1) * pageSize + 1;
                    const rangeEnd = (page - 1) * pageSize + hits.length;
                    const canNext = !listBusy && (page < totalPages || hasMore);
                    const pageItems = buildPageItems(page, totalPages);
                    return (
                      <nav className="kb-pagination" aria-label="档案分页">
                        <span className="kb-page-info">
                          显示第 {rangeStart}–{rangeEnd} 条，共 {totalCount}{totalIsExact ? '' : '+'} 条
                        </span>
                        {(totalPages > 1 || hasMore) && (
                          <div className="kb-page-controls">
                            <button
                              type="button"
                              disabled={listBusy || page <= 1}
                              onClick={() => goToPage(page - 1)}
                            >
                              上一页
                            </button>
                            {pageItems.map((item, idx) =>
                              item === 'ellipsis' ? (
                                <span key={`e-${idx}`} className="kb-page-ellipsis" aria-hidden="true">
                                  …
                                </span>
                              ) : (
                                <button
                                  type="button"
                                  key={item}
                                  className={item === page ? 'on' : ''}
                                  aria-current={item === page ? 'page' : undefined}
                                  disabled={listBusy}
                                  onClick={() => goToPage(item)}
                                >
                                  {item}
                                </button>
                              )
                            )}
                            <button
                              type="button"
                              disabled={!canNext}
                              onClick={() => goToPage(page + 1)}
                            >
                              下一页
                            </button>
                          </div>
                        )}
                        <label className="kb-page-size">
                          <span>每页</span>
                          <select
                            value={pageSize}
                            onChange={(e) => {
                              setPageSize(Number(e.target.value));
                              setPage(1);
                            }}
                            aria-label="每页显示条数"
                          >
                            {PAGE_SIZE_OPTIONS.map((n) => (
                              <option key={n} value={n}>{n} 条</option>
                            ))}
                          </select>
                        </label>
                      </nav>
                    );
                  })()}
                </>
              )}
            </>
          )}

          {view === 'graph' && (
            <div className="panel kb-graph-panel">
              <div className="panel-h">
                <strong>知识关联网络</strong>
                <form className="graph-center-bar" onSubmit={event => {
                  event.preventDefault();
                  const code = centerInput.trim();
                  if (code === graphCenter) void loadGraph();
                  else setGraphCenter(code);
                }}>
                  <input
                    value={centerInput}
                    onChange={event => setCenterInput(event.target.value.toUpperCase())}
                    aria-label="中心档案编号，查看两跳内的关联"
                    placeholder="中心编号，如 TECH-0001"
                  />
                  <button type="submit" className="btn-ghost">
                    {centerInput.trim() ? '查看关联' : '刷新图谱'}
                  </button>
                  {graphCenter && (
                    <button type="button" className="link" onClick={() => { setCenterInput(''); setGraphCenter(''); }}>
                      全部
                    </button>
                  )}
                </form>
              </div>
              {graphError ? <div className="err-box">{graphError}</div> : graphData ? (
                <KBGraphSVG
                  nodes={graphData.nodes ?? []}
                  edges={graphData.edges ?? []}
                  selectedCode={graphCenter}
                  onSelectCode={(code) => void openRecord(code)}
                />
              ) : <p className="empty-note">正在加载图谱…</p>}
            </div>
          )}

          {view === 'proposals' && (
            <div className="panel">
              <div className="panel-h">
                <span>Agent 写入安全阀提案队列</span>
                <select value={propStatus} onChange={(e) => setPropStatus(e.target.value as KBProposalStatus | '')}>
                  <option value="pending">待审 pending</option>
                  <option value="approved">已批 approved</option>
                  <option value="rejected">已驳 rejected</option>
                  <option value="">全部</option>
                </select>
              </div>
              {proposals.length === 0 ? (
                <p className="empty-note">当前状态下暂无待审提案。</p>
              ) : (
                <div className="kb-prop-list">
                  {proposals.map((p) => (
                    <article key={p.proposal_id} className="kb-prop-card">
                      <header className="pc-head">
                        <div className="pc-tags">
                          <span className="badge">{p.action_type}</span>
                          <code>{p.target_record_code || p.category_slug}</code>
                          <span className="mono dim">by {p.proposer_actor} ({p.source_trust_tier})</span>
                        </div>
                        <span className={`badge ${p.status === 'approved' ? 'ok' : p.status === 'rejected' ? 'red' : ''}`}>
                          {p.status}
                        </span>
                      </header>
                      {p.change_note && <p className="small">{p.change_note}</p>}
                      <pre className="prop-json">{JSON.stringify(p.proposed_payload, null, 2)}</pre>
                      {p.status === 'pending' && (
                        <div className="prop-actions">
                          <input
                            value={reviewNotes[p.proposal_id] ?? ''}
                            onChange={(e) => setReviewNotes((prev) => ({ ...prev, [p.proposal_id]: e.target.value }))}
                            placeholder="审阅备注（可选）"
                          />
                          <button
                            type="button"
                            className="btn-ghost"
                            onClick={() =>
                              setConfirm({
                                kind: 'proposal',
                                proposal: p,
                                action: 'reject',
                                note: reviewNotes[p.proposal_id] ?? '',
                              })
                            }
                          >
                            驳回
                          </button>
                          <button
                            type="button"
                            className="btn-ink"
                            onClick={() =>
                              setConfirm({
                                kind: 'proposal',
                                proposal: p,
                                action: 'approve',
                                note: reviewNotes[p.proposal_id] ?? '',
                              })
                            }
                          >
                            批准落地
                          </button>
                        </div>
                      )}
                    </article>
                  ))}
                </div>
              )}
            </div>
          )}

          {view === 'trash' && (
            <div className="panel">
              <div className="panel-h">
                <span>
                  {trashTotal > 0
                    ? trashTotal > trashHits.length
                      ? `软删除回收站（共 ${trashTotal} 条，当前显示前 ${trashHits.length} 条 · deleted_at IS NOT NULL）`
                      : `软删除回收站（共 ${trashTotal} 条 · deleted_at IS NOT NULL）`
                    : '软删除回收站（deleted_at IS NOT NULL）'}
                </span>
                <button type="button" className="link" onClick={() => void loadTrash()}>刷新</button>
              </div>
              {trashHits.length === 0 ? (
                <p className="empty-note">回收站是空的。</p>
              ) : (
                <>
                  <div className="trash-batch-bar">
                    <div className="trash-batch-left">
                      <label className="chk-inline">
                        <input
                          ref={selectAllTrashRef}
                          type="checkbox"
                          checked={allTrashSelected}
                          disabled={actionBusy}
                          onChange={toggleSelectAllTrash}
                        />
                        <span>全选当前列表（已选 {selectedTrashItems.length} / {trashHits.length}）</span>
                      </label>
                      {selectedTrashItems.length > 0 && (
                        <button
                          type="button"
                          className="link"
                          disabled={actionBusy}
                          onClick={() => setSelectedTrashCodes([])}
                        >
                          取消选择
                        </button>
                      )}
                    </div>
                    <div className="trash-batch-right">
                      <button
                        type="button"
                        className="btn-seal"
                        disabled={actionBusy || selectedTrashItems.length === 0}
                        onClick={() =>
                          setConfirm({
                            kind: 'batch-purge',
                            items: selectedTrashItems.map((h) => ({
                              code: h.record.record_code,
                              title: h.record.title,
                            })),
                          })
                        }
                      >
                        批量彻底清除 ({selectedTrashItems.length})
                      </button>
                    </div>
                  </div>
                  <div className="kb-hit-list">
                    {trashHits.map((h) => {
                      const checked = trashCodeSet.has(h.record.record_code);
                      return (
                        <div key={h.record.record_id} className={`trash-row ${checked ? 'selected' : ''}`}>
                          <div className="trash-row-main">
                            <label className="trash-check">
                              <input
                                type="checkbox"
                                checked={checked}
                                disabled={actionBusy}
                                aria-label={`选择 ${h.record.record_code}`}
                                onChange={() => toggleTrashSelect(h.record.record_code)}
                              />
                            </label>
                            <div>
                              <code className="kb-code-pill">{h.record.record_code}</code> <b>{h.record.title}</b>
                              <p className="small">删除于 {fmtTime(h.record.deleted_at)} · {h.record.summary}</p>
                            </div>
                          </div>
                          <div className="trash-btns">
                            <button type="button" className="btn-ghost" disabled={actionBusy} onClick={() => void restoreRecord(h.record.record_code)}>
                              恢复
                            </button>
                            <button
                              type="button"
                              className="btn-seal"
                              disabled={actionBusy}
                              onClick={() => setConfirm({ kind: 'purge', code: h.record.record_code, title: h.record.title })}
                            >
                              彻底清除
                            </button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </>
              )}
            </div>
          )}
        </section>
      </div>

      {drawerOpen && (
        <div
          className="kb-detail-backdrop"
          onClick={(e) => {
            if (e.target === e.currentTarget) closeDetail();
          }}
        >
          <aside
            className="kb-detail-drawer"
            role="dialog"
            aria-modal="true"
            aria-label={detail ? detail.record.title : '档案详情'}
          >
            {detailLoadingCode && (!detail || detail.record.record_code !== detailLoadingCode) ? (
              <div className="kb-detail-card">
                <header className="kd-head">
                  <div>
                    <div className="kd-badges">
                      <code className="kb-code-pill">{detailLoadingCode}</code>
                      <span className="mono dim">正在读取档案详情…</span>
                    </div>
                  </div>
                  <div className="kd-actions">
                    <button type="button" className="btn-ghost" onClick={closeDetail}>
                      关闭 ✕
                    </button>
                  </div>
                </header>
              </div>
            ) : detail ? (
              <div className="kb-detail-card">
                {detail.redirected_from && (
                  <div className="notice-box">
                    旧编号 <code>{detail.redirected_from}</code> 已自动重定向至当前档案 <code>{detail.record.record_code}</code>。
                  </div>
                )}

                <header className="kd-head">
                  <div>
                    <div className="kd-badges">
                      <code className="kb-code-pill">{detail.record.record_code}</code>
                      {categoryMap.get(detail.record.category_slug) && (
                        <span className="chip">{categoryMap.get(detail.record.category_slug)!.name}</span>
                      )}
                      <span className="badge">{detail.record.status}</span>
                      <span className="mono dim">v{detail.record.current_version}</span>
                      <span className="chip">{tagLabel(detail.record.scope_domain)}</span>
                    </div>
                    <h2>{detail.record.title}</h2>
                    {detail.code_aliases && detail.code_aliases.length > 0 && (
                      <div className="small">历史别名：{detail.code_aliases.map((a) => <code key={a}>{a}</code>)}</div>
                    )}
                  </div>
                  <div className="kd-actions">
                    <button
                      type="button"
                      className="btn-ghost"
                      onClick={() => {
                        setEditingRec(detail.record);
                        setEditorOpen(true);
                      }}
                    >
                      编辑
                    </button>
                    <button
                      type="button"
                      className="btn-ghost red"
                      disabled={actionBusy}
                      onClick={() => void softDelete(detail.record.record_code)}
                    >
                      移入回收站
                    </button>
                    <button type="button" className="btn-ghost" onClick={closeDetail} aria-label="关闭详情抽屉">
                      关闭 ✕
                    </button>
                  </div>
                </header>

              <div className="side-tabs">
                <button type="button" className={detailTab === 'body' ? 'on' : ''} onClick={() => setDetailTab('body')}>
                  正文与关联
                </button>
                <button type="button" className={detailTab === 'entries' ? 'on' : ''} onClick={() => setDetailTab('entries')}>
                  时间线 ({detail.entries?.length ?? 0})
                </button>
                <button
                  type="button"
                  className={detailTab === 'history' ? 'on' : ''}
                  onClick={() => {
                    setDetailTab('history');
                    if (!history || history.record_code !== detail.record.record_code) {
                      void loadHistory(detail.record.record_code);
                    }
                  }}
                >
                  版本与回滚
                </button>
                <button
                  type="button"
                  className="link ml-auto"
                  onClick={async () => {
                    if (rawResource !== null) {
                      setRawResource(null);
                      return;
                    }
                    const request = detailSeqRef.current;
                    try {
                      const r = await source.readResource(`kb://records/${detail.record.record_code}`);
                      if (request === detailSeqRef.current) setRawResource(r.text);
                    } catch (e) {
                      setErr(e instanceof Error ? e.message : String(e));
                    }
                  }}
                >
                  {rawResource !== null ? '收起资源原文' : `kb://records/${detail.record.record_code}`}
                </button>
              </div>

              {rawResource !== null && (
                <pre className="res-inline">{rawResource}</pre>
              )}

              {detailTab === 'body' && (
                <div className="kd-body">
                  {detail.record.summary && <p className="kd-summary">{detail.record.summary}</p>}
                  {Object.keys(detail.record.metadata ?? {}).length > 0 && (
                    <dl className="kd-meta-grid">
                      {Object.entries(detail.record.metadata).map(([k, v]) => (
                        <div key={k}>
                          <dt>{k}</dt>
                          <dd>{typeof v === 'string' ? v : JSON.stringify(v)}</dd>
                        </div>
                      ))}
                    </dl>
                  )}

                  <div className="kd-md-wrap">
                    <KBMarkdown content={detail.record.body_markdown ?? ''} onSelectCode={(c) => void openRecord(c)} />
                  </div>

                  <div className="kd-links">
                    <div className="sec-mini-h"><span>双向关联图谱 ({detail.outgoing_links.length + detail.incoming_links.length})</span></div>
                    {[...detail.outgoing_links, ...detail.incoming_links].map((l) => (
                      <div key={l.link_id} className="kd-link-row">
                        <span className="mono dim">{l.direction === 'outgoing' ? '→' : '←'} {l.relation_type}</span>
                        <button type="button" className="link" onClick={() => void openRecord(l.peer_record_code)}>
                          <code>{l.peer_record_code}</code> {l.peer_title}
                        </button>
                        {l.direction === 'outgoing' && (
                          <button
                            type="button"
                            className="link red ml-auto"
                            onClick={() => void manageLink('remove', l.peer_record_code, l.relation_type)}
                          >
                            断开
                          </button>
                        )}
                      </div>
                    ))}
                    <form
                      className="kd-link-add"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void manageLink('add', linkDst, linkRel);
                      }}
                    >
                      <input value={linkDst} onChange={(e) => setLinkDst(e.target.value)} placeholder="目标编号，如 PROJ-0001" />
                      <select value={linkRel} onChange={(e) => setLinkRel(e.target.value)}>
                        {RELATIONS.map((r) => <option key={r} value={r}>{r}</option>)}
                      </select>
                      <input value={linkNote} onChange={(e) => setLinkNote(e.target.value)} placeholder="备注（可选）" />
                      <button type="submit" className="btn-ghost" disabled={actionBusy || !linkDst.trim()}>
                        建立关联
                      </button>
                    </form>
                  </div>
                </div>
              )}

              {detailTab === 'entries' && (
                <div className="kd-entries">
                  <form className="kd-entry-form" onSubmit={appendEntry}>
                    <div className="kd-entry-row">
                      <select value={entryKind} onChange={(e) => setEntryKind(e.target.value as KBEntryKind)}>
                        {ENTRY_KINDS.map((k) => <option key={k.id} value={k.id}>{k.label}</option>)}
                      </select>
                      <button type="submit" className="btn-ink" disabled={actionBusy || !entryText.trim()}>
                        追加时间线
                      </button>
                    </div>
                    <textarea
                      rows={2}
                      value={entryText}
                      onChange={(e) => setEntryText(e.target.value)}
                      placeholder="无需重写整篇正文，直接追加现场记录、进度或事故复盘…"
                    />
                  </form>

                  {(detail.entries ?? []).length === 0 ? (
                    <p className="empty-note">暂无时间线追加日志。</p>
                  ) : (
                    <ol className="kd-timeline">
                      {(detail.entries ?? []).map((en) => (
                        <li key={en.entry_id}>
                          <div className="tl-meta">
                            <span className="badge">{en.entry_kind}</span>
                            <span className="mono dim">{fmtTime(en.created_at)}</span>
                            <span className="mono dim">{en.author_actor}</span>
                          </div>
                          <p>{en.entry_text}</p>
                        </li>
                      ))}
                    </ol>
                  )}
                </div>
              )}

              {detailTab === 'history' && (
                <div className="kd-history">
                  {!history ? (
                    <p className="empty-note">正在读取版本快照…</p>
                  ) : (
                    <>
                      <div className="hist-compare">
                        <select value={cmpFrom} onChange={(e) => { const v = Number(e.target.value); setCmpFrom(v); void loadHistory(detail.record.record_code, v, cmpTo); }}>
                          {history.versions.map((v) => (
                            <option key={v.version_no} value={v.version_no}>v{v.version_no}</option>
                          ))}
                        </select>
                        <span>→</span>
                        <select value={cmpTo} onChange={(e) => { const v = Number(e.target.value); setCmpTo(v); void loadHistory(detail.record.record_code, cmpFrom, v); }}>
                          {history.versions.map((v) => (
                            <option key={v.version_no} value={v.version_no}>v{v.version_no}</option>
                          ))}
                        </select>
                      </div>

                      {history.unified_diff ? (
                        <pre className="diff-view">
                          {history.unified_diff.split('\n').map((line, i) => (
                            <div
                              key={i}
                              className={
                                line.startsWith('+') && !line.startsWith('+++')
                                  ? 'diff-add'
                                  : line.startsWith('-') && !line.startsWith('---')
                                    ? 'diff-del'
                                    : line.startsWith('@@')
                                      ? 'diff-hunk'
                                      : ''
                              }
                            >
                              {line || ' '}
                            </div>
                          ))}
                        </pre>
                      ) : (
                        <p className="small">选择两个不同版本号即可查看 Unified Diff。</p>
                      )}

                      <div className="hist-rollback">
                        <input
                          value={rollbackReason}
                          onChange={(e) => setRollbackReason(e.target.value)}
                          placeholder="回滚原因（可选）"
                        />
                        {history.versions
                          .slice()
                          .reverse()
                          .map((v) => (
                            <div key={v.version_id} className="ver-row">
                              <div>
                                <b>v{v.version_no}</b>
                                {v.rolled_back_from_version && <span className="badge">回滚自 v{v.rolled_back_from_version}</span>}
                                <span className="mono dim">{fmtTime(v.created_at)}</span>
                                <p className="small">{v.change_note || v.title}</p>
                              </div>
                              {v.version_no !== history.current_version && (
                                <button
                                  type="button"
                                  className="btn-ghost"
                                  onClick={() =>
                                    setConfirm({
                                      kind: 'rollback',
                                      code: history.record_code,
                                      version: v.version_no,
                                      reason: rollbackReason,
                                    })
                                  }
                                >
                                  回滚到此版
                                </button>
                              )}
                            </div>
                          ))}
                      </div>
                    </>
                  )}
                </div>
              )}
              </div>
            ) : null}
          </aside>
        </div>
      )}

      <RecordEditorModal
        open={editorOpen}
        source={source}
        categories={categories}
        editing={editingRec}
        defaultCategory={catFilter || 'tech'}
        onSaved={handleSaved}
        onClose={() => setEditorOpen(false)}
      />

      <CategoryManagerModal
        open={catMgrOpen}
        source={source}
        categories={categories}
        onUpdated={(m) => {
          setNotice(m);
          void refreshAll();
        }}
        onClose={() => setCatMgrOpen(false)}
      />

      <BundleModal
        open={bundleOpen}
        source={source}
        mode={mode}
        categories={categories}
        onImported={(m) => {
          setNotice(m);
          void refreshAll();
        }}
        onClose={() => setBundleOpen(false)}
      />

      <ConfirmDialog
        open={Boolean(confirm)}
        danger={
          confirm?.kind === 'purge' ||
          confirm?.kind === 'batch-purge' ||
          confirm?.kind === 'rollback' ||
          (confirm?.kind === 'proposal' && confirm.action === 'reject')
        }
        busy={actionBusy}
        title={
          confirm?.kind === 'purge'
            ? `彻底清除 ${confirm.code}`
            : confirm?.kind === 'batch-purge'
              ? `批量彻底清除 ${confirm.items.length} 条档案`
              : confirm?.kind === 'rollback'
                ? `回滚 ${confirm.code} 至 v${confirm.version}`
                : confirm?.kind === 'proposal'
                  ? `${confirm.action === 'approve' ? '批准' : '驳回'}提案`
                  : ''
        }
        summary={
          confirm?.kind === 'purge'
            ? `将从 PostgreSQL 永久物理删除「${confirm.title}」(${confirm.code})，不可恢复，且需管理员凭据。`
            : confirm?.kind === 'batch-purge'
              ? `将从 PostgreSQL 永久物理删除选中的 ${confirm.items.length} 条回收站档案，操作不可恢复，且需管理员凭据。`
              : confirm?.kind === 'rollback'
                ? `将以非破坏性方式生成新版本 v(N+1) 恢复 v${confirm.version} 的完整快照。受保护分类在非管理员身份下将暂存为待审提案。`
                : confirm?.kind === 'proposal'
                  ? `目标：${confirm.proposal.target_record_code || confirm.proposal.category_slug}（${confirm.proposal.action_type}）。批准后将以管理员权限单事务落地生效。`
                  : ''
        }
        details={
          confirm?.kind === 'batch-purge'
            ? [
                ...confirm.items.slice(0, 10).map((it) => `${it.code} · ${it.title}`),
                ...(confirm.items.length > 10 ? [`… 以及其余 ${confirm.items.length - 10} 条档案`] : []),
              ]
            : undefined
        }
        confirmLabel={
          confirm?.kind === 'purge'
            ? '永久删除'
            : confirm?.kind === 'batch-purge'
              ? `确认永久删除 (${confirm.items.length})`
              : '确认执行'
        }
        onConfirm={() => void runConfirmed()}
        onCancel={() => setConfirm(null)}
      />
    </div>
  );
}
