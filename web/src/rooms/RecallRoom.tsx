import { useCallback, useEffect, useRef, useState } from 'react';
import type { RecallTab, VitaCtx } from '../App';
import type { AdminMemoriesSnapshot, AdminMemoryCounts, MemoryItem, PersonaMode, RecallPacket } from '../api/types';
import { ForgettingCurve } from '../components/ForgettingCurve';
import { MemoryLedger } from '../components/MemoryLedger';
import { defaultRange, evidenceDate, Observations, RangeInputs, searchOptions, TraceLine, WindowLabel } from '../components/MemoryEvidence';
import { ReflectionPanel } from '../components/ReflectionPanel';
import { modesFromOverview, SCOPES } from '../data/model';

const SUGGEST = ['PostgreSQL 存储', '热路径 LLM', '咖啡', '双时态 infinity', '周末徒步'];

const KIND: Record<string, string> = { fact: '图谱事实', episode: '情景记忆', event: '经历', rule: '规则', mental_model: '心智模型' };
const OMIT_LABEL: Record<string, string> = {
  silent_limit: '潜意识条数上限',
  explicit: '明示预算不足',
  subconscious: '潜意识预算不足',
  embed_error: '向量服务异常',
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
  const [fields, setFields] = useState(defaultRange);
  const [budget, setBudget] = useState(1500);
  const [trace, setTrace] = useState(true);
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
    const text = query.trim() || (fields.period === 'window' ? '时间线' : '');
    if (!text) return;
    const seq = ++reqSeqRef.current;
    setBusy(true);
    setErr('');
    setPacket(null);
    setAsked(text);
    try {
      const res = await ctx.source.recall(text, ctx.mode, { ...searchOptions(fields), trace, budget_tokens: budget });
      if (seq !== reqSeqRef.current) return;
      setPacket(res);
      ctx.reportRecallTelemetry(res);
    } catch (e) {
      if (seq !== reqSeqRef.current) return;
      setErr(e instanceof Error ? e.message : String(e));
      setPacket(null);
    } finally {
      if (seq === reqSeqRef.current) setBusy(false);
    }
  };

  useEffect(() => {
    if (asked && tab === 'recall') {
      void run(asked);
    } else if (!asked && ctx.source.kind === 'specimen' && tab === 'recall') {
      setQ('PostgreSQL 存储');
      void run('PostgreSQL 存储');
    } else {
      reqSeqRef.current++;
      setPacket(null);
      setBusy(false);
      setErr('');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ctx.mode, ctx.source]);

  const tail = packet ? Math.min(budget, packet.included_tokens) : 0;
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
        <button type="button" role="tab" aria-selected={tab === 'reflect'}
          className={tab === 'reflect' ? 'on' : ''} onClick={() => setTab('reflect')}>
          主题复盘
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

      {tab === 'reflect' ? (
        <ReflectionPanel key={ctx.mode} ctx={ctx} />
      ) : tab !== 'recall' ? (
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
          <input id="ask" value={q} onChange={(e) => setQ(e.target.value)} placeholder={fields.period === 'window' ? '输入关键词，留空查看区间内的事件时间线' : '比如：上周 部署、昨天发生了什么？'} autoComplete="off" />
          <button type="submit" className="btn-ink" disabled={busy || (!q.trim() && fields.period !== 'window')}>{busy ? '回想中…' : !q.trim() && fields.period === 'window' ? '看时间线' : '回想'}</button>
        </div>
        <div className="recall-controls">
          <RangeInputs ctx={ctx} fields={fields} change={setFields} />
          {ctx.source.kind === 'live' && <select aria-label="召回预算" value={budget} disabled={busy}
            onChange={e => { setBudget(Number(e.target.value)); setPacket(null); }}>
            <option value={720}>720 tokens · 自动上下文预算</option>
            <option value={1500}>1500 tokens · 默认</option>
            <option value={1800}>1800 tokens · 上限</option>
          </select>}
          <label><input type="checkbox" checked={trace} onChange={(event) => setTrace(event.target.checked)} />解释排名</label>
        </div>
        {ctx.source.kind === 'specimen' && <p className="small">样本仅模拟关键词、记忆域与指定区间。连接实时服务后可查看相对日期解析、排名和跨会话观察。</p>}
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
          <div className="seg s-static" style={{ flex: 18 }}><b>L0 壳</b><small>静态人格</small></div>
          <div className="seg s-static" style={{ flex: 7 }}><b>锚点</b><small>Voice-DNA</small></div>
          <div className="cache-line"><span>CACHE BOUNDARY</span></div>
          <div className="seg s-hist" style={{ flex: 22 }}><b>净化历史</b><small>跨模型单句摘要</small></div>
          <div className="seg s-tail" style={{ flex: 14 }}>
            <i style={{ width: `${(tail / budget) * 100}%` }} />
            <b>瞬态记忆</b>
            <small>{packet ? `${packet.included_tokens} / ${budget} tok` : `≤ ${budget} tok`}</small>
          </div>
          <div className="seg s-out" style={{ flex: 20 }}><b>输出预留</b><small>≥ 4096 tok</small></div>
        </div>
        <div className="anat-foot">
          <span>← 静态前缀：字节稳定，命中 KV 缓存，不混入任何时间戳或记忆</span>
          <span>动态尾部：挂在最新 user 消息末尾，下一轮入库前剥离 →</span>
        </div>
      </section>

      {err && <div className="err-box">{err}</div>}

      {packet && <>
        <div className="result-heading"><strong>「{asked}」</strong><WindowLabel range={packet.time_window} /></div>
        <Observations items={packet.observations} sources={packet.explicit_facts} />
      </>}
      {packet ? (
        <div className="recall-grid">
          <Column
            title={`明示 · ${packet.explicit_facts.length}`}
            tag="<explicit_facts>"
            note="可直接提及。按来源标注图谱事实、情景记忆与经历。"
            items={packet.explicit_facts}
            empty="没有命中的明示记忆。"
          />
          <Column
            title={`潜意识 · ${packet.subconscious_hints.length}`}
            tag="<subconscious_context>"
            note="仅作静默参考，最多 3 条。包含存为潜意识的记忆和本次未满足明示条件的线索。"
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
              <span>服务端召回耗时</span>
              <b className={packet.degraded || packet.latency_ms > (ctx.recallFuse?.limit_ms ?? 200) ? 'red' : ''}>
                {packet.latency_ms}
                <small>ms</small>
              </b>
              <div className="fuse-bar">
                <i style={{ width: `${Math.min(100, (packet.latency_ms / (ctx.recallFuse?.limit_ms ?? 200)) * 100)}%` }} />
              </div>
              <small>
                {packet.degraded
                  ? '已降级：仅透传 L0 壳'
                  : `${ctx.recallFuse?.limit_ms ?? 200}ms 熔断线内 · 零外部 LLM 调用`}
              </small>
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
              <small>普通检索优先放入评分后的记忆。时间回顾优先展示经历。情景记忆的强度影响排序，预算不足会省略整条。</small>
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
            <p>词法、语义和图谱按各路名次融合。勾选「解释排名」可查看明示记忆的命中路径与分数；静默线索不展示诊断。</p>
          </div>
        )
      )}

      {packet && (
        <section className="tail-preview">
          <div className="anat-head"><span>动态尾部示意 · 不注入排名诊断</span><span className="mono">ephemeral tail</span></div>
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
  for (const item of p.observations ?? []) parts.push(' <observation>跨会话观察（非规则）：' + item.summary + '</observation>');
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
            <li key={it.id} style={{ animationDelay: `${i * 60}ms` }}
              {...(!props.whisper && !props.grave && { id: 'evidence-' + it.id, tabIndex: -1 })}>
              {!props.whisper && !props.grave && <small>[{i + 1}] {KIND[it.kind] ?? it.kind} · {evidenceDate(it)}</small>}
              <p>{it.content}</p>
              {!props.whisper && !props.grave && it.trace && <TraceLine trace={it.trace} />}
              <div className="rmeta">
                <span className="chip" style={{ ['--c' as string]: SCOPES.find((s) => s.id === it.scope_domain)?.hue }}>
                  {SCOPES.find((s) => s.id === it.scope_domain)?.label ?? it.scope_domain}
                </span>
                {!props.whisper && it.trace && <span className="mono">排序分 {it.score.toFixed(5)}</span>}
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
