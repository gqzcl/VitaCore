import { McpClientError } from '../api/types';

export interface BatchPurgeFailure {
  code: string;
  message: string;
  isAuthError: boolean;
}

export interface BatchPurgeResult {
  succeeded: string[];
  failed: BatchPurgeFailure[];
  abortedByAuth: boolean;
}

/**
 * Returns true if the error indicates missing or insufficient admin credentials
 * so batch purging can abort early instead of repeating doomed requests.
 */
export function isBatchPurgeAuthError(err: unknown): boolean {
  if (err instanceof McpClientError && (err.kind === 'unauthorized' || err.kind === 'forbidden')) {
    return true;
  }
  const msg = err instanceof Error ? err.message : String(err);
  return /admin.*required|管理员/i.test(msg);
}

/**
 * Sequentially permanently deletes the given record codes, deduplicating and
 * preserving order, and stopping immediately on admin auth errors.
 */
export async function batchPurgeRecords(
  codes: string[],
  purgeOne: (code: string) => Promise<unknown>
): Promise<BatchPurgeResult> {
  const uniqueCodes: string[] = [];
  const seen = new Set<string>();
  for (const raw of codes) {
    const code = raw.trim();
    if (!code || seen.has(code)) continue;
    seen.add(code);
    uniqueCodes.push(code);
  }

  const succeeded: string[] = [];
  const failed: BatchPurgeFailure[] = [];
  let abortedByAuth = false;

  for (const code of uniqueCodes) {
    try {
      await purgeOne(code);
      succeeded.push(code);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      const isAuthError = isBatchPurgeAuthError(err);
      failed.push({ code, message, isAuthError });
      if (isAuthError) {
        abortedByAuth = true;
        break;
      }
    }
  }

  return { succeeded, failed, abortedByAuth };
}
