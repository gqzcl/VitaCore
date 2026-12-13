import { useState } from 'react';
import type { VitaCtx } from '../App';
import type { EvidenceRelation, ReflectSynthesisResult } from '../api/types';
import { ConfirmDialog } from './ConfirmDialog';
import { Citations, defaultRange, evidenceDate, Observations, RangeInputs, scopeLabel, searchOptions, WindowLabel } from './MemoryEvidence';

const strategies: Record<string, string> = {
  topic: '主题匹配', neighbors_and_causes: '邻近事件与因果', history_and_counterevidence: '历史版本与反例',
};

const relations: Record<string, string> = {
  before: '时间先后', value_changed: '取值变化', reported_cause: '记录所述原因', denied_cause: '已否认的因果',
  possible_chain: '可能的关联链', pending_conflict: '待裁决', causal_disagreement: '因果分歧', directive_disagreement: '要求相反',
};

export function ReflectionPanel({ ctx }: { ctx: VitaCtx }) {
  const [topic, setTopic] = useState('');
  const [fields, setFields] = useState(defaultRange);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<ReflectSynthesisResult | null>(null);
  const [requestedStage, setRequestedStage] = useState(false);

  async function run(stage: boolean) {
    setError('');
    try {
      const options = searchOptions(fields);
      setBusy(true);
      const response = await ctx.source.reflect(topic.trim(), ctx.mode, { ...options, read_only: !stage });
      setResult(response);
      setRequestedStage(stage);
      if (response.staged_proposal_id) ctx.reloadCore();
    } catch (reason) {
      const message = reason instanceof Error ? reason.message : String(reason);
      setError(message.includes('reflection quota exceeded') ? '本租户的复盘额度已用完，请在上次复盘一分钟后重试。' : message);
    } finally {
      setBusy(false);
      setConfirm(false);
    }
  }

  return <>
    <form className="ask" onSubmit={(event) => { event.preventDefault(); void run(false); }}>
      <label htmlFor="reflect-topic">想复盘哪件事？</label>
      <div className="ask-line">
        <input id="reflect-topic" value={topic} required onChange={(event) => setTopic(event.target.value)} placeholder="输入原记录里的短语，如：连接失败" />
        <button className="btn-ink" disabled={busy || !topic.trim()}>{busy ? '复盘中…' : '只读复盘'}</button>
      </div>
      <div className="recall-controls">
        <RangeInputs ctx={ctx} fields={fields} change={setFields} reflection />
        <button type="button" className="stage-btn" disabled={busy || !topic.trim() || ctx.source.kind === 'specimen'}
          onClick={() => {
            try {
              searchOptions(fields);
              setError('');
              setConfirm(true);
            } catch (reason) {
              setError(reason instanceof Error ? reason.message : String(reason));
            }
          }}>复盘并尝试暂存提案</button>
      </div>
      <p className="small">首轮按原文匹配，不解析相对日期。每租户每分钟一次，含只读。暂存会重新检索，不会直接改写心智模型。</p>
    </form>
    <ConfirmDialog open={confirm} busy={busy} title="复盘并尝试暂存提案"
      summary={'在' + (fields.scope ? scopeLabel(fields.scope) + '域' : '当前情境允许的域') + '复盘「' + topic.trim() + '」。证据充分、同域且没有检出分歧时，将创建一条待审提案。'}
      details={fields.period === 'window' ? [fields.start + ' 至 ' + fields.end + '（不含）'] : []}
      confirmLabel="确认复盘并尝试暂存" onCancel={() => setConfirm(false)} onConfirm={() => void run(true)} />
    {error && <div role="alert" className="err-box">{error}</div>}
    {error && result && <p className="small">以下保留上一次成功的复盘结果。</p>}
    {result && <ReflectionReport result={result} requestedStage={requestedStage} openPending={() => ctx.openRecallTab('pending')} />}
  </>;
}

function ReflectionReport({ result, requestedStage, openPending }: {
  result: ReflectSynthesisResult; requestedStage: boolean; openPending: () => void;
}) {
  const sources = result.evidence ?? [];
  const links = (items: EvidenceRelation[]) => items.map((item, index) => (
    <div className="finding" key={index}>
      <b>{scopeLabel(item.scope_domain)} · {relations[item.kind] ?? item.kind}</b>
      {[item.from, item.via, item.to].filter(Boolean).join(item.kind === 'directive_disagreement' ? ' / ' : ' → ')}
      <Citations ids={item.evidence_ids} sources={sources} />
    </div>
  ));
  return <article className="ask reflection-report">
    <h3>{result.topic} <small>{sources.length} 条证据 · {result.conflicts?.length ?? 0} 处分歧</small></h3>
    <WindowLabel range={result.time_window} />
    <div className="rounds">
      {result.rounds?.map((round, index) => <span key={round.strategy}>
        {index + 1}. {strategies[round.strategy] ?? round.strategy} <b>+{round.added}</b>
      </span>)}
    </div>
    {result.staged_proposal_id ?
      <p>已暂存 <code>{result.staged_proposal_id}</code> <button type="button" className="stage-btn" onClick={openPending}>查看待审队列 →</button></p> :
      <p className="small">{requestedStage ? '未暂存：需要同域的事实与事件或跨会话观察，且没有分歧。' : '只读结果 · 未创建提案'}</p>}
    {!sources.length && <p>{result.synthesized || '当前情境没有可引用的证据。'} 请检查记忆域、时间区间或缩短主题。</p>}
    {!!result.conflicts?.length && <section className="evidence-section disputes"><h3>需要核对的分歧</h3>{links(result.conflicts)}</section>}
    <Observations items={result.observations} sources={sources} />
    {!!result.relations?.length && <section className="evidence-section">
      <h3>时间与因果 <small>先后不代表因果，记录中的说法不等于已证实</small></h3>
      {links(result.relations)}
    </section>}
    {!!sources.length && <>
      <section className="evidence-section">
        <h3>原始证据</h3>
        {sources.map((source, index) => <div className="finding" key={source.id} tabIndex={-1} id={'evidence-' + source.id}>
          <b>[{index + 1}] {scopeLabel(source.scope_domain)} · {source.kind === 'episode' ? '事件' : '事实'}</b>
          <small>{evidenceDate(source)} · {source.source_trust_tier}</small>
          <p>{source.content}</p>
          <small className="mono">{source.id}</small>
        </div>)}
      </section>
      <details><summary>查看综合原文</summary><p>{result.synthesized}</p></details>
    </>}
  </article>;
}
