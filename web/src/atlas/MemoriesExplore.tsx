import { useState } from 'react'
import { BookMarked, Search as SearchIcon } from 'lucide-react'
import { api, mcp } from './api'
import {
  ask,
  Button,
  Empty,
  Field,
  go,
  Modal,
  Pager,
  Panel,
  Rich,
  Row,
  scopes,
  scopeName,
  Search,
  FilterChips,
  matchesFilter,
  State,
  Tag,
  Toolbar,
  useLoad,
  when,
} from './ui'
import {
  asInstant,
  channels,
  choices,
  factSubject,
  factValue,
  kinds,
  pageSize,
  preview,
  reflectionText,
  renderNames,
  type Fact,
  useWrite,
  type Options,
  type People,
} from './MemoriesData'

const modes: Options = [
  ['recall', '回忆'],
  ['graph', '关系图谱'],
  ['avoid', '失败经验'],
  ['reflect', '综合分析'],
]
const prompts: Record<string, string> = {
  recall: '输入话题或问题',
  graph: '输入人名、项目或技术名称',
  avoid: '搜索失败经验，留空查看最近记录',
  reflect: '输入需要核实的主题',
}
type Item = {
  id: string
  title: string
  body: string
  kind: string
  channel?: string
  scope?: string
  at?: string
  end?: string
  route?: string
}
type Packet = {
  explicit_facts?: Hit[]
  subconscious_hints?: Hit[]
  graveyard_warnings?: Hit[]
  archives?: { record_code: string; title: string; scope_domain: string }[]
  observations?: { scope_domain: string; summary: string }[]
  pinned_mental_models?: string[]
  degraded?: boolean
}
type Hit = {
  id: string
  kind: string
  content: string
  scope_domain: string
  disclosure_channel: string
  occurred_at?: string
  valid_from?: string
  valid_to?: string
  is_lesson?: boolean
}
type Graph = {
  edges?: Fact[]
  seed_entities?: { canonical_name: string; aliases?: string[] }[]
  cooccurring?: string[]
}
type Failure = {
  rule_id: string
  title: string
  trigger_condition: string
  guidance_body: string
  abandoned_approach: string
  failure_reason: string
  working_alternative: string
}
type Criteria = {
  mode: string
  query: string
  scope: string
  from: string
  to: string
  asOf: string
  stage: boolean
}
type Result = { items: Item[]; note?: string; analysis?: string; staged?: boolean }
const entry = (hit: Hit): Item => ({
  id: hit.id,
  kind: hit.is_lesson ? 'lesson' : hit.kind,
  title: preview(hit.content),
  body: hit.content,
  scope: hit.scope_domain,
  channel: hit.disclosure_channel,
  at: hit.occurred_at || hit.valid_from,
  end: hit.valid_to,
  route: ['episode', 'fact'].includes(hit.kind) ? 'memories' : hit.kind === 'rule' ? 'timeline' : undefined,
})

