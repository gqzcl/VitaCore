import { useEffect, useMemo, useState } from 'react';
import type { VitaCtx } from '../App';
import {
  ANONYMOUS_MOTE_TEXT,
  describeCoreEmptyState,
  EXPLICIT_ASK_ONLY_MOTE_TEXT,
  summarizeCoreTide,
} from '../api/source';
import type { AdminMemoryCounts, PersonaMode } from '../api/types';
import { CoreField } from '../components/CoreField';
import { ForgettingCurve } from '../components/ForgettingCurve';
import { FuseGauge } from '../components/FuseGauge';
import { enginesFromOverview, modesFromOverview, SCOPES, type Mote } from '../data/model';
import { LIFE_LABEL, type LifeState } from '../lib/forgetting';
import { greet, SLOT_TITLE, slotOf } from '../lib/voice';
import './CoreRoom.css';

const WEEK = ['日', '一', '二', '三', '四', '五', '六'];

export function CoreRoom({ ctx }: { ctx: VitaCtx }) {
  const { core, persona, personaOverview, mode, setMode, health, recallFuse, source } = ctx;
  const [selected, setSelected] = useState<Mote | null>(null);
  const faces = modesFromOverview(personaOverview);
  const engines = enginesFromOverview(personaOverview);
  const [engine, setEngine] = useState(() => engines[0]?.id ?? 'claude');
  const [swapTick, setSwapTick] = useState(0);
  const [fetchedCounts, setFetchedCounts] = useState<AdminMemoryCounts | null>(null);
  const now = new Date();
  const face = faces.find((f) => f.id === mode) ?? faces[0];
  const blocked = persona?.blocked_domains ?? face?.blocked ?? [];
  const allowed = persona?.allowed_domains ?? face?.allowed ?? [];
  const isIncognito = mode === 'incognito' || face?.isolation === 'incognito' || blocked.includes('*');
  const isWorkIsolated = !isIncognito && (face?.isolation === 'work_isolated' || blocked.includes('personal_life'));
  const coreReady = Boolean(core && (!core.mode || core.mode === mode));

  useEffect(() => {
    if (source.kind === 'live') {
      if (
        !coreReady ||
        core?.briefingError ||
        isIncognito ||
        core?.adminCounts !== undefined ||
        core?.adminRestricted ||
        !ctx.capabilities.isAdmin
      ) {
        setFetchedCounts(null);
        return;
      }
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
  }, [source, core, coreReady, isIncognito, ctx.capabilities.isAdmin]);

  const memCounts = !coreReady || isIncognito || core?.briefingError ? null : (core?.adminCounts ?? fetchedCounts);
  const rawMotes = coreReady ? (core?.motes ?? []) : [];
  const fieldMotes = useMemo(() => {
    if (source.kind !== 'live') return rawMotes;
    if (isIncognito || core?.briefingError) return [];
    return rawMotes.filter((m) => {
      const scope = String(m.scope).trim().toLowerCase();
      if (blocked.includes('*') || blocked.includes(scope)) return false;
      if (isWorkIsolated && (scope === 'personal_life' || scope === 'diary')) return false;
      return true;
    });
  }, [source.kind, rawMotes, isIncognito, core?.briefingError, blocked, isWorkIsolated]);

  const activeSelected = useMemo(() => {
    if (!selected) return null;
    const found = fieldMotes.find((m) => m.id === selected.id) ?? null;
    if (!found) return null;
    if (blocked.includes('*') || blocked.includes(String(found.scope))) return null;
    return found;
  }, [selected, fieldMotes, blocked]);

  useEffect(() => {
    setSelected(null);
  }, [mode, source]);

  const { census, visibleCount, ruleCount } = useMemo(
    () => summarizeCoreTide(fieldMotes, blocked),
    [fieldMotes, blocked]
  );
  const emptyNotice = useMemo(
    () =>
      describeCoreEmptyState({
        sourceKind: source.kind,
        core,
        mode,
        visibleCount,
        isIncognito,
        isWorkIsolated,
        memCounts,
      }),
    [source.kind, core, mode, visibleCount, isIncognito, isWorkIsolated, memCounts]
  );
  const totalStored = memCounts ? memCounts.episodes_total + memCounts.edges_total : null;
  const pendingTotal = memCounts
    ? memCounts.pending_edges + memCounts.pending_episodes + memCounts.pending_proposals
    : 0;
  const fuseLimit = recallFuse?.limit_ms && recallFuse.limit_ms > 0 ? recallFuse.limit_ms : 200;
  const serverRecallMs = typeof recallFuse?.last_latency_ms === 'number' ? recallFuse.last_latency_ms : null;
  const serverDegraded = Boolean(recallFuse?.last_degraded);
  const sealText = ` L0 · ${persona?.persona_id ?? 'persona'} @ ${(persona?.git_commit_sha ?? '').slice(0, 7)} · READ-ONLY · 仅人类可改 ·`;
  const eng = engines.find((e) => e.id === engine) ?? engines[0];

  return (
    <div className="core-room">
      <section className="core-left">
        <div className="eyebrow">
          {now.getFullYear()}.{String(now.getMonth() + 1).padStart(2, '0')}.{String(now.getDate()).padStart(2, '0')} · 周{WEEK[now.getDay()]} · {SLOT_TITLE[slotOf(now)]}
        </div>
        <h1 className="greeting">{greet(mode, now, face?.isolation)}</h1>
        <div className="byline">— {personaOverview?.display_name ?? persona?.display_name ?? 'Vita'} · {face?.short ?? mode}</div>

        <div className="faces" role="radiogroup" aria-label="情境切档">
          {faces.map((f) => (
            <button
              key={f.id}
              role="radio"
              aria-checked={mode === f.id}
              className={mode === f.id ? 'face on' : 'face'}
              onClick={() => setMode(f.id as PersonaMode)}
            >
              <span className="face-glyph">{f.glyph}</span>
              <span className="face-name">{f.short}</span>
              <span className="face-warm" style={{ ['--w' as string]: f.warmth }} />
            </button>
          ))}
        </div>
        <div className="domains">
          <div>
            <label>可读</label>
            {allowed.length ? allowed.map((d) => <span key={d} className="chip">{d}</span>) : <span className="chip mute">无</span>}
          </div>
          <div>
            <label>隔离</label>
            {blocked.length ? blocked.map((d) => <span key={d} className="chip red">{d}</span>) : <span className="chip mute">无</span>}
          </div>
          <p className="domains-note">
            {face?.isolation === 'work_isolated' || blocked.includes('personal_life')
              ? '工作隔离态下，个人生活域在代码层被硬性屏蔽，调用方无法降级——防 MemDrift。'
              : face?.isolation === 'incognito' || blocked.includes('*')
                ? '零召回、零落盘。无痕隐私会话。'
                : '全量记忆态允许生活与工作线索按规则协同召回。'}
          </p>
        </div>

        <Capture ctx={ctx} />
      </section>

      <section className="core-center">
        <CoreField
          motes={fieldMotes}
          graph={coreReady && !core?.briefingError && !isIncognito ? (core?.graph ?? { seed_entities: [], edges: [] }) : { seed_entities: [], edges: [] }}
          graveyard={coreReady && !core?.briefingError && !isIncognito ? (core?.graveyard ?? []) : []}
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
        <div className="legend">
          <span><i className="lg-dot" />明示</span>
          <span><i className="lg-ring" />潜意识</span>
          <span><i className="lg-sq" />心智模型</span>
          <span><i className="lg-dia" />L3 规则 ×{ruleCount}</span>
          <span><i className="lg-cross">✝</i>墓园</span>
          <span><i className="lg-seal" />钉住</span>
        </div>
        <div className="engines">
          <div className="engines-label">推理引擎 · 无状态 · 可热插拔</div>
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
              <>模型会换，她不会。点一个引擎试试。</>
            ) : (
              <>
                已切到 <b>{eng.name}</b> · <code>{eng.wire}</code> / <code>{eng.syntax}</code> · {eng.note} · L0 哈希{' '}
                <code className="seal-code">{(persona?.canonical_hash ?? '').slice(0, 8)}</code> 未变
              </>
            )}
          </div>
        </div>
      </section>

      <aside className="core-right">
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
            {source.kind === 'live'
              ? '仪表仅计服务端内部召回耗时，不含外网/代理到 /healthz 的连接往返。'
              : '样本服务端召回延迟。'}
            服务端超过 {fuseLimit}ms 时切断召回，她仍带着 L0 壳继续说话——绝不吞掉对话。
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
            仅计当前情境画布展示的可见记忆，不等同于全库总存量。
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

        <div className="card ledger-teaser">
          <div className="card-h">
            记忆归属于模型
            <span>{totalStored !== null ? `全库存量 ${totalStored} 条` : '查看流水'}</span>
          </div>
          <p className="small">
            模型写入的无冲突记忆默认即时生效，并可在对话中自纠；仅排他冲突与不可信工具输出进入待审队列。
          </p>
          {memCounts && (
            <div className="core-stock-meta">
              <span>情景 {memCounts.episodes_total}</span>
              <span>事实边 {memCounts.edges_total}</span>
              {memCounts.quarantined_total > 0 && <span>隔离 {memCounts.quarantined_total}</span>}
            </div>
          )}
          <div className="ledger-teaser-actions">
            <button type="button" className="btn-ghost" onClick={() => ctx.openRecallTab('stream')}>
              记忆流水 →
            </button>
            <button type="button" className="btn-ghost" onClick={() => ctx.openRecallTab('pending')}>
              待审队列
              {pendingTotal > 0 ? ` (${pendingTotal})` : ''}
            </button>
          </div>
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
  );
}

