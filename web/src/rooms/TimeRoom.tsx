import { ExperienceTimeline } from '../components/ExperienceTimeline';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { VitaCtx } from '../App';
import { SPECIMEN_TIMELINE } from '../api/source';
import type { GraphEdgeDetail, GraphNode, GraphQueryResult } from '../api/types';
import { GovernancePanel } from '../components/GovernancePanel';
import { modesFromOverview, SCOPES } from '../data/model';

function localMinute(ms: number) {
  return new Date(ms - new Date(ms).getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

function fmtDate(iso?: string) {
  if (!iso) return 'NULL (进行中)';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getFullYear()}.${String(d.getMonth() + 1).padStart(2, '0')}.${String(d.getDate()).padStart(2, '0')}`;
}

export function TimeRoom({ ctx }: { ctx: VitaCtx }) {
  const [query, setQuery] = useState('我');
  const [submitted, setSubmitted] = useState('我');
  const [cutoff, setCutoff] = useState<number | null>(null);
  const [anchorNow, setAnchorNow] = useState(() => Date.now());
  const [graph, setGraph] = useState<GraphQueryResult>({ seed_entities: [], edges: [] });
  const [selected, setSelected] = useState<GraphEdgeDetail | null>(null);
  const [sideTab, setSideTab] = useState<'evidence' | 'models' | 'gov'>('evidence');
  const [mmRaw, setMmRaw] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const reqSeqRef = useRef(0);

  const faces = modesFromOverview(ctx.personaOverview);
  const face = faces.find((f) => f.id === ctx.mode) ?? faces[0];
  const blocked = ctx.persona?.blocked_domains ?? face?.blocked ?? [];
  const asOfMs = cutoff ?? anchorNow;
  const asOfIso = cutoff === null ? undefined : new Date(cutoff).toISOString();

  const fetchGraph = useCallback(() => {
    const seq = ++reqSeqRef.current;
    setBusy(true);
    setErr('');
    ctx.source
      .graph(submitted || '我', ctx.mode, asOfIso)
      .then((res) => {
        if (seq !== reqSeqRef.current) return;
        setGraph(res);
        setAnchorNow(Date.now());
        const list = res.edges ?? [];
        setSelected((prev) => (list.find(e => e.edge_id === prev?.edge_id) ?? list[0] ?? null));
      })
      .catch((e) => {
        if (seq !== reqSeqRef.current) return;
        setGraph({ seed_entities: [], edges: [] });
        setSelected(null);
        setErr(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (seq === reqSeqRef.current) setBusy(false);
      });
  }, [ctx.source, ctx.mode, submitted, asOfIso]);

  useEffect(() => {
    setGraph({ seed_entities: [], edges: [] });
    setSelected(null);
    return () => { reqSeqRef.current++; };
  }, [ctx.source, ctx.mode]);

  useEffect(() => {
    const t = setTimeout(() => {
      fetchGraph();
    }, 100);
    return () => clearTimeout(t);
  }, [fetchGraph]);

  // 样本模式下显示完整双时态长条（包含已失效与未来节点），使时间游标能扫过演化历程；实时模式使用服务端切片。
  const timelineEdges = useMemo(() => {
    const base =
      ctx.source.kind === 'specimen'
        ? SPECIMEN_TIMELINE.filter((e) => !blocked.includes('*') && !blocked.includes(e.scope_domain)).filter(
            (e) =>
              !submitted ||
              submitted === '我' ||
              `${e.src_name}${e.dst_name ?? ''}${e.literal_value ?? ''}${e.fact_sentence}`.includes(submitted)
          )
        : graph.edges ?? [];
    return [...base].sort((a, b) => Date.parse(a.valid_from) - Date.parse(b.valid_from));
  }, [ctx.source.kind, blocked, submitted, graph.edges]);

  const activeEdges = useMemo(() => {
    return timelineEdges.filter((e) => {
      const from = Date.parse(e.valid_from);
      const to = e.valid_to ? Date.parse(e.valid_to) : Infinity;
      return from <= asOfMs && asOfMs < to;
    });
  }, [timelineEdges, asOfMs]);

  const nowMs = anchorNow;
  const minMs = Math.min(nowMs - 60_000, asOfMs, ...timelineEdges.map(e => Date.parse(e.valid_from)));
  const axisLabel = (ms: number) => localMinute(ms).replace('T', ' ');
  const seeds = Array.from(new Set(['我', ...timelineEdges.flatMap(e => [e.src_name, e.dst_name])])).filter((name): name is string => !!name).slice(0, 6);
  const pctAt = (ms: number) => Math.max(0, Math.min(100, ((ms - minMs) / (nowMs - minMs)) * 100));
  const cursorPct = pctAt(asOfMs);

  const models = ctx.core?.briefing.mental_models ?? [];

  return (
    <div className="time-room">
      <ExperienceTimeline key={ctx.mode} ctx={ctx} />
      <header className="room-head">
        <div>
          <div className="eyebrow">L1 · 双时态图谱</div>
          <h1>图谱事实随时间的变化</h1>
          <p className="lead">
            按生效时间查看当时成立的事实，点选关系可核对系统记录时间和原文。已撤销的错误记录不参与展示。
          </p>
        </div>
        <div className="scrubber-card">
          <div className="scrubber-top">
            <span>时间切片游标 <code>as_of</code></span>
            <b>{cutoff === null ? '实时切片' : axisLabel(asOfMs)}</b>
          </div>
          <div className="scrubber-jumps">
            <input type="datetime-local" aria-label="按时间查看生效事实" max={localMinute(anchorNow)}
              value={localMinute(asOfMs)}
              onChange={e => {
                const time = e.target.value && new Date(e.target.value).getTime();
                if (typeof time === 'number' && Number.isFinite(time) && time <= Date.now()) setCutoff(time);
              }} />
            <button type="button" className={cutoff === null ? 'on' : ''} onClick={() => setCutoff(null)}>今天 · 实时</button>
          </div>
        </div>
      </header>

      <form
        className="time-bar"
        onSubmit={(e) => {
          e.preventDefault();
          setSubmitted(query.trim() || '我');
        }}
      >
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索实体、事实正文或取值"
          aria-label="检索图谱实体"
        />
        <button type="submit" className="btn-ink" disabled={busy}>
          {busy ? '扩散中…' : '检索子图'}
        </button>
        <button
          type="button"
          className="btn-ghost"
          disabled={busy}
          onClick={() => {
            fetchGraph();
            ctx.reloadCore();
          }}
        >
          刷新
        </button>
        <div className="seed-chips">
          {seeds.map((name) => (
            <button
              type="button"
              key={name}
              className={submitted === name ? 'on' : ''}
              onClick={() => {
                setQuery(name);
                setSubmitted(name);
              }}
            >
              {name}
            </button>
          ))}
        </div>
        <span className="mode-pill-inline">
          {face.short} · {blocked.includes('personal_life') ? '生活域已屏蔽' : blocked.includes('*') ? '无痕屏蔽全部' : '全作用域可读'}
        </span>
      </form>

      {err && <div className="err-box">{err}</div>}

      <div className="time-grid">
        <div className="time-main">
          <section className="panel swimlanes">
            <div className="panel-h">
              <span>双时态演化泳道（{activeEdges.length} / {timelineEdges.length} 条在此刻有效）</span>
              <span className="mono">tstzrange(valid_from, valid_to, '[)')</span>
            </div>

            {timelineEdges.length === 0 ? (
              <p className="empty-note">该日期与作用域下未找到生效的图谱事实。经历和情景记忆请在召回实验中查询。</p>
            ) : (
              <div className="lane-stage">
                <div className="lane-axis">
                  <span>{axisLabel(minMs)}</span>
                  <span>{axisLabel(nowMs)}</span>
                </div>
                <div className="lane-rows">
                  <div className="asof-cursor" style={{ left: `calc(168px + (100% - 168px) * ${cursorPct / 100})` }}>
                    <span>as_of</span>
                  </div>
                  {timelineEdges.map((edge) => {
                    const fromMs = Date.parse(edge.valid_from);
                    const toMs = edge.valid_to ? Date.parse(edge.valid_to) : nowMs;
                    const left = pctAt(fromMs);
                    const right = edge.valid_upper_inf ? 100 : pctAt(toMs);
                    const width = Math.max(2.5, right - left);
                    const isActive = fromMs <= asOfMs && asOfMs < (edge.valid_to ? toMs : Infinity);
                    const isSel = selected?.edge_id === edge.edge_id;
                    const scopeHue = SCOPES.find((s) => s.id === edge.scope_domain)?.hue ?? 'var(--ink-2)';
                    const isConflict = edge.conflict_flag || edge.trust_state === 'candidate';
                    return (
                      <button
                        type="button"
                        key={edge.edge_id}
                        className={`lane-row ${isActive ? 'active' : 'past'} ${isSel ? 'selected' : ''}`}
                        onClick={() => {
                          setSelected(edge);
                          setSideTab('evidence');
                        }}
                      >
                        <span className="lane-label" title={`${edge.src_name} · ${edge.predicate}`}>
                          <b>{edge.src_name}</b>
                          <small>{edge.predicate}</small>
                        </span>
                        <span className="lane-track">
                          <span
                            className={`lane-bar ${edge.valid_upper_inf ? 'open' : 'closed'} ${isConflict ? 'conflict' : ''}`}
                            style={{ left: `${Math.min(left, 100 - width)}%`, width: `${width}%`, ['--bar-c' as string]: scopeHue }}
                          >
                            <span className="bar-text">
                              {edge.dst_name ?? edge.literal_value ?? edge.fact_sentence}
                              {edge.valid_upper_inf ? ' → NULL' : ''}
                            </span>
                          </span>
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}
          </section>

          <section className="panel constellation-panel">
            <div className="panel-h">
              <span>关系图 · {activeEdges.filter(e => e.depth !== 2).length} 条一跳、{activeEdges.filter(e => e.depth === 2).length} 条二跳</span>
              <span className="mono">WITH RECURSIVE · depth ≤ 2</span>
            </div>
            {activeEdges.length > 0 && activeEdges.every(e => !e.dst_entity_id) && <p className="small">当前事实的取值均为文本，没有可继续遍历的目标实体。</p>}
            <Constellation
              nodes={graph.seed_entities ?? []}
              edges={activeEdges}
              selectedId={selected?.edge_id}
              onPickEdge={(edge) => {
                setSelected(edge);
                setSideTab('evidence');
              }}
              onPickNode={(name) => {
                setQuery(name);
                setSubmitted(name);
              }}
            />
          </section>
        </div>

        <aside className="time-side">
          <div className="side-tabs" role="tablist">
            <button type="button" role="tab" aria-selected={sideTab === 'evidence'} className={sideTab === 'evidence' ? 'on' : ''} onClick={() => setSideTab('evidence')}>
              证据抽屉
            </button>
            <button type="button" role="tab" aria-selected={sideTab === 'models'} className={sideTab === 'models' ? 'on' : ''} onClick={() => setSideTab('models')}>
              心智模型 ({models.length})
            </button>
            <button type="button" role="tab" aria-selected={sideTab === 'gov'} className={sideTab === 'gov' ? 'on' : ''} onClick={() => setSideTab('gov')}>
              治理动作
            </button>
          </div>

          {sideTab === 'gov' ? (
            <GovernancePanel ctx={ctx} />
          ) : sideTab === 'evidence' ? (
            selected ? (
              <div className="evidence-drawer">
                <div className="ev-triple">
                  <span>{selected.src_name}</span>
                  <code>{selected.predicate}</code>
                  <span>{selected.dst_name ?? selected.literal_value}</span>
                </div>
                <p className="ev-sentence">{selected.fact_sentence}</p>

                <dl className="ev-times">
                  <div>
                    <dt>业务有效时间 valid_period</dt>
                    <dd>
                      <code>[{fmtDate(selected.valid_from)}, {fmtDate(selected.valid_to)})</code>
                      {selected.valid_upper_inf && <span className="tag-ok">upper_inf = true</span>}
                    </dd>
                  </div>
                  <div>
                    <dt>系统记录时间 system_from</dt>
                    <dd><code>{fmtDate(selected.system_from)}</code></dd>
                  </div>
                </dl>

                <div className="ev-badges">
                  <span className={`badge ${selected.trust_state === 'verified' ? 'ok' : selected.conflict_flag ? 'red' : ''}`}>
                    {selected.trust_state}
                  </span>
                  <span className="badge">{selected.source_trust_tier}</span>
                  <span className="badge">{SCOPES.find((s) => s.id === selected.scope_domain)?.label ?? selected.scope_domain}</span>
                  {selected.is_exclusive && <span className="badge">排他 · btree_gist</span>}
                  {selected.stance_delta && <span className="badge red">{selected.stance_delta}</span>}
                </div>

                <div className="ev-conf">
                  <span>置信度</span>
                  <div className="conf-bar"><i style={{ width: `${Math.round(selected.confidence * 100)}%` }} /></div>
                  <b>{selected.confidence.toFixed(2)}</b>
                </div>

                <div className="ev-quotes">
                  <h4>原文引证 · Evidence Before Belief</h4>
                  {selected.source_quotes && selected.source_quotes.length > 0 ? (
                    selected.source_quotes.map((qt, idx) => (
                      <blockquote key={idx}>「{qt}」</blockquote>
                    ))
                  ) : (
                    <p className="small">此边未附带原文摘录（session {selected.source_session_id}）。</p>
                  )}
                </div>
              </div>
            ) : (
              <div className="evidence-drawer empty">
                <p>在左侧泳道或关系星座中点选一条事实边，查看它的双时态区间与原文引证。</p>
              </div>
            )
          ) : (
            <div className="models-list">
              {models.length === 0 ? (
                <p className="small">当前模态下无可见心智模型页。</p>
              ) : (
                models.map((mm) => (
                  <article key={mm.model_page_id} className="mm-card">
                    <div className="mm-head">
                      <b>{mm.title}</b>
                      <span className="mono">v{mm.version_no}</span>
                    </div>
                    <div className="mm-meta">
                      <code>{mm.topic_slug}</code>
                      <span>证据 ×{mm.evidence_count}</span>
                      {mm.is_pinned_briefing && <span className="tag-ok">已钉简报</span>}
                      <button
                        type="button"
                        className="link ml-auto"
                        onClick={async () => {
                          if (mmRaw[mm.topic_slug] !== undefined) {
                            setMmRaw((p) => {
                              const n = { ...p };
                              delete n[mm.topic_slug];
                              return n;
                            });
                            return;
                          }
                          try {
                            const r = await ctx.source.readResource(`memory://mental-models/${mm.topic_slug}`);
                            setMmRaw((p) => ({ ...p, [mm.topic_slug]: r.text }));
                          } catch (e) {
                            setGraph({ seed_entities: [], edges: [] });
        setSelected(null);
        setErr(e instanceof Error ? e.message : String(e));
                          }
                        }}
                      >
                        {mmRaw[mm.topic_slug] !== undefined ? '收起原文' : '原文资源'}
                      </button>
                    </div>
                    {mmRaw[mm.topic_slug] !== undefined ? (
                      <pre className="res-inline">{mmRaw[mm.topic_slug]}</pre>
                    ) : (
                      <ul className="mm-lines">
                        {mm.markdown_content
                          .split('\n')
                          .filter((l) => l.trim())
                          .map((line, idx) => (
                            <li key={idx}>{line.replace(/^[-*]\s*/, '')}</li>
                          ))}
                      </ul>
                    )}
                  </article>
                ))
              )}
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}

