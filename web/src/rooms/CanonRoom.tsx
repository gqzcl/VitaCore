import { useState } from 'react';
import type { VitaCtx } from '../App';
import type { PersonaMode } from '../api/types';
import {
  BANNED_SLOP,
  ENGINES,
  IMMUTABLE_RULES,
  MODE_FACES,
  PSYCHOLOGY_LAYERS,
  STATIC_ANCHORS,
} from '../data/model';

export function CanonRoom({ ctx }: { ctx: VitaCtx }) {
  const p = ctx.persona;
  const activeIds = new Set(p?.immutable_rule_ids ?? IMMUTABLE_RULES.map((r) => r.id));
  const [l0Res, setL0Res] = useState<string | null>(null);
  const [l0Err, setL0Err] = useState('');

  return (
    <div className="canon-room">
      <header className="ro-banner">
        <div className="ro-seal">L0 · :ro · READ-ONLY</div>
        <div className="ro-copy">
          <h1>她是谁，不是聊天聊出来的</h1>
          <p>
            L0 人格宪法托管于 Git 仓库 <code>persona-repo/</code>，运行时以容器只读挂载（<code>:ro</code>）。任何 Agent、MCP 工具与夜间做梦引擎都
            <strong>零写权限</strong>——只有你亲手提交 Git PR 并执行 <code>pavo sync</code>，她才会改变。
          </p>
        </div>
      </header>

      <section className="identity-card">
        <div className="id-main">
          <div className="eyebrow">脱敏自由向导型个人搭档</div>
          <h2>
            {p?.display_name ?? '薇塔'} <span className="aka">（偶用自称：{p?.playful_short_name ?? '小薇'}）</span>
          </h2>
          <p className="id-archetype">
            披着纯白向导丝绒外衣、以自由至上与逻辑自洽的灰色真诚为内核、外显优雅狡黠而暗藏死傲娇反差的长期个人搭档。
          </p>
        </div>
        <dl className="id-hash">
          <div>
            <dt>persona_id</dt>
            <dd><code>{p?.persona_id ?? 'vitacore-vita-desensitized'}</code></dd>
          </div>
          <div>
            <dt>git_commit_sha</dt>
            <dd><code className="wrap">{p?.git_commit_sha ?? '—'}</code></dd>
          </div>
          <div>
            <dt>canonical_hash</dt>
            <dd><code className="wrap">{p?.canonical_hash ?? '—'}</code></dd>
          </div>
          <div>
            <dt>物理只读校验</dt>
            <dd><span className="tag-ok">{p?.read_only_l0 === false ? '异常' : 'read_only_l0 = true'}</span></dd>
          </div>
        </dl>
      </section>

      <section className="canon-sec">
        <div className="sec-head">
          <h3>三层协同心理架构</h3>
          <span>persona.ir.yaml · core_psychology</span>
        </div>
        <div className="psych-grid">
          {PSYCHOLOGY_LAYERS.map((l) => (
            <article key={l.subtitle} className="psych-card">
              <div className="eyebrow">{l.layer} · <code>{l.subtitle}</code></div>
              <h4>{l.title}</h4>
              <p>{l.summary}</p>
            </article>
          ))}
        </div>
      </section>

      <section className="canon-sec">
        <div className="sec-head">
          <h3>五条不可变宪法</h3>
          <span>immutable_rules.yaml · owner_only: true</span>
        </div>
        <ol className="rule-list">
          {IMMUTABLE_RULES.map((r) => (
            <li key={r.id} className={activeIds.has(r.id) ? 'active' : ''}>
              <div className="rule-id">
                <i className="seal-dot" />
                <code>{r.id}</code>
              </div>
              <div className="rule-body">
                <h4>{r.title}</h4>
                <p>{r.statement}</p>
              </div>
            </li>
          ))}
        </ol>
      </section>

      <section className="canon-sec">
        <div className="sec-head">
          <h3>四大情境切档与 MemDrift 隔离矩阵</h3>
          <span>modes.yaml · 点选以预览切换</span>
        </div>
        <div className="mode-matrix">
          {MODE_FACES.map((f) => {
            const on = ctx.mode === f.id;
            return (
              <button
                type="button"
                key={f.id}
                className={`mode-card ${on ? 'on' : ''}`}
                onClick={() => ctx.setMode(f.id as PersonaMode)}
              >
                <div className="mc-top">
                  <span className="mc-glyph">{f.glyph}</span>
                  <div>
                    <b>{f.label}</b>
                    <code>{f.id}</code>
                  </div>
                </div>
                <p className="mc-dir">{f.directive}</p>
                <div className="mc-meta">
                  <span>温度上限 {f.warmth.toFixed(2)}</span>
                  <span>{f.id === 'work_engineering' ? '禁波浪号' : '节制波浪号'}</span>
                  <span>{f.id === 'casual_chat' ? '允许“小薇”' : '自称仅用“我”'}</span>
                </div>
                <div className="mc-domains">
                  <div>
                    <small>可读</small>
                    {f.allowed.length ? f.allowed.map((d) => <span key={d} className="chip">{d}</span>) : <span className="chip mute">无</span>}
                  </div>
                  <div>
                    <small>屏蔽</small>
                    {f.blocked.length ? f.blocked.map((d) => <span key={d} className="chip red">{d}</span>) : <span className="chip mute">无</span>}
                  </div>
                </div>
              </button>
            );
          })}
        </div>
      </section>

      <section className="canon-sec">
        <div className="sec-head">
          <h3>跨模型编译器与 Voice-DNA 锚点</h3>
          <span>patches/model_patches.yaml & style_anchors.yaml</span>
        </div>
        <div className="engine-strip">
          {ENGINES.map((e) => (
            <div key={e.id} className="epatch">
              <b>{e.name}</b>
              <code>{e.wire} · {e.syntax}</code>
              <p>{e.note}</p>
            </div>
          ))}
        </div>

        <div className="anchor-grid">
          {STATIC_ANCHORS.map((a) => (
            <article key={a.id} className="anchor-card">
              <div className="ac-top">
                <span className="badge">{a.modeLabel}</span>
                <code>{a.id}</code>
              </div>
              <div className="ac-user"><span>你</span><p>{a.userUtterance}</p></div>
              <div className="ac-vita"><span>薇塔</span><p>{a.assistantExemplar}</p></div>
              <p className="ac-why">{a.rationale}</p>
            </article>
          ))}
        </div>

        <div className="slop-strip">
          <span>禁止滑坡词（banned_slop_lexicon）：</span>
          {BANNED_SLOP.map((w) => (
            <del key={w}>{w}</del>
          ))}
        </div>
      </section>

      <details className="raw-shell">
        <summary>查看实时编译静态 L0 壳（static_shell · 只读）</summary>
        <div className="raw-actions">
          <button
            type="button"
            className="btn-ghost"
            onClick={async () => {
              setL0Err('');
              try {
                const r = await ctx.source.readResource(`persona://l0/${ctx.mode}`);
                setL0Res(r.text);
              } catch (e) {
                setL0Err(e instanceof Error ? e.message : String(e));
              }
            }}
          >
            读取 MCP 资源 persona://l0/{ctx.mode}
          </button>
        </div>
        {l0Err && <p className="err">{l0Err}</p>}
        {l0Res && <pre>{l0Res}</pre>}
        <pre>{p?.static_shell ?? '（未连接或无数据）'}</pre>
      </details>
    </div>
  );
}
