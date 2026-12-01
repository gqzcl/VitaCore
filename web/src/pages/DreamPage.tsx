import React, { useState } from 'react';
import { decideDream, inspectDream } from '../api/dreamRequests';
import { VitaCoreMcpClient } from '../api/mcpClient';
import {
  DreamDecisionResult,
  DreamInspectResult,
  DreamProposalView,
  DreamTriggerResult,
  McpClientError,
} from '../api/types';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { ContractGapBanner, ContractGapItem } from '../components/ContractGapBanner';
import { ErrorNotice } from '../components/ErrorNotice';
import { StatusBadge } from '../components/StatusBadge';
import { formatDateTime, safeJsonPretty } from '../utils/format';

export interface DreamPageProps {
  client: VitaCoreMcpClient;
  tenantOverride: string;
}

type DreamViewTab = 'proposals' | 'diff' | 'diary';

interface DreamConfirmState {
  kind: 'decide' | 'trigger';
  action?: 'accept' | 'partial_accept' | 'reject';
  title: string;
  actionLabel: string;
  danger?: boolean;
  warningText?: string;
  impactItems: string[];
}

const DREAM_GAPS: ContractGapItem[] = [
  {
    capability: '做梦历史运行列表分页查询',
    missingContract: '无 dream_list 工具或 HTTP REST API；dream_inspect 仅支持最新一次或指定 dream_run_id',
  },
  {
    capability: '可审计做梦回滚 (DreamEngine.Rollback)',
    missingContract: '未暴露为 MCP 工具或 HTTP 接口；前端绝不自动触发回滚',
    cliCommand: 'pavo dream rollback <dream-run-id>',
  },
  {
    capability: '批量重嵌入与历史向量回填 (Reembed)',
    missingContract: '未暴露为 MCP 工具或 HTTP 接口（防误触发全量重嵌入）',
    cliCommand: 'pavo reembed --dry-run / --apply',
  },
];

function renderDiffLines(diffText: string) {
  if (!diffText.trim()) {
    return <div className="vc-empty">本次做梦未生成 Diff 内容。</div>;
  }
  const lines = diffText.split(/\r?\n/);
  return (
    <div className="vc-diff" aria-label="Unified Diff">
      {lines.map((line, idx) => {
        let cls = 'vc-diff__line';
        if (line.startsWith('+') && !line.startsWith('+++')) {
          cls += ' vc-diff__line--add';
        } else if (line.startsWith('-') && !line.startsWith('---')) {
          cls += ' vc-diff__line--del';
        } else if (line.startsWith('@@') || line.startsWith('===') || line.startsWith('---') || line.startsWith('+++')) {
          cls += ' vc-diff__line--hunk';
        }
        return (
          <div key={idx} className={cls}>
            {line || ' '}
          </div>
        );
      })}
    </div>
  );
}

