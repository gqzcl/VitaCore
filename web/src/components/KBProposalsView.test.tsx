// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { KBListProposalsResult, KBWriteProposal } from '../api/types';
import { KBProposalsView } from './KBProposalsView';

const sampleProposals: KBWriteProposal[] = [
  {
    proposal_id: 'p-rollback',
    tenant_id: 'default',
    action_type: 'rollback',
    target_record_code: 'TECH-0001',
    category_slug: 'tech',
    proposed_payload: { target_version: 1 },
    change_note: '回滚提案',
    proposer_actor: 'agent',
    source_trust_tier: 'assistant_derived',
    status: 'pending',
    created_at: '2026-12-03T10:00:00Z',
  },
  {
    proposal_id: 'p-delete',
    tenant_id: 'default',
    action_type: 'delete',
    target_record_code: 'TECH-0002',
    category_slug: 'tech',
    proposed_payload: { hard_delete: false },
    change_note: '软删除提案',
    proposer_actor: 'agent',
    source_trust_tier: 'assistant_derived',
    status: 'pending',
    created_at: '2026-12-03T10:01:00Z',
  },
  {
    proposal_id: 'p-link',
    tenant_id: 'default',
    action_type: 'link',
    target_record_code: 'TECH-0001',
    category_slug: 'tech',
    proposed_payload: { action: 'add', src_code: 'TECH-0001', dst_code: 'PROJ-0001' },
    change_note: '关联提案',
    proposer_actor: 'agent',
    source_trust_tier: 'assistant_derived',
    status: 'pending',
    created_at: '2026-12-03T10:02:00Z',
  },
];

describe('KBProposalsView', () => {
  afterEach(() => cleanup());

  it('renders rollback, delete, and link proposal action labels', async () => {
    const callTool = vi.fn(async () => ({
      result: { tenant_id: 'default', proposals: sampleProposals } satisfies KBListProposalsResult,
    }));
    const client = { callTool } as unknown as VitaCoreMcpClient;

    render(<KBProposalsView client={client} onReviewed={vi.fn()} />);

    await waitFor(() => expect(screen.getByText('回滚档案')).toBeTruthy());
    expect(screen.getByText('移入回收站')).toBeTruthy();
    expect(screen.getByText('变更关联')).toBeTruthy();
  });
});
