import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { VitaCtx } from '../App';
import type { DreamInspectResult, DreamProposalView } from '../api/types';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { SPECIMEN_DREAM } from '../data/specimen';

type Stage = 'all' | 'light' | 'rem' | 'deep';
type ActionKind = 'accept' | 'partial_accept' | 'reject' | 'trigger';

const ACTION_NAME: Record<string, string> = {
  merge_episodes: '合并重复情景',
  create_rule: '蒸馏 L3 规则',
  update_mental_model: '更新心智模型',
  archive_episode: '遗忘沉底归档',
  promote_l1_edge: '晋升 L1 事实边',
};

const STAGE_LABEL: Record<Stage, string> = {
  all: '全部阶段',
  light: 'Light · 扫描与去重',
  rem: 'REM · 聚类蒸馏 + 原文核验',
  deep: 'Deep · 污点/OpenClaw 门控 · 遗忘',
};

const STATUS_ZH: Record<string, string> = {
  awaiting_review: '等待审阅',
  accepted: '已全部批准',
  partially_accepted: '已部分批准',
  rejected: '已驳回',
};

function fmtWindow(from: string, to: string) {
  const f = new Date(from);
  const t = new Date(to);
  if (Number.isNaN(f.getTime()) || Number.isNaN(t.getTime())) return `${from} → ${to}`;
  const md = (d: Date) => `${d.getMonth() + 1}.${d.getDate()} ${String(d.getHours()).padStart(2, '0')}:00`;
  return `${md(f)} → ${md(t)}`;
}

function renderInlineBold(line: string) {
  const parts = line.split(/(\*\*[^*]+\*\*)/g);
  return parts.map((p, idx) =>
    p.startsWith('**') && p.endsWith('**') ? (
      <strong key={idx}>{p.slice(2, -2)}</strong>
    ) : (
      <Fragment key={idx}>{p}</Fragment>
    )
  );
}

function DiaryBlocks({ text }: { text: string }) {
  const blocks = text.split(/\n{2,}/).map((b) => b.trim()).filter(Boolean);
  return (
    <div className="diary-body">
      {blocks.map((block, idx) => {
        if (block.startsWith('# ')) return <h3 key={idx}>{block.slice(2)}</h3>;
        if (block.startsWith('## ')) return <h4 key={idx}>{block.slice(3)}</h4>;
        return <p key={idx}>{renderInlineBold(block)}</p>;
      })}
    </div>
  );
}

function stateEntries(val: unknown): Array<[string, string]> {
  if (!val || typeof val !== 'object') return [];
  return Object.entries(val as Record<string, unknown>).map(([k, v]) => [
    k,
    typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean' ? String(v) : JSON.stringify(v),
  ]);
}

