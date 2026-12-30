import { useContext, useState, type FormEvent } from 'react'
import { ChevronRight, FilePenLine, Plus, RotateCcw, Trash2, Unlink } from 'lucide-react'
import { mcp } from './api'
import {
  ask,
  Button,
  Empty,
  Field,
  Modal,
  notify,
  Panel,
  Rich,
  Row,
  Search,
  Select,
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
  author,
  changedContent,
  entryNames,
  findCategory,
  linkNames,
  stateNames,
  tagsOf,
  type Content,
  type Detail,
  type Dossier,
  type Link,
  type Search as Matches,
  type Version,
} from './ArchiveData'
import {
  ArchiveContext,
  ArchiveList,
  CategorySelect,
  Contents,
  CustomInput,
  readable,
  useArchiveWrite,
  useDelayed,
} from './ArchiveKit'

type Close = { close: () => void }
export function RecordEditor({
  record,
  close,
  saved,
}: Close & { record?: Dossier; saved: (code?: string) => void }) {
  const { busy, write } = useArchiveWrite()
  const { categories } = useContext(ArchiveContext)
  const [preview, setPreview] = useState(false)
  const [draft, setDraft] = useState<Content>({
    category_slug: record?.category_slug || '',
    title: record?.title || '',
    summary: record?.summary || '',
    body_markdown: record?.body_markdown || '',
    tags: record?.tags || [],
    metadata: record?.metadata || {},
    status: record?.status || 'active',
    scope_domain: record?.scope_domain || 'knowledge',
  })
  const [tags, setTags] = useState(draft.tags.join('，'))
  const [note, setNote] = useState('')
  const [related, setRelated] = useState('')
  const [dirty, setDirty] = useState(false)
  const update = (values: Partial<Content>) => setDraft({ ...draft, ...values })
  const category = draft.category_slug || categories[0]?.slug || ''
  const fields = findCategory(categories, category)?.field_schema || []
  const content = { ...draft, title: draft.title.trim(), category_slug: category, tags: tagsOf(tags) }
  function submit(e: FormEvent) {
    e.preventDefault()
    if (!content.title || !content.body_markdown?.trim() || !category)
      return notify('请先选择分类，填写标题和正文。', 'error')
    if (record) {
      const changed = changedContent(record, content)
      if (!changed.length) return notify('没有需要保存的修改。')
      const patch = Object.fromEntries(changed.map(([key]) => [key, content[key]]))
      write(
        'kb_update_record',
        {
          ...patch,
          change_note: note,
          record_code: record.record_code,
          expected_version: record.current_version,
        },
        '已保存新版本',
        saved,
      )
    } else {
      write(
        'kb_create_record',
        { ...content, change_note: note, related_codes: tagsOf(related) },
        '档案已创建',
        saved,
      )
    }
  }
  async function cancel() {
    if (!busy && (!dirty || (await ask('放弃编辑？', '未保存的修改会丢失。')))) close()
  }
  return (
    <Modal
      wide
      title={record ? '编辑档案' : '新建档案'}
      onClose={cancel}
      footer={
        <>
          <Button onClick={() => setPreview(!preview)}>{preview ? '继续编辑' : '预览'}</Button>
          {!preview && (
            <Button variant="primary" type="submit" form="archive-editor" disabled={busy || !category}>
              {record ? '保存新版本' : '创建档案'}
            </Button>
          )}
        </>
      }
    >
      {preview ? (
        <Contents record={content} />
      ) : (
        <form id="archive-editor" className="stack" onSubmit={submit} onChange={() => setDirty(true)}>
          <Field label="标题">
            <input required autoFocus value={draft.title} onChange={(e) => update({ title: e.target.value })} />
          </Field>
          <Toolbar>
            <Field label="分类">
              <CategorySelect
                all={false}
                value={category}
                onChange={(category_slug) => update({ category_slug })}
              />
            </Field>
            <Field label="情境">
              <Select
                value={draft.scope_domain}
                onChange={(scope_domain) => update({ scope_domain })}
                options={scopes}
              />
            </Field>
            <Field label="状态">
              <Select
                value={draft.status}
                onChange={(status) => update({ status })}
                options={Object.entries(stateNames)}
              />
            </Field>
          </Toolbar>
          <Field label="摘要">
            <textarea rows={2} value={draft.summary} onChange={(e) => update({ summary: e.target.value })} />
          </Field>
          <Field label="正文">
            <textarea
              required
              rows={12}
              value={draft.body_markdown}
              onChange={(e) => update({ body_markdown: e.target.value })}
              placeholder="支持标题、列表、表格和链接"
            />
          </Field>
          <Field label="标签">
            <input value={tags} onChange={(e) => setTags(e.target.value)} placeholder="用逗号分隔" />
          </Field>
          {!!fields.length && (
            <div className="split">
              {fields.map((field) => (
                <CustomInput
                  key={field.key}
                  field={field}
                  value={readable(draft.metadata[field.key])}
                  onChange={(value) => {
                    const metadata = { ...draft.metadata }
                    if (!value) delete metadata[field.key]
                    else metadata[field.key] = field.type === 'number' ? Number(value) : value
                    update({ metadata })
                  }}
                />
              ))}
            </div>
          )}
          {!record && (
            <Field label="关联档案">
              <input
                value={related}
                onChange={(e) => setRelated(e.target.value)}
                placeholder="选填，多个档案编号用逗号分隔"
              />
            </Field>
          )}
          <Field label="修订说明">
            <input value={note} onChange={(e) => setNote(e.target.value)} />
          </Field>
        </form>
      )}
    </Modal>
  )
}

