import { describe, expect, it, vi } from 'vitest';
import type { DreamInspectResult, DreamProposalView } from '../api/types';
import {
  classifyPolledDreamRun,
  formatDreamAction,
  formatDreamDecision,
  formatDreamRisk,
  formatDreamStatus,
  formatDreamTimestamp,
  formatDreamWindow,
  formatEvidenceLabel,
  hasRealTimestamp,
  isHighRiskLevel,
  isReviewableRunStatus,
  parseRfc3339Ms,
  pollForTriggeredDream,
  sleepWithAbort,
  summarizeDreamRun,
  summarizeProposalEvidence,
  validateDreamWindowInputs,
} from './dreamRoom';

function makeDream(overrides: {
  run?: Partial<DreamInspectResult['run']>;
  proposals?: DreamProposalView[] | null;
  unified_diff_md?: string;
  narrative_diary?: string;
} = {}): DreamInspectResult {
  return {
    run: {
      dream_run_id: 'run-default',
      tenant_id: 'default',
      watermark_from: '2026-12-12T03:17:00Z',
      watermark_to: '2026-12-13T03:45:00Z',
      status: 'staged',
      started_at: '2026-12-13T03:46:00Z',
      ...overrides.run,
    },
    narrative_diary: overrides.narrative_diary ?? '# DREAMS.md',
    unified_diff_md: overrides.unified_diff_md ?? '',
    proposals: overrides.proposals === undefined ? [] : overrides.proposals,
  };
}

function makeProposal(overrides: Partial<DreamProposalView> = {}): DreamProposalView {
  return {
    proposal_id: 'p-1',
    phase: 'rem',
    action_type: 'upsert_mental_model',
    risk_level: 'high_review',
    target_table: 'mental_models',
    after_state: {},
    evidence_quotes: [],
    decision: 'pending',
    ...overrides,
  };
}

describe('dreamRoom status, action, risk, and decision mappings', () => {
  it('maps all real backend statuses and specimen statuses accurately', () => {
    expect(formatDreamStatus('running')).toBe('整理中');
    expect(formatDreamStatus('staged')).toBe('等待审阅');
    expect(formatDreamStatus('applied')).toBe('已全部批准');
    expect(formatDreamStatus('partial_applied')).toBe('已部分批准');
    expect(formatDreamStatus('discarded')).toBe('已驳回');
    expect(formatDreamStatus('rolled_back')).toBe('已回滚');

    // Specimen compatibility
    expect(formatDreamStatus('awaiting_review')).toBe('等待审阅');
    expect(formatDreamStatus('accepted')).toBe('已全部批准');
    expect(formatDreamStatus('partially_accepted')).toBe('已部分批准');
    expect(formatDreamStatus('rejected')).toBe('已驳回');

    expect(isReviewableRunStatus('staged')).toBe(true);
    expect(isReviewableRunStatus('awaiting_review')).toBe(true);
    expect(isReviewableRunStatus('running')).toBe(false);
    expect(isReviewableRunStatus('applied')).toBe(false);
    expect(isReviewableRunStatus('discarded')).toBe(false);
    expect(isReviewableRunStatus('rolled_back')).toBe(false);
  });

  it('maps backend action types, risk levels, and proposal decisions', () => {
    expect(formatDreamAction('dedup_episode')).toBe('去重重复情景');
    expect(formatDreamAction('update_cooccurrence')).toBe('更新实体共现');
    expect(formatDreamAction('create_l3_rule')).toBe('蒸馏 L3 规则');
    expect(formatDreamAction('upsert_mental_model')).toBe('创建或更新心智模型');
    expect(formatDreamAction('promote_l1_edge')).toBe('晋升 L1 事实边');
    expect(formatDreamAction('lifecycle_demote')).toBe('生命周期降级');

    expect(formatDreamRisk('low_auto')).toBe('低风险');
    expect(formatDreamRisk('high_review')).toBe('需重点审阅');
    expect(isHighRiskLevel('high_review')).toBe(true);
    expect(isHighRiskLevel('high')).toBe(true);
    expect(isHighRiskLevel('low_auto')).toBe(false);

    expect(formatDreamDecision('pending')).toBe('待审阅');
    expect(formatDreamDecision('accepted')).toBe('已批准');
    expect(formatDreamDecision('rejected')).toBe('已驳回');
    expect(formatDreamDecision('auto_applied')).toBe('已自动应用');
    expect(formatDreamDecision('gated')).toBe('门控拦截');
  });
});

