import type { DreamInspectResult, DreamProposalView } from '../api/types';

export const DREAM_STATUS_ZH: Record<string, string> = {
  // Backend dream_runs.status values
  running: '整理中',
  staged: '等待审阅',
  applied: '已全部批准',
  partial_applied: '已部分批准',
  discarded: '已驳回',
  rolled_back: '已回滚',
  // Specimen compatibility values
  awaiting_review: '等待审阅',
  accepted: '已全部批准',
  partially_accepted: '已部分批准',
  rejected: '已驳回',
};

export const DREAM_ACTION_ZH: Record<string, string> = {
  // Backend dream_proposals.action_type values
  dedup_episode: '去重重复情景',
  update_cooccurrence: '更新实体共现',
  create_l3_rule: '蒸馏 L3 规则',
  upsert_mental_model: '创建或更新心智模型',
  promote_l1_edge: '晋升 L1 事实边',
  lifecycle_demote: '生命周期降级',
  // Specimen compatibility values
  merge_episodes: '合并重复情景',
  create_rule: '蒸馏 L3 规则',
  update_mental_model: '更新心智模型',
  archive_episode: '遗忘沉底归档',
};

export const DREAM_DECISION_ZH: Record<string, string> = {
  pending: '待审阅',
  accepted: '已批准',
  rejected: '已驳回',
  auto_applied: '已自动应用',
  gated: '门控拦截',
};

export const DREAM_RISK_ZH: Record<string, string> = {
  low_auto: '低风险',
  high_review: '需重点审阅',
  low: '低风险',
  medium: '中风险',
  high: '高风险',
};

export function isRunningRunStatus(status: string | undefined): boolean {
  return status === 'running';
}

export function isReviewableRunStatus(status: string | undefined): boolean {
  return status === 'staged' || status === 'awaiting_review';
}

export function isAppliedRunStatus(status: string | undefined): boolean {
  return status === 'applied' || status === 'accepted';
}

export function isPartialAppliedRunStatus(status: string | undefined): boolean {
  return status === 'partial_applied' || status === 'partially_accepted';
}

export function isDiscardedRunStatus(status: string | undefined): boolean {
  return status === 'discarded' || status === 'rejected';
}

export function isRolledBackRunStatus(status: string | undefined): boolean {
  return status === 'rolled_back';
}

export function isHighRiskLevel(riskLevel: string | undefined): boolean {
  return riskLevel === 'high_review' || riskLevel === 'high';
}

export function formatDreamStatus(status: string): string {
  return DREAM_STATUS_ZH[status] ?? status;
}

export function formatDreamAction(actionType: string): string {
  return DREAM_ACTION_ZH[actionType] ?? actionType;
}

export function formatDreamDecision(decision: string): string {
  return DREAM_DECISION_ZH[decision] ?? decision;
}

export function formatDreamRisk(riskLevel: string): string {
  return DREAM_RISK_ZH[riskLevel] ?? riskLevel;
}

export function statusBadgeTone(status: string): '' | 'ok' | 'red' {
  if (isAppliedRunStatus(status) || isPartialAppliedRunStatus(status)) return 'ok';
  if (isDiscardedRunStatus(status) || isRolledBackRunStatus(status)) return 'red';
  return '';
}

export function decisionBadgeTone(decision: string): '' | 'ok' | 'red' {
  if (decision === 'accepted' || decision === 'auto_applied') return 'ok';
  if (decision === 'rejected' || decision === 'gated') return 'red';
  return '';
}

export function hasRealTimestamp(iso: string | undefined): boolean {
  if (!iso) return false;
  const trimmed = iso.trim();
  if (!trimmed || trimmed.startsWith('0001-01-01')) return false;
  return Number.isFinite(Date.parse(trimmed));
}

