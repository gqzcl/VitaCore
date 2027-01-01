import { useState } from 'react'
import {
  Bookmark,
  Filter,
  Plus,
  FolderGit2,
  FileText,
  ExternalLink,
  History,
  Trash2,
  ArchiveRestore,
  Pencil,
  Video,
  Puzzle,
} from 'lucide-react'
import { mcp } from './api'
import {
  Page,
  Panel,
  Field,
  FilterChips,
  Modal,
  Button,
  Search,
  Toolbar,
  Empty,
  State,
  Tag,
  Rich,
  Row,
  useLoad,
  useDebounced,
  notify,
  ask,
  when,
} from './ui'
import './Library.css'

const kinds: Record<string, string> = {
  link: '链接',
  skill: 'Skill',
  plugin: '插件',
  mcp: 'MCP',
  tool: '工具',
  repository: '代码仓库',
  article: '文章',
  video: '视频',
  prompt: '提示词',
  script: '脚本',
  other: '其他',
}
const kindLabel = (key: string) => (Object.hasOwn(kinds, key) ? kinds[key] : key)
type Data = {
  title: string
  kind: string
  processing_status: string
  tags: string[]
  collections: string[]
  file_count?: number
  metadata?: object
} & Partial<
  Record<
    | 'description'
    | 'summary'
    | 'notes'
    | 'original'
    | 'usage'
    | 'url'
    | 'repository'
    | 'path'
    | 'commit'
    | 'ref'
    | 'license',
    string
  >
>
type Revision = { version: number; updated_at: string; editor: string; trashed: boolean }
type Item = Revision & { code: string; data: Data; files: { path: string; size: number; sha256: string }[] }
type Upload = { path: string; content: string }
const read = <T,>(action: string, args: object = {}) => mcp<T>('library_read', { action, ...args })
const write = (action: string, args: object) =>
  mcp<{ code: string; version: number }>('library_write', { action, ...args })
