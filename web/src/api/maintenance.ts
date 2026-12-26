export interface MaintenanceStatus {
  dream_runs: number;
  mask_lessons: number;
  candidate_facts: number;
  candidate_episodes: number;
  memory_edits: number;
  archive_proposals: number;
  needs_admin_review: boolean;
  next_reads: string[];
}

export interface PendingDream {
  dream_run_id: string;
  started_at: string;
  pending_count: number;
}

interface PendingPage {
  runs: PendingDream[];
  next_after_run_id?: string;
}

export function reviewCounts(status: MaintenanceStatus) {
  const memory = status.candidate_facts + status.candidate_episodes + status.memory_edits;
  const total = status.dream_runs + status.mask_lessons + status.archive_proposals + memory;
  if (![status.dream_runs, status.mask_lessons, status.archive_proposals, status.memory_edits,
    status.candidate_facts, status.candidate_episodes].every(n => Number.isSafeInteger(n) && n >= 0)) {
    throw new Error('待审统计不完整，请刷新。');
  }
  return { memory, total };
}

// Only fetch the lightweight index. Inspect the selected run separately.
export async function collectPendingDreams(read: (after?: string) => Promise<PendingPage>) {
  const runs = new Map<string, PendingDream>();
  let after: string | undefined;
  do {
    const page = await read(after);
    if (!Array.isArray(page?.runs)) throw new Error('梦境列表不完整，请刷新。');
    for (const run of page.runs) runs.set(run.dream_run_id, run);
    const next = page.next_after_run_id;
    if (next && (next <= (after ?? '') || !page.runs.length)) throw new Error('梦境列表分页异常，请刷新。');
    after = next;
  } while (after);
  return [...runs.values()];
}
