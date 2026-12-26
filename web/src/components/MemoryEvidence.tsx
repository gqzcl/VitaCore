import { useState } from 'react';
import type { VitaCtx } from '../App';
import type { EvidenceTime, MemoryItem, Observation, RecallOptions, SearchRange } from '../api/types';
import { modesFromOverview, SCOPES } from '../data/model';

export const defaultRange = { scope: '', period: 'auto', start: '', end: '', anchor: '' };
type RangeFields = typeof defaultRange;

function timestamp(value: string) {
  const date = new Date(value);
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d$/.test(value) || !Number.isFinite(date.getTime()) ||
      date.getHours() !== Number(value.slice(11, 13))) throw new Error('请填写有效的本地日期和时间。');
  const offset = -date.getTimezoneOffset();
  const hours = String(Math.floor(Math.abs(offset) / 60)).padStart(2, '0');
  const minutes = String(Math.abs(offset) % 60).padStart(2, '0');
  return value + ':00' + (offset < 0 ? '-' : '+') + hours + ':' + minutes;
}

export function searchOptions(fields: RangeFields): RecallOptions {
  const options: RecallOptions = {};
  if (fields.scope) options.scopes = [fields.scope];
  if (fields.period === 'anchor') options.query_timestamp = timestamp(fields.anchor);
  if (fields.period === 'window') {
    const start = timestamp(fields.start);
    const end = timestamp(fields.end);
    if (Date.parse(start) >= Date.parse(end)) throw new Error('结束时间必须晚于开始时间。');
    options.time_window = { start, end };
  }
  return options;
}

export function RangeInputs({ ctx, fields, change, reflection }: {
  ctx: VitaCtx;
  fields: RangeFields;
  change: (fields: RangeFields) => void;
  reflection?: boolean;
}) {
  const mode = modesFromOverview(ctx.personaOverview).find((face) => face.id === ctx.mode);
  const update = (key: keyof RangeFields, value: string) => change({ ...fields, [key]: value });
  const dateInput = (key: 'start' | 'end' | 'anchor', label: string) => (
    <label>{label}<input type="datetime-local" required value={fields[key]} onChange={(event) => update(key, event.target.value)} /></label>
  );
  return (
    <>
      <label>记忆标签
        <select value={fields.scope} onChange={(event) => update('scope', event.target.value)}>
          <option value="">当前情境全部</option>
          {SCOPES.map(({ id, label }) => (
            <option key={id} value={id} disabled={mode?.isolation === 'incognito' || mode?.blocked.includes(id)}>{label}</option>
          ))}
        </select>
      </label>
      <label>时间
        <select value={fields.period} onChange={(event) => update('period', event.target.value)}>
          <option value="auto">{reflection ? '不限时间' : '自动识别'}</option>
          {!reflection && <option value="anchor">指定相对日期基准</option>}
          <option value="window">指定区间</option>
        </select>
      </label>
      {fields.period === 'anchor' && dateInput('anchor', '参考时间')}
      {fields.period === 'window' && <>{dateInput('start', '开始（含）')}{dateInput('end', '结束（不含）')}</>}
      {fields.period !== 'auto' && <small>{Intl.DateTimeFormat().resolvedOptions().timeZone}</small>}
    </>
  );
}

const localTime = (value: string) => new Date(value).toLocaleString('zh-CN', { hour12: false });
export const scopeLabel = (scope: string) => SCOPES.find((entry) => entry.id === scope)?.label ?? scope;

export function WindowLabel({ range }: { range?: SearchRange['time_window'] }) {
  return range && <span>本地时间 · {localTime(range.start)} 至 {localTime(range.end)}（不含）</span>;
}

export function evidenceDate(item: EvidenceTime) {
  if (item.occurred_at) return localTime(item.occurred_at);
  if (item.valid_from) return '有效期 ' + localTime(item.valid_from) + ' 至 ' + (item.valid_to ? localTime(item.valid_to) : '未设上限');
  return '';
}

