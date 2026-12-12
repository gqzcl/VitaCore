import { useCallback, useEffect, useRef, useState } from 'react';
import type { RecallTab, VitaCtx } from '../App';
import type { AdminMemoriesSnapshot, AdminMemoryCounts, MemoryItem, PersonaMode, RecallPacket } from '../api/types';
import { ForgettingCurve } from '../components/ForgettingCurve';
import { MemoryLedger } from '../components/MemoryLedger';
import { modesFromOverview, SCOPES } from '../data/model';

const SUGGEST = ['PostgreSQL 存储', '热路径 LLM', '咖啡', '双时态 infinity', '周末徒步'];

const OMIT_LABEL: Record<string, string> = {
  scope_blocked: '域隔离',
  archived: '已沉底',
  budget: '预算截断',
  tombstoned: '墓碑拦截',
};

export function RecallRoom({ ctx }: { ctx: VitaCtx }) {
  const [tab, setTab] = useState<RecallTab>(() => ctx.pendingRecallTab ?? 'recall');
  const [counts, setCounts] = useState<AdminMemoryCounts | null>(null);
  const [q, setQ] = useState('');
  const [packet, setPacket] = useState<RecallPacket | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [asked, setAsked] = useState('');
  const reqSeqRef = useRef(0);

  const { pendingRecallTab, clearRecallTab } = ctx;
  useEffect(() => {
    if (pendingRecallTab) {
      setTab(pendingRecallTab);
      clearRecallTab();
    }
  }, [pendingRecallTab, clearRecallTab]);

  const handleLedgerSnapshot = useCallback((snap: AdminMemoriesSnapshot) => {
    setCounts(snap.counts);
  }, []);

  useEffect(() => {
    let alive = true;
    ctx.source
      .adminMemories({ limit: 1, include_quarantined: false })
      .then((res) => {
        if (alive) setCounts(res.counts);
      })
      .catch(() => {
        if (alive) setCounts(null);
      });
    return () => {
      alive = false;
    };
  }, [ctx.source, ctx.core]);

  const run = async (query: string) => {
    if (!query.trim()) return;
    const seq = ++reqSeqRef.current;
    setBusy(true);
    setErr('');
    setAsked(query);
    try {
      const res = await ctx.source.recall(query.trim(), ctx.mode);
      if (seq !== reqSeqRef.current) return;
      setPacket(res);
    } catch (e) {
      if (seq !== reqSeqRef.current) return;
      setErr(e instanceof Error ? e.message : String(e));
      setPacket(null);
    } finally {
      if (seq === reqSeqRef.current) setBusy(false);
    }
  };

  useEffect(() => {
    if (asked) {
      void run(asked);
    } else if (ctx.source.kind === 'specimen') {
      setQ('PostgreSQL 存储');
      void run('PostgreSQL 存储');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ctx.mode, ctx.source]);

  const tail = packet ? Math.min(1800, packet.included_tokens) : 0;
  const pendingCount = counts ? counts.pending_edges + counts.pending_episodes + counts.pending_proposals : 0;

  return (
    <div className="recall-room">
      <div className="recall-tabs" role="tablist" aria-label="回忆视图切换">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'recall'}
          className={tab === 'recall' ? 'on' : ''}
          onClick={() => setTab('recall')}
        >
          召回实验
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'stream'}
          className={tab === 'stream' ? 'on' : ''}
          onClick={() => setTab('stream')}
        >
          记忆流水 {counts ? `(${counts.episodes_total + counts.edges_total})` : ''}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'pending'}
          className={tab === 'pending' ? 'on' : ''}
          onClick={() => setTab('pending')}
        >
          待审队列 {pendingCount > 0 ? <span className="tab-pill">{pendingCount}</span> : null}
        </button>
      </div>

      {tab !== 'recall' ? (
        <MemoryLedger ctx={ctx} view={tab} onSnapshot={handleLedgerSnapshot} />
      ) : (
        <>
      <form
        className="ask"
        onSubmit={(e) => {
          e.preventDefault();
          void run(q);
        }}
      >
        <label htmlFor="ask">问她记得什么</label>
        <div className="ask-line">
          <input id="ask" value={q} onChange={(e) => setQ(e.target.value)} placeholder="比如：我们为什么换掉 SQLite？" autoComplete="off" />
          <button type="submit" className="btn-ink" disabled={busy}>{busy ? '回想中…' : '回想'}</button>
        </div>
        <div className="suggest">
          {SUGGEST.map((s) => (
            <button
              type="button"
              key={s}
              onClick={() => {
                setQ(s);
                void run(s);
              }}
            >
              {s}
            </button>
          ))}
          <div className="mode-pills" role="radiogroup" aria-label="切换召回情境">
            {modesFromOverview(ctx.personaOverview).map((f) => (
              <button
                type="button"
                key={f.id}
                role="radio"
                aria-checked={ctx.mode === f.id}
                className={ctx.mode === f.id ? 'mpill on' : 'mpill'}
                onClick={() => ctx.setMode(f.id as PersonaMode)}
              >
                {f.glyph} {f.short}
              </button>
            ))}
          </div>
        </div>
      </form>

      <section className="anatomy" aria-label="Split-Prefix 上下文拓扑">
        <div className="anat-head">
          <span>一次请求的上下文，是这样被拼起来的</span>
          <span className="mono">6 桶预算 · Split-Prefix</span>
        </div>
        <div className="anat-bar">
          <div className="seg s-static" style={{ flex: 12 }}><b>Tools</b><small>ASCII 排序</small></div>
          <div className="seg s-static" style={{ flex: 18 }}><b>L0 壳</b><small>日期粒度到日</small></div>
          <div className="seg s-static" style={{ flex: 7 }}><b>锚点</b><small>Voice-DNA</small></div>
          <div className="cache-line"><span>CACHE BOUNDARY</span></div>
          <div className="seg s-hist" style={{ flex: 22 }}><b>净化历史</b><small>跨模型单句摘要</small></div>
          <div className="seg s-tail" style={{ flex: 14 }}>
            <i style={{ width: `${(tail / 1800) * 100}%` }} />
            <b>瞬态记忆</b>
            <small>{packet ? `${packet.included_tokens} / 1800 tok` : '≤ 1800 tok'}</small>
          </div>
          <div className="seg s-out" style={{ flex: 20 }}><b>输出预留</b><small>≥ 4096 tok</small></div>
        </div>
        <div className="anat-foot">
          <span>← 静态前缀：字节稳定，命中 KV 缓存，不混入任何时间戳或记忆</span>
          <span>动态尾部：挂在最新 user 消息末尾，下一轮入库前剥离 →</span>
        </div>
      </section>

      {err && <div className="err-box">{err}</div>}

      {packet ? (
        <div className="recall-grid">
          <Column
            title="明示"
            tag="<explicit_facts>"
            note="可以被自然提起的事实"
            items={packet.explicit_facts}
            empty="没有命中的明示事实。"
          />
          <Column
            title="潜意识"
            tag="<subconscious_context>"
            note="只用于静默校准语气 · IR-003 禁止生硬炫耀“我记得你说过”"
            items={packet.subconscious_hints}
            empty={ctx.mode.startsWith('work') ? '工作态下生活线索已被硬性屏蔽。' : '没有浮上来的潜意识线索。'}
            whisper
          />
          <Column
            title="墓园警告"
            tag="graveyard"
            note="你以前在这里摔过"
            items={packet.graveyard_warnings}
            empty="这条路没人倒下过。"
            grave
          />
          <aside className="recall-side">
            <div className="metric">
              <span>召回耗时</span>
              <b className={packet.latency_ms > 200 ? 'red' : ''}>{packet.latency_ms}<small>ms</small></b>
              <div className="fuse-bar"><i style={{ width: `${Math.min(100, (packet.latency_ms / 200) * 100)}%` }} /></div>
              <small>{packet.degraded ? '已降级：仅透传 L0 壳' : '200ms 熔断线内 · 零外部 LLM 调用'}</small>
            </div>
            <div className="metric">
              <span>被挡在门外</span>
              {Object.keys(packet.omitted_diagnostics ?? {}).length === 0 ? (
                <small>无</small>
              ) : (
                <ul className="omit">
                  {Object.entries(packet.omitted_diagnostics).map(([k, v]) => (
                    <li key={k}><span>{OMIT_LABEL[k] ?? k}</span><b>{v}</b></li>
                  ))}
                </ul>
              )}
              <small>范围优先于排序：先过滤租户、域、信任态与时间点，再打分。</small>
            </div>
            {packet.pinned_mental_models.length > 0 && (
              <div className="metric">
                <span>钉住的心智模型</span>
                <ul className="omit">{packet.pinned_mental_models.map((m) => <li key={m}><span>{m}</span></li>)}</ul>
              </div>
            )}
          </aside>
        </div>
      ) : (
        !busy && (
          <div className="recall-idle">
            <p>四路召回：语义向量 0.35 · 词法 0.20 · 两跳双时态图扩散 0.25 · L1 事实向量 0.20，单条 SQL 内做 RRF，再叠加遗忘衰减。</p>
          </div>
        )
      )}

      {packet && (
        <section className="tail-preview">
          <div className="anat-head"><span>这一段会被附在你下一句话的尾巴上</span><span className="mono">ephemeral tail</span></div>
          <pre>{renderTail(packet)}</pre>
        </section>
      )}

      <Playground />
        </>
      )}
    </div>
  );
}

