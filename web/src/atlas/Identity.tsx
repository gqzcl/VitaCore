import { useMemo, useState } from 'react'
import { BookOpen, Orbit, Pencil, RefreshCw, ShieldCheck } from 'lucide-react'
import { api, mcp } from './api'
import {
  Button,
  Empty,
  Field,
  Modal,
  Page,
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
  useLoad,
  useParam,
} from './ui'
import { Paged, Toggle, match, useSave } from './IdentityKit'
import {
  chapters,
  familyName,
  readablePreview,
  revisedContent,
  sources,
  titles,
  visible,
  type Chapter,
  type PersonaOverview,
  type Repo,
  type Section,
} from './IdentityData'
import './Identity.css'
import { preview } from './MemoriesData'
export { Masks } from './IdentityMasks'
export { Settings } from './IdentitySettings'

interface SaveResult {
  synced: boolean
  git_committed: boolean
}
interface EditorProps {
  section: Section
  chapter: Chapter
  repo: Repo
  reload: () => void
  close: () => void
}

function PersonaEditor({ section, chapter, repo, reload, close }: EditorProps) {
  const { save, busy, error } = useSave()
  const [draft, setDraft] = useState(chapter.fields)
  const [commit, setCommit] = useState(false)
  const [message, setMessage] = useState('')
  const [preview, setPreview] = useState(false)
  const changes = draft.filter((field, i) => field.text !== chapter.fields[i].text)
  function edit(index: number, text: string) {
    setDraft(draft.map((f, i) => (i === index ? { ...f, text } : f)))
  }
  async function submit() {
    if (!(await ask('确认更新核心人格？', '更改会立即生效。之后加载人格的普通会话和假面将使用新设定。')))
      return ''
    const path = sources[section]
    const current = await api<Repo>('/persona')
    const source = repo.files.find((f) => f.path === path)
    if (
      !source ||
      current.disk_out_of_sync ||
      current.files.find((f) => f.path === path)?.content !== source.content
    ) {
      throw new Error('原文发生了变化。请重新读取后再编辑。')
    }
    const result = await api<SaveResult>('/persona', 'PUT', {
      files: { [path]: revisedContent(source.content, changes) },
      git_commit: commit,
      commit_message: commit ? message.trim() : '',
    })
    if (!result.synced) throw new Error('尚未确认更改生效，请刷新核实。')
    close()
    reload()
    return commit && !result.git_committed ? '人格已更新，但未创建本地版本记录' : '人格已更新'
  }
  return (
    <Modal
      title={'编辑' + titles[section]}
      wide
      onClose={close}
      footer={
        <>
          <Button onClick={close}>取消</Button>
          {preview ? (
            <>
              <Button onClick={() => setPreview(false)}>继续编辑</Button>
              <Button variant="primary" disabled={busy} onClick={() => save(submit)}>
                保存并生效
              </Button>
            </>
          ) : (
            <Button
              variant="primary"
              disabled={!changes.length || changes.some((p) => !p.text.trim())}
              onClick={() => setPreview(true)}
            >
              核对修改
            </Button>
          )}
        </>
      }
    >
      {preview ? (
        <>
          {draft.map((phrase, i) =>
            phrase.text === chapter.fields[i].text ? null : (
              <div className="id-prose" key={i}>
                <strong>{phrase.label}</strong>
                <div className="muted">原文</div>
                <Rich text={visible(chapter.fields[i])} />
                <div className="muted">改为</div>
                <Rich text={visible(phrase)} />
              </div>
            ),
          )}
          <Toggle label="保存到本地版本历史" value={commit} onChange={setCommit} />
          {commit && (
            <Field label="修改说明">
              <input value={message} onChange={(e) => setMessage(e.target.value)} maxLength={240} />
            </Field>
          )}
        </>
      ) : (
        draft.map((phrase, i) => (
          <Field label={phrase.label} key={i}>
            {phrase.options ? (
              <select value={phrase.text} onChange={(e) => edit(i, e.target.value)}>
                {phrase.options.map(([key, label]) => (
                  <option value={key} key={key}>
                    {label}
                  </option>
                ))}
              </select>
            ) : (
              <textarea
                rows={Math.max(2, Math.min(8, Math.ceil(phrase.text.length / 32)))}
                value={phrase.text}
                onChange={(e) => edit(i, e.target.value)}
              />
            )}
          </Field>
        ))
      )}
      {error}
    </Modal>
  )
}

