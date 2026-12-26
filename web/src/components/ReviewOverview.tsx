import { useEffect, useState } from 'react';
import type { VitaCtx } from '../App';
import { reviewCounts, type MaintenanceStatus } from '../api/maintenance';

export function ReviewOverview({ ctx }: { ctx: VitaCtx }) {
  const [status, setStatus] = useState<MaintenanceStatus | null>(null);
  const [failed, setFailed] = useState(false);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    let current = true;
    setStatus(null);
    setFailed(false);
    ctx.source.maintenance().then(value => {
      reviewCounts(value);
      if (current) setStatus(value);
    }).catch(() => { if (current) setFailed(true); });
    return () => { current = false; };
  }, [ctx.source, ctx.core, refresh]);

  return <section className="review-overview" aria-label="待审概况">
    <div className="card-h">待审概况
      <button className="link" type="button" onClick={() => setRefresh(n => n + 1)}>刷新</button>
    </div>
    {status ? <div className="review-counts">
      <a href="#/dream?pending=1">梦境 <b>{status.dream_runs} 批</b></a>
      <a href="#/canon?lessons=1">假面 <b>{status.mask_lessons} 条</b></a>
      <button type="button" onClick={() => ctx.openRecallTab('pending')}>记忆 <b>{reviewCounts(status).memory} 条</b></button>
      <a href="#/archive?view=proposals">档案 <b>{status.archive_proposals} 条</b></a>
    </div> : <p className="small" role="status">{failed ? '待审数量暂时不可用，请刷新重试。' : '正在核对各队列…'}</p>}
    {status?.needs_admin_review && <p className="small">记忆候选和档案提案需管理员确认。</p>}
  </section>;
}
