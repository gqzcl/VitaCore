import { useEffect, useState } from 'react';
import type { CanonTab, PersonaEditTarget, VitaCtx } from '../App';
import { OAuthOwner } from '../components/OAuthOwner';
import { MasksEditor } from '../components/MasksEditor';
import { McpToolsEditor } from '../components/McpToolsEditor';
import { PersonaPreview } from '../components/PersonaPreview';
import { PersonaEditor } from '../components/PersonaEditor';
import {
  enginesFromOverview,
  IMMUTABLE_RULES,
  modesFromOverview,
} from '../data/model';

const ISOLATION_LABEL: Record<string, string> = {
  full: '全量记忆',
  work_isolated: '工作隔离 (屏蔽生活域)',
  incognito: '无痕隐私',
};

export function CanonRoom({ ctx }: { ctx: VitaCtx }) {
  const p = ctx.persona;
  const ov = ctx.personaOverview;
  const [tab, setTab] = useState<CanonTab>('masks');
  const [editorTarget, setEditorTarget] = useState<PersonaEditTarget | null>(null);
  const [modeBusy, setModeBusy] = useState('');
  const [modeMsg, setModeMsg] = useState('');
  const [modeErr, setModeErr] = useState('');
  const [l0Res, setL0Res] = useState<string | null>(null);
  const [l0Err, setL0Err] = useState('');

  useEffect(() => {
    if (ctx.pendingCanonTab) {
      setTab(ctx.pendingCanonTab);
      ctx.clearCanonTab();
    }
  }, [ctx.pendingCanonTab, ctx]);

  useEffect(() => {
    if (ctx.pendingPersonaTarget) {
      setEditorTarget(ctx.pendingPersonaTarget);
      setTab('persona');
      ctx.clearPersonaTarget();
    }
  }, [ctx.pendingPersonaTarget, ctx]);

  const jumpToEdit = (path: string, sectionKey?: string) => {
    setEditorTarget({ path, sectionKey, nonce: Date.now() });
    setTab('persona');
  };

  const displayedRules = ov?.rules?.length ? ov.rules : IMMUTABLE_RULES;
  const activeIds = new Set(p?.immutable_rule_ids ?? displayedRules.map((r) => r.id));
  const modes = modesFromOverview(ov);
  const patches = enginesFromOverview(ov);
  const sections = ov?.sections ?? [];
  const anchors = ov?.anchors ?? [];
  const bannedSlop = ov?.banned_slop ?? [];
  const activeDefault = ov?.active_default_mode ?? ov?.default_mode ?? modes[0]?.id ?? '';
  const canSwitchRuntime = ctx.source.kind === 'specimen' || ctx.capabilities.isAdmin;

  const handleSetServerDefault = async (modeId: string) => {
    setModeBusy(modeId);
    setModeErr('');
    setModeMsg('');
    try {
      await ctx.setServerDefaultMode(modeId);
      const target = modes.find((m) => m.id === modeId);
      setModeMsg(`已将服务端默认情境切换为「${target?.label ?? modeId}」(${modeId})。外部模型调用时无需再猜测 mode。`);
    } catch (e) {
      setModeErr(e instanceof Error ? e.message : String(e));
    } finally {
      setModeBusy('');
    }
  };

  return (
    <div className="canon-room">
      <header className="ro-banner">
        <div className="ro-seal">L0 · 假面 · :ro</div>
        <div className="ro-copy">
          <h1>薇塔的假面</h1>
          <p>
            一个薇塔，一份完整的人生，许许多多张假面。名字与表达随假面变化，长期记忆归于薇塔（小薇）。只有管理员可以修改假面、人格和宪法。
          </p>
        </div>
      </header>

      <nav className="canon-tabs" role="tablist" aria-label="假面、L0 与 MCP 治理视图">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'masks'}
          className={`canon-tab${tab === 'masks' ? ' active' : ''}`}
          onClick={() => setTab('masks')}
        >
          假面管理
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'overview'}
          className={`canon-tab${tab === 'overview' ? ' active' : ''}`}
          onClick={() => setTab('overview')}
        >
          L0 总览
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'persona'}
          className={`canon-tab${tab === 'persona' ? ' active' : ''}`}
          onClick={() => setTab('persona')}
        >
          编辑人格与宪法
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'tools'}
          className={`canon-tab${tab === 'tools' ? ' active' : ''}`}
          onClick={() => setTab('tools')}
        >
          MCP 工具管理
        </button>
        <button type="button" role="tab" aria-selected={tab === 'oauth'}
          className={tab === 'oauth' ? 'canon-tab active' : 'canon-tab'} onClick={() => setTab('oauth')}>
          OAuth 登录
        </button>
      </nav>

      {tab === 'oauth' && <OAuthOwner ctx={ctx} />}

      {tab === 'masks' && <MasksEditor ctx={ctx} />}
      {tab === 'persona' && <PersonaEditor ctx={ctx} target={editorTarget} />}
      {tab === 'tools' && <McpToolsEditor ctx={ctx} />}

      {tab === 'overview' && (
        <>
          <section className="identity-card">
            <div className="id-main">
              <div className="id-top-bar">
                <span className="muted" style={{ fontSize: 13 }}>{ov?.description || 'L0 人格定义'}</span>
                <button
                  type="button"
                  className="btn-link-pill"
                  onClick={() => jumpToEdit('persona.ir.yaml', 'identity')}
                >
                  编辑身份与设定 →
                </button>
              </div>
              <h2>
                {ov?.display_name ?? p?.display_name ?? 'Vita'}
                {(ov?.playful_short_name || p?.playful_short_name) && (
                  <span className="aka">（昵称：{ov?.playful_short_name ?? p?.playful_short_name}）</span>
                )}
              </h2>
              {ov?.archetype && <p className="id-archetype">{ov.archetype}</p>}
              {ov?.relationship_stance && (
                <p className="muted" style={{ marginTop: 6, fontSize: 13 }}>
                  关系定位：{ov.relationship_stance}
                </p>
              )}
            </div>
            <dl className="id-hash">
              <div>
                <dt>persona_id</dt>
                <dd><code>{ov?.persona_id ?? p?.persona_id ?? '—'}</code></dd>
              </div>
              <div>
                <dt>git_commit_sha</dt>
                <dd><code className="wrap">{ov?.git_commit_sha ?? p?.git_commit_sha ?? '—'}</code></dd>
              </div>
              <div>
                <dt>canonical_hash</dt>
                <dd><code className="wrap">{ov?.canonical_hash ?? p?.canonical_hash ?? '—'}</code></dd>
              </div>
              <div>
                <dt>物理只读校验</dt>
                <dd><span className="tag-ok">{p?.read_only_l0 === false ? '异常' : 'read_only_l0 = true'}</span></dd>
              </div>
            </dl>
          </section>

          <section className="panel runtime-mode-bar">
            <div className="runtime-mode-head">
              <div>
                <h3>服务端默认情境与客户端绑定（模型无需自判 mode）</h3>
                <p className="muted" style={{ margin: '4px 0 0', fontSize: 13 }}>
                  当外部模型不传 <code>mode</code> 参数时，后端优先按客户端连接绑定，其次使用下方服务端默认情境。
                  若检测或配置为工作隔离策略，个人生活域会在代码层硬性屏蔽。
                </p>
              </div>
              <span className="pill ok">
                当前默认：<b>{modes.find((m) => m.id === activeDefault)?.label ?? activeDefault}</b> ({activeDefault})
              </span>
            </div>

            <div className="runtime-mode-actions">
              {modes.map((m) => {
                const isDef = m.id === activeDefault;
                return (
                  <button
                    key={m.id}
                    type="button"
                    className={isDef ? 'btn-ink' : 'btn-ghost'}
                    disabled={!canSwitchRuntime || modeBusy !== '' || isDef}
                    onClick={() => void handleSetServerDefault(m.id)}
                  >
                    {modeBusy === m.id ? '切换中…' : isDef ? `✓ ${m.label}` : `设为默认：${m.label}`}
                  </button>
                );
              })}
            </div>

            <div className="runtime-binding-hints">
              <span>客户端按连接固定情境示例：</span>
              <code className="mono">URL: /mcp?mode={ctx.mode}</code>
              <code className="mono">Header: X-Pavo-Mode: {ctx.mode}</code>
              {!canSwitchRuntime && (
                <span className="muted">（实盘切换服务端默认需要 PAVO_ADMIN_API_KEY）</span>
              )}
            </div>
            {modeMsg && <div className="editor-alert ok">{modeMsg}</div>}
            {modeErr && <div className="editor-alert err">{modeErr}</div>}
          </section>

          {sections.map((sec) => (
            <section key={sec.key} className="canon-sec">
              <div className="sec-head">
                <h3>{sec.title}</h3>
                <div className="sec-head-actions">
                  <span>persona.ir.yaml · {sec.key}</span>
                  <button
                    type="button"
                    className="btn-link-pill"
                    onClick={() => jumpToEdit('persona.ir.yaml', sec.key)}
                  >
                    编辑此项 →
                  </button>
                </div>
              </div>
              <div className="psych-grid">
                {sec.items.map((item) => (
                  <article key={`${sec.key}-${item.key}`} className="psych-card">
                    <h4>{item.label}</h4>
                    <p>{item.text}</p>
                  </article>
                ))}
              </div>
            </section>
          ))}

          <section className="canon-sec">
            <div className="sec-head">
              <h3>不可变宪法 ({displayedRules.length} 条)</h3>
              <div className="sec-head-actions">
                <span>immutable_rules.yaml · owner_only: true</span>
                <button
                  type="button"
                  className="btn-link-pill"
                  onClick={() => jumpToEdit('immutable_rules.yaml')}
                >
                  编辑宪法条款 →
                </button>
              </div>
            </div>
            <ol className="rule-list">
              {displayedRules.map((r) => (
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
              <h3>情境切档与 MemDrift 隔离矩阵 ({modes.length} 个情境)</h3>
              <div className="sec-head-actions">
                <span>modes.yaml · 点选卡片以预览</span>
                <button
                  type="button"
                  className="btn-link-pill"
                  onClick={() => jumpToEdit('modes.yaml')}
                >
                  编辑情境矩阵 →
                </button>
              </div>
            </div>
            <div className="mode-matrix">
              {modes.map((f) => {
                const on = ctx.mode === f.id;
                const isDef = f.id === activeDefault;
                const isoText = ISOLATION_LABEL[f.isolation] ?? f.isolation;
                return (
                  <div
                    key={f.id}
                    className={`mode-card ${on ? 'on' : ''}`}
                    role="button"
                    tabIndex={0}
                    onClick={() => ctx.setMode(f.id)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault();
                        ctx.setMode(f.id);
                      }
                    }}
                  >
                    <div className="mc-top">
                      <span className="mc-glyph">{f.glyph}</span>
                      <div style={{ flex: 1, minWidth: 0 }}>
                        <b>{f.label}</b>
                        <code>{f.id}</code>
                      </div>
                      <div className="mc-badges">
                        <span className={`iso-badge iso-${f.isolation === 'work_isolated' ? 'work' : f.isolation === 'incognito' ? 'incognito' : 'full'}`}>
                          {isoText}
                        </span>
                        {isDef && <span className="pill ok">服务端默认</span>}
                      </div>
                    </div>
                    {f.description && <p className="muted" style={{ fontSize: 12.5, margin: 0 }}>{f.description}</p>}
                    <p className="mc-dir">{f.directive}</p>
                    <div className="mc-meta">
                      <span>{on ? '正在预览' : '点击预览'}</span>
                      <button
                        type="button"
                        className="btn-link-pill"
                        onClick={(e) => {
                          e.stopPropagation();
                          jumpToEdit('modes.yaml', f.id);
                        }}
                      >
                        编辑情境
                      </button>
                      {canSwitchRuntime && !isDef && (
                        <button
                          type="button"
                          className="btn-link-pill"
                          onClick={(e) => {
                            e.stopPropagation();
                            void handleSetServerDefault(f.id);
                          }}
                        >
                          设为服务端默认
                        </button>
                      )}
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
                  </div>
                );
              })}
            </div>
          </section>

          {ctx.source.kind === 'live' && <PersonaPreview ctx={ctx} />}

          <section className="canon-sec">
            <div className="sec-head">
              <h3>跨模型编译器{anchors.length > 0 ? '与语气锚点' : ''}</h3>
              <div className="sec-head-actions">
                <span>patches/model_patches.yaml{anchors.length > 0 ? ' & style_anchors.yaml' : ''}</span>
                <button
                  type="button"
                  className="btn-link-pill"
                  onClick={() => jumpToEdit('patches/model_patches.yaml')}
                >
                  编辑模型补丁 →
                </button>
                <button
                  type="button"
                  className="btn-link-pill"
                  onClick={() => jumpToEdit('style_anchors.yaml')}
                >
                  编辑语气锚点 →
                </button>
              </div>
            </div>
            {patches.length > 0 && (
              <div className="engine-strip">
                {patches.map((e) => (
                  <div key={e.id} className="epatch">
                    <b>{e.name}</b>
                    <code>{e.wire} · {e.syntax}</code>
                    <p>{e.note}</p>
                  </div>
                ))}
              </div>
            )}

            {anchors.length > 0 && (
              <div className="anchor-grid">
                {anchors.map((a) => (
                  <article key={a.id} className="anchor-card">
                    <div className="ac-top">
                      <span className="badge">{a.mode_label || a.mode_tag}</span>
                      <code>{a.id}</code>
                    </div>
                    <div className="ac-user"><span>你</span><p>{a.user_utterance}</p></div>
                    <div className="ac-vita"><span>{ov?.display_name ?? p?.display_name ?? '助手'}</span><p>{a.assistant_exemplar}</p></div>
                    {a.reminder && <p className="ac-why">接续提醒 · {a.reminder}</p>}
                    {a.rationale && <p className="ac-why">{a.rationale}</p>}
                  </article>
                ))}
              </div>
            )}

            {bannedSlop.length > 0 && (
              <div className="slop-strip">
                <span>禁止滑坡词（banned_slop_lexicon）：</span>
                {bannedSlop.map((w) => (
                  <del key={w}>{w}</del>
                ))}
                <button
                  type="button"
                  className="btn-link-pill ml-auto"
                  onClick={() => jumpToEdit('persona.ir.yaml', 'banned_slop_lexicon')}
                >
                  编辑禁用词 →
                </button>
              </div>
            )}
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
        </>
      )}
    </div>
  );
}
