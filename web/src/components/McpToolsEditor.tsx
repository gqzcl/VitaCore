import { useCallback, useEffect, useMemo, useState } from 'react';
import type { VitaCtx } from '../App';
import type { McpToolCatalog, McpToolDescriptor, McpToolTestResult } from '../api/types';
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

type OutputView = 'structured' | 'content' | 'raw';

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

interface TestHistoryEntry {
  id: string;
  at: string;
  argsText: string;
  result: McpToolTestResult;
}

function groupOfTool(tool: McpToolDescriptor): string {
  if (tool.group) return tool.group;
  return tool.name.startsWith('kb_') ? 'kb_write' : 'memory_read';
}

function buildPresetArgs(
  toolName: string,
  mode: string,
  inputSchema?: Record<string, unknown>
): Record<string, unknown> {
  const presets: Record<string, Record<string, unknown>> = {
    vitacore_guide: { action: 'kb_update_record' },
    vitacore_read: { action: 'kb_list_categories', params: {} },
    vitacore_write: { action: 'kb_update_record', params: { record_code: '', expected_version: 1, summary: '' } },
    vitacore_manage: { action: 'kb_restore_record', params: { record_code: '' } },
    bootstrap_session: {},
    recall_memory: { query: 'PostgreSQL 存储', include_graveyard: true, mode },
    memory_briefing: { topic: 'VitaCore', mode },
    query_graph: { query_text: '我', max_depth: 2, max_results: 20, mode },
    check_dead_ends: { query: '', max_results: 10 },
    record_insight: { summary: '测试记录：偏好清晰、结论先行的技术总结。', disclosure_channel: 'explicit', scope_domain: 'general' },
    update_memory: { memory_id: '', new_content: '现在更偏好喝无糖乌龙茶（已更新偏好）。', reason: '用户偏好发生变化', mode },
    commit_memory: { session_id: 'mcp-test-session', turns: [{ role: 'user', content: '示例对话记录' }], scope_domain: 'general' },
    propose_memory_edit: { target_table: 'memory_facts', target_id: '', proposed_change: { content: '修正后文本' }, reason: '示例修正说明' },
    memory_forget: { claim: '示例待遗忘声明', reason: '测试遗忘边界' },
    reflect_synthesis: { topic: 'PostgreSQL 18', mode, read_only: true },
    dream_inspect: { include_human_diary: true },
    dream_trigger: {},
    dream_decide: { dream_run_id: '', action: 'accept' },
    kb_list_categories: { tag_limit: 20 },
    kb_upsert_category: { slug: 'notes', name: '随手笔记', code_prefix: 'NOTE', agent_write_policy: 'direct' },
    kb_search: { query: '', limit: 10, mode },
    kb_get_record: { record_code: 'TECH-0001', include_links: true, mode },
    kb_create_record: { category_slug: 'tech', title: '测试档案标题', body_markdown: '# 测试正文\n\n内容示例。', status: 'draft', scope_domain: 'work' },
    kb_update_record: { record_code: 'TECH-0001', change_note: '测试修订' },
    kb_append_entry: { record_code: 'TECH-0001', entry_kind: 'note', entry_text: '补充一条测试笔记' },
    kb_record_history: { record_code: 'TECH-0001', mode },
    kb_rollback_record: { record_code: 'TECH-0001', target_version: 1, reason: '回滚测试' },
    kb_manage_links: { action: 'add', src_code: 'TECH-0001', dst_code: 'TECH-0002', relation_type: 'related' },
    kb_link_graph: { active_mode: mode },
    kb_delete_record: { record_code: 'TECH-0001', hard_delete: false },
    kb_restore_record: { record_code: 'TECH-0001' },
    kb_list_proposals: { status: 'pending', active_mode: mode },
    kb_review_proposal: { proposal_id: '', action: 'approve', review_note: '确认通过' },
    kb_delete_category: { slug: 'old-cat', target_slug: 'tech' },
    kb_export_bundle: { format: 'json', active_mode: mode },
    kb_import_bundle: { items: [], on_conflict: 'skip', dry_run: true },
  };
  if (presets[toolName]) return presets[toolName];

  const props = (inputSchema?.properties ?? {}) as Record<string, Record<string, unknown>>;
  const required = Array.isArray(inputSchema?.required) ? (inputSchema.required as string[]) : [];
  const generated: Record<string, unknown> = {};
  for (const key of required) {
    const def = props[key];
    if (!def) continue;
    if (Array.isArray(def.enum) && def.enum.length > 0) generated[key] = def.enum[0];
    else if (def.type === 'boolean') generated[key] = false;
    else if (def.type === 'integer' || def.type === 'number') generated[key] = 1;
    else if (def.type === 'array') generated[key] = [];
    else if (def.type === 'object') generated[key] = {};
    else generated[key] = '';
  }
  return generated;
}