export function formatDreamTimestamp(iso: string | undefined): string {
  if (!iso) return '—';
  const trimmed = iso.trim();
  if (!trimmed || trimmed.startsWith('0001-01-01')) return '—';
  const d = new Date(trimmed);
  if (Number.isNaN(d.getTime())) return iso;
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, '0');
  const dd = String(d.getDate()).padStart(2, '0');
  const hh = String(d.getHours()).padStart(2, '0');
  const mi = String(d.getMinutes()).padStart(2, '0');
  return `${yyyy}-${mm}-${dd} ${hh}:${mi}`;
}

export function formatDreamWindow(from: string, to: string): string {
  if (!hasRealTimestamp(from) || !hasRealTimestamp(to)) {
    return `${from} → ${to}`;
  }
  return `${formatDreamTimestamp(from)} → ${formatDreamTimestamp(to)}`;
}

const RFC3339_RE =
  /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(Z|[+-](\d{2}):(\d{2}))$/;

export function parseRfc3339Ms(raw: string): number | null {
  const trimmed = raw.trim();
  const match = RFC3339_RE.exec(trimmed);
  if (!match) return null;

  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = Number(match[6]);
  const frac = match[7] ?? '';
  const tz = match[8];
  const offH = match[9] ? Number(match[9]) : 0;
  const offM = match[10] ? Number(match[10]) : 0;

  if (month < 1 || month > 12 || day < 1 || day > 31) return null;
  if (hour > 23 || minute > 59 || second > 59) return null;
  if (tz !== 'Z' && (offH > 23 || offM > 59)) return null;

  const calendarCheck = new Date(Date.UTC(year, month - 1, day));
  if (
    calendarCheck.getUTCFullYear() !== year ||
    calendarCheck.getUTCMonth() !== month - 1 ||
    calendarCheck.getUTCDate() !== day
  ) {
    return null;
  }

  const ms = Number(frac.slice(0, 3).padEnd(3, '0'));
  const offsetSign = tz.startsWith('-') ? -1 : 1;
  const offsetMs = tz === 'Z' ? 0 : offsetSign * (offH * 60 + offM) * 60_000;
  return Date.UTC(year, month - 1, day, hour, minute, second, ms) - offsetMs;
}

export type WindowValidationResult =
  | { ok: true; from?: string; to?: string; fromMs: number | null; toMs: number | null }
  | { ok: false; error: string };

export function validateDreamWindowInputs(fromRaw: string, toRaw: string): WindowValidationResult {
  const from = fromRaw.trim();
  const to = toRaw.trim();

  let fromMs: number | null = null;
  let toMs: number | null = null;

  if (from) {
    fromMs = parseRfc3339Ms(from);
    if (fromMs === null) {
      return {
        ok: false,
        error: '开始时间（from）必须是有效的 RFC3339 时间戳，例如 2026-12-12T00:00:00+08:00 或 2026-12-12T00:00:00Z。',
      };
    }
  }
  if (to) {
    toMs = parseRfc3339Ms(to);
    if (toMs === null) {
      return {
        ok: false,
        error: '结束时间（to）必须是有效的 RFC3339 时间戳，例如 2026-12-13T00:00:00+08:00 或 2026-12-13T00:00:00Z。',
      };
    }
  }
  if (fromMs !== null && toMs !== null && fromMs >= toMs) {
    return {
      ok: false,
      error: '时间窗无效：结束时间（to）必须晚于开始时间（from）。',
    };
  }

  return {
    ok: true,
    from: from || undefined,
    to: to || undefined,
    fromMs,
    toMs,
  };
}

export interface ProposalEvidenceSummary {
  count: number;
  quoteCount: number;
  turnCount: number;
  sessionCount: number;
  episodeCount: number;
  edgeCount: number;
  explicitCount: number | null;
}

function asRecord(val: unknown): Record<string, unknown> | null {
  return val && typeof val === 'object' && !Array.isArray(val) ? (val as Record<string, unknown>) : null;
}

function stringList(val: unknown): string[] {
  if (!Array.isArray(val)) return [];
  const out: string[] = [];
  for (const item of val) {
    if (typeof item === 'string' && item.trim().length > 0) {
      out.push(item.trim());
    }
  }
  return out;
}