function ModelPreview({ overview }: { overview: PersonaOverview }) {
  const [preset, setPreset] = useState('')
  const [entry, setEntry] = useState('')
  const [compact, setCompact] = useState('full')
  const [custom, setCustom] = useState('')
  const selected = preset === 'custom' ? custom : preset
  const ready = preset !== 'custom' || !!selected
  const { data, reload, ...state } = useLoad(async () => {
    if (!ready) return ''
    const result = await mcp<{ compiled_shell: string }>('bootstrap_session', {
      include_memory: false,
      include_shell: true,
      compact: compact === 'short',
      ...(selected && { model_id: selected }),
    })
    return readablePreview(result.compiled_shell)
  }, [selected, compact, ready])
  return (
    <Panel title="模型收到的人格正文" actions={<Tag tone="blue">不含记忆</Tag>}>
      <Toolbar>
        <FilterChips
          single
          label="预览模型"
          value={preset}
          onChange={setPreset}
          options={[
            ['', '通用模型'],
            ...overview.patches.map((p): [string, string] => [
              p.model_pattern.replace(/%/g, 'preview'),
              familyName(p.model_family),
            ]),
            ['custom', '指定模型'],
          ]}
        />
        <FilterChips
          single
          label="篇幅"
          value={compact}
          onChange={setCompact}
          options={[
            ['full', '完整'],
            ['short', '精简'],
          ]}
        />
      </Toolbar>
      {preset === 'custom' && (
        <form
          className="inline"
          onSubmit={(e) => {
            e.preventDefault()
            setCustom(entry.trim())
          }}
        >
          <input
            className="grow"
            aria-label="模型名称"
            value={entry}
            placeholder="输入实际使用的模型名称"
            onChange={(e) => setEntry(e.target.value)}
          />
          <Button type="submit" disabled={!entry.trim()}>
            查看预览
          </Button>
        </form>
      )}
      <State {...state} retry={reload}>
        {data ? (
          <div className="id-prose">
            <Rich text={data} />
          </div>
        ) : ready ? (
          <Empty title="没有可用的人格正文" />
        ) : null}
      </State>
    </Panel>
  )
}

function Profile({ overview }: { overview: PersonaOverview }) {
  return (
    <Panel>
      <div className="id-intro">
        <div className="id-seal">
          <Orbit />
        </div>
        <div className="grow">
          <div className="inline">
            <h2>{overview.display_name}</h2>
            {overview.playful_short_name && <Tag>{overview.playful_short_name}</Tag>}
          </div>
          <div className="muted">
            <Rich text={overview.description || overview.archetype} />
          </div>
        </div>
      </div>
    </Panel>
  )
}

function PersonaText({ section, chapter }: { section: Section; chapter: Chapter }) {
  return (
    <>
      {chapter.note && (
        <div>
          <Tag tone="blue">{chapter.note}</Tag>
        </div>
      )}
      {chapter.fields.map((phrase, i) => (
        <div className="id-prose" key={i}>
          {section !== 'rules' && <strong>{phrase.label}</strong>}
          <Rich text={visible(phrase)} />
        </div>
      ))}
      {!chapter.fields.length && <Empty title="没有额外的表达建议" />}
    </>
  )
}

