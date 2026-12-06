import { useCallback, useEffect, useMemo, useState } from 'react';
import type { VitaCtx } from '../App';
import type { McpToolCatalog, McpToolDescriptor } from '../api/types';
import { ConfirmDialog } from './ConfirmDialog';

type FilterKind =
  | 'all'
  | 'overridden'
  | 'session'
  | 'memory_read'
  | 'memory_write'
  | 'dream'
  | 'kb_read'
  | 'kb_write'
  | 'kb_admin'
  | 'admin';

const INSTRUCTIONS_KEY = '__server_instructions__';

const GROUP_LABEL: Record<string, string> = {
  session: '会话与人格',
  memory_read: '记忆检索',
  memory_write: '记忆写入与治理',
  dream: '离线做梦',
  kb_read: '知识库检索',
  kb_write: '知识库读写',
  kb_admin: '知识库管理',
};

const ACCESS_LABEL: Record<string, string> = {
  read: '只读',
  write: '写入',
  destructive: '高危 / 审批',
};

interface PendingAction {
  targetKey: string;
  label: string;
  kind: 'save' | 'reset';
  nextText?: string;
}

function groupOfTool(tool: McpToolDescriptor): string {
  if (tool.group) return tool.group;
  return tool.name.startsWith('kb_') ? 'kb_write' : 'memory_read';
}