export function summarizeProposalEvidence(p: DreamProposalView): ProposalEvidenceSummary {
  const afterObj = asRecord(p.after_state);
  const beforeObj = asRecord(p.before_state);
  const evidenceObj = asRecord(afterObj?.evidence);
  const quoteRefs = Array.isArray(evidenceObj?.quote_refs) ? evidenceObj.quote_refs : [];

  const quotes = stringList(p.evidence_quotes);
  let quoteCount = quotes.length;
  if (quoteCount === 0 && quoteRefs.length > 0) {
    for (const ref of quoteRefs) {
      const text = asRecord(ref)?.text;
      if (typeof text === 'string' && text.trim().length > 0) {
        quoteCount += 1;
      }
    }
  }

  const turnIds = new Set<string>();
  for (const id of stringList(afterObj?.evidence_turn_ids)) turnIds.add(id);
  for (const id of stringList(evidenceObj?.turn_ids)) turnIds.add(id);
  for (const ref of quoteRefs) {
    const turnId = asRecord(ref)?.turn_id;
    if (typeof turnId === 'string' && turnId.trim().length > 0) {
      turnIds.add(turnId.trim());
    }
  }
  if (Array.isArray(afterObj?.patterns)) {
    for (const pattern of afterObj.patterns) {
      for (const id of stringList(asRecord(pattern)?.evidence_ids)) {
        turnIds.add(id);
      }
    }
  }
  if (turnIds.size === 0) {
    for (const id of stringList(beforeObj?.source_turn_ids)) turnIds.add(id);
  }

  const sessionIds = new Set<string>();
  for (const id of stringList(afterObj?.evidence_session_ids)) sessionIds.add(id);
  if (sessionIds.size === 0 && typeof beforeObj?.source_session_id === 'string' && beforeObj.source_session_id.trim()) {
    sessionIds.add(beforeObj.source_session_id.trim());
  }

  const episodeIds = new Set<string>(stringList(evidenceObj?.episode_ids));
  const edgeIds = new Set<string>(stringList(afterObj?.source_edge_ids));

  const rawExplicit = afterObj?.evidence_count;
  const explicitCount =
    typeof rawExplicit === 'number' && Number.isFinite(rawExplicit) && rawExplicit >= 0
      ? Math.floor(rawExplicit)
      : null;

  const count = Math.max(quoteCount, explicitCount ?? 0, turnIds.size);

  return {
    count,
    quoteCount,
    turnCount: turnIds.size,
    sessionCount: sessionIds.size,
    episodeCount: episodeIds.size,
    edgeCount: edgeIds.size,
    explicitCount,
  };
}

export function formatEvidenceLabel(ev: ProposalEvidenceSummary): string {
  const details: string[] = [];
  if (ev.quoteCount > 0 && (ev.turnCount > 0 || ev.sessionCount > 0 || ev.quoteCount !== ev.count)) {
    details.push(`引文 ${ev.quoteCount}`);
  }
  if (ev.turnCount > 0) details.push(`${ev.turnCount} 轮次`);
  if (ev.sessionCount > 0) details.push(`${ev.sessionCount} 会话`);
  if (details.length === 0) return `证据 ${ev.count} 条`;
  return `证据 ${ev.count} 条（${details.join(' · ')}）`;
}

export interface DreamRunOverview {
  totalProposals: number;
  pendingCount: number;
  acceptedCount: number;
  rejectedCount: number;
  autoAppliedCount: number;
  gatedCount: number;
  totalEvidenceCount: number;
  totalQuoteCount: number;
  isReviewableStatus: boolean;
  canReview: boolean;
  hasAppliedChanges: boolean;
  modificationTone: 'none' | 'pending' | 'applied' | 'rolled_back';
  modificationHeadline: string;
  modificationDetail: string;
}