export function TraceLine({ trace }: { trace: NonNullable<MemoryItem['trace']> }) {
  const ranks = { 词法: trace.lexical_rank, 语义: trace.semantic_rank, 图谱: trace.graph_rank, 时间: trace.temporal_rank };
  return <div className="trace-line mono">
    {Object.entries(ranks).map(([name, rank]) => rank ? <span key={name}>{name} #{rank}</span> : null)}
    <span>RRF {trace.rrf.toFixed(6)} × 权重 {trace.modulation.toFixed(4)}</span>
  </div>;
}

type SourceRef = { id: string };
export function focusEvidence(id: string, sources: SourceRef[], root: Pick<Document, 'getElementById'> = document) {
  if (!sources.some(source => source.id === id)) return false;
  const target = root.getElementById('evidence-' + id);
  if (!target || !target.isConnected) return false;
  target.focus({ preventScroll: true });
  target.scrollIntoView({ block: 'center', behavior: 'auto' });
  if (typeof matchMedia === 'function' && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
    target.animate?.([{ boxShadow: '0 0 0 5px var(--accent)' }, { boxShadow: 'none' }], { duration: 900 });
  }
  return true;
}

export function Citations({ ids, sources }: { ids: string[]; sources: SourceRef[] }) {
  const [missing, setMissing] = useState('');
  return <>{[...new Set(ids)].map((id) => {
    const index = sources.findIndex((item) => item.id === id);
    if (index < 0) return <small key={id}>依据不在当前结果中</small>;
    return <button type="button" className="cite" key={id} title={id} aria-label={'定位证据 ' + (index + 1)}
      onClick={() => setMissing(focusEvidence(id, sources) ? '' : id)}>[{index + 1}]</button>;
  })}{missing && ids.includes(missing) && <small role="status">目标已失效，请重新查询</small>}</>;
}

function Timeline({ item, sources }: { item: Observation; sources?: SourceRef[] }) {
  const steps = item.steps ?? [];
  const preview = steps.filter(step => step.label === '结果' || step.label === '后续');
  return <details className="thread-card">
    <summary>
      <strong>{item.topic?.trim() || '跨会话时间线'}</strong>
      <small>{scopeLabel(item.scope_domain)} · {steps.length} 条记录</small>
      <span className="thread-action" aria-hidden="true" />
      {preview.map(step => <span key={step.label} className="thread-preview">{step.label} · {step.text}</span>)}
    </summary>
    {(item.basis || item.confidence) ? <p className="thread-basis">
      {item.basis && <span>归组依据 · {item.basis}</span>}
      {!!item.confidence && <span title="规则匹配分，并非统计概率">置信度 {item.confidence}/100</span>}
    </p> : null}
    <ol>
      {steps.map((step, i) => <li key={i} data-facet={step.label}>
        <time>{step.date}</time><b>{step.label}</b>
        <span>{step.text}{' '}{sources ?
          <Citations ids={[step.evidence_id]} sources={sources} /> :
          <small>[{item.evidence_ids.indexOf(step.evidence_id) + 1}]</small>}</span>
      </li>)}
    </ol>
    {!sources && <details><summary>来源记录 · {item.evidence_ids.length}</summary>
      {item.evidence_ids.map((id, i) => <div key={id} className="mono">[{i + 1}] {id}</div>)}</details>}
  </details>;
}

export function Observations({ items, sources }: { items?: Observation[]; sources?: SourceRef[] }) {
  const visible = items?.flatMap(item => {
    if (!item.steps) return item.summary?.trim() ? [item] : [];
    if (!Array.isArray(item.steps) || !Array.isArray(item.evidence_ids) ||
        (sources && !item.evidence_ids.every(id => sources.some(s => s.id === id)))) return [];
    const steps = item.steps.filter(step => typeof step?.text === 'string' && step.text.trim() &&
      typeof step.label === 'string' && step.label.trim() && typeof step.date === 'string' && item.evidence_ids.includes(step.evidence_id));
    return steps.length ? [{ ...item, steps }] : [];
  });
  if (!visible?.length) return null;
  return <section className="evidence-section">
    <h3>跨会话观察 <small>仅供参考</small></h3>
    {visible.map((item, index) => item.steps ?
      <Timeline key={item.evidence_ids.join('/')} item={item} sources={sources} /> :
      <div key={index} className="finding">
        <b>{scopeLabel(item.scope_domain)}</b> <span style={{ whiteSpace: 'pre-line' }}>{item.summary}</span>{' '}
        {sources ? <Citations ids={item.evidence_ids} sources={sources} /> :
          !!item.evidence_ids.length && <details><summary>来源记录 · {item.evidence_ids.length}</summary>{item.evidence_ids.map((id) => <div key={id} className="mono">{id}</div>)}</details>}
      </div>)}
  </section>;
}
