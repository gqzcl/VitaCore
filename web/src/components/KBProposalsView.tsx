import { useEffect, useState } from 'react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type {
  KBListProposalsResult,
  KBProposalActionType,
  KBProposalStatus,
  KBReviewProposalResult,
  KBWriteProposal,
} from '../api/types';
import { formatDateTime, safeJsonPretty } from '../utils/format';
import { ConfirmDialog } from './ConfirmDialog';
import { ErrorNotice } from './ErrorNotice';
import { StatusBadge } from './StatusBadge';

interface KBProposalsViewProps {
  client: VitaCoreMcpClient;
  tenant?: string;
  onReviewed: (result: KBReviewProposalResult) => void;
}

type ProposalAction = 'approve' | 'reject';
const ACTION_LABEL: Record<KBProposalActionType, string> = {
  create: '新建档案',
  update: '更新档案',
  append: '追加条目',
  rollback: '回滚档案',
  delete: '移入回收站',
  link: '变更关联',
};
const PROPOSAL_LIMIT = 100;

export function KBProposalsView({ client, tenant, onReviewed }: KBProposalsViewProps) {
  const [status, setStatus] = useState<KBProposalStatus | ''>('pending');
  const [proposals, setProposals] = useState<KBWriteProposal[]>([]);
  const [selected, setSelected] = useState('');
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [message, setMessage] = useState('');
  const [note, setNote] = useState('');
  const [action, setAction] = useState<ProposalAction | null>(null);
  const proposal = proposals.find((item) => item.proposal_id === selected);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError(null);
    void client.callTool<KBListProposalsResult>('kb_list_proposals', {
      tenant_id: tenant, status: status || undefined, limit: PROPOSAL_LIMIT,
    }, { signal: controller.signal }).then(({ result }) => {
      if (controller.signal.aborted) return;
      setProposals(result.proposals ?? []);
    }).catch((err: unknown) => {
      if (controller.signal.aborted) return;
      setProposals([]);
      setError(err);
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [client, tenant, status, revision]);

  const review = async () => {
    if (!proposal || !action || busy) return;
    setBusy(true);
    setError(null);
    setMessage('');
    try {
      const { result } = await client.callTool<KBReviewProposalResult>('kb_review_proposal', {
        tenant_id: tenant, proposal_id: proposal.proposal_id, action, review_note: note.trim() || undefined,
      });
      setMessage(result.proposal.status === 'approved' ? '提案已批准。' : '提案已驳回。');
      setNote('');
      if (status && status !== result.proposal.status) setSelected('');
      setRevision((value) => value + 1);
      onReviewed(result);
    } catch (err) {
      setError(err);
    } finally {
      setAction(null);
      setBusy(false);
    }
  };

  return (
    <section className="vc-card vc-kb-proposals" aria-labelledby="kb-proposal-title">
      <div className="vc-card__head">
        <h3 className="vc-card__title" id="kb-proposal-title">待审提案</h3>
        <div className="vc-actions">
          <select
            className="vc-select" aria-label="提案状态" value={status} disabled={busy}
            onChange={(event) => {
              setStatus(event.target.value as KBProposalStatus | '');
              setSelected('');
              setNote('');
              setProposals([]);
            }}
          >
            <option value="pending">待审核</option>
            <option value="approved">已批准</option>
            <option value="rejected">已驳回</option>
            <option value="">全部提案</option>
          </select>
          <button type="button" className="vc-btn vc-btn--secondary" disabled={busy || loading} onClick={() => setRevision((value) => value + 1)}>
            刷新提案
          </button>
        </div>
      </div>
      <ErrorNotice error={error} title="提案操作失败" />
      {message && <div className="vc-alert vc-alert--ok" role="status">{message}</div>}
      <div className="vc-kb-proposals__workspace" aria-busy={loading}>
        <div className="vc-list">
          {loading ? <div className="vc-empty">正在加载提案…</div> : !proposals.length ? <div className="vc-empty">当前筛选下没有提案。</div> :
            proposals.map((item) => (
              <button
                key={item.proposal_id}
                type="button"
                className={`vc-kb-item ${item.proposal_id === selected ? 'vc-kb-item--selected' : ''}`}
                disabled={busy}
                aria-pressed={item.proposal_id === selected}
                onClick={() => { setSelected(item.proposal_id); setNote(''); }}
              >
                <span className="vc-kb-item__top"><strong>{ACTION_LABEL[item.action_type] ?? item.action_type}</strong> <StatusBadge status={item.status} /></span>
                <span>{item.target_record_code || item.category_slug}</span>
                <span className="vc-small vc-muted">{formatDateTime(item.created_at)}</span>
              </button>
            ))}
        </div>
        {!loading && proposal && (
          <div className="vc-kb-management">
            <div className="vc-meta-row">
              <code className="vc-code-inline">{proposal.proposal_id}</code>
              <span>{proposal.proposer_actor}</span>
              <span>{proposal.source_trust_tier}</span>
              {proposal.decided_at && <time dateTime={proposal.decided_at}>审核于 {formatDateTime(proposal.decided_at)}</time>}
            </div>
            {proposal.change_note && <p>{proposal.change_note}</p>}
            <h4 className="vc-card__title">拟写入内容</h4>
            <pre className="vc-pre vc-kb-payload">{safeJsonPretty(proposal.proposed_payload)}</pre>
            {proposal.review_note && <p className="vc-kb-review-note">审核说明：{proposal.review_note}</p>}
            {proposal.status === 'pending' && (
              <>
                <label className="vc-field">
                  <span className="vc-field-label">审核说明（可选）</span>
                  <textarea className="vc-textarea" value={note} onChange={(event) => setNote(event.target.value)} disabled={busy} />
                </label>
                <div className="vc-actions">
                  <button type="button" className="vc-btn vc-btn--primary" disabled={busy} onClick={() => setAction('approve')}>批准</button>
                  <button type="button" className="vc-btn vc-btn--danger" disabled={busy} onClick={() => setAction('reject')}>驳回</button>
                </div>
              </>
            )}
          </div>
        )}
      </div>
      <ConfirmDialog
        open={action !== null}
        title={action === 'approve' ? '批准提案' : '驳回提案'}
        actionLabel={action === 'approve' ? '批准并应用' : '确认驳回'}
        impactItems={[
          `提案 ${proposal?.proposal_id ?? ''}`,
          action === 'approve' ? '将拟写入内容应用到档案库。' : '保留提案和审核决定。',
        ]}
        busy={busy}
        danger={action === 'reject'}
        onConfirm={() => void review()}
        onCancel={() => setAction(null)}
      />
    </section>
  );
}