describe('dreamRoom dates and real minutes formatting', () => {
  it('renders real dates and real minutes instead of hardcoded :00', () => {
    const start = new Date(2026, 11, 12, 9, 17, 42);
    const end = new Date(2026, 11, 13, 14, 53, 8);

    expect(formatDreamTimestamp(start.toISOString())).toBe('2026-12-12 09:17');
    expect(formatDreamTimestamp(end.toISOString())).toBe('2026-12-13 14:53');
    expect(formatDreamWindow(start.toISOString(), end.toISOString())).toBe(
      '2026-12-12 09:17 → 2026-12-13 14:53'
    );
  });

  it('guards zero and invalid timestamps', () => {
    expect(hasRealTimestamp('0001-01-01T00:00:00Z')).toBe(false);
    expect(hasRealTimestamp('')).toBe(false);
    expect(hasRealTimestamp('not-a-date')).toBe(false);
    expect(formatDreamTimestamp('0001-01-01T00:00:00Z')).toBe('—');
    expect(formatDreamWindow('bad-from', 'bad-to')).toBe('bad-from → bad-to');
  });

  it('validates RFC3339 trigger window inputs strictly', () => {
    expect(parseRfc3339Ms('2026-12-12T08:30:15.123456+08:00')).toBe(
      Date.UTC(2026, 11, 12, 0, 30, 15, 123)
    );
    expect(parseRfc3339Ms('2026-02-30T00:00:00Z')).toBeNull();
    expect(parseRfc3339Ms('2026-12-12 08:30:00')).toBeNull();
    expect(parseRfc3339Ms('2026-12-12T25:00:00Z')).toBeNull();

    expect(validateDreamWindowInputs('', '')).toEqual({
      ok: true,
      from: undefined,
      to: undefined,
      fromMs: null,
      toMs: null,
    });

    const valid = validateDreamWindowInputs('2026-12-12T03:17:00Z', '2026-12-13T03:45:00Z');
    expect(valid.ok).toBe(true);
    if (valid.ok) {
      expect(valid.fromMs).toBe(Date.UTC(2026, 11, 12, 3, 17, 0));
      expect(valid.toMs).toBe(Date.UTC(2026, 11, 13, 3, 45, 0));
    }

    expect(validateDreamWindowInputs('2026-12-13T03:45:00Z', '2026-12-12T03:17:00Z').ok).toBe(false);
    expect(validateDreamWindowInputs('2026-12-13T03:45:00Z', '2026-12-13T03:45:00Z').ok).toBe(false);
    expect(validateDreamWindowInputs('invalid', '').ok).toBe(false);
  });
});