function Book({ repo, section, reload }: { repo: Repo; section: Section; reload: () => void }) {
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<Chapter>()
  const [editing, setEditing] = useState(false)
  const result = useMemo(() => {
    try {
      return chapters(section, repo)
    } catch {
      return null
    }
  }, [section, repo])
  if (!result)
    return (
      <State
        error="无法读取这部分设定。请检查本地人格文件，或切换至模型预览查看当前生效的正文。"
        retry={reload}
      />
    )
  const items = result.filter((c) =>
    match(query, c.title, c.note, ...c.fields.flatMap((f) => [f.label, visible(f)])),
  )
  const close = () => {
    setSelected(undefined)
    setEditing(false)
  }
  const canEdit = repo.writable && !repo.disk_out_of_sync
  const title =
    section === 'models' ? '各模型的表达建议' : section === 'profile' ? '人格章节' : titles[section]
  return (
    <Panel title={title} actions={!canEdit && <Tag tone="gray">只读</Tag>}>
      {section === 'voices' && (
        <div className="muted small">所有会话使用默认风格。选择风格不会改变记忆访问范围。</div>
      )}
      <Toolbar>
        <Search value={query} onChange={setQuery} placeholder={'搜索' + title} />
      </Toolbar>
      <Paged key={query} items={items} size={6} empty={query ? '未找到相关内容' : '还没有这部分设定'}>
        {(c, i) => {
          const text = c.fields
            .filter((field) => visible(field) !== c.title)
            .map(visible)
            .join('　')
          return (
            <Row
              key={i}
              title={preview(c.title)}
              description={preview(text)}
              icon={section === 'rules' ? <ShieldCheck /> : section === 'profile' ? <BookOpen /> : undefined}
              aside={c.note && <Tag tone={c.note === '备用' ? 'gray' : 'violet'}>{c.note}</Tag>}
              onClick={() => setSelected(c)}
            />
          )
        }}
      </Paged>
      {selected &&
        (editing ? (
          <PersonaEditor repo={repo} section={section} chapter={selected} reload={reload} close={close} />
        ) : (
          <Modal
            title={section === 'examples' ? '对话示例' : selected.title}
            onClose={close}
            footer={
              canEdit &&
              !!selected.fields.length && (
                <Button variant="primary" onClick={() => setEditing(true)}>
                  <Pencil />
                  编辑
                </Button>
              )
            }
          >
            <PersonaText section={section} chapter={selected} />
          </Modal>
        ))}
    </Panel>
  )
}

function SyncNotice({ repo, reload }: { repo: Repo; reload: () => void }) {
  const { error, busy, save } = useSave()
  async function sync() {
    if (
      !(await ask('使用本地版本？', '将本地全部人格设定同步到运行中的服务，之后的会话会使用更新后的内容。'))
    )
      return ''
    const fresh = await api<Repo>('/persona')
    if (repo.files.some((f) => fresh.files.find((other) => other.path === f.path)?.content !== f.content)) {
      throw new Error('本地版本又有更新，请先刷新核对。')
    }
    await api('/persona', 'PUT', { sync_from_disk: true, git_commit: false })
    reload()
    return '本地人格已同步'
  }
  const changed = (Object.keys(sources) as Section[])
    .filter((s) => repo.disk_changed_files.includes(sources[s]))
    .map((s) => titles[s])
  return (
    <Panel title="本地人格有变更">
      {repo.disk_validation_error ? (
        <div className="danger-text">
          本地设定未通过检查，修复后可同步。当前生效的正文仍可在模型预览中查看。
        </div>
      ) : (
        <>
          <div>
            下方章节展示待同步的本地设定，模型预览展示当前生效的正文。
            {changed.length > 0 && '变更涉及' + changed.join('、') + '。'}
          </div>
          <div>
            <Button disabled={busy} onClick={() => save(sync)}>
              同步本地版本
            </Button>
          </div>
          {error}
        </>
      )}
    </Panel>
  )
}

export function Persona() {
  const [tab, setTab] = useParam('tab', 'profile')
  const section = Object.hasOwn(sources, tab) ? (tab as Section) : 'profile'
  const { data, reload, ...state } = useLoad(() => api<Repo>('/persona'), [])
  return (
    <Page
      title="核心人格"
      actions={
        <Button onClick={reload}>
          <RefreshCw />
          刷新
        </Button>
      }
    >
      <Tabs value={section} onChange={setTab} items={Object.entries(titles)} />
      <State {...state} retry={reload}>
        {data && (
          <>
            {data.disk_out_of_sync && <SyncNotice repo={data} reload={reload} />}
            {section === 'profile' && <Profile overview={data.overview} />}
            {section === 'models' && <ModelPreview overview={data.overview} />}
            <Book key={section} section={section} repo={data} reload={reload} />
          </>
        )}
      </State>
    </Page>
  )
}
