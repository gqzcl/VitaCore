import { useContext, useEffect, useState } from 'react'
import { ArrowLeftRight, BookOpenText, Filter, Plus, RotateCcw, Trash2 } from 'lucide-react'
import { mcp } from './api'
import {
  Button,
  Empty,
  Field,
  Modal,
  Page,
  Pager,
  Panel,
  Row,
  Search,
  FilterChips,
  State,
  Tabs,
  Tag,
  Toolbar,
  scopes,
  useLoad,
  useParam,
  when,
} from './ui'
import {
  blankFilters,
  categoryName,
  excerpt,
  findCategory,
  pageSize,
  searchParams,
  stateNames,
  tagsOf,
  type Category,
  type Dossier,
  type Search as Results,
} from './ArchiveData'
import {
  ArchiveContext,
  CategorySelect,
  Contents,
  CustomInput,
  useArchiveWrite,
  useDelayed,
} from './ArchiveKit'
import { ArchiveReader, RecordEditor } from './ArchiveReader'
import { ArchiveNetwork, ArchiveReviews } from './ArchiveExplore'
import { Categories, Transfer } from './ArchiveManage'
import './Archives.css'

type Filters = typeof blankFilters
const tabs: [string, string][] = [
  ['all', '全部档案'],
  ['graph', '关联图谱'],
  ['review', '提案审核'],
  ['categories', '分类管理'],
  ['trash', '回收站'],
]
export default function Archives() {
  const [tab, setTab] = useParam('tab', 'all')
  const [query] = useParam('q')
  const [id, setId] = useParam('id')
  const [, clearEntry] = useParam('entry')
  const open = (value: string) => {
    clearEntry('')
    setId(value)
  }
  const [create, setCreate] = useParam('create')
  const [transfer, setTransfer] = useState(false)
  const [revision, setRevision] = useState(0)
  const taxonomy = useLoad(
    () => mcp<{ categories: Category[]; top_tags: { tag: string; count: number }[] }>('kb_list_categories'),
    [revision],
  )
  const categories = taxonomy.data?.categories ?? []
  const refresh = () => setRevision((value) => value + 1)
  return (
    <ArchiveContext.Provider
      value={{ categories, frequent: taxonomy.data?.top_tags ?? [], open, refresh, revision }}
    >
      <Page
        title="知识档案"
        actions={
          <>
            <Button disabled={!taxonomy.data} onClick={() => setTransfer(true)}>
              <ArrowLeftRight />
              导入导出
            </Button>
            <Button variant="primary" onClick={() => setCreate('1')}>
              <Plus />
              新建档案
            </Button>
          </>
        }
      >
        <Tabs value={tab} onChange={setTab} items={tabs} />
        {taxonomy.error && <State error={taxonomy.error} retry={taxonomy.reload} />}
        {tab === 'categories' ? (
          <Categories />
        ) : tab === 'graph' ? (
          <ArchiveNetwork />
        ) : tab === 'review' ? (
          <ArchiveReviews />
        ) : (
          <Browse key={tab + ':' + query} initial={query} trash={tab === 'trash'} />
        )}
        {transfer && <Transfer close={() => setTransfer(false)} />}
        {create === '1' && (
          <RecordEditor
            close={() => setCreate('')}
            saved={(code) => {
              setCreate('')
              if (code) open(code)
            }}
          />
        )}
        {id && <ArchiveReader key={id} code={id} close={() => open('')} />}
      </Page>
    </ArchiveContext.Provider>
  )
}

