import { useEffect, useMemo, useState } from 'react';
import type { VitaCtx } from '../App';
import type { GraveyardEntry } from '../api/types';

const QUICK = [
  { label: '全部碑文', q: '' },
  { label: 'SQLite', q: 'SQLite' },
  { label: 'tstzrange', q: 'tstzrange' },
  { label: '热路径 LLM', q: '同步' },
  { label: '图遍历', q: '图遍历' },
];

export function GraveyardRoom({ ctx }: { ctx: VitaCtx }) {
  const [query, setQuery] = useState('');
  const [entries, setEntries] = useState<GraveyardEntry[]>([]);
  const [rawRes, setRawRes] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  const run = async (q: string) => {
    setBusy(true);
    setErr('');
    try {
      setEntries(await ctx.source.deadEnds(q.trim()));
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    void run('');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ctx.source]);

  const burnedTotal = useMemo(() => entries.reduce((sum, e) => sum + (e.effort_burned || 0), 0), [entries]);

  return (
    <div className="grave-room">
      <header className="room-head">
        <div>
          <div className="eyebrow">L3 · Dead-End Graveyard · 避坑四元组</div>
          <h1>走不通的路，在这里立碑为鉴</h1>
          <p className="lead">
            每一次把你卡到凌晨的死胡同，都会记成「触发条件 · 放弃方案 · 死因 · 替代方案」四元组。下次动工前先问一声，别交两次同一笔学费。
          </p>
        </div>
        <div className="grave-tally">
          <div>
            <span>已立碑</span>
            <b>{entries.length}</b>
            <small>座</small>
          </div>
          <div>
            <span>累计学费</span>
            <b>{burnedTotal}</b>
            <small>小时</small>
          </div>
        </div>
      </header>

      <form
        className="grave-search"
        onSubmit={(e) => {
          e.preventDefault();
          void run(query);
        }}
      >
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="准备动手之前，先查查：比如 SQLite 锁、infinity、同步抽取…"
          aria-label="预检死胡同"
        />
        <button type="submit" className="btn-ink" disabled={busy}>
          {busy ? '翻碑中…' : '预检死胡同'}
        </button>
        <div className="seed-chips">
          {QUICK.map((c) => (
            <button
              type="button"
              key={c.label}
              className={query === c.q ? 'on' : ''}
              onClick={() => {
                setQuery(c.q);
                void run(c.q);
              }}
            >
              {c.label}
            </button>
          ))}
          <button
            type="button"
            onClick={async () => {
              if (rawRes !== null) {
                setRawRes(null);
                return;
              }
              try {
                const r = await ctx.source.readResource('memory://graveyard/active');
                setRawRes(r.text);
              } catch (e) {
                setErr(e instanceof Error ? e.message : String(e));
              }
            }}
          >
            {rawRes !== null ? '收起资源原文' : 'memory://graveyard/active'}
          </button>
        </div>
      </form>

      {rawRes !== null && <pre className="res-inline">{rawRes}</pre>}

      {err && <div className="err-box">{err}</div>}

      {entries.length === 0 ? (
        <div className="grave-empty">
          <h3>此处无碑</h3>
          <p>当前检索条件没有匹配的死胡同记录——你可以用新思路谨慎试探，或者通过离线做梦 / <code>pavo graveyard</code> 沉淀下一座碑。</p>
        </div>
      ) : (
        <div className="stele-grid">
          {entries.map((g) => (
            <article key={g.rule_id} className="stele">
              <header className="stele-head">
                <div className="stele-id">
                  <span className="stele-cross" aria-hidden="true">✝</span>
                  <code>{g.rule_id}</code>
                </div>
                <div className="stele-right">
                  {g.similarity > 0 && query.trim() && (
                    <span className="mono dim">匹配 {(g.similarity * 100).toFixed(0)}%</span>
                  )}
                  <span className="burned-stamp">烧掉 {g.effort_burned}h</span>
                </div>
              </header>

              <h2>{g.title}</h2>
              <div className="stele-trigger">
                <span>当</span>
                <p>{g.trigger_condition}</p>
              </div>

              <div className="stele-dead">
                <label>✕ 走不通</label>
                <p className="abandoned">{g.abandoned_approach}</p>
                <p className="reason">死因：{g.failure_reason}</p>
              </div>

              <div className="stele-live">
                <label>→ 改走</label>
                <p>{g.working_alternative}</p>
              </div>

              <footer className="stele-foot">{g.guidance_body}</footer>
            </article>
          ))}
        </div>
      )}
    </div>
  );
}