function Constellation(props: {
  nodes: GraphNode[];
  edges: GraphEdgeDetail[];
  selectedId?: string;
  onPickEdge: (e: GraphEdgeDetail) => void;
  onPickNode: (name: string) => void;
}) {
  const { nodes, edges, selectedId, onPickEdge, onPickNode } = props;
  const W = 640;
  const H = 270;
  const cx = W / 2;
  const cy = H / 2;

  const { pts, extras } = useMemo(() => {
    const map = new Map<string, { x: number; y: number; name: string; scope: string; mentions: number }>();
    const names = new Map<string, { scope: string; mentions: number }>();
    nodes.forEach((n) => names.set(n.canonical_name, { scope: n.scope_domain, mentions: n.mention_count ?? 4 }));
    edges.forEach((e) => {
      if (!names.has(e.src_name)) names.set(e.src_name, { scope: e.scope_domain, mentions: 3 });
      const dst = e.dst_name ?? e.literal_value;
      if (dst && !names.has(dst)) names.set(dst, { scope: e.scope_domain, mentions: 2 });
    });
    const list = Array.from(names.entries()).slice(0, 14);
    const rx = 190;
    const ry = 98;
    list.forEach(([name, meta], i) => {
      if (name === edges[0]?.src_name) {
        map.set(name, { x: list.length === 2 ? cx - 170 : cx, y: cy, name, ...meta });
      } else {
        const angle = (i / Math.max(1, list.length)) * Math.PI * 2 + Math.PI;
        map.set(name, { x: cx + Math.cos(angle) * rx, y: cy + Math.sin(angle) * ry, name, ...meta });
      }
    });
    return { pts: map, extras: Array.from(map.values()) };
  }, [nodes, edges, cx, cy]);

  if (edges.length === 0) {
    return <p className="empty-note">当前时间切片暂无连通边。</p>;
  }

  return (
    <svg className="constellation" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="L1 双时态知识图谱局部子图">
      {edges.map((e, i) => {
        const p0 = pts.get(e.src_name);
        const dst = e.dst_name ?? e.literal_value ?? '';
        const p1 = pts.get(dst);
        if (!p0 || !p1) return null;
        const dx = p1.x - p0.x;
        const dy = p1.y - p0.y;
        const len = Math.hypot(dx, dy) || 1;
        const sign = i % 2 === 0 ? -1 : 1;
        const bow = sign * (22 + (i % 3) * 8);
        const mx = (p0.x + p1.x) / 2 + (-dy / len) * bow;
        const my = (p0.y + p1.y) / 2 + (dx / len) * bow;
        const lx = 0.25 * p0.x + 0.5 * mx + 0.25 * p1.x;
        const ly = 0.25 * p0.y + 0.5 * my + 0.25 * p1.y;
        const sel = e.edge_id === selectedId;
        const d = `M ${p0.x} ${p0.y} Q ${mx} ${my} ${p1.x} ${p1.y}`;
        return (
          <g key={e.edge_id} className={`c-edge ${sel ? 'sel' : ''} ${e.conflict_flag ? 'conflict' : ''}`} onClick={() => onPickEdge(e)}>
            <path d={d} className="c-hit" />
            <path d={d} strokeDasharray={e.trust_state === 'candidate' ? '4 4' : undefined} />
            <text x={lx} y={ly} dy={-4} textAnchor="middle">{e.predicate}</text>
          </g>
        );
      })}
      {extras.map((nd) => {
        const r = 4 + Math.min(5, nd.mentions / 14);
        const hue = SCOPES.find((s) => s.id === nd.scope)?.hue ?? 'var(--ink)';
        return (
          <g key={nd.name} className="c-node" onClick={() => {
              const edge = edges.find(e => !e.dst_entity_id && e.literal_value === nd.name);
              if (edge) onPickEdge(edge); else onPickNode(nd.name);
            }}>
            <circle cx={nd.x} cy={nd.y} r={r} fill={hue} />
            <text x={nd.x} y={nd.y + r + 13} textAnchor="middle">
              {(Array.from(nd.name).slice(0, extras.length === 2 ? 56 : 14).join('').match(/.{1,14}/gu) ?? []).map((line, i, lines) =>
                <tspan key={i} x={nd.x} dy={i ? 16 : 0}>{line}{i === lines.length - 1 && lines.join('') !== nd.name ? '…' : ''}</tspan>)}
            </text>
            <title>{nd.name}</title>
          </g>
        );
      })}
    </svg>
  );
}