describe('dreamRoom evidence counting and run modification summaries', () => {
  it('counts quotes, turn lineage, sessions, and explicit evidence_count across proposal types', () => {
    const modelProp = makeProposal({
      action_type: 'upsert_mental_model',
      evidence_quotes: ['quote 1', 'quote 2'],
      after_state: {
        evidence_count: 3,
        evidence_turn_ids: ['t1', 't2'],
        evidence_session_ids: ['s1', 's2'],
        source_edge_ids: ['e1'],
        evidence: {
          scope_domain: 'project',
          turn_ids: ['t1', 't2'],
          episode_ids: ['ep1'],
          quote_refs: [
            { turn_id: 't1', text: 'quote 1' },
            { turn_id: 't2', text: 'quote 2' },
          ],
        },
      },
    });
    const modelEv = summarizeProposalEvidence(modelProp);
    expect(modelEv).toMatchObject({
      count: 3,
      quoteCount: 2,
      turnCount: 2,
      sessionCount: 2,
      episodeCount: 1,
      edgeCount: 1,
      explicitCount: 3,
    });
    expect(formatEvidenceLabel(modelEv)).toBe('证据 3 条（引文 2 · 2 轮次 · 2 会话）');

    const cooccProp = makeProposal({
      phase: 'light',
      action_type: 'update_cooccurrence',
      risk_level: 'low_auto',
      target_table: 'kg_entity_cooccurrences',
      evidence_quotes: [],
      after_state: {
        evidence_turn_ids: ['t1', 't2', 't3'],
        evidence_session_ids: ['s1', 's2'],
      },
    });
    const cooccEv = summarizeProposalEvidence(cooccProp);
    expect(cooccEv.count).toBe(3);
    expect(cooccEv.quoteCount).toBe(0);
    expect(formatEvidenceLabel(cooccEv)).toBe('证据 3 条（3 轮次 · 2 会话）');

    const demoteProp = makeProposal({
      phase: 'deep',
      action_type: 'lifecycle_demote',
      risk_level: 'high_review',
      target_table: 'memory_episodes',
      before_state: { source_turn_ids: [], source_session_id: '' },
      after_state: { target_state: 'archived', retention_score: 0.05 },
      evidence_quotes: null,
    });
    const demoteEv = summarizeProposalEvidence(demoteProp);
    expect(demoteEv.count).toBe(0);
    expect(formatEvidenceLabel(demoteEv)).toBe('证据 0 条');
  });

  it('produces clear zero-proposal and modification summaries for every backend run status', () => {
    const zeroStaged = summarizeDreamRun(makeDream({ run: { status: 'staged' }, proposals: [] }));
    expect(zeroStaged.totalProposals).toBe(0);
    expect(zeroStaged.pendingCount).toBe(0);
    expect(zeroStaged.isReviewableStatus).toBe(true);
    expect(zeroStaged.canReview).toBe(false);
    expect(zeroStaged.hasAppliedChanges).toBe(false);
    expect(zeroStaged.modificationHeadline).toContain('零提案');
    expect(zeroStaged.modificationHeadline).toContain('未发生修改');

    const pendingStaged = summarizeDreamRun(
      makeDream({
        run: { status: 'staged' },
        proposals: [
          makeProposal({ proposal_id: 'p1', decision: 'pending', evidence_quotes: ['a', 'b'] }),
          makeProposal({ proposal_id: 'p2', decision: 'pending', evidence_quotes: ['c'] }),
        ],
      })
    );
    expect(pendingStaged.canReview).toBe(true);
    expect(pendingStaged.pendingCount).toBe(2);
    expect(pendingStaged.totalEvidenceCount).toBe(3);
    expect(pendingStaged.hasAppliedChanges).toBe(false);
    expect(pendingStaged.modificationHeadline).toContain('待审阅');

    const applied = summarizeDreamRun(
      makeDream({
        run: { status: 'applied' },
        proposals: [makeProposal({ proposal_id: 'p1', decision: 'accepted', evidence_quotes: ['a'] })],
      })
    );
    expect(applied.canReview).toBe(false);
    expect(applied.hasAppliedChanges).toBe(true);
    expect(applied.modificationTone).toBe('applied');

    const partial = summarizeDreamRun(
      makeDream({
        run: { status: 'partial_applied' },
        proposals: [
          makeProposal({ proposal_id: 'p1', decision: 'accepted', evidence_quotes: ['a'] }),
          makeProposal({ proposal_id: 'p2', decision: 'rejected', evidence_quotes: ['b'] }),
        ],
      })
    );
    expect(partial.hasAppliedChanges).toBe(true);
    expect(partial.acceptedCount).toBe(1);
    expect(partial.rejectedCount).toBe(1);

    const discarded = summarizeDreamRun(
      makeDream({
        run: { status: 'discarded' },
        proposals: [makeProposal({ proposal_id: 'p1', decision: 'rejected', evidence_quotes: ['a'] })],
      })
    );
    expect(discarded.hasAppliedChanges).toBe(false);
    expect(discarded.modificationHeadline).toContain('未发生修改');

    const rolledBack = summarizeDreamRun(
      makeDream({
        run: { status: 'rolled_back' },
        proposals: [makeProposal({ proposal_id: 'p1', decision: 'accepted', evidence_quotes: ['a'] })],
      })
    );
    expect(rolledBack.hasAppliedChanges).toBe(false);
    expect(rolledBack.modificationTone).toBe('rolled_back');

    const running = summarizeDreamRun(makeDream({ run: { status: 'running' }, proposals: [] }));
    expect(running.canReview).toBe(false);
    expect(running.hasAppliedChanges).toBe(false);
    expect(running.modificationHeadline).toContain('整理进行中');
  });
});

