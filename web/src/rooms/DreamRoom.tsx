import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { VitaCtx } from '../App';
import type { DreamInspectResult, DreamProposalView, DreamRunSummary, Observation } from '../api/types';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { Observations } from '../components/MemoryEvidence';
import { modesFromOverview } from '../data/model';
import { SPECIMEN_DREAM } from '../data/specimen';
import {
  DEFAULT_POLL_MAX_ATTEMPTS,
  decisionBadgeTone,
  formatDreamAction,
  formatDreamDecision,
  formatDreamRisk,
  formatDreamStatus,
  formatDreamTimestamp,
  formatDreamWindow,
  formatEvidenceLabel,
  hasRealTimestamp,
  isHighRiskLevel,
  pollForTriggeredDream,
  statusBadgeTone,
  summarizeDreamRun,
  summarizeProposalEvidence,
  validateDreamWindowInputs,
} from '../lib/dreamRoom';

type Stage = 'all' | 'light' | 'rem' | 'deep';
type ActionKind = 'accept' | 'partial_accept' | 'reject' | 'trigger';

interface PollingState {
  jobId: string;
  attempt: number;
  maxAttempts: number;
  phase: 'waiting' | 'running';
}

const STAGE_LABEL: Record<Stage, string> = {
  all: '全部阶段',
  light: 'Light · 扫描与去重',
  rem: 'REM · 聚类蒸馏 + 原文核验',
  deep: 'Deep · 污点/OpenClaw 门控 · 遗忘',
};

function renderInlineBold(line: string) {
  const parts = line.split(/(\*\*[^*]+\*\*)/g);
  return parts.map((p, idx) =>
    p.startsWith('**') && p.endsWith('**') ? (
      <strong key={idx}>{p.slice(2, -2)}</strong>
    ) : (
      <Fragment key={idx}>{p}</Fragment>
    )
  );
}

function DiaryBlocks({ text }: { text: string }) {
  const blocks = text.split(/\n{2,}/).map((b) => b.trim()).filter(Boolean);
  return (
    <div className="diary-body">
      {blocks.map((block, idx) => {
        if (block.startsWith('# ')) return <h3 key={idx}>{block.slice(2)}</h3>;
        if (block.startsWith('## ')) return <h4 key={idx}>{block.slice(3)}</h4>;
        if (block.startsWith('> ')) return <p key={idx}>{renderInlineBold(block.slice(2))}</p>;
        return <p key={idx}>{renderInlineBold(block)}</p>;
      })}
    </div>
  );
}

function stateEntries(val: unknown): Array<[string, string]> {
  if (!val || typeof val !== 'object') return [];
  return Object.entries(val as Record<string, unknown>).map(([k, v]) => [
    k,
    typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean' ? String(v) : JSON.stringify(v),
  ]);
}