export function summarizeDreamRun(dream: DreamInspectResult): DreamRunOverview {
  const proposals = dream.proposals ?? [];
  let pendingCount = 0;
  let acceptedCount = 0;
  let rejectedCount = 0;
  let autoAppliedCount = 0;
  let gatedCount = 0;
  let totalEvidenceCount = 0;
  let totalQuoteCount = 0;

  for (const p of proposals) {
    if (p.decision === 'pending') pendingCount += 1;
    else if (p.decision === 'accepted') acceptedCount += 1;
    else if (p.decision === 'rejected') rejectedCount += 1;
    else if (p.decision === 'auto_applied') autoAppliedCount += 1;
    else if (p.decision === 'gated') gatedCount += 1;

    const ev = summarizeProposalEvidence(p);
    totalEvidenceCount += ev.count;
    totalQuoteCount += ev.quoteCount;
  }

  const status = dream.run.status;
  const totalProposals = proposals.length;
  const isReviewableStatus = isReviewableRunStatus(status);
  const appliedTotal = acceptedCount + autoAppliedCount;

  if (isRunningRunStatus(status)) {
    return {
      totalProposals,
      pendingCount,
      acceptedCount,
      rejectedCount,
      autoAppliedCount,
      gatedCount,
      totalEvidenceCount,
      totalQuoteCount,
      isReviewableStatus: false,
      canReview: false,
      hasAppliedChanges: false,
      modificationTone: 'pending',
      modificationHeadline: '整理进行中 · 记忆库尚未发生修改',
      modificationDetail: '后台正在执行 Light → REM → Deep 三阶段离线分析，暂存完成并经你批准前不会写入记忆库。',
    };
  }

  if (isReviewableStatus) {
    if (totalProposals === 0) {
      return {
        totalProposals,
        pendingCount,
        acceptedCount,
        rejectedCount,
        autoAppliedCount,
        gatedCount,
        totalEvidenceCount,
        totalQuoteCount,
        isReviewableStatus: true,
        canReview: false,
        hasAppliedChanges: false,
        modificationTone: 'none',
        modificationHeadline: '零提案 · 记忆库未发生修改',
        modificationDetail: 'Light / REM / Deep 三阶段已完成检查，本时间窗内未产生可变更提案（共 0 条提案，0 条证据），无需审批，记忆库保持原样。',
      };
    }

    if (pendingCount > 0) {
      const gatedSuffix = gatedCount > 0 ? `，门控拦截 ${gatedCount} 条` : '';
      return {
        totalProposals,
        pendingCount,
        acceptedCount,
        rejectedCount,
        autoAppliedCount,
        gatedCount,
        totalEvidenceCount,
        totalQuoteCount,
        isReviewableStatus: true,
        canReview: true,
        hasAppliedChanges: autoAppliedCount > 0,
        modificationTone: 'pending',
        modificationHeadline:
          autoAppliedCount > 0
            ? `待审阅（${pendingCount} 条待裁决）· 另有 ${autoAppliedCount} 条已自动应用`
            : `待审阅（${pendingCount} 条待裁决）· 尚未修改记忆库`,
        modificationDetail: `共暂存 ${totalProposals} 条提案（待审 ${pendingCount} 条${gatedSuffix}），累计 ${totalEvidenceCount} 条证据。在你明确批准前，待审提案不会写入记忆库。`,
      };
    }

    const hasApplied = appliedTotal > 0;
    return {
      totalProposals,
      pendingCount,
      acceptedCount,
      rejectedCount,
      autoAppliedCount,
      gatedCount,
      totalEvidenceCount,
      totalQuoteCount,
      isReviewableStatus: true,
      canReview: false,
      hasAppliedChanges: hasApplied,
      modificationTone: hasApplied ? 'applied' : 'none',
      modificationHeadline: hasApplied
        ? `无待审提案 · 已应用 ${appliedTotal} 条变更`
        : '无待审提案 · 记忆库未发生修改',
      modificationDetail: hasApplied
        ? `共 ${totalProposals} 条记录，其中 ${appliedTotal} 条已应用，待审 0 条，累计 ${totalEvidenceCount} 条证据。`
        : `共 ${totalProposals} 条记录，待审 0 条${gatedCount > 0 ? `（门控拦截 ${gatedCount} 条）` : ''}，记忆库保持原样。`,
    };
  }

  if (isAppliedRunStatus(status)) {
    const hasApplied = appliedTotal > 0;
    return {
      totalProposals,
      pendingCount,
      acceptedCount,
      rejectedCount,
      autoAppliedCount,
      gatedCount,
      totalEvidenceCount,
      totalQuoteCount,
      isReviewableStatus: false,
      canReview: false,
      hasAppliedChanges: hasApplied,
      modificationTone: hasApplied ? 'applied' : 'none',
      modificationHeadline: hasApplied
        ? `已发生修改 · 已批准并应用 ${appliedTotal} 条提案`
        : '已完成审阅 · 记忆库未发生修改（应用 0 条）',
      modificationDetail: hasApplied
        ? `本轮已全部批准并单事务落库生效（累计 ${totalEvidenceCount} 条证据${gatedCount > 0 ? `；另有 ${gatedCount} 条门控拦截未晋升` : ''}）。如需撤销可执行 pavo dream rollback ${dream.run.dream_run_id}。`
        : '本轮未产生实际生效的提案变更，记忆库保持原样。',
    };
  }

  if (isPartialAppliedRunStatus(status)) {
    const hasApplied = appliedTotal > 0;
    return {
      totalProposals,
      pendingCount,
      acceptedCount,
      rejectedCount,
      autoAppliedCount,
      gatedCount,
      totalEvidenceCount,
      totalQuoteCount,
      isReviewableStatus: false,
      canReview: false,
      hasAppliedChanges: hasApplied,
      modificationTone: hasApplied ? 'applied' : 'none',
      modificationHeadline: hasApplied
        ? `已部分修改 · 应用 ${appliedTotal} 条，驳回/排除 ${rejectedCount} 条`
        : `已部分裁决 · 应用 0 条，驳回/排除 ${rejectedCount} 条（记忆库未修改）`,
      modificationDetail: `本轮已单事务提交部分批准结果（累计 ${totalEvidenceCount} 条证据${gatedCount > 0 ? `；门控拦截 ${gatedCount} 条` : ''}）。如需撤销可执行 pavo dream rollback ${dream.run.dream_run_id}。`,
    };
  }

  if (isDiscardedRunStatus(status)) {
    return {
      totalProposals,
      pendingCount,
      acceptedCount,
      rejectedCount,
      autoAppliedCount,
      gatedCount,
      totalEvidenceCount,
      totalQuoteCount,
      isReviewableStatus: false,
      canReview: false,
      hasAppliedChanges: false,
      modificationTone: 'none',
      modificationHeadline: '已整轮驳回 · 记忆库未发生修改',
      modificationDetail: `本轮共 ${totalProposals} 条提案均未写入记忆库（累计 ${totalEvidenceCount} 条证据），现有记忆保持原样。`,
    };
  }

  if (isRolledBackRunStatus(status)) {
    return {
      totalProposals,
      pendingCount,
      acceptedCount,
      rejectedCount,
      autoAppliedCount,
      gatedCount,
      totalEvidenceCount,
      totalQuoteCount,
      isReviewableStatus: false,
      canReview: false,
      hasAppliedChanges: false,
      modificationTone: 'rolled_back',
      modificationHeadline: '已回滚 · 本轮修改均已撤销',
      modificationDetail: `本轮曾应用的变更已按回滚快照恢复至审阅前状态（原包含 ${totalProposals} 条提案、${totalEvidenceCount} 条证据）。`,
    };
  }

  return {
    totalProposals,
    pendingCount,
    acceptedCount,
    rejectedCount,
    autoAppliedCount,
    gatedCount,
    totalEvidenceCount,
    totalQuoteCount,
    isReviewableStatus: false,
    canReview: false,
    hasAppliedChanges: appliedTotal > 0,
    modificationTone: appliedTotal > 0 ? 'applied' : 'none',
    modificationHeadline: `状态：${formatDreamStatus(status)}`,
    modificationDetail: `共 ${totalProposals} 条提案（待审 ${pendingCount} 条、已应用 ${appliedTotal} 条、累计 ${totalEvidenceCount} 条证据）。`,
  };
}