export const DreamPage: React.FC<DreamPageProps> = ({
  client,
  tenantOverride,
}) => {
  const [runIdQuery, setRunIdQuery] = useState('');
  const [inspectLoading, setInspectLoading] = useState(false);
  const [inspectError, setInspectError] = useState<unknown>(null);
  const [isEmptyHistory, setIsEmptyHistory] = useState(false);
  const [inspectResult, setInspectResult] = useState<DreamInspectResult | null>(null);

  const [viewTab, setViewTab] = useState<DreamViewTab>('proposals');
  const [excludeIds, setExcludeIds] = useState<string[]>([]);
  const [expandedJsonIds, setExpandedJsonIds] = useState<Record<string, boolean>>({});

  const [diaryResourceText, setDiaryResourceText] = useState<string | null>(null);
  const [diaryResourceError, setDiaryResourceError] = useState<unknown>(null);
  const [diaryResourceLoading, setDiaryResourceLoading] = useState(false);

  const [triggerFrom, setTriggerFrom] = useState('');
  const [triggerTo, setTriggerTo] = useState('');

  const [actionBusy, setActionBusy] = useState(false);
  const [actionError, setActionError] = useState<unknown>(null);
  const [decideResult, setDecideResult] = useState<DreamDecisionResult | null>(null);
  const [triggerResult, setTriggerResult] = useState<DreamTriggerResult | null>(null);
  const [confirmState, setConfirmState] = useState<DreamConfirmState | null>(null);

  const loadDreamInspect = async (targetRunId?: string) => {
    setInspectLoading(true);
    setInspectError(null);
    setIsEmptyHistory(false);
    try {
      const res = await inspectDream(client, targetRunId ?? runIdQuery, tenantOverride);
      if (!res.result?.run?.dream_run_id) {
        throw new McpClientError('invalid_response', '响应缺少做梦运行 ID');
      }
      setInspectResult(res.result);
      setExcludeIds([]);
    } catch (err) {
      if (err instanceof McpClientError && err.kind === 'not_found') {
        setIsEmptyHistory(true);
        setInspectResult(null);
      } else {
        setInspectError(err);
      }
    } finally {
      setInspectLoading(false);
    }
  };

  const handleLoadDiaryResource = async () => {
    setDiaryResourceLoading(true);
    setDiaryResourceError(null);
    try {
      const content = await client.readResource('memory://dreams/latest-diary');
      setDiaryResourceText(content.text);
    } catch (err) {
      setDiaryResourceError(err);
    } finally {
      setDiaryResourceLoading(false);
    }
  };

  const toggleExclude = (proposalId: string) => {
    setExcludeIds((prev) =>
      prev.includes(proposalId)
        ? prev.filter((id) => id !== proposalId)
        : [...prev, proposalId]
    );
  };

  const toggleJsonExpand = (proposalId: string) => {
    setExpandedJsonIds((prev) => ({
      ...prev,
      [proposalId]: !prev[proposalId],
    }));
  };

  const proposals: DreamProposalView[] = Array.isArray(inspectResult?.proposals) ? inspectResult.proposals : [];
  const isStaged = inspectResult?.run.status === 'staged';
  const includedCount = Math.max(0, proposals.length - excludeIds.length);

  const openDecideConfirm = (action: 'accept' | 'partial_accept' | 'reject') => {
    if (!inspectResult) return;
    setActionError(null);
    const runId = inspectResult.run.dream_run_id;

    if (action === 'partial_accept' && excludeIds.length === 0) {
      setActionError(new Error('部分接受 (partial_accept) 至少需要先勾选排除 1 条提案；如全部接受请点击“全部接受”。'));
      return;
    }

    const actionTitleMap = {
      accept: '确认全部接受做梦提案 (dream_decide: accept)',
      partial_accept: '确认部分接受做梦提案 (dream_decide: partial_accept)',
      reject: '确认全部拒绝做梦提案 (dream_decide: reject)',
    };

    const actionLabelMap = {
      accept: `确认应用全部 ${proposals.length} 条提案`,
      partial_accept: `确认应用 ${includedCount} 条 / 排除 ${excludeIds.length} 条`,
      reject: `确认拒绝全部 ${proposals.length} 条提案`,
    };

    const impactItems = [
      `做梦运行 ID: ${runId}`,
      `所属租户: ${inspectResult.run.tenant_id}`,
      action === 'accept'
        ? `将应用全部 ${proposals.length} 条暂存提案（写入/更新对应记忆表）`
        : action === 'partial_accept'
          ? `将应用 ${includedCount} 条提案，以下 ${excludeIds.length} 条将被标记为 rejected 并排除：${excludeIds.join(', ')}`
          : `将拒绝全部 ${proposals.length} 条提案并标记运行状态为 discarded`,
      '变更应用后如需回滚，须通过本机 CLI 执行 pavo dream rollback',
    ];

    setConfirmState({
      kind: 'decide',
      action,
      title: actionTitleMap[action],
      actionLabel: actionLabelMap[action],
      danger: action === 'reject',
      warningText:
        action === 'reject'
          ? '拒绝后本次做梦生成的所有暂存提案将被丢弃且不会写入记忆库。'
          : '高风险提案（如 L3 规则、墓地、心智模型修订）将按本次选择落地生效。',
      impactItems,
    });
  };

  const openTriggerConfirm = (e: React.FormEvent) => {
    e.preventDefault();
    setActionError(null);
    if (triggerFrom.trim() && Number.isNaN(new Date(triggerFrom.trim()).getTime())) {
      setActionError(new Error('窗口开始时间格式无效。'));
      return;
    }
    if (triggerTo.trim() && Number.isNaN(new Date(triggerTo.trim()).getTime())) {
      setActionError(new Error('窗口结束时间格式无效。'));
      return;
    }
    setConfirmState({
      kind: 'trigger',
      title: '确认入队异步做梦任务 (dream_trigger)',
      actionLabel: '确认入队 dream_run',
      impactItems: [
        `目标租户: ${tenantOverride.trim() || '服务端默认租户'}`,
        `时间窗口: ${triggerFrom.trim() || '默认水位线起点'} → ${triggerTo.trim() || '当前时间'}`,
        '仅向后台 memory_jobs 队列插入异步巩固任务，实际执行依赖 pavo worker 进程',
      ],
    });
  };

  const handleConfirmExecute = async () => {
    if (!confirmState) return;
    setActionBusy(true);
    setActionError(null);
    try {
      if (confirmState.kind === 'decide' && confirmState.action && inspectResult) {
        const res = await decideDream(
          client,
          inspectResult.run.dream_run_id,
          tenantOverride,
          confirmState.action,
          excludeIds
        );
        setDecideResult(res.result);
        const targetId = inspectResult.run.dream_run_id;
        setConfirmState(null);
        await loadDreamInspect(targetId);
      } else if (confirmState.kind === 'trigger') {
        const res = await client.callTool<DreamTriggerResult>('dream_trigger', {
          from: triggerFrom.trim() ? new Date(triggerFrom.trim()).toISOString() : undefined,
          to: triggerTo.trim() ? new Date(triggerTo.trim()).toISOString() : undefined,
          tenant_id: tenantOverride.trim() || undefined,
        });
        setTriggerResult(res.result);
        setConfirmState(null);
      }
    } catch (err) {
      setActionError(err);
      setConfirmState(null);
    } finally {
      setActionBusy(false);
    }
  };

  return (
    <div className="vc-list">
      <div className="vc-page-head">
        <div>
          <h2>离线做梦巩固、Diff 与人工审阅</h2>
          <p>
            查看 Light → REM → Deep 三阶段暂存提案、Unified Diff、<code>DREAMS.md</code> 叙事日记并执行人工审批。
          </p>
        </div>
      </div>

      <section className="vc-card">
        <div className="vc-card__head">
          <h3 className="vc-card__title">加载做梦运行记录 (dream_inspect)</h3>
          <span className="vc-muted vc-small">留空 dream_run_id 将读取最新一次做梦运行</span>
        </div>

        <form
          className="vc-auth-row"
          onSubmit={(e) => {
            e.preventDefault();
            loadDreamInspect();
          }}
        >
          <input
            aria-label="指定 dream_run_id（可选）"
            className="vc-input"
            value={runIdQuery}
            onChange={(e) => setRunIdQuery(e.target.value)}
            placeholder="输入指定 dream_run_id，或留空加载最新运行"
            spellCheck={false}
          />
          <button
            type="submit"
            className="vc-btn vc-btn--primary"
            disabled={inspectLoading}
          >
            {inspectLoading ? '加载中…' : '读取做梦运行'}
          </button>
          <button
            type="button"
            className="vc-btn vc-btn--secondary"
            onClick={() => {
              setRunIdQuery('');
              loadDreamInspect('');
            }}
            disabled={inspectLoading}
          >
            加载最新运行
          </button>
        </form>
      </section>

      {Boolean(inspectError) && <ErrorNotice error={inspectError} title="做梦运行查询失败" />}
      {Boolean(actionError) && <ErrorNotice error={actionError} title="做梦审批或触发失败" />}

      {decideResult && (
        <div className="vc-alert vc-alert--ok" role="status">
          <div className="vc-alert__title">审阅决策已执行 (dream_decide)</div>
          <div className="vc-alert__body">
            运行 <code className="vc-code-inline">{decideResult.dream_run_id}</code> 已执行{' '}
            <strong>{decideResult.action}</strong>，下方已重新拉取最新状态。
          </div>
        </div>
      )}

      {isEmptyHistory && (
        <div className="vc-empty">
          当前租户尚无离线做梦运行记录。可使用下方受控触发器入队一次做梦任务，或在服务端运行 <code>pavo dream</code>。
        </div>
      )}

      {inspectResult && (
        <div className="vc-list">
          <section className="vc-grid vc-grid--4" aria-label="做梦运行概览">
            <div className="vc-stat">
              <div className="vc-stat__label">做梦运行 ID</div>
              <div className="vc-stat__value vc-mono vc-small">
                {inspectResult.run.dream_run_id}
              </div>
              <div className="vc-muted vc-small">租户: {inspectResult.run.tenant_id}</div>
            </div>
            <div className="vc-stat">
              <div className="vc-stat__label">运行状态</div>
              <div className="vc-stat__value">
                <StatusBadge status={inspectResult.run.status} />
              </div>
              <div className="vc-muted vc-small">
                提案数: {proposals.length} 条
              </div>
            </div>
            <div className="vc-stat">
              <div className="vc-stat__label">水位线回放窗口</div>
              <div className="vc-stat__value vc-mono vc-small">
                {formatDateTime(inspectResult.run.watermark_from)}
                <br />→ {formatDateTime(inspectResult.run.watermark_to)}
              </div>
            </div>
            <div className="vc-stat">
              <div className="vc-stat__label">开始 / 决策时间</div>
              <div className="vc-stat__value vc-mono vc-small">
                开始：{formatDateTime(inspectResult.run.started_at)}
                <br />
                决策：{formatDateTime(inspectResult.run.decided_at)}
              </div>
            </div>
          </section>

          <div className="vc-tabs" role="tablist" aria-label="做梦详情视图">
            <button
              type="button"
              role="tab"
              aria-selected={viewTab === 'proposals'}
              className={`vc-tab ${viewTab === 'proposals' ? 'vc-tab--active' : ''}`}
              onClick={() => setViewTab('proposals')}
            >
              提案清单与审阅 ({proposals.length})
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={viewTab === 'diff'}
              className={`vc-tab ${viewTab === 'diff' ? 'vc-tab--active' : ''}`}
              onClick={() => setViewTab('diff')}
            >
              Unified Diff
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={viewTab === 'diary'}
              className={`vc-tab ${viewTab === 'diary' ? 'vc-tab--active' : ''}`}
              onClick={() => setViewTab('diary')}
            >
              梦境日记 (DREAMS.md)
            </button>
          </div>

          {viewTab === 'proposals' && (
            <section className="vc-card" role="tabpanel">
              <div className="vc-card__head">
                <h3 className="vc-card__title">三阶段暂存提案 ({proposals.length})</h3>
                {isStaged ? (
                  <span className="vc-muted vc-small">
                    可勾选要排除的提案（已排除 {excludeIds.length} 条，将保留 {includedCount} 条）
                  </span>
                ) : (
                  <StatusBadge status={inspectResult.run.status} />
                )}
              </div>

              {proposals.length === 0 ? (
                <div className="vc-empty">本次做梦运行未生成结构化变更提案。</div>
              ) : (
                <div className="vc-list">
                  {proposals.map((prop) => {
                    const excluded = excludeIds.includes(prop.proposal_id);
                    const expanded = Boolean(expandedJsonIds[prop.proposal_id]);
                    return (
                      <article
                        key={prop.proposal_id}
                        className={`vc-item-card ${excluded ? 'vc-item-card--excluded' : ''}`}
                      >
                        <div className="vc-item-card__top">
                          <div className="vc-actions">
                            <span className="vc-badge vc-badge--neutral">{prop.phase}</span>
                            <strong>{prop.action_type}</strong>
                            <StatusBadge status={`risk_${prop.risk_level}`} />
                            <StatusBadge status={prop.decision} />
                          </div>
                          {isStaged && (
                            <label className="vc-check-label">
                              <input
                                type="checkbox"
                                checked={excluded}
                                onChange={() => toggleExclude(prop.proposal_id)}
                              />
                              <span>排除此提案 (exclude)</span>
                            </label>
                          )}
                        </div>

                        <div className="vc-meta-row">
                          <span>提案 ID: <code className="vc-code-inline">{prop.proposal_id}</code></span>
                          <span>目标表: <code className="vc-code-inline">{prop.target_table}</code></span>
                          <span>目标 ID: <code className="vc-code-inline">{prop.target_id || '新建记录'}</code></span>
                        </div>

                        <div>
                          <div className="vc-field-label" style={{ marginBottom: 4 }}>
                            原文证据引证 (evidence_quotes)
                          </div>
                          {Array.isArray(prop.evidence_quotes) && prop.evidence_quotes.length > 0 ? (
                            <ul className="vc-quote-list">
                              {prop.evidence_quotes.map((q, i) => (
                                <li key={i}>{q}</li>
                              ))}
                            </ul>
                          ) : (
                            <div className="vc-muted vc-small">无原文引证</div>
                          )}
                        </div>

                        <div className="vc-actions">
                          <button
                            type="button"
                            className="vc-btn vc-btn--ghost vc-btn--sm"
                            onClick={() => toggleJsonExpand(prop.proposal_id)}
                          >
                            {expanded ? '收起 Before / After 状态对比' : '查看 Before / After 状态对比'}
                          </button>
                        </div>

                        {expanded && (
                          <div className="vc-grid vc-grid--2">
                            <div>
                              <div className="vc-field-label">Before State</div>
                              <pre className="vc-pre">{safeJsonPretty(prop.before_state)}</pre>
                            </div>
                            <div>
                              <div className="vc-field-label">After State</div>
                              <pre className="vc-pre">{safeJsonPretty(prop.after_state)}</pre>
                            </div>
                          </div>
                        )}
                      </article>
                    );
                  })}
                </div>
              )}

              {isStaged && proposals.length > 0 && (
                <div className="vc-actions" style={{ paddingTop: 6, borderTop: '1px solid var(--border)' }}>
                  <button
                    type="button"
                    className="vc-btn vc-btn--primary"
                    onClick={() => openDecideConfirm('accept')}
                  >
                    全部接受 (accept)
                  </button>
                  <button
                    type="button"
                    className="vc-btn vc-btn--secondary"
                    onClick={() => openDecideConfirm('partial_accept')}
                  >
                    部分接受 (排除已选 {excludeIds.length} 条)
                  </button>
                  <button
                    type="button"
                    className="vc-btn vc-btn--danger"
                    onClick={() => openDecideConfirm('reject')}
                  >
                    全部拒绝 (reject)
                  </button>
                </div>
              )}
            </section>
          )}

          {viewTab === 'diff' && (
            <section className="vc-card" role="tabpanel">
              <div className="vc-card__head">
                <h3 className="vc-card__title">Unified Diff 视图</h3>
                <span className="vc-muted vc-small">来源：dream_inspect.unified_diff_md</span>
              </div>
              {renderDiffLines(inspectResult.unified_diff_md || '')}
            </section>
          )}

          {viewTab === 'diary' && (
            <section className="vc-card" role="tabpanel">
              <div className="vc-card__head">
                <h3 className="vc-card__title">梦境叙事日记 (DREAMS.md)</h3>
                <button
                  type="button"
                  className="vc-btn vc-btn--secondary vc-btn--sm"
                  onClick={handleLoadDiaryResource}
                  disabled={diaryResourceLoading}
                >
                  {diaryResourceLoading ? '读取中…' : '通过只读资源 memory://dreams/latest-diary 读取'}
                </button>
              </div>
              <div className="vc-alert vc-alert--warn">
                <div className="vc-alert__title">安全隔离边界：仅限人类管理员审阅</div>
                <div className="vc-alert__body">
                  <code>DREAMS.md</code> 为人类可读反思叙事，严禁注入对话上下文；此外{' '}
                  <code>memory://dreams/latest-diary</code> 资源在服务端固定读取默认租户最新运行。
                </div>
              </div>
              {Boolean(diaryResourceError) && (
                <ErrorNotice error={diaryResourceError} title="读取 latest-diary 资源失败" />
              )}
              <pre className="vc-pre">
                {diaryResourceText ?? (inspectResult.narrative_diary || '本次做梦未生成叙事日记。')}
              </pre>
            </section>
          )}
        </div>
      )}

      <form className="vc-card" onSubmit={openTriggerConfirm}>
        <div className="vc-card__head">
          <h3 className="vc-card__title">异步触发离线做梦任务 (dream_trigger)</h3>
          <StatusBadge status="tool_write" />
        </div>
        <p className="vc-muted vc-small">
          仅向异步队列入队 <code>dream_run</code>，不会在 HTTP 请求内阻塞执行抽取或写入；实际消费需要本机运行 <code>pavo worker</code>。
        </p>

        <div className="vc-form-grid">
          <div className="vc-field">
            <label htmlFor="dream-from" className="vc-field-label">窗口开始时间（可选）</label>
            <input
              id="dream-from"
              type="datetime-local"
              className="vc-input"
              value={triggerFrom}
              onChange={(e) => setTriggerFrom(e.target.value)}
            />
          </div>
          <div className="vc-field">
            <label htmlFor="dream-to" className="vc-field-label">窗口结束时间（可选）</label>
            <input
              id="dream-to"
              type="datetime-local"
              className="vc-input"
              value={triggerTo}
              onChange={(e) => setTriggerTo(e.target.value)}
            />
          </div>
        </div>

        <div className="vc-actions">
          <button type="submit" className="vc-btn vc-btn--secondary">
            审核范围并入队做梦任务
          </button>
        </div>

        {triggerResult && (
          <div className="vc-alert vc-alert--ok">
            <div className="vc-alert__title">做梦任务已入队</div>
            <pre className="vc-pre">{safeJsonPretty(triggerResult)}</pre>
          </div>
        )}
      </form>

      <ContractGapBanner
        title="做梦回滚、历史列表与向量重嵌入限制"
        summary="为防止高风险批处理误操作，回滚与批量重嵌入目前仅在 CLI 暴露；前端绝不自动执行回滚或批量重嵌入。"
        items={DREAM_GAPS}
      />

      <ConfirmDialog
        open={Boolean(confirmState)}
        title={confirmState?.title || ''}
        actionLabel={confirmState?.actionLabel || '确认'}
        impactItems={confirmState?.impactItems || []}
        danger={confirmState?.danger}
        warningText={confirmState?.warningText}
        busy={actionBusy}
        onConfirm={handleConfirmExecute}
        onCancel={() => setConfirmState(null)}
      />
    </div>
  );
};
