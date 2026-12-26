import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { VitaCtx } from '../App';
import type {
  TimelineCursor,
  TimelineLink,
  TimelineLinkRelation,
  TimelineNode,
  TimelineNodeKind,
  TimelineOrder,
} from '../api/types';
import { modesFromOverview, SCOPES } from '../data/model';
import { correctionChains, mergeTimelineLinks, mergeTimelineNodes, visibleTimelineLinks } from '../lib/timeline';
import './ExperienceTimeline.css';
import { EventPerson } from './ParticipantSettings';

const PAGE_SIZE = 15;

const KIND_META: Record<TimelineNodeKind, { label: string; tip: string }> = {
  event: { label: '经历', tip: '实际发生过的事件' },
  memory: { label: '记忆', tip: '筛选提炼后的认知' },
  lesson: { label: '经验', tip: '提炼教训，不等同正式规则' },
  fact: { label: '事实', tip: '已核对的结构化事实' },
  rule: { label: '正式规则', tip: '正式生效的约束规则' },
};

const REL_LABEL: Record<TimelineLinkRelation, string> = {
  derived_from: '提炼自',
  related: '关联（非因果）',
  corrects: '修正',
  reported_cause: '记录所述原因（非证实因果）',
  continues: '延续自',
  supports: '支持',
  challenges: '反例',
};

const scopeName = (s: string) => SCOPES.find((x) => x.id === s)?.label ?? s;
const fmtTime = (iso?: string) => {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
};

