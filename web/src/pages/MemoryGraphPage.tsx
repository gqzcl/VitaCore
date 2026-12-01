import React, { useState } from 'react';
import { VitaCoreMcpClient } from '../api/mcpClient';
import {
  ForgetResult,
  GraphQueryResult,
  InsightResult,
  MemoryBriefing,
  MemoryEditProposalResult,
  MemoryItem,
  PersonaMode,
  RecallPacket,
  ReflectSynthesisResult,
} from '../api/types';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { ContractGapBanner, ContractGapItem } from '../components/ContractGapBanner';
import { ErrorNotice } from '../components/ErrorNotice';
import { StatusBadge } from '../components/StatusBadge';
import {
  PERSONA_MODE_LABELS,
  SCOPE_OPTIONS,
  formatDateTime,
  formatNumber,
  formatValidWindow,
  safeJsonPretty,
} from '../utils/format';

type MemorySubTab = 'search' | 'graph' | 'governance';

export interface MemoryGraphPageProps {
  client: VitaCoreMcpClient;
  tenantOverride: string;
}

interface PendingConfirmState {
  title: string;
  actionLabel: string;
  danger?: boolean;
  warningText?: string;
  impactItems: string[];
  execute: () => Promise<void>;
}

const FACT_GOVERNANCE_GAPS: ContractGapItem[] = [
  {
    capability: '待审候选事实与冲突队列 (ListCandidateFacts)',
    missingContract: '未注册为 MCP 工具或 HTTP REST 接口；query_graph 仅返回已验证/已佐证边',
    cliCommand: 'pavo facts pending --include-quarantined',
    note: '若已运行过离线做梦，可在“离线做梦”页查看 promote_l1_edge 候选晋升提案',
  },
  {
    capability: '候选事实人工晋升 / 拒绝 (ReviewCandidateFact)',
    missingContract: '未注册为 MCP 工具或 HTTP REST 接口',
    cliCommand: 'pavo facts approve <edge-id> / pavo facts reject <edge-id>',
  },
  {
    capability: '实体别名消歧注册 (RegisterAlias)',
    missingContract: '未注册为 MCP 工具或 HTTP REST 接口',
    cliCommand: 'pavo facts alias --canonical <名> --alias <别名>',
  },
  {
    capability: '待审记忆修订提案列表 (ListPendingEditProposals)',
    missingContract: 'propose_memory_edit 可写入提案，但查询/审批提案列表未暴露 MCP 接口',
  },
];

function formatGraphObject(edge: { dst_name?: string; literal_value?: string }): string {
  if (edge.dst_name && edge.literal_value) {
    return `${edge.dst_name} (${edge.literal_value})`;
  }
  return edge.dst_name || edge.literal_value || '—';
}

function renderMemoryBucket(title: string, bucket: MemoryItem[] | null | undefined, emptyText: string) {
  const items = Array.isArray(bucket) ? bucket : [];
  return (
    <div className="vc-card">
      <div className="vc-card__head">
        <h4 className="vc-card__title">
          {title} ({items.length})
        </h4>
      </div>
      {items.length === 0 ? (
        <div className="vc-empty">{emptyText}</div>
      ) : (
        <div className="vc-list">
          {items.map((item) => (
            <article key={item.id} className="vc-item-card">
              <div className="vc-item-card__top">
                <div className="vc-actions">
                  <span className="vc-badge vc-badge--neutral">{item.kind}</span>
                  <span className="vc-badge vc-badge--info">{item.scope_domain}</span>
                  {item.disclosure_channel && (
                    <span className="vc-badge vc-badge--neutral">
                      通道: {item.disclosure_channel}
                    </span>
                  )}
                </div>
                <span className="vc-mono vc-small vc-muted">
                  score {formatNumber(item.score, 3)} · ~{item.token_estimate} tok
                </span>
              </div>
              <div>{item.content}</div>
              <div className="vc-meta-row">
                <span>ID: <code className="vc-code-inline">{item.id}</code></span>
                <span>提及策略: {item.mention_policy || '—'}</span>
              </div>
            </article>
          ))}
        </div>
      )}
    </div>
  );
}