export interface DreamPollExpectation {
  /** Client epoch ms recorded right before calling triggerDream(). */
  triggeredAtMs: number;
  /** Latest dream_run_id known before triggering, if any. */
  baselineRunId?: string | null;
  /** Baseline run's started_at epoch ms, if known. */
  baselineStartedAtMs?: number | null;
  /** Optional explicit requested window start epoch ms. */
  requestedFromMs?: number | null;
  /** Optional explicit requested window end epoch ms. */
  requestedToMs?: number | null;
  /** Clock skew tolerance between browser and server in ms (default 5000). */
  clockSkewMs?: number;
}

export type DreamPollClassification =
  | { kind: 'empty' }
  | { kind: 'stale'; reason: 'same_run_id' | 'older_than_trigger' | 'older_than_baseline' | 'window_mismatch' }
  | { kind: 'running'; result: DreamInspectResult }
  | { kind: 'ready'; result: DreamInspectResult };

export const DEFAULT_CLOCK_SKEW_MS = 5_000;
export const DEFAULT_WINDOW_TOLERANCE_MS = 5;
export const DEFAULT_POLL_MAX_ATTEMPTS = 12;
export const DEFAULT_POLL_MAX_DURATION_MS = 30_000;
export const DEFAULT_POLL_INITIAL_DELAY_MS = 600;
export const DEFAULT_POLL_MAX_DELAY_MS = 3_000;
export const DEFAULT_POLL_BACKOFF_FACTOR = 1.4;

