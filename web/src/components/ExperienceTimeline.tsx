import { useEffect, useMemo, useRef, useState } from 'react';
import type { VitaCtx } from '../App';
import { modesFromOverview, SCOPES } from '../data/model';
import './ExperienceTimeline.css';
import { EventPerson } from './ParticipantSettings';

type NodeKind = 'event' | 'memory' | 'lesson' | 'fact' | 'rule';
type LinkRel = 'derived_from' | 'related' | 'corrects' | 'reported_cause';
interface TimelineNode {
  id: string; kind: NodeKind; summary: string; scope: string; occurred_at: string; recorded_at: string; time_basis?: string;
}
interface TimelineLink { from: string; to: string; relation: LinkRel; }
interface TimelineData { nodes: TimelineNode[]; links: TimelineLink[]; }

const KIND_META: Record<NodeKind, { label: string; tip: string }> = {
  event: { label: '经历', tip: '实际发生过的事件' },
  memory: { label: '记忆', tip: '筛选提炼后的认知' },
  lesson: { label: '经验', tip: '提炼教训，不等同正式规则' },
  fact: { label: '事实', tip: '已核对的结构化事实' },
  rule: { label: '正式规则', tip: '正式生效的约束规则' },
};
const REL_LABEL: Record<LinkRel, string> = {
  derived_from: '提炼自',
  related: '关联（非因果）',
  corrects: '修正',
  reported_cause: '记录所述原因（非证实因果）',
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
  const [data, setData] = useState<TimelineData>({ nodes: [], links: [] });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [version, refresh] = useState(0);
  const seqRef = useRef(0);

  const face = modesFromOverview(ctx.personaOverview).find((f) => f.id === ctx.mode);
  const blocked = ctx.persona?.blocked_domains ?? face?.blocked ?? [];
  const isIncognito = ctx.mode === 'incognito' || face?.isolation === 'incognito' || blocked.includes('*');
  const hidden = ctx.source.kind !== 'live' || !ctx.capabilities.isAdmin || isIncognito;

  useEffect(() => {
    const seq = ++seqRef.current;
    if (hidden || ctx.tenantOverride) return;
    setBusy(true);
    setErr('');
    ctx.client.callTool<TimelineData>('memory_timeline', {
      mode: ctx.mode, limit: 30, ...(anchorId ? { anchor_id: anchorId } : query ? { query } : {}),
    })
      .then(({ result }) => { if (seq === seqRef.current) setData({ nodes: result?.nodes ?? [], links: result?.links ?? [] }); })
      .catch((e) => { if (seq === seqRef.current) setErr(e instanceof Error ? e.message : String(e)); })
      .finally(() => { if (seq === seqRef.current) setBusy(false); });
  }, [version, hidden, ctx.client, ctx.mode, ctx.tenantOverride, query, anchorId]);

  const nodeMap = useMemo(() => new Map(data.nodes.map((n) => [n.id, n])), [data.nodes]);
  if (hidden || ctx.tenantOverride) return null;

  const anchor = anchorId ? nodeMap.get(anchorId) : undefined;
  const pickNode = (id: string) => { setQuery(''); setAnchorId(id); };
  const resetRecent = () => { setInput(''); setQuery(''); setAnchorId(''); };
  const shortNode = (id: string) => {
    const n = nodeMap.get(id);
    return n ? `[${KIND_META[n.kind]?.label ?? n.kind}] ${n.summary}` : id;
  };

  return (
    <section className="panel exp-tl" aria-label="经历与关联时间线">
      <div className="panel-h">
        <span>经历与关联时间线</span>
        <span>{anchorId ? `两跳关系 · ${anchor ? (KIND_META[anchor.kind]?.label ?? anchor.kind) : anchorId}` : query ? `搜索：${query}` : `近期 ${data.nodes.length} 条`}</span>
      </div>
      <div className="exp-tl-note">
        <span>关联不等于因果；「经验」非「正式规则」；点击节点查看两跳关系。</span>
        <div className="exp-tl-legend">
          {(Object.keys(KIND_META) as NodeKind[]).map((k) => (
            <span key={k} className="exp-kind" data-kind={k} title={KIND_META[k].tip}>{KIND_META[k].label}</span>
          ))}
        </div>
      </div>
      <form className="exp-tl-bar" onSubmit={(e) => { e.preventDefault(); setAnchorId(''); setQuery(input.trim()); }}>
        <input value={input} onChange={(e) => setInput(e.target.value)} placeholder="搜索经历、记忆、经验、事实或正式规则…" aria-label="关键词搜索时间线" />
        <button type="submit" className="btn-ink" disabled={busy}>{busy ? '加载中…' : '搜索'}</button>
        <button type="button" className="btn-ghost" disabled={busy || (!anchorId && !query)} onClick={resetRecent}>返回近期列表</button>
      </form>
      {err && <div role="alert" className="err-box">{err}</div>}
      <div className="exp-tl-grid">
        <ul className="exp-tl-nodes">
          {!data.nodes.length && !busy && <li className="exp-tl-empty">当前条件下暂无时间线节点。</li>}
          {data.nodes.map((n) => (
            <li key={n.id}>
              <button type="button" aria-pressed={n.id === anchorId} className={n.id === anchorId ? 'exp-node on' : 'exp-node'} onClick={() => pickNode(n.id)}>
                <div className="exp-node-meta">
                  <span className="exp-kind" data-kind={n.kind} title={KIND_META[n.kind]?.tip}>{KIND_META[n.kind]?.label ?? n.kind}</span>
                  <span className="exp-scope">{scopeName(n.scope)}</span>
                  <time className="mono" title={`发生 ${n.occurred_at} / 记录 ${n.recorded_at}`}>{n.time_basis === 'period' ? '时段起点' : n.time_basis === 'recorded' ? '按记录时间' : '发生'} {fmtTime(n.occurred_at)} · 记录 {fmtTime(n.recorded_at)}</time>
                </div>
                <p>{n.summary}</p>
              </button>
              {n.id === anchorId && n.kind === 'event' && <EventPerson key={n.id+version} client={ctx.client} node={n} saved={()=>refresh(v=>v+1)} />}
            </li>
          ))}
        </ul>
        <aside className="exp-tl-links">
          <div className="exp-links-h">关联边（{data.links.length}）<small>关联不等于因果</small></div>
          {!data.links.length ? <p className="exp-tl-empty">暂无关联边，点击节点查看两跳关系。</p> : (
            <ul>
              {data.links.map((l, i) => (
                <li key={`${l.from}-${l.relation}-${l.to}-${i}`} className="exp-link">
                  <button type="button" onClick={() => pickNode(l.from)}>{shortNode(l.from)}</button>
                  <span className="exp-rel" data-rel={l.relation}>{REL_LABEL[l.relation] ?? l.relation}</span>
                  <button type="button" onClick={() => pickNode(l.to)}>{shortNode(l.to)}</button>
                </li>
              ))}
            </ul>
          )}
        </aside>
      </div>
    </section>
  );
}
