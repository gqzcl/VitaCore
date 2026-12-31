import { useState } from 'react'
import {
  BookOpen,
  ChevronRight,
  CircleCheck,
  Clock3,
  Feather,
  Lightbulb,
  Link2,
  Network,
  UserRound,
} from 'lucide-react'
import { api, mcp } from './api'
import {
  ask,
  Button,
  Empty,
  Field,
  go,
  Modal,
  notify,
  Page,
  Pager,
  Panel,
  Rich,
  Row,
  scopeName,
  scopes,
  Search,
  FilterChips,
  Select,
  State,
  Tag,
  Toolbar,
  useDebounced,
  useLoad,
  useParam,
  when,
} from './ui'
import { choices, kinds, pageSize, preview, useWrite, type Options, type People } from './MemoriesData'
import './MemoriesTimeline.css'

type Node = {
  id: string
  kind: string
  scope: string
  summary: string
  occurred_at: string
  recorded_at: string
  time_basis?: string
}
type Cursor = Pick<Node, 'occurred_at' | 'id'>
type TimelinePage = {
  nodes: Node[]
  total: number
  has_more: boolean
  next_cursor?: Cursor
  links: { from: string; to: string; relation: string }[]
}
const kindsInTime = kinds.filter(([value]) => ['event', 'lesson', 'memory', 'fact', 'rule'].includes(value))
const relations: Options = [
  ['related', '与之相关'],
  ['derived_from', '提炼自'],
  ['corrects', '修正了'],
  ['reported_cause', '被认为导致了'],
  ['continues', '接续了'],
  ['supports', '为这条经验提供支持'],
  ['challenges', '为这条经验提供反例'],
]
const incoming: Options = [
  ['related', '与之相关'],
  ['derived_from', '由此提炼'],
  ['corrects', '后续修正'],
  ['reported_cause', '记录中提到的原因'],
  ['continues', '后续经历'],
  ['supports', '支持这条经验'],
  ['challenges', '对这条经验的反例'],
]

// Links point from the correction to its predecessor. A fork is not a sequence.
export function corrections(data: TimelinePage) {
  const nodes = new Map(data.nodes.map((n) => [n.id, n]))
  const next = new Map<string, Set<string>>(),
    previous = new Map<string, Set<string>>()
  const connect = (index: Map<string, Set<string>>, a: string, b: string) => {
    if (!index.has(a)) index.set(a, new Set())
    index.get(a)!.add(b)
  }
  for (const { relation, from, to } of data.links || [])
    if (relation === 'corrects') {
      connect(next, to, from)
      connect(previous, from, to)
    }
  const paths: Node[][] = []
  for (const start of next.keys()) {
    if (previous.has(start)) continue
    const path = [start]
    let cursor = start
    while (next.get(cursor)?.size === 1) {
      const [id] = next.get(cursor)!
      if (previous.get(id)?.size !== 1 || path.includes(id)) break
      path.push(id)
      cursor = id
    }
    if (!next.has(cursor) && path.length > 1 && path.every((id) => nodes.has(id)))
      paths.push(path.map((id) => nodes.get(id)!))
  }
  return paths
}
function Changes({ data, open }: { data: TimelinePage; open: (id: string) => void }) {
  const chains = corrections(data)
  if (!chains.length) return null
  return (
    <details className="corrections">
      <summary>查看本页的 {chains.length} 组修正轨迹</summary>
      {chains.map((chain) => (
        <ol key={chain[0].id}>
          {chain.map((item, i) => (
            <li key={item.id}>
              <button onClick={() => open(item.id)}>
                <span className="small muted">
                  {i === 0 ? '原记录' : '后续修正'}　{nodeTime(item)}
                </span>
                <span className="clamp">{preview(item.summary)}</span>
              </button>
            </li>
          ))}
        </ol>
      ))}
    </details>
  )
}

function nodeTime(node: Node) {
  const basis = node.time_basis === 'recorded' ? '记录于 ' : node.time_basis === 'period' ? '始于 ' : ''
  return basis + when(node.occurred_at)
}