function renderTail(p: RecallPacket) {
  const line = (i: MemoryItem) => `  - ${i.content}`;
  const parts = ['<vitacore_ephemeral data_only="true">'];
  if (p.explicit_facts.length) parts.push(' <explicit_facts>', ...p.explicit_facts.map(line), ' </explicit_facts>');
  if (p.subconscious_hints.length) parts.push(' <subconscious_context>', ...p.subconscious_hints.map(line), ' </subconscious_context>');
  if (p.graveyard_warnings.length) parts.push(' <graveyard_warnings>', ...p.graveyard_warnings.map(line), ' </graveyard_warnings>');
  if (parts.length === 1) parts.push('  (空 · 本轮无注入)');
  parts.push('</vitacore_ephemeral>');
  return parts.join('\n');
}

function Column(props: {
  title: string;
  tag: string;
  note: string;
  items: MemoryItem[];
  empty: string;
  whisper?: boolean;
  grave?: boolean;
}) {
  return (
    <section className={`rcol ${props.whisper ? 'whisper' : ''} ${props.grave ? 'grave' : ''}`}>
      <header>
        <h3>{props.title}</h3>
        <code>{props.tag}</code>
      </header>
      <p className="rnote">{props.note}</p>
      {props.items.length === 0 ? (
        <p className="rempty">{props.empty}</p>
      ) : (
        <ol>
          {props.items.map((it, i) => (
            <li key={it.id} style={{ animationDelay: `${i * 60}ms` }}>
              <p>{it.content}</p>
              <div className="rmeta">
                <span className="chip" style={{ ['--c' as string]: SCOPES.find((s) => s.id === it.scope_domain)?.hue }}>
                  {SCOPES.find((s) => s.id === it.scope_domain)?.label ?? it.scope_domain}
                </span>
                <span className="score"><i style={{ width: `${Math.round(it.score * 100)}%` }} /></span>
                <span className="mono">{it.score.toFixed(2)}</span>
                <span className="mono dim">{it.token_estimate} tok</span>
              </div>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

function Playground() {
  const [imp, setImp] = useState(0.5);
  const [aro, setAro] = useState(0.3);
  const [rc, setRc] = useState(1);
  const [ct, setCt] = useState(0);
  const [age, setAge] = useState(14);
  return (
    <section className="playground">
      <div className="pg-text">
        <h3>她如何遗忘</h3>
        <p className="formula">
          S = 7 · (1 + 1.5·ln(1+被想起) + 2.5·重要度 + 1.0·唤起度) · 0.5<sup>被纠正</sup>
          <br />
          R(t) = e<sup>−t / S</sup>
        </p>
        <p className="small">R 跌破 0.25 退出默认热召回；跌破 0.08 且未钉住则沉底归档——行仍完整保留，只是不再浮上来。</p>
      </div>
      <div className="pg-controls">
        <Slider label="重要度" value={imp} min={0} max={1} step={0.05} onChange={setImp} />
        <Slider label="唤起度" value={aro} min={0} max={1} step={0.05} onChange={setAro} />
        <Slider label="被想起" value={rc} min={0} max={30} step={1} onChange={setRc} fmt={(v) => `${v} 次`} />
        <Slider label="被纠正" value={ct} min={0} max={3} step={1} onChange={setCt} fmt={(v) => `${v} 次`} />
        <Slider label="已过去" value={age} min={0} max={365} step={1} onChange={setAge} fmt={(v) => `${v} 天`} />
      </div>
      <div className="pg-curve">
        <ForgettingCurve input={{ importance: imp, arousal: aro, recallCount: rc, contradictions: ct }} ageDays={age} height={170} horizon={365} />
      </div>
    </section>
  );
}

function Slider(props: {
  label: string;
  value: number;
  min: number;
  max: number;
  step: number;
  onChange: (v: number) => void;
  fmt?: (v: number) => string;
}) {
  return (
    <label className="slider">
      <span>{props.label}</span>
      <input type="range" min={props.min} max={props.max} step={props.step} value={props.value} onChange={(e) => props.onChange(Number(e.target.value))} />
      <b>{props.fmt ? props.fmt(props.value) : props.value.toFixed(2)}</b>
    </label>
  );
}
