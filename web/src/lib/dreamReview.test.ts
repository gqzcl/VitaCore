import { assert, test } from 'vitest';
import { modelLines, planDecision, previewProposal } from './dreamReview';

const proposal = {
  proposal_id: 'one', action_type: 'upsert_mental_model', phase: 'rem', decision: 'pending',
  risk_level: 'high_review', target_table: 'mental_models', evidence_quotes: ['引文'],
  after_state: {
    evidence: { quote_refs: [{ text: '引文' }, { text: '依据'.repeat(300) }], scope_domain: 'work' },
    title: '新主题', markdown_content: '# 新主题\n\n## 核心要点\n- 完整正文',
  },
};

test('show the actual page after long evidence, with distinct sources and original page', () => {
  const item = previewProposal({ ...proposal, before_state: { markdown_content: '上一个版本' } });
  assert.equal(item.action, '更新心智模型');
  assert.equal(item.previous, '上一个版本');
  assert.equal(item.scope, '工作');
  assert.deepEqual(item.quotes, ['引文', '依据'.repeat(300)]);
  assert.deepEqual(modelLines(item.body, item.title), [
    { heading: true, content: '核心要点' }, { heading: false, content: '• 完整正文' },
  ]);
  assert.equal(previewProposal(proposal).action, '新增心智模型');
});

test('rule verification preserves existing guidance and facts use the source sentence', () => {
  const rule = { ...proposal, action_type: 'create_l3_rule', after_state: { guidance_body: '新建议' } };
  assert.equal(previewProposal(rule).body, '新建议');
  assert.equal(previewProposal({ ...rule, before_state: { guidance_body: '原建议' } }).body, '原建议');
  assert.equal(previewProposal({ ...proposal, action_type: 'promote_l1_edge',
    before_state: { fact_sentence: '原事实' } }).body, '原事实');
});

test('retention, counts and missing fields never substitute evidence for a change', () => {
  const episode = { ...proposal, before_state: { summary_text: '旧内容' } };
  assert.match(previewProposal({ ...episode, action_type: 'dedup_episode',
    after_state: { target_state: 'deprioritised', canonical_episode_id: 'two' } }).effect, /下调/);
  assert.match(previewProposal({ ...episode, action_type: 'lifecycle_demote',
    after_state: { target_state: 'archived' } }).effect, /归档/);
  assert.match(previewProposal({ ...proposal, action_type: 'update_cooccurrence',
    after_state: { cooccurrence_count: 3 } }).body, /0 次变为 3 次/);
  assert.equal(previewProposal({ ...proposal, after_state: null }).body, '');
});

test('closing an empty batch is explicit and writes no proposals', () => {
  const plan = planDecision([], new Set());
  assert.equal(plan.action, 'reject');
  assert.equal(plan.label, '关闭空批次');
  assert.deepEqual(plan.ids, []);
});

test('one action matches the selected pending proposals only', () => {
  const pending = [proposal, { ...proposal, proposal_id: 'two' }];
  assert.equal(planDecision(pending, new Set()).action, 'accept');
  const partial = planDecision(pending, new Set(['one', 'stale']));
  assert.equal(partial.action, 'partial_accept');
  assert.deepEqual(partial.ids, ['one']);
  assert.match(partial.summary, /驳回未勾选的 1 条/);
  assert.equal(planDecision(pending, new Set(['one', 'two'])).action, 'reject');
});

test('show masked dialogue context separately from the literal user quotation', () => {
  const item = previewProposal({ ...proposal, source_masks: ['hakimi'],
    after_state: { ...proposal.after_state, evidence: { quote_contexts: [
      { mask: 'hakimi', previous_reply: '是否打开？', role: 'user', text: '引文' },
    ] } },
  });
  assert.deepEqual(item.sources, ['哈基米']);
  assert.deepEqual(item.quotes, ['引文']);
  assert.deepEqual(item.quoteDetails, ['哈基米 上一条回复\n是否打开？\n\n你　引文']);
  assert.deepEqual(previewProposal({ ...proposal, source_masks: ['hakimi', 'dafeiyu'] }).sources, ['哈基米', '大肥鱼']);
});
