import React, { useState } from 'react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { KBAppendEntryResult, KBEntryKind, KBRecordDetail, KBRecordEntry } from '../api/types';
import { formatDateTime } from '../utils/format';
import { KBMarkdown } from '../utils/kbMarkdown';
import { ErrorNotice } from './ErrorNotice';
import { StatusBadge } from './StatusBadge';

const ENTRY_KINDS: { value: KBEntryKind; label: string }[] = [
  { value: 'log', label: '日志' },
  { value: 'note', label: '备注' },
  { value: 'milestone', label: '里程碑' },
  { value: 'incident', label: '事件' },
];

interface KBTimelineProps {
  client: VitaCoreMcpClient;
  tenant?: string;
  detail: KBRecordDetail;
  onAppend: (entry: KBRecordEntry) => void;
  onSelectCode: (code: string) => void;
}

export function KBTimeline({ client, tenant, detail, onAppend, onSelectCode }: KBTimelineProps) {
  const [kind, setKind] = useState<KBEntryKind>('log');
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [message, setMessage] = useState('');
  const entries = [...(detail.entries ?? [])].sort((left, right) =>
    Date.parse(left.created_at) - Date.parse(right.created_at)
  );

  const append = async (event: React.FormEvent) => {
    event.preventDefault();
    if (busy || !text.trim()) return;
    setBusy(true);
    setError(null);
    setMessage('');
    try {
      const { result } = await client.callTool<KBAppendEntryResult>('kb_append_entry', {
        tenant_id: tenant,
        record_code: detail.record.record_code,
        entry_kind: kind,
        entry_text: text.trim(),
        author_actor: 'web_admin',
      });
      if (result.pending_review) {
        setMessage(`已提交待审提案${result.staged_proposal_id ? ` ${result.staged_proposal_id}` : ''}。`);
      } else if (result.entry) {
        onAppend(result.entry);
        setMessage(result.redacted_secrets ? `已追加条目，已脱敏 ${result.redacted_secrets} 处。` : '已追加条目。');
      } else {
        throw new Error('服务端未返回已追加的条目。请重新打开档案核对结果。');
      }
      setText('');
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="vc-kb-timeline" aria-label="档案时间线">
      <h4 className="vc-card__title">档案时间线 <span className="vc-muted">({entries.length})</span></h4>
      {entries.length ? (
        <ol className="vc-kb-timeline__items">
          {entries.map((entry) => (
            <li key={entry.entry_id} className="vc-kb-timeline__item">
              <div className="vc-meta-row">
                <StatusBadge status={entry.entry_kind} />
                <time dateTime={entry.created_at}>{formatDateTime(entry.created_at)}</time>
                <span>{entry.author_actor}</span>
              </div>
              <KBMarkdown content={entry.entry_text} onSelectCode={onSelectCode} />
            </li>
          ))}
        </ol>
      ) : <p className="vc-muted vc-small">暂无时间线条目。</p>}
      <ErrorNotice error={error} title="追加条目失败" />
      {message && <div className="vc-alert vc-alert--ok" role="status">{message}</div>}
      {!detail.record.deleted_at && (
        <form className="vc-kb-append" onSubmit={append}>
          <label className="vc-field">
            <span className="vc-field-label">追加类型</span>
            <select className="vc-select" value={kind} disabled={busy} onChange={(event) => setKind(event.target.value as KBEntryKind)}>
              {ENTRY_KINDS.map((entry) => <option key={entry.value} value={entry.value}>{entry.label}</option>)}
            </select>
          </label>
          <label className="vc-field">
            <span className="vc-field-label">条目内容</span>
            <textarea className="vc-textarea" rows={2} value={text} required disabled={busy} onChange={(event) => setText(event.target.value)} />
          </label>
          <button type="submit" className="vc-btn vc-btn--secondary" disabled={busy || !text.trim()}>
            {busy ? '追加中…' : '追加条目'}
          </button>
        </form>
      )}
    </section>
  );
}