export function ArchiveReader({ code, close }: Close & { code: string }) {
  const { revision } = useContext(ArchiveContext)
  const { busy, write } = useArchiveWrite()
  const [entry] = useParam('entry')
  const [tab, setTab] = useState(entry ? 'entries' : 'body')
  const [edit, setEdit] = useState(false)
  const { data, error, loading, reload } = useLoad(
    () => mcp<Detail>('kb_get_record', { record_code: code }),
    [code, revision],
  )
  const r = data?.record
  return (
    <Modal
      wide
      title={r?.record_code || code}
      onClose={close}
      footer={
        r && (
          <>
            <Button
              variant="danger"
              disabled={busy}
              onClick={() =>
                write('kb_delete_record', { record_code: r.record_code }, '档案已移入回收站', close, [
                  '移入回收站？',
                  '《' + r.title + '》将从搜索和图谱隐藏。您可以从回收站恢复。',
                ])
              }
            >
              <Trash2 />
              移入回收站
            </Button>
            <Button variant="primary" disabled={busy} onClick={() => setEdit(true)}>
              <FilePenLine />
              编辑档案
            </Button>
          </>
        )
      }
    >
      <State loading={loading} error={error} retry={reload}>
        {data && r && (
          <>
            <Tabs
              value={tab}
              onChange={setTab}
              items={[
                ['body', '正文'],
                ['entries', '日志 ' + data.entries.length],
                ['links', '关联 ' + (data.incoming_links.length + data.outgoing_links.length)],
                ['versions', '历史版本'],
              ]}
            />
            {tab === 'body' ? (
              <>
                <span className="muted small">
                  第 {r.current_version} 版　{author(r.source_actor)}　更新于 {when(r.updated_at)}　创建于{' '}
                  {when(r.created_at)}
                </span>
                {data.redirected_from && <span>由旧编号 {data.redirected_from} 转到本档案</span>}
                {!!data.code_aliases?.length && (
                  <span className="muted">曾用编号　{data.code_aliases.join('、')}</span>
                )}
                <Contents record={r} />
              </>
            ) : tab === 'entries' ? (
              <Entries detail={data} />
            ) : tab === 'links' ? (
              <Links detail={data} />
            ) : (
              <History code={r.record_code} />
            )}
            {edit && (
              <RecordEditor
                record={r}
                close={() => setEdit(false)}
                saved={() => {
                  setEdit(false)
                  setTab('body')
                }}
              />
            )}
          </>
        )}
      </State>
    </Modal>
  )
}

