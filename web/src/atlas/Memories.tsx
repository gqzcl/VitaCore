import { useState } from 'react'
import { BookOpen, CheckCheck, FilePenLine, LucideRoute, Network, Pin, Plus } from 'lucide-react'
import { api } from './api'
import {
  ask,
  Button,
  Empty,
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
  State,
  Tabs,
  Tag,
  Toolbar,
  useDebounced,
  useLoad,
  useParam,
  when,
} from './ui'
import {
  changeText,
  channels,
  choices,
  content,
  detail,
  factSubject,
  factValue,
  kinds,
  pageSize,
  predicates,
  preview,
  reflectionText,
  renderNames,
  trustStates,
  useWrite,
  visibleSource,
  type Options,
  type People,
  type Proposal,
  type Snapshot,
} from './MemoriesData'
import { EntryEditor, ForgetText, MemoryDetail, Trust } from './MemoriesEntry'
import { Explore } from './MemoriesExplore'
export { Timeline } from './MemoriesTimeline'

const views: Options = [
  ['episodes', '记忆'],
  ['edges', '事实'],
  ['review', '待审核'],
  ['proposals', '修订记录'],
  ['routing', '自动整理'],
  ['recall', '回忆查询'],
]
const decisions: Options = [
  ['pending', '待审核'],
  ['accepted', '已采纳'],
  ['rejected', '已驳回'],
]
const routes: Options = [
  ['event', '经历'],
  ['fact', '事实'],
  ['lesson', '经验'],
  ['archive', '档案'],
  ['skip', '跳过'],
  ['blocked', '已拦截'],
]
const categories: Options = [
  ['pinned', '置顶'],
  ['lesson', '经验'],
  ['impression', '印象'],
  ['shared_experience', '共同经历'],
]
const queueOptions = (c: Snapshot['counts']): Options => [
  ['proposals', '修订（' + c.pending_proposals + '）'],
  ['episodes', '记忆（' + c.pending_episodes + '）'],
  ['edges', '事实（' + c.pending_edges + '）'],
]

export function Memories() {
  const [tab, setTab] = useParam('tab', 'episodes')
  const [q] = useParam('q')
  const [scope] = useParam('scope')
  const [id, open] = useParam('id')
  const [create, setCreate] = useParam('create')
  const [forget, setForget] = useState(false)
  const [version, update] = useState(0)
  const refresh = () => update((value) => value + 1)
  const view = views.some(([v]) => tab === v) ? tab : 'episodes'
  return (
    <Page
      title="记忆库"
      description="查阅记下的内容，核对出处与提及方式。"
      actions={
        <>
          <Button variant="ghost" onClick={() => setForget(true)}>
            按内容遗忘
          </Button>
          <Button variant="primary" onClick={() => setCreate('1')}>
            <Plus />
            写入记忆
          </Button>
        </>
      }
    >
      <Tabs value={view} onChange={setTab} items={views} />
      {view === 'recall' ? (
        <Explore key={q + ':' + version} initial={q} />
      ) : (
        <Ledger
          key={view + ':' + q + ':' + scope}
          tab={view}
          initialScope={scope}
          initial={q}
          open={open}
          version={version}
          refresh={refresh}
        />
      )}
      {id && <MemoryDetail key={id} id={id} close={() => open('')} refresh={refresh} />}
      {create === '1' && <EntryEditor close={() => setCreate('')} refresh={refresh} />}
      {forget && <ForgetText close={() => setForget(false)} refresh={refresh} />}
    </Page>
  )
}