export function DreamRoom({ ctx }: { ctx: VitaCtx }) {
  const [dream, setDream] = useState<DreamInspectResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [stage, setStage] = useState<Stage>('all');
  const [view, setView] = useState<'proposals' | 'diff'>('proposals');
  const [runIdQuery, setRunIdQuery] = useState('');
  const [winFrom, setWinFrom] = useState('');
  const [winTo, setWinTo] = useState('');
  const [rawDiary, setRawDiary] = useState<string | null>(null);
  const [excluded, setExcluded] = useState<Set<string>>(() => new Set());
  const [confirm, setConfirm] = useState<ActionKind | null>(null);
  const [busy, setBusy] = useState(false);
  const [polling, setPolling] = useState<PollingState | null>(null);
  const [notice, setNotice] = useState('');
  const [err, setErr] = useState('');

  const reqIdRef = useRef(0);
  const triggerGenRef = useRef(0);
  const decideGenRef = useRef(0);
  const diaryReqIdRef = useRef(0);
  const pollAbortRef = useRef<AbortController | null>(null);
  const latestSeenRunRef = useRef<DreamRunSummary | null>(null);

  const activeModeFace = useMemo(
    () => modesFromOverview(ctx.personaOverview).find((face) => face.id === ctx.mode),
    [ctx.personaOverview, ctx.mode]
  );
  const isIncognito = activeModeFace?.isolation === 'incognito' || ctx.mode === 'incognito';
  const isWorkRestricted = activeModeFace?.isolation === 'work_isolated' || ctx.mode.startsWith('work');

  const cancelPolling = useCallback(() => {
    if (pollAbortRef.current) {
      pollAbortRef.current.abort();
      pollAbortRef.current = null;
    }
    setPolling(null);
  }, []);

  const load = useCallback(
    async (targetRunId = runIdQuery, opts?: { preserveNotice?: boolean; updateLatest?: boolean }) => {
      cancelPolling();
      const reqId = ++reqIdRef.current;
      diaryReqIdRef.current += 1;
      const trimmedRunId = targetRunId.trim();
      setLoading(true);
      setErr('');
      if (!opts?.preserveNotice) {
        setNotice('');
      }
      try {
        const res = await ctx.source.dream(trimmedRunId);
        if (reqId !== reqIdRef.current) return;
        const cloned = res ? structuredClone(res) : null;
        if ((opts?.updateLatest ?? !trimmedRunId) && cloned?.run) {
          latestSeenRunRef.current = cloned.run;
        }
        setDream(cloned);
        setExcluded(new Set());
        setConfirm(null);
        setRawDiary(null);
      } catch (e) {
        if (reqId !== reqIdRef.current) return;
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        if (reqId === reqIdRef.current) setLoading(false);
      }
    },
    [cancelPolling, ctx.source, runIdQuery]
  );

  useEffect(() => {
    latestSeenRunRef.current = null;
    setRawDiary(null);
    setNotice('');
    setErr('');
    setConfirm(null);
    void load(runIdQuery);
    return () => {
      cancelPolling();
      reqIdRef.current += 1;
      triggerGenRef.current += 1;
      decideGenRef.current += 1;
      diaryReqIdRef.current += 1;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ctx.source, ctx.mode]);

  const proposals = useMemo(() => dream?.proposals ?? [], [dream]);
  const overview = useMemo(() => (dream ? summarizeDreamRun(dream) : null), [dream]);
  const filtered = useMemo(
    () => (stage === 'all' ? proposals : proposals.filter((p) => p.phase === stage)),
    [proposals, stage]
  );

  const reviewable = useMemo(() => proposals.filter((p) => p.decision === 'pending'), [proposals]);
  const gatedCount = overview?.gatedCount ?? 0;
  const approvedCount = reviewable.filter((p) => !excluded.has(p.proposal_id)).length;
  const excludedCount = reviewable.filter((p) => excluded.has(p.proposal_id)).length;

  const toggleExclude = (id: string) => {
    setExcluded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const startTriggerPolling = useCallback(
    async (
      jobId: string,
      gen: number,
      expectation: {
        triggeredAtMs: number;
        baselineRunId: string | null;
        baselineStartedAtMs: number | null;
        requestedFromMs: number | null;
        requestedToMs: number | null;
      }
    ) => {
      cancelPolling();
      const controller = new AbortController();
      pollAbortRef.current = controller;
      setPolling({ jobId, attempt: 0, maxAttempts: DEFAULT_POLL_MAX_ATTEMPTS, phase: 'waiting' });

      const outcome = await pollForTriggeredDream({
        fetchLatest: () => ctx.source.dream(''),
        expectation,
        signal: controller.signal,
        onProgress: (progress) => {
          if (controller.signal.aborted || gen !== triggerGenRef.current) return;
          setPolling({
            jobId,
            attempt: progress.attempt,
            maxAttempts: progress.maxAttempts,
            phase: progress.phase,
          });
          if (progress.phase === 'running' && progress.result) {
            reqIdRef.current += 1;
            const cloned = structuredClone(progress.result);
            latestSeenRunRef.current = cloned.run;
            setDream(cloned);
            setLoading(false);
            setNotice(`已检测到新梦境 ${cloned.run.dream_run_id} 正在后台整理中（job ${jobId}），尚未修改记忆库…`);
          }
        },
      });

      if (controller.signal.aborted || gen !== triggerGenRef.current) return;
      if (pollAbortRef.current === controller) {
        pollAbortRef.current = null;
      }
      setPolling(null);

      if (outcome.status === 'ready') {
        reqIdRef.current += 1;
        diaryReqIdRef.current += 1;
        const next = structuredClone(outcome.result);
        latestSeenRunRef.current = next.run;
        setDream(next);
        setLoading(false);
        setExcluded(new Set());
        setConfirm(null);
        setRawDiary(null);
        const summary = summarizeDreamRun(next);
        if (summary.totalProposals === 0) {
          setNotice(`新梦境 ${next.run.dream_run_id} 已整理完成（job ${jobId}）：共 0 条提案，记忆库未发生任何修改。`);
        } else if (summary.canReview) {
          setNotice(
            `新梦境 ${next.run.dream_run_id} 已整理完成（job ${jobId}）：共 ${summary.totalProposals} 条提案（待审 ${summary.pendingCount} 条 · 证据 ${summary.totalEvidenceCount} 条），尚未写入记忆库，请审阅后决定。`
          );
        } else {
          setNotice(`新梦境 ${next.run.dream_run_id} 已同步（job ${jobId}）：${summary.modificationHeadline}。`);
        }
        return;
      }

      if (outcome.status === 'running_timeout') {
        reqIdRef.current += 1;
        const next = structuredClone(outcome.result);
        latestSeenRunRef.current = next.run;
        setDream(next);
        setLoading(false);
        setNotice(
          `新梦境 ${next.run.dream_run_id}（job ${jobId}）仍在后台整理中，已达自动轮询上限（${outcome.attempts} 次）。记忆库尚未修改，请稍后点击「刷新」查看。`
        );
        return;
      }

      if (outcome.status === 'timeout') {
        const modeHint = isWorkRestricted ? '（当前处于工作模式，dream_inspect 可能受 MemDrift 限制）' : '';
        const errHint = outcome.lastError ? `；最近一次查询异常：${outcome.lastError}` : '';
        setNotice(
          `做梦任务（job ${jobId}）已入队，但轮询 ${outcome.attempts} 次后暂未检测到新的梦境运行${modeHint}。可能 Worker 仍在处理、尚未启动，或该时间窗已存在既有记录；旧梦境未被当作本次结果，请稍后点击「刷新」确认${errHint}。`
        );
      }
    },
    [cancelPolling, ctx.source, isWorkRestricted]
  );

  const execute = async (kind: ActionKind) => {
    setErr('');
    setNotice('');

    if (kind === 'trigger') {
      const validation = validateDreamWindowInputs(winFrom, winTo);
      if (!validation.ok) {
        setErr(validation.error);
        return;
      }
      cancelPolling();
      const gen = ++triggerGenRef.current;
      const triggeredAtMs = Date.now();
      const baselineRun = runIdQuery.trim() === '' ? (dream?.run ?? latestSeenRunRef.current) : latestSeenRunRef.current;
      const baselineRunId = baselineRun?.dream_run_id ?? null;
      const baselineStartedAtMs =
        baselineRun && hasRealTimestamp(baselineRun.started_at) ? Date.parse(baselineRun.started_at) : null;

      setBusy(true);
      try {
        const jobId = await ctx.source.triggerDream(validation.from, validation.to);
        if (gen !== triggerGenRef.current) return;
        setConfirm(null);
        if (ctx.source.kind === 'specimen') {
          setNotice(
            `样本演示：已模拟入队做梦任务（job ${jobId}）。样本模式无后台 Worker，不会生成新的运行记录，当前记忆库未发生修改。`
          );
          return;
        }
        // Invalidate any in-flight initial load so an old dream cannot clobber post-trigger polling.
        reqIdRef.current += 1;
        setRunIdQuery('');
        setNotice(
          `已入队做梦任务（job ${jobId}），正在自动轮询等待新梦境生成（不会将旧梦境误报为本次结果）…`
        );
        void startTriggerPolling(jobId, gen, {
          triggeredAtMs,
          baselineRunId,
          baselineStartedAtMs,
          requestedFromMs: validation.fromMs,
          requestedToMs: validation.toMs,
        });
      } catch (e) {
        if (gen !== triggerGenRef.current) return;
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        if (gen === triggerGenRef.current) setBusy(false);
      }
      return;
    }

    if (!dream || !overview?.canReview) return;
    cancelPolling();
    const gen = ++decideGenRef.current;
    const targetRunId = dream.run.dream_run_id;
    const excludeList = Array.from(excluded);
    setBusy(true);
    try {
      await ctx.source.decideDream(targetRunId, kind, excludeList);
      if (gen !== decideGenRef.current) return;
      if (ctx.source.kind === 'specimen') {
        const nextStatus = kind === 'accept' ? 'applied' : kind === 'partial_accept' ? 'partial_applied' : 'discarded';
        const decidedAt = new Date().toISOString();
        setDream((prev) => {
          if (!prev) return null;
          const next: DreamInspectResult = {
            ...prev,
            run: {
              ...prev.run,
              status: nextStatus,
              decided_at: decidedAt,
            },
            proposals: (prev.proposals ?? []).map((p) => {
              if (p.decision !== 'pending') return p;
              if (kind === 'reject') return { ...p, decision: 'rejected' };
              if (kind === 'partial_accept' && excluded.has(p.proposal_id)) return { ...p, decision: 'rejected' };
              return { ...p, decision: 'accepted' };
            }),
          };
          if (!runIdQuery.trim()) {
            latestSeenRunRef.current = next.run;
          }
          return next;
        });
        setNotice(
          kind === 'reject'
            ? '样本演示：已整轮驳回本轮提案，记忆库未发生修改。'
            : kind === 'partial_accept'
              ? `样本演示：已部分批准（应用 ${approvedCount} 条，排除 ${excludedCount} 条），页面状态已更新。`
              : `样本演示：已全部批准 ${reviewable.length} 条待审提案，页面状态已更新。`
        );
      } else {
        setNotice(
          kind === 'reject'
            ? '已整轮驳回本轮提案，记忆库未发生修改。'
            : kind === 'partial_accept'
              ? `已提交部分批准决策（应用 ${approvedCount} 条，排除 ${excludedCount} 条），单事务落库生效。`
              : `已提交全部批准决策（应用 ${reviewable.length} 条待审提案），单事务落库生效。`
        );
        await load(runIdQuery.trim() || targetRunId, {
          preserveNotice: true,
          updateLatest: !runIdQuery.trim(),
        });
      }
      if (gen === decideGenRef.current) setConfirm(null);
    } catch (e) {
      if (gen !== decideGenRef.current) return;
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      if (gen === decideGenRef.current) setBusy(false);
    }
  };

  const counts = {
    all: proposals.length,
    light: proposals.filter((p) => p.phase === 'light').length,
    rem: proposals.filter((p) => p.phase === 'rem').length,
    deep: proposals.filter((p) => p.phase === 'deep').length,
  };

  const runTone = dream ? statusBadgeTone(dream.run.status) : '';

  return (
    <div className="dream-room">
      <header className="dream-head">
        <div>
          <div className="eyebrow">夜间整理 · Light → REM → Deep · 离线只读 Diff 审阅</div>
          <h1>今夜的梦，醒来之后由你拍板</h1>
          {dream && overview && (
            <div className="dream-meta">
              <span className={`badge ${runTone}`.trim()}>{formatDreamStatus(dream.run.status)}</span>
              <code>{dream.run.dream_run_id}</code>
              <span>窗口 {formatDreamWindow(dream.run.watermark_from, dream.run.watermark_to)}</span>
              {hasRealTimestamp(dream.run.started_at) && (
                <span>生成 {formatDreamTimestamp(dream.run.started_at)}</span>
              )}
              {hasRealTimestamp(dream.run.decided_at) && (
                <span>裁决 {formatDreamTimestamp(dream.run.decided_at)}</span>
              )}
              <span className="chip">
                待审 {overview.pendingCount}/{overview.totalProposals}
              </span>
              <span className="chip">证据 {overview.totalEvidenceCount} 条</span>
            </div>
          )}
        </div>
        <div className="dream-actions">
          {ctx.source.kind === 'specimen' && dream && !overview?.isReviewableStatus && (
            <button
              type="button"
              className="btn-ghost"
              onClick={() => {
                const reset = structuredClone(SPECIMEN_DREAM);
                latestSeenRunRef.current = reset.run;
                setDream(reset);
                setExcluded(new Set());
                setConfirm(null);
                setNotice('');
                setErr('');
              }}
            >
              重置样本梦境
            </button>
          )}
          <button type="button" className="btn-ghost" onClick={() => void load()} disabled={loading}>
            刷新
          </button>
          <button
            type="button"
            className="btn-ghost"
            onClick={async () => {
              if (rawDiary !== null) {
                diaryReqIdRef.current += 1;
                setRawDiary(null);
                return;
              }
              const diaryReqId = ++diaryReqIdRef.current;
              setErr('');
              try {
                const r = await ctx.source.readResource('memory://dreams/latest-diary');
                if (diaryReqId !== diaryReqIdRef.current) return;
                setRawDiary(r.text);
              } catch (e) {
                if (diaryReqId !== diaryReqIdRef.current) return;
                setErr(e instanceof Error ? e.message : String(e));
              }
            }}
          >
            {rawDiary !== null ? '收起日记资源' : 'latest-diary 资源'}
          </button>
          <button
            type="button"
            className="btn-ink"
            onClick={() => setConfirm('trigger')}
            disabled={busy || isIncognito}
          >
            入队一次做梦
          </button>
        </div>
      </header>

      <form
        className="dream-lookup"
        onSubmit={(e) => {
          e.preventDefault();
          void load(runIdQuery);
        }}
      >
        <input
          value={runIdQuery}
          onChange={(e) => setRunIdQuery(e.target.value)}
          placeholder="按 dream_run_id 检索历史做梦运行（留空即取最新）"
          aria-label="按 dream_run_id 检索"
        />
        <button type="submit" className="btn-ghost" disabled={loading}>
          查询运行
        </button>
        {runIdQuery && (
          <button
            type="button"
            className="link"
            onClick={() => {
              setRunIdQuery('');
              void load('');
            }}
          >
            回到最新
          </button>
        )}
      </form>

      {rawDiary !== null && <pre className="res-inline">{rawDiary}</pre>}

      {confirm === 'trigger' && (
        <div className="confirm-strip">
          <div className="trigger-opts">
            <span>将向 PostgreSQL <code>memory_jobs</code> 队列推入一次异步做梦任务（可选指定 RFC3339 时间窗）。</span>
            <div className="form-row-2">
              <input value={winFrom} onChange={(e) => setWinFrom(e.target.value)} placeholder="from (RFC3339，可选)" />
              <input value={winTo} onChange={(e) => setWinTo(e.target.value)} placeholder="to (RFC3339，可选)" />
            </div>
          </div>
          <div>
            <button type="button" className="btn-ghost" onClick={() => setConfirm(null)}>取消</button>
            <button type="button" className="btn-ink" onClick={() => void execute('trigger')} disabled={busy}>确认入队</button>
          </div>
        </div>
      )}

      {polling && (
        <div className="confirm-strip" role="status" aria-live="polite">
          <div>
            <span>
              正在等待新梦境（job <code>{polling.jobId}</code> · 第 {Math.max(1, polling.attempt)}/{polling.maxAttempts}{' '}
              次轮询{polling.phase === 'running' ? ' · 后台整理中' : ''}）
            </span>
          </div>
          <div>
            <button
              type="button"
              className="btn-ghost"
              onClick={() => {
                cancelPolling();
                setNotice(`已停止自动等待（job ${polling.jobId}）。可稍后点击「刷新」查看最新状态。`);
              }}
            >
              停止等待
            </button>
          </div>
        </div>
      )}

      {notice && <div className="notice-box">{notice}</div>}
      {err && <div className="err-box">{err}</div>}

      {loading ? (
        <div className="dream-empty">正在读取梦境档案…</div>
      ) : !dream || !overview ? (
        <div className="dream-empty">
          <h3>此刻没有待审的梦</h3>
          <p>
            {isWorkRestricted || isIncognito
              ? '当前处于工作 / 无痕模式，dream_inspect 与个人日记被 MemDrift 边界自动屏蔽。'
              : '还没有生成做梦运行记录，或数据库尚处于初始状态（记忆库未发生做梦修改）。你可以点右上角「入队一次做梦」手动触发。'}
          </p>
        </div>
      ) : (
        <>
          <div className="panel" role="status">
            <div className="dream-meta">
              <span
                className={
                  overview.modificationTone === 'applied'
                    ? 'badge ok'
                    : overview.modificationTone === 'rolled_back'
                      ? 'badge red'
                      : 'badge'
                }
              >
                {overview.hasAppliedChanges ? '记忆库已修改' : '记忆库未修改'}
              </span>
              <strong>{overview.modificationHeadline}</strong>
              <span className="small">{overview.modificationDetail}</span>
            </div>
          </div>

          <div className="stage-bar" role="tablist" aria-label="做梦三阶段筛选">
            {(['all', 'light', 'rem', 'deep'] as Stage[]).map((s) => (
              <button
                type="button"
                key={s}
                role="tab"
                aria-selected={stage === s}
                className={stage === s ? 'on' : ''}
                onClick={() => setStage(s)}
              >
                <span>{STAGE_LABEL[s]}</span>
                <b>{counts[s]}</b>
              </button>
            ))}
          </div>

          <div className="dream-spread">
            <article className="diary-sheet">
              <header className="diary-head">
                <div>
                  <span className="mono">DREAMS.md</span>
                  <h2>梦境日记</h2>
                </div>
                <span className="human-only-badge">仅限人类阅读 · 严禁注入 LLM</span>
              </header>
              {dream.narrative_diary ? (
                <DiaryBlocks text={dream.narrative_diary} />
              ) : (
                <p className="small">本次做梦未生成叙事日记。</p>
              )}
              <footer className="diary-foot">
                Deep 阶段结构性剔除 <code>external_untrusted</code> 与 <code>system_runtime</code> 污点记忆；OpenClaw 六维门控默认要求综合分 ≥ 0.78、召回 ≥ 3 次、独立查询 ≥ 2 次。
              </footer>
            </article>

            <section className="proposals-pane">
              <div className="panel-h">
                <span>
                  待审提案 · dream_proposals ({filtered.length}
                  {stage !== 'all' ? ` / 共 ${proposals.length}` : ''} · 待审 {overview.pendingCount} · 证据{' '}
                  {overview.totalEvidenceCount})
                </span>
                <div className="seg">
                  <button type="button" className={view === 'proposals' ? 'on' : ''} onClick={() => setView('proposals')}>
                    提案卡片
                  </button>
                  <button type="button" className={view === 'diff' ? 'on' : ''} onClick={() => setView('diff')}>
                    Unified Diff
                  </button>
                </div>
              </div>

              {view === 'diff' ? (
                (dream.unified_diff_md || '').trim() ? (
                  <pre className="diff-view">
                    {(dream.unified_diff_md || '').split('\n').map((line, i) => {
                      const cls = line.startsWith('+') && !line.startsWith('+++')
                        ? 'diff-add'
                        : line.startsWith('-') && !line.startsWith('---')
                          ? 'diff-del'
                          : line.startsWith('@@')
                            ? 'diff-hunk'
                            : '';
                      return (
                        <div key={i} className={cls}>
                          {line || ' '}
                        </div>
                      );
                    })}
                  </pre>
                ) : (
                  <div className="dream-empty">
                    <h3>本轮无 Unified Diff 差异</h3>
                    <p>
                      当前做梦运行共 {proposals.length} 条提案，未生成变更差异；记忆库
                      {overview.hasAppliedChanges ? '仅应用了已批准条目' : '未发生任何修改'}。
                    </p>
                  </div>
                )
              ) : proposals.length === 0 ? (
                <div className="dream-empty">
                  <h3>本轮未生成任何变更提案（0 条）</h3>
                  <p>
                    Light / REM / Deep 三阶段已完成离线检查，当前时间窗内未发现需要去重、蒸馏、晋升或降级的记忆条目，记忆库未发生任何修改。
                  </p>
                </div>
              ) : filtered.length === 0 ? (
                <div className="empty-note">
                  <p>当前阶段（{STAGE_LABEL[stage]}）暂无提案，本轮其他阶段共有 {proposals.length} 条提案。</p>
                  <button type="button" className="link" onClick={() => setStage('all')}>
                    查看全部阶段
                  </button>
                </div>
              ) : (
                <div className="proposal-list">
                  {filtered.map((p) => (
                    <ProposalCard
                      key={p.proposal_id}
                      p={p}
                      canReview={overview.canReview}
                      excluded={excluded.has(p.proposal_id)}
                      onToggle={() => toggleExclude(p.proposal_id)}
                    />
                  ))}
                </div>
              )}

              {overview.isReviewableStatus && (
                <div className="decision-wrap">
                  {overview.canReview ? (
                    <div className="decision-bar">
                      <span className="mono">
                        待审 <b>{overview.pendingCount}</b> · 批准 <b>{approvedCount}</b> · 排除 <b>{excludedCount}</b>
                        {gatedCount > 0 && (
                          <>
                            {' '}
                            · 门控拦截 <b>{gatedCount}</b>
                          </>
                        )}
                      </span>
                      <div className="decision-btns">
                        <button type="button" className="btn-ghost" onClick={() => setConfirm('reject')} disabled={busy}>
                          整轮驳回
                        </button>
                        <button
                          type="button"
                          className="btn-ghost"
                          onClick={() => setConfirm('partial_accept')}
                          disabled={busy || excludedCount === 0 || approvedCount === 0}
                          title={
                            excludedCount === 0
                              ? '先在上方排除至少 1 条提案以启用部分批准'
                              : approvedCount === 0
                                ? '所有待审提案均已排除，请至少保留 1 条或直接点「整轮驳回」'
                                : undefined
                          }
                        >
                          部分批准
                        </button>
                        <button type="button" className="btn-ink" onClick={() => setConfirm('accept')} disabled={busy}>
                          全部批准
                        </button>
                      </div>
                    </div>
                  ) : (
                    <div className="decision-bar">
                      <span className="mono">
                        待审 <b>0</b> · 本轮无可审阅提案，无需审批，记忆库未发生修改。
                      </span>
                    </div>
                  )}
                </div>
              )}

              <ConfirmDialog
                open={Boolean(confirm && confirm !== 'trigger')}
                danger={confirm === 'reject'}
                busy={busy}
                title={
                  confirm === 'accept'
                    ? '确认全部批准做梦提案'
                    : confirm === 'partial_accept'
                      ? '确认部分批准做梦提案'
                      : '确认驳回本轮做梦提案'
                }
                summary={
                  confirm === 'accept'
                    ? `将批准全部 ${reviewable.length} 条待审提案${gatedCount > 0 ? `（门控拦截的 ${gatedCount} 条不会晋升）` : ''}。`
                    : confirm === 'partial_accept'
                      ? `将批准 ${approvedCount} 条，排除 ${excludedCount} 条。`
                      : '将驳回本轮全部待审提案，记忆库保持原样。'
                }
                details={
                  ctx.source.kind === 'live'
                    ? ['需人类管理员权限 PAVO_ADMIN_API_KEY。', '若需回滚可执行 pavo dream rollback <dream-run-id>。']
                    : undefined
                }
                confirmLabel="确认执行"
                onConfirm={() => confirm && confirm !== 'trigger' && void execute(confirm)}
                onCancel={() => setConfirm(null)}
              />
            </section>
          </div>
        </>
      )}
    </div>
  );
}

function ProposalCard(props: {
  p: DreamProposalView;
  canReview: boolean;
  excluded: boolean;
  onToggle: () => void;
}) {
  const { p, canReview, excluded, onToggle } = props;
  const isGated = p.decision === 'gated';
  const before = stateEntries(p.before_state);
  const after = stateEntries(p.after_state);
  const evidence = summarizeProposalEvidence(p);
  const patterns = p.phase === 'rem' ? (p.after_state as { patterns?: Observation[] } | null)?.patterns : undefined;
  const showPatterns =
    Array.isArray(patterns) &&
    patterns.length > 0 &&
    patterns.every(
      (item) =>
        typeof item?.summary === 'string' &&
        typeof item.scope_domain === 'string' &&
        Array.isArray(item.evidence_ids) &&
        item.evidence_ids.every((id) => typeof id === 'string')
    );

  const decisionTone = decisionBadgeTone(p.decision);

  return (
    <article className={`proposal-card ${isGated ? 'gated' : ''} ${excluded ? 'excluded' : ''}`}>
      <header className="pc-head">
        <div className="pc-tags">
          <span className={`phase-pill p-${p.phase}`}>{p.phase.toUpperCase()}</span>
          <b>{formatDreamAction(p.action_type)}</b>
          <code>{p.target_table}</code>
          <span className={`risk ${isHighRiskLevel(p.risk_level) ? 'r-high' : `r-${p.risk_level}`}`}>
            {formatDreamRisk(p.risk_level)}
          </span>
          <span className="chip mute">{formatEvidenceLabel(evidence)}</span>
          {canReview && p.decision === 'pending' && <span className="badge">待审阅</span>}
        </div>
        {isGated ? (
          <span className="gated-stamp">门控拦截 · 未通过</span>
        ) : canReview && p.decision === 'pending' ? (
          <button type="button" className={`pick-btn ${excluded ? 'off' : 'on'}`} onClick={onToggle}>
            {excluded ? '✕ 本轮排除' : '✓ 纳入批准'}
          </button>
        ) : (
          <span className={`badge ${decisionTone}`.trim()}>{formatDreamDecision(p.decision)}</span>
        )}
      </header>

      <div className="pc-diff">
        {before.map(([k, v]) => (
          <div key={`b-${k}`} className="pc-kv del">
            <span>− {k}</span>
            <p>{v}</p>
          </div>
        ))}
        {after
          .filter(([key]) => !showPatterns || key !== 'patterns')
          .map(([k, v]) => (
            <div key={`a-${k}`} className="pc-kv add">
              <span>+ {k}</span>
              <p>{v}</p>
            </div>
          ))}
      </div>

      {showPatterns && <Observations items={patterns} />}
      {(() => {
        const quotes = (p.evidence_quotes ?? []).filter((q) => typeof q === 'string' && q.trim().length > 0);
        return quotes.length > 0 ? (
          <div className="pc-quotes">
            {quotes.map((q, i) => (
              <span key={i}>「{q}」</span>
            ))}
          </div>
        ) : null;
      })()}
    </article>
  );
}
