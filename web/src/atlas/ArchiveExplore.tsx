import { useContext, useState } from 'react'
import { BookOpen, FileClock, Network } from 'lucide-react'
import { mcp } from './api'
import {
  Button,
  Empty,
  Field,
  Modal,
  Pager,
  Panel,
  Rich,
  Row,
  Search,
  FilterChips,
  State,
  Tag,
  Toolbar,
  useLoad,
  when,
} from './ui'
import {
  actions,
  author,
  categoryName,
  excerpt,
  entryNames,
  linkNames,
  pageSize,
  reviewNames,
  type Detail,
  type Graph,
  type Proposal,
} from './ArchiveData'
import {
  ArchiveContext,
  ArchiveList,
  CategorySelect,
  Contents,
  useArchiveWrite,
  useDelayed,
} from './ArchiveKit'

export function ArchiveReviews() {
  const { revision, categories } = useContext(ArchiveContext)
  const [status, setStatus] = useState('pending')
  const [query, setQuery] = useState('')
  const [marks, setMarks] = useState<string[]>([])
  const [proposal, setProposal] = useState<Proposal>()
  const keyword = useDelayed(query)
  const { data, loading, error, reload } = useLoad(
    () =>
      mcp<{ proposals: Proposal[]; next_before_id?: string }>('kb_list_proposals', {
        status,
        query: keyword,
        before_id: marks.at(-1),
        limit: pageSize,
      }),
    [keyword, marks, status, revision],
  )
  return (
    <Panel>
      <Toolbar>
        <Search
          value={query}
          onChange={(v) => {
            setQuery(v)
            setMarks([])
          }}
          placeholder="搜索提案内容、档案编号或审核意见"
        />
        <FilterChips
          label="审核状态"
          value={status}
          onChange={(v) => {
            setStatus(v)
            setMarks([])
          }}
          options={[['', '全部状态'], ...Object.entries(reviewNames)]}
        />
      </Toolbar>
      <State loading={loading || keyword !== query} error={error} retry={reload}>
        {!data?.proposals.length ? (
          <Empty title="没有符合条件的提案" />
        ) : (
          <div className="list">
            {data.proposals.map((p) => (
              <Row
                key={p.proposal_id}
                icon={<FileClock />}
                title={
                  actions[p.action_type] +
                  '　' +
                  (p.proposed_payload.title ||
                    p.target_record_code ||
                    categoryName(categories, p.category_slug))
                }
                meta={
                  <>
                    <Tag>{reviewNames[p.status]}</Tag>
                    {when(p.created_at)}
                  </>
                }
                description={excerpt(
                  p.change_note ||
                    p.proposed_payload.summary ||
                    p.proposed_payload.entry_text ||
                    p.review_note,
                )}
                onClick={() => setProposal(p)}
              />
            ))}
          </div>
        )}
        <Pager
          page={marks.length + 1}
          hasNext={!!data?.next_before_id}
          onChange={(page) =>
            setMarks(
              data?.next_before_id && page > marks.length + 1
                ? [...marks, data.next_before_id]
                : marks.slice(0, page - 1),
            )
          }
        />
      </State>
      {proposal && (
        <ProposalReader
          proposal={proposal}
          close={() => setProposal(undefined)}
          decided={() => {
            setMarks([])
            setProposal(undefined)
          }}
        />
      )}
    </Panel>
  )
}