describe('dreamRoom post-trigger classification and bounded polling', () => {
  it('never misclassifies an old dream as the newly triggered run', () => {
    const triggeredAtMs = Date.parse('2026-12-13T04:00:00Z');
    const oldSameId = makeDream({
      run: {
        dream_run_id: 'run-old',
        started_at: '2026-12-13T03:59:59Z',
        status: 'staged',
      },
    });
    expect(
      classifyPolledDreamRun(oldSameId, {
        triggeredAtMs,
        baselineRunId: 'run-old',
        baselineStartedAtMs: Date.parse('2026-12-13T03:59:59Z'),
      })
    ).toEqual({ kind: 'stale', reason: 'same_run_id' });

    const oldWithoutBaseline = makeDream({
      run: {
        dream_run_id: 'run-yesterday',
        started_at: '2026-12-12T04:00:00Z',
        status: 'staged',
      },
    });
    expect(classifyPolledDreamRun(oldWithoutBaseline, { triggeredAtMs })).toEqual({
      kind: 'stale',
      reason: 'older_than_trigger',
    });

    const wrongWindow = makeDream({
      run: {
        dream_run_id: 'run-other-window',
        watermark_from: '2026-12-10T00:00:00Z',
        watermark_to: '2026-12-11T00:00:00Z',
        started_at: '2026-12-13T04:00:02Z',
        status: 'staged',
      },
    });
    expect(
      classifyPolledDreamRun(wrongWindow, {
        triggeredAtMs,
        requestedFromMs: Date.parse('2026-12-12T00:00:00Z'),
        requestedToMs: Date.parse('2026-12-13T00:00:00Z'),
      })
    ).toEqual({ kind: 'stale', reason: 'window_mismatch' });

    const newRunning = makeDream({
      run: {
        dream_run_id: 'run-new',
        started_at: '2026-12-13T04:00:01Z',
        status: 'running',
      },
    });
    expect(
      classifyPolledDreamRun(newRunning, {
        triggeredAtMs,
        baselineRunId: 'run-old',
      })
    ).toEqual({ kind: 'running', result: newRunning });

    const newStagedZero = makeDream({
      run: {
        dream_run_id: 'run-new',
        watermark_from: '2026-12-12T00:00:00.123456Z',
        watermark_to: '2026-12-13T00:00:00.654321Z',
        started_at: '2026-12-13T04:00:02Z',
        status: 'staged',
      },
      proposals: [],
    });
    expect(
      classifyPolledDreamRun(newStagedZero, {
        triggeredAtMs,
        baselineRunId: 'run-old',
        requestedFromMs: Date.parse('2026-12-12T00:00:00.123Z'),
        requestedToMs: Date.parse('2026-12-13T00:00:00.654Z'),
      })
    ).toEqual({ kind: 'ready', result: newStagedZero });
  });

  it('polls past old and running runs until the new staged run arrives', async () => {
    const triggeredAtMs = Date.parse('2026-12-13T04:00:00Z');
    const oldRun = makeDream({
      run: { dream_run_id: 'run-old', started_at: '2026-12-13T03:00:00Z', status: 'staged' },
    });
    const newRunning = makeDream({
      run: { dream_run_id: 'run-new', started_at: '2026-12-13T04:00:01Z', status: 'running' },
    });
    const newStaged = makeDream({
      run: { dream_run_id: 'run-new', started_at: '2026-12-13T04:00:01Z', status: 'staged' },
      proposals: [makeProposal({ proposal_id: 'p-new', decision: 'pending', evidence_quotes: ['q1'] })],
    });

    const responses: Array<DreamInspectResult | null> = [oldRun, newRunning, newStaged];
    const fetchLatest = vi.fn(async () => responses.shift() ?? null);
    let clock = triggeredAtMs;
    const sleep = vi.fn(async (ms: number) => {
      clock += ms;
      return true;
    });
    const phases: string[] = [];

    const outcome = await pollForTriggeredDream({
      fetchLatest,
      expectation: {
        triggeredAtMs,
        baselineRunId: 'run-old',
        baselineStartedAtMs: Date.parse('2026-12-13T03:00:00Z'),
      },
      maxAttempts: 5,
      maxDurationMs: 10_000,
      initialDelayMs: 500,
      now: () => clock,
      sleep,
      onProgress: (p) => phases.push(`${p.attempt}:${p.phase}`),
    });

    expect(outcome).toEqual({ status: 'ready', result: newStaged, attempts: 3 });
    expect(fetchLatest).toHaveBeenCalledTimes(3);
    expect(phases).toContain('2:running');
  });

  it('stops cleanly at maxAttempts when only an old dream exists (e.g. deduplicated window)', async () => {
    const triggeredAtMs = Date.parse('2026-12-13T04:00:00Z');
    const oldRun = makeDream({
      run: { dream_run_id: 'run-old', started_at: '2026-12-13T02:00:00Z', status: 'staged' },
    });
    const fetchLatest = vi.fn(async () => oldRun);
    let clock = triggeredAtMs;

    const outcome = await pollForTriggeredDream({
      fetchLatest,
      expectation: { triggeredAtMs, baselineRunId: 'run-old' },
      maxAttempts: 4,
      maxDurationMs: 60_000,
      initialDelayMs: 100,
      now: () => clock,
      sleep: async (ms) => {
        clock += ms;
        return true;
      },
    });

    expect(outcome).toEqual({ status: 'timeout', attempts: 4, lastError: undefined });
    expect(fetchLatest).toHaveBeenCalledTimes(4);
  });

  it('stops cleanly at maxDurationMs deadline and reports running_timeout when stuck in running', async () => {
    const triggeredAtMs = Date.parse('2026-12-13T04:00:00Z');
    const newRunning = makeDream({
      run: { dream_run_id: 'run-new', started_at: '2026-12-13T04:00:01Z', status: 'running' },
    });
    const fetchLatest = vi.fn(async () => newRunning);
    let clock = triggeredAtMs;

    const outcome = await pollForTriggeredDream({
      fetchLatest,
      expectation: { triggeredAtMs, baselineRunId: 'run-old' },
      maxAttempts: 20,
      maxDurationMs: 1_500,
      initialDelayMs: 600,
      backoffFactor: 1.5,
      now: () => clock,
      sleep: async (ms) => {
        clock += ms;
        return true;
      },
    });

    expect(outcome.status).toBe('running_timeout');
    if (outcome.status === 'running_timeout') {
      expect(outcome.result.run.dream_run_id).toBe('run-new');
      expect(outcome.attempts).toBeLessThan(20);
    }
  });

  it('recovers from transient fetch errors and stops immediately on abort (race protection)', async () => {
    const triggeredAtMs = Date.parse('2026-12-13T04:00:00Z');
    const newStaged = makeDream({
      run: { dream_run_id: 'run-new', started_at: '2026-12-13T04:00:02Z', status: 'staged' },
    });

    let call = 0;
    const flakyFetch = vi.fn(async () => {
      call += 1;
      if (call === 1) throw new Error('temporary network hiccup');
      return newStaged;
    });
    let clock = triggeredAtMs;
    const recovered = await pollForTriggeredDream({
      fetchLatest: flakyFetch,
      expectation: { triggeredAtMs },
      maxAttempts: 3,
      initialDelayMs: 100,
      now: () => clock,
      sleep: async (ms) => {
        clock += ms;
        return true;
      },
    });
    expect(recovered).toEqual({ status: 'ready', result: newStaged, attempts: 2 });

    // Abort mid-flight
    const controller = new AbortController();
    const abortingFetch = vi.fn(async () => {
      controller.abort();
      return newStaged;
    });
    const aborted = await pollForTriggeredDream({
      fetchLatest: abortingFetch,
      expectation: { triggeredAtMs },
      maxAttempts: 5,
      initialDelayMs: 0,
      signal: controller.signal,
    });
    expect(aborted).toEqual({ status: 'aborted', attempts: 1 });

    // Abort during sleep cancels timer immediately
    const sleepController = new AbortController();
    const sleepPromise = sleepWithAbort(60_000, sleepController.signal);
    sleepController.abort();
    expect(await sleepPromise).toBe(false);
  });
});
