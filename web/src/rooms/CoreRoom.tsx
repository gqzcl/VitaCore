import { useEffect, useMemo, useState } from 'react';
import type { VitaCtx } from '../App';
import {
  ANONYMOUS_MOTE_TEXT,
  describeCoreEmptyState,
  EXPLICIT_ASK_ONLY_MOTE_TEXT,
  summarizeCoreTide,
} from '../api/source';
import type { AdminMemoryCounts } from '../api/types';
import { ReviewOverview } from '../components/ReviewOverview';
import { CoreField } from '../components/CoreField';
import { ForgettingCurve } from '../components/ForgettingCurve';
import { FuseGauge } from '../components/FuseGauge';
import { enginesFromOverview, SCOPES, tagLabel, type Mote } from '../data/model';
import { LIFE_LABEL, type LifeState } from '../lib/forgetting';
import { greet } from '../lib/voice';
import { Layers, Network, Inbox, Timer, RefreshCw, ListFilter, PenLine } from 'lucide-react';
import './CoreRoom.css';

const WEEK = ['日', '一', '二', '三', '四', '五', '六'];

export function CoreRoom({ ctx }: { ctx: VitaCtx }) {
  const { core, persona, personaOverview, health, recallFuse, source } = ctx;
  const [selected, setSelected] = useState<Mote | null>(null);
  const engines = enginesFromOverview(personaOverview);
  const [engine, setEngine] = useState(() => engines[0]?.id ?? 'claude');
  const [swapTick, setSwapTick] = useState(0);
  const [fetchedCounts, setFetchedCounts] = useState<AdminMemoryCounts | null>(null);
  const now = new Date();
  const blocked = persona?.blocked_domains ?? [];
  const allowed = persona?.allowed_domains ?? [];
  const coreReady = Boolean(core);

  useEffect(() => {
    if (
      !coreReady ||
      core?.briefingError ||
      core?.adminCounts !== undefined ||
      core?.adminRestricted ||
      !ctx.capabilities.isAdmin
    ) {
      setFetchedCounts(null);
      return;
    }
    let alive = true;
    source
      .adminMemories({ limit: 1, include_quarantined: false })
      .then((res) => {
        if (alive) setFetchedCounts(res.counts);
      })
      .catch(() => {
        if (alive) setFetchedCounts(null);
      });
    return () => {
      alive = false;
    };
  }, [source, core, coreReady, ctx.capabilities.isAdmin]);

  const memCounts = !coreReady || core?.briefingError ? null : (core?.adminCounts ?? fetchedCounts);
  const rawMotes = coreReady ? (core?.motes ?? []) : [];
  const fieldMotes = useMemo(() => {
    if (core?.briefingError) return [];
    return rawMotes.filter((m) => {
      const scope = String(m.scope).trim().toLowerCase();
      if (blocked.includes('*') || blocked.includes(scope)) return false;
      return true;
    });
  }, [rawMotes, core?.briefingError, blocked]);

  const activeSelected = useMemo(() => {
    if (!selected) return null;
    const found = fieldMotes.find((m) => m.id === selected.id) ?? null;
    if (!found) return null;
    if (blocked.includes('*') || blocked.includes(String(found.scope))) return null;
    return found;
  }, [selected, fieldMotes, blocked]);

  useEffect(() => {
    setSelected(null);
  }, [source]);

  const { census, visibleCount, ruleCount } = useMemo(
    () => summarizeCoreTide(fieldMotes, blocked),
    [fieldMotes, blocked]
  );
  const emptyNotice = useMemo(
    () =>
      describeCoreEmptyState({
        core,
        visibleCount,
        memCounts,
      }),
    [core, visibleCount, memCounts]
  );
  const totalStored = memCounts ? memCounts.episodes_total + memCounts.edges_total : null;
  const fuseLimit = recallFuse?.limit_ms && recallFuse.limit_ms > 0 ? recallFuse.limit_ms : 200;
  const serverRecallMs = typeof recallFuse?.last_latency_ms === 'number' ? recallFuse.last_latency_ms : null;
  const serverDegraded = Boolean(recallFuse?.last_degraded);
  const sealText = ` L0 · ${persona?.persona_id ?? 'persona'} @ ${(persona?.git_commit_sha ?? '').slice(0, 7)} · READ-ONLY · 仅人类可改 ·`;
  const eng = engines.find((e) => e.id === engine) ?? engines[0];

  const pending = memCounts ? memCounts.pending_episodes + memCounts.pending_edges + memCounts.pending_proposals : null;
  return (
    <div className="overview">
      <header className="overview-title">
        <div>
          <div className="today">{now.getFullYear()} 年 {now.getMonth()+1} 月 {now.getDate()} 日　星期{WEEK[now.getDay()]}</div>
          <h1>记忆总览</h1>
        </div>
        <div className="overview-actions">
          <button className="btn-ghost quick-jump" onClick={() => {
            const note = document.getElementById('quick-note');
            note?.focus({ preventScroll: true });
            note?.scrollIntoView({ block: 'center' });
          }}>记一笔</button>
          <button className="btn-ghost refresh-home" onClick={ctx.reloadCore} aria-label="刷新总览" title="刷新总览"><RefreshCw size={16} /></button>
          <button className="btn-ink" onClick={() => ctx.openRecallTab('stream')}><ListFilter size={16} />记忆流水</button>
        </div>
      </header>
      <div className="metrics">
        {([
          [Layers, '记忆总量', totalStored, 'stream'],
          [Network, '事实关联', memCounts?.edges_total, 'stream'],
          [Inbox, '记忆待审', pending, 'pending'],
          [Timer, '召回耗时', serverRecallMs, 'recall'],
        ] as const).map(([Icon, label, value, tab]) => (
          <button key={label} onClick={() => ctx.openRecallTab(tab)} title={tab === 'stream' ? '查看记忆流水' : tab === 'pending' ? '查看待审队列' : '打开召回测试'}>
            <Icon size={19} /><span>{label}</span>
            <strong>{value == null ? '—' : value.toLocaleString()}{tab === 'recall' && value != null && <small> ms</small>}</strong>
          </button>
        ))}
      </div>
      <div className="core-room">
      <section className="core-center card">
        <div className="card-h">记忆星图<span>当前展示 {visibleCount} 条</span></div>
        <div className="field-wrap">
        <CoreField
          motes={fieldMotes}
          graph={coreReady && !core?.briefingError ? (core?.graph ?? { seed_entities: [], edges: [] }) : { seed_entities: [], edges: [] }}
          graveyard={coreReady && !core?.briefingError ? (core?.graveyard ?? []) : []}
          blocked={blocked}
          sealText={sealText}
          swapTick={swapTick}
          theme={ctx.theme}
          selectedId={activeSelected?.id}
          onSelect={setSelected}
        />
        {emptyNotice && (
          <div className={`core-empty core-empty-${emptyNotice.tone}`} role={emptyNotice.tone === 'error' ? 'alert' : 'status'}>
            <b>{emptyNotice.title}</b>
            <span>{emptyNotice.detail}</span>
            {(emptyNotice.canRetry || emptyNotice.canOpenStream) && (
              <div className="core-empty-actions">
                {emptyNotice.canRetry && (
                  <button type="button" className="btn-ghost" onClick={() => ctx.reloadCore()}>
                    重试读取
                  </button>
                )}
                {emptyNotice.canOpenStream && (
                  <button type="button" className="btn-ghost" onClick={() => ctx.openRecallTab('stream')}>
                    查看记忆流水 →
                  </button>
                )}
              </div>
            )}
          </div>
        )}
        </div>
        <div className="legend">
          <span><i className="lg-dot" />明示</span>
          <span><i className="lg-ring" />潜意识</span>
          <span><i className="lg-sq" />心智模型</span>
          <span><i className="lg-dia" />L3 规则 ×{ruleCount}</span>
          <span><i className="lg-cross">✝</i>墓园</span>
          <span><i className="lg-seal" />钉住</span>
        </div>
        <div className="scope-list" aria-label="记忆标签">
          {allowed.map(d => <span key={d} className="chip">{tagLabel(d)}</span>)}
          {blocked.map(d => <span key={d} className="chip red">不注入 · {tagLabel(d)}</span>)}
        </div>
        <div className="engines">
          <div className="engines-label">模型适配预览</div>
          <div className="engine-row">
            {engines.map((e) => (
              <button
                key={e.id}
                className={engine === e.id ? 'engine on' : 'engine'}
                onClick={() => {
                  if (e.id === engine) return;
                  setEngine(e.id);
                  setSwapTick((x) => x + 1);
                }}
              >
                {e.name}
              </button>
            ))}
          </div>
          <div className="engine-note" key={swapTick}>
            {swapTick === 0 || !eng ? (
              <>选择模型查看适配参数。</>
            ) : (
              <>
                预览 <b>{eng.name}</b> · <code>{eng.wire}</code> / <code>{eng.syntax}</code> · {eng.note} · L0 哈希{' '}
                <code className="seal-code">{(persona?.canonical_hash ?? '').slice(0, 8)}</code> 未变
              </>
            )}
          </div>
        </div>
      </section>

      <aside className="core-right">
        <Capture ctx={ctx} />
        <div className="card queue"><ReviewOverview ctx={ctx} /></div>
        <div className="card">
          <div className="card-h">召回熔断<span>{fuseLimit} ms</span></div>
          <FuseGauge
            latency={serverRecallMs}
            ok={health?.ok ?? false}
            limit={fuseLimit}
            degraded={serverDegraded}
            waiting={health === null}
            idleLabel="待首次召回采样"
          />
          <div className="core-fuse-meta">
            <span>
              服务端召回 <b>{serverRecallMs !== null ? `${serverRecallMs}ms` : '待采样'}</b>
              {recallFuse?.last_access_track ? ` · ${recallFuse.last_access_track}` : ''}
            </span>
            <span>
              连接往返 <b>{health === null ? '探测中' : health.ok ? `${health.latencyMs}ms` : '不可达'}</b>
            </span>
          </div>
          <p className="small">
            仅计服务端耗时。
            超过 {fuseLimit}ms 后，仅使用基础人格继续对话。
          </p>
        </div>

        <div className="card">
          <div className="card-h">记忆潮汐<span>当前展示 {visibleCount} 粒</span></div>
          <div className={visibleCount === 0 ? 'tide tide-empty' : 'tide'}>
            {visibleCount > 0 &&
              (['pinned', 'active', 'deprioritised', 'archived'] as LifeState[])
                .filter((k) => census[k] > 0)
                .map((k) => (
                  <i key={k} className={`tide-${k}`} style={{ flexGrow: census[k] }} title={`${LIFE_LABEL[k]} ${census[k]}`} />
                ))}
          </div>
          <div className="tide-legend">
            {(['pinned', 'active', 'deprioritised', 'archived'] as LifeState[]).map((k) => (
              <span key={k}>
                <i className={`tide-${k}`} />
                {LIFE_LABEL[k]} <b>{census[k]}</b>
              </span>
            ))}
          </div>
          <p className="small core-card-note">
            仅计画布展示的可见记忆，不等同于全库总存量。
          </p>
        </div>

        <div className="card focus-card">
          {activeSelected ? (
            <>
              <div className="card-h">
                {SCOPES.find((s) => s.id === activeSelected.scope)?.label ?? activeSelected.scope} · {activeSelected.channel === 'subconscious' ? '潜意识' : '明示'}
                <button className="link" onClick={() => setSelected(null)}>×</button>
              </div>
              <p
                className={
                  activeSelected.text === ANONYMOUS_MOTE_TEXT || activeSelected.text === EXPLICIT_ASK_ONLY_MOTE_TEXT
                    ? 'focus-text focus-text-redacted'
                    : 'focus-text'
                }
              >
                {activeSelected.text}
              </p>
              <ForgettingCurve input={activeSelected} ageDays={activeSelected.ageDays} pinned={activeSelected.pinned} />
              <div className="focus-meta">
                <span>重要度 {activeSelected.importance.toFixed(2)}</span>
                <span>唤起度 {activeSelected.arousal.toFixed(2)}</span>
                <span>被想起 {activeSelected.recallCount} 次</span>
                {activeSelected.contradictions > 0 && <span className="red">被纠正 {activeSelected.contradictions} 次</span>}
              </div>
            </>
          ) : (
            <>
              <div className="card-h">遗忘不是删除</div>
              <p className="small">
                越靠近核心的记忆越鲜活；被想起、被看重、带着情绪的记忆会走得更慢。点一粒，看它什么时候会退潮。
              </p>
              <ForgettingCurve input={{ recallCount: 2, importance: 0.6, arousal: 0.4, contradictions: 0 }} ageDays={12} />
            </>
          )}
        </div>

        <button className="card dream-teaser" onClick={() => ctx.go('dream')}>
          <span className="dt-moon" />
          <span>
            <b>今夜的梦</b>
            <small>Light → REM → Deep · 提案停在 Diff 里，等你点头</small>
          </span>
          <span className="arrow">→</span>
        </button>
      </aside>
      </div>
    </div>
  );
}