function ProposalReader({
  proposal: p,
  close,
  decided,
}: {
  proposal: Proposal
  close: () => void
  decided: () => void
}) {
  const { busy, write } = useArchiveWrite()
  const [note, setNote] = useState('')
  const payload = p.proposed_payload
  const kind = p.action_type
  const code = p.target_record_code || payload.record_code || payload.src_code
  const { data, error, loading, reload } = useLoad(
    async () =>
      kind === 'create'
        ? undefined
        : mcp<Detail>('kb_get_record', { record_code: code, include_versions: kind === 'rollback' }),
    [code, kind],
  )
  const previous = data?.record
  const target = data?.versions?.find((v) => v.version_no === payload.target_version)
  const stale = Boolean(
    previous && payload.expected_version && previous.current_version !== payload.expected_version,
  )
  const pending = p.status === 'pending'
  const visible = kind === 'create' || (previous && (kind !== 'rollback' || target))
  const relation = payload.relation_type
    ? linkNames[payload.relation_type] || payload.relation_type
    : payload.action === 'remove'
      ? '全部关联'
      : '关联'
  const consequence: Record<string, string> = {
    create: '新建一份档案，立即可以检索和阅读。',
    update: '将修订后的正文和信息保存为新版本，可以在历史版本中恢复。',
    append: '在当前档案的日志中追加以下内容，保留现有正文。',
    rollback: '将第 ' + payload.target_version + ' 版恢复为最新版本，保留修订历史。',
    delete: '把档案移入回收站，从检索和关联图谱中隐藏。',
    link:
      (payload.action === 'remove' ? '解除' : '建立') +
      ' ' +
      payload.src_code +
      ' 指向 ' +
      payload.dst_code +
      ' 的「' +
      relation +
      '」关系。',
  }
  function decide(approve: boolean) {
    write(
      'kb_review_proposal',
      { proposal_id: p.proposal_id, action: approve ? 'approve' : 'reject', review_note: note },
      approve ? '提案已通过并应用' : '提案已驳回',
      decided,
      approve
        ? ['确认通过提案？', consequence[kind]]
        : ['确认驳回提案？', '保留原档案，提案将标记为已驳回。'],
    )
  }
  return (
    <Modal
      title={actions[kind]}
      onClose={close}
      wide
      footer={
        pending && (
          <>
            <Button disabled={busy} onClick={() => decide(false)}>
              驳回
            </Button>
            <Button
              variant="primary"
              disabled={busy || loading || stale || !visible || !!error}
              onClick={() => decide(true)}
            >
              通过并应用
            </Button>
          </>
        )
      }
    >
      <div className="inline">
        <Tag>{reviewNames[p.status]}</Tag>
        {code}
        <span className="muted small">
          {author(p.proposer_actor)}　{when(p.created_at)}
        </span>
      </div>
      {p.change_note && <Rich text={p.change_note} />}
      <Panel title={pending ? '通过后将发生什么' : '提案内容'}>
        <span>{consequence[kind]}</span>
        {kind === 'append' && (
          <>
            <Tag>{entryNames[payload.entry_kind || 'log']}</Tag>
            <Rich text={payload.entry_text} />
          </>
        )}
        {kind === 'link' && payload.note && <Rich text={payload.note} />}
        {kind === 'create' && <Contents record={payload} />}
        {!!payload.related_codes?.length && <span>同时关联 {payload.related_codes.join('、')}</span>}
        <State loading={loading} error={error} retry={reload}>
          {pending && stale && <span className="danger-text">档案已被其他人修改，请驳回后重新提议。</span>}
          {kind === 'update' && previous && (
            <Contents record={pending ? { ...previous, ...payload } : payload} />
          )}
          {kind === 'rollback' && (target ? <Contents record={target} /> : <span>未找到可恢复的版本</span>)}
        </State>
      </Panel>
      {previous && (
        <details className="archive-details" open={kind === 'delete'}>
          <summary>当前档案 · 第 {previous.current_version} 版</summary>
          <Contents record={previous} />
        </details>
      )}
      {pending ? (
        <Field label="审核意见">
          <textarea rows={3} value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
      ) : (
        <>
          <span className="muted small">审核于 {when(p.decided_at)}</span>
          <Rich text={p.review_note} />
        </>
      )}
    </Modal>
  )
}

