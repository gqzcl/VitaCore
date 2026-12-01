import React, { useState } from 'react';
import { VitaCoreMcpClient } from '../api/mcpClient';
import {
  CheckDeadEndsResult,
  GraveyardEntry,
  McpClientError,
  MemoryBriefing,
  MentalModelPage,
  PersonaContext,
  PersonaMode,
} from '../api/types';
import { ErrorNotice } from '../components/ErrorNotice';
import { StatusBadge } from '../components/StatusBadge';
import {
  PERSONA_MODE_LABELS,
  SCOPE_OPTIONS,
  formatDateTime,
  formatNumber,
} from '../utils/format';

export interface PersonaGraveyardPageProps {
  client: VitaCoreMcpClient;
  tenantOverride: string;
}

export const PersonaGraveyardPage: React.FC<PersonaGraveyardPageProps> = ({
  client,
  tenantOverride,
}) => {
  // L0 Persona state (strictly read-only)
  const [personaMode, setPersonaMode] = useState<PersonaMode>('work_engineering');
  const [personaSource, setPersonaSource] = useState<'tool' | 'resource'>('tool');
  const [personaLoading, setPersonaLoading] = useState(false);
  const [personaError, setPersonaError] = useState<unknown>(null);
  const [personaData, setPersonaData] = useState<PersonaContext | null>(null);

  // Graveyard state
  const [graveyardQuery, setGraveyardQuery] = useState('');
  const [graveyardScopes, setGraveyardScopes] = useState<string[]>([]);
  const [graveyardLoading, setGraveyardLoading] = useState(false);
  const [graveyardError, setGraveyardError] = useState<unknown>(null);
  const [graveyardEntries, setGraveyardEntries] = useState<GraveyardEntry[] | null>(null);
  const [graveyardOriginLabel, setGraveyardOriginLabel] = useState('');

  // Mental Models state
  const [modelSlug, setModelSlug] = useState('');
  const [modelsLoading, setModelsLoading] = useState(false);
  const [modelsError, setModelsError] = useState<unknown>(null);
  const [briefingModels, setBriefingModels] = useState<MentalModelPage[] | null>(null);
  const [singleModelMarkdown, setSingleModelMarkdown] = useState<{
    slug: string;
    text: string;
  } | null>(null);

  const loadPersona = async (via: 'tool' | 'resource', mode: PersonaMode = personaMode) => {
    setPersonaLoading(true);
    setPersonaError(null);
    setPersonaSource(via);
    try {
      if (via === 'tool') {
        const res = await client.callTool<PersonaContext>('get_persona_context', {
          mode,
        });
        setPersonaData(res.result);
      } else {
        const res = await client.readResource(`persona://l0/${encodeURIComponent(mode)}`);
        setPersonaData(JSON.parse(res.text) as PersonaContext);
      }
    } catch (err) {
      setPersonaError(err);
    } finally {
      setPersonaLoading(false);
    }
  };

  const loadGraveyardByTool = async (e?: React.FormEvent) => {
    if (e) e.preventDefault();
    setGraveyardLoading(true);
    setGraveyardError(null);
    setGraveyardOriginLabel(
      graveyardQuery.trim()
        ? '工具 check_dead_ends (语义/关键词检索)'
        : '工具 check_dead_ends (当前租户全量活跃墓地)'
    );
    try {
      const res = await client.callTool<CheckDeadEndsResult>('check_dead_ends', {
        query: graveyardQuery.trim() || undefined,
        scopes: graveyardScopes.length > 0 ? graveyardScopes : undefined,
        max_results: 20,
        tenant_id: tenantOverride.trim() || undefined,
      });
      setGraveyardEntries(Array.isArray(res.result.entries) ? res.result.entries : []);
    } catch (err) {
      setGraveyardError(err);
    } finally {
      setGraveyardLoading(false);
    }
  };

  const loadGraveyardResource = async () => {
    setGraveyardLoading(true);
    setGraveyardError(null);
    setGraveyardOriginLabel('只读资源 memory://graveyard/active (服务端默认租户)');
    try {
      const res = await client.readResource('memory://graveyard/active');
      const parsed = JSON.parse(res.text) as GraveyardEntry[];
      setGraveyardEntries(Array.isArray(parsed) ? parsed : []);
    } catch (err) {
      setGraveyardError(err);
    } finally {
      setGraveyardLoading(false);
    }
  };

  const loadModelsFromBriefing = async () => {
    setModelsLoading(true);
    setModelsError(null);
    try {
      const res = await client.callTool<MemoryBriefing>('memory_briefing', {
        tenant_id: tenantOverride.trim() || undefined,
      });
      setBriefingModels(Array.isArray(res.result.mental_models) ? res.result.mental_models : []);
    } catch (err) {
      setModelsError(err);
    } finally {
      setModelsLoading(false);
    }
  };

  const loadModelBySlug = async (slugToRead?: string) => {
    const slug = (slugToRead ?? modelSlug).trim();
    if (!slug) {
      setModelsError(new Error('请输入心智模型 slug，或先从简报列表点选。'));
      return;
    }
    setModelsLoading(true);
    setModelsError(null);
    try {
      const res = await client.readResource(
        `memory://mental-models/${encodeURIComponent(slug)}`
      );
      setSingleModelMarkdown({ slug, text: res.text });
    } catch (err) {
      if (err instanceof McpClientError && err.kind === 'not_found') {
        setSingleModelMarkdown(null);
        setModelsError(new Error(`未找到 slug 为 "${slug}" 的心智模型（或位于其他租户）。`));
      } else {
        setModelsError(err);
      }
    } finally {
      setModelsLoading(false);
    }
  };

  const toggleGraveyardScope = (scope: string) => {
    setGraveyardScopes((prev) =>
      prev.includes(scope) ? prev.filter((s) => s !== scope) : [...prev, scope]
    );
  };

  return (
    <div className="vc-list">
      <div className="vc-page-head">
        <div>
          <h2>L0 只读人格、经验墓地与心智模型</h2>
          <p>
            严格遵守 L0 物理只读铁律（零修改入口）；通过 MCP 工具与只读资源查看多模态人格编译、活跃避坑经验与心智模型。
          </p>
        </div>
      </div>

      {/* L0 Read-only Persona */}
      <section className="vc-card">
        <div className="vc-card__head">
          <div className="vc-actions">
            <h3 className="vc-card__title">L0 核心人格上下文</h3>
            <StatusBadge status="readonly" />
          </div>
          <span className="vc-muted vc-small">
            需通过 Git 修改 <code>persona-repo/</code> 并运行 <code>pavo sync</code> 更新
          </span>
        </div>

        <div className="vc-form-grid">
          <div className="vc-field">
            <label htmlFor="persona-mode" className="vc-field-label">选择查看模态</label>
            <select
              id="persona-mode"
              className="vc-select"
              value={personaMode}
              onChange={(e) => {
                const next = e.target.value as PersonaMode;
                setPersonaMode(next);
                loadPersona(personaSource, next);
              }}
            >
              {Object.entries(PERSONA_MODE_LABELS).map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="vc-actions">
          <button
            type="button"
            className="vc-btn vc-btn--primary"
            onClick={() => loadPersona('tool')}
            disabled={personaLoading}
          >
            {personaLoading ? '读取中…' : '通过 get_persona_context 读取'}
          </button>
          <button
            type="button"
            className="vc-btn vc-btn--secondary"
            onClick={() => loadPersona('resource')}
            disabled={personaLoading}
          >
            通过 persona://l0/{personaMode} 只读资源读取
          </button>
        </div>

        {Boolean(personaError) && <ErrorNotice error={personaError} title="读取 L0 人格失败" />}

        {personaData && (
          <div className="vc-list">
            <div className="vc-grid vc-grid--4">
              <div className="vc-stat">
                <div className="vc-stat__label">人格标识</div>
                <div className="vc-stat__value">
                  {personaData.display_name} ({personaData.persona_id})
                </div>
                <div className="vc-muted vc-small">
                  只读标识: {personaData.read_only_l0 ? 'read_only_l0 = true' : 'false'}
                </div>
              </div>
              <div className="vc-stat">
                <div className="vc-stat__label">激活模态</div>
                <div className="vc-stat__value">{personaData.mode_label}</div>
                <div className="vc-muted vc-small">
                  波浪号: {personaData.tilde_allowed ? '允许' : '禁止'} · 俏皮自称: {personaData.playful_self_allowed ? '允许' : '禁止'}
                </div>
              </div>
              <div className="vc-stat">
                <div className="vc-stat__label">Git Commit SHA</div>
                <div className="vc-stat__value vc-mono vc-small">
                  {personaData.git_commit_sha || '—'}
                </div>
              </div>
              <div className="vc-stat">
                <div className="vc-stat__label">Canonical Hash</div>
                <div className="vc-stat__value vc-mono vc-small">
                  {personaData.canonical_hash ? `${personaData.canonical_hash.slice(0, 16)}…` : '—'}
                </div>
              </div>
            </div>

            <div className="vc-item-card">
              <div className="vc-meta-row">
                <span>
                  允许域: <code className="vc-code-inline">{(Array.isArray(personaData.allowed_domains) && personaData.allowed_domains.join(', ')) || '无'}</code>
                </span>
                <span>
                  屏蔽域: <code className="vc-code-inline">{(Array.isArray(personaData.blocked_domains) && personaData.blocked_domains.join(', ')) || '无'}</code>
                </span>
                <span>
                  不可变规则 ID: <code className="vc-code-inline">{(Array.isArray(personaData.immutable_rule_ids) && personaData.immutable_rule_ids.join(', ')) || '无'}</code>
                </span>
              </div>
              <div>
                <div className="vc-field-label">模态风格指令 (style_directive)</div>
                <p style={{ margin: '4px 0 0' }}>{personaData.style_directive || '—'}</p>
              </div>
              <div>
                <div className="vc-field-label">静态系统前缀壳 (static_shell)</div>
                <pre className="vc-pre">{personaData.static_shell || '—'}</pre>
              </div>
            </div>
          </div>
        )}
      </section>

      {/* Active Graveyard */}
      <section className="vc-card">
        <div className="vc-card__head">
          <h3 className="vc-card__title">活跃经验墓地 / 避坑警示 (Dead Ends)</h3>
          <span className="vc-muted vc-small">
            check_dead_ends 与 memory://graveyard/active
          </span>
        </div>

        <form className="vc-list" onSubmit={loadGraveyardByTool}>
          <div className="vc-auth-row">
            <input
              aria-label="避坑关键词（留空列举全部活跃记录）"
              className="vc-input"
              value={graveyardQuery}
              onChange={(e) => setGraveyardQuery(e.target.value)}
              placeholder="输入报错关键词检索，或留空列出全部活跃避坑记录"
            />
            <button
              type="submit"
              className="vc-btn vc-btn--primary"
              disabled={graveyardLoading}
            >
              {graveyardLoading ? '查询中…' : '查询 check_dead_ends'}
            </button>
            <button
              type="button"
              className="vc-btn vc-btn--secondary"
              onClick={loadGraveyardResource}
              disabled={graveyardLoading}
            >
              读取 memory://graveyard/active
            </button>
          </div>

          <div className="vc-check-group">
            {SCOPE_OPTIONS.map((scope) => (
              <label key={scope} className="vc-check-label">
                <input
                  type="checkbox"
                  checked={graveyardScopes.includes(scope)}
                  onChange={() => toggleGraveyardScope(scope)}
                />
                <span>{scope}</span>
              </label>
            ))}
          </div>
        </form>

        {Boolean(graveyardError) && <ErrorNotice error={graveyardError} title="读取经验墓地失败" />}

        {graveyardEntries && (
          <div className="vc-list">
            <div className="vc-muted vc-small">
              数据来源：{graveyardOriginLabel} · 共 {graveyardEntries.length} 条
            </div>
            {graveyardEntries.length === 0 ? (
              <div className="vc-empty">当前筛选下无活跃经验墓地条目。</div>
            ) : (
              graveyardEntries.map((entry) => (
                <article key={entry.rule_id} className="vc-item-card">
                  <div className="vc-item-card__top">
                    <strong>{entry.title}</strong>
                    <div className="vc-actions">
                      <span className="vc-badge vc-badge--danger">
                        已耗费代价: {entry.effort_burned}
                      </span>
                      {entry.similarity > 0 && (
                        <span className="vc-badge vc-badge--neutral">
                          相似度 {formatNumber(entry.similarity, 3)}
                        </span>
                      )}
                    </div>
                  </div>
                  <div className="vc-grid vc-grid--2">
                    <div>
                      <div className="vc-field-label">放弃方案 (abandoned_approach)</div>
                      <div>{entry.abandoned_approach || '—'}</div>
                    </div>
                    <div>
                      <div className="vc-field-label">失败原因 (failure_reason)</div>
                      <div>{entry.failure_reason || '—'}</div>
                    </div>
                    <div>
                      <div className="vc-field-label">有效替代方案 (working_alternative)</div>
                      <div>{entry.working_alternative || '—'}</div>
                    </div>
                    <div>
                      <div className="vc-field-label">触发条件 (trigger_condition)</div>
                      <div>{entry.trigger_condition || '—'}</div>
                    </div>
                  </div>
                  {entry.guidance_body && (
                    <div className="vc-muted vc-small">指导正文：{entry.guidance_body}</div>
                  )}
                </article>
              ))
            )}
          </div>
        )}
      </section>

      {/* Mental Models */}
      <section className="vc-card">
        <div className="vc-card__head">
          <h3 className="vc-card__title">L1 综合心智模型 (Mental Models)</h3>
          <span className="vc-muted vc-small">
            memory_briefing 列表 + memory://mental-models/{'{slug}'} 只读资源
          </span>
        </div>

        <div className="vc-auth-row">
          <button
            type="button"
            className="vc-btn vc-btn--primary"
            onClick={loadModelsFromBriefing}
            disabled={modelsLoading}
          >
            {modelsLoading ? '加载中…' : '加载当前租户心智模型列表'}
          </button>
          <input
            aria-label="心智模型 slug"
            className="vc-input"
            value={modelSlug}
            onChange={(e) => setModelSlug(e.target.value)}
            placeholder="输入 topic_slug 读取 Markdown 原文（默认租户）"
          />
          <button
            type="button"
            className="vc-btn vc-btn--secondary"
            onClick={() => loadModelBySlug()}
            disabled={modelsLoading}
          >
            读取 resource slug
          </button>
        </div>

        {Boolean(modelsError) && <ErrorNotice error={modelsError} title="读取心智模型失败" />}

        {briefingModels && (
          briefingModels.length === 0 ? (
            <div className="vc-empty">当前租户尚无置顶或已生成的心智模型页。</div>
          ) : (
            <div className="vc-list">
              {briefingModels.map((page) => (
                <article key={page.model_page_id} className="vc-item-card">
                  <div className="vc-item-card__top">
                    <div>
                      <strong>{page.title}</strong>{' '}
                      <code className="vc-code-inline">{page.topic_slug}</code>
                    </div>
                    <div className="vc-actions">
                      <span className="vc-badge vc-badge--info">{page.scope_domain}</span>
                      {page.is_pinned_briefing && (
                        <span className="vc-badge vc-badge--ok">简报置顶</span>
                      )}
                      <span className="vc-badge vc-badge--neutral">
                        v{page.version_no} · 证据 {page.evidence_count}
                      </span>
                    </div>
                  </div>
                  <div className="vc-meta-row">
                    <span>更新时间: {formatDateTime(page.updated_at)}</span>
                    <button
                      type="button"
                      className="vc-btn vc-btn--ghost vc-btn--sm"
                      onClick={() => {
                        setModelSlug(page.topic_slug);
                        loadModelBySlug(page.topic_slug);
                      }}
                    >
                      通过只读资源验证读取
                    </button>
                  </div>
                  <pre className="vc-pre">{page.markdown_content}</pre>
                </article>
              ))}
            </div>
          )
        )}

        {singleModelMarkdown && (
          <div className="vc-item-card vc-item-card--selected">
            <div className="vc-item-card__top">
              <strong>
                资源直读结果：<code>memory://mental-models/{singleModelMarkdown.slug}</code>
              </strong>
              <StatusBadge status="tool_readonly" customLabel="只读资源" />
            </div>
            <pre className="vc-pre">{singleModelMarkdown.text}</pre>
          </div>
        )}
      </section>
    </div>
  );
};