function useTimeline(query: string, kind: string, scope = '', order = 'desc') {
  const [history, setHistory] = useState<Cursor[]>([])
  const cursor = history.at(-1)
  const params = new URLSearchParams({ q: query, kind, scope, order, limit: String(pageSize) })
  if (cursor) {
    params.set('cursor_at', cursor.occurred_at)
    params.set('cursor_id', cursor.id)
  }
  const { data, loading, error, reload } = useLoad(
    () => api<TimelinePage>('/timeline?' + params),
    [params.toString()],
  )
  const page = history.length + 1
  const move = (next: number) => {
    if (next < page) setHistory(history.slice(0, next - 1))
    else if (next === page + 1 && data?.next_cursor) setHistory([...history, data.next_cursor])
  }
  const pager = data && (
    <Pager page={page} onChange={move} total={data.total} hasNext={data.has_more} size={pageSize} />
  )
  return { data, loading, error, reload, pager, reset: () => setHistory([]) }
}

const nodeIcon = (kind: string) => {
  switch (kind) {
    case 'event':
      return <Clock3 />
    case 'lesson':
      return <Lightbulb />
    case 'fact':
      return <Network />
    case 'rule':
      return <BookOpen />
    default:
      return <Feather />
  }
}

export function Timeline() {
  const [initial] = useParam('q')
  return <TimelineList key={initial} initial={initial} />
}

function TimelineList({ initial }: { initial: string }) {
  const [search, setSearch] = useState(initial)
  const [id, open] = useParam('id')
  const [scope, setScope] = useState('')
  const [kind, setKind] = useState('')
  const [order, setOrder] = useState('desc')
  const page = useTimeline(useDebounced(search.trim()), kind, scope, order)
  const filter = (setter: (value: string) => void) => (value: string) => {
    setter(value)
    page.reset()
  }
  return (
    <Page title="时间线" description="按发生时间串起经历、事实和经验。未注明发生时间的经历按记录时间排列。">
      <Panel>
        <Toolbar>
          <Search value={search} onChange={filter(setSearch)} placeholder="搜索主题或时间，如 昨天 部署" />
          <FilterChips value={scope} onChange={filter(setScope)} options={[['', '全部情境'], ...scopes]} />
          <FilterChips value={kind} onChange={filter(setKind)} options={[['', '全部类型'], ...kindsInTime]} />
          <FilterChips
            single
            value={order}
            onChange={filter(setOrder)}
            options={[
              ['desc', '从近到远'],
              ['asc', '从早到晚'],
            ]}
            label="时间顺序"
          />
        </Toolbar>
        <State loading={page.loading} error={page.error} retry={page.reload}>
          {!page.data?.nodes.length && <Empty title="这段时间内没有匹配记录" />}
          {page.data && <Changes data={page.data} open={open} />}
          <div className="memory-sequence">
            {page.data?.nodes.map((node, index, all) => {
              const day = new Date(node.occurred_at).toLocaleDateString('zh-CN', {
                month: 'long',
                day: 'numeric',
                year: 'numeric',
                weekday: 'short',
              })
              const sameDay =
                index > 0 &&
                new Date(all[index - 1].occurred_at).toDateString() ===
                  new Date(node.occurred_at).toDateString()
              const count = page.data?.links.filter((l) => l.from === node.id || l.to === node.id).length || 0
              return (
                <div key={node.id}>
                  {!sameDay && <h3 className="day-divider">{day}</h3>}
                  <button className="memory-moment" onClick={() => open(node.id)}>
                    <span className="memory-stamp">
                      <span className="memory-marker">{nodeIcon(node.kind)}</span>
                      <span className="small muted" title={nodeTime(node)}>
                        {node.time_basis === 'recorded'
                          ? '记录于 '
                          : node.time_basis === 'period'
                            ? '始于 '
                            : ''}
                        {new Date(node.occurred_at).toLocaleTimeString('zh-CN', {
                          hour: '2-digit',
                          minute: '2-digit',
                        })}
                      </span>
                    </span>
                    <span className="memory-excerpt">
                      <span className="inline small muted">
                        <Tag
                          tone={
                            node.kind === 'lesson'
                              ? 'amber'
                              : node.kind === 'fact'
                                ? 'mint'
                                : node.kind === 'event'
                                  ? 'blue'
                                  : 'violet'
                          }
                        >
                          {choices(kinds, node.kind)}
                        </Tag>
                        {scopeName(node.scope)}
                        {count > 0 && (
                          <span className="inline">
                            <Link2 size={14} />
                            {count} 条关联
                          </span>
                        )}
                      </span>
                      <span>{preview(node.summary)}</span>
                    </span>
                    <ChevronRight className="muted" size={16} />
                  </button>
                </div>
              )
            })}
          </div>
          {page.pager}
        </State>
      </Panel>
      {id && <Moment key={id} id={id} open={open} refresh={page.reload} />}
    </Page>
  )
}