const kindOptions = Object.entries(kinds).map(([k, name]) => (
  <option key={k} value={k}>
    {name}
  </option>
))
const blank: Data = { title: '', kind: 'link', processing_status: 'pending', tags: [], collections: [] }
export default function Library() {
  const [query, search] = useState(''),
    [kind, filter] = useState(''),
    [status, setStatus] = useState(''),
    [collection, collect] = useState(''),
    [offset, page] = useState(0),
    [code, open] = useState(''),
    [revision, refresh] = useState(0)
  const q = useDebounced(query)
  const list = useLoad(
    () =>
      read<{ items: Item[]; more: boolean }>('search', {
        query: q,
        kind,
        collection,
        processing_status: status === 'trash' ? '' : status,
        trashed: status === 'trash',
        offset,
        limit: 18,
      }),
    [q, kind, status, collection, offset, revision],
  )
  const groups = useLoad(() => read<{ collections: string[] }>('collections'), [revision])
  const [expanded, setExpanded] = useState(true)
  const active = [kind, collection, status].filter(Boolean).length
  const collections = Array.from(new Set([...(groups.data?.collections ?? []), collection].filter(Boolean)))
  const choose = (set: (value: string) => void) => (value: string) => {
    set(value)
    page(0)
  }
  function done() {
    open('')
    page(0)
    refresh((n) => n + 1)
    notify('收藏室已更新')
  }
  return (
    <Page
      title="收藏室"
      description="保存链接、笔记和源码快照。仅按需查询，不参与记忆召回。"
      actions={
        <Button variant="primary" onClick={() => open('new')}>
          <Plus />
          新增收藏
        </Button>
      }
    >
      <Panel>
        <Toolbar>
          <Search
            value={query}
            onChange={(v) => {
              search(v)
              page(0)
            }}
            placeholder="搜索标题、内容、标签或编号"
          />
          <Button aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
            <Filter />
            筛选{active ? ' (' + active + ')' : ''}
          </Button>
          {expanded && (
            <>
              <FilterChips
                single
                label="类型"
                value={kind}
                onChange={choose(filter)}
                options={[['', '全部'], ...Object.entries(kinds)]}
              />
              <FilterChips
                single
                label="合集"
                value={collection}
                onChange={choose(collect)}
                options={[['', '全部'], ...collections.map((c): [string, string] => [c, c])]}
              />
              <FilterChips
                single
                label="状态"
                value={status}
                onChange={choose(setStatus)}
                options={[
                  ['', '全部'],
                  ['pending', '待整理'],
                  ['organized', '已整理'],
                  ['trash', '回收站'],
                ]}
              />
            </>
          )}
          {active > 0 && (
            <Button
              variant="ghost"
              onClick={() => {
                filter('')
                collect('')
                setStatus('')
                page(0)
              }}
            >
              清除筛选
            </Button>
          )}
        </Toolbar>
        {expanded && groups.error && <State error={groups.error} retry={groups.reload} />}
      </Panel>
      <State {...list} retry={list.reload}>
        {list.data?.items.length === 0 && (
          <Empty
            title={
              status === 'trash'
                ? '回收站为空'
                : q || kind || collection || status
                  ? '没有符合条件的收藏'
                  : '还没有收藏'
            }
          >
            可以先保存一个链接，稍后再整理摘要。
          </Empty>
        )}
        <div className="shelf-grid">
          {list.data?.items.map(({ data: d, code, updated_at }) => {
            const Icon =
              (
                {
                  video: Video,
                  article: FileText,
                  skill: Puzzle,
                  plugin: Puzzle,
                  repository: FolderGit2,
                  tool: FolderGit2,
                } as Record<string, typeof Bookmark>
              )[Object.hasOwn(kinds, d.kind) ? d.kind : 'link'] ?? Bookmark
            return (
              <button key={code} className="shelf-card panel stack" onClick={() => open(code)}>
                <span className="heading">
                  <span className="inline">
                    <Icon />
                    {kindLabel(d.kind)}
                  </span>
                  {d.processing_status === 'pending' && <Tag tone="amber">待整理</Tag>}
                </span>
                <strong>{d.title}</strong>
                <span className="muted shelf-preview">{d.summary || '尚未添加摘要'}</span>
                <span className="inline">
                  {d.tags.slice(0, 4).map((t, i) => (
                    <Tag key={i}>{t}</Tag>
                  ))}
                </span>
                <span className="inline small muted">
                  {code} · {when(updated_at)} {d.file_count ? ' · ' + d.file_count + ' 个文件' : ''}
                </span>
              </button>
            )
          })}
        </div>
        {(offset > 0 || list.data?.more) && (
          <div className="inline">
            <Button disabled={!offset} onClick={() => page(offset - 18)}>
              上一页
            </Button>
            {offset / 18 + 1}
            <Button disabled={!list.data?.more} onClick={() => page(offset + 18)}>
              下一页
            </Button>
          </div>
        )}
      </State>
      {code === 'new' ? (
        <Edit close={() => open('')} done={done} />
      ) : (
        code && <Detail code={code} close={() => open('')} done={done} />
      )}
    </Page>
  )
}
type Props = { close: () => void; done: () => void }
function Detail({ code, close, done }: Props & { code: string }) {
  const [editing, edit] = useState(false),
    [history, show] = useState(false),
    [offset, page] = useState(0),
    [version, view] = useState(0),
    [path, select] = useState(''),
    [busy, setBusy] = useState(false)
  const current = useLoad(() => read<Item>('get', { code }), [code])
  const past = useLoad(
    () => (version ? read<Item>('get', { code, version }) : Promise.resolve(undefined)),
    [code, version],
  )
  const log = useLoad(
    () => (history ? read<{ history: Revision[] }>('history', { code, offset }) : Promise.resolve(undefined)),
    [code, history, offset],
  )
  const item = version ? past.data : current.data,
    d = item?.data
  async function change(action: string) {
    if (
      !(await ask(
        action === 'trash' ? '移入回收站？' : '恢复收藏？',
        version ? '将用所选版本的内容与文件创建新版本。' : '可通过历史版本找回原内容。',
      ))
    )
      return
    setBusy(true)
    try {
      await write(action, { code, expected_version: current.data?.version, target_version: version })
      done()
    } catch (e) {
      notify((e as Error).message, 'error')
    } finally {
      setBusy(false)
    }
  }
  if (editing && item) return <Edit item={item} close={() => edit(false)} done={done} />
  return (
    <Modal
      title={code}
      wide
      onClose={close}
      footer={
        item && (
          <>
            <Button onClick={() => show(!history)}>
              <History />
              版本历史
            </Button>
            {version > 0 && (
              <Button
                onClick={() => {
                  view(0)
                  select('')
                }}
              >
                返回当前
              </Button>
            )}
            {version || item.trashed ? (
              <Button variant="primary" disabled={busy} onClick={() => change('restore')}>
                <ArchiveRestore />
                恢复此版本
              </Button>
            ) : (
              <>
                <Button variant="danger" disabled={busy} onClick={() => change('trash')}>
                  <Trash2 />
                  移入回收站
                </Button>
                <Button variant="primary" onClick={() => edit(true)}>
                  <Pencil />
                  编辑
                </Button>
              </>
            )}
          </>
        )
      }
    >
      {history && (
        <Panel title="版本历史">
          <State {...log}>
            {log.data?.history.map((h) => (
              <Row
                key={h.version}
                title={'v' + h.version + (h.trashed ? ' · 已回收' : '')}
                meta={h.editor + ' · ' + when(h.updated_at)}
                onClick={() => {
                  view(h.version === current.data?.version ? 0 : h.version)
                  select('')
                  show(false)
                }}
              />
            ))}
          </State>
          <div className="inline">
            {offset > 0 && <Button onClick={() => page(offset - 30)}>上一页</Button>}
            {log.data?.history.length === 30 && <Button onClick={() => page(offset + 30)}>下一页</Button>}
          </div>
        </Panel>
      )}
      <State {...(version ? past : current)}>
        {d && item && (
          <>
            <div className="inline">
              <Tag>{kindLabel(d.kind)}</Tag>
              <Tag tone="mint">{d.processing_status === 'pending' ? '待整理' : '已整理'}</Tag>v{item.version}{' '}
              · {when(item.updated_at)} {version > 0 ? ' · 历史版本' : ''}
            </div>
            <h2>{d.title}</h2>
            <div className="inline">
              {d.collections.map((c, i) => (
                <Tag tone="blue" key={i}>
                  {c}
                </Tag>
              ))}
              {d.tags.map((t, i) => (
                <span key={i}>#{t}</span>
              ))}
            </div>
            {[d.url, d.repository].map(
              (url, i) =>
                url && (
                  <a key={i} href={url} target="_blank" rel="noopener noreferrer">
                    <ExternalLink /> {url}
                  </a>
                ),
            )}
            {(d.path || d.ref || d.commit || d.license) && (
              <code>{[d.path, d.ref, d.commit, d.license].filter(Boolean).join(' · ')}</code>
            )}
            {(['description', 'summary', 'notes', 'usage', 'original'] as const).map(
              (key, i) =>
                d[key] && (
                  <Panel key={key} title={['简介', '正式摘要', '个人备注', '使用说明', '原始内容'][i]}>
                    <Rich text={d[key]} />
                  </Panel>
                ),
            )}
            {d.metadata && (
              <details>
                <summary>扩展属性</summary>
                <pre>{JSON.stringify(d.metadata, null, 2)}</pre>
              </details>
            )}
            {item.files.length > 0 && (
              <Panel title="源码快照">
                {item.files.map((f) => (
                  <Row
                    key={f.path}
                    title={f.path}
                    meta={f.size + ' B · ' + f.sha256.slice(0, 12)}
                    onClick={() => select(path === f.path ? '' : f.path)}
                  />
                ))}
                {path && <FileView key={path} item={item} path={path} />}
              </Panel>
            )}
          </>
        )}
      </State>
    </Modal>
  )
}
function FileView({ item, path }: { item: Item; path: string }) {
  const [offset, page] = useState(0)
  const file = useLoad(
    () =>
      read<{ content: string; more: boolean; next_offset: number }>('read_file', {
        code: item.code,
        version: item.version,
        path,
        offset,
        limit: 4096,
      }),
    [item.version, path, offset],
  )
  return (
    <State {...file}>
      <strong>{path}</strong>
      <pre className="shelf-code">{file.data?.content}</pre>
      <div className="inline">
        <Button disabled={!offset} onClick={() => page(offset - 4096)}>
          上一段
        </Button>
        <Button disabled={!file.data?.more} onClick={() => page(file.data!.next_offset)}>
          下一段
        </Button>
      </div>
    </State>
  )
}
function Edit({ item, close, done }: Props & { item?: Item }) {
  const [busy, setBusy] = useState(false),
    [files, attach] = useState<Upload[]>(),
    [error, fail] = useState('')
  const data = item?.data ?? blank
  async function load(input: HTMLInputElement) {
    setBusy(true)
    fail('')
    try {
      const list = Array.from(input.files ?? [])
      if (!list.length) return
      if (
        list.length > 64 ||
        list.some((f) => f.size > 131072) ||
        list.reduce((n, f) => n + f.size, 0) > 524288
      )
        throw Error('文件超出快照限额')
      const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true })
      attach(
        await Promise.all(
          list.map(async (f) => ({
            path: f.webkitRelativePath || f.name,
            content: decoder.decode(await f.arrayBuffer()),
          })),
        ),
      )
    } catch {
      attach(undefined)
      fail('请选择限额内的 UTF-8 文本文件')
    } finally {
      input.value = ''
      setBusy(false)
    }
  }
  async function submit(form: HTMLFormElement) {
    setBusy(true)
    fail('')
    try {
      const values = new FormData(form)
      const patch: Record<string, unknown> = Object.fromEntries(values)
      for (const key of ['tags', 'collections'])
        patch[key] = String(patch[key])
          .split(/[,，]/)
          .map((s) => s.trim())
          .filter(Boolean)
      if (!patch.title && !item) delete patch.title
      try {
        patch.metadata = JSON.parse(String(patch.metadata || '{}'))
      } catch {
        throw Error('扩展属性需要有效的 JSON 对象')
      }
      if (item && files && !(await ask('替换整个快照？', '当前文件仍然保留在历史版本中。'))) return
      await write(!item ? 'save' : files ? 'snapshot' : 'update', {
        code: item?.code,
        expected_version: item?.version,
        patch,
        files,
      })
      done()
    } catch (e) {
      fail((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const input = (key: keyof Data, label: string, rows = 0) => (
    <Field label={label} key={key}>
      {rows ? (
        <textarea rows={rows} name={key} defaultValue={String(data[key] ?? '')} />
      ) : (
        <input name={key} defaultValue={String(data[key] ?? '')} />
      )}
    </Field>
  )
  return (
    <Modal
      wide
      title={item ? '编辑 ' + item.code : '新增收藏'}
      onClose={close}
      footer={
        <>
          {error && <span role="alert">{error}</span>}
          <Button onClick={close}>取消</Button>
          <Button variant="primary" disabled={busy} type="submit" form="shelf-editor">
            保存收藏
          </Button>
        </>
      }
    >
      <form
        id="shelf-editor"
        className="stack"
        onSubmit={(e) => {
          e.preventDefault()
          submit(e.currentTarget)
        }}
      >
        {input('url', '来源链接')}
        {input('title', '标题（新建时可沿用链接）')}
        <div className="shelf-pair">
          <Field label="类型">
            <select name="kind" defaultValue={data.kind}>
              {!Object.hasOwn(kinds, data.kind) && <option>{data.kind}</option>}
              {kindOptions}
            </select>
          </Field>
          <Field label="整理状态">
            <select name="processing_status" defaultValue={data.processing_status}>
              <option value="pending">待整理</option>
              <option value="organized">已整理</option>
            </select>
          </Field>
          {input('tags', '标签（逗号分隔）')}
          {input('collections', '合集（逗号分隔）')}
        </div>
        {input('summary', '正式摘要 · Markdown', 5)}
        {input('notes', '个人备注', 3)}
        <details open={!!data.repository || !!item?.files.length}>
          <summary>仓库来源与源码快照</summary>
          <div className="stack">
            {input('repository', '仓库 URL')}
            {input('path', '仓库内相对路径（留空代表整个仓库）')}
            <div className="shelf-pair">
              {input('ref', '分支或 Tag')}
              {input('commit', 'Commit SHA')}
            </div>
            {input('license', '许可证')}
            <p className="muted">
              仅保存所选文本，不执行代码。最多 64 个文件，单个 128 KiB，共 512 KiB。请勿上传密钥。
            </p>
            <Field label="选择文件">
              <input type="file" multiple onChange={(e) => load(e.target)} />
            </Field>
            <Field label="选择目录">
              <input type="file" {...{ webkitdirectory: '' }} multiple onChange={(e) => load(e.target)} />
            </Field>
            {files ? (
              <>
                <span>{files.map((f) => f.path).join('、') || '将清空快照'}</span>
                <Button onClick={() => attach(undefined)}>取消替换</Button>
              </>
            ) : (
              !!item?.files.length && <Button onClick={() => attach([])}>清空当前快照</Button>
            )}
          </div>
        </details>
        <details>
          <summary>简介、原文与使用说明</summary>
          <div className="stack">
            {input('description', '简介', 2)}
            {input('original', '原始内容', 6)}
            {input('usage', '使用说明', 4)}
            <Field label="扩展属性 · JSON">
              <textarea name="metadata" defaultValue={JSON.stringify(data.metadata ?? {}, null, 2)} />
            </Field>
          </div>
        </details>
      </form>
    </Modal>
  )
}