function Browse({ initial, trash }: { initial: string; trash: boolean }) {
  const { categories, frequent, revision } = useContext(ArchiveContext)
  const [filters, setFilters] = useState({ ...blankFilters, query: initial })
  const [advanced, setAdvanced] = useState(false)
  const [deleted, setDeleted] = useState<Dossier>()
  const delayed = useDelayed(filters)
  const fields = findCategory(categories, filters.category)?.field_schema ?? []
  const patch = (update: Partial<Filters>) => setFilters({ ...filters, ...update })
  const more = [
    filters.scope,
    filters.status,
    filters.tags,
    filters.from,
    filters.to,
    filters.mode !== 'hybrid',
    ...Object.values(filters.fields),
  ].filter(Boolean).length
  return (
    <Panel>
      <Toolbar>
        <Search
          placeholder="搜索标题、正文或档案编号"
          value={filters.query}
          onChange={(query) => patch({ query })}
        />
        <CategorySelect value={filters.category} onChange={(category) => patch({ category, fields: {} })} />
        <FilterChips
          single
          label="排序"
          value={filters.order}
          onChange={(order) => patch({ order })}
          options={[
            ['', filters.query.trim() ? '最相关' : '最近更新'],
            ...(filters.query.trim() ? [['updated_desc', '最近更新'] as [string, string]] : []),
            ['created_desc', '最近创建'],
            ['code_asc', '编号升序'],
          ]}
        />
        <Button onClick={() => setAdvanced(!advanced)} aria-expanded={advanced}>
          <Filter />
          筛选{more ? ' (' + more + ')' : ''}
        </Button>
      </Toolbar>
      {advanced && (
        <div className="stack archive-filter">
          <Toolbar>
            <FilterChips
              single
              label="搜索方式"
              value={filters.mode}
              onChange={(mode) => patch({ mode })}
              options={[
                ['hybrid', '综合搜索'],
                ['lexical', '文字匹配'],
                ['semantic', '相近含义'],
                ['exact_code', '精确编号'],
              ]}
            />
            <FilterChips
              label="状态"
              value={filters.status}
              onChange={(status) => patch({ status })}
              options={[['', '全部状态'], ...Object.entries(stateNames)]}
            />
            <FilterChips
              label="情境"
              value={filters.scope}
              onChange={(scope) => patch({ scope })}
              options={[['', '全部情境'], ...scopes]}
            />
            <input
              className="grow"
              aria-label="标签"
              placeholder="包含全部标签，用逗号分隔"
              value={filters.tags}
              onChange={(e) => patch({ tags: e.target.value })}
            />
            {!!frequent.length && (
              <FilterChips
                single
                label="常用标签"
                value=""
                options={[
                  ['', '常用标签'],
                  ...frequent.map((t) => [t.tag, t.tag + '（' + t.count + '）'] as [string, string]),
                ]}
                onChange={(tag) => patch({ tags: tagsOf(filters.tags + '，' + tag).join('，') })}
              />
            )}
            <Button variant="ghost" onClick={() => setFilters(blankFilters)}>
              <RotateCcw />
              重置
            </Button>
          </Toolbar>
          <div className="split">
            <Field label="更新起始日">
              <input
                type="date"
                value={filters.from}
                max={filters.to}
                onChange={(e) => patch({ from: e.target.value })}
              />
            </Field>
            <Field label="更新截止日">
              <input
                type="date"
                value={filters.to}
                min={filters.from}
                onChange={(e) => patch({ to: e.target.value })}
              />
            </Field>
            {fields.map((field) => (
              <CustomInput
                filter
                key={field.key}
                field={field}
                value={filters.fields[field.key] ?? ''}
                onChange={(value) => patch({ fields: { ...filters.fields, [field.key]: value } })}
              />
            ))}
          </div>
        </div>
      )}
      {delayed !== filters ? (
        <State loading />
      ) : (
        <ResultsPage key={revision} filters={delayed} trash={trash} onDeleted={setDeleted} />
      )}
      {deleted && <TrashReader record={deleted} close={() => setDeleted(undefined)} />}
    </Panel>
  )
}

function ResultsPage({
  filters,
  trash,
  onDeleted,
}: {
  filters: Filters
  trash: boolean
  onDeleted: (item: Dossier) => void
}) {
  const { categories, open } = useContext(ArchiveContext)
  const [position, setPosition] = useState({ page: 1, mode: '', degraded: false })
  const { page, mode, degraded } = position
  const { data, error, loading, reload } = useLoad(
    () => mcp<Results>('kb_search', searchParams(filters, trash, page, mode)),
    [page, mode],
  )
  const restart = Boolean(data?.degraded_semantic && page > 1)
  useEffect(() => {
    if (restart) setPosition({ page: 1, mode: 'lexical', degraded: true })
  }, [restart])
  return (
    <State loading={loading || restart} error={error} retry={reload}>
      {data && (
        <>
          {(degraded || data.degraded_semantic) && (
            <span className="muted small">相近含义搜索暂时不可用，已从第一页开始按文字匹配。</span>
          )}
          {!data.items.length ? (
            <Empty title={trash ? '回收站没有匹配的档案' : '没有找到匹配的档案'}>
              试试其他关键词，或减少筛选条件。
            </Empty>
          ) : (
            <div className="list">
              {data.items.map(({ record: r, snippet }) => (
                <Row
                  key={r.record_code}
                  title={r.title}
                  icon={<BookOpenText />}
                  description={excerpt(snippet || r.summary)}
                  meta={
                    <>
                      <Tag tone="violet">{categoryName(categories, r.category_slug)}</Tag>
                      {r.status !== 'active' && <Tag>{stateNames[r.status]}</Tag>}
                      <span>{r.record_code}</span>
                      <span>
                        {trash ? '删除于 ' : '更新于 '}
                        {when(r.deleted_at || r.updated_at)}
                      </span>
                    </>
                  }
                  onClick={() => (trash ? onDeleted(r) : open(r.record_code))}
                />
              ))}
            </div>
          )}
          <Pager
            page={page}
            total={data.total_is_exact ? data.total_count : undefined}
            size={pageSize}
            hasNext={data.has_more}
            onChange={(next) =>
              setPosition({
                page: next,
                mode: data.search_mode_used,
                degraded: degraded || data.degraded_semantic,
              })
            }
          />
        </>
      )}
    </State>
  )
}

function TrashReader({ record, close }: { record: Dossier; close: () => void }) {
  const { busy, write } = useArchiveWrite()
  return (
    <Modal
      title="已删除的档案"
      wide
      onClose={close}
      footer={
        <>
          <Button
            variant="danger"
            disabled={busy}
            onClick={() =>
              write(
                'kb_delete_record',
                { record_code: record.record_code, hard_delete: true },
                '档案已永久删除',
                close,
                ['永久删除这份档案？', '《' + record.title + '》的正文、修订和日志将一起清除，无法恢复。'],
              )
            }
          >
            <Trash2 />
            永久删除
          </Button>
          <Button
            variant="primary"
            disabled={busy}
            onClick={() =>
              write('kb_restore_record', { record_code: record.record_code }, '档案已恢复', close)
            }
          >
            <RotateCcw />
            恢复档案
          </Button>
        </>
      }
    >
      <Contents record={record} />
    </Modal>
  )
}
