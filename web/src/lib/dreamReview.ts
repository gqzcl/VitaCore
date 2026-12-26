import type { DreamProposalView } from '../api/types';

const domains: Record<string, string> = {
  general: '通用', personal_life: '个人生活', project: '项目', work: '工作', knowledge: '知识',
};

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? value as Record<string, unknown> : {};
}

function text(value: unknown) {
  return typeof value === 'string' ? value.trim() : '';
}

export function maskLabel(id: string) {
  switch (id) {
    case 'hakimi': return '哈基米';
    case 'dafeiyu': return '大肥鱼';
    case 'vita': return '薇塔';
    default: return id;
  }
}

export function modelScope(scope: string) {
  return Object.hasOwn(domains, scope) ? domains[scope] : scope;
}

export function previewProposal(p: DreamProposalView) {
  const before = record(p.before_state);
  const after = record(p.after_state);
  const evidence = record(after.evidence);
  const scope = text(evidence.scope_domain) || text(after.scope_domain) || text(before.scope_domain);
  const refs = Array.isArray(evidence.quote_refs) ? evidence.quote_refs : [];
  const quotes = [...new Set([
    ...(Array.isArray(p.evidence_quotes) ? p.evidence_quotes.map(text) : []),
    ...refs.map(ref => text(record(ref).text)),
  ].filter(Boolean))];
  const contexts = Array.isArray(evidence.quote_contexts) ? evidence.quote_contexts.map(record) : [];
  const sources = (p.source_masks ?? []).map(maskLabel);
  const quoteDetails = quotes.map(quote => {
    const context = contexts.find(c => c.text === quote);
    if (!context) return quote;
    const speaker = context.role === 'user' ? '你' : context.role === 'assistant' ? maskLabel(text(context.mask)) || '助手' : '记录摘录';
    const previous = text(context.previous_reply);
    return (previous ? `${maskLabel(text(context.mask)) || '助手'} 上一条回复\n${previous}\n\n` : '') + speaker + '　' + quote;
  });
  const existing = Boolean(p.target_id || Object.keys(before).length);
  let action = '其他变更';
  let title = '';
  let body = '';
  let previous = '';
  let effect = '';

  switch (p.action_type) {
    case 'upsert_mental_model':
      action = existing ? '更新心智模型' : '新增心智模型';
      title = text(after.title);
      body = text(after.markdown_content);
      previous = text(before.markdown_content);
      effect = after.is_pinned_briefing ? '会置顶到记忆简报' :
        before.is_pinned_briefing ? '会取消简报置顶' : '';
      break;
    case 'create_l3_rule': {
      // Approving an existing rule changes trust and evidence, not the guidance.
      const rule = existing ? before : after;
      action = existing ? '确认已有经验规则' : '新增经验规则';
      title = text(rule.title);
      body = [
        text(rule.trigger_condition) && `适用时机　${text(rule.trigger_condition)}`,
        text(rule.guidance_body),
        text(rule.abandoned_approach) && `避免　${text(rule.abandoned_approach)}`,
        text(rule.failure_reason) && `原因　${text(rule.failure_reason)}`,
        text(rule.working_alternative) && `可改用　${text(rule.working_alternative)}`,
      ].filter(Boolean).join('\n');
      effect = '标为已验证的经验，执行操作仍需相应授权';
      break;
    }
    case 'promote_l1_edge':
      action = '确认候选事实';
      body = text(before.fact_sentence);
      effect = before.is_exclusive ? '标为已验证，可能替代同一时期的旧事实' : '将这条事实标为已验证';
      break;
    case 'dedup_episode':
    case 'lifecycle_demote':
      action = p.action_type === 'dedup_episode' ? '整理重复记忆' : '调整记忆优先级';
      body = text(before.summary_text);
      if (after.target_state === 'archived') effect = '归档这条记忆，保留原文';
      if (after.target_state === 'deprioritised') {
        effect = after.canonical_episode_id ? '保留另一条，下调这条的召回优先级' : '下调这条记忆的召回优先级';
      }
      break;
    case 'update_cooccurrence':
      action = '更新共同出现次数';
      if (typeof after.cooccurrence_count === 'number') {
        body = `两者共同出现的会话数从 ${before.cooccurrence_count ?? 0} 次变为 ${after.cooccurrence_count} 次。`;
        effect = '仅更新关联统计，实体编号见技术详情';
      }
      break;
  }

  return {
    action, title, body, previous, effect, quotes, quoteDetails, sources,
    previousTitle: text(before.title),
    scope: modelScope(scope),
    isModel: p.action_type === 'upsert_mental_model',
  };
}

// Render the dream engine's headings and lists as text, never as active HTML or links.
export function modelLines(markdown: string, title: string) {
  const lines = markdown.split(/\r?\n/);
  if (lines.length > 1 && lines[0].trim() === '# ' + title) lines.shift();
  return lines.filter(line => line.trim()).map(line => {
    const heading = /^#{1,6}\s+/.test(line);
    const content = line.replace(/^#{1,6}\s+/, '').replace(/^[-*] /, '• ');
    return { heading, content: heading && content === 'Observations' ? '观察记录' : content };
  });
}

export function planDecision(pending: DreamProposalView[], excluded: ReadonlySet<string>) {
  if (!pending.length) {
    return { ids: [] as string[], count: 0, action: 'reject', label: '关闭空批次',
      summary: '这批没有待审提案。关闭后将标记为已驳回，不写入记忆。' } as const;
  }
  const ids = pending.filter(p => excluded.has(p.proposal_id)).map(p => p.proposal_id);
  const count = pending.length - ids.length;
  const action = count === 0 ? 'reject' : ids.length ? 'partial_accept' : 'accept';
  const label = count === 0 ? `全部驳回（${ids.length}）` : `采纳 ${count} 条`;
  const summary = count === 0 ? `本轮 ${ids.length} 条提案将全部驳回，记忆保持原样。`
    : ids.length ? `采纳勾选的 ${count} 条，驳回未勾选的 ${ids.length} 条。提交后，本轮不再有待审项。`
    : `将本轮全部 ${count} 条提案写入记忆库。`;
  return { ids, count, action, label, summary } as const;
}