function Ledger({
  tab,
  initial,
  initialScope,
  open,
  version,
  refresh,
}: {
  tab: string
  initial: string
  initialScope: string
  open: (id: string) => void
  version: number
  refresh: () => void
}) {
  const review = tab === 'review'
  const [queue, setQueue] = useState('')
  const [search, setSearch] = useState(initial)
  const [scope, setScope] = useState(choices(scopes, initialScope) ? initialScope : '')
  const [kind, setKind] = useState('')
  const [status, setStatus] = useState('')
  const [channel, setChannel] = useState('')
  const [proposal, setProposal] = useState<Proposal>()
  const [page, setPage] = useState(1)
  const q = useDebounced(search.trim())
  const filter = (setter: (v: string) => void) => (value: string) => {
    setter(value)
    setPage(1)
  }
  const view = review ? queue || 'proposals' : tab
  const route = view === 'routing'
  const edits = view === 'proposals'
  const records = !edits && !route
  const params = new URLSearchParams({
    view,
    scope,
    limit: String(pageSize),
    offset: String((page - 1) * pageSize),
  })
  if (!route) params.set('q', q)
  if (edits) params.set('proposal_status', review ? 'pending' : status)
  if (records && !review) params.set('channel', channel)
  if (records) params.set('trust_state', review ? 'candidate' : status)
  if (!review) params.set('kind', kind)
  const ledger = useLoad(async () => {
    const fetch = () => api<Snapshot>('/memories?' + params)
    let result = await fetch()
    // Default to a nonempty queue. All counts are tenant-wide, regardless of search.
    if (review && !queue && result.counts.pending_proposals === 0) {
      const c = result.counts
      params.set('view', c.pending_episodes ? 'episodes' : c.pending_edges ? 'edges' : 'proposals')
      if (params.get('view') !== 'proposals') {
        params.delete('proposal_status')
        params.set('trust_state', 'candidate')
        result = await fetch()
      }
    }
    return { result, current: params.get('view')! }
  }, [params.toString(), version, queue])
  const names = useLoad(
    () => (edits || review ? api<People>('/participants') : Promise.resolve(undefined)),
    [edits, review],
  )
  const data = ledger.data?.result
  const current = ledger.data?.current
  const c = data?.counts
  let total: number | undefined
  if (c && !q && !scope && !kind && !status && !channel) {
    if (review)
      total =
        current === 'episodes'
          ? c.pending_episodes
          : current === 'edges'
            ? c.pending_edges
            : c.pending_proposals
    else if (current === 'episodes') total = c.episodes_total
    else if (current === 'edges') total = c.edges_total
  }
  const count =
    data &&
    data.episodes.length + data.edges.length + data.edit_proposals.length + (data.routing?.length || 0)
  const options = route ? routes : view === 'edges' ? predicates : categories
  return (
    <Panel className="memory-ledger">
      <Toolbar>
        {!route && (
          <Search
            value={search}
            onChange={filter(setSearch)}
            placeholder={review ? '搜索待审内容' : edits ? '搜索修订正文或原因' : '搜索正文或主题'}
          />
        )}
        <FilterChips options={[['', '全部情境'], ...scopes]} value={scope} onChange={filter(setScope)} />
        {!review && !edits && (
          <FilterChips options={[['', '全部类型'], ...options]} value={kind} onChange={filter(setKind)} />
        )}
        {!review && !route && (
          <FilterChips
            options={[['', '全部状态'], ...(edits ? decisions : trustStates)]}
            value={status}
            onChange={filter(setStatus)}
          />
        )}
        {records && !review && (
          <FilterChips
            options={[['', '全部方式'], ...channels]}
            value={channel}
            onChange={filter(setChannel)}
          />
        )}
      </Toolbar>
      {review && c && <Tabs value={current || view} onChange={filter(setQueue)} items={queueOptions(c)} />}
      {route && <span className="small muted">查看每次对话整理后的去向。已遗忘的会话不会出现在这里。</span>}
      <State loading={ledger.loading} error={ledger.error} retry={ledger.reload}>
        {count === 0 && <Empty title={review && total === 0 ? '这个队列已审完' : '没有符合条件的记录'} />}
        {data && (
          <div className="list">
            {data.episodes.map((ep) => (
              <Row
                key={ep.episode_id}
                onClick={() => open(ep.episode_id)}
                icon={ep.is_pinned ? <Pin /> : <BookOpen />}
                title={preview(ep.summary_text)}
                meta={
                  <>
                    <Tag>{scopeName(ep.scope_domain)}</Tag>
                    {choices(kinds, ep.thematic_scope)} {when(ep.created_at)}
                    {ep.disclosure_channel === 'subconscious' && <Tag tone="gray">静默参考</Tag>}
                  </>
                }
                aside={<Trust record={ep} />}
              />
            ))}
            {data.edges.map((fact) => (
              <Row
                key={fact.edge_id}
                icon={<Network />}
                onClick={() => open(fact.edge_id)}
                title={preview(fact.fact_sentence)}
                description={factSubject(fact) + ' · ' + factValue(fact)}
                meta={
                  <>
                    <Tag>{scopeName(fact.scope_domain)}</Tag>
                    {when(fact.system_from)}
                    {fact.conflict_flag && fact.trust_state === 'candidate' && <Tag tone="rose">有冲突</Tag>}
                  </>
                }
                aside={<Trust record={fact} />}
              />
            ))}
            {data.edit_proposals.map((p) => {
              const change = changeText(p)
              return (
                <Row
                  key={p.proposal_id}
                  icon={<FilePenLine />}
                  onClick={() => setProposal(p)}
                  title={preview(
                    renderNames(reflectionText(change.body || change.reason), p.scope_domain, names.data),
                  )}
                  meta={
                    <>
                      <Tag>{scopeName(p.scope_domain)}</Tag>
                      {change.target} {when(p.created_at)}
                    </>
                  }
                  aside={
                    <Tag tone={p.status === 'pending' ? 'amber' : p.status === 'accepted' ? 'mint' : 'gray'}>
                      {choices(decisions, p.status, '未确认')}
                    </Tag>
                  }
                />
              )
            })}
            {data.routing?.map((r) => (
              <Row
                key={r.job_id}
                icon={<LucideRoute />}
                title={r.reason || choices(routes, r.kind, '已整理')}
                description={r.preview && preview(r.preview)}
                meta={
                  <>
                    <Tag>{scopeName(r.scope_domain)}</Tag>
                    {when(r.created_at)} {r.method === 'llm' ? '模型整理' : '自动判断'}
                  </>
                }
                aside={
                  <Tag tone={['skip', 'blocked'].includes(r.kind) ? 'gray' : 'blue'}>
                    {choices(routes, r.kind, '已整理')}
                  </Tag>
                }
                onClick={
                  r.episode_id
                    ? () => (r.is_event ? go('timeline', { id: r.episode_id! }) : open(r.episode_id!))
                    : undefined
                }
              />
            ))}
          </div>
        )}
        <Pager page={page} onChange={setPage} total={total} hasNext={data?.has_more} size={pageSize} />
      </State>
      {proposal && (
        <ProposalDetail
          proposal={proposal}
          names={names.data}
          close={() => setProposal(undefined)}
          refresh={refresh}
        />
      )}
    </Panel>
  )
}