export function classifyPolledDreamRun(
  candidate: DreamInspectResult | null | undefined,
  expectation: DreamPollExpectation
): DreamPollClassification {
  if (!candidate || !candidate.run) {
    return { kind: 'empty' };
  }

  const { run } = candidate;
  const clockSkewMs = expectation.clockSkewMs ?? DEFAULT_CLOCK_SKEW_MS;

  // Reject the exact pre-existing baseline run ID regardless of timestamp proximity.
  if (expectation.baselineRunId && run.dream_run_id === expectation.baselineRunId) {
    return { kind: 'stale', reason: 'same_run_id' };
  }

  // If the user requested an explicit time window, ensure the observed run matches it.
  if (expectation.requestedFromMs != null) {
    const fromMs = Date.parse(run.watermark_from);
    if (!Number.isFinite(fromMs) || Math.abs(fromMs - expectation.requestedFromMs) > DEFAULT_WINDOW_TOLERANCE_MS) {
      return { kind: 'stale', reason: 'window_mismatch' };
    }
  }
  if (expectation.requestedToMs != null) {
    const toMs = Date.parse(run.watermark_to);
    if (!Number.isFinite(toMs) || Math.abs(toMs - expectation.requestedToMs) > DEFAULT_WINDOW_TOLERANCE_MS) {
      return { kind: 'stale', reason: 'window_mismatch' };
    }
  }

  const startedAtMs = Date.parse(run.started_at);
  if (!Number.isFinite(startedAtMs) || run.started_at.startsWith('0001-01-01')) {
    return { kind: 'stale', reason: 'older_than_trigger' };
  }

  if (
    expectation.baselineStartedAtMs != null &&
    Number.isFinite(expectation.baselineStartedAtMs) &&
    startedAtMs < expectation.baselineStartedAtMs
  ) {
    return { kind: 'stale', reason: 'older_than_baseline' };
  }

  if (startedAtMs < expectation.triggeredAtMs - clockSkewMs) {
    return { kind: 'stale', reason: 'older_than_trigger' };
  }

  if (isRunningRunStatus(run.status)) {
    return { kind: 'running', result: candidate };
  }

  return { kind: 'ready', result: candidate };
}

