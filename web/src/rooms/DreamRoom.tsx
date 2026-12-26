import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { PendingDream } from '../api/maintenance';
import type { VitaCtx } from '../App';
import type { DreamInspectResult, DreamProposalView, DreamRunSummary, Observation } from '../api/types';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { Observations } from '../components/MemoryEvidence';
import { modelLines, planDecision, previewProposal } from '../lib/dreamReview';
import { modesFromOverview } from '../data/model';
import {
  DEFAULT_POLL_MAX_ATTEMPTS,
  decisionBadgeTone,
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
  light: '去重与关联',
  rem: '归纳与核对',
  deep: '记忆整理',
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

export function DreamRoom({ ctx }: { ctx: VitaCtx }) {
  const [dream, setDream] = useState<DreamInspectResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [stage, setStage] = useState<Stage>('all');
  const [view, setView] = useState<'proposals' | 'diff'>('proposals');
  const [queue, setQueue] = useState<PendingDream[] | null>(null);
  const [queueError, setQueueError] = useState(false);
  const [runIdQuery, setRunIdQuery] = useState(() => new URLSearchParams(window.location.hash.split('?')[1]).get('run') ?? '');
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
      let trimmedRunId = targetRunId.trim();
      let pendingIndex: PendingDream[] = [];
      setQueueError(false);
      setQueue(null);
      if (isIncognito) {
        setDream(null);
        setLoading(false);
        return;
      }
      setLoading(true);
      setErr('');
      if (!opts?.preserveNotice) {
        setNotice('');
      }
      try {
        try {
          const pending = await ctx.source.pendingDreams();
          if (reqId !== reqIdRef.current) return;
          pendingIndex = pending;
          setQueue(pending);
          if (!trimmedRunId && pending.length && window.location.hash === '#/dream?pending=1') {
            trimmedRunId = pending[0].dream_run_id;
            setRunIdQuery(trimmedRunId);
          }
        } catch {
          if (reqId !== reqIdRef.current) return;
          setQueueError(true);
        }
        const res = await ctx.source.dream(trimmedRunId, ctx.capabilities.isAdmin);
        if (reqId !== reqIdRef.current) return;
        const indexed = pendingIndex.find(r => r.dream_run_id === (trimmedRunId || res?.run.dream_run_id));
        if (indexed && (res?.run.dream_run_id !== indexed.dream_run_id || res.run.status !== 'staged'
          || summarizeDreamRun(res).pendingCount !== indexed.pending_count)) {
          throw new Error('待审批次发生变化，请刷新后重新核对。');
        }
        const cloned = res ? structuredClone(res) : null;
        if ((opts?.updateLatest ?? !trimmedRunId) && cloned?.run) {
          latestSeenRunRef.current = cloned.run;
        }
        setDream(cloned);
        setExcluded(prev => new Set(cloned?.proposals?.filter(
          p => p.decision === 'pending' && prev.has(p.proposal_id)
        ).map(p => p.proposal_id)));
        setConfirm(null);
        setRawDiary(null);
      } catch (e) {
        if (reqId !== reqIdRef.current) return;
        setDream(null);
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        if (reqId === reqIdRef.current) setLoading(false);
      }
    },
    [cancelPolling, ctx.source, runIdQuery, ctx.capabilities.isAdmin, isIncognito]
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
  }, [ctx.source, ctx.mode, ctx.capabilities.isAdmin, isIncognito]);

  const proposals = useMemo(() => dream?.proposals ?? [], [dream]);
  const overview = useMemo(() => (dream ? summarizeDreamRun(dream) : null), [dream]);
  const filtered = useMemo(
    () => (stage === 'all' ? proposals : proposals.filter((p) => p.phase === stage)),
    [proposals, stage]
  );

  const reviewable = useMemo(() => proposals.filter((p) => p.decision === 'pending'), [proposals]);
  const plan = planDecision(reviewable, excluded);
  const emptyBatch = dream?.run.status === 'staged' && overview?.totalProposals === 0
    && queue?.some(r => r.dream_run_id === dream.run.dream_run_id && r.pending_count === 0);
  const hasModelDrafts = reviewable.some(p => p.action_type === 'upsert_mental_model');
  const entireList = stage === 'all' && view === 'proposals';
  const decisionDetails = confirm && confirm !== 'trigger' ? reviewable.map(p => {
    const item = previewProposal(p);
    const subject = item.title || item.body;
    return `${excluded.has(p.proposal_id) ? '驳回' : '采纳'} · ${item.action}　${subject.slice(0, 60)}${subject.length > 60 ? '…' : ''}`;
  }) : [];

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
        fetchLatest: () => ctx.source.dream('', ctx.capabilities.isAdmin),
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
        const currentRequest = reqIdRef.current;
        void ctx.source.pendingDreams().then(pending => {
          if (currentRequest !== reqIdRef.current) return;
          setQueue(pending);
          setQueueError(false);
        }).catch(() => {
          if (currentRequest === reqIdRef.current) {
            setQueue(null);
            setQueueError(true);
          }
        });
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
        const errHint = outcome.lastError ? `；最近一次查询异常：${outcome.lastError}` : '';
        setNotice(
          `做梦任务（job ${jobId}）已入队，但轮询 ${outcome.attempts} 次后暂未检测到新的梦境运行。可能 Worker 仍在处理、尚未启动，或该时间窗已存在既有记录；旧梦境未被当作本次结果，请稍后点击「刷新」确认${errHint}。`
        );
      }
    },
    [cancelPolling, ctx.source, ctx.capabilities.isAdmin]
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

    if (!dream || (!overview?.canReview && !emptyBatch) || !entireList || kind !== plan.action || busy || loading) return;
    cancelPolling();
    const gen = ++decideGenRef.current;
    const targetRunId = dream.run.dream_run_id;
    setBusy(true);
    try {
      await ctx.source.decideDream(targetRunId, kind, plan.ids);
      if (gen !== decideGenRef.current) return;
      setNotice(
        kind === 'reject'
          ? (emptyBatch ? '空批次已关闭，记忆库未发生修改。' : '已整轮驳回本轮提案，记忆库未发生修改。')
          : kind === 'partial_accept'
            ? `本轮已采纳 ${plan.count} 条，驳回 ${plan.ids.length} 条。`
            : `已采纳本轮全部 ${reviewable.length} 条提案。`
      );
      ctx.reloadCore();
      await load(targetRunId, {
        preserveNotice: true,
        updateLatest: !runIdQuery.trim(),
      });
      if (gen === decideGenRef.current) setConfirm(null);
    } catch (e) {
      if (gen !== decideGenRef.current) return;
      setConfirm(null);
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
          <h1>梦境审阅</h1>
          {dream && overview && (
            <div className="dream-meta">
              <span className={`badge ${runTone}`.trim()}>{formatDreamStatus(dream.run.status)}</span>
              {hasRealTimestamp(dream.run.started_at) && (
                <span>生成 {formatDreamTimestamp(dream.run.started_at)}</span>
              )}
              {hasRealTimestamp(dream.run.decided_at) && (
                <span>裁决 {formatDreamTimestamp(dream.run.decided_at)}</span>
              )}
            </div>
          )}
        </div>
        <div className="dream-actions">
          {dream && overview?.hasAppliedChanges && proposals.some(p => p.action_type === 'upsert_mental_model' && ['accepted', 'auto_applied'].includes(p.decision))
            ? <a className="btn-ghost" href={`#/models?run=${encodeURIComponent(dream.run.dream_run_id)}`}>查看写入结果</a>
            : <a className="btn-ghost" href="#/models">心智模型</a>}
          <button type="button" className="btn-ghost" onClick={() => void load()} disabled={loading || busy}>
            刷新
          </button>
          {ctx.capabilities.isAdmin && !isIncognito && <button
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
            {rawDiary !== null ? '收起日记资源' : '最新日记原文'}
          </button>}
          <button
            type="button"
            className="btn-ink"
            onClick={() => setConfirm('trigger')}
            disabled={busy || isIncognito}
          >
            发起做梦
          </button>
        </div>
      </header>

      {!isIncognito && queueError && <p role="alert" className="err-box">未能读取完整待审列表，刷新后再核对数量。</p>}
      {!isIncognito && queue && (
        <div className="dream-lookup">
          <label htmlFor="pending-dream">待审梦境 · {queue.length} 批</label>
          {queue.length > 0 && <select id="pending-dream" value={queue.some(r => r.dream_run_id === dream?.run.dream_run_id) ? dream?.run.dream_run_id : ''}
            disabled={busy || loading || !!confirm || !!polling}
            onChange={e => {
              setRunIdQuery(e.target.value);
              void load(e.target.value);
            }}>
            <option value="" disabled>选择一批查看</option>
            {queue.map(r => <option key={r.dream_run_id} value={r.dream_run_id}>
              {formatDreamTimestamp(r.started_at)} · {r.pending_count} 条提案 · {r.dream_run_id.slice(-6)}
            </option>)}
          </select>}
        </div>
      )}
      {!isIncognito && <details className="dream-history">
        <summary>查看运行编号与历史梦境</summary>
        {dream && <p>本轮编号 <code>{dream.run.dream_run_id}</code>　整理范围 {formatDreamWindow(dream.run.watermark_from, dream.run.watermark_to)}</p>}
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
            placeholder="输入运行编号，留空查看最新一轮"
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
                if (window.location.hash.includes('?')) window.location.hash = '/dream';
                else void load('');
              }}
            >
              回到最新
            </button>
          )}
        </form>
      </details>}

      {ctx.capabilities.isAdmin && !isIncognito && rawDiary !== null && <pre className="res-inline">{rawDiary}</pre>}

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
          <h3>{isIncognito ? '无痕模式' : err ? '读取失败' : '暂无梦境详情'}</h3>
          <p>
            {isIncognito
              ? '无痕模式下不读取梦境与个人日记。'
              : err ? '请检查连接后刷新。' : '可选择待审批次或查询运行编号。'}
          </p>
        </div>
      ) : (
        <>
          {overview.canReview ? (
            <p className="dream-instructions">
              <strong>待审 {overview.pendingCount} 条</strong>　
              {hasModelDrafts
                ? '心智模型会作为日后回答的参考。请核对要点有没有误解原意、漏掉条件。'
                : '请核对下面的变更是否符合你的意图。'}
              提交时只采纳勾选项，未勾选的会被驳回。
              {overview.autoAppliedCount > 0 && `另有 ${overview.autoAppliedCount} 条已自动应用。`}
              {overview.gatedCount > 0 && `另有 ${overview.gatedCount} 条已拦截，不参与审批。`}
            </p>
          ) : (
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
          )}
          <div className="stage-bar" role="tablist" aria-label="做梦三阶段筛选">
            {(['all', 'light', 'rem', 'deep'] as Stage[]).map((s) => (
              <button
                type="button"
                key={s}
                role="tab"
                aria-selected={stage === s}
                className={stage === s ? 'on' : ''}
                onClick={() => { setStage(s); setView('proposals'); }}
              >
                <span>{STAGE_LABEL[s]}</span>
                <b>{counts[s]}</b>
              </button>
            ))}
          </div>

          <div className="dream-spread">
            <section className="proposals-pane">
              <div className="panel-h">
                <span>{view === 'diff' ? '整轮差异' : `变更提案（${filtered.length}）`}</span>
                <div className="seg">
                  <button type="button" className={view === 'proposals' ? 'on' : ''} onClick={() => setView('proposals')}>
                    提案卡片
                  </button>
                  <button type="button" className={view === 'diff' ? 'on' : ''} onClick={() => { setView('diff'); setStage('all'); }}>
                    原始差异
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
                      rolledBack={dream.run.status === 'rolled_back'}
                      disabled={busy || !!confirm || !!polling}
                      excluded={excluded.has(p.proposal_id)}
                      onToggle={() => toggleExclude(p.proposal_id)}
                    />
                  ))}
                </div>
              )}

              {emptyBatch && entireList && (
                <button type="button" className="btn-ghost" disabled={busy || !!confirm || !!polling}
                  onClick={() => setConfirm(plan.action)}>{plan.label}</button>
              )}
              {overview.canReview && (
                <div className="decision-wrap">
                  <div className="decision-bar">
                    <span aria-live="polite">
                      整轮将采纳 <b>{plan.count}</b> 条，驳回 <b>{plan.ids.length}</b> 条
                    </span>
                    {entireList ? (
                      <div className="decision-btns">
                        <button
                          type="button" className="btn-ghost" disabled={busy || !!confirm || !!polling}
                          onClick={() => setExcluded(new Set(plan.ids.length ? [] : reviewable.map(p => p.proposal_id)))}
                        >
                          {plan.ids.length ? '全选' : '取消全选'}
                        </button>
                        <button
                          type="button" className={plan.count ? 'btn-ink' : 'btn-seal'}
                          onClick={() => setConfirm(plan.action)} disabled={busy || !!confirm || !!polling}
                        >
                          {plan.label}
                        </button>
                      </div>
                    ) : (
                      <button type="button" className="btn-ghost" onClick={() => { setStage('all'); setView('proposals'); }}>
                        返回全部提案核对并提交
                      </button>
                    )}
                  </div>
                </div>
              )}

              <ConfirmDialog
                open={confirm === plan.action && entireList}
                danger={confirm === 'reject'}
                busy={busy}
                title="确认本轮审阅结果"
                summary={plan.summary}
                details={decisionDetails}
                confirmLabel={plan.label}
                onConfirm={() => confirm && confirm !== 'trigger' && void execute(confirm)}
                onCancel={() => setConfirm(null)}
              />
            </section>
            <article className="diary-sheet">
              <header className="diary-head">
                <div>
                  <span className="mono">DREAMS.md</span>
                  <h2>梦境日记</h2>
                </div>
                <span className="human-only-badge">仅供你阅读</span>
              </header>
              {ctx.capabilities.isAdmin && !isIncognito && dream.narrative_diary ? (
                <DiaryBlocks text={dream.narrative_diary} />
              ) : (
                <p className="small">{ctx.capabilities.isAdmin ? '本次做梦未生成叙事日记。' : '仅管理员可阅读日记，审核提案无需日记。'}</p>
              )}
            </article>
          </div>
        </>
      )}
    </div>
  );
}