function ProposalDetail({
  proposal: p,
  names,
  close,
  refresh,
}: {
  proposal: Proposal
  names?: People
  close: () => void
  refresh: () => void
}) {
  const change = changeText(p)
  const model = p.target_table === 'mental_models'
  const pending = p.status === 'pending'
  const current = useLoad(
    () => (pending && !model && p.target_id ? detail(p.target_id) : Promise.resolve(undefined)),
    [p],
  )
  const { busy, run } = useWrite()
  const decide = (accept: boolean) =>
    run(async () => {
      const effect = model
        ? '系统将重新核实证据，再将归纳出的内容写入心智模型。'
        : change.target === '事实'
          ? '新事实将从现在起生效，未设失效时间。重叠的排他事实会失效。'
          : '这段正文会直接替换原记忆。'
      if (
        !(await ask(
          accept ? '确认采纳修订？' : '确认驳回修订？',
          accept ? effect : '保留现有内容，结束本次审核。',
        ))
      )
        return
      await api('/memories/proposal', 'PUT', {
        proposal_id: p.proposal_id,
        action: accept ? 'approve' : 'reject',
      })
      notify(accept ? '修订已生效' : '已驳回修订')
      refresh()
      close()
    })
  return (
    <Modal
      title={change.target + '修订'}
      onClose={close}
      footer={
        pending && (
          <>
            <Button variant="danger" disabled={busy} onClick={() => decide(false)}>
              驳回
            </Button>
            <Button
              variant="primary"
              disabled={busy || !change.applies || (!model && !current.data)}
              onClick={() => decide(true)}
            >
              <CheckCheck />
              采纳修订
            </Button>
          </>
        )
      }
    >
      <div className="inline small muted">
        <Tag>{choices(decisions, p.status)}</Tag>
        {visibleSource(p.source_trust_tier)} · {when(p.created_at)}
      </div>
      <Rich text={renderNames(change.reason, p.scope_domain, names)} />
      {pending && !model && (
        <Panel title="当前内容">
          <State loading={current.loading} error={current.error} retry={current.reload}>
            {current.data ? (
              <>
                <Rich text={content(current.data)} />
                {'edge_id' in current.data && (
                  <Rich text={factSubject(current.data) + ' · ' + factValue(current.data)} />
                )}
              </>
            ) : (
              <span className="muted">原记录已失效或未指定。</span>
            )}
          </State>
        </Panel>
      )}
      <Panel title={pending ? '采纳后写入' : '提议内容'}>
        <Rich
          text={renderNames(
            (model ? reflectionText(change.body) : change.body) || '没有可应用的正文。',
            p.scope_domain,
            names,
          )}
        />
        {change.value && <Rich text={'新的取值 · ' + change.value} />}
      </Panel>
      {p.decided_at && <div className="small muted">处理于 {when(p.decided_at)}</div>}
    </Modal>
  )
}