export function ArchiveNetwork() {
  const { revision } = useContext(ArchiveContext)
  const [category, setCategory] = useState('')
  const [query, setQuery] = useState('')
  const [center, setCenter] = useState('')
  const keyword = useDelayed(query)
  const { data, loading, error, reload } = useLoad(
    () =>
      mcp<Graph>('kb_link_graph', {
        category_slug: category,
        center_code: center,
        max_nodes: 500,
      }),
    [category, center, revision],
  )
  return (
    <Panel>
      <Toolbar>
        <Search
          value={query}
          onChange={setQuery}
          placeholder="按标题查找，或输入编号按回车定位"
          onSubmit={() => {
            if (/^[A-Za-z0-9]+-\d+$/.test(query.trim())) {
              setCenter(query.trim().toUpperCase())
              setQuery('')
            }
          }}
        />
        <CategorySelect
          value={category}
          onChange={(v) => {
            setCategory(v)
            setCenter('')
            setQuery('')
          }}
        />
        {center && (
          <Button
            onClick={() => {
              setCenter('')
              setQuery('')
            }}
          >
            返回全部
          </Button>
        )}
      </Toolbar>
      <State loading={loading} error={error} retry={reload}>
        {data && (
          <GraphView
            key={category + ':' + keyword + ':' + center}
            graph={data}
            keyword={keyword}
            center={center}
            focus={(code) => {
              setCenter(code)
              setQuery('')
            }}
          />
        )}
      </State>
    </Panel>
  )
}

function GraphView({
  graph,
  keyword,
  center,
  focus,
}: {
  graph: Graph
  keyword: string
  center: string
  focus: (code: string) => void
}) {
  const { open, categories } = useContext(ArchiveContext)
  const [page, setPage] = useState(1)
  const links = new Map(graph.nodes.map((n) => [n.record_code, [] as Graph['edges']]))
  for (const edge of graph.edges) {
    links.get(edge.src_code)?.push(edge)
    links.get(edge.dst_code)?.push(edge)
  }
  const nodes = graph.nodes
    .filter((n) => (n.title + n.record_code).toLowerCase().includes(keyword.trim().toLowerCase()))
    .sort((a, b) => (links.get(b.record_code)?.length ?? 0) - (links.get(a.record_code)?.length ?? 0))
  const root = nodes.find((n) => n.record_code === center) || nodes[0]
  if (!root) return <Empty title="图中没有匹配的档案">换个关键词，或清除分类后按编号定位。</Empty>
  const edges = links.get(root.record_code) || []
  const visible = edges.slice((page - 1) * 6, page * 6).map((edge, i, all) => {
    const out = edge.src_code === root.record_code
    const other = out ? edge.dst_code : edge.src_code
    const angle = (i * Math.PI * 2) / all.length
    return {
      x: 50 + 35 * Math.cos(angle),
      y: 50 + 36 * Math.sin(angle),
      other,
      out,
      edge,
      title: graph.nodes.find((n) => n.record_code === other)?.title || other,
    }
  })
  return (
    <>
      <div className="inline">
        <Network size={18} />
        <strong>{root.title}</strong>
        <Button onClick={() => open(root.record_code)}>
          <BookOpen />
          阅读
        </Button>
      </div>
      {visible.length ? (
        <>
          <div className="archive-sky">
            <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
              {visible.map(({ x, y }, i) => (
                <line key={i} x1={50} y1={50} x2={x} y2={y} />
              ))}
            </svg>
            <button className="archive-sun" onClick={() => open(root.record_code)}>
              {root.record_code}
            </button>
            {visible.map(({ x, y, other, out, edge, title }, i) => (
              <button
                key={i}
                style={{ left: x + '%', top: y + '%' }}
                title={title}
                onClick={() => focus(other)}
              >
                <span>{title}</span>
                <small>
                  {out ? '本篇' : '对方'}
                  {linkNames[edge.relation_type] || '关联'}
                  {out ? '对方' : '本篇'}
                </small>
              </button>
            ))}
          </div>
          <Pager page={page} total={edges.length} size={6} onChange={setPage} />
        </>
      ) : (
        <p className="muted">当前范围内这份档案没有直接关联。可在档案的「关联」页添加。</p>
      )}
      <span className="muted small">
        {center ? '当前中心附近两层关联' : '按关联数量排序'}，选择档案切换中心。
        {graph.nodes.length === 500 ? '图谱最多包含 500 份档案，按编号可以进一步定位。' : ''}
      </span>
      <ArchiveList
        items={nodes}
        empty="未找到匹配的档案"
        render={(node) => (
          <Row
            key={node.record_code}
            title={node.title}
            meta={
              <>
                {categoryName(categories, node.category_slug)}　{node.record_code}
              </>
            }
            aside={<Tag>{links.get(node.record_code)?.length} 个关联</Tag>}
            onClick={() => focus(node.record_code)}
          />
        )}
      />
    </>
  )
}
