import { ParticipantEditor } from './ParticipantSettings';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { VitaCtx } from '../App';
import {
  type AdminMemoriesSnapshot,
  type GraphEdgeDetail,
  McpClientError,
  type MemoryEpisodeRecord,
  type MemoryRoutingKind,
  type MemoryRoutingMethod,
  type MemoryRoutingRecord,
  type PersonaOverview,
} from '../api/types';
import { modesFromOverview, SCOPES } from '../data/model';
import { ConfirmDialog } from './ConfirmDialog';
import './memoryRouting.css';

function fmtTs(iso?: string) {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getFullYear()}.${String(d.getMonth() + 1).padStart(2, '0')}.${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

function scopeLabel(scope: string) {
  return SCOPES.find((s) => s.id === scope)?.label ?? scope;
}

function shortId(id: string) {
  const s = id.trim();
  return s.length > 8 ? s.slice(0, 8) : s;
}

export const ROUTING_KIND_ORDER: readonly MemoryRoutingKind[] = [
  'skip',
  'fact',
  'event',
  'lesson',
  'archive',
  'blocked',
];

const ROUTING_KIND_META: Record<
  MemoryRoutingKind,
  { label: string; tone: MemoryRoutingKind; caveat?: string }
> = {
  skip: { label: '跳过', tone: 'skip' },
  fact: { label: '事实', tone: 'fact' },
  event: { label: '经历', tone: 'event' },
  lesson: {
    label: '可复用经验',
    tone: 'lesson',
    caveat: '可复用经验：仅为经验沉淀，非已批准规则。',
  },
  archive: {
    label: '档案建议',
    tone: 'archive',
    caveat: '归档建议：需人工复核并合并，不等于已写入知识库。',
  },
  blocked: { label: '已拦截', tone: 'blocked' },
};

const ROUTING_METHOD_LABEL: Record<MemoryRoutingMethod, string> = {
  llm: 'LLM 分流',
  rules: '本地规则',
  gate: '门控',
};

export function routingKindInfo(kind: string): {
  label: string;
  tone: MemoryRoutingKind;
  caveat?: string;
} {
  return (
    ROUTING_KIND_META[kind as MemoryRoutingKind] ?? {
      label: kind || '未知',
      tone: 'skip',
    }
  );
}

export function routingMethodLabel(method: string): string {
  return ROUTING_METHOD_LABEL[method as MemoryRoutingMethod] ?? (method || '未知');
}

export interface RoutingPrivacyPolicy {
  isolation: 'full' | 'work_isolated' | 'incognito';
  blockedDomains: Set<string>;
}

export function resolveRoutingPrivacy(
  mode: string,
  persona?: { blocked_domains?: string[] | null } | null,
  personaOverview?: PersonaOverview | null
): RoutingPrivacyPolicy {
  const face = modesFromOverview(personaOverview).find((f) => f.id === mode);
  const blockedDomains = new Set<string>(
    [...(persona?.blocked_domains ?? []), ...(face?.blocked ?? [])]
      .map((d) => d.trim().toLowerCase())
      .filter(Boolean)
  );
  const lowerMode = (mode || '').trim().toLowerCase();
  if (
    face?.isolation === 'incognito' ||
    lowerMode === 'incognito' ||
    lowerMode.startsWith('incognito_') ||
    blockedDomains.has('*')
  ) {
    return { isolation: 'incognito', blockedDomains };
  }
  if (
    face?.isolation === 'work_isolated' ||
    lowerMode === 'work' ||
    lowerMode.startsWith('work_') ||
    blockedDomains.has('personal_life') ||
    blockedDomains.has('diary')
  ) {
    blockedDomains.add('personal_life');
    blockedDomains.add('diary');
    return { isolation: 'work_isolated', blockedDomains };
  }
  return { isolation: 'full', blockedDomains };
}

export function isPersonalRoutingScope(
  scopeDomain: string,
  privacy: RoutingPrivacyPolicy
): boolean {
  if (privacy.isolation === 'incognito' || privacy.blockedDomains.has('*')) {
    return true;
  }
  const s = (scopeDomain || '').trim().toLowerCase();
  if (s !== '' && privacy.blockedDomains.has(s)) {
    return true;
  }
  if (privacy.isolation === 'work_isolated') {
    return s === '' || s === 'personal_life' || s === 'diary' || s.startsWith('personal');
  }
  return false;
}

export function routingPreviewText(
  item: MemoryRoutingRecord,
  privacy: RoutingPrivacyPolicy
): string {
  if (privacy.isolation === 'incognito' || isPersonalRoutingScope(item.scope_domain, privacy)) {
    return '';
  }
  return typeof item.preview === 'string' ? item.preview.trim() : '';
}

export function filterRoutingForDisplay(
  items: readonly MemoryRoutingRecord[] | null | undefined,
  privacy: RoutingPrivacyPolicy,
  scopeFilter = ''
): {
  visible: MemoryRoutingRecord[];
  hiddenPersonalCount: number;
  countsByKind: Record<MemoryRoutingKind, number>;
} {
  const countsByKind: Record<MemoryRoutingKind, number> = {
    skip: 0,
    fact: 0,
    event: 0,
    lesson: 0,
    archive: 0,
    blocked: 0,
  };
  const list: readonly MemoryRoutingRecord[] = items ?? [];
  if (privacy.isolation === 'incognito') {
    return { visible: [], hiddenPersonalCount: list.length, countsByKind };
  }
  const normalizedScopeFilter = scopeFilter.trim().toLowerCase();
  const visible: MemoryRoutingRecord[] = [];
  let hiddenPersonalCount = 0;
  for (const item of list) {
    if (isPersonalRoutingScope(item.scope_domain, privacy)) {
      hiddenPersonalCount += 1;
      continue;
    }
    if (
      normalizedScopeFilter &&
      (item.scope_domain || '').trim().toLowerCase() !== normalizedScopeFilter
    ) {
      continue;
    }
    visible.push(item);
    if (item.kind in countsByKind) {
      countsByKind[item.kind] += 1;
    }
  }
  return { visible, hiddenPersonalCount, countsByKind };
}

type ConfirmAction =
  | { kind: 'apply-reflection'; id: string; summary: string; tombstone: false }
  | { kind: 'del-ep'; id: string; summary: string; tombstone: boolean }
  | { kind: 'reject-edge'; id: string; summary: string }
  | { kind: 'reject-cand-ep'; id: string; summary: string; tombstone: boolean };

export function MemoryLedger({
  ctx,
  view,
  onSnapshot,
}: {
  ctx: VitaCtx;
  view: 'stream' | 'pending';
  onSnapshot?: (snap: AdminMemoriesSnapshot) => void;
}) {
  const [snap, setSnap] = useState<AdminMemoriesSnapshot | null>(null);
  const [busy, setBusy] = useState(false);
  const [mutatingId, setMutatingId] = useState<string | null>(null);
  const [err, setErr] = useState('');
  const [authBlocked, setAuthBlocked] = useState(false);
  const [notice, setNotice] = useState('');

  // Filters
  const [query, setQuery] = useState('');
  const [submittedQ, setSubmittedQ] = useState('');
  const [scope, setScope] = useState('');
  const [channel, setChannel] = useState('');
  const [trust, setTrust] = useState('');
  const [includeQuarantined, setIncludeQuarantined] = useState(true);
  const [streamKind, setStreamKind] = useState<'all' | 'episodes' | 'edges'>('all');

  // Inline episode edit
  const [editingEp, setEditingEp] = useState<MemoryEpisodeRecord | null>(null);
  const [epText, setEpText] = useState('');
  const [epScope, setEpScope] = useState('general');
  const [epChannel, setEpChannel] = useState<'explicit' | 'subconscious'>('explicit');
  const [epPinned, setEpPinned] = useState(false);

  // Inline edge edit
  const [editingEdge, setEditingEdge] = useState<GraphEdgeDetail | null>(null);
  const [edgeSentence, setEdgeSentence] = useState('');
  const [edgeObject, setEdgeObject] = useState('');
  const [edgeReason, setEdgeReason] = useState('');

  const [confirm, setConfirm] = useState<ConfirmAction | null>(null);

  const [revision, setRevision] = useState(0);
  const refresh = () => setRevision((value) => value + 1);
  const seq = useRef(0);
  const onSnapshotRef = useRef(onSnapshot);
  useEffect(() => {
    onSnapshotRef.current = onSnapshot;
  }, [onSnapshot]);

  const load = useCallback(async () => {
    const request = ++seq.current;
    setBusy(true);
    setErr('');
    setAuthBlocked(false);
    try {
      const res = await ctx.source.adminMemories({
        scope: scope || undefined,
        channel: view === 'stream' && channel || undefined,
        trust_state: view === 'stream' && trust ? trust : undefined,
        q: view === 'stream' && submittedQ || undefined,
        limit: 80,
        include_quarantined: includeQuarantined,
      });
      if (request !== seq.current) return;
      setSnap(res);
      onSnapshotRef.current?.(res);
    } catch (e) {
      if (request !== seq.current) return;
      setSnap(null);
      if (e instanceof McpClientError && (e.kind === 'forbidden' || e.kind === 'unauthorized')) {
        setAuthBlocked(true);
      }
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      if (request === seq.current) setBusy(false);
    }
  }, [ctx.source, scope, channel, trust, submittedQ, includeQuarantined, view]);

  useEffect(() => {
    void load();
    return () => { seq.current++; };
  }, [load, revision]);

  const startEditEp = (ep: MemoryEpisodeRecord) => {
    setEditingEdge(null);
    setEditingEp(ep);
    setEpText(ep.summary_template ?? ep.summary_text);
    setEpScope(ep.scope_domain);
    setEpChannel(ep.disclosure_channel === 'subconscious' ? 'subconscious' : 'explicit');
    setEpPinned(ep.is_pinned);
  };

  const saveEditEp = async () => {
    if (!editingEp || !epText.trim()) return;
    setMutatingId(editingEp.episode_id);
    setErr('');
    setNotice('');
    try {
      await ctx.source.adminUpdateEpisode({
        episode_id: editingEp.episode_id,
        action: 'update',
        summary_text: epText.trim(),
        scope_domain: epScope,
        disclosure_channel: epChannel,
        is_pinned: epPinned,
      });
      setEditingEp(null);
      setNotice('已保存情景记忆修改并即时生效。');
      refresh();
      ctx.reloadCore();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setMutatingId(null);
    }
  };

  const startEditEdge = (edge: GraphEdgeDetail) => {
    setEditingEp(null);
    setEditingEdge(edge);
    setEdgeSentence(edge.fact_sentence);
    setEdgeObject(edge.dst_name || edge.literal_value || '');
    setEdgeReason('管理员修订');
  };

  const saveEditEdge = async () => {
    if (!editingEdge || !edgeSentence.trim()) return;
    setMutatingId(editingEdge.edge_id);
    setErr('');
    setNotice('');
    try {
      await ctx.source.adminUpdateEdge({
        edge_id: editingEdge.edge_id,
        action: 'update',
        fact_sentence: edgeSentence.trim(),
        object_value: edgeObject.trim() || undefined,
        reason: edgeReason.trim() || '管理员修订',
      });
      setEditingEdge(null);
      setNotice('已以双时态方式更新图谱事实边。');
      refresh();
      ctx.reloadCore();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setMutatingId(null);
    }
  };

  const runConfirm = async () => {
    if (!confirm) return;
    setMutatingId(confirm.id);
    setErr('');
    setNotice('');
    try {
      if (confirm.kind === 'apply-reflection') {
        await ctx.source.adminReviewProposal(confirm.id, 'approve');
        setNotice('证据已复核，已生成独立的心智模型，未置顶。');
      } else if (confirm.kind === 'del-ep') {
        await ctx.source.adminDeleteEpisode(
          confirm.id,
          confirm.tombstone,
          confirm.tombstone ? '管理员遗忘并写墓碑' : '管理员删除错误记忆'
        );
        setNotice(confirm.tombstone ? '已遗忘该情景并写入防复活墓碑。' : '已删除该情景（未写墓碑，后续仍可重新记录）。');
      } else if (confirm.kind === 'reject-edge') {
        await ctx.source.adminUpdateEdge({
          edge_id: confirm.id,
          action: 'reject',
          reason: '管理员驳回',
        });
        setNotice('已驳回该事实边并写入防复活墓碑。');
      } else if (confirm.kind === 'reject-cand-ep') {
        await ctx.source.adminUpdateEpisode({
          episode_id: confirm.id,
          action: 'reject',
          create_tombstone: confirm.tombstone,
          reason: '管理员驳回候选情景',
        });
        setNotice(confirm.tombstone ? '已驳回候选情景并写入墓碑。' : '已丢弃该候选情景。');
      }
      setConfirm(null);
      refresh();
      ctx.reloadCore();
    } catch (e) {
      setErr(confirm.kind === 'apply-reflection' && e instanceof McpClientError && e.httpStatus === 409
        ? '提案或证据已变化，未生成模型。请刷新队列，核对后重新复盘。'
        : e instanceof Error ? e.message : String(e));
      setConfirm(null);
    } finally {
      setMutatingId(null);
    }
  };

  const approveEdge = async (edgeId: string, quarantined: boolean) => {
    setMutatingId(edgeId);
    setErr('');
    setNotice('');
    try {
      await ctx.source.adminUpdateEdge({ edge_id: edgeId, action: 'approve', allow_untrusted_bypass: quarantined, reason: '管理员批准' });
      setNotice('已批准晋升为 verified，并自动截断重叠排他旧边。');
      refresh();
      ctx.reloadCore();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setMutatingId(null);
    }
  };

  const approveEpisode = async (episodeId: string) => {
    setMutatingId(episodeId);
    setErr('');
    setNotice('');
    try {
      await ctx.source.adminUpdateEpisode({ episode_id: episodeId, action: 'approve' });
      setNotice('已批准情景记忆晋升为 verified。');
      refresh();
      ctx.reloadCore();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setMutatingId(null);
    }
  };

  const reviewProposal = async (proposalId: string, action: 'approve' | 'reject') => {
    setMutatingId(proposalId);
    setErr('');
    setNotice('');
    try {
      await ctx.source.adminReviewProposal(proposalId, action);
      setNotice(action === 'approve' ? '已采纳并应用修订提案。' : '已驳回该修订提案。');
      refresh();
      ctx.reloadCore();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setMutatingId(null);
    }
  };

  if (authBlocked) {
    return (
      <div className="panel ledger-auth-box">
        <h3>需要管理员凭据查看记忆流水与待审队列</h3>
        <p className="small">
          你当前使用的是 Agent 级凭据（<code>PAVO_MEMORY_API_KEY</code>）。「记忆流水」与「待审队列」包含全量记忆编辑与审核操作，请点击右上角状态胶囊输入{' '}
          <code>PAVO_ADMIN_API_KEY</code>（或在本机回环无 Key 模式访问）。
        </p>
      </div>
    );
  }

  const counts = snap?.counts;
  const episodes = snap?.episodes ?? [];
  const edges = snap?.edges ?? [];
  const candFacts = snap?.candidate_facts ?? [];
  const candEps = snap?.candidate_episodes ?? [];
  const proposals = snap?.edit_proposals ?? [];
  const routingPrivacy = resolveRoutingPrivacy(ctx.mode, ctx.persona, ctx.personaOverview);

  return (
    <div className="ledger-wrap">
      <div className="ledger-toolbar panel">
        {view === 'stream' && <form
          className="ledger-search"
          onSubmit={(e) => {
            e.preventDefault();
            setSubmittedQ(query.trim());
          }}
        >
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="按关键词检索摘要、实体或事实…"
            aria-label="检索记忆流水"
          />
          <button type="submit" className="btn-ink" disabled={busy}>
            筛选
          </button>
        </form>}

        <select value={scope} onChange={(e) => setScope(e.target.value)} aria-label="按作用域过滤">
          <option value="">全部作用域</option>
          {SCOPES.map((s) => (
            <option key={s.id} value={s.id}>
              {s.label}
            </option>
          ))}
        </select>

        {view === 'stream' ? (
          <>
            <select value={channel} onChange={e => setChannel(e.target.value)} aria-label="按存储通道过滤">
              <option value="">全部存储通道</option>
              <option value="explicit">明示</option>
              <option value="subconscious">潜意识</option>
            </select>
            <select value={trust} onChange={(e) => setTrust(e.target.value)} aria-label="按信任态过滤">
              <option value="">全部信任态</option>
              <option value="verified">verified · 已生效</option>
              <option value="corroborated">corroborated · 跨会话佐证</option>
              <option value="candidate">candidate · 冲突待审</option>
              <option value="quarantined">quarantined · 工具隔离</option>
            </select>
            <div className="seg">
              <button type="button" className={streamKind === 'all' ? 'on' : ''} onClick={() => setStreamKind('all')}>
                全部
              </button>
              <button
                type="button"
                className={streamKind === 'episodes' ? 'on' : ''}
                onClick={() => setStreamKind('episodes')}
              >
                情景 ({episodes.length})
              </button>
              <button type="button" className={streamKind === 'edges' ? 'on' : ''} onClick={() => setStreamKind('edges')}>
                图谱 ({edges.length})
              </button>
            </div>
          </>
        ) : (
          <label className="chk-inline">
            <input
              type="checkbox"
              checked={includeQuarantined}
              onChange={(e) => setIncludeQuarantined(e.target.checked)}
            />
            <span>显示不可信工具隔离项 (quarantined)</span>
          </label>
        )}

        <button type="button" className="btn-ghost" onClick={() => void load()} disabled={busy}>
          {busy ? '刷新中…' : '刷新'}
        </button>
      </div>

      {counts && (
        <div className="ledger-stats">
          <span>情景总计 <b>{counts.episodes_total}</b></span>
          <span>图谱边总计 <b>{counts.edges_total}</b></span>
          <span>待审冲突边 <b>{counts.pending_edges}</b></span>
          <span>待审情景 <b>{counts.pending_episodes}</b></span>
          <span>修订提案 <b>{counts.pending_proposals}</b></span>
          <span>隔离项 <b>{counts.quarantined_total}</b></span>
        </div>
      )}

      {notice && <div className="notice-box">{notice}</div>}
      {err && <div className="err-box">{err}</div>}

      {view === 'stream' ? (
        <div className="ledger-sections">
          {streamKind === 'all' && (
            <RoutingSection
              items={snap?.routing}
              privacy={routingPrivacy}
              scopeFilter={scope}
            />
          )}

          {(streamKind === 'all' || streamKind === 'episodes') && (
            <section className="panel ledger-sec">
              <div className="panel-h">
                <span>L2 情景记忆流（{episodes.length} 条）</span>
                <span className="small">模型日常写入的无冲突记忆即时生效，误记可随时在此编辑或删除</span>
              </div>
              {episodes.length === 0 ? (
                <p className="empty-note">当前筛选条件下没有情景记忆。</p>
              ) : (
                <ul className="ledger-list">
                  {episodes.map((ep) => {
                    const isEditing = editingEp?.episode_id === ep.episode_id;
                    const rowBusy = mutatingId === ep.episode_id;
                    return (
                      <li key={ep.episode_id} className="ledger-item">
                        {isEditing ? (
                          <div className="inline-edit">
                            <ParticipantEditor client={ctx.client} scope={epScope} text={epText} change={setEpText} local={!ctx.tenantOverride} />
                            <div className="inline-edit-row">
                              <select value={epScope} onChange={(e) => setEpScope(e.target.value)}>
                                {SCOPES.map((s) => (
                                  <option key={s.id} value={s.id}>
                                    {s.label}
                                  </option>
                                ))}
                              </select>
                              <select
                                value={epChannel}
                                onChange={(e) => setEpChannel(e.target.value as 'explicit' | 'subconscious')}
                              >
                                <option value="explicit">explicit · 明示</option>
                                <option value="subconscious">subconscious · 潜意识</option>
                              </select>
                              <label className="chk-inline">
                                <input
                                  type="checkbox"
                                  checked={epPinned}
                                  onChange={(e) => setEpPinned(e.target.checked)}
                                />
                                <span>钉住</span>
                              </label>
                              <div className="ledger-actions">
                                <button type="button" className="btn-ghost" onClick={() => setEditingEp(null)}>
                                  取消
                                </button>
                                <button
                                  type="button"
                                  className="btn-ink"
                                  disabled={!!mutatingId || !epText.trim()}
                                  onClick={() => void saveEditEp()}
                                >
                                  {rowBusy ? '保存中…' : '保存修改'}
                                </button>
                              </div>
                            </div>
                          </div>
                        ) : (
                          <>
                            <div className="ledger-item-main">
                              <p className="ledger-text">{ep.summary_text}</p>
                              <div className="ledger-meta">
                                <span className="chip">{scopeLabel(ep.scope_domain)}</span>
                                <span
                                  className={`badge ${
                                    ep.trust_state === 'verified' || ep.trust_state === 'corroborated'
                                      ? 'ok'
                                      : ep.trust_state === 'quarantined'
                                        ? 'red'
                                        : ''
                                  }`}
                                >
                                  {ep.trust_state}
                                </span>
                                <span className="badge">{ep.disclosure_channel === 'subconscious' ? '潜意识' : '明示'}</span>
                                <span className="badge">{ep.source_trust_tier}</span>
                                {ep.is_pinned && <span className="tag-ok">已钉住</span>}
                                <span className="mono small">{fmtTs(ep.created_at)}</span>
                              </div>
                            </div>
                            <div className="ledger-actions">
                              <button type="button" className="btn-ghost" disabled={!!mutatingId} onClick={() => startEditEp(ep)}>
                                编辑
                              </button>
                              <button
                                type="button"
                                className="btn-ghost"
                                disabled={!!mutatingId}
                                onClick={() =>
                                  setConfirm({ kind: 'del-ep', id: ep.episode_id, summary: ep.summary_text, tombstone: false })
                                }
                              >
                                删除
                              </button>
                              <button
                                type="button"
                                className="btn-seal"
                                disabled={!!mutatingId}
                                onClick={() =>
                                  setConfirm({ kind: 'del-ep', id: ep.episode_id, summary: ep.summary_text, tombstone: true })
                                }
                              >
                                遗忘+墓碑
                              </button>
                            </div>
                          </>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </section>
          )}

          {(streamKind === 'all' || streamKind === 'edges') && (
            <section className="panel ledger-sec">
              <div className="panel-h">
                <span>L1 图谱事实边（{edges.length} 条）</span>
                <span className="small">编辑将触发非破坏性双时态取代，保留历史切片</span>
              </div>
              {edges.length === 0 ? (
                <p className="empty-note">当前筛选条件下没有图谱事实边。</p>
              ) : (
                <ul className="ledger-list">
                  {edges.map((edge) => {
                    const isEditing = editingEdge?.edge_id === edge.edge_id;
                    const rowBusy = mutatingId === edge.edge_id;
                    return (
                      <li key={edge.edge_id} className="ledger-item">
                        {isEditing ? (
                          <div className="inline-edit">
                            <div className="ev-triple">
                              <span>{edge.src_name}</span>
                              <code>{edge.predicate}</code>
                              <span>{edge.dst_name || edge.literal_value}</span>
                            </div>
                            <input
                              value={edgeSentence}
                              onChange={(e) => setEdgeSentence(e.target.value)}
                              placeholder="新事实陈述句 *"
                            />
                            <div className="inline-edit-row">
                              <input
                                value={edgeObject}
                                onChange={(e) => setEdgeObject(e.target.value)}
                                placeholder="新宾语值（可选）"
                              />
                              <input
                                value={edgeReason}
                                onChange={(e) => setEdgeReason(e.target.value)}
                                placeholder="修改备注"
                              />
                              <div className="ledger-actions">
                                <button type="button" className="btn-ghost" onClick={() => setEditingEdge(null)}>
                                  取消
                                </button>
                                <button
                                  type="button"
                                  className="btn-ink"
                                  disabled={!!mutatingId || !edgeSentence.trim()}
                                  onClick={() => void saveEditEdge()}
                                >
                                  {rowBusy ? '取代中…' : '保存并取代'}
                                </button>
                              </div>
                            </div>
                          </div>
                        ) : (
                          <>
                            <div className="ledger-item-main">
                              <div className="ev-triple">
                                <span>{edge.src_name}</span>
                                <code>{edge.predicate}</code>
                                <span>{edge.dst_name || edge.literal_value}</span>
                              </div>
                              <p className="ledger-text">{edge.fact_sentence}</p>
                              <div className="ledger-meta">
                                <span className="chip">{scopeLabel(edge.scope_domain)}</span>
                                <span
                                  className={`badge ${
                                    edge.trust_state === 'verified' || edge.trust_state === 'corroborated'
                                      ? 'ok'
                                      : edge.conflict_flag || edge.trust_state === 'quarantined'
                                        ? 'red'
                                        : ''
                                  }`}
                                >
                                  {edge.trust_state}
                                </span>
                                {edge.disclosure_channel && <span className="badge">{edge.disclosure_channel === 'subconscious' ? '潜意识' : '明示'}</span>}
                                {edge.is_exclusive && <span className="badge">排他</span>}
                                {edge.conflict_flag && <span className="badge red">冲突</span>}
                                <span className="badge">{edge.source_trust_tier}</span>
                                <span className="mono small">valid {fmtTs(edge.valid_from)}</span>
                              </div>
                            </div>
                            <div className="ledger-actions">
                              <button
                                type="button"
                                className="btn-ghost"
                                disabled={!!mutatingId}
                                onClick={() => startEditEdge(edge)}
                              >
                                编辑
                              </button>
                              <button
                                type="button"
                                className="btn-seal"
                                disabled={!!mutatingId}
                                onClick={() =>
                                  setConfirm({ kind: 'reject-edge', id: edge.edge_id, summary: edge.fact_sentence })
                                }
                              >
                                驳回+墓碑
                              </button>
                            </div>
                          </>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </section>
          )}
        </div>
      ) : (
        <div className="ledger-sections">
          <section className="panel ledger-sec">
            <div className="panel-h">
              <span>排他冲突 / 候选事实边（{candFacts.length} 条）</span>
              <span className="small">仅在模型未主动调用 update_memory 而触发排他字段冲突，或来源被隔离时进入此处</span>
            </div>
            {candFacts.length === 0 ? (
              <p className="empty-note">当前没有待审的事实边。</p>
            ) : (
              <ul className="ledger-list">
                {candFacts.map((cf) => {
                  const rowBusy = mutatingId === cf.edge_id;
                  return (
                    <li key={cf.edge_id} className="pending-card">
                      <div className="pending-head">
                        <div className="ev-triple">
                          <span>{cf.src_name}</span>
                          <code>{cf.predicate}</code>
                          <span>{cf.dst_name || cf.literal_value}</span>
                        </div>
                        <div className="ledger-meta">
                          <span className="chip">{scopeLabel(cf.scope_domain)}</span>
                          <span className={`badge ${cf.conflict_flag || cf.trust_state === 'quarantined' ? 'red' : ''}`}>
                            {cf.trust_state}
                          </span>
                          {cf.conflict_flag && <span className="badge red">排他冲突</span>}
                          <span className="badge">{cf.source_trust_tier}</span>
                        </div>
                      </div>
                      <p className="ledger-text">{cf.fact_sentence}</p>
                      {cf.source_quotes && cf.source_quotes.length > 0 && (
                        <blockquote className="pending-quote">原文引证：「{cf.source_quotes[0]}」</blockquote>
                      )}
                      {cf.conflicting_edges && cf.conflicting_edges.length > 0 && (
                        <div className="conflict-box">
                          <strong>当前已生效的冲突旧事实：</strong>
                          {cf.conflicting_edges.map((old) => (
                            <div key={old.edge_id} className="conflict-old">
                              <span>
                                {old.src_name} <code>{old.predicate}</code> {old.dst_name || old.literal_value}
                              </span>
                              <small>（{old.fact_sentence}）</small>
                            </div>
                          ))}
                        </div>
                      )}
                      <div className="ledger-actions">
                        <button
                          type="button"
                          className="btn-ink"
                          disabled={!!mutatingId}
                          onClick={() => void approveEdge(cf.edge_id, cf.trust_state === 'quarantined')}
                        >
                          {rowBusy ? '处理中…' : '批准并取代旧边'}
                        </button>
                        <button
                          type="button"
                          className="btn-seal"
                          disabled={!!mutatingId}
                          onClick={() =>
                            setConfirm({ kind: 'reject-edge', id: cf.edge_id, summary: cf.fact_sentence })
                          }
                        >
                          驳回并写墓碑
                        </button>
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          <section className="panel ledger-sec">
            <div className="panel-h">
              <span>候选 / 隔离情景（{candEps.length} 条）</span>
              <span className="small">来自不可信外部工具或冲突关联的情景摘要</span>
            </div>
            {candEps.length === 0 ? (
              <p className="empty-note">当前没有待审的情景记忆。</p>
            ) : (
              <ul className="ledger-list">
                {candEps.map((ep) => {
                  return (
                    <li key={ep.episode_id} className="pending-card">
                      <div className="ledger-meta">
                        <span className="chip">{scopeLabel(ep.scope_domain)}</span>
                        <span className={`badge ${ep.trust_state === 'quarantined' ? 'red' : ''}`}>{ep.trust_state}</span>
                        <span className="badge">{ep.source_trust_tier}</span>
                        <span className="mono small">{fmtTs(ep.created_at)}</span>
                      </div>
                      <p className="ledger-text">{ep.summary_text}</p>
                      <div className="ledger-actions">
                        <button
                          type="button"
                          className="btn-ink"
                          disabled={!!mutatingId}
                          onClick={() => void approveEpisode(ep.episode_id)}
                        >
                          批准入库
                        </button>
                        <button
                          type="button"
                          className="btn-ghost"
                          disabled={!!mutatingId}
                          onClick={() =>
                            setConfirm({ kind: 'reject-cand-ep', id: ep.episode_id, summary: ep.summary_text, tombstone: false })
                          }
                        >
                          丢弃
                        </button>
                        <button
                          type="button"
                          className="btn-seal"
                          disabled={!!mutatingId}
                          onClick={() =>
                            setConfirm({ kind: 'reject-cand-ep', id: ep.episode_id, summary: ep.summary_text, tombstone: true })
                          }
                        >
                          驳回+墓碑
                        </button>
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          <section className="panel ledger-sec">
            <div className="panel-h">
              <span>暂存修订提案（{proposals.length} 条）</span>
              <span className="small">通过 propose_memory_edit 或 reflect_synthesis 暂存的提案</span>
            </div>
            {proposals.length === 0 ? (
              <p className="empty-note">当前没有修订提案。</p>
            ) : (
              <ul className="ledger-list">
                {proposals.map((p) => {
                  const reflection = p.target_table === 'mental_models' && p.reason === 'evidence-backed reflection';
                  const draft = reflection ? p.proposed_change as { topic?: string; markdown_content?: string; redacted?: boolean } | null : null;
                  const topic = typeof draft?.topic === 'string' ? draft.topic : '';
                  return (
                    <li key={p.proposal_id} className="pending-card">
                      <div className="ledger-meta">
                        <span className="chip">{scopeLabel(p.scope_domain)}</span>
                        <span className={`badge ${p.status === 'accepted' ? 'ok' : p.status === 'rejected' ? 'red' : ''}`}>
                          {p.status}
                        </span>
                        <code>{p.target_table}</code>
                        {p.target_id && <code className="small">{p.target_id.slice(0, 8)}</code>}
                        <span className="mono small">{fmtTs(p.created_at)}</span>
                      </div>
                      {draft?.redacted ? <p>证据已变更，复盘内容已撤回。</p> : topic && typeof draft?.markdown_content === 'string' ? <>
                        <p className="ledger-text">主题复盘 · {topic}</p>
                        <pre className="proposal-json">{draft.markdown_content}</pre>
                        {p.status === 'accepted' && <code>memory://mental-models/reflection-{p.proposal_id}</code>}
                        <details><summary>提案原文与证据 ID</summary><pre className="proposal-json">{JSON.stringify(p.proposed_change, null, 2)}</pre></details>
                      </> : <>
                        <p className="ledger-text">原因：{p.reason}</p>
                        <pre className="proposal-json">{JSON.stringify(p.proposed_change, null, 2)}</pre>
                      </>}
                      {p.status === 'pending' && (
                        <div className="ledger-actions">
                          <button
                            type="button"
                            className="btn-ink"
                            disabled={!!mutatingId}
                            onClick={() => reflection
                              ? setConfirm({ kind: 'apply-reflection', id: p.proposal_id, summary: topic, tombstone: false })
                              : void reviewProposal(p.proposal_id, 'approve')}
                          >
                            采纳应用
                          </button>
                          <button
                            type="button"
                            className="btn-seal"
                            disabled={!!mutatingId}
                            onClick={() => void reviewProposal(p.proposal_id, 'reject')}
                          >
                            驳回提案
                          </button>
                        </div>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>
        </div>
      )}

      <ConfirmDialog
        open={confirm !== null}
        danger={confirm?.kind === 'reject-edge' || Boolean(confirm?.tombstone)}
        busy={Boolean(mutatingId)}
        title={
          confirm?.kind === 'apply-reflection' ? '确认采纳复盘提案' : confirm?.kind === 'del-ep'
            ? confirm.tombstone
              ? '确认遗忘并写入墓碑'
              : '确认删除该情景记忆'
            : confirm?.kind === 'reject-edge'
              ? '确认驳回事实边并写入墓碑'
              : '确认处理该候选情景'
        }
        summary={
          confirm?.kind === 'apply-reflection'
            ? `重新核对「${confirm.summary}」的证据。若未变化，将生成独立、不置顶的心智模型，不替换其他模型。`
            : confirm
            ? `「${confirm.summary.slice(0, 90)}」${
                confirm.kind === 'reject-edge' || confirm.tombstone
                  ? ' — 将写入防复活墓碑，后续模型无法再次记录相同内容。'
                  : ' — 仅移除此条目，不写入墓碑，模型后续仍可记录正确版本。'
              }`
            : ''
        }
        confirmLabel="确认执行"
        onConfirm={() => void runConfirm()}
        onCancel={() => setConfirm(null)}
      />
    </div>
  );
}

export function RoutingSection({
  items,
  privacy,
  scopeFilter = '',
}: {
  items: readonly MemoryRoutingRecord[] | null | undefined;
  privacy: RoutingPrivacyPolicy;
  scopeFilter?: string;
}) {
  const [kindFilter, setKindFilter] = useState<'all' | MemoryRoutingKind>('all');
  const { visible, hiddenPersonalCount, countsByKind } = filterRoutingForDisplay(
    items,
    privacy,
    scopeFilter
  );
  const filtered =
    kindFilter === 'all' ? visible : visible.filter((item) => item.kind === kindFilter);
  const nonZeroKinds = ROUTING_KIND_ORDER.filter((k) => countsByKind[k] > 0);
  const isIncognito = privacy.isolation === 'incognito';

  return (
    <details className="panel ledger-sec routing-panel">
      <summary className="routing-summary">
        <span className="routing-summary-main">
          <span className="routing-caret" aria-hidden="true">▸</span>
          <span>
            自动分流{isIncognito ? '' : `（${visible.length} 条）`}
          </span>
          {isIncognito && <span className="badge">无痕已隐藏</span>}
          {privacy.isolation === 'work_isolated' && <span className="badge">工作隔离</span>}
        </span>
        <span className="routing-summary-side">
          {!isIncognito && nonZeroKinds.length > 0 && (
            <span className="routing-mini-counts">
              {nonZeroKinds.map((k) => `${routingKindInfo(k).label} ${countsByKind[k]}`).join(' · ')}
            </span>
          )}
          <span>原始采集 → 分类分流（只读元信息）</span>
        </span>
      </summary>

      <div className="routing-body">
        <div className="routing-legend">
          <p>
            <strong>原始采集</strong>（对话入队作业）经自动分流判定为
            <strong>跳过</strong>、<strong>事实</strong>、<strong>经历</strong>、
            <strong>可复用经验</strong>、<strong>档案建议</strong>或<strong>已拦截</strong>
            ；本列表仅展示只读元信息，不可编辑。
          </p>
          <p>
            <strong>档案建议</strong>（archive）仅是归档建议，需人工复核并合并，不等于已写入知识库；
            <strong>可复用经验</strong>（lesson）仅为经验沉淀，非已批准规则。
          </p>
        </div>

        {isIncognito ? (
          <p className="routing-privacy-note">
            当前处于无痕模式，自动分流列表不显示个人信息与用户素材预览。
          </p>
        ) : (
          <>
            {privacy.isolation === 'work_isolated' ? (
              <p className="routing-privacy-note">
                {hiddenPersonalCount > 0
                  ? `当前处于工作隔离模式，已隐藏 ${hiddenPersonalCount} 条生活或受限域分流记录，不显示个人信息。`
                  : '当前处于工作隔离模式，生活域分流记录与个人信息不在此显示。'}
              </p>
            ) : hiddenPersonalCount > 0 ? (
              <p className="routing-privacy-note">
                当前情境已隐藏 {hiddenPersonalCount} 条受限域分流记录。
              </p>
            ) : null}

            {visible.length > 0 && (
              <div className="routing-filters" role="group" aria-label="按自动分流类型过滤">
                <button
                  type="button"
                  className={`routing-filter-btn ${kindFilter === 'all' ? 'on' : ''}`}
                  aria-pressed={kindFilter === 'all'}
                  onClick={() => setKindFilter('all')}
                >
                  全部 ({visible.length})
                </button>
                {ROUTING_KIND_ORDER.map((k) => {
                  const meta = routingKindInfo(k);
                  const n = countsByKind[k];
                  return (
                    <button
                      key={k}
                      type="button"
                      className={`routing-filter-btn ${kindFilter === k ? 'on' : ''} ${n === 0 ? 'zero' : ''}`}
                      aria-pressed={kindFilter === k}
                      onClick={() => setKindFilter(k)}
                    >
                      {meta.label} ({n})
                    </button>
                  );
                })}
              </div>
            )}

            {visible.length === 0 ? (
              <p className="empty-note">当前筛选条件下暂无自动分流记录。</p>
            ) : filtered.length === 0 ? (
              <p className="empty-note">当前分流类型下暂无记录。</p>
            ) : (
              <ul className="routing-list">
                {filtered.map((item, idx) => {
                  const kindMeta = routingKindInfo(item.kind);
                  const preview = routingPreviewText(item, privacy);
                  const jobShort = shortId(item.job_id || '');
                  const epShort = item.episode_id ? shortId(item.episode_id) : '';
                  const rowKey = `${item.job_id}-${item.kind}-${item.episode_id ?? ''}-${idx}`;
                  return (
                    <li key={rowKey} className="routing-item">
                      <div className="routing-item-head">
                        <div className="routing-badges">
                          <span className={`routing-kind routing-kind-${kindMeta.tone}`}>
                            {kindMeta.label}
                          </span>
                          <span className="chip">
                            {item.scope_domain ? scopeLabel(item.scope_domain) : '未指定域'}
                          </span>
                          <span className="badge">{routingMethodLabel(item.method)}</span>
                          {jobShort && (
                            <code className="routing-id" title={`原始采集任务 ${item.job_id}`}>
                              采集 #{jobShort}
                            </code>
                          )}
                          {epShort && (
                            <code className="routing-id" title={`关联情景 ${item.episode_id}`}>
                              情景 #{epShort}
                            </code>
                          )}
                        </div>
                        <span className="mono small routing-time">{fmtTs(item.created_at)}</span>
                      </div>
                      <p className="routing-reason">{item.reason || '—'}</p>
                      {kindMeta.caveat && (
                        <p className={`routing-caveat routing-caveat-${kindMeta.tone}`}>
                          {kindMeta.caveat}
                        </p>
                      )}
                      {preview && (
                        <details
                          key={`${privacy.isolation}-${rowKey}`}
                          className="routing-preview"
                        >
                          <summary className="routing-preview-summary">
                            原始采集短预览（已清洗）
                          </summary>
                          <p className="routing-preview-text">{preview}</p>
                        </details>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </>
        )}
      </div>
    </details>
  );
}
