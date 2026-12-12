import { describe, expect, it, vi } from 'vitest';
import { McpClientError } from '../api/types';
import { batchPurgeRecords } from './kbTrashBatch';

describe('batchPurgeRecords', () => {
  it('purges all deduplicated codes in order on success', async () => {
    const purgeOne = vi.fn(async (_code: string) => ({ hard_delete: true }));
    const res = await batchPurgeRecords(['TECH-0001', 'TECH-0002', 'TECH-0001', ' TECH-0003 '], purgeOne);
    expect(purgeOne).toHaveBeenCalledTimes(3);
    expect(purgeOne.mock.calls.map((c) => c[0])).toEqual(['TECH-0001', 'TECH-0002', 'TECH-0003']);
    expect(res).toEqual({
      succeeded: ['TECH-0001', 'TECH-0002', 'TECH-0003'],
      failed: [],
      abortedByAuth: false,
    });
  });

  it('continues past non-auth failures and reports both succeeded and failed', async () => {
    const purgeOne = vi.fn(async (code: string) => {
      if (code === 'TECH-0002') throw new Error('record not found');
      return { hard_delete: true };
    });
    const res = await batchPurgeRecords(['TECH-0001', 'TECH-0002', 'TECH-0003'], purgeOne);
    expect(purgeOne).toHaveBeenCalledTimes(3);
    expect(res).toEqual({
      succeeded: ['TECH-0001', 'TECH-0003'],
      failed: [{ code: 'TECH-0002', message: 'record not found', isAuthError: false }],
      abortedByAuth: false,
    });
  });

  it('aborts immediately on forbidden McpClientError without calling remaining items', async () => {
    const purgeOne = vi.fn(async (code: string) => {
      if (code === 'TECH-0002') {
        throw new McpClientError('forbidden', 'forbidden');
      }
      return { hard_delete: true };
    });
    const res = await batchPurgeRecords(['TECH-0001', 'TECH-0002', 'TECH-0003'], purgeOne);
    expect(purgeOne).toHaveBeenCalledTimes(2);
    expect(res).toEqual({
      succeeded: ['TECH-0001'],
      failed: [{ code: 'TECH-0002', message: 'forbidden', isAuthError: true }],
      abortedByAuth: true,
    });
  });

  it('aborts immediately on tool_error with admin privileges required', async () => {
    const purgeOne = vi.fn(async () => {
      throw new McpClientError('tool_error', 'admin privileges required');
    });
    const res = await batchPurgeRecords(['TECH-0001', 'TECH-0002'], purgeOne);
    expect(purgeOne).toHaveBeenCalledTimes(1);
    expect(res).toEqual({
      succeeded: [],
      failed: [{ code: 'TECH-0001', message: 'admin privileges required', isAuthError: true }],
      abortedByAuth: true,
    });
  });

  it('returns empty result with zero calls for empty or whitespace input', async () => {
    const purgeOne = vi.fn(async () => ({ hard_delete: true }));
    const res = await batchPurgeRecords(['', '   '], purgeOne);
    expect(purgeOne).not.toHaveBeenCalled();
    expect(res).toEqual({
      succeeded: [],
      failed: [],
      abortedByAuth: false,
    });
  });
});