function Entries({ detail }: { detail: Detail }) {
  const [target] = useParam('entry')
  const { open } = useContext(ArchiveContext)
  const { busy, write } = useArchiveWrite()
  const [kind, setKind] = useState('log')
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  const entries = [...detail.entries]
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))
    .filter((entry) => entry.entry_text.toLowerCase().includes(query.trim().toLowerCase()))
  return (
    <>
      <Field label="追加日志" hint="只在时间线上记录进展，正文保持不变。">
        <textarea rows={3} value={text} onChange={(e) => setText(e.target.value)} />
      </Field>
      <Toolbar>
        <Select label="日志类型" value={kind} onChange={setKind} options={Object.entries(entryNames)} />
        <Button
          variant="primary"
          disabled={busy || !text.trim()}
          onClick={() =>
            write(
              'kb_append_entry',
              {
                record_code: detail.record.record_code,
                entry_kind: kind,
                entry_text: text,
              },
              '已追加日志',
              () => setText(''),
            )
          }
        >
          <Plus />
          追加日志
        </Button>
      </Toolbar>
      <Search placeholder="搜索日志" value={query} onChange={setQuery} />
      <ArchiveList
        key={query}
        items={entries}
        initialPage={
          query
            ? 1
            : 1 +
              Math.floor(
                Math.max(
                  0,
                  entries.findIndex((e) => e.entry_id === target),
                ) / 4,
              )
        }
        size={4}
        empty="暂无匹配的日志"
        render={(entry, index) => (
          <section className="archive-entry stack" key={index}>
            {target === entry.entry_id && <Tag tone="mint">匹配的日志</Tag>}
            <div className="inline">
              <Tag tone="violet">{entryNames[entry.entry_kind]}</Tag>
              <span className="muted small">
                {author(entry.author_actor)}　{when(entry.created_at)}
              </span>
            </div>
            <Rich text={entry.entry_text} onArchive={open} />
          </section>
        )}
      />
    </>
  )
}

function Links({ detail }: { detail: Detail }) {
  const { open } = useContext(ArchiveContext)
  const { busy, write } = useArchiveWrite()
  const [add, setAdd] = useState(false)
  const [query, setQuery] = useState('')
  const code = detail.record.record_code
  function remove(link: Link) {
    const incoming = link.direction === 'incoming'
    write(
      'kb_manage_links',
      {
        action: 'remove',
        src_code: incoming ? link.peer_record_code : code,
        dst_code: incoming ? code : link.peer_record_code,
        relation_type: link.relation_type,
      },
      '关联已解除',
      () => {},
      ['解除关联？', '只移除这条关系，两份档案都将保留。'],
    )
  }
  const links = [...detail.outgoing_links, ...detail.incoming_links].filter((l) =>
    (l.peer_title + l.peer_record_code + l.note).toLowerCase().includes(query.trim().toLowerCase()),
  )
  return (
    <>
      <Toolbar>
        <Search value={query} onChange={setQuery} placeholder="搜索关联的档案" />
        <Button onClick={() => setAdd(true)}>
          <Plus />
          添加关联
        </Button>
      </Toolbar>
      <ArchiveList
        key={query}
        items={links}
        empty="暂无匹配的关联"
        render={(link, index) => (
          <Row
            key={index}
            title={link.peer_title}
            meta={
              <>
                <Tag tone="violet">
                  {link.direction === 'incoming' ? '对方' : '本篇'}
                  {linkNames[link.relation_type] || '关联'}
                  {link.direction === 'incoming' ? '本篇' : '对方'}
                </Tag>
                {link.peer_record_code}
              </>
            }
            description={link.note}
            aside={
              <div className="inline">
                <Button aria-label="解除关联" disabled={busy} variant="ghost" onClick={() => remove(link)}>
                  <Unlink />
                </Button>
                <Button onClick={() => open(link.peer_record_code)}>
                  阅读
                  <ChevronRight />
                </Button>
              </div>
            }
          />
        )}
      />
      {add && <AddLink code={code} close={() => setAdd(false)} />}
    </>
  )
}