function Capture({ ctx }: { ctx: VitaCtx }) {
  const [text, setText] = useState('');
  const [channel, setChannel] = useState<'explicit' | 'subconscious'>('explicit');
  const [scope, setScope] = useState('general');
  const [state, setState] = useState<{ kind: 'idle' | 'confirm' | 'busy' | 'ok' | 'err'; msg?: string }>({ kind: 'idle' });
  function resetConfirmation() {
    if (state.kind === 'confirm') setState({ kind: 'idle' });
  }
  function changeChannel(next: typeof channel) {
    setChannel(next);
    resetConfirmation();
  }
  return (
    <form
      className="capture"
      onSubmit={async (e) => {
        e.preventDefault();
        if (!text.trim()) return;
        // 实时写入需要二次确认（与现有管理台的 record_insight 确认约束一致）。
        if (state.kind !== 'confirm') {
          setState({ kind: 'confirm', msg: `将以 ${channel === 'explicit' ? '明示' : '潜意识'} · ${scope} 写入真实记忆库。再点一次「确认写入」。` });
          return;
        }
        setState({ kind: 'busy' });
        try {
          const r = await ctx.source.remember(text.trim(), channel, scope);
          setText('');
          setState({
            kind: 'ok',
            msg: r.blocked_by_tombstone
              ? `被墓碑拦下：${r.tombstone_reason ?? '这件事你让她忘过'}`
              : `已落为 ${r.trust_state}${r.redacted_secrets ? ` · 脱敏 ${r.redacted_secrets} 处` : ''}`,
          });
          ctx.reloadCore();
        } catch (err) {
          setState({ kind: 'err', msg: err instanceof Error ? err.message : String(err) });
        }
      }}
    >
      <label htmlFor="quick-note" className="capture-label"><PenLine size={17} />记一笔</label>
      <p className="welcome">{greet()}</p>
      <textarea
        id="quick-note" rows={3}
        value={text}
        placeholder={'告诉她一件值得记住的事…'}
        onChange={(e) => {
          setText(e.target.value);
          if (state.kind === 'confirm') setState({ kind: 'idle' });
        }}
      />
      <div className="capture-row">
        <div className="seg">
          <button type="button" className={channel === 'explicit' ? 'on' : ''} onClick={() => changeChannel('explicit')}>明示</button>
          <button type="button" className={channel === 'subconscious' ? 'on' : ''} onClick={() => changeChannel('subconscious')}>潜意识</button>
        </div>
        <select value={scope} onChange={(e) => { setScope(e.target.value); resetConfirmation(); }} aria-label="情境标签">
          {SCOPES.map((s) => (
            <option key={s.id} value={s.id}>{s.label}</option>
          ))}
        </select>
        <button type="submit" className="btn-ink" disabled={state.kind === 'busy' || !text.trim()}>
          {state.kind === 'busy' ? '…' : state.kind === 'confirm' ? '确认写入' : '写入记忆'}
        </button>
      </div>
      {state.msg && <p className={state.kind === 'err' ? 'err' : 'ok'}>{state.msg}</p>}
      <p className="hint">写入前会再次确认。存在冲突的记忆将进入待审队列。</p>
    </form>
  );
}
