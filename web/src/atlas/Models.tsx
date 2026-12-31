import { useState } from 'react'
import { Brain, FilePenLine, MoonStar, Pin, PinOff, RotateCcw, X } from 'lucide-react'
import { api } from './api'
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
  matchesFilter,
  State,
  Tabs,
  Tag,
  Toolbar,
  useLoad,
  useParam,
  when,
} from './ui'

interface Version {
  title: string
  markdown_content: string
  version_no: number
  origin: 'dream' | 'admin' | 'prior'
  is_pinned_briefing: boolean
  updated_at: string
  dream_run_id?: string | null
}
interface Model extends Version {
  topic_slug?: string
  model_page_id: string
  scope_domain: string
  evidence_count: number
  masks: string[]
  history: Version[]
}
type Patch = Partial<Pick<Version, 'title' | 'markdown_content' | 'is_pinned_briefing'>>
type Names = Map<string, string>
const origin = { dream: '梦境整理', admin: '管理员修订', prior: '早期记录' }
const pageSize = 8

// A later admin edit is a new revision. Attribute the dream only to its own version.
export function sourceVersion(model: Model, run: string) {
  if (!run || model.dream_run_id === run) return model
  return model.history.find((v) => v.dream_run_id === run)
}

function body(version: Version) {
  const text = version.markdown_content.trim()
  const first = text.split('\n', 1)[0]
  return first.trim() === '# ' + version.title ? text.slice(first.length).trimStart() : text
}