interface SchemaFieldRow {
  key: string;
  type: string;
  required: boolean;
  description: string;
  enumValues?: string[];
}

function extractSchemaFields(inputSchema?: Record<string, unknown>): SchemaFieldRow[] {
  if (!inputSchema || typeof inputSchema.properties !== 'object' || !inputSchema.properties) return [];
  const reqSet = new Set(Array.isArray(inputSchema.required) ? inputSchema.required.map(String) : []);
  return Object.entries(inputSchema.properties as Record<string, Record<string, unknown>>).map(([key, def]) => ({
    key,
    type: String(def.type ?? 'any'),
    required: reqSet.has(key),
    description: typeof def.description === 'string' ? def.description : '',
    enumValues: Array.isArray(def.enum) ? def.enum.map(String) : undefined,
  }));
}

export function McpToolsEditor({ ctx }: { ctx: VitaCtx }) {
  const [catalog, setCatalog] = useState<McpToolCatalog | null>(null);
  const [instDraft, setInstDraft] = useState('');
  const [toolDrafts, setToolDrafts] = useState<Record<string, string>>({});
  const [selectedName, setSelectedName] = useState('');
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<FilterKind>('all');
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState('');
  const [err, setErr] = useState('');
  const [toast, setToast] = useState('');
  const [pending, setPending] = useState<PendingAction | null>(null);

  // 在线实测台状态
  const [argsByTool, setArgsByTool] = useState<Record<string, string>>({});
  const [testBusy, setTestBusy] = useState(false);
  const [testErr, setTestErr] = useState('');
  const [outputView, setOutputView] = useState<OutputView>('structured');
  const [resultsByTool, setResultsByTool] = useState<Record<string, McpToolTestResult>>({});
  const [historyByTool, setHistoryByTool] = useState<Record<string, TestHistoryEntry[]>>({});
  const [confirmRunTool, setConfirmRunTool] = useState<{ tool: McpToolDescriptor; parsedArgs: Record<string, unknown> } | null>(null);
  const [copiedMsg, setCopiedMsg] = useState('');

  const syncFromCatalog = useCallback((next: McpToolCatalog) => {
    setCatalog(next);
    setInstDraft(next.effective_instructions);
    const map: Record<string, string> = {};
    for (const t of next.tools) map[t.name] = t.effective_description;
    setToolDrafts(map);
    setSelectedName((cur) => {
      if (cur && next.tools.some((t) => t.name === cur)) return cur;
      return next.tools.find((t) => t.name === 'recall_memory')?.name ?? next.tools[0]?.name ?? '';
    });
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

  const activeTool = useMemo(() => {
    if (filteredTools.length === 0) return null;
    return filteredTools.find((t) => t.name === selectedName) ?? filteredTools[0];
  }, [filteredTools, selectedName]);

  const inputSchema = useMemo(
    () => ctx.capabilities.tools.find((t) => t.name === activeTool?.name)?.inputSchema
      ?? activeTool?.agent_input_schema,
    [ctx.capabilities.tools, activeTool]
  );

  const schemaFields = useMemo(
    () => extractSchemaFields(inputSchema),
    [inputSchema]
  );

  useEffect(() => {
    if (!activeTool) return;
    setArgsByTool((prev) => {
      if (prev[activeTool.name] !== undefined) return prev;
      const preset = buildPresetArgs(activeTool.name, ctx.mode, inputSchema);
      return { ...prev, [activeTool.name]: JSON.stringify(preset, null, 2) };
    });
    setTestErr('');
  }, [activeTool, ctx.mode, inputSchema]);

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
      await ctx.refreshCapabilities();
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

  const currentArgsText = activeTool ? (argsByTool[activeTool.name] ?? '{}') : '{}';
  const parsedArgsState = useMemo(() => {
    try {
      const val: unknown = currentArgsText.trim() ? JSON.parse(currentArgsText) : {};
      if (!val || typeof val !== 'object' || Array.isArray(val)) {
        return { ok: false as const, error: '参数必须是 JSON 对象（例如 {"query": "PostgreSQL"}）' };
      }
      return { ok: true as const, value: val as Record<string, unknown> };
    } catch (e) {
      return { ok: false as const, error: `JSON 语法错误：${e instanceof Error ? e.message : String(e)}` };
    }
  }, [currentArgsText]);

  const runToolTest = async (tool: McpToolDescriptor, parsedArgs: Record<string, unknown>) => {
    setTestBusy(true);
    setTestErr('');
    setConfirmRunTool(null);
    const snapshotArgsText = JSON.stringify(parsedArgs, null, 2);
    try {
      const res = await ctx.source.callToolRaw(tool.name, parsedArgs);
      setResultsByTool((prev) => ({ ...prev, [tool.name]: res }));
      setHistoryByTool((prev) => ({
        ...prev,
        [tool.name]: [
          {
            id: `${Date.now()}`,
            at: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
            argsText: snapshotArgsText,
            result: res,
          },
          ...(prev[tool.name] ?? []),
        ].slice(0, 6),
      }));
      if (res.content.length > 0) setOutputView('content');
      else if (res.structuredContent !== undefined) setOutputView('structured');
      else setOutputView('raw');
    } catch (e) {
      setTestErr(e instanceof Error ? e.message : String(e));
    } finally {
      setTestBusy(false);
    }
  };

  const handleTestClick = () => {
    if (!activeTool || !parsedArgsState.ok) return;
    const acc = activeTool.access_mode ?? 'read';
    if (ctx.source.kind === 'live' && (acc === 'write' || acc === 'destructive')) {
      setConfirmRunTool({ tool: activeTool, parsedArgs: parsedArgsState.value });
      return;
    }
    void runToolTest(activeTool, parsedArgsState.value);
  };

  const needsAdminKey = ctx.source.kind === 'live' && !ctx.capabilities.isAdmin;

  if (loading && !catalog) {
    return (
      <div className="panel" style={{ padding: '20px' }}>
        <span className="muted">正在加载 MCP 工具目录、中文功能说明与在线测试台…</span>
      </div>
    );
  }

  const instDirty = catalog ? instDraft !== catalog.effective_instructions : false;
  const activeDraft = activeTool ? (toolDrafts[activeTool.name] ?? activeTool.effective_description) : '';
  const activeDirty = activeTool ? activeDraft !== activeTool.effective_description : false;
  const activeBusy = activeTool ? busyKey === activeTool.name : false;
  const activeResult = activeTool ? resultsByTool[activeTool.name] : undefined;
  const activeHistory = activeTool ? (historyByTool[activeTool.name] ?? []) : [];

  return (
    <div className="mcp-tools-editor">
      <div className="editor-status-bar panel">
        <div className="editor-status-meta">
          <span className="eyebrow">MCP TOOL MANAGEMENT & PLAYGROUND · /mcp + /admin/api/mcp-tools</span>
          <div className="editor-status-badges">
            <span className="pill">
              共 <b>{catalog?.tools.length ?? 0}</b> 项配置
              {catalog?.agent_instructions && (
                <> · Agent 默认 <b>{catalog.tools.filter((tool) => tool.agent_entry === tool.name).length}</b> 个工具</>
              )}
            </span>
            <span className={`pill${overrideCount > 0 ? ' warn' : ''}`}>
              已自定义 <b>{overrideCount}</b> 项
            </span>
            <span className={`pill${ctx.source.kind === 'live' ? ' ok' : ''}`}>
              测试通道：{ctx.source.kind === 'live' ? '实时 /mcp JSON-RPC' : '样本模拟'}
            </span>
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
            ），修改工具描述与执行管理员工具需要 Admin 权限；普通记忆/知识库只读工具仍可在下方直接实测。
          </span>
        </div>
      )}

      {err && <div className="editor-alert err">{err}</div>}
      {toast && <div className="editor-alert ok">{toast}</div>}

      {catalog && (
        <details className="panel inst-accordion" open={instDirty}>
          <summary className="inst-accordion-sum">
            <div className="tool-card-title-row">
              <strong>全局 Server Instructions</strong>
              <code className="mono muted">initialize.instructions</code>
              {catalog.instructions_overridden && <span className="pill warn">已自定义</span>}
              {instDirty && <span className="pill">有未保存修改</span>}
            </div>
            <span className="muted" style={{ fontSize: 12.5 }}>展开编辑发给 MCP 客户端的顶层行为契约</span>
          </summary>

          <div className="inst-accordion-body">
            {catalog.instructions_guide_zh && (
              <div className="tool-doc-box">
                <div className="tool-doc-row">
                  <span className="doc-k">作用与修改建议</span>
                  <span className="doc-v">{catalog.instructions_guide_zh}</span>
                </div>
              </div>
            )}

            <div className="tool-card-head">
              <label className="tool-edit-field-label" htmlFor="mcp-global-inst">
                发送给模型的 MCP Instructions 原文（可编辑）
              </label>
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

            <textarea
              id="mcp-global-inst"
              className="inst-textarea"
              rows={6}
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
            {catalog.agent_instructions && (
              <details className="default-desc-details">
                <summary>查看普通 Agent 实际收到的接入指令</summary>
                <pre className="default-desc-pre">{catalog.agent_instructions}</pre>
              </details>
            )}
          </div>
        </details>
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
            ['memory_write', '记忆写入'],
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

      <div className="mcp-workbench">
        <aside className="panel mcp-rail" aria-label="MCP 工具列表">
          <div className="mcp-rail-head">
            <span>工具目录</span>
            <span className="mono">{filteredTools.length} 项</span>
          </div>
          {filteredTools.length === 0 ? (
            <p className="muted" style={{ padding: '16px 8px', fontSize: 13 }}>没有匹配的 MCP 工具。</p>
          ) : (
            <div className="mcp-rail-list">
              {filteredTools.map((tool) => {
                const isSel = activeTool?.name === tool.name;
                const grp = groupOfTool(tool);
                const acc = tool.access_mode ?? 'read';
                const hasResult = Boolean(resultsByTool[tool.name]);
                return (
                  <button
                    key={tool.name}
                    type="button"
                    className={`mcp-tool-item${isSel ? ' active' : ''}`}
                    onClick={() => {
                      setSelectedName(tool.name);
                      setTestErr('');
                    }}
                  >
                    <div className="mcp-item-top">
                      <span className="mcp-item-zh">{tool.title_zh || tool.name}</span>
                      <span className={`access-badge ${acc}`}>{ACCESS_LABEL[acc] ?? acc}</span>
                    </div>
                    <div className="mcp-item-mid">
                      <code className="mono">{tool.name}</code>
                    </div>
                    <div className="mcp-item-foot">
                      <span>{GROUP_LABEL[grp] ?? grp}</span>
                      {tool.overridden && <span className="pill warn">已改</span>}
                      {hasResult && <span className="pill ok">已测</span>}
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </aside>

        <section className="mcp-detail-col">
          {!activeTool ? (
            <div className="panel" style={{ padding: '24px', textAlign: 'center' }}>
              <span className="muted">请在左侧选择一个 MCP 工具进行描述管理或实测输出。</span>
            </div>
          ) : (
            <>
              <article className="panel tool-edit-card">
                <div className="tool-card-head">
                  <div className="tool-card-title-row">
                    {activeTool.title_zh && <strong className="tool-title-zh">{activeTool.title_zh}</strong>}
                    <code className="tool-name mono">{activeTool.name}</code>
                    <span className="pill">{GROUP_LABEL[groupOfTool(activeTool)] ?? groupOfTool(activeTool)}</span>
                    <span className={`access-badge ${activeTool.access_mode ?? 'read'}`}>
                      {ACCESS_LABEL[activeTool.access_mode ?? 'read'] ?? activeTool.access_mode}
                    </span>
                    {activeTool.agent_entry && (
                      <span className="pill">
                        {activeTool.agent_entry === activeTool.name ? 'Agent 直接调用' : `Agent 经 ${activeTool.agent_entry} 调用`}
                      </span>
                    )}
                    {activeTool.admin_only && <span className="pill warn">仅管理员</span>}
                    {activeTool.overridden && <span className="pill warn">已自定义</span>}
                    {activeDirty && <span className="pill">有未保存修改</span>}
                  </div>
                  <div className="tool-card-actions">
                    {activeDirty && (
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() =>
                          setToolDrafts((prev) => ({
                            ...prev,
                            [activeTool.name]: activeTool.effective_description,
                          }))
                        }
                      >
                        撤销草稿
                      </button>
                    )}
                    {activeTool.overridden && (
                      <button
                        type="button"
                        className="btn-ghost"
                        disabled={activeBusy || needsAdminKey}
                        onClick={() =>
                          triggerAction({
                            targetKey: activeTool.name,
                            label: activeTool.name,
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
                      disabled={!activeDirty || !activeDraft.trim() || activeBusy || needsAdminKey}
                      onClick={() =>
                        triggerAction({
                          targetKey: activeTool.name,
                          label: activeTool.name,
                          kind: 'save',
                          nextText: activeDraft,
                        })
                      }
                    >
                      {activeBusy ? '保存中…' : '保存热生效'}
                    </button>
                  </div>
                </div>

                {(activeTool.function_summary_zh || activeTool.when_to_use_zh || activeTool.params_summary_zh) && (
                  <div className="tool-doc-box">
                    {activeTool.function_summary_zh && (
                      <div className="tool-doc-row">
                        <span className="doc-k">工具功能与边界</span>
                        <span className="doc-v">{activeTool.function_summary_zh}</span>
                      </div>
                    )}
                    {activeTool.when_to_use_zh && (
                      <div className="tool-doc-row">
                        <span className="doc-k">适用场景与区分</span>
                        <span className="doc-v">{activeTool.when_to_use_zh}</span>
                      </div>
                    )}
                    {activeTool.params_summary_zh && (
                      <div className="tool-doc-row">
                        <span className="doc-k">核心参数</span>
                        <span className="doc-v mono" style={{ fontSize: 12 }}>
                          {activeTool.params_summary_zh}
                        </span>
                      </div>
                    )}
                  </div>
                )}

                <label className="tool-edit-field-label" htmlFor={`tool-desc-${activeTool.name}`}>
                  发送给模型的 Tool Description（可编辑并热生效）
                </label>
                <textarea
                  id={`tool-desc-${activeTool.name}`}
                  className="tool-desc-textarea"
                  rows={3}
                  value={activeDraft}
                  onChange={(e) => {
                    setToolDrafts((prev) => ({ ...prev, [activeTool.name]: e.target.value }));
                    setToast('');
                  }}
                  aria-label={`${activeTool.name} 工具描述`}
                />

                <details className="default-desc-details">
                  <summary>查看 Go 编译内置默认描述</summary>
                  <p className="default-desc-text">{activeTool.default_description}</p>
                </details>
              </article>

              <article className="panel mcp-playground">
                <div className="tool-card-head">
                  <div>
                    <h3 style={{ margin: 0, fontSize: 16 }}>在线工具测试台 · 实测 MCP 实际输出</h3>
                    <p className="muted" style={{ margin: '3px 0 0', fontSize: 12.5 }}>
                      直接发起 <code>tools/call</code> 请求，检验 <code>structuredContent</code> 与模型可见文本块 <code>content[]</code>。
                    </p>
                  </div>
                  <div className="tool-card-actions">
                    <button
                      type="button"
                      className="btn-ghost"
                      onClick={() => {
                        const preset = buildPresetArgs(activeTool.name, ctx.mode, inputSchema);
                        setArgsByTool((p) => ({ ...p, [activeTool.name]: JSON.stringify(preset, null, 2) }));
                      }}
                    >
                      填入示例参数
                    </button>
                    <button
                      type="button"
                      className="btn-ghost"
                      disabled={!parsedArgsState.ok}
                      onClick={() => {
                        if (!parsedArgsState.ok) return;
                        setArgsByTool((p) => ({
                          ...p,
                          [activeTool.name]: JSON.stringify(parsedArgsState.value, null, 2),
                        }));
                      }}
                    >
                      格式化 JSON
                    </button>
                    <button
                      type="button"
                      className="btn-ghost"
                      onClick={() => setArgsByTool((p) => ({ ...p, [activeTool.name]: '{}' }))}
                    >
                      清空
                    </button>
                    <button
                      type="button"
                      className={activeTool.access_mode === 'destructive' ? 'btn-seal' : 'btn-ink'}
                      disabled={testBusy || !parsedArgsState.ok}
                      onClick={handleTestClick}
                    >
                      {testBusy
                        ? '调用中…'
                        : ctx.source.kind === 'live' && (activeTool.access_mode === 'write' || activeTool.access_mode === 'destructive')
                          ? '确认并执行实测'
                          : '执行测试'}
                    </button>
                  </div>
                </div>

                {schemaFields.length > 0 && (
                  <details className="default-desc-details">
                    <summary>查看实时 InputSchema 参数约束 ({schemaFields.length} 个字段)</summary>
                    <div className="schema-grid">
                      {schemaFields.map((f) => (
                        <div key={f.key} className="schema-row">
                          <code className="mono">{f.key}</code>
                          <span className="mono muted">{f.type}{f.required ? ' · 必填' : ''}</span>
                          <span>
                            {f.description || '—'}
                            {f.enumValues && f.enumValues.length > 0 && (
                              <code className="mono" style={{ marginLeft: 6 }}>[{f.enumValues.join(' | ')}]</code>
                            )}
                          </span>
                        </div>
                      ))}
                    </div>
                  </details>
                )}

                <label className="tool-edit-field-label" htmlFor={`tool-args-${activeTool.name}`}>
                  调用参数 JSON (arguments)
                </label>
                <textarea
                  id={`tool-args-${activeTool.name}`}
                  className="tool-args-textarea mono"
                  rows={5}
                  spellCheck={false}
                  value={currentArgsText}
                  onChange={(e) => setArgsByTool((p) => ({ ...p, [activeTool.name]: e.target.value }))}
                  aria-label={`${activeTool.name} 调用参数 JSON`}
                />
                {!parsedArgsState.ok && <p className="err">{parsedArgsState.error}</p>}
                {testErr && <div className="editor-alert err">{testErr}</div>}

                {activeResult && (
                  <div className="mcp-result-box">
                    <div className="mcp-result-head">
                      <div className="tool-card-title-row">
                        <span className={`badge ${activeResult.isError ? 'red' : 'ok'}`}>
                          {activeResult.isError ? 'isError = true' : '调用成功'}
                        </span>
                        <span className="mono">{activeResult.durationMs} ms</span>
                        <span className="pill">{activeResult.mode === 'live' ? '真实 /mcp 输出' : '样本模拟输出'}</span>
                      </div>
                      <div className="tool-card-actions">
                        <div className="seg-toggle" role="group" aria-label="输出格式视图">
                          <button
                            type="button"
                            className={`seg-btn${outputView === 'structured' ? ' active' : ''}`}
                            onClick={() => setOutputView('structured')}
                          >
                            结构化数据
                          </button>
                          <button
                            type="button"
                            className={`seg-btn${outputView === 'content' ? ' active' : ''}`}
                            onClick={() => setOutputView('content')}
                          >
                            模型文本 ({activeResult.content.length})
                          </button>
                          <button
                            type="button"
                            className={`seg-btn${outputView === 'raw' ? ' active' : ''}`}
                            onClick={() => setOutputView('raw')}
                          >
                            原始信封
                          </button>
                        </div>
                        <button
                          type="button"
                          className="btn-ghost"
                          onClick={async () => {
                            const text =
                              outputView === 'structured'
                                ? JSON.stringify(activeResult.structuredContent ?? null, null, 2)
                                : outputView === 'content'
                                  ? activeResult.content.map((c) => c.text ?? '').join('\n\n')
                                  : JSON.stringify(activeResult.rawEnvelope, null, 2);
                            try {
                              await navigator.clipboard.writeText(text);
                              setCopiedMsg('已复制输出');
                              setTimeout(() => setCopiedMsg(''), 1800);
                            } catch {
                              setCopiedMsg('浏览器不允许剪贴板写入');
                            }
                          }}
                        >
                          {copiedMsg || '复制输出'}
                        </button>
                      </div>
                    </div>

                    {outputView === 'structured' && (
                      <pre className="mcp-output-pre">
                        {activeResult.structuredContent !== undefined
                          ? JSON.stringify(activeResult.structuredContent, null, 2)
                          : '（该返回未附带 structuredContent，请切换至「模型文本」或「原始信封」查看）'}
                      </pre>
                    )}

                    {outputView === 'content' && (
                      <div className="mcp-content-blocks">
                        {activeResult.content.length === 0 ? (
                          <p className="muted" style={{ fontSize: 13 }}>（content 数组为空）</p>
                        ) : (
                          activeResult.content.map((blk, i) => (
                            <pre key={i} className="mcp-output-pre">
                              {blk.text ?? JSON.stringify(blk, null, 2)}
                            </pre>
                          ))
                        )}
                      </div>
                    )}

                    {outputView === 'raw' && (
                      <pre className="mcp-output-pre">
                        {JSON.stringify(activeResult.rawEnvelope, null, 2)}
                      </pre>
                    )}
                  </div>
                )}

                {activeHistory.length > 0 && (
                  <details className="default-desc-details">
                    <summary>本次会话测试记录 ({activeHistory.length})</summary>
                    <div className="mcp-history-list">
                      {activeHistory.map((item) => (
                        <button
                          key={item.id}
                          type="button"
                          className="mcp-history-item"
                          onClick={() => {
                            setArgsByTool((p) => ({ ...p, [activeTool.name]: item.argsText }));
                            setResultsByTool((p) => ({ ...p, [activeTool.name]: item.result }));
                          }}
                        >
                          <span className="mono">{item.at}</span>
                          <span className={`badge ${item.result.isError ? 'red' : 'ok'}`}>
                            {item.result.isError ? '错误' : '成功'}
                          </span>
                          <span className="mono">{item.result.durationMs}ms</span>
                          <code className="mono muted">{item.argsText.replace(/\s+/g, ' ').slice(0, 72)}</code>
                        </button>
                      ))}
                    </div>
                  </details>
                )}
              </article>
            </>
          )}
        </section>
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

      <ConfirmDialog
        open={Boolean(confirmRunTool)}
        danger={confirmRunTool?.tool.access_mode === 'destructive'}
        title={`确认实测调用 ${confirmRunTool?.tool.name ?? ''}`}
        summary="该工具属于写入或高危操作，将在真实 /mcp 端点上执行并可能写入、修改或删除真实记忆/知识档案数据。"
        details={
          confirmRunTool
            ? [`调用参数：${JSON.stringify(confirmRunTool.parsedArgs).slice(0, 200)}`]
            : undefined
        }
        confirmLabel="确认执行真实调用"
        busy={testBusy}
        onConfirm={() => {
          if (confirmRunTool) void runToolTest(confirmRunTool.tool, confirmRunTool.parsedArgs);
        }}
        onCancel={() => setConfirmRunTool(null)}
      />
    </div>
  );
}