export function sleepWithAbort(ms: number, signal?: AbortSignal): Promise<boolean> {
  if (signal?.aborted) return Promise.resolve(false);
  if (ms <= 0) return Promise.resolve(true);
  return new Promise((resolve) => {
    const onAbort = () => {
      clearTimeout(timer);
      resolve(false);
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve(true);
    }, ms);
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

export interface PollDreamProgress {
  attempt: number;
  maxAttempts: number;
  phase: 'waiting' | 'running';
  result?: DreamInspectResult;
}

export interface PollDreamOptions {
  fetchLatest: () => Promise<DreamInspectResult | null>;
  expectation: DreamPollExpectation;
  maxAttempts?: number;
  maxDurationMs?: number;
  initialDelayMs?: number;
  maxDelayMs?: number;
  backoffFactor?: number;
  signal?: AbortSignal;
  now?: () => number;
  sleep?: (ms: number, signal?: AbortSignal) => Promise<boolean>;
  onProgress?: (progress: PollDreamProgress) => void;
}

export type PollDreamOutcome =
  | { status: 'ready'; result: DreamInspectResult; attempts: number }
  | { status: 'running_timeout'; result: DreamInspectResult; attempts: number }
  | { status: 'timeout'; attempts: number; lastError?: string }
  | { status: 'aborted'; attempts: number };

export async function pollForTriggeredDream(options: PollDreamOptions): Promise<PollDreamOutcome> {
  const maxAttempts = Math.max(1, options.maxAttempts ?? DEFAULT_POLL_MAX_ATTEMPTS);
  const maxDurationMs = Math.max(0, options.maxDurationMs ?? DEFAULT_POLL_MAX_DURATION_MS);
  const initialDelayMs = Math.max(0, options.initialDelayMs ?? DEFAULT_POLL_INITIAL_DELAY_MS);
  const maxDelayMs = Math.max(initialDelayMs, options.maxDelayMs ?? DEFAULT_POLL_MAX_DELAY_MS);
  const backoffFactor = Math.max(1, options.backoffFactor ?? DEFAULT_POLL_BACKOFF_FACTOR);
  const now = options.now ?? (() => Date.now());
  const sleep = options.sleep ?? sleepWithAbort;
  const signal = options.signal;

  const deadlineMs = now() + maxDurationMs;
  let attempts = 0;
  let delayMs = initialDelayMs;
  let lastRunning: DreamInspectResult | null = null;
  let lastError: string | undefined;

  for (let attempt = 1; attempt <= maxAttempts; attempt += 1) {
    if (signal?.aborted) {
      return { status: 'aborted', attempts };
    }

    const remainingBeforeSleep = deadlineMs - now();
    if (attempt > 1 && remainingBeforeSleep <= 0) {
      break;
    }

    const waitMs = attempt === 1 ? Math.min(initialDelayMs, Math.max(0, remainingBeforeSleep)) : Math.min(delayMs, remainingBeforeSleep);
    if (waitMs > 0) {
      const ok = await sleep(waitMs, signal);
      if (!ok || signal?.aborted) {
        return { status: 'aborted', attempts };
      }
    }

    if (signal?.aborted) {
      return { status: 'aborted', attempts };
    }

    attempts = attempt;
    options.onProgress?.({
      attempt,
      maxAttempts,
      phase: lastRunning ? 'running' : 'waiting',
      result: lastRunning ?? undefined,
    });

    let res: DreamInspectResult | null = null;
    try {
      res = await options.fetchLatest();
      lastError = undefined;
    } catch (e) {
      lastError = e instanceof Error ? e.message : String(e);
    }

    if (signal?.aborted) {
      return { status: 'aborted', attempts };
    }

    const match = classifyPolledDreamRun(res, options.expectation);
    if (match.kind === 'ready') {
      return { status: 'ready', result: match.result, attempts };
    }
    if (match.kind === 'running') {
      lastRunning = match.result;
      options.onProgress?.({
        attempt,
        maxAttempts,
        phase: 'running',
        result: match.result,
      });
    }

    if (attempt < maxAttempts) {
      delayMs = Math.min(maxDelayMs, Math.round(delayMs * backoffFactor));
    }
  }

  if (signal?.aborted) {
    return { status: 'aborted', attempts };
  }
  if (lastRunning) {
    return { status: 'running_timeout', result: lastRunning, attempts };
  }
  return { status: 'timeout', attempts, lastError };
}