async function lookup({ mode, query, scope, from, to, asOf, stage }: Criteria): Promise<Result> {
  const params = scope ? { scopes: scope.split(',') } : {}
  if (mode === 'graph') {
    const graph = await mcp<Graph>('query_graph', {
      ...params,
      query_text: query,
      as_of: asInstant(asOf),
      max_results: 100,
    })
    const seeds = (graph.seed_entities || []).map(
      (seed) => seed.canonical_name + (seed.aliases?.length ? '（又名' + seed.aliases.join('、') + '）' : ''),
    )
    const note = [
      seeds.length ? '找到 ' + seeds.join('、') + '。' : '',
      graph.cooccurring?.length ? '经常一起出现的还有' + graph.cooccurring.join('、') + '。' : '',
    ].join('')
    const items = (graph.edges || []).map((edge) => ({
      id: edge.edge_id,
      kind: 'fact',
      title: factSubject(edge) + ' · ' + factValue(edge),
      route: 'memories',
      body: edge.fact_sentence,
      at: edge.valid_from,
      end: edge.valid_to,
      scope: edge.scope_domain,
    }))
    return { items, note }
  }
  if (mode === 'avoid') {
    const { entries } = await mcp<{ entries?: Failure[] }>('check_dead_ends', {
      ...params,
      query,
      max_results: 100,
    })
    const items = (entries || []).map((item) => ({
      id: item.rule_id,
      title: item.title,
      kind: 'graveyard',
      body: [
        ['适用情况', item.trigger_condition],
        ['尝试过的方法', item.abandoned_approach],
        ['失败原因', item.failure_reason],
        ['可行替代', item.working_alternative],
        ['建议', item.guidance_body],
      ]
        .filter(([, v]) => v)
        .map(([k, v]) => '### ' + k + '\n\n' + v)
        .join('\n\n'),
    }))
    return { items }
  }
  let window
  if (from && to) {
    const end = new Date(to + 'T00:00')
    end.setDate(end.getDate() + 1)
    window = { start: asInstant(from + 'T00:00'), end: end.toISOString() }
  }
  if (mode === 'reflect') {
    const response = await mcp<{ synthesized: string; staged_proposal_id?: string }>('reflect_synthesis', {
      ...params,
      topic: query,
      time_window: window,
      read_only: !stage,
    })
    return {
      items: [],
      analysis: reflectionText(response.synthesized),
      staged: !!response.staged_proposal_id,
      note: stage
        ? response.staged_proposal_id
          ? '已提交心智模型修订，等待审核。'
          : '本次未产生可供审核的修订。'
        : '本次只查阅证据，未提交修订。',
    }
  }
  const result = await mcp<Packet>('recall_memory', {
    ...params,
    query,
    time_window: window,
    include_graveyard: true,
  })
  const items = [
    ...(result.explicit_facts || []),
    ...(result.subconscious_hints || []),
    ...(result.graveyard_warnings || []),
  ].map(entry)
  result.archives?.forEach((a) =>
    items.push({
      id: a.record_code,
      scope: a.scope_domain,
      kind: 'archive',
      title: a.title,
      body: a.title,
      route: 'archives',
    }),
  )
  result.observations?.forEach((a, i) =>
    items.push({
      id: String(i),
      scope: a.scope_domain,
      kind: 'observation',
      title: preview(a.summary),
      body: a.summary,
    }),
  )
  result.pinned_mental_models?.forEach((body, i) =>
    items.push({ id: String(i), kind: 'mental_model', title: preview(body), body }),
  )
  return { items, note: result.degraded ? '本次检索不完整，请稍后重试。' : undefined }
}

export function Explore({ initial }: { initial: string }) {
  const [mode, setMode] = useState('recall')
  const [query, setQuery] = useState(initial)
  const [scope, setScope] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [asOf, setAsOf] = useState('')
  const [stage, setStage] = useState(false)
  const [result, setResult] = useState<{ criteria: Criteria; data: Result }>()
  const { busy, run } = useWrite()
  const dates = ['recall', 'reflect'].includes(mode)
  const invalid = dates && (!!from !== !!to || from > to)
  const submit = () =>
    run(async () => {
      if (invalid || (!query.trim() && mode !== 'avoid')) return
      if (
        mode === 'reflect' &&
        stage &&
        !(await ask('同时提交修订？', '证据充分时会生成一份待审核的心智模型修订。'))
      )
        return
      const criteria = { mode, query: query.trim(), scope, from, to, asOf, stage }
      setResult(undefined)
      const data = await lookup(criteria)
      setResult({ criteria, data })
    })
  return (
    <>
      <Panel>
        <Toolbar>
          <FilterChips
            single
            label="查询方式"
            disabled={busy}
            value={mode}
            onChange={(m) => {
              setMode(m)
              setResult(undefined)
            }}
            options={modes}
          />
          <Search value={query} onChange={setQuery} onSubmit={submit} placeholder={prompts[mode]} />
          <FilterChips options={[['', '全部情境'], ...scopes]} value={scope} onChange={setScope} />
          <Button
            variant="primary"
            onClick={submit}
            disabled={busy || invalid || (!query.trim() && mode !== 'avoid')}
          >
            <SearchIcon />
            查询
          </Button>
        </Toolbar>
        {dates && (
          <details>
            <summary className="muted">限定日期{from && to && '（' + from + ' 至 ' + to + '）'}</summary>
            <div className="split">
              <Field label="开始日期">
                <input type="date" value={from} onChange={(e) => setFrom(e.target.value)} />
              </Field>
              <Field label="结束日期（含当天）">
                <input type="date" value={to} onChange={(e) => setTo(e.target.value)} />
              </Field>
            </div>
            <Button
              variant="ghost"
              onClick={() => {
                setFrom('')
                setTo('')
              }}
            >
              清除日期
            </Button>
          </details>
        )}
        {invalid && <div className="danger-text">请选好起止日期，结束日期不能早于开始日期。</div>}
        {mode === 'graph' && (
          <Field label="查看当时有效的事实" hint="留空查看当前关系。">
            <input type="datetime-local" value={asOf} onChange={(e) => setAsOf(e.target.value)} />
          </Field>
        )}
        {mode === 'reflect' && (
          <>
            <label className="inline">
              <input type="checkbox" checked={stage} onChange={(e) => setStage(e.target.checked)} />
              证据充分时提交心智模型修订
            </label>
            <span className="small muted">跨对话比对记录，检查说法是否一致。每分钟可分析一次。</span>
          </>
        )}
      </Panel>
      {busy && <State loading />}
      {result && <Results {...result} />}
    </>
  )
}