export function ExperienceTimeline({ ctx }: { ctx: VitaCtx }) {
  const [input, setInput] = useState('');
  const [query, setQuery] = useState('');
  const [anchorId, setAnchorId] = useState('');
  const [kind, setKind] = useState<TimelineNodeKind | ''>('');
  const [order, setOrder] = useState<TimelineOrder>('desc');

  const [nodes, setNodes] = useState<TimelineNode[]>([]);
  const [links, setLinks] = useState<TimelineLink[]>([]);
  const [total, setTotal] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [nextCursor, setNextCursor] = useState<TimelineCursor | undefined>(undefined);

  const [busy, setBusy] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [err, setErr] = useState('');
  const [version, refresh] = useState(0);

  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  const face = modesFromOverview(ctx.personaOverview).find((f) => f.id === ctx.mode);
  const blocked = ctx.persona?.blocked_domains ?? face?.blocked ?? [];
  const isIncognito = ctx.mode === 'incognito' || face?.isolation === 'incognito' || blocked.includes('*');
  const hidden = !ctx.capabilities.isAdmin || isIncognito;

  useEffect(() => {
    const seq = ++seqRef.current;
    abortRef.current?.abort();
    if (hidden || ctx.tenantOverride) return;

    const controller = new AbortController();
    abortRef.current = controller;

    setBusy(true);
    setLoadingMore(false);
    setErr('');
    setNodes([]);
    setLinks([]);
    setTotal(0);
    setHasMore(false);
    setNextCursor(undefined);

    ctx.client
      .getAdminTimeline(
        {
          mode: ctx.mode,
          order,
          limit: PAGE_SIZE,
          ...(anchorId ? { anchor_id: anchorId } : { q: query || undefined, kind: kind || undefined }),
        },
        { signal: controller.signal }
      )
      .then((page) => {
        if (seq !== reqSeq()) return;
        setNodes(page?.nodes ?? []);
        setLinks(page?.links ?? []);
        setTotal(page?.total ?? (page?.nodes?.length ?? 0));
        setHasMore(Boolean(page?.has_more && page?.next_cursor));
        setNextCursor(page?.next_cursor);
      })
      .catch((e) => {
        if (controller.signal.aborted || seq !== reqSeq()) return;
        setErr(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (seq === reqSeq()) setBusy(false);
      });

    function reqSeq() {
      return seqRef.current;
    }

    return () => {
      controller.abort();
    };
  }, [version, hidden, ctx.client, ctx.mode, ctx.tenantOverride, query, anchorId, kind, order]);

  const loadMore = useCallback(() => {
    if (hidden || ctx.tenantOverride || anchorId || !hasMore || !nextCursor || busy || loadingMore) return;
    const seq = ++seqRef.current;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;

    setLoadingMore(true);
    setErr('');

    ctx.client
      .getAdminTimeline(
        {
          mode: ctx.mode,
          order,
          limit: PAGE_SIZE,
          q: query || undefined,
          kind: kind || undefined,
          cursor_at: nextCursor.occurred_at,
          cursor_id: nextCursor.id,
        },
        { signal: controller.signal }
      )
      .then((page) => {
        if (seq !== seqRef.current) return;
        setNodes((prev) => mergeTimelineNodes(prev, page?.nodes ?? []));
        setLinks((prev) => mergeTimelineLinks(prev, page?.links ?? []));
        setTotal((prev) => page?.total ?? prev);
        setHasMore(Boolean(page?.has_more && page?.next_cursor));
        setNextCursor(page?.next_cursor);
      })
      .catch((e) => {
        if (controller.signal.aborted || seq !== seqRef.current) return;
        setErr(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (seq === seqRef.current) setLoadingMore(false);
      });
  }, [hidden, ctx.tenantOverride, ctx.client, ctx.mode, anchorId, hasMore, nextCursor, busy, loadingMore, order, query, kind]);

  const nodeMap = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);
  const visibleLinks = useMemo(() => visibleTimelineLinks(links, nodeMap), [links, nodeMap]);

  const chains = useMemo(() => correctionChains(visibleLinks), [visibleLinks]);
  if (hidden || ctx.tenantOverride) return null;

  const anchor = anchorId ? nodeMap.get(anchorId) : undefined;
  const pickNode = (id: string) => {
    setQuery('');
    setAnchorId(id);
  };
  const resetRecent = () => {
    setInput('');
    setQuery('');
    setAnchorId('');
    setKind('');
  };
  const pickKind = (nextKind: TimelineNodeKind | '') => {
    setAnchorId('');
    setKind((prev) => (nextKind !== '' && prev === nextKind ? '' : nextKind));
  };
  const shortNode = (id: string) => {
    const n = nodeMap.get(id);
    return n ? `[${KIND_META[n.kind]?.label ?? n.kind}] ${n.summary}` : id;
  };
  const orderLabel = order === 'desc' ? '最新在前' : '从早到晚';
  const headerStatus = anchorId
    ? `两跳关系 · ${anchor ? (KIND_META[anchor.kind]?.label ?? anchor.kind) : anchorId} · ${nodes.length} 条`
    : query
      ? `搜索「${query}」 · 已加载 ${nodes.length} / ${total} 条 · ${orderLabel}`
      : `已加载 ${nodes.length} / ${total} 条 · ${orderLabel}`;

  return (
    <section className="panel exp-tl" aria-label="经历与关联时间线">
      <div className="panel-h">
        <span>经历与关联时间线</span>
        <span>{headerStatus}</span>
      </div>
      <div className="exp-tl-note">
        <span>关联不等于因果；「经验」非「正式规则」；点击节点查看两跳关系。</span>
        <div className="exp-tl-legend" role="group" aria-label="按类型筛选时间线">
          <button
            type="button"
            aria-pressed={!anchorId && kind === ''}
            className={!anchorId && kind === '' ? 'exp-kind-filter on' : 'exp-kind-filter'}
            onClick={() => pickKind('')}
          >
            全部
          </button>
          {(Object.keys(KIND_META) as TimelineNodeKind[]).map((k) => {
            const active = !anchorId && kind === k;
            return (
              <button
                type="button"
                key={k}
                aria-pressed={active}
                className={active ? 'exp-kind exp-kind-btn on' : 'exp-kind exp-kind-btn'}
                data-kind={k}
                title={KIND_META[k].tip}
                onClick={() => pickKind(k)}
              >
                {KIND_META[k].label}
              </button>
            );
          })}
        </div>
      </div>
      <form
        className="exp-tl-bar"
        onSubmit={(e) => {
          e.preventDefault();
          setAnchorId('');
          setQuery(input.trim());
        }}
      >
        <input
          value={input}
          onChange={(e) => setInput(e.target.value)}
          placeholder="搜索经历、记忆、经验、事实或正式规则…"
          aria-label="关键词搜索时间线"
        />
        <div className="seg exp-tl-order" role="group" aria-label="时间线排序">
          <button
            type="button"
            className={order === 'desc' ? 'on' : ''}
            aria-pressed={order === 'desc'}
            disabled={busy && order === 'desc'}
            onClick={() => setOrder('desc')}
          >
            最新在前
          </button>
          <button
            type="button"
            className={order === 'asc' ? 'on' : ''}
            aria-pressed={order === 'asc'}
            disabled={busy && order === 'asc'}
            onClick={() => setOrder('asc')}
          >
            从早到晚
          </button>
        </div>
        <button type="submit" className="btn-ink" disabled={busy}>
          {busy ? '加载中…' : '搜索'}
        </button>
        <button
          type="button"
          className="btn-ghost"
          disabled={busy || (!anchorId && !query && !kind)}
          onClick={resetRecent}
        >
          返回全部
        </button>
      </form>
      {err && (
        <div role="alert" className="err-box">
          {err}
        </div>
      )}
      <div className="exp-tl-grid">
        <div className="exp-tl-list-col">
          <ul className="exp-tl-nodes">
            {!nodes.length && !busy && <li className="exp-tl-empty">当前条件下暂无时间线节点。</li>}
            {!nodes.length && busy && <li className="exp-tl-empty">正在加载时间线…</li>}
            {nodes.map((n) => (
              <li key={n.id}>
                <button
                  type="button"
                  aria-pressed={n.id === anchorId}
                  className={n.id === anchorId ? 'exp-node on' : 'exp-node'}
                  onClick={() => pickNode(n.id)}
                >
                  <div className="exp-node-meta">
                    <span className="exp-kind" data-kind={n.kind} title={KIND_META[n.kind]?.tip}>
                      {KIND_META[n.kind]?.label ?? n.kind}
                    </span>
                    <span className="exp-scope">{scopeName(n.scope)}</span>
                    <time className="mono" title={`发生 ${n.occurred_at} / 记录 ${n.recorded_at}`}>
                      {n.time_basis === 'period' ? '时段起点' : n.time_basis === 'recorded' ? '按记录时间' : '发生'}{' '}
                      {fmtTime(n.occurred_at)} · 记录 {fmtTime(n.recorded_at)}
                    </time>
                  </div>
                  <p>{n.summary}</p>
                </button>
                {n.id === anchorId && n.kind === 'event' && (
                  <EventPerson key={n.id + version} client={ctx.client} node={n} saved={() => refresh((v) => v + 1)} />
                )}
              </li>
            ))}
          </ul>
          {!anchorId && nodes.length > 0 && (
            <div className="exp-tl-footer">
              <span className="exp-tl-progress">
                {hasMore ? `已加载 ${nodes.length} / ${total} 条` : `已显示全部 ${total} 条`}
              </span>
              {hasMore && (
                <button
                  type="button"
                  className="btn-ghost exp-tl-more"
                  disabled={loadingMore || busy}
                  onClick={loadMore}
                >
                  {loadingMore ? '加载中…' : '加载更多'}
                </button>
              )}
            </div>
          )}
        </div>
        <aside className="exp-tl-links">
          <div className="exp-links-h">
            关联边（{visibleLinks.length}）<small>关联不等于因果</small>
          </div>
          {chains.map(chain => <details key={chain.join('/')} className="correction-chain">
            <summary>修正顺序 · {chain.length} 条可见记录</summary>
            <ol>{chain.map((id, i) => <li key={id}>
              <button type="button" aria-pressed={anchorId === id} onClick={() => pickNode(id)}>
                <b>{i === chain.length - 1 ? '当前可见末端' : '已修正'}</b> {shortNode(id)}
              </button>
            </li>)}</ol>
          </details>)}
          {!visibleLinks.length ? (
            <p className="exp-tl-empty">
              {anchorId ? '该节点暂无可见关联边。' : '当前已加载节点间暂无关联边，点击左侧节点可查看完整两跳关系。'}
            </p>
          ) : (
            <ul>
              {visibleLinks.map((l, i) => (
                <li key={`${l.from}-${l.relation}-${l.to}-${i}`} className="exp-link">
                  <button type="button" onClick={() => pickNode(l.from)}>
                    {shortNode(l.from)}
                  </button>
                  <span className="exp-rel" data-rel={l.relation}>
                    {REL_LABEL[l.relation] ?? l.relation}
                  </span>
                  <button type="button" onClick={() => pickNode(l.to)}>
                    {shortNode(l.to)}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </aside>
      </div>
    </section>
  );
}