function excerpt(version: Version) {
  return body(version)
    .replace(/^## (?:Observations|核心要点[^\n]*)\s*/, '')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/^\s*(?:[-*#>]+)\s+/gm, '')
    .replace(/\*\*|__|~~|`/g, '')
    .slice(0, 190)
}

export function modelChanges(a: Version, b: Version) {
  const changes = []
  if (a.title !== b.title) changes.push('标题')
  if (body(a) !== body(b)) changes.push('正文')
  if (a.is_pinned_briefing !== b.is_pinned_briefing) changes.push('简报置顶状态')
  return changes
}

function namesOf(model: Model, names: Names) {
  return model.masks.map((id) => names.get(id) || '未命名假面').join('、')
}

export default function Models() {
  const [run, setRun] = useParam('run')
  const [initial] = useParam('q')
  const [id, setId] = useParam('id')
  const [topic, setTopic] = useParam('topic')
  const [scope, setScope] = useParam('scope')
  const path = '/mental-models' + (run ? '?dream_run_id=' + encodeURIComponent(run) : '')
  const { data, loading, error, reload } = useLoad(() => api<{ items: Model[] }>(path), [path])
  const masks = useLoad(() => api<{ masks: { id: string; name: string }[] }>('/masks'), [])
  const names = new Map((masks.data?.masks || []).map((m) => [m.id, m.name]))
  const items = data?.items || []
  const selected = items.find((m) =>
    id ? m.model_page_id === id : m.topic_slug === topic && m.scope_domain === scope,
  )
  return (
    <Page
      title="心智模型"
      description="从多次经历中整理出的认识。置顶后，助手可以在简报中参考它。"
      actions={
        run && (
          <>
            <Button onClick={() => go('dreams', { id: run })}>
              <MoonStar />
              返回来源梦境
            </Button>
            <Button onClick={() => setRun('')}>
              <X />
              查看全部模型
            </Button>
          </>
        )
      }
    >
      {masks.error && <State error="暂时无法读取假面名称" retry={masks.reload} />}
      <Panel title={run ? '这次梦境写入的模型' : undefined}>
        <ModelList
          key={run + ':' + initial}
          initial={initial}
          run={run}
          items={items}
          names={names}
          loading={loading}
          error={error}
          retry={reload}
          select={setId}
        />
      </Panel>
      {(id || topic) && (
        <Modal
          wide
          title="心智模型"
          onClose={() => {
            setId('')
            setTopic('')
            setScope('')
          }}
        >
          <State error={error} loading={loading} retry={reload}>
            {selected ? (
              <ModelReader
                key={selected.model_page_id}
                model={selected}
                names={names}
                run={run}
                reload={reload}
              />
            ) : (
              <Empty title="未在当前范围找到这份模型">
                <Button onClick={() => go('models')}>查看全部模型</Button>
              </Empty>
            )}
          </State>
        </Modal>
      )}
    </Page>
  )
}

interface ListProps {
  initial: string
  run: string
  items: Model[]
  names: Names
  loading: boolean
  error: string
  retry: () => void
  select: (id: string) => void
}

function ModelList({ initial, run, items, names, loading, error, retry, select }: ListProps) {
  const [query, setQuery] = useState(initial)
  const [scope, setScope] = useState('')
  const [mask, setMask] = useState('')
  const [pin, setPin] = useState('')
  const [current, setCurrent] = useState(1)
  const keyword = query.trim().toLowerCase()
  const masks = [...new Set(items.flatMap((m) => m.masks))]
  const filtered = items.filter((m) => {
    if (!matchesFilter(scope, m.scope_domain)) return false
    if (mask && !m.masks.some((id) => matchesFilter(mask, id))) return false
    if (!matchesFilter(pin, m.is_pinned_briefing ? 'pinned' : 'normal')) return false
    const v = sourceVersion(m, run)
    return (
      !keyword ||
      [m.title, m.markdown_content, namesOf(m, names), v?.title, v?.markdown_content].some((t) =>
        t?.toLowerCase().includes(keyword),
      )
    )
  })
  const page = Math.min(current, Math.max(1, Math.ceil(filtered.length / pageSize)))
  return (
    <>
      <Toolbar>
        <Search
          value={query}
          onChange={(v) => {
            setQuery(v)
            setCurrent(1)
          }}
          placeholder="搜索标题、正文或来源假面"
        />
        <FilterChips
          label="简报状态"
          value={pin}
          onChange={(v) => {
            setPin(v)
            setCurrent(1)
          }}
          options={[
            ['', '全部状态'],
            ['pinned', '简报置顶'],
            ['normal', '未置顶'],
          ]}
        />
        <FilterChips
          label="情境"
          value={scope}
          onChange={(v) => {
            setScope(v)
            setCurrent(1)
          }}
          options={[['', '全部情境'], ...scopes]}
        />
        {!!masks.length && (
          <FilterChips
            label="来源假面"
            value={mask}
            onChange={(v) => {
              setMask(v)
              setCurrent(1)
            }}
            options={[
              ['', '全部假面'],
              ...masks.map((key) => [key, names.get(key) || '未命名假面'] as [string, string]),
            ]}
          />
        )}
      </Toolbar>
      <State loading={loading} error={error} retry={retry}>
        {filtered.length ? (
          <div className="list">
            {filtered.slice((page - 1) * pageSize, page * pageSize).map((m) => {
              const v = sourceVersion(m, run)
              return (
                <Row
                  key={m.model_page_id}
                  title={m.title}
                  description={excerpt(m)}
                  icon={m.is_pinned_briefing ? <Pin /> : <Brain />}
                  onClick={() => select(m.model_page_id)}
                  meta={
                    <>
                      {m.is_pinned_briefing && <Tag tone="amber">简报置顶</Tag>}
                      <Tag>{scopeName(m.scope_domain)}</Tag>
                      {m.masks.length > 0 && <span>{namesOf(m, names)}</span>}
                      {v && run && <Tag tone="mint">梦境写入第 {v.version_no} 版</Tag>}
                      <span>{m.evidence_count} 条依据</span>
                      <span>更新于 {when(m.updated_at)}</span>
                    </>
                  }
                />
              )
            })}
          </div>
        ) : items.length ? (
          <Empty title="没有匹配的模型">
            <Button
              onClick={() => {
                setQuery('')
                setScope('')
                setMask('')
                setPin('')
                setCurrent(1)
              }}
            >
              重置筛选
            </Button>
          </Empty>
        ) : (
          <Empty title={run ? '这次梦境没有可查看的心智模型' : '还没有已采纳的心智模型'}>
            <Button onClick={() => go('dreams', run ? { id: run } : {})}>查看梦境</Button>
          </Empty>
        )}
        {!!filtered.length && (
          <Pager page={page} size={pageSize} total={filtered.length} onChange={setCurrent} />
        )}
      </State>
    </>
  )
}

function VersionInfo({ version: v }: { version: Version }) {
  return (
    <div className="inline small muted">
      <Tag>第 {v.version_no} 版</Tag>
      {v.is_pinned_briefing && <Tag tone="amber">简报置顶</Tag>}
      <span>{origin[v.origin]}</span>
      <span>{when(v.updated_at)}</span>
      {v.dream_run_id && (
        <Button variant="ghost" onClick={() => go('dreams', { id: v.dream_run_id! })}>
          <MoonStar />
          来源梦境
        </Button>
      )}
    </div>
  )
}

function ModelBody({ version }: { version: Version }) {
  return (
    <article className="stack">
      <h2>{version.title}</h2>
      <Rich text={body(version).replace(/^## Observations\s*$/gm, '## 观察记录')} />
    </article>
  )
}

function ModelReader({
  model: m,
  run,
  names,
  reload,
}: {
  model: Model
  run: string
  names: Names
  reload: () => void
}) {
  const [tab, setTab] = useState('now')
  const [busy, setBusy] = useState(false)
  const [edit, setEdit] = useState(false)
  const related = sourceVersion(m, run)
  const pin = m.is_pinned_briefing
  const [comparison, compare] = useState<Version>()
  const [page, setPage] = useState(1)
  const [failure, fail] = useState('')
  async function save(patch: Patch, message: string) {
    if (busy) return
    setBusy(true)
    fail('')
    try {
      await api('/mental-models', 'PUT', {
        model_page_id: m.model_page_id,
        expected_version: m.version_no,
        ...patch,
      })
      notify(message)
      reload()
    } catch (e) {
      const reason = e instanceof Error ? e.message : '操作失败，请重新加载。'
      fail(reason)
      notify(reason, 'error')
    } finally {
      setBusy(false)
    }
  }
  async function toggle() {
    if (
      !(await ask(
        pin ? '取消简报置顶？' : '置顶到简报？',
        pin ? '正文会保留，后续简报不再把它当作置顶内容。' : '后续简报可以将这份模型作为背景提供给助手。',
      ))
    )
      return
    save({ is_pinned_briefing: !pin }, pin ? '已取消置顶' : '已置顶到简报')
  }
  async function restore(v: Version) {
    if (
      !(await ask(
        '恢复第 ' + v.version_no + ' 版？',
        '标题和正文将恢复到这一版，' +
          (v.is_pinned_briefing ? '并置顶到简报。' : '且不在简报中置顶。') +
          '现有版本仍可查看。',
      ))
    )
      return
    save(
      { title: v.title, markdown_content: v.markdown_content, is_pinned_briefing: v.is_pinned_briefing },
      '已将历史内容保存为新版本',
    )
  }
  const changes = comparison ? modelChanges(comparison, m) : []
  return (
    <>
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          ['now', '当前版本'],
          ['history', '历史版本 ' + m.history.length],
        ]}
      />
      {failure && <State error={failure} retry={reload} />}
      {tab === 'now' ? (
        <>
          <Toolbar>
            <Button variant="primary" onClick={() => setEdit(true)} disabled={busy}>
              <FilePenLine />
              编辑
            </Button>
            <Button onClick={toggle} disabled={busy}>
              {pin ? (
                <>
                  <PinOff />
                  取消置顶
                </>
              ) : (
                <>
                  <Pin />
                  置顶到简报
                </>
              )}
            </Button>
            {related && related !== m && (
              <Button onClick={() => compare(related)}>对比梦境写入的第 {related.version_no} 版</Button>
            )}
          </Toolbar>
          <VersionInfo version={m} />
          <div className="inline muted small">
            <Tag tone="blue">{scopeName(m.scope_domain)}</Tag>
            <span>{m.evidence_count} 条依据</span>
            {!!m.masks.length && <span>来自{namesOf(m, names)}</span>}
          </div>
          <ModelBody version={m} />
        </>
      ) : m.history.length ? (
        <>
          <div className="list">
            {m.history.slice((page - 1) * pageSize, page * pageSize).map((v) => (
              <Row
                key={v.version_no}
                title={v.title}
                description={excerpt(v)}
                meta={
                  <>
                    <Tag>第 {v.version_no} 版</Tag>
                    {v.dream_run_id === run && run ? <Tag tone="mint">本次梦境</Tag> : origin[v.origin]}{' '}
                    {when(v.updated_at)}
                  </>
                }
                onClick={() => compare(v)}
              />
            ))}
          </div>
          <Pager page={page} size={pageSize} total={m.history.length} onChange={setPage} />
        </>
      ) : (
        <Empty title="没有更早的版本" />
      )}
      {comparison && (
        <Modal
          wide
          title="版本对比"
          onClose={() => compare(undefined)}
          footer={
            <Button disabled={busy || !changes.length} onClick={() => restore(comparison)}>
              <RotateCcw />
              恢复第 {comparison.version_no} 版
            </Button>
          }
        >
          <span>{changes.length ? '发生变化的内容包括' + changes.join('、') + '。' : '两版内容一致。'}</span>
          <div className="split">
            {[comparison, m].map((v) => (
              <Panel key={v.version_no} title={v === m ? '当前版本' : '历史版本'}>
                <VersionInfo version={v} />
                <ModelBody version={v} />
              </Panel>
            ))}
          </div>
        </Modal>
      )}
      {edit && (
        <ModelEditor
          version={m}
          busy={busy}
          close={() => setEdit(false)}
          submit={(patch) => save(patch, '已保存新版本')}
        />
      )}
    </>
  )
}

function ModelEditor({
  version: v,
  busy,
  close,
  submit,
}: {
  version: Version
  busy: boolean
  close: () => void
  submit: (p: Patch) => void
}) {
  const [title, setTitle] = useState(v.title)
  const [text, setText] = useState(v.markdown_content)
  const [preview, setPreview] = useState(false)
  const changed = title.trim() !== v.title || text !== v.markdown_content
  const rendered = text.startsWith('# ' + v.title + '\n')
    ? '# ' + title.trim() + text.slice(v.title.length + 2)
    : text
  async function cancel() {
    if (!busy && (!changed || (await ask('放弃编辑？', '未保存的内容会丢失。')))) close()
  }
  function save() {
    if (
      !title.trim() ||
      !text.trim() ||
      Array.from(title.trim()).length > 200 ||
      Array.from(text).length > 64000
    )
      return notify('请填写标题和正文。标题最多 200 字，正文最多 64,000 字。', 'error')
    submit({ title: title.trim(), markdown_content: text })
  }
  return (
    <Modal
      title="编辑心智模型"
      wide
      onClose={cancel}
      footer={
        <>
          <Button onClick={() => setPreview(!preview)}>{preview ? '继续编辑' : '预览'}</Button>
          <Button variant="primary" disabled={busy || !changed} onClick={save}>
            保存新版本
          </Button>
        </>
      }
    >
      {preview ? (
        <ModelBody version={{ ...v, title: title.trim(), markdown_content: rendered }} />
      ) : (
        <>
          <Field label="标题">
            <input value={title} onChange={(e) => setTitle(e.target.value)} />
          </Field>
          <Field label="正文" hint="保存后可在历史版本中找回之前的内容。">
            <textarea value={text} rows={16} onChange={(e) => setText(e.target.value)} />
          </Field>
        </>
      )}
    </Modal>
  )
}