function Moment({ id, open, refresh }: { id: string; open: (s: string) => void; refresh: () => void }) {
  const { data, loading, error, reload } = useLoad(
    () => api<TimelinePage>('/timeline?anchor_id=' + encodeURIComponent(id)),
    [id],
  )
  const [mode, setMode] = useState('')
  const [page, setPage] = useState(1)
  const { busy, run } = useWrite()
  const node = data?.nodes.find((n) => n.id === id)
  const links = (data?.links || []).filter((l) => l.from === id || l.to === id)
  const done = () => {
    setMode('')
    reload()
    refresh()
  }
  const forget = () =>
    run(async () => {
      if (
        !(await ask(
          '遗忘这次经历？',
          '这次经历及其关联将移除，相近内容会被阻止再次写入。原始会话会保留。此操作无法撤回。',
        ))
      )
        return
      await mcp('memory_forget', { memory_id: id })
      notify('已遗忘这次经历')
      open('')
      refresh()
    })
  return (
    <Modal
      title={node ? choices(kinds, node.kind, '内容') + '与关联' : '时间线详情'}
      onClose={() => open('')}
    >
      <State loading={loading} error={error} retry={reload}>
        {!node && (
          <Empty title="这条内容不在当前时间线中">已失效、受限或仅供静默参考的内容不显示在时间线。</Empty>
        )}
        {node && (
          <>
            <div className="inline small muted">
              <Tag>{scopeName(node.scope)}</Tag>
              {nodeTime(node)}
            </div>
            <Rich text={node.summary} />
            {node.occurred_at !== node.recorded_at && (
              <div className="small muted">收录于 {when(node.recorded_at)}</div>
            )}
            <div className="inline">
              {node.kind === 'event' && (
                <Button onClick={() => setMode('person')}>
                  <UserRound />
                  标注人物
                </Button>
              )}
              {['memory', 'lesson', 'fact'].includes(node.kind) && (
                <Button
                  onClick={() => go('memories', { id, tab: node.kind === 'fact' ? 'edges' : 'episodes' })}
                >
                  <BookOpen />
                  查阅原记录
                </Button>
              )}
              <Button onClick={() => setMode('link')}>
                <Link2 />
                添加关联
              </Button>
            </div>
            {links.length > 0 && (
              <Panel title="相关内容">
                <div className="list">
                  {links.slice((page - 1) * pageSize, page * pageSize).map((link) => {
                    const from = link.from === id
                    const other = data?.nodes.find((n) => n.id === (from ? link.to : link.from))
                    return (
                      other && (
                        <Row
                          key={link.from + link.to + link.relation}
                          onClick={() => open(other.id)}
                          title={choices(from ? relations : incoming, link.relation, '关联')}
                          description={preview(other.summary)}
                          meta={
                            <>
                              {choices(kinds, other.kind)} {nodeTime(other)}
                            </>
                          }
                        />
                      )
                    )
                  })}
                </div>
                {links.length > pageSize && <Pager page={page} total={links.length} onChange={setPage} />}
              </Panel>
            )}
            {node.kind === 'event' && (
              <div>
                <Button variant="danger" disabled={busy} onClick={forget}>
                  遗忘这次经历
                </Button>
              </div>
            )}
            {mode === 'person' && <Assign node={node} close={() => setMode('')} done={done} />}
            {mode === 'link' && <LinkEditor node={node} close={() => setMode('')} done={done} />}
          </>
        )}
      </State>
    </Modal>
  )
}

