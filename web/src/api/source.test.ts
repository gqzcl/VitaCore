import { describe, expect, it, vi } from 'vitest';
import { LiveSource } from './source';
import { VitaCoreMcpClient } from './mcpClient';

describe('live memory ledger', () => {
  it('preserves filters, tenant and admin credentials and normalizes null lists', async () => {
    const fetchImpl = vi.fn(async (_url: RequestInfo | URL, _options?: RequestInit) =>
      Response.json({ episodes: null, edges: [{ edge_id: 'e' }] }));
    const client = new VitaCoreMcpClient({ fetchImpl });
    client.setApiKey('test-admin');
    const source = new LiveSource(client, '租户');
    const snap = await source.adminMemories({ q: '中文 & Go', limit: 25, include_quarantined: true });
    const [path, options] = fetchImpl.mock.calls[0];
    const url = new URL(String(path), 'http://localhost');
    expect(Object.fromEntries(url.searchParams)).toEqual({
      q: '中文 & Go', tenant_id: '租户', limit: '25', include_quarantined: 'true',
    });
    expect(new Headers(options?.headers).get('X-Admin-Api-Key')).toBe('test-admin');
    expect(snap.episodes).toEqual([]);
    expect(snap.candidate_facts).toEqual([]);
    expect(snap.edges).toEqual([{ edge_id: 'e' }]);
    await source.adminReviewProposal('p', 'reject');
    expect(JSON.parse(String(fetchImpl.mock.calls[1][1]?.body))).toEqual({
      tenant_id: '租户', proposal_id: 'p', action: 'reject',
    });
    await source.adminDeleteEpisode('e', true, '更正');
    expect(fetchImpl.mock.calls[2][1]?.method).toBe('DELETE');
    expect(new URL(String(fetchImpl.mock.calls[2][0]), url).searchParams.get('reason')).toBe('更正');
  });
});