export function DreamRoom({ ctx }: { ctx: VitaCtx }) {
  const [dream, setDream] = useState<DreamInspectResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [stage, setStage] = useState<Stage>('all');
  const [view, setView] = useState<'proposals' | 'diff'>('proposals');
  const [runIdQuery, setRunIdQuery] = useState('');
  const [winFrom, setWinFrom] = useState('');
  const [winTo, setWinTo] = useState('');
  const [rawDiary, setRawDiary] = useState<string | null>(null);
  const [excluded, setExcluded] = useState<Set<string>>(() => new Set());
  const [confirm, setConfirm] = useState<ActionKind | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [err, setErr] = useState('');
  const reqIdRef = useRef(0);

  const load = useCallback(async (targetRunId = runIdQuery) => {
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setErr('');
    try {
      const res = await ctx.source.dream(targetRunId);
      if (reqId !== reqIdRef.current) return;
      setDream(res ? structuredClone(res) : null);
      setExcluded(new Set());
      setConfirm(null);
    } catch (e) {
      if (reqId !== reqIdRef.current) return;
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      if (reqId === reqIdRef.current) setLoading(false);
    }
  }, [ctx.source, runIdQuery]);

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ctx.source, ctx.mode]);

  const proposals = useMemo(() => dream?.proposals ?? [], [dream]);
  const filtered = useMemo(
    () => (stage === 'all' ? proposals : proposals.filter((p) => p.phase === stage)),
    [proposals, stage]
  );

  const reviewable = proposals.filter((p) => p.decision === 'pending');
  const gatedCount = proposals.filter((p) => p.decision === 'gated').length;
  const approvedCount = reviewable.filter((p) => !excluded.has(p.proposal_id)).length;
  const excludedCount = reviewable.filter((p) => excluded.has(p.proposal_id)).length;

  const toggleExclude = (id: string) => {
    setExcluded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const execute = async (kind: ActionKind) => {
    setBusy(true);
    setErr('');
    setNotice('');
    try {
      if (kind === 'trigger') {
        const jobId = await ctx.source.triggerDream(winFrom, winTo);
        setNotice(`已入队做梦任务（job ${jobId}）。Worker 会在后台完成 Light → REM → Deep 三阶段。`);
        setConfirm(null);
        return;
      }
      if (!dream) return;
      const excludeList = Array.from(excluded);
      await ctx.source.decideDream(dream.run.dream_run_id, kind, excludeList);
      if (ctx.source.kind === 'specimen') {
        setDream((prev) =>
          prev
            ? {
                ...prev,
                run: {
                  ...prev.run,
                  status: kind === 'accept' ? 'accepted' : kind === 'partial_accept' ? 'partially_accepted' : 'rejected',
                  decided_at: new Date().toISOString(),
                },
                proposals: (prev.proposals ?? []).map((p) => {
                  if (p.decision !== 'pending') return p;
                  if (kind === 'reject') return { ...p, decision: 'rejected' };
                  if (kind === 'partial_accept' && excluded.has(p.proposal_id)) return { ...p, decision: 'rejected' };
                  return { ...p, decision: 'accepted' };
                }),
              }
            : null
        );
        setNotice(`样本演示：已完成 ${kind} 决策，页面状态已更新。`);
      } else {
        setNotice(`已提交 ${kind} 决策，单事务落库生效。`);
        await load();
      }
      setConfirm(null);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const counts = {
    all: proposals.length,
    light: proposals.filter((p) => p.phase === 'light').length,
    rem: proposals.filter((p) => p.phase === 'rem').length,
    deep: proposals.filter((p) => p.phase === 'deep').length,
  };

  return (
    <div className="dream-room">
      <header className="dream-head">
        <div>
          <div className="eyebrow">夜间整理 · Light → REM → Deep · 离线只读 Diff 审阅</div>
          <h1>今夜的梦，醒来之后由你拍板</h1>
          {dream && (
            <div className="dream-meta">
              <span className="badge">{STATUS_ZH[dream.run.status] ?? dream.run.status}</span>
              <code>{dream.run.dream_run_id}</code>
              <span>窗口 {fmtWindow(dream.run.watermark_from, dream.run.watermark_to)}</span>
            </div>
          )}
        </div>
        <div className="dream-actions">
          {ctx.source.kind === 'specimen' && dream?.run.status !== 'awaiting_review' && (
            <button type="button" className="btn-ghost" onClick={() => setDream(structuredClone(SPECIMEN_DREAM))}>
              重置样本梦境
            </button>
          )}
          <button type="button" className="btn-ghost" onClick={() => void load()} disabled={loading}>
            刷新
          </button>
          <button
            type="button"
            className="btn-ghost"
            onClick={async () => {
              if (rawDiary !== null) {
                setRawDiary(null);
                return;
              }
              try {
                const r = await ctx.source.readResource('memory://dreams/latest-diary');
                setRawDiary(r.text);
              } catch (e) {
                setErr(e instanceof Error ? e.message : String(e));
              }
            }}
          >
            {rawDiary !== null ? '收起日记资源' : 'latest-diary 资源'}
          </button>
          <button type="button" className="btn-ink" onClick={() => setConfirm('trigger')} disabled={busy || ctx.mode === 'incognito'}>
            入队一次做梦
          </button>
        </div>
      </header>

      <form
        className="dream-lookup"
        onSubmit={(e) => {
          e.preventDefault();
          void load(runIdQuery);
        }}
      >
        <input
          value={runIdQuery}
          onChange={(e) => setRunIdQuery(e.target.value)}
          placeholder="按 dream_run_id 检索历史做梦运行（留空即取最新）"
          aria-label="按 dream_run_id 检索"
        />
        <button type="submit" className="btn-ghost" disabled={loading}>
          查询运行
        </button>
        {runIdQuery && (
          <button
            type="button"
            className="link"
            onClick={() => {
              setRunIdQuery('');
              void load('');
            }}
          >
            回到最新
          </button>
        )}
      </form>

      {rawDiary !== null && <pre className="res-inline">{rawDiary}</pre>}

      {confirm === 'trigger' && (
        <div className="confirm-strip">
          <div className="trigger-opts">
            <span>将向 PostgreSQL <code>memory_jobs</code> 队列推入一次异步做梦任务（可选指定 RFC3339 时间窗）。</span>
            <div className="form-row-2">
              <input value={winFrom} onChange={(e) => setWinFrom(e.target.value)} placeholder="from (RFC3339，可选)" />
              <input value={winTo} onChange={(e) => setWinTo(e.target.value)} placeholder="to (RFC3339，可选)" />
            </div>
          </div>
          <div>
            <button type="button" className="btn-ghost" onClick={() => setConfirm(null)}>取消</button>
            <button type="button" className="btn-ink" onClick={() => void execute('trigger')} disabled={busy}>确认入队</button>
          </div>
        </div>
      )}

      {notice && <div className="notice-box">{notice}</div>}
      {err && <div className="err-box">{err}</div>}

      {loading ? (
        <div className="dream-empty">正在读取梦境档案…</div>
      ) : !dream ? (
        <div className="dream-empty">
          <h3>此刻没有待审的梦</h3>
          <p>
            {ctx.mode.startsWith('work') || ctx.mode === 'incognito'
              ? '当前处于工作 / 无痕模式，dream_inspect 与个人日记被 MemDrift 边界自动屏蔽。'
              : '还没有生成做梦运行记录，或数据库尚处于初始状态。你可以点右上角「入队一次做梦」手动触发。'}
          </p>
        </div>
      ) : (
        <>
          <div className="stage-bar" role="tablist" aria-label="做梦三阶段筛选">
            {(['all', 'light', 'rem', 'deep'] as Stage[]).map((s) => (
              <button type="button" key={s} role="tab" aria-selected={stage === s} className={stage === s ? 'on' : ''} onClick={() => setStage(s)}>
                <span>{STAGE_LABEL[s]}</span>
                <b>{counts[s]}</b>
              </button>
            ))}
          </div>

          <div className="dream-spread">
            <article className="diary-sheet">
              <header className="diary-head">
                <div>
                  <span className="mono">DREAMS.md</span>
                  <h2>梦境日记</h2>
                </div>
                <span className="human-only-badge">仅限人类阅读 · 严禁注入 LLM</span>
              </header>
              {dream.narrative_diary ? (
                <DiaryBlocks text={dream.narrative_diary} />
              ) : (
                <p className="small">本次做梦未生成叙事日记。</p>
              )}
              <footer className="diary-foot">
                Deep 阶段结构性剔除 <code>external_untrusted</code> 与 <code>system_runtime</code> 污点记忆；OpenClaw 六维门控默认要求综合分 ≥ 0.78、召回 ≥ 3 次、独立查询 ≥ 2 次。
              </footer>
            </article>

            <section className="proposals-pane">
              <div className="panel-h">
                <span>待审提案 · dream_proposals ({filtered.length})</span>
                <div className="seg">
                  <button type="button" className={view === 'proposals' ? 'on' : ''} onClick={() => setView('proposals')}>提案卡片</button>
                  <button type="button" className={view === 'diff' ? 'on' : ''} onClick={() => setView('diff')}>Unified Diff</button>
                </div>
              </div>

              {view === 'diff' ? (
                <pre className="diff-view">
                  {(dream.unified_diff_md || '').split('\n').map((line, i) => {
                    const cls = line.startsWith('+') && !line.startsWith('+++')
                      ? 'diff-add'
                      : line.startsWith('-') && !line.startsWith('---')
                        ? 'diff-del'
                        : line.startsWith('@@')
                          ? 'diff-hunk'
                          : '';
                    return (
                      <div key={i} className={cls}>
                        {line || ' '}
                      </div>
                    );
                  })}
                </pre>
              ) : (
                <div className="proposal-list">
                  {filtered.map((p) => (
                    <ProposalCard
                      key={p.proposal_id}
                      p={p}
                      canReview={dream.run.status === 'awaiting_review'}
                      excluded={excluded.has(p.proposal_id)}
                      onToggle={() => toggleExclude(p.proposal_id)}
                    />
                  ))}
                </div>
              )}

              {dream.run.status === 'awaiting_review' && (
                <div className="decision-wrap">
                  <div className="decision-bar">
                    <span className="mono">
                      批准 <b>{approvedCount}</b> · 排除 <b>{excludedCount}</b> · 门控拦截 <b>{gatedCount}</b>
                    </span>
                    <div className="decision-btns">
                      <button type="button" className="btn-ghost" onClick={() => setConfirm('reject')} disabled={busy}>
                        整轮驳回
                      </button>
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() => setConfirm('partial_accept')}
                        disabled={busy || excludedCount === 0}
                        title={excludedCount === 0 ? '先在上方排除至少 1 条提案以启用部分批准' : undefined}
                      >
                        部分批准
                      </button>
                      <button type="button" className="btn-ink" onClick={() => setConfirm('accept')} disabled={busy}>
                        全部批准
                      </button>
                    </div>
                  </div>
                </div>
              )}

              <ConfirmDialog
                open={Boolean(confirm && confirm !== 'trigger')}
                danger={confirm === 'reject'}
                busy={busy}
                title={
                  confirm === 'accept'
                    ? '确认全部批准做梦提案'
                    : confirm === 'partial_accept'
                      ? '确认部分批准做梦提案'
                      : '确认驳回本轮做梦提案'
                }
                summary={
                  confirm === 'accept'
                    ? `将批准全部 ${reviewable.length} 条可审提案（门控拦截的 ${gatedCount} 条不会晋升）。`
                    : confirm === 'partial_accept'
                      ? `将批准 ${approvedCount} 条，排除 ${excludedCount} 条。`
                      : '将驳回本轮全部待审提案，记忆库保持原样。'
                }
                details={
                  ctx.source.kind === 'live'
                    ? ['需人类管理员权限 PAVO_ADMIN_API_KEY。', '若需回滚可执行 pavo dream rollback <dream-run-id>。']
                    : undefined
                }
                confirmLabel="确认执行"
                onConfirm={() => confirm && confirm !== 'trigger' && void execute(confirm)}
                onCancel={() => setConfirm(null)}
              />
            </section>
          </div>
        </>
      )}
    </div>
  );
}

function ProposalCard(props: {
  p: DreamProposalView;
  canReview: boolean;
  excluded: boolean;
  onToggle: () => void;
}) {
  const { p, canReview, excluded, onToggle } = props;
  const isGated = p.decision === 'gated';
  const before = stateEntries(p.before_state);
  const after = stateEntries(p.after_state);

  return (
    <article className={`proposal-card ${isGated ? 'gated' : ''} ${excluded ? 'excluded' : ''}`}>
      <header className="pc-head">
        <div className="pc-tags">
          <span className={`phase-pill p-${p.phase}`}>{p.phase.toUpperCase()}</span>
          <b>{ACTION_NAME[p.action_type] ?? p.action_type}</b>
          <code>{p.target_table}</code>
          <span className={`risk r-${p.risk_level}`}>{p.risk_level}</span>
        </div>
        {isGated ? (
          <span className="gated-stamp">门控拦截 · 未通过</span>
        ) : canReview && p.decision === 'pending' ? (
          <button type="button" className={`pick-btn ${excluded ? 'off' : 'on'}`} onClick={onToggle}>
            {excluded ? '✕ 本轮排除' : '✓ 纳入批准'}
          </button>
        ) : (
          <span className="badge">{p.decision}</span>
        )}
      </header>

      <div className="pc-diff">
        {before.map(([k, v]) => (
          <div key={`b-${k}`} className="pc-kv del">
            <span>− {k}</span>
            <p>{v}</p>
          </div>
        ))}
        {after.map(([k, v]) => (
          <div key={`a-${k}`} className="pc-kv add">
            <span>+ {k}</span>
            <p>{v}</p>
          </div>
        ))}
      </div>

      {p.evidence_quotes && p.evidence_quotes.length > 0 && (
        <div className="pc-quotes">
          {p.evidence_quotes.map((q, i) => (
            <span key={i}>「{q}」</span>
          ))}
        </div>
      )}
    </article>
  );
}
