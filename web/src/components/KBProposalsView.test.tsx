// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { KBListProposalsResult, KBRecord, KBRecordWriteResult, KBReviewProposalResult, KBWriteProposal } from '../api/types';
import { KnowledgeBasePage } from '../pages/KnowledgeBasePage';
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

  it.each([false, true])('clears an open record after delete approval (applied payload: %s)', async (includesApplied) => {
    const proposal = sampleProposals[1];
    const record: KBRecord = {
      record_id: 'record-2', tenant_id: 'default', record_code: 'TECH-0002', category_slug: 'tech',
      title: '待删除的档案', summary: '', body_markdown: '档案正文', tags: [], status: 'active',
      scope_domain: 'knowledge', source_actor: 'user', source_trust_tier: 'user_explicit',
      current_version: 1, metadata: {}, embedding_model: '', has_embedding: false,
      created_at: proposal.created_at, updated_at: proposal.created_at,
    };
    const applied: KBRecordWriteResult | undefined = includesApplied
      ? { record, redacted_secrets: 0, embedded: false }
      : undefined;
    let approved = false;
    const callTool = vi.fn(async (name: string, _args: unknown) => {
      switch (name) {
        case 'kb_list_categories':
          return { result: { tenant_id: 'default', categories: [], top_tags: [] } };
        case 'kb_search':
          // Keep a stale hit visible to verify that approval also clears its selection.
          return { result: { total_count: 1, items: [{ record, score: 0, match_source: 'lexical', snippet: '' }] } };
        case 'kb_get_record':
          return { result: { record, outgoing_links: [], incoming_links: [], entries: [] } };
        case 'kb_list_proposals':
          return { result: { tenant_id: 'default', proposals: approved ? [] : [proposal] } };
        case 'kb_review_proposal':
          approved = true;
          return { result: { proposal: { ...proposal, status: 'approved' }, applied } satisfies KBReviewProposalResult };
        default:
          throw new Error(`Unexpected tool call ${name}`);
      }
    });
    render(<KnowledgeBasePage client={{ callTool } as unknown as VitaCoreMcpClient} tenantOverride="" />);

    const rowName = /待删除的档案/;
    const detail = () => within(screen.getByRole('region', { name: '档案详情' }));
    fireEvent.click(await screen.findByRole('button', { name: rowName }));
    expect(await detail().findByRole('heading', { name: '待删除的档案' })).toBeTruthy();
    expect(screen.getByRole('button', { name: rowName }).classList.contains('vc-kb-item--selected')).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: '待审提案' }));
    fireEvent.click(await screen.findByRole('button', { name: /移入回收站.*TECH-0002/ }));
    fireEvent.click(screen.getByRole('button', { name: '批准' }));
    fireEvent.click(screen.getByRole('button', { name: '批准并应用' }));

    expect(await screen.findByText('提案已批准。')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '列表索引' }));
    expect(await detail().findByText(/在左侧点击任意档案即可查阅正文/)).toBeTruthy();
    expect((await screen.findByRole('button', { name: rowName })).classList.contains('vc-kb-item--selected')).toBe(false);
    expect(callTool.mock.calls.filter(([name]) => name === 'kb_get_record')).toHaveLength(1);
    expect(callTool.mock.calls.filter(([name]) => name === 'kb_search')).toHaveLength(2);
  });
});