type EditProps = { node: Node; close: () => void; done: () => void }
function LinkEditor({ node, close, done }: EditProps) {
  const [search, setSearch] = useState('')
  const [relation, setRelation] = useState('related')
  const [target, setTarget] = useState<Node>()
  const options = node.kind === 'event' ? relations : relations.slice(0, 4)
  const kind =
    relation === 'continues' ? 'event' : ['supports', 'challenges'].includes(relation) ? 'lesson' : ''
  const page = useTimeline(useDebounced(search.trim()), kind)
  const { busy, run } = useWrite()
  const link = () =>
    run(async () => {
      if (!target || !(await ask('保存这条关联？', '两条内容会按照所选方向关联，原文保持不变。'))) return
      await mcp('link_memory', { from: node.id, to: target.id, relation })
      notify('已关联')
      done()
    })
  const list = page.data?.nodes.filter(
    (n) =>
      n.id !== node.id && (kind !== 'event' || Date.parse(n.occurred_at) <= Date.parse(node.occurred_at)),
  )
  return (
    <Modal
      title="添加关联"
      onClose={close}
      footer={
        <Button variant="primary" disabled={!target || busy} onClick={link}>
          保存关联
        </Button>
      }
    >
      <Row title="当前内容" description={preview(node.summary)} />
      <Select
        value={relation}
        onChange={(v) => {
          setRelation(v)
          setTarget(undefined)
          page.reset()
        }}
        options={options}
        label="关系"
      />
      {target ? (
        <Panel title="已选内容" actions={<Button onClick={() => setTarget(undefined)}>重选</Button>}>
          <Rich text={target.summary} />
        </Panel>
      ) : (
        <>
          <Search
            value={search}
            onChange={(v) => {
              setSearch(v)
              page.reset()
            }}
            placeholder="搜索要关联的内容"
          />
          <State loading={page.loading} error={page.error} retry={page.reload}>
            {!list?.length && <Empty title="当前页没有可选内容">试试其他关键词或翻页。</Empty>}
            <div className="list">
              {list?.map((n) => (
                <Row
                  title={choices(kinds, n.kind) + ' · ' + nodeTime(n)}
                  description={preview(n.summary)}
                  key={n.id}
                  onClick={() => setTarget(n)}
                />
              ))}
            </div>
            {page.pager}
          </State>
        </>
      )}
    </Modal>
  )
}

function Assign({ node, close, done }: EditProps) {
  const names = useLoad(() => api<People>('/participants'), [])
  const [who, setWho] = useState('')
  const [range, setRange] = useState([0, 0])
  const selected = node.summary.slice(range[0], range[1])
  const { busy, run } = useWrite()
  const save = () =>
    run(async () => {
      if (!selected || !who) return
      const [start, end] = range.map((i) => Array.from(node.summary.slice(0, i)).length)
      await api('/participants/event', 'PUT', {
        event_id: node.id,
        expected: node.summary,
        start,
        end,
        person: who,
      })
      notify('已绑定这一处称呼')
      done()
    })
  const people: Options = [['', '请选择人物']]
  if (names.data) {
    people.push(['owner', names.data.owner + '（本人）'], ['agent', names.data.agent + '（助手）'])
    for (const p of names.data.people || [])
      if (p.scope === node.scope) people.push([p.id, p.name + (p.context ? '（' + p.context + '）' : '')])
  }
  return (
    <Modal
      title="标注人物"
      onClose={close}
      footer={
        <Button variant="primary" disabled={busy || !selected || !who} onClick={save}>
          <CircleCheck />
          绑定称呼
        </Button>
      }
    >
      <State loading={names.loading} error={names.error} retry={names.reload}>
        <Field label="选中原文里的一处称呼" hint="仅本次选中的称呼会随人物设置更新，不能修改引语。">
          <textarea
            readOnly
            value={node.summary}
            rows={7}
            onSelect={(e) => setRange([e.currentTarget.selectionStart, e.currentTarget.selectionEnd])}
          />
        </Field>
        <Field label={selected ? '“' + selected + '” 指的是' : '人物'}>
          <Select label="人物" value={who} onChange={setWho} options={people} />
        </Field>
        <Button onClick={() => go('settings', { tab: 'people' })}>管理人物</Button>
      </State>
    </Modal>
  )
}