function Results({ criteria, data }: { criteria: Criteria; data: Result }) {
  const [page, setPage] = useState(1)
  const [kind, setKind] = useState('')
  const [channel, setChannel] = useState('')
  const [selected, select] = useState<Item>()
  const names = useLoad(() => api<People>('/participants'), [])
  const { mode, scope } = criteria
  const options: Options = [...kinds, ['archive', '档案'], ['observation', '观察']]
  const items = data.items || []
  const filtered = items.filter(
    (item) => matchesFilter(kind, item.kind) && matchesFilter(channel, item.channel || ''),
  )
  const title = choices(modes, mode) + (criteria.query ? ' · ' + criteria.query : '')
  return (
    <Panel title={title} className="memory-ledger">
      {data.note && <div className="muted">{data.note}</div>}
      {data.staged && <Button onClick={() => go('memories', { tab: 'review' })}>查看待审修订</Button>}
      {mode === 'reflect' ? (
        <Rich text={renderNames(data.analysis || '', scope, names.data)} />
      ) : (
        <>
          {mode === 'recall' && items.length > 0 && (
            <Toolbar>
              <FilterChips
                value={kind}
                onChange={(v) => {
                  setKind(v)
                  setPage(1)
                }}
                options={[['', '全部类型'], ...options.filter(([v]) => items.some((i) => i.kind === v))]}
              />
              <FilterChips
                value={channel}
                onChange={(v) => {
                  setChannel(v)
                  setPage(1)
                }}
                options={[['', '全部方式'], ...channels]}
              />
            </Toolbar>
          )}
          {!filtered.length && (
            <Empty title={mode === 'graph' ? '这个时间点没有匹配的有效事实' : '没有匹配的内容'}>
              {mode === 'graph' && '关系图谱只包含已确认的事实。也可以直接在记忆中搜索相关文字。'}
            </Empty>
          )}
          <div className="list">
            {filtered.slice((page - 1) * pageSize, page * pageSize).map((item, index) => (
              <Row
                key={index}
                title={renderNames(item.title, item.scope || scope, names.data)}
                meta={
                  <>
                    <Tag>{choices(options, item.kind, '记录')}</Tag>
                    {item.scope && scopeName(item.scope)}
                    {item.channel && choices(channels, item.channel)} {item.at && when(item.at)}
                  </>
                }
                onClick={() => (item.route === 'archives' ? go('archives', { id: item.id }) : select(item))}
              />
            ))}
          </div>
          <Pager page={page} onChange={setPage} total={filtered.length} />
          {items.length === 100 && (
            <div className="muted small">已显示前 100 条。可缩小搜索范围继续查询。</div>
          )}
        </>
      )}
      {selected && (
        <Modal title={choices(options, selected.kind, '内容')} onClose={() => select(undefined)}>
          {selected.at && (
            <div className="small muted">
              {when(selected.at)}
              {selected.end && ' 至 ' + when(selected.end)}
            </div>
          )}
          <Rich text={renderNames(selected.body, selected.scope || scope, names.data)} />
          {selected.route && (
            <Button onClick={() => go(selected.route!, { id: selected.id })}>
              <BookMarked />
              查阅原记录
            </Button>
          )}
        </Modal>
      )}
    </Panel>
  )
}
