import { useRef, useEffect, useState, useCallback } from 'react'
import {
  ArrowRight,
  Bot,
  BookOpen,
  Check,
  CircleDashed,
  MoonStar,
  RefreshCw,
  RotateCcw,
  Sparkles,
} from 'lucide-react'
import CodexReview from './CodexReview'
import { api, mcp } from './api'
import {
  Button,
  Empty,
  Field,
  Modal,
  Page,
  Pager,
  Panel,
  Rich,
  Row,
  Search,
  FilterChips,
  State,
  Tabs,
  Tag,
  Toolbar,
  ask,
  go,
  notify,
  scopeName,
  useDebounced,
  useLoad,
  useParam,
  when,
} from './ui'
import { asInstant, localDate, preview, renderNames, useWrite, type People } from './MemoriesData'

type Run = {
  day?: string
  sessions?: number
  turns?: number
  episodes?: number
  supplemental?: boolean
  id: string
  status: string
  started_at: string
  watermark_from: string
  watermark_to: string
  decided_at?: string
  proposals: number
  codex_reviewed?: number
  codex_accepted?: number
  reconsidered?: boolean
  title?: string
}
type Quote = { text: string; role: string; mask?: string; previous_reply?: string }
type Content = {
  redacted?: boolean
  title?: string
  markdown_content?: string
  summary_text?: string
  target_state?: string
  trust_state?: string
  fact_sentence?: string
  scope_domain?: string
  is_pinned_briefing?: boolean
  trigger_condition?: string
  guidance_body?: string
  abandoned_approach?: string
  failure_reason?: string
  working_alternative?: string
  cooccurrence_count?: number
  evidence?: { quote_contexts?: Quote[]; scope_domain?: string }
  timeline?: { summary: string }[]
  patterns?: { summary: string }[]
}
type Subject = {
  id: string
  first?: string
  second?: string
  retained?: string
  reason?: string
  prior_rejection_at?: string
}
export type Proposal = {
  action_type: string
  proposal_id: string
  decision: string
  source_masks?: string[]
  before_state?: Content
  after_state: Content
  evidence_quotes?: string[]
}
type Advice = { proposal_id: string; decision: 'accept' | 'reject'; reason: string }
type Inspection = { run: Run; narrative_diary?: string; proposals: Proposal[] }
const statusNames: [string, string][] = [
  ['staged', '待审核'],
  ['applied', '已采纳'],
  ['partial_applied', '部分采纳'],
  ['discarded', '已驳回'],
  ['rolled_back', '已撤回'],
  ['running', '整理中'],
]
const labels: Record<string, string> = {
  upsert_mental_model: '整理心智模型',
  create_l3_rule: '提炼经验',
  promote_l1_edge: '确认事实',
  lifecycle_demote: '调整记忆',
  dedup_episode: '降低重复记忆优先级',
  update_cooccurrence: '更新关联',
}
const decisions: Record<string, string> = {
  pending: '待确认',
  accepted: '已采纳',
  rejected: '已驳回',
  auto_applied: '已自动应用',
}
function Status({ value }: { value: string }) {
  return (
    <Tag tone={value === 'staged' ? 'amber' : value.includes('applied') ? 'mint' : 'gray'}>
      {statusNames.find(([k]) => k === value)?.[1] || '已结束'}
    </Tag>
  )
}
export function diaryText(text: string) {
  return text
    .replace(/^# DREAMS\.md\s*/, '')
    .replace(/^> \*\*For human inspection only\. NEVER inject this diary into LLM context\.\*\*/m, '')
    .replace(/^## Light$/gm, '## 浅眠')
    .replace(/^## REM$/gm, '## 梦中整理')
    .replace(/^## Deep$/gm, '## 深眠')
    .replace(/(\d+) proposals for duplicates and co-occurrences\./g, '提出 $1 项去重或关联调整。')
    .replace(
      /(\d+) grounded proposals passed the Deep gates\. (\d+) candidates were dropped\./g,
      '通过了 $1 项有依据的提案，另有 $2 项被筛除。',
    )
    .replace(
      /(\d+) lifecycle proposals\. All staged proposals await human review\./g,
      '提出 $1 项记忆保留方式的调整。',
    )
    .trim()
}
export function explainProposal(proposal: Proposal, subject?: Subject) {
  const { before_state: old, after_state: next, action_type: action } = proposal
  if (next.redacted)
    return { title: '这项内容已遗忘', body: '相关材料已被清除。', original: '', effect: '不会写入任何内容。' }
  const changes: Record<string, string> = {
    upsert_mental_model:
      (old?.markdown_content ? '以新内容替换原有心智模型，保留旧版。' : '新增一篇心智模型。') +
      (next.is_pinned_briefing ? '开启新对话时会带入简报。' : ''),
    create_l3_rule: old?.guidance_body
      ? '将已有经验标为已确认，保留原有正文并更新依据。'
      : '将这条经验加入今后的判断依据。',
    promote_l1_edge: '将候选事实标为已确认。若它与原有单一事实冲突，将取代重叠时段的旧记录。',
    lifecycle_demote:
      next.target_state === 'archived'
        ? '将这条记忆归档，退出日常召回。'
        : '降低这条记忆的召回优先级，保留正文。',
    dedup_episode: '降低重复记忆的优先级，保留两条原文。',
    update_cooccurrence: '更新两者一起出现的次数。',
  }
  let body = next.markdown_content || next.guidance_body || old?.summary_text || old?.fact_sentence || ''
  if (action === 'update_cooccurrence') {
    const pair =
      subject?.first && subject?.second
        ? '「' + subject.first + '」和「' + subject.second + '」'
        : '这两个对象'
    body =
      pair +
      '共同出现的记录从 ' +
      (old?.cooccurrence_count || 0) +
      ' 次更新为 ' +
      (next.cooccurrence_count ?? '未知') +
      ' 次。'
  }
  if (action === 'create_l3_rule') {
    const rule = old?.guidance_body ? old : next
    body = [
      rule.trigger_condition ? '**适用情况**　' + rule.trigger_condition : '',
      rule.guidance_body,
      rule.abandoned_approach ? '**尝试过的方法**　' + rule.abandoned_approach : '',
      rule.failure_reason ? '**失败原因**　' + rule.failure_reason : '',
      rule.working_alternative ? '**可行的替代方法**　' + rule.working_alternative : '',
    ]
      .filter(Boolean)
      .join('\n\n')
  }
  return {
    title: (action === 'create_l3_rule' ? old?.title : '') || next.title || labels[action] || '变更提案',
    body,
    original: old?.markdown_content || '',
    effect: changes[action] || '当前无法预览这项变更。',
  }
}
function Change({
  p,
  subject,
  names,
  staged,
  selected,
  toggle,
  rolled,
  masks,
  advice,
  locked,
}: {
  advice?: Advice
  locked: boolean
  p: Proposal
  subject?: Subject
  names?: People
  masks: Map<string, string>
  staged: boolean
  selected: boolean
  toggle: () => void
  rolled: boolean
}) {
  const next = p.after_state
  const scope = next.evidence?.scope_domain || next.scope_domain || p.before_state?.scope_domain || ''
  const render = (s: string) => renderNames(s, scope, names)
  const { title, body, effect, original } = explainProposal(p, subject)
  const contexts = next.evidence?.quote_contexts
  const quotes: Quote[] = contexts?.length
    ? contexts
    : (p.evidence_quotes || []).map((text) => ({ text, role: '' }))
  const observations = [...(next.timeline || []), ...(next.patterns || [])]
  const writable = staged && p.decision === 'pending'
  const firstLine = body.split('\n', 1)[0]
  const content = firstLine.trim() === '# ' + title ? body.slice(firstLine.length).trimStart() : body
  return (
    <Panel
      title={render(title)}
      actions={
        writable ? (
          <label className="inline">
            <input type="checkbox" checked={selected} disabled={locked} onChange={toggle} />
            {selected ? '采纳' : '驳回'}
          </label>
        ) : (
          <Tag tone="gray">
            {rolled && p.decision === 'accepted' ? '已撤回' : decisions[p.decision] || '已处理'}
          </Tag>
        )
      }
    >
      {subject?.reason && (
        <div className="review-advice">
          <Tag tone={p.decision === 'accepted' ? 'mint' : 'amber'}>
            {subject.prior_rejection_at ? 'Codex 复审' : 'Codex 审核'}
          </Tag>{' '}
          {subject.reason}
          {subject.prior_rejection_at && (
            <div className="small muted">首次驳回于 {when(subject.prior_rejection_at)}</div>
          )}
        </div>
      )}
      {advice && (
        <div className="review-advice">
          <Tag tone={advice.decision === 'accept' ? 'mint' : 'amber'}>
            {advice.decision === 'accept' ? '建议采纳' : '建议驳回'}
          </Tag>{' '}
          {advice.reason}
        </div>
      )}
      {!next.redacted && (
        <div className="inline small muted">
          {next.title && <Tag>{labels[p.action_type] || '提案'}</Tag>}
          {scope && <Tag tone="blue">{scopeName(scope)}</Tag>}
          {!!p.source_masks?.length &&
            '来自假面 ' + p.source_masks.map((key) => masks.get(key) || '未命名假面').join('、')}
        </div>
      )}
      <div className="notice-line">
        {writable ? '采纳后　' : ''}
        {effect}
      </div>
      <Rich
        text={
          render(content.replace(/^## Observations$/gm, '## 观察').replace(/^## Evidence$/gm, '## 依据')) ||
          '没有可预览的正文'
        }
      />
      {original && (
        <details>
          <summary>查看变更前的正文</summary>
          <Rich text={render(original)} />
        </details>
      )}
      {subject?.retained && (
        <details>
          <summary>优先保留的记忆</summary>
          <Rich text={subject.retained} />
        </details>
      )}
      {observations.length > 0 && (
        <details>
          <summary>查看归纳依据</summary>
          {observations.map((o, i) => (
            <Rich key={i} text={render(o.summary)} />
          ))}
        </details>
      )}
      {!!quotes.length && (
        <details>
          <summary>原文依据（{quotes.length}）</summary>
          {quotes.map((quote, i) => (
            <blockquote className="excerpt" key={i}>
              {quote.previous_reply && <div className="muted">{quote.previous_reply}</div>}
              {quote.role && (
                <strong>
                  {quote.role === 'user'
                    ? names?.owner || '本人'
                    : masks.get(quote.mask || '') || names?.agent || '助手'}
                  　
                </strong>
              )}
              {render(quote.text)}
            </blockquote>
          ))}
        </details>
      )}
    </Panel>
  )
}
export function decisionFor(proposals: Proposal[], excluded: Set<string>) {
  const pending = proposals.filter((p) => p.decision === 'pending')
  const ids = pending.filter((p) => excluded.has(p.proposal_id)).map((p) => p.proposal_id)
  const accepted = pending.length - ids.length
  return {
    accepted,
    rejected: ids.length,
    params: !ids.length
      ? { action: 'accept' }
      : accepted
        ? { action: 'partial_accept', exclude_proposal_ids: ids }
        : { action: 'reject' },
  }
}
function Inspect({ id, close, reload }: { id: string; close: () => void; reload: () => void }) {
  const [tab, setTab] = useState('changes')
  const [page, turn] = useState(1)
  const [search, set] = useState('')
  const closed = useRef(false)
  useEffect(() => {
    closed.current = false
    return () => {
      closed.current = true
    }
  }, [])
  const [advice, setAdvice] = useState(new Map<string, Advice>())
  const [progress, setProgress] = useState('')
  const [excluded, exclude] = useState(new Set<string>())
  const { busy, run } = useWrite()
  const info = useLoad(async () => {
    const [inspection, subjects, names] = await Promise.all([
      mcp<Inspection>('dream_inspect', { dream_run_id: id, include_human_diary: true }),
      api<{ items: Subject[] }>('/dreams?id=' + encodeURIComponent(id)),
      api<People>('/participants'),
    ])
    return { inspection, subjects: new Map(subjects.items.map((s) => [s.id, s])), names }
  }, [id])
  const aliases = useLoad(() => api<{ masks: { id: string; name: string }[] }>('/masks'), [])
  const masks = new Map((aliases.data?.masks || []).map((m) => [m.id, m.name]))
  const data = info.data?.inspection
  const status = data?.run.status
  const staged = status === 'staged'
  const proposals = data?.proposals || []
  const items = proposals.filter((p) => {
    const v = explainProposal(p, info.data?.subjects.get(p.proposal_id))
    return [
      v.title,
      v.body,
      v.original,
      v.effect,
      info.data?.subjects.get(p.proposal_id)?.reason,
      ...(p.evidence_quotes || []),
    ]
      .join(' ')
      .toLowerCase()
      .includes(search.trim().toLowerCase())
  })
  const { accepted, rejected, params } = decisionFor(proposals, excluded)
  const review = () =>
    run(async () => {
      const ids = proposals.filter((p) => p.decision === 'pending').map((p) => p.proposal_id)
      if (
        !(await ask(
          '让模型审核本批提案？',
          '将本批 ' +
            ids.length +
            ' 项提案的变更摘要和部分引文发送给系统设置中启用的记忆提炼模型。不会发送梦境日记。审核完成后按建议重新勾选，确认前不会写入记忆。',
        ))
      )
        return
      const results = new Map<string, Advice>()
      try {
        for (let i = 0; i < ids.length; i += 6) {
          if (closed.current) return
          const batch = ids.slice(i, i + 6)
          setProgress('审核中 · ' + i + ' / ' + ids.length)
          const { items } = await api<{ items: Advice[] }>('/dreams/review', 'POST', { run: id, ids: batch })
          for (const item of items) results.set(item.proposal_id, item)
          if (!batch.every((key) => results.has(key))) throw new Error('建议不完整，保留原有选择。')
        }
        if (closed.current) return
        setAdvice(results)
        exclude(new Set(ids.filter((key) => results.get(key)?.decision === 'reject')))
        turn(1)
        set('')
        setTab('changes')
        notify('已按建议勾选，可逐条调整后确认。')
      } finally {
        setProgress('')
      }
    })
  const decide = (action: 'review' | 'rollback' | 'reject') =>
    run(async () => {
      const rollback = action === 'rollback'
      const reject = action === 'reject' || params.action === 'reject'
      const title = rollback
        ? '撤回这次梦境'
        : reject
          ? '驳回整批提案'
          : proposals.length
            ? '确认本批审核结果'
            : '结束这个空批次'
      const message = rollback
        ? '恢复这次梦境生效前的内容。如相关记录又有更改，系统会停止撤回。'
        : reject
          ? '整批未决提案都将驳回，不写入任何变更。'
          : proposals.length
            ? '包括其他页面和筛选外的提案，共采纳 ' +
              accepted +
              ' 项，驳回 ' +
              rejected +
              ' 项。采纳的内容将立即生效。'
            : '这次没有可写入的内容，确认后会移出待审列表。'
      if (!(await ask(title, message))) return
      if (rollback) await api('/dreams', 'PUT', { rollback: id })
      else await mcp('dream_decide', { dream_run_id: id, ...(reject ? { action: 'reject' } : params) })
      reload()
      info.reload()
      setAdvice(new Map())
      exclude(new Set())
      turn(1)
      set('')
      notify(rollback ? '已撤回本次梦境' : '已保存审核结果')
    })
  const changePage = (n: number) => {
    turn(n)
    document.querySelector('.dream-change-list')?.closest('.sheet-body')?.scrollTo(0, 0)
  }
  return (
    <Modal
      wide
      title="梦境详情"
      onClose={close}
      footer={
        staged ? (
          <>
            {accepted > 0 && (
              <Button variant="danger" disabled={busy} onClick={() => decide('reject')}>
                全部驳回
              </Button>
            )}
            <Button disabled={busy} variant="primary" onClick={() => decide('review')}>
              <Check />
              {!proposals.length ? '结束空批次' : accepted ? '确认采纳 ' + accepted + ' 项' : '确认全部驳回'}
            </Button>
          </>
        ) : (
          <>
            {(status === 'applied' || status === 'partial_applied') && (
              <Button variant="danger" disabled={busy} onClick={() => decide('rollback')}>
                <RotateCcw />
                撤回本次变更
              </Button>
            )}
            {proposals.some((p) => p.action_type === 'upsert_mental_model' && p.decision === 'accepted') &&
              status !== 'rolled_back' && (
                <Button onClick={() => go('growth', { tab: 'models', run: id })}>
                  查看心智模型
                  <ArrowRight />
                </Button>
              )}
            <Button onClick={close}>关闭</Button>
          </>
        )
      }
    >
      <State {...info} retry={info.reload}>
        {data && (
          <>
            <div className="inline muted">
              <Status value={data.run.status} />
              {when(data.run.started_at)}　共 {proposals.length} 项提案
            </div>
            <div className="small muted">
              整理范围　{when(data.run.watermark_from)} 至 {when(data.run.watermark_to)}
              {data.run.decided_at && <div>审核时间　{when(data.run.decided_at)}</div>}
            </div>
            <Tabs
              value={tab}
              onChange={setTab}
              items={[
                ['changes', '提案详情'],
                ['diary', '梦境日记'],
              ]}
            />
            {tab === 'diary' ? (
              data.narrative_diary ? (
                <>
                  <Tag>仅管理员可读</Tag>
                  <Rich text={diaryText(data.narrative_diary)} />
                </>
              ) : (
                <Empty title="这次没有留下日记" />
              )
            ) : (
              <>
                {staged && accepted + rejected > 0 && (
                  <div className="inline">
                    <Button disabled={busy} onClick={review}>
                      <Bot />
                      {progress || (advice.size ? '重新审核' : '让模型审核')}
                    </Button>
                    <span className="muted small">
                      {advice.size ? '已读取审核建议，可调整勾选。' : '勾选采纳，取消勾选驳回。'}整批将采纳{' '}
                      {accepted} 项，驳回 {rejected} 项。
                    </span>
                  </div>
                )}
                {!!proposals.length && (
                  <Toolbar>
                    <Search
                      value={search}
                      onChange={(v) => {
                        turn(1)
                        set(v)
                      }}
                      placeholder="搜索提案、原文和审核理由"
                    />
                    {staged && (
                      <Button
                        disabled={busy}
                        onClick={() =>
                          exclude(excluded.size ? new Set() : new Set(proposals.map((p) => p.proposal_id)))
                        }
                      >
                        {excluded.size ? '选中整批' : '取消全选'}
                      </Button>
                    )}
                  </Toolbar>
                )}
                <div className="stack dream-change-list">
                  {items.slice((page - 1) * 4, 4 * page).map((p) => (
                    <Change
                      key={p.proposal_id}
                      p={p}
                      masks={masks}
                      advice={advice.get(p.proposal_id)}
                      locked={busy}
                      subject={info.data?.subjects.get(p.proposal_id)}
                      names={info.data?.names}
                      staged={staged}
                      rolled={status === 'rolled_back'}
                      selected={!excluded.has(p.proposal_id)}
                      toggle={() => {
                        const next = new Set(excluded)
                        if (!next.delete(p.proposal_id)) next.add(p.proposal_id)
                        exclude(next)
                      }}
                    />
                  ))}
                  {!items.length && <Empty title={search ? '没有符合条件的提案' : '本次未产生提案'} />}
                  {items.length > 4 && (
                    <Pager total={items.length} page={page} size={4} onChange={changePage} />
                  )}
                </div>
              </>
            )}
          </>
        )}
      </State>
    </Modal>
  )
}
function Trigger({ close }: { close: () => void }) {
  const [from, setFrom] = useState(() => localDate(new Date(Date.now() - 86400000).toISOString()))
  const [to, setTo] = useState(() => localDate(new Date().toISOString()))
  const { busy, run } = useWrite()
  const valid = !!from && !!to && Date.parse(from) < Date.parse(to)
  const submit = () =>
    run(async () => {
      await mcp('dream_trigger', { from: asInstant(from), to: asInstant(to) })
      close()
      notify('梦境已排队，完成后可在待审核中查看')
      go('activity')
    })
  return (
    <Modal
      title="发起梦境"
      onClose={close}
      footer={
        <Button disabled={!valid || busy} variant="primary" onClick={submit}>
          加入后台任务
        </Button>
      }
    >
      <p>对指定时段的记忆去重、归纳，生成待审提案。不会立即改写记忆。</p>
      <Field label="开始时间">
        <input type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} />
      </Field>
      <Field label="结束时间">
        <input type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} />
      </Field>
      {!valid && <span className="danger-text">结束时间需要晚于开始时间。</span>}
    </Modal>
  )
}
export default function Dreams() {
  const [id, open] = useParam('id')
  const [tab, choose] = useParam('tab', 'all')
  const [q] = useParam('q')
  const [trigger, setTrigger] = useState(false)
  const [version, change] = useState(0)
  return (
    <Page
      title="梦境"
      description="每天复盘前一日的经历，结合人格和知识档案整理近期记忆，提出长期认知调整建议。"
      actions={
        <>
          <Button onClick={() => go('masks', { tab: 'review' })}>
            <BookOpen />
            假面课业
          </Button>
          <Button variant="primary" onClick={() => setTrigger(true)}>
            <Sparkles />
            发起梦境
          </Button>
        </>
      }
    >
      <Tabs
        items={[
          ['all', '梦境记录'],
          ['review', '待审核'],
        ]}
        value={tab}
        onChange={choose}
      />
      <DreamList key={q + tab} review={tab === 'review'} initial={q} version={version} open={open} />
      {id && <Inspect key={id} id={id} close={() => open('')} reload={() => change((v) => v + 1)} />}
      {trigger && <Trigger close={() => setTrigger(false)} />}
    </Page>
  )
}
function DreamList({
  review,
  initial,
  open,
  version,
}: {
  review: boolean
  initial: string
  open: (id: string) => void
  version: number
}) {
  const [value, set] = useState(initial)
  const [filter, select] = useState('')
  const [page, turn] = useState(1)
  const q = useDebounced(value.trim())
  const list = useLoad(
    () =>
      api<{ items: Run[]; has_more: boolean }>(
        '/dreams?' +
          new URLSearchParams({ queue: review ? 'review' : 'history', filter, q, page: String(page) }),
      ),
    [q, filter, page, version],
  )
  const refresh = useCallback(() => {
    turn(1)
    list.reload()
  }, [list.reload])
  return (
    <Panel>
      {review && (
        <CodexReview
          open={open}
          refresh={refresh}
          empty={!q && page === 1 && list.data?.items.length === 0}
        />
      )}
      <Toolbar>
        <Search
          value={value}
          onChange={(v) => {
            set(v)
            turn(1)
          }}
          placeholder={review ? '搜索日记或提案正文' : '搜索日记、提案或审核理由'}
        />
        {!review && (
          <FilterChips
            value={filter}
            onChange={(v) => {
              select(v)
              turn(1)
            }}
            options={[['', '全部状态'], ...statusNames.filter(([key]) => key !== 'staged')]}
          />
        )}
        <Button onClick={list.reload}>
          <RefreshCw />
          刷新
        </Button>
      </Toolbar>
      <State {...list} retry={list.reload}>
        {!list.data?.items.length && <Empty title={review && !q ? '没有待审梦境' : '没有找到梦境'} />}
        <div className="list">
          {list.data?.items.map((r) => (
            <Row
              key={r.id}
              title={
                r.day
                  ? r.day + ' · 整日复盘'
                  : (r.supplemental ? '片段补充 · ' : '') +
                    (r.title && (r.supplemental || r.proposals === 1)
                      ? preview(r.title)
                      : when(r.started_at) + ' 的梦境')
              }
              onClick={() => open(r.id)}
              icon={r.status === 'running' ? <CircleDashed /> : <MoonStar />}
              meta={
                <>
                  {r.day
                    ? r.sessions + ' 个会话 · ' + r.turns + ' 条消息 · ' + r.episodes + ' 条记忆 · '
                    : r.title && (r.supplemental || r.proposals === 1) && when(r.started_at)}
                  　
                  {r.codex_reviewed ? (
                    <>
                      {r.reconsidered ? 'Codex 复审' : 'Codex 审核'} · 采纳 {r.codex_accepted} 项 · 驳回{' '}
                      {r.codex_reviewed - (r.codex_accepted ?? 0)} 项
                    </>
                  ) : (
                    <>{r.proposals} 项提案</>
                  )}
                </>
              }
              aside={
                review ? (
                  <span className="inline">
                    <Bot size={16} />
                    进入审核
                  </span>
                ) : (
                  <Status value={r.status} />
                )
              }
            />
          ))}
        </div>
        <Pager page={page} onChange={turn} hasNext={list.data?.has_more} />
      </State>
    </Panel>
  )
}