function AddLink({ code, close }: Close & { code: string }) {
  const { busy, write } = useArchiveWrite()
  const [query, setQuery] = useState('')
  const [target, setTarget] = useState<Dossier>()
  const [relation, setRelation] = useState('related')
  const [note, setNote] = useState('')
  const keyword = useDelayed(query)
  const { data, error, loading, reload } = useLoad(
    () => mcp<Matches>('kb_search', { query: keyword, limit: 6, search_mode: 'lexical' }),
    [keyword],
  )
  const matches = (data?.items || []).filter((item) => item.record.record_code !== code)
  return (
    <Modal
      title="添加关联"
      onClose={close}
      footer={
        <Button
          disabled={busy || !target}
          variant="primary"
          onClick={() =>
            write(
              'kb_manage_links',
              { action: 'add', src_code: code, dst_code: target?.record_code, relation_type: relation, note },
              '关联已保存',
              close,
            )
          }
        >
          保存关联
        </Button>
      }
    >
      <Field label="本篇与目标档案的关系">
        <Select value={relation} onChange={setRelation} options={Object.entries(linkNames)} />
      </Field>
      {target ? (
        <Row
          title={target.title}
          meta={target.record_code}
          aside={<Button onClick={() => setTarget(undefined)}>重选</Button>}
        />
      ) : (
        <>
          <Search value={query} onChange={setQuery} placeholder="查找目标档案的标题或编号" />
          <State loading={loading || keyword !== query} error={error} retry={reload}>
            {matches.length ? (
              <div className="list">
                {matches.map(({ record }) => (
                  <Row
                    key={record.record_code}
                    title={record.title}
                    meta={record.record_code}
                    onClick={() => setTarget(record)}
                  />
                ))}
              </div>
            ) : (
              <Empty title="没有匹配的档案" />
            )}
          </State>
        </>
      )}
      <Field label="关联说明">
        <input value={note} onChange={(e) => setNote(e.target.value)} />
      </Field>
    </Modal>
  )
}

function History({ code }: { code: string }) {
  const { busy, write } = useArchiveWrite()
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [reason, setReason] = useState('')
  const { data, error, loading, reload } = useLoad(
    () => mcp<{ versions: Version[]; current_version: number }>('kb_record_history', { record_code: code }),
    [code],
  )
  const versions = data?.versions || []
  const options: [string, string][] = versions.map((v) => [
    String(v.version_no),
    '第 ' + v.version_no + ' 版　' + when(v.created_at),
  ])
  const previous = versions.find((v) => String(v.version_no) === from) || versions[1] || versions[0]
  const current = versions.find((v) => String(v.version_no) === to) || versions[0]
  const diff = previous && current ? changedContent(previous, current).map(([, name]) => name) : []
  return (
    <State loading={loading} error={error} retry={reload}>
      {previous && current && (
        <>
          <Toolbar>
            <Field label="查看版本">
              <Select value={String(previous.version_no)} onChange={setFrom} options={options} />
            </Field>
            {versions.length > 1 && (
              <Field label="与此版本比较">
                <Select value={String(current.version_no)} onChange={setTo} options={options} />
              </Field>
            )}
          </Toolbar>
          {previous.version_no !== current.version_no && (
            <span className="muted">
              {diff.length ? '有改动的内容包括' + diff.join('、') + '。' : '两个版本内容一致。'}
            </span>
          )}
          {previous.version_no !== data?.current_version && (
            <Toolbar>
              <input
                className="grow"
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder="可填写恢复原因"
                aria-label="恢复原因"
              />
              <Button
                disabled={busy}
                onClick={() =>
                  write(
                    'kb_rollback_record',
                    { record_code: code, target_version: previous.version_no, reason },
                    '已恢复为新版本',
                    () => {},
                    [
                      '恢复第 ' + previous.version_no + ' 版？',
                      '该版本的内容将成为最新版本。已有修订历史仍可查阅。',
                    ],
                  )
                }
              >
                <RotateCcw />
                恢复第 {previous.version_no} 版
              </Button>
            </Toolbar>
          )}
          {[...new Set([previous, current])].map((version) => (
            <Panel key={version.version_no} title={'第 ' + version.version_no + ' 版'}>
              <span className="small muted">
                {author(version.editor_actor)}　{when(version.created_at)}{' '}
                {version.rolled_back_from_version ? '从第 ' + version.rolled_back_from_version + ' 版恢复' : ''}
              </span>
              {version.change_note && <Rich text={version.change_note} />}
              <Contents record={version} />
            </Panel>
          ))}
        </>
      )}
    </State>
  )
}