export function McpToolsEditor({ ctx }: { ctx: VitaCtx }) {
  const [catalog, setCatalog] = useState<McpToolCatalog | null>(null);
  const [instDraft, setInstDraft] = useState('');
  const [toolDrafts, setToolDrafts] = useState<Record<string, string>>({});
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<FilterKind>('all');
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState('');
  const [err, setErr] = useState('');
  const [toast, setToast] = useState('');
  const [pending, setPending] = useState<PendingAction | null>(null);

  const syncFromCatalog = useCallback((next: McpToolCatalog) => {
    setCatalog(next);
    setInstDraft(next.effective_instructions);
    const map: Record<string, string> = {};
    for (const t of next.tools) map[t.name] = t.effective_description;
    setToolDrafts(map);
  }, []);

  const loadCatalog = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const next = await ctx.source.getMcpToolCatalog();
      syncFromCatalog(next);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [ctx.source, syncFromCatalog]);

  useEffect(() => {
    void loadCatalog();
  }, [loadCatalog]);

  const overrideCount = useMemo(() => {
    if (!catalog) return 0;
    return (
      catalog.tools.filter((t) => t.overridden).length + (catalog.instructions_overridden ? 1 : 0)
    );
  }, [catalog]);

  const filteredTools = useMemo(() => {
    if (!catalog) return [];
    const q = query.trim().toLowerCase();
    return catalog.tools.filter((t) => {
      const grp = groupOfTool(t);
      if (filter === 'overridden' && !t.overridden) return false;
      if (filter === 'admin' && !t.admin_only) return false;
      if (
        filter !== 'all' &&
        filter !== 'overridden' &&
        filter !== 'admin' &&
        grp !== filter
      ) {
        return false;
      }
      if (!q) return true;
      return (
        t.name.toLowerCase().includes(q) ||
        (t.title_zh ?? '').toLowerCase().includes(q) ||
        (t.function_summary_zh ?? '').toLowerCase().includes(q) ||
        (t.when_to_use_zh ?? '').toLowerCase().includes(q) ||
        (t.params_summary_zh ?? '').toLowerCase().includes(q) ||
        t.effective_description.toLowerCase().includes(q) ||
        t.default_description.toLowerCase().includes(q)
      );
    });
  }, [catalog, filter, query]);

  const executeAction = async (act: PendingAction) => {
    setBusyKey(act.targetKey);
    setErr('');
    setToast('');
    try {
      const next =
        act.kind === 'save'
          ? await ctx.source.setMcpToolOverride(act.targetKey, act.nextText ?? '')
          : await ctx.source.resetMcpToolOverride(act.targetKey);
      syncFromCatalog(next);
      setPending(null);
      setToast(
        act.kind === 'save'
          ? `已保存「${act.label}」覆盖并在 /mcp 新请求热生效。`
          : `已将「${act.label}」恢复为 Go 编译默认值。`
      );
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey('');
    }
  };

  const triggerAction = (act: PendingAction) => {
    if (ctx.source.kind === 'live') {
      setPending(act);
    } else {
      void executeAction(act);
    }
  };

  const needsAdminKey = ctx.source.kind === 'live' && !ctx.capabilities.isAdmin;

  if (loading && !catalog) {
    return (
      <div className="panel" style={{ padding: '18px' }}>
        <span className="muted">正在加载 MCP 工具目录、中文功能说明与 Server Instructions…</span>
      </div>
    );
  }

  const instDirty = catalog ? instDraft !== catalog.effective_instructions : false;

  return (
    <div className="mcp-tools-editor">
      <div className="editor-status-bar panel">
        <div className="editor-status-meta">
          <span className="eyebrow">MCP TOOL OVERRIDES · /admin/api/mcp-tools</span>
          <div className="editor-status-badges">
            <span className="pill">
              共 <b>{catalog?.tools.length ?? 0}</b> 个工具 + 1 份全局 Instructions
            </span>
            <span className={`pill${overrideCount > 0 ? ' warn' : ''}`}>
              已自定义 <b>{overrideCount}</b> 项
            </span>
            <span className="pill">热生效：新会话 initialize / tools/list</span>
          </div>
        </div>
        <button className="btn-ghost" onClick={() => void loadCatalog()} disabled={loading}>
          {loading ? '刷新中…' : '刷新目录'}
        </button>
      </div>

      {needsAdminKey && (
        <div className="ro-banner warn-banner">
          <span>
            当前未持有管理员凭据（<code className="mono">PAVO_ADMIN_API_KEY</code>
            ），读取与修改 MCP 工具描述需要 Admin 权限。
          </span>
        </div>
      )}

      {err && <div className="editor-alert err">{err}</div>}
      {toast && <div className="editor-alert ok">{toast}</div>}

      {catalog && (
        <section className="panel inst-card">
          <div className="tool-card-head">
            <div>
              <div className="tool-card-title-row">
                <h3>全局 Server Instructions</h3>
                <code className="mono muted">initialize.instructions</code>
                {catalog.instructions_overridden && <span className="pill warn">已自定义</span>}
                {instDirty && <span className="pill">有未保存修改</span>}
              </div>
              <p className="muted" style={{ margin: '4px 0 0', fontSize: 13 }}>
                下发给 MCP 模型客户端的顶层行为契约（修改前先看下方功能说明，确保保留关键边界约束）。
              </p>
            </div>
            <div className="tool-card-actions">
              {instDirty && (
                <button
                  type="button"
                  className="btn-ghost"
                  onClick={() => setInstDraft(catalog.effective_instructions)}
                >
                  撤销草稿
                </button>
              )}
              {catalog.instructions_overridden && (
                <button
                  type="button"
                  className="btn-ghost"
                  disabled={busyKey === INSTRUCTIONS_KEY || needsAdminKey}
                  onClick={() =>
                    triggerAction({
                      targetKey: INSTRUCTIONS_KEY,
                      label: '全局 Server Instructions',
                      kind: 'reset',
                    })
                  }
                >
                  恢复默认
                </button>
              )}
              <button
                type="button"
                className="btn-ink"
                disabled={
                  !instDirty || !instDraft.trim() || busyKey === INSTRUCTIONS_KEY || needsAdminKey
                }
                onClick={() =>
                  triggerAction({
                    targetKey: INSTRUCTIONS_KEY,
                    label: '全局 Server Instructions',
                    kind: 'save',
                    nextText: instDraft,
                  })
                }
              >
                {busyKey === INSTRUCTIONS_KEY ? '保存中…' : '保存热生效'}
              </button>
            </div>
          </div>

          {catalog.instructions_guide_zh && (
            <div className="tool-doc-box">
              <div className="tool-doc-row">
                <span className="doc-k">作用与修改建议</span>
                <span className="doc-v">{catalog.instructions_guide_zh}</span>
              </div>
            </div>
          )}

          <label className="tool-edit-field-label" htmlFor="mcp-global-inst">
            发送给模型的 MCP Instructions 原文（可编辑）
          </label>
          <textarea
            id="mcp-global-inst"
            className="inst-textarea"
            rows={7}
            value={instDraft}
            onChange={(e) => {
              setInstDraft(e.target.value);
              setToast('');
            }}
            aria-label="全局 Server Instructions"
          />

          <details className="default-desc-details">
            <summary>查看 Go 编译内置默认 Instructions</summary>
            <pre className="default-desc-pre">{catalog.default_instructions}</pre>
          </details>
        </section>
      )}

      <div className="tool-filter-bar panel">
        <input
          type="search"
          className="tool-search-input"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索工具名、中文用途、参数或英文描述关键词…"
        />
        <div className="tool-filter-pills" role="group" aria-label="工具分类筛选">
          {[
            ['all', `全部 (${catalog?.tools.length ?? 0})`],
            ['overridden', `已自定义 (${catalog?.tools.filter((t) => t.overridden).length ?? 0})`],
            ['session', '会话与人格'],
            ['memory_read', '记忆检索'],
            ['memory_write', '记忆写入与治理'],
            ['dream', '离线做梦'],
            ['kb_read', '知识库检索'],
            ['kb_write', '知识库读写'],
            ['kb_admin', '知识库管理'],
            ['admin', '仅管理员'],
          ].map(([key, label]) => (
            <button
              key={key}
              type="button"
              className={`seg-btn${filter === key ? ' active' : ''}`}
              onClick={() => setFilter(key as FilterKind)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      <div className="tool-cards-list">
        {filteredTools.length === 0 ? (
          <div className="panel" style={{ padding: '20px', textAlign: 'center' }}>
            <span className="muted">没有匹配当前搜索或筛选条件的 MCP 工具。</span>
          </div>
        ) : (
          filteredTools.map((tool) => {
            const draft = toolDrafts[tool.name] ?? tool.effective_description;
            const dirty = draft !== tool.effective_description;
            const busy = busyKey === tool.name;
            const grp = groupOfTool(tool);
            const acc = tool.access_mode ?? 'read';
            return (
              <article key={tool.name} className="panel tool-edit-card">
                <div className="tool-card-head">
                  <div className="tool-card-title-row">
                    {tool.title_zh && <strong className="tool-title-zh">{tool.title_zh}</strong>}
                    <code className="tool-name mono">{tool.name}</code>
                    <span className="pill">{GROUP_LABEL[grp] ?? grp}</span>
                    <span className={`access-badge ${acc}`}>{ACCESS_LABEL[acc] ?? acc}</span>
                    {tool.admin_only && <span className="pill warn">仅管理员</span>}
                    {tool.overridden && <span className="pill warn">已自定义</span>}
                    {dirty && <span className="pill">有未保存修改</span>}
                  </div>
                  <div className="tool-card-actions">
                    {dirty && (
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() =>
                          setToolDrafts((prev) => ({
                            ...prev,
                            [tool.name]: tool.effective_description,
                          }))
                        }
                      >
                        撤销草稿
                      </button>
                    )}
                    {tool.overridden && (
                      <button
                        type="button"
                        className="btn-ghost"
                        disabled={busy || needsAdminKey}
                        onClick={() =>
                          triggerAction({
                            targetKey: tool.name,
                            label: tool.name,
                            kind: 'reset',
                          })
                        }
                      >
                        恢复默认
                      </button>
                    )}
                    <button
                      type="button"
                      className="btn-ink"
                      disabled={!dirty || !draft.trim() || busy || needsAdminKey}
                      onClick={() =>
                        triggerAction({
                          targetKey: tool.name,
                          label: tool.name,
                          kind: 'save',
                          nextText: draft,
                        })
                      }
                    >
                      {busy ? '保存中…' : '保存热生效'}
                    </button>
                  </div>
                </div>

                {(tool.function_summary_zh || tool.when_to_use_zh || tool.params_summary_zh) && (
                  <div className="tool-doc-box">
                    {tool.function_summary_zh && (
                      <div className="tool-doc-row">
                        <span className="doc-k">工具功能与边界</span>
                        <span className="doc-v">{tool.function_summary_zh}</span>
                      </div>
                    )}
                    {tool.when_to_use_zh && (
                      <div className="tool-doc-row">
                        <span className="doc-k">适用场景与区分</span>
                        <span className="doc-v">{tool.when_to_use_zh}</span>
                      </div>
                    )}
                    {tool.params_summary_zh && (
                      <div className="tool-doc-row">
                        <span className="doc-k">核心参数</span>
                        <span className="doc-v mono" style={{ fontSize: 12 }}>
                          {tool.params_summary_zh}
                        </span>
                      </div>
                    )}
                  </div>
                )}

                <label className="tool-edit-field-label" htmlFor={`tool-desc-${tool.name}`}>
                  发送给模型的 Tool Description（点击下方文本框修改）
                </label>
                <textarea
                  id={`tool-desc-${tool.name}`}
                  className="tool-desc-textarea"
                  rows={3}
                  value={draft}
                  onChange={(e) => {
                    setToolDrafts((prev) => ({ ...prev, [tool.name]: e.target.value }));
                    setToast('');
                  }}
                  aria-label={`${tool.name} 工具描述`}
                />

                <details className="default-desc-details">
                  <summary>查看 Go 编译内置默认描述</summary>
                  <p className="default-desc-text">{tool.default_description}</p>
                </details>
              </article>
            );
          })
        )}
      </div>

      <ConfirmDialog
        open={Boolean(pending)}
        title={pending?.kind === 'reset' ? '恢复默认 MCP 文案' : '保存并热生效 MCP 文案'}
        summary={
          pending?.kind === 'reset'
            ? `将删除数据库中的自定义覆盖，使「${pending.label}」恢复为 Go 编译默认值，并在新 tools/list / initialize 请求中立即生效。`
            : `将把「${pending?.label ?? ''}」的描述写入 PG18 表 mcp_tool_overrides，新收到的 MCP initialize / tools/list 请求会立即返回新版文案。`
        }
        details={
          pending?.nextText ? [`预览前 160 字：${pending.nextText.trim().slice(0, 160)}`] : undefined
        }
        confirmLabel={pending?.kind === 'reset' ? '确认恢复默认' : '确认保存覆盖'}
        busy={Boolean(busyKey)}
        onConfirm={() => {
          if (pending) void executeAction(pending);
        }}
        onCancel={() => setPending(null)}
      />
    </div>
  );
}