function Capture({ ctx }: { ctx: VitaCtx }) {
  const [text, setText] = useState('');
  const [channel, setChannel] = useState<'explicit' | 'subconscious'>('explicit');
  const [scope, setScope] = useState('general');
  const [state, setState] = useState<{ kind: 'idle' | 'confirm' | 'busy' | 'ok' | 'err'; msg?: string }>({ kind: 'idle' });
  const disabled = ctx.mode === 'incognito';
  return (
    <form
      className="capture"
      onSubmit={async (e) => {
        e.preventDefault();
        if (!text.trim() || disabled) return;
        // 实时写入需要二次确认（与现有管理台的 record_insight 确认约束一致）。
        if (ctx.source.kind === 'live' && state.kind !== 'confirm') {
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
              : `已落为 ${r.trust_state}${ctx.source.kind === 'specimen' ? '（样本，不会写入）' : ''}${r.redacted_secrets ? ` · 脱敏 ${r.redacted_secrets} 处` : ''}`,
          });
          ctx.reloadCore();
        } catch (err) {
          setState({ kind: 'err', msg: err instanceof Error ? err.message : String(err) });
        }
      }}
    >
      <label className="capture-label">记一笔</label>
      <textarea
        rows={2}
        value={text}
        disabled={disabled}
        placeholder={disabled ? '无痕模式下她不记任何东西' : '告诉她一件值得记住的事…'}
        onChange={(e) => {
          setText(e.target.value);
          if (state.kind === 'confirm') setState({ kind: 'idle' });
        }}
      />
      <div className="capture-row">
        <div className="seg">
          <button type="button" className={channel === 'explicit' ? 'on' : ''} onClick={() => setChannel('explicit')}>明示</button>
          <button type="button" className={channel === 'subconscious' ? 'on' : ''} onClick={() => setChannel('subconscious')}>潜意识</button>
        </div>
        <select value={scope} onChange={(e) => setScope(e.target.value)} aria-label="作用域">
          {SCOPES.map((s) => (
            <option key={s.id} value={s.id}>{s.label}</option>
          ))}
        </select>
        <button type="submit" className="btn-ink" disabled={disabled || state.kind === 'busy' || !text.trim()}>
          {state.kind === 'busy' ? '…' : state.kind === 'confirm' ? '确认写入' : '交给她'}
        </button>
      </div>
      {state.msg && <p className={state.kind === 'err' ? 'err' : 'ok'}>{state.msg}</p>}
      <p className="hint">经 record_insight 写入；无排他冲突时默认即时生效（verified），仅冲突时进入待审队列。</p>
    </form>
  );
}