export const MemoryGraphPage: React.FC<MemoryGraphPageProps> = ({
  client,
  tenantOverride,
}) => {
  const [subTab, setSubTab] = useState<MemorySubTab>('search');

  // Shared scope/mode selectors for search & graph
  const [recallQuery, setRecallQuery] = useState('');
  const [recallMode, setRecallMode] = useState<PersonaMode>('work_engineering');
  const [recallScopes, setRecallScopes] = useState<string[]>(['work', 'project', 'general']);
  const [hasWorkTools, setHasWorkTools] = useState(true);
  const [includeGraveyard, setIncludeGraveyard] = useState(true);
  const [budgetTokens, setBudgetTokens] = useState(1200);
  const [recallLoading, setRecallLoading] = useState(false);
  const [recallError, setRecallError] = useState<unknown>(null);
  const [recallResult, setRecallResult] = useState<RecallPacket | null>(null);

  const [briefingTopic, setBriefingTopic] = useState('');
  const [briefingLoading, setBriefingLoading] = useState(false);
  const [briefingError, setBriefingError] = useState<unknown>(null);
  const [briefingResult, setBriefingResult] = useState<MemoryBriefing | null>(null);

  // Graph state
  const [graphQuery, setGraphQuery] = useState('');
  const [graphMode, setGraphMode] = useState<PersonaMode>('casual_chat');
  const [graphScopes, setGraphScopes] = useState<string[]>(['work', 'project', 'general', 'knowledge']);
  const [graphHasWorkTools, setGraphHasWorkTools] = useState(false);
  const [graphAsOf, setGraphAsOf] = useState('');
  const [graphMaxDepth, setGraphMaxDepth] = useState(2);
  const [graphMaxResults, setGraphMaxResults] = useState(25);
  const [graphLoading, setGraphLoading] = useState(false);
  const [graphError, setGraphError] = useState<unknown>(null);
  const [graphResult, setGraphResult] = useState<GraphQueryResult | null>(null);

  // Controlled write states
  const [insightSummary, setInsightSummary] = useState('');
  const [insightScope, setInsightScope] = useState('work');
  const [insightThematic, setInsightThematic] = useState('');
  const [insightChannel, setInsightChannel] = useState<'explicit' | 'subconscious'>('explicit');
  const [insightSubject, setInsightSubject] = useState('');
  const [insightPredicate, setInsightPredicate] = useState('');
  const [insightObject, setInsightObject] = useState('');
  const [insightValidFrom, setInsightValidFrom] = useState('');
  const [insightValidTo, setInsightValidTo] = useState('');
  const [insightResult, setInsightResult] = useState<InsightResult | null>(null);

  const [editTargetTable, setEditTargetTable] = useState('semantic_edges');
  const [editTargetID, setEditTargetID] = useState('');
  const [editScope, setEditScope] = useState('work');
  const [editPayload, setEditPayload] = useState('{\n  "note": "修正描述"\n}');
  const [editReason, setEditReason] = useState('');
  const [editResult, setEditResult] = useState<MemoryEditProposalResult | null>(null);

  const [reflectTopic, setReflectTopic] = useState('');
  const [reflectResult, setReflectResult] = useState<ReflectSynthesisResult | null>(null);

  const [forgetMemoryID, setForgetMemoryID] = useState('');
  const [forgetClaim, setForgetClaim] = useState('');
  const [forgetSessionID, setForgetSessionID] = useState('');
  const [forgetScope, setForgetScope] = useState('');
  const [forgetReason, setForgetReason] = useState('');
  const [forgetResult, setForgetResult] = useState<ForgetResult | null>(null);

  const [writeError, setWriteError] = useState<unknown>(null);
  const [writeBusy, setWriteBusy] = useState(false);
  const [confirmState, setConfirmState] = useState<PendingConfirmState | null>(null);

  const toggleScope = (
    list: string[],
    setter: React.Dispatch<React.SetStateAction<string[]>>,
    scope: string
  ) => {
    setter(
      list.includes(scope)
        ? list.filter((s) => s !== scope)
        : [...list, scope]
    );
  };

  const handleRecall = async (e: React.FormEvent) => {
    e.preventDefault();
    setRecallLoading(true);
    setRecallError(null);
    try {
      const res = await client.callTool<RecallPacket>('recall_memory', {
        query: recallQuery.trim(),
        scopes: recallScopes,
        mode: recallMode,
        has_work_tools: hasWorkTools,
        budget_tokens: budgetTokens,
        include_graveyard: includeGraveyard,
        tenant_id: tenantOverride.trim() || undefined,
      });
      setRecallResult(res.result);
    } catch (err) {
      setRecallError(err);
    } finally {
      setRecallLoading(false);
    }
  };

  const handleBriefing = async () => {
    setBriefingLoading(true);
    setBriefingError(null);
    try {
      const res = await client.callTool<MemoryBriefing>('memory_briefing', {
        topic: briefingTopic.trim() || undefined,
        scopes: recallScopes,
        mode: recallMode,
        has_work_tools: hasWorkTools,
        tenant_id: tenantOverride.trim() || undefined,
      });
      setBriefingResult(res.result);
    } catch (err) {
      setBriefingError(err);
    } finally {
      setBriefingLoading(false);
    }
  };

  const handleGraphQuery = async (e: React.FormEvent) => {
    e.preventDefault();
    setGraphLoading(true);
    setGraphError(null);

    let asOfIso: string | undefined;
    if (graphAsOf.trim()) {
      const parsed = new Date(graphAsOf.trim());
      if (Number.isNaN(parsed.getTime())) {
        setGraphLoading(false);
        setGraphError(new Error('时间切片 (as_of) 格式无效，请使用有效日期时间。'));
        return;
      }
      asOfIso = parsed.toISOString();
    }

    try {
      const res = await client.callTool<GraphQueryResult>('query_graph', {
        query_text: graphQuery.trim(),
        scopes: graphScopes,
        mode: graphMode,
        has_work_tools: graphHasWorkTools,
        as_of: asOfIso,
        max_depth: graphMaxDepth,
        max_results: graphMaxResults,
        tenant_id: tenantOverride.trim() || undefined,
      });
      setGraphResult(res.result);
    } catch (err) {
      setGraphError(err);
    } finally {
      setGraphLoading(false);
    }
  };

  const requestRecordInsight = (e: React.FormEvent) => {
    e.preventDefault();
    setWriteError(null);
    if (!insightSummary.trim()) {
      setWriteError(new Error('请填写洞察摘要 (summary)。'));
      return;
    }
    let validFromIso: string | undefined;
    let validToIso: string | undefined;
    if (insightValidFrom.trim()) {
      const d = new Date(insightValidFrom.trim());
      if (Number.isNaN(d.getTime())) {
        setWriteError(new Error('有效开始时间格式无效。'));
        return;
      }
      validFromIso = d.toISOString();
    }
    if (insightValidTo.trim()) {
      const d = new Date(insightValidTo.trim());
      if (Number.isNaN(d.getTime())) {
        setWriteError(new Error('有效结束时间格式无效。'));
        return;
      }
      validToIso = d.toISOString();
    }

    setConfirmState({
      title: '确认写入记忆洞察 (record_insight)',
      actionLabel: '确认写入',
      impactItems: [
        '作用于服务端默认租户（该 MCP 工具忽略前端 tenant_id 覆写）',
        `作用域: ${insightScope || '默认'} · 披露通道: ${insightChannel}`,
        `摘要: ${insightSummary.trim()}`,
        insightSubject && insightPredicate && insightObject
          ? `同时写入候选三元组: ${insightSubject} —[${insightPredicate}]→ ${insightObject}`
          : '仅写入情景摘要（未指定结构化三元组）',
        '若命中既有墓碑将被服务端自动拦截；来源信任等级由服务端签发',
      ],
      execute: async () => {
        const res = await client.callTool<InsightResult>('record_insight', {
          summary: insightSummary.trim(),
          scope_domain: insightScope,
          thematic_scope: insightThematic.trim() || undefined,
          disclosure_channel: insightChannel,
          subject_entity: insightSubject.trim() || undefined,
          predicate: insightPredicate.trim() || undefined,
          object_value: insightObject.trim() || undefined,
          valid_from: validFromIso,
          valid_to: validToIso,
        });
        setInsightResult(res.result);
      },
    });
  };

  const requestProposeEdit = (e: React.FormEvent) => {
    e.preventDefault();
    setWriteError(null);
    let parsedChange: unknown;
    try {
      parsedChange = JSON.parse(editPayload);
    } catch {
      setWriteError(new Error('proposed_change 必须是合法的 JSON。'));
      return;
    }
    if (!editTargetTable.trim() || !editReason.trim()) {
      setWriteError(new Error('请填写目标表名 (target_table) 与修改理由 (reason)。'));
      return;
    }

    setConfirmState({
      title: '确认提交记忆修订提案 (propose_memory_edit)',
      actionLabel: '提交待审提案',
      impactItems: [
        `目标租户: ${tenantOverride.trim() || '服务端默认租户'}`,
        `目标表: ${editTargetTable.trim()}${editTargetID.trim() ? ` · ID: ${editTargetID.trim()}` : ''}`,
        `修改理由: ${editReason.trim()}`,
        '该操作仅生成待审提案，不会直接改写已验证记录；L0 目标会被服务端拒绝',
      ],
      execute: async () => {
        const res = await client.callTool<MemoryEditProposalResult>(
          'propose_memory_edit',
          {
            target_table: editTargetTable.trim(),
            target_id: editTargetID.trim() || undefined,
            scope_domain: editScope || undefined,
            proposed_change: parsedChange,
            reason: editReason.trim(),
            tenant_id: tenantOverride.trim() || undefined,
          }
        );
        setEditResult(res.result);
      },
    });
  };

  const requestReflectSynthesis = (e: React.FormEvent) => {
    e.preventDefault();
    setWriteError(null);
    if (!reflectTopic.trim()) {
      setWriteError(new Error('请填写反思综合主题 (topic)。'));
      return;
    }
    setConfirmState({
      title: '确认执行主题反思综合 (reflect_synthesis)',
      actionLabel: '执行综合并暂存提案',
      impactItems: [
        `目标租户: ${tenantOverride.trim() || '服务端默认租户'}`,
        `主题: ${reflectTopic.trim()}`,
        '将汇总相关记忆证据并可能暂存一条记忆修改提案供审阅',
      ],
      execute: async () => {
        const res = await client.callTool<ReflectSynthesisResult>(
          'reflect_synthesis',
          {
            topic: reflectTopic.trim(),
            scopes: recallScopes,
            mode: recallMode,
            has_work_tools: hasWorkTools,
            tenant_id: tenantOverride.trim() || undefined,
          }
        );
        setReflectResult(res.result);
      },
    });
  };

  const requestForget = (e: React.FormEvent) => {
    e.preventDefault();
    setWriteError(null);
    if (!forgetMemoryID.trim() && !forgetClaim.trim() && !forgetSessionID.trim()) {
      setWriteError(new Error('至少填写 memory_id、claim 或 session_id 之一。'));
      return;
    }
    setConfirmState({
      title: '高危确认：执行记忆遗忘 (memory_forget)',
      actionLabel: '确认遗忘并写入墓碑',
      danger: true,
      warningText:
        '该操作具有破坏性：将使匹配的情景记忆失活、拒绝相关 L1 边、隔离相关规则并写入防再生墓碑。L0 只读规则受保护不可遗忘。',
      impactItems: [
        '作用于服务端默认租户（memory_forget 工具忽略前端 tenant_id 覆写）',
        forgetMemoryID.trim() ? `目标 Memory ID: ${forgetMemoryID.trim()}` : '未指定 Memory ID',
        forgetClaim.trim() ? `目标 Claim 声明: ${forgetClaim.trim()}` : '未指定 Claim 文本',
        forgetSessionID.trim() ? `目标 Session ID: ${forgetSessionID.trim()}` : '未指定 Session ID',
        `作用域限定: ${forgetScope.trim() || '全部非 L0 作用域'}`,
      ],
      execute: async () => {
        const res = await client.callTool<ForgetResult>('memory_forget', {
          memory_id: forgetMemoryID.trim() || undefined,
          claim: forgetClaim.trim() || undefined,
          session_id: forgetSessionID.trim() || undefined,
          scope_domain: forgetScope.trim() || undefined,
          reason: forgetReason.trim() || undefined,
        });
        setForgetResult(res.result);
      },
    });
  };

  const runConfirmedWrite = async () => {
    if (!confirmState) return;
    setWriteBusy(true);
    setWriteError(null);
    try {
      await confirmState.execute();
      setConfirmState(null);
    } catch (err) {
      setWriteError(err);
      setConfirmState(null);
    } finally {
      setWriteBusy(false);
    }
  };

  const seedEntities = Array.isArray(graphResult?.seed_entities) ? graphResult.seed_entities : [];
  const graphEdges = Array.isArray(graphResult?.edges) ? graphResult.edges : [];
  const cooccurring = Array.isArray(graphResult?.cooccurring) ? graphResult.cooccurring : [];

  return (
    <div className="vc-list">
      <div className="vc-page-head">
        <div>
          <h2>记忆检索、双时态图谱与事实治理</h2>
          <p>
            区分显式/潜意识双通道、有效时间与系统记录时间、原文引证，以及受控写入边界。
          </p>
        </div>
      </div>

      <div className="vc-tabs" role="tablist" aria-label="记忆管理子视图">
        <button
          type="button"
          role="tab"
          aria-selected={subTab === 'search'}
          className={`vc-tab ${subTab === 'search' ? 'vc-tab--active' : ''}`}
          onClick={() => setSubTab('search')}
        >
          混合检索与简报
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={subTab === 'graph'}
          className={`vc-tab ${subTab === 'graph' ? 'vc-tab--active' : ''}`}
          onClick={() => setSubTab('graph')}
        >
          双时态图谱与原文依据
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={subTab === 'governance'}
          className={`vc-tab ${subTab === 'governance' ? 'vc-tab--active' : ''}`}
          onClick={() => setSubTab('governance')}
        >
          候选事实边界与受控操作
        </button>
      </div>

      {subTab === 'search' && (
        <div className="vc-list" role="tabpanel">
          <form className="vc-card" onSubmit={handleRecall}>
            <div className="vc-card__head">
              <h3 className="vc-card__title">混合检索 (recall_memory)</h3>
              <span className="vc-muted vc-small">200ms 熔断保护 · MemDrift 域隔离</span>
            </div>

            <div className="vc-form-grid">
              <div className="vc-field">
                <label htmlFor="recall-query" className="vc-field-label">
                  检索词 *
                </label>
                <input
                  id="recall-query"
                  className="vc-input"
                  value={recallQuery}
                  onChange={(e) => setRecallQuery(e.target.value)}
                  placeholder="输入关键词、实体或问题"
                  required
                />
              </div>

              <div className="vc-field">
                <label htmlFor="recall-mode" className="vc-field-label">
                  对话模态 (MemDrift 域开关)
                </label>
                <select
                  id="recall-mode"
                  className="vc-select"
                  value={recallMode}
                  onChange={(e) => setRecallMode(e.target.value as PersonaMode)}
                >
                  {Object.entries(PERSONA_MODE_LABELS).map(([k, label]) => (
                    <option key={k} value={k}>
                      {label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="vc-field">
                <label htmlFor="recall-budget" className="vc-field-label">
                  Token 预算
                </label>
                <input
                  id="recall-budget"
                  type="number"
                  min={100}
                  max={8000}
                  className="vc-input"
                  value={budgetTokens}
                  onChange={(e) => setBudgetTokens(Number(e.target.value) || 1200)}
                />
              </div>
            </div>

            <div className="vc-field">
              <span className="vc-field-label">允许域 (Scope Before Ranking)</span>
              <div className="vc-check-group">
                {SCOPE_OPTIONS.map((scope) => (
                  <label key={scope} className="vc-check-label">
                    <input
                      type="checkbox"
                      checked={recallScopes.includes(scope)}
                      onChange={() => toggleScope(recallScopes, setRecallScopes, scope)}
                    />
                    <span>{scope}</span>
                  </label>
                ))}
              </div>
            </div>

            <div className="vc-check-group">
              <label className="vc-check-label">
                <input
                  type="checkbox"
                  checked={hasWorkTools}
                  onChange={(e) => setHasWorkTools(e.target.checked)}
                />
                <span>携带代码/运维工具 (has_work_tools：强制屏蔽 personal_life)</span>
              </label>
              <label className="vc-check-label">
                <input
                  type="checkbox"
                  checked={includeGraveyard}
                  onChange={(e) => setIncludeGraveyard(e.target.checked)}
                />
                <span>包含经验墓地警告 (include_graveyard)</span>
              </label>
            </div>

            <div className="vc-actions">
              <button
                type="submit"
                className="vc-btn vc-btn--primary"
                disabled={recallLoading}
              >
                {recallLoading ? '检索中…' : '执行检索'}
              </button>
              <button
                type="button"
                className="vc-btn vc-btn--secondary"
                onClick={handleBriefing}
                disabled={briefingLoading}
              >
                {briefingLoading ? '拉取中…' : '拉取主题简报 (memory_briefing)'}
              </button>
              <input
                aria-label="简报可选主题"
                className="vc-input vc-input--sm"
                style={{ maxWidth: 220 }}
                value={briefingTopic}
                onChange={(e) => setBriefingTopic(e.target.value)}
                placeholder="简报可选主题过滤"
              />
            </div>
          </form>

          {Boolean(recallError) && <ErrorNotice error={recallError} title="记忆检索失败" />}

          {recallResult && (
            <div className="vc-list">
              {recallResult.degraded && (
                <div className="vc-alert vc-alert--warn" role="status">
                  <div className="vc-alert__title">触发 200ms 熔断降级</div>
                  <div className="vc-alert__body">
                    本次检索耗时 {recallResult.latency_ms} ms，已按热路径零阻塞原则返回降级结果。
                  </div>
                </div>
              )}

              <section className="vc-grid vc-grid--4" aria-label="检索统计">
                <div className="vc-stat">
                  <div className="vc-stat__label">召回耗时</div>
                  <div className="vc-stat__value">{recallResult.latency_ms} ms</div>
                </div>
                <div className="vc-stat">
                  <div className="vc-stat__label">纳入 Token</div>
                  <div className="vc-stat__value">{recallResult.included_tokens}</div>
                </div>
                <div className="vc-stat">
                  <div className="vc-stat__label">置顶心智模型</div>
                  <div className="vc-stat__value">
                    {(Array.isArray(recallResult.pinned_mental_models) &&
                      recallResult.pinned_mental_models.join(', ')) || '无'}
                  </div>
                </div>
                <div className="vc-stat">
                  <div className="vc-stat__label">状态标记</div>
                  <div className="vc-stat__value">
                    {recallResult.degraded ? (
                      <StatusBadge status="degraded" />
                    ) : (
                      <StatusBadge status="ok" customLabel="正常返回" />
                    )}
                  </div>
                </div>
              </section>

              {renderMemoryBucket(
                '显式事实 (explicit_facts)',
                recallResult.explicit_facts,
                '本次检索未命中显式事实。'
              )}
              {renderMemoryBucket(
                '潜意识提示 (subconscious_hints)',
                recallResult.subconscious_hints,
                '本次检索未命中潜意识提示。'
              )}
              {renderMemoryBucket(
                '墓地避坑警示 (graveyard_warnings)',
                recallResult.graveyard_warnings,
                '本次检索未命中经验墓地警示。'
              )}

              {recallResult.omitted_diagnostics &&
                typeof recallResult.omitted_diagnostics === 'object' &&
                Object.keys(recallResult.omitted_diagnostics).length > 0 && (
                  <div className="vc-card">
                    <h4 className="vc-card__title">裁剪诊断 (omitted_diagnostics)</h4>
                    <pre className="vc-pre">
                      {safeJsonPretty(recallResult.omitted_diagnostics)}
                    </pre>
                  </div>
                )}
            </div>
          )}

          {Boolean(briefingError) && <ErrorNotice error={briefingError} title="主题简报拉取失败" />}

          {briefingResult && (
            <section className="vc-card">
              <div className="vc-card__head">
                <h3 className="vc-card__title">
                  主题简报 (memory_briefing · 租户 {briefingResult.tenant_id})
                </h3>
                <span className="vc-muted vc-small">
                  生效域: {(Array.isArray(briefingResult.active_scopes) && briefingResult.active_scopes.join(', ')) || '无'}
                </span>
              </div>
              <div className="vc-grid vc-grid--3">
                <div className="vc-stat">
                  <div className="vc-stat__label">心智模型页</div>
                  <div className="vc-stat__value">
                    {Array.isArray(briefingResult.mental_models) ? briefingResult.mental_models.length : 0} 页
                  </div>
                </div>
                <div className="vc-stat">
                  <div className="vc-stat__label">关键事实</div>
                  <div className="vc-stat__value">
                    {Array.isArray(briefingResult.key_facts) ? briefingResult.key_facts.length : 0} 条
                  </div>
                </div>
                <div className="vc-stat">
                  <div className="vc-stat__label">活跃避坑</div>
                  <div className="vc-stat__value">
                    {Array.isArray(briefingResult.dead_ends) ? briefingResult.dead_ends.length : 0} 条
                  </div>
                </div>
              </div>
              {Array.isArray(briefingResult.key_facts) && briefingResult.key_facts.length > 0 &&
                renderMemoryBucket(
                  '简报关键事实',
                  briefingResult.key_facts,
                  '无关键事实'
                )}
            </section>
          )}
        </div>
      )}

      {subTab === 'graph' && (
        <div className="vc-list" role="tabpanel">
          <form className="vc-card" onSubmit={handleGraphQuery}>
            <div className="vc-card__head">
              <h3 className="vc-card__title">双时态图谱查询 (query_graph)</h3>
              <span className="vc-muted vc-small">
                支持有效时间切片 (as_of) · 1-2 跳实体探索 · 展示原文引证与冲突标记
              </span>
            </div>

            <div className="vc-form-grid">
              <div className="vc-field">
                <label htmlFor="graph-query" className="vc-field-label">
                  实体或关系查询文本 *
                </label>
                <input
                  id="graph-query"
                  className="vc-input"
                  value={graphQuery}
                  onChange={(e) => setGraphQuery(e.target.value)}
                  placeholder="例如项目名、实体名或核心技术组件"
                  required
                />
              </div>

              <div className="vc-field">
                <label htmlFor="graph-as-of" className="vc-field-label">
                  有效时间切片 as_of（可选，本地时间或 ISO）
                </label>
                <input
                  id="graph-as-of"
                  type="datetime-local"
                  className="vc-input"
                  value={graphAsOf}
                  onChange={(e) => setGraphAsOf(e.target.value)}
                />
              </div>

              <div className="vc-field">
                <label htmlFor="graph-mode" className="vc-field-label">
                  模态隔离
                </label>
                <select
                  id="graph-mode"
                  className="vc-select"
                  value={graphMode}
                  onChange={(e) => setGraphMode(e.target.value as PersonaMode)}
                >
                  {Object.entries(PERSONA_MODE_LABELS).map(([k, label]) => (
                    <option key={k} value={k}>
                      {label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="vc-field">
                <label htmlFor="graph-depth" className="vc-field-label">
                  最大跳数 (max_depth)
                </label>
                <select
                  id="graph-depth"
                  className="vc-select"
                  value={graphMaxDepth}
                  onChange={(e) => setGraphMaxDepth(Number(e.target.value))}
                >
                  <option value={1}>1 跳</option>
                  <option value={2}>2 跳</option>
                </select>
              </div>

              <div className="vc-field">
                <label htmlFor="graph-limit" className="vc-field-label">
                  最大边数 (max_results)
                </label>
                <input
                  id="graph-limit"
                  type="number"
                  min={1}
                  max={100}
                  className="vc-input"
                  value={graphMaxResults}
                  onChange={(e) => setGraphMaxResults(Number(e.target.value) || 25)}
                />
              </div>
            </div>

            <div className="vc-field">
              <span className="vc-field-label">允许域</span>
              <div className="vc-check-group">
                {SCOPE_OPTIONS.map((scope) => (
                  <label key={scope} className="vc-check-label">
                    <input
                      type="checkbox"
                      checked={graphScopes.includes(scope)}
                      onChange={() => toggleScope(graphScopes, setGraphScopes, scope)}
                    />
                    <span>{scope}</span>
                  </label>
                ))}
              </div>
            </div>

            <div className="vc-check-group">
              <label className="vc-check-label">
                <input
                  type="checkbox"
                  checked={graphHasWorkTools}
                  onChange={(e) => setGraphHasWorkTools(e.target.checked)}
                />
                <span>携带代码/运维工具 (屏蔽 personal_life)</span>
              </label>
            </div>

            <div className="vc-actions">
              <button
                type="submit"
                className="vc-btn vc-btn--primary"
                disabled={graphLoading}
              >
                {graphLoading ? '查询图谱中…' : '查询图谱与原文依据'}
              </button>
              {graphAsOf && (
                <button
                  type="button"
                  className="vc-btn vc-btn--ghost"
                  onClick={() => setGraphAsOf('')}
                >
                  重置时间为当前
                </button>
              )}
            </div>
          </form>

          {Boolean(graphError) && <ErrorNotice error={graphError} title="图谱查询失败" />}

          {graphResult && (
            <div className="vc-list">
              <section className="vc-card">
                <h4 className="vc-card__title">
                  命中种子实体 ({seedEntities.length})
                </h4>
                {seedEntities.length === 0 ? (
                  <div className="vc-empty">未匹配到种子实体（仅检索当前作用域内实体及其别名）。</div>
                ) : (
                  <div className="vc-grid vc-grid--2">
                    {seedEntities.map((node) => (
                      <div key={node.entity_id} className="vc-item-card">
                        <div className="vc-item-card__top">
                          <strong>{node.canonical_name}</strong>
                          <div className="vc-actions">
                            <span className="vc-badge vc-badge--neutral">{node.entity_type}</span>
                            <span className="vc-badge vc-badge--info">{node.scope_domain}</span>
                          </div>
                        </div>
                        <div className="vc-meta-row">
                          <span>提及次数: {node.mention_count ?? 0}</span>
                          <span>
                            别名: {(Array.isArray(node.aliases) && node.aliases.join(' / ')) || '无已注册别名'}
                          </span>
                        </div>
                      </div>
                    ))}
                  </div>
                )}

                {cooccurring.length > 0 && (
                  <div className="vc-actions">
                    <span className="vc-field-label">共现关联实体：</span>
                    {cooccurring.map((name) => (
                      <span key={name} className="vc-badge vc-badge--neutral">
                        {name}
                      </span>
                    ))}
                  </div>
                )}
              </section>

              <section className="vc-card">
                <div className="vc-card__head">
                  <h4 className="vc-card__title">
                    双时态关系边与原文依据 ({graphEdges.length})
                  </h4>
                  <span className="vc-muted vc-small">
                    注：query_graph 仅返回已验证/已佐证且系统时间未退出的边
                  </span>
                </div>

                {graphEdges.length === 0 ? (
                  <div className="vc-empty">当前过滤条件与时间切片下暂无匹配边。</div>
                ) : (
                  <div className="vc-list">
                    {graphEdges.map((edge) => (
                      <article key={edge.edge_id} className="vc-item-card">
                        <div className="vc-item-card__top">
                          <div>
                            <strong>{edge.src_name}</strong>{' '}
                            <span className="vc-code-inline">{edge.predicate}</span>{' '}
                            <strong>{formatGraphObject(edge)}</strong>
                          </div>
                          <div className="vc-actions">
                            <StatusBadge status={edge.trust_state} />
                            <span className="vc-badge vc-badge--info">{edge.scope_domain}</span>
                            {edge.conflict_flag && <StatusBadge status="conflict" />}
                            <span className="vc-badge vc-badge--neutral">
                              {edge.depth} 跳
                            </span>
                          </div>
                        </div>

                        <div>{edge.fact_sentence}</div>

                        <div className="vc-time-box">
                          <div>
                            <div className="vc-muted">有效时间 (valid_period · 业务事实窗口)</div>
                            <div className="vc-mono">
                              {formatValidWindow(
                                edge.valid_from,
                                edge.valid_to,
                                edge.valid_upper_inf
                              )}
                            </div>
                          </div>
                          <div>
                            <div className="vc-muted">系统记录时间 (system_from · 审计入库时间)</div>
                            <div className="vc-mono">
                              {formatDateTime(edge.system_from)} · 有效上界仍在库 (upper_inf)
                            </div>
                          </div>
                        </div>

                        <div className="vc-meta-row">
                          <span>来源等级: <code className="vc-code-inline">{edge.source_trust_tier}</code></span>
                          <span>置信度: {formatNumber(edge.confidence)}</span>
                          <span>排他边: {edge.is_exclusive ? '是' : '否'}</span>
                          <span>立场变化: {edge.stance_delta || '无'}</span>
                          <span>会话: <code className="vc-code-inline">{edge.source_session_id}</code></span>
                          <span>轮次: {(Array.isArray(edge.source_turn_ids) && edge.source_turn_ids.join(', ')) || '—'}</span>
                        </div>

                        <div>
                          <div className="vc-field-label" style={{ marginBottom: 4 }}>
                            原文依据 (source_quotes)
                          </div>
                          {Array.isArray(edge.source_quotes) && edge.source_quotes.length > 0 ? (
                            <ul className="vc-quote-list">
                              {edge.source_quotes.map((q, idx) => (
                                <li key={idx}>{q}</li>
                              ))}
                            </ul>
                          ) : (
                            <div className="vc-muted vc-small">无原文引证记录</div>
                          )}
                        </div>
                      </article>
                    ))}
                  </div>
                )}
              </section>
            </div>
          )}
        </div>
      )}

      {subTab === 'governance' && (
        <div className="vc-list" role="tabpanel">
          <ContractGapBanner
            title="候选事实审阅队列与实体消歧：当前仅 CLI 可用"
            summary="L1 候选事实人工审阅/晋升/拒绝/别名注册已在后端 GovernanceService 与 CLI 实现，但尚未挂载到 /mcp 工具或 HTTP REST API。前端如实展示能力边界，不虚构未授权接口。"
            items={FACT_GOVERNANCE_GAPS}
          />

          {Boolean(writeError) && <ErrorNotice error={writeError} title="写入或提案操作失败" />}

          <div className="vc-grid vc-grid--2">
            <form className="vc-card" onSubmit={requestRecordInsight}>
              <div className="vc-card__head">
                <h3 className="vc-card__title">受控记录洞察 (record_insight)</h3>
                <StatusBadge status="tool_write" />
              </div>
              <p className="vc-muted vc-small">
                作用于服务端默认租户；来源信任等级由服务端强制签发，L0 内容会被拒绝。
              </p>

              <div className="vc-field">
                <label htmlFor="insight-summary" className="vc-field-label">
                  记忆摘要 (summary) *
                </label>
                <textarea
                  id="insight-summary"
                  className="vc-textarea"
                  value={insightSummary}
                  onChange={(e) => setInsightSummary(e.target.value)}
                  placeholder="需要长期记住的事实或上下文结论"
                  required
                />
              </div>

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="insight-scope" className="vc-field-label">作用域</label>
                  <select
                    id="insight-scope"
                    className="vc-select"
                    value={insightScope}
                    onChange={(e) => setInsightScope(e.target.value)}
                  >
                    {SCOPE_OPTIONS.map((s) => (
                      <option key={s} value={s}>{s}</option>
                    ))}
                  </select>
                </div>
                <div className="vc-field">
                  <label htmlFor="insight-channel" className="vc-field-label">披露通道</label>
                  <select
                    id="insight-channel"
                    className="vc-select"
                    value={insightChannel}
                    onChange={(e) =>
                      setInsightChannel(e.target.value as 'explicit' | 'subconscious')
                    }
                  >
                    <option value="explicit">explicit（显式）</option>
                    <option value="subconscious">subconscious（潜意识）</option>
                  </select>
                </div>
                <div className="vc-field">
                  <label htmlFor="insight-thematic" className="vc-field-label">主题分组（可选）</label>
                  <input
                    id="insight-thematic"
                    className="vc-input"
                    value={insightThematic}
                    onChange={(e) => setInsightThematic(e.target.value)}
                  />
                </div>
              </div>

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="insight-subj" className="vc-field-label">可选三元组：主体</label>
                  <input
                    id="insight-subj"
                    className="vc-input"
                    value={insightSubject}
                    onChange={(e) => setInsightSubject(e.target.value)}
                  />
                </div>
                <div className="vc-field">
                  <label htmlFor="insight-pred" className="vc-field-label">谓词</label>
                  <input
                    id="insight-pred"
                    className="vc-input"
                    value={insightPredicate}
                    onChange={(e) => setInsightPredicate(e.target.value)}
                  />
                </div>
                <div className="vc-field">
                  <label htmlFor="insight-obj" className="vc-field-label">客体 / 字面值</label>
                  <input
                    id="insight-obj"
                    className="vc-input"
                    value={insightObject}
                    onChange={(e) => setInsightObject(e.target.value)}
                  />
                </div>
              </div>

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="insight-vf" className="vc-field-label">有效开始时间（可选）</label>
                  <input
                    id="insight-vf"
                    type="datetime-local"
                    className="vc-input"
                    value={insightValidFrom}
                    onChange={(e) => setInsightValidFrom(e.target.value)}
                  />
                </div>
                <div className="vc-field">
                  <label htmlFor="insight-vt" className="vc-field-label">有效结束时间（可选）</label>
                  <input
                    id="insight-vt"
                    type="datetime-local"
                    className="vc-input"
                    value={insightValidTo}
                    onChange={(e) => setInsightValidTo(e.target.value)}
                  />
                </div>
              </div>

              <div className="vc-actions">
                <button type="submit" className="vc-btn vc-btn--primary">
                  审核影响并提交洞察
                </button>
              </div>

              {insightResult && (
                <div className="vc-alert vc-alert--ok">
                  <div className="vc-alert__title">record_insight 返回结果</div>
                  <pre className="vc-pre">{safeJsonPretty(insightResult)}</pre>
                </div>
              )}
            </form>

            <form className="vc-card" onSubmit={requestProposeEdit}>
              <div className="vc-card__head">
                <h3 className="vc-card__title">提交记忆修订提案 (propose_memory_edit)</h3>
                <StatusBadge status="tool_write" />
              </div>
              <p className="vc-muted vc-small">
                仅暂存提案至待审表（不直接改写已验证事实）；禁止指向 L0、persona_revisions、style_anchors 等受保护目标。
              </p>

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="edit-table" className="vc-field-label">目标表 (target_table) *</label>
                  <input
                    id="edit-table"
                    className="vc-input"
                    value={editTargetTable}
                    onChange={(e) => setEditTargetTable(e.target.value)}
                    required
                  />
                </div>
                <div className="vc-field">
                  <label htmlFor="edit-id" className="vc-field-label">目标记录 ID（可选）</label>
                  <input
                    id="edit-id"
                    className="vc-input"
                    value={editTargetID}
                    onChange={(e) => setEditTargetID(e.target.value)}
                  />
                </div>
                <div className="vc-field">
                  <label htmlFor="edit-scope" className="vc-field-label">作用域</label>
                  <select
                    id="edit-scope"
                    className="vc-select"
                    value={editScope}
                    onChange={(e) => setEditScope(e.target.value)}
                  >
                    {SCOPE_OPTIONS.map((s) => (
                      <option key={s} value={s}>{s}</option>
                    ))}
                  </select>
                </div>
              </div>

              <div className="vc-field">
                <label htmlFor="edit-json" className="vc-field-label">
                  变更载荷 JSON (proposed_change) *
                </label>
                <textarea
                  id="edit-json"
                  className="vc-textarea vc-textarea--mono"
                  value={editPayload}
                  onChange={(e) => setEditPayload(e.target.value)}
                  required
                />
              </div>

              <div className="vc-field">
                <label htmlFor="edit-reason" className="vc-field-label">修订理由 (reason) *</label>
                <input
                  id="edit-reason"
                  className="vc-input"
                  value={editReason}
                  onChange={(e) => setEditReason(e.target.value)}
                  placeholder="说明为何建议修改该记忆条目"
                  required
                />
              </div>

              <div className="vc-actions">
                <button type="submit" className="vc-btn vc-btn--primary">
                  审核影响并暂存提案
                </button>
              </div>

              {editResult && (
                <div className="vc-alert vc-alert--ok">
                  <div className="vc-alert__title">propose_memory_edit 返回结果</div>
                  <pre className="vc-pre">{safeJsonPretty(editResult)}</pre>
                </div>
              )}
            </form>

            <form className="vc-card" onSubmit={requestReflectSynthesis}>
              <div className="vc-card__head">
                <h3 className="vc-card__title">显式慢反思综合 (reflect_synthesis)</h3>
                <StatusBadge status="tool_write" />
              </div>
              <p className="vc-muted vc-small">
                按主题检索并汇总现有记忆证据，同时在需要时生成待审提案。
              </p>

              <div className="vc-field">
                <label htmlFor="reflect-topic" className="vc-field-label">反思主题 (topic) *</label>
                <input
                  id="reflect-topic"
                  className="vc-input"
                  value={reflectTopic}
                  onChange={(e) => setReflectTopic(e.target.value)}
                  placeholder="例如 数据库迁移经验 或 工具偏好"
                  required
                />
              </div>

              <div className="vc-actions">
                <button type="submit" className="vc-btn vc-btn--secondary">
                  审核影响并执行反思
                </button>
              </div>

              {reflectResult && (
                <div className="vc-alert vc-alert--ok">
                  <div className="vc-alert__title">reflect_synthesis 返回结果</div>
                  <pre className="vc-pre">{safeJsonPretty(reflectResult)}</pre>
                </div>
              )}
            </form>

            <form className="vc-card" onSubmit={requestForget}>
              <div className="vc-card__head">
                <h3 className="vc-card__title">高危：记忆遗忘与墓碑写入 (memory_forget)</h3>
                <StatusBadge status="tool_destructive" />
              </div>
              <p className="vc-muted vc-small">
                仅在明确指定目标 ID、声明短语或会话 ID 并经弹窗二次确认后执行；作用于服务端默认租户。
              </p>

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="forget-id" className="vc-field-label">Memory ID（可选）</label>
                  <input
                    id="forget-id"
                    className="vc-input"
                    value={forgetMemoryID}
                    onChange={(e) => setForgetMemoryID(e.target.value)}
                  />
                </div>
                <div className="vc-field">
                  <label htmlFor="forget-session" className="vc-field-label">Session ID（可选）</label>
                  <input
                    id="forget-session"
                    className="vc-input"
                    value={forgetSessionID}
                    onChange={(e) => setForgetSessionID(e.target.value)}
                  />
                </div>
              </div>

              <div className="vc-form-grid">
                <div className="vc-field">
                  <label htmlFor="forget-claim" className="vc-field-label">声明短语 Claim（可选）</label>
                  <input
                    id="forget-claim"
                    className="vc-input"
                    value={forgetClaim}
                    onChange={(e) => setForgetClaim(e.target.value)}
                  />
                </div>
                <div className="vc-field">
                  <label htmlFor="forget-scope" className="vc-field-label">作用域限定（可选）</label>
                  <input
                    id="forget-scope"
                    className="vc-input"
                    value={forgetScope}
                    onChange={(e) => setForgetScope(e.target.value)}
                    placeholder="work / personal_life / ..."
                  />
                </div>
              </div>

              <div className="vc-field">
                <label htmlFor="forget-reason" className="vc-field-label">遗忘原因（写入墓碑审计）</label>
                <input
                  id="forget-reason"
                  className="vc-input"
                  value={forgetReason}
                  onChange={(e) => setForgetReason(e.target.value)}
                />
              </div>

              <div className="vc-actions">
                <button type="submit" className="vc-btn vc-btn--danger">
                  审阅影响范围并请求遗忘
                </button>
              </div>

              {forgetResult && (
                <div className="vc-alert vc-alert--ok">
                  <div className="vc-alert__title">memory_forget 实际执行结果</div>
                  <pre className="vc-pre">{safeJsonPretty(forgetResult)}</pre>
                </div>
              )}
            </form>
          </div>
        </div>
      )}

      <ConfirmDialog
        open={Boolean(confirmState)}
        title={confirmState?.title || ''}
        actionLabel={confirmState?.actionLabel || '确认'}
        impactItems={confirmState?.impactItems || []}
        danger={confirmState?.danger}
        warningText={confirmState?.warningText}
        busy={writeBusy}
        onConfirm={runConfirmedWrite}
        onCancel={() => setConfirmState(null)}
      />
    </div>
  );
};