function ProposalCard(props: {
  p: DreamProposalView;
  canReview: boolean;
  rolledBack: boolean;
  disabled: boolean;
  excluded: boolean;
  onToggle: () => void;
}) {
  const { p, canReview, excluded, onToggle } = props;
  const isGated = p.decision === 'gated';
  const item = previewProposal(p);
  const pending = canReview && p.decision === 'pending';
  const applied = !props.rolledBack && (p.decision === 'accepted' || p.decision === 'auto_applied');
  const [showRaw, setShowRaw] = useState(false);
  const evidence = p.phase === 'rem' ? p.after_state as { patterns?: Observation[]; timeline?: Observation[] } | null : null;
  const patterns = [evidence?.timeline, evidence?.patterns].flatMap(group => Array.isArray(group) ? group : []);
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
          <b>{item.action}</b>
          {item.scope && <span>{item.scope}</span>}
          {isHighRiskLevel(p.risk_level) && <span className="risk r-high">{formatDreamRisk(p.risk_level)}</span>}
        </div>
        {isGated ? (
          <span className="gated-stamp">门控拦截 · 未通过</span>
        ) : pending ? (
          <button type="button" aria-pressed={!excluded} disabled={props.disabled} aria-label={`采纳${item.action} ${item.title || item.body.slice(0, 32)}`} className={`pick-btn ${excluded ? 'off' : 'on'}`} onClick={onToggle}>
            {excluded ? '将驳回' : '✓ 已勾选'}
          </button>
        ) : (
          <span className={`badge ${decisionTone}`.trim()}>{props.rolledBack && p.decision === 'accepted' ? '已回滚' : formatDreamDecision(p.decision)}</span>
        )}
      </header>

      {item.sources.length > 0 && <p className={item.sources.length > 1 ? 'model-warning' : 'small'}>
        对话来源 · {item.sources.join('、')}{item.sources.length > 1 && '　涉及不同对话，请分开判断各自的语境。'}
      </p>}
      <div className="pc-preview">
        <p className="pc-effect">
          {pending ? (item.isModel ? '采纳后写入' : '采纳后') : applied ? '已采纳内容' : '提案内容'}
          {item.effect && ' · ' + item.effect}
        </p>
        {item.title && <h3>{item.title}</h3>}
        {item.body && item.isModel ? modelLines(item.body, item.title).map(({ heading, content }, index) =>
          heading ? <h4 key={index}>{content}</h4> : <p key={index}>{content}</p>
        ) : <p>{item.body || '缺少可预览的正文，请先核对技术详情。'}</p>}
      </div>
      <div className="pc-sources">
        {item.previous && (
          <details>
            <summary>原版本{item.previousTitle && item.previousTitle !== item.title && ' · ' + item.previousTitle}</summary>
            <p>{item.previous}</p>
          </details>
        )}
        {(item.quotes.length > 0 || showPatterns) && (
          <details>
            <summary>查看依据{item.quotes.length > 0 && `（${item.quotes.length} 条引文）`}</summary>
            {item.quoteDetails.map((q, i) => <blockquote key={i}>{q}</blockquote>)}
            {showPatterns && <Observations items={patterns} />}
          </details>
        )}
        <details onToggle={event => setShowRaw(event.currentTarget.open)}>
          <summary>技术详情</summary>
          {showRaw && <>
            <p>{formatEvidenceLabel(summarizeProposalEvidence(p))}</p>
            <pre>{JSON.stringify(p, null, 2)}</pre>
          </>}
        </details>
      </div>
    </article>
  );
}
