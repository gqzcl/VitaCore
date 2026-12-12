import { useState } from 'react';
import type { VitaCtx } from '../App';
import type { ForgetResult, InsightResult, MemoryEditProposalResult, ReflectSynthesisResult } from '../api/types';
import { SCOPES } from '../data/model';
import { ConfirmDialog } from './ConfirmDialog';

type GovKind = 'insight' | 'edit' | 'reflect' | 'forget';

export function GovernancePanel({ ctx }: { ctx: VitaCtx }) {
  const [kind, setKind] = useState<GovKind>('insight');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [confirmOpen, setConfirmOpen] = useState(false);

  // 1. record_insight (full)
  const [insSummary, setInsSummary] = useState('');
  const [insChannel, setInsChannel] = useState<'explicit' | 'subconscious'>('explicit');
  const [insScope, setInsScope] = useState('general');
  const [insImp, setInsImp] = useState(0.7);
  const [insAro, setInsAro] = useState(0.3);
  const [insSubj, setInsSubj] = useState('');
  const [insPred, setInsPred] = useState('');
  const [insObj, setInsObj] = useState('');
  const [insIsEntity, setInsIsEntity] = useState(true);
  const [insValidFrom, setInsValidFrom] = useState('');
  const [insValidTo, setInsValidTo] = useState('');
  const [insOut, setInsOut] = useState<InsightResult | null>(null);

  // 2. propose_memory_edit
  const [edTable, setEdTable] = useState('memory_episodes');
  const [edId, setEdId] = useState('');
  const [edScope, setEdScope] = useState('general');
  const [edJson, setEdJson] = useState('{"summary": ""}');
  const [edReason, setEdReason] = useState('');
  const [edOut, setEdOut] = useState<MemoryEditProposalResult | null>(null);

  // 3. reflect_synthesis
  const [refTopic, setRefTopic] = useState('');
  const [refOut, setRefOut] = useState<ReflectSynthesisResult | null>(null);

  // 4. memory_forget
  const [fgSession, setFgSession] = useState('');
  const [fgMemId, setFgMemId] = useState('');
  const [fgClaim, setFgClaim] = useState('');
  const [fgScope, setFgScope] = useState('');
  const [fgReason, setFgReason] = useState('');
  const [fgOut, setFgOut] = useState<ForgetResult | null>(null);

  const execute = async () => {
    setBusy(true);
    setErr('');
    try {
      if (kind === 'insight') {
        const res = await ctx.source.rememberFull({
          summary: insSummary.trim(),
          disclosure_channel: insChannel,
          scope_domain: insScope,
          importance_score: insImp,
          arousal_score: insAro,
          subject_entity: insSubj.trim() || undefined,
          predicate: insPred.trim() || undefined,
          object_value: insObj.trim() || undefined,
          is_object_entity: insSubj.trim() && insObj.trim() ? insIsEntity : undefined,
          valid_from: insValidFrom.trim() || undefined,
          valid_to: insValidTo.trim() || undefined,
        });
        setInsOut(res);
        setInsSummary('');
        ctx.reloadCore();
      } else if (kind === 'edit') {
        const parsedChange = JSON.parse(edJson.trim() || '{}') as unknown;
        const res = await ctx.source.proposeEdit({
          target_table: edTable,
          target_id: edId.trim() || undefined,
          scope_domain: edScope.trim() || undefined,
          proposed_change: parsedChange,
          reason: edReason.trim(),
        });
        setEdOut(res);
      } else if (kind === 'reflect') {
        const res = await ctx.source.reflect(refTopic.trim(), ctx.mode);
        setRefOut(res);
      } else if (kind === 'forget') {
        const res = await ctx.source.forget({
          session_id: fgSession.trim() || undefined,
          memory_id: fgMemId.trim() || undefined,
          claim: fgClaim.trim() || undefined,
          scope_domain: fgScope.trim() || undefined,
          reason: fgReason.trim() || undefined,
        });
        setFgOut(res);
        ctx.reloadCore();
      }
      setConfirmOpen(false);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
      setConfirmOpen(false);
    } finally {
      setBusy(false);
    }
  };

  const canSubmit =
    (kind === 'insight' && Boolean(insSummary.trim()) && ctx.mode !== 'incognito') ||
    (kind === 'edit' && Boolean(edReason.trim())) ||
    (kind === 'reflect' && Boolean(refTopic.trim())) ||
    (kind === 'forget' && Boolean(fgSession.trim() || fgMemId.trim() || fgClaim.trim()));

  return (
    <div className="gov-panel">
      <div className="gov-tabs">
        <button type="button" className={kind === 'insight' ? 'on' : ''} onClick={() => setKind('insight')}>精细写入</button>
        <button type="button" className={kind === 'edit' ? 'on' : ''} onClick={() => setKind('edit')}>修订提案</button>
        <button type="button" className={kind === 'reflect' ? 'on' : ''} onClick={() => setKind('reflect')}>主题反思</button>
        <button type="button" className={kind === 'forget' ? 'on danger' : 'danger'} onClick={() => setKind('forget')}>高危遗忘</button>
      </div>

      {kind === 'insight' && (
        <div className="gov-form">
          <p className="small">调用 <code>record_insight</code>：可附加结构化三元组与双时态有效区间；无排他冲突时默认即时生效（<code>verified</code>），排他冲突自动暂存为 <code>candidate</code>。</p>
          <textarea rows={2} value={insSummary} onChange={(e) => setInsSummary(e.target.value)} placeholder="事实或洞察摘要 *" />
          <div className="form-row-2">
            <select value={insChannel} onChange={(e) => setInsChannel(e.target.value as 'explicit' | 'subconscious')}>
              <option value="explicit">explicit · 明示</option>
              <option value="subconscious">subconscious · 潜意识</option>
            </select>
            <select value={insScope} onChange={(e) => setInsScope(e.target.value)}>
              {SCOPES.map((s) => <option key={s.id} value={s.id}>{s.label}</option>)}
            </select>
          </div>
          <div className="form-row-2">
            <label className="mini-slider">
              <span>重要度 {insImp.toFixed(1)}</span>
              <input type="range" min={0} max={1} step={0.1} value={insImp} onChange={(e) => setInsImp(Number(e.target.value))} />
            </label>
            <label className="mini-slider">
              <span>唤起度 {insAro.toFixed(1)}</span>
              <input type="range" min={0} max={1} step={0.1} value={insAro} onChange={(e) => setInsAro(Number(e.target.value))} />
            </label>
          </div>
          <div className="form-row-3">
            <input value={insSubj} onChange={(e) => setInsSubj(e.target.value)} placeholder="主实体（可选）" />
            <input value={insPred} onChange={(e) => setInsPred(e.target.value)} placeholder="谓词（可选）" />
            <input value={insObj} onChange={(e) => setInsObj(e.target.value)} placeholder="宾语值（可选）" />
          </div>
          <label className="chk-inline">
            <input type="checkbox" checked={insIsEntity} onChange={(e) => setInsIsEntity(e.target.checked)} />
            <span>宾语作为图谱实体节点</span>
          </label>
          <div className="form-row-2">
            <input value={insValidFrom} onChange={(e) => setInsValidFrom(e.target.value)} placeholder="valid_from RFC3339（可选）" />
            <input value={insValidTo} onChange={(e) => setInsValidTo(e.target.value)} placeholder="valid_to（留空即 NULL）" />
          </div>
          {insOut && (
            <div className="notice-box">
              {insOut.blocked_by_tombstone
                ? `被墓碑拦下：${insOut.tombstone_reason ?? '历史已遗忘'}`
                : `已写入（trust_state: ${insOut.trust_state}${insOut.edge_id ? ` · edge ${insOut.edge_id}` : ''} · 脱敏 ${insOut.redacted_secrets}）`}
            </div>
          )}
        </div>
      )}

      {kind === 'edit' && (
        <div className="gov-form">
          <p className="small">调用 <code>propose_memory_edit</code>：暂存修订提案，受后端 L0 防护拦截不可改写人格底座。</p>
          <div className="form-row-2">
            <select value={edTable} onChange={(e) => setEdTable(e.target.value)}>
              <option value="memory_episodes">memory_episodes</option>
              <option value="kg_edges">kg_edges</option>
              <option value="experience_rules">experience_rules</option>
              <option value="mental_models">mental_models</option>
            </select>
            <input value={edScope} onChange={(e) => setEdScope(e.target.value)} placeholder="scope_domain" />
          </div>
          <input value={edId} onChange={(e) => setEdId(e.target.value)} placeholder="target_id（可选 UUID）" />
          <textarea rows={3} className="mono" value={edJson} onChange={(e) => setEdJson(e.target.value)} placeholder='{"summary": "..."}' />
          <input value={edReason} onChange={(e) => setEdReason(e.target.value)} placeholder="修订原因 *" />
          {edOut && (
            <div className="notice-box">
              提案已暂存：<code>{edOut.proposal_id}</code>（{edOut.status}）
            </div>
          )}
        </div>
      )}

      {kind === 'reflect' && (
        <div className="gov-form">
          <p className="small">调用 <code>reflect_synthesis</code>：针对给定主题执行低配额慢反思综合。</p>
          <input value={refTopic} onChange={(e) => setRefTopic(e.target.value)} placeholder="输入反思主题，如：PostgreSQL 索引选型 *" />
          {refOut && (
            <div className="reflect-out">
              <p>{refOut.synthesized}</p>
              <div className="small">
                证据数：{refOut.evidence_ids?.length ?? 0}
                {refOut.staged_proposal_id && <> · 暂存提案 <code>{refOut.staged_proposal_id}</code></>}
              </div>
            </div>
          )}
        </div>
      )}

      {kind === 'forget' && (
        <div className="gov-form danger-box">
          <p className="small red">
            高危操作（<code>memory_forget</code>）：擦除对应情景/会话事实，写入不可逆防复活墓碑，并级联清理受影响的心智模型与做梦快照。
          </p>
          <input value={fgSession} onChange={(e) => setFgSession(e.target.value)} placeholder="session_id（整段会话级联遗忘）" />
          <input value={fgMemId} onChange={(e) => setFgMemId(e.target.value)} placeholder="或 memory_id（单条记忆 ID）" />
          <input value={fgClaim} onChange={(e) => setFgClaim(e.target.value)} placeholder="或 claim（按陈述句写墓碑防复活）" />
          <div className="form-row-2">
            <input value={fgScope} onChange={(e) => setFgScope(e.target.value)} placeholder="scope_domain（可选）" />
            <input value={fgReason} onChange={(e) => setFgReason(e.target.value)} placeholder="遗忘原因（写入墓碑）" />
          </div>
          {fgOut && (
            <div className="notice-box">
              遗忘完成：情景 {fgOut.episodes_forgotten} · 边拒绝 {fgOut.edges_rejected} · 规则隔离 {fgOut.rules_quarantined} · 原文擦除 {fgOut.turns_erased}
              {fgOut.tombstone_id && <> · 墓碑 <code>{fgOut.tombstone_id}</code></>}
            </div>
          )}
        </div>
      )}

      {err && <p className="err">{err}</p>}

      <button
        type="button"
        className={kind === 'forget' ? 'btn-seal' : 'btn-ink'}
        disabled={!canSubmit || busy}
        onClick={() => setConfirmOpen(true)}
      >
        {kind === 'insight'
          ? '提交精细写入'
          : kind === 'edit'
            ? '提交修订提案'
            : kind === 'reflect'
              ? '发起慢反思'
              : '执行遗忘与写墓碑'}
      </button>

      <ConfirmDialog
        open={confirmOpen}
        danger={kind === 'forget'}
        busy={busy}
        title={
          kind === 'insight'
            ? '确认写入记忆洞察'
            : kind === 'edit'
              ? '确认提交修订提案'
              : kind === 'reflect'
                ? '确认触发主题慢反思'
                : '确认执行高危遗忘与写墓碑'
        }
        summary={
          kind === 'forget'
            ? '此操作会立即写入墓碑防复活，并级联清理相关心智模型与 Dream 血缘快照，无法直接撤销。'
            : kind === 'insight'
              ? `将在 ${insScope} 域通过 ${insChannel} 通道写入：「${insSummary.slice(0, 80)}」`
              : kind === 'edit'
                ? `将在 ${edTable} 暂存待审修订提案：${edReason}`
                : `将围绕主题「${refTopic}」执行慢反思综合。`
        }
        confirmLabel={kind === 'forget' ? '确认遗忘' : '确认执行'}
        onConfirm={() => void execute()}
        onCancel={() => setConfirmOpen(false)}
      />
    </div>
  );
}
