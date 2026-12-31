import { useContext, useState, type FormEvent } from 'react'
import { Download, Folder, Plus, Trash2, Upload, X } from 'lucide-react'
import { explain, mcp } from './api'
import {
  ask,
  Button,
  Field,
  Modal,
  notify,
  Panel,
  Row,
  Search,
  Select,
  FilterChips,
  Tabs,
  Tag,
  Toolbar,
} from './ui'
import {
  readBundle,
  stateNames,
  tagsOf,
  type Category,
  type ExportBundle,
  type Field as TemplateField,
  type ImportBundle,
  type ImportResult,
} from './ArchiveData'
import { ArchiveContext, ArchiveList, CategorySelect, useArchiveWrite } from './ArchiveKit'

type Close = { close: () => void }
const blankCategory: Category = {
  slug: '',
  name: '',
  code_prefix: '',
  description: '',
  agent_write_policy: 'direct',
  record_count: 0,
  field_schema: [],
}

export function Categories() {
  const { categories } = useContext(ArchiveContext)
  const [editing, setEditing] = useState<Category>()
  const [query, setQuery] = useState('')
  const list = categories.filter((item) =>
    (item.name + item.description + item.code_prefix).toLowerCase().includes(query.trim().toLowerCase()),
  )
  return (
    <Panel>
      <Toolbar>
        <Search value={query} onChange={setQuery} placeholder="搜索分类名称、用途或编号前缀" />
        <Button onClick={() => setEditing(blankCategory)}>
          <Plus />
          新建分类
        </Button>
      </Toolbar>
      <ArchiveList
        key={query}
        items={list}
        size={8}
        empty="暂无匹配的分类"
        render={(category) => (
          <Row
            key={category.slug}
            title={category.name}
            description={category.description}
            icon={<Folder />}
            meta={
              <>
                <span>{category.code_prefix}</span>
                <Tag tone={category.agent_write_policy === 'pending_review' ? 'amber' : 'mint'}>
                  {category.agent_write_policy === 'pending_review' ? '写入需审核' : '直接写入'}
                </Tag>
              </>
            }
            aside={category.record_count + ' 份档案'}
            onClick={() => setEditing(category)}
          />
        )}
      />
      {editing && <CategoryEditor original={editing} close={() => setEditing(undefined)} />}
    </Panel>
  )
}

function CategoryEditor({ original, close }: Close & { original: Category }) {
  const { categories } = useContext(ArchiveContext)
  const { busy, write } = useArchiveWrite()
  const [draft, setDraft] = useState(original)
  const [fields, setFields] = useState(
    (original.field_schema || []).map((f) => ({ ...f, choices: f.options?.join('，') || '' })),
  )
  const [target, setTarget] = useState('')
  const [renumber, setRenumber] = useState(false)
  const existing = !!original.slug
  const change = (index: number, patch: Partial<TemplateField & { choices: string }>) =>
    setFields(fields.map((f, i) => (i === index ? { ...f, ...patch } : f)))
  function save(e: FormEvent) {
    e.preventDefault()
    const { name, code_prefix, description, agent_write_policy } = draft
    const slug = original.slug || code_prefix.toLowerCase()
    if (!existing && categories.some((c) => c.slug === slug || c.code_prefix === code_prefix))
      return notify('这个前缀已被占用，请换一个。', 'error')
    const field_schema = fields.map(({ key, label, type, choices, required, placeholder }) => ({
      key: key || label.trim(),
      label: label.trim(),
      type,
      required,
      placeholder,
      options: type === 'enum' ? tagsOf(choices) : undefined,
    }))
    if (
      new Set(field_schema.map((f) => f.key)).size !== field_schema.length ||
      new Set(field_schema.map((f) => f.label)).size !== field_schema.length ||
      field_schema.some((f) => !f.label || (f.type === 'enum' && !f.options?.length))
    ) {
      return notify('请填写不同的属性名，并为单选项添加可选值。', 'error')
    }
    write(
      'kb_upsert_category',
      { slug, code_prefix, name, description, agent_write_policy, field_schema },
      '分类已保存',
      close,
      existing && original.agent_write_policy === 'pending_review' && agent_write_policy === 'direct'
        ? ['取消写入审核？', '以后助手修改此分类的档案将直接生效。']
        : undefined,
    )
  }
  const removable = !original.record_count || target
  const removing = () =>
    write(
      'kb_delete_category',
      { slug: original.slug, target_slug: target, renumber: !!target && renumber },
      target ? '分类已合并' : '分类已删除',
      close,
      [
        target ? '确认合并分类？' : '确认删除空分类？',
        '将移除「' +
          original.name +
          '」分类。' +
          (target
            ? '其中所有档案将转到「' +
              categories.find((c) => c.slug === target)?.name +
              '」，包括回收站里的档案。' +
              (renumber ? '将重新编号，保留旧编号供查找。' : '')
            : '') +
          '此操作无法撤销。',
      ],
    )
  return (
    <Modal
      title={existing ? '编辑分类' : '新建分类'}
      onClose={close}
      wide
      footer={
        <Button variant="primary" form="archive-category" type="submit" disabled={busy}>
          保存分类
        </Button>
      }
    >
      <form id="archive-category" className="stack" onSubmit={save}>
        <div className="split">
          <Field label="分类名称">
            <input
              autoFocus
              required
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </Field>
          <Field label="档案编号前缀" hint={existing ? '既有分类保留当前前缀' : '2 至 8 位英文字母或数字'}>
            <input
              required
              disabled={existing}
              value={draft.code_prefix}
              maxLength={8}
              pattern="[A-Z0-9]{2,8}"
              onChange={(e) => setDraft({ ...draft, code_prefix: e.target.value.toUpperCase() })}
            />
          </Field>
        </div>
        <Field label="用途">
          <textarea
            rows={2}
            value={draft.description}
            onChange={(e) => setDraft({ ...draft, description: e.target.value })}
          />
        </Field>
        <Field label="助手写入时">
          <Select
            value={draft.agent_write_policy}
            onChange={(agent_write_policy) => setDraft({ ...draft, agent_write_policy })}
            options={[
              ['direct', '直接生效'],
              ['pending_review', '先提交提案，等待管理员审核'],
            ]}
          />
        </Field>
        <strong>此分类独有的属性</strong>
        {fields.map((field, index) => (
          <div className="stack archive-filter" key={index}>
            <Toolbar>
              <input
                required
                aria-label="属性名称"
                className="grow"
                placeholder="属性名称"
                value={field.label}
                onChange={(e) => change(index, { label: e.target.value })}
              />
              <Select
                label="输入方式"
                value={field.type}
                onChange={(type) => change(index, { type })}
                options={[
                  ['text', '文字'],
                  ['enum', '单选'],
                  ['number', '数字'],
                  ['date', '日期'],
                  ['url', '网址'],
                ]}
              />
              <label className="inline">
                <input
                  type="checkbox"
                  checked={!!field.required}
                  onChange={(e) => change(index, { required: e.target.checked })}
                />
                必填
              </label>
              <Button
                aria-label="移除属性"
                variant="ghost"
                onClick={() => setFields(fields.filter((_, i) => i !== index))}
              >
                <X />
              </Button>
            </Toolbar>
            {field.type === 'enum' ? (
              <input
                required
                aria-label="单选值"
                value={field.choices}
                placeholder="单选值，用逗号分隔"
                onChange={(e) => change(index, { choices: e.target.value })}
              />
            ) : (
              <input
                aria-label="填写提示"
                value={field.placeholder || ''}
                placeholder="填写提示（选填）"
                onChange={(e) => change(index, { placeholder: e.target.value })}
              />
            )}
          </div>
        ))}
        <Button onClick={() => setFields([...fields, { key: '', label: '', type: 'text', choices: '' }])}>
          <Plus />
          添加属性
        </Button>
      </form>
      {existing && (
        <details className="archive-details">
          <summary>合并或删除分类</summary>
          <div className="stack">
            <Field label="将全部档案转入" hint="只有空分类可以直接删除。">
              <Select
                value={target}
                onChange={setTarget}
                options={[
                  ['', '不转移档案'],
                  ...categories
                    .filter((c) => c.slug !== original.slug)
                    .map((c) => [c.slug, c.name] as [string, string]),
                ]}
              />
            </Field>
            {target && (
              <label className="inline">
                <input type="checkbox" checked={renumber} onChange={(e) => setRenumber(e.target.checked)} />
                改用目标分类的编号，旧编号继续有效
              </label>
            )}
            <Button variant="danger" disabled={busy || !removable} onClick={removing}>
              <Trash2 />
              {target ? '合并分类' : '删除空分类'}
            </Button>
          </div>
        </details>
      )}
    </Modal>
  )
}

function download(name: string, body: string) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob([body], { type: 'application/octet-stream' }))
  link.download = name
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 20000)
}

export function Transfer({ close }: Close) {
  const [tab, setTab] = useState('export')
  const [busy, setBusy] = useState(false)
  return (
    <Modal
      title="导入导出"
      onClose={() => {
        if (!busy) close()
      }}
    >
      <Tabs
        items={[
          ['export', '导出档案'],
          ['import', '导入档案'],
        ]}
        value={tab}
        onChange={(v) => {
          if (!busy) setTab(v)
        }}
      />
      {tab === 'export' ? (
        <ExportForm busy={busy} setBusy={setBusy} />
      ) : (
        <ImportForm busy={busy} setBusy={setBusy} />
      )}
    </Modal>
  )
}
type Run = { busy: boolean; setBusy: (busy: boolean) => void }

function ExportForm({ busy, setBusy }: Run) {
  const [category, setCategory] = useState('')
  const [status, setStatus] = useState('')
  const [trash, setTrash] = useState(false)
  const [format, setFormat] = useState('json')
  const [files, setFiles] = useState<ExportBundle['records']>()
  async function start() {
    setBusy(true)
    try {
      const bundle = await mcp<ExportBundle>('kb_export_bundle', {
        category_slug: category,
        status: status || undefined,
        include_deleted: trash,
        format,
      })
      if (!bundle.records.length) return notify('当前范围没有可导出的档案。', 'error')
      if (format === 'json')
        download(
          'VitaCore-档案-' + new Date().toISOString().slice(0, 10) + '.json',
          JSON.stringify(bundle, null, 2),
        )
      else setFiles(bundle.records)
    } catch (e) {
      notify(e instanceof Error ? e.message : '下载失败', 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <div>
        <CategorySelect
          value={category}
          onChange={(v) => {
            setCategory(v)
            setFiles(undefined)
          }}
        />
      </div>
      <div>
        <FilterChips
          label="状态"
          value={status}
          onChange={(v) => {
            setStatus(v)
            setFiles(undefined)
          }}
          options={[['', '全部状态'], ...Object.entries(stateNames)]}
        />
      </div>
      <Field label="导出方式">
        <Select
          value={format}
          onChange={(v) => {
            setFormat(v)
            setFiles(undefined)
          }}
          options={[
            ['json', '档案包，含分类、日志和关联'],
            ['markdown', '单篇文档，含正文和属性'],
          ]}
        />
      </Field>
      <label className="inline">
        <input
          type="checkbox"
          checked={trash}
          onChange={(e) => {
            setTrash(e.target.checked)
            setFiles(undefined)
          }}
        />
        包含回收站
      </label>
      <Button variant="primary" disabled={busy} onClick={start}>
        <Download />
        {busy ? '准备中…' : format === 'json' ? '下载档案包' : '准备文档'}
      </Button>
      {files && (
        <ArchiveList
          items={files}
          empty="没有文档"
          render={(item) => (
            <Row
              key={item.record.record_code}
              title={item.record.title}
              meta={item.record.record_code}
              aside={
                <Button
                  disabled={!item.markdown_file}
                  onClick={() => download(item.record.record_code + '.md', item.markdown_file || '')}
                >
                  下载
                </Button>
              }
            />
          )}
        />
      )}
    </>
  )
}

function ImportForm({ busy, setBusy }: Run) {
  const { categories, refresh } = useContext(ArchiveContext)
  const [bundle, setBundle] = useState<ImportBundle>()
  const [conflict, setConflict] = useState('skip')
  const [replace, setReplace] = useState(false)
  const [report, setReport] = useState<ImportResult>()
  const [checked, setChecked] = useState<ImportBundle>()
  const [complete, setComplete] = useState(false)
  const affected = bundle?.categories.filter((c) => categories.some((cat) => cat.slug === c.slug)) || []
  async function select(files: FileList | null) {
    setReport(undefined)
    setBundle(undefined)
    setComplete(false)
    setReplace(false)
    if (!files?.length) return
    setBusy(true)
    try {
      if (files.length === 1 && files[0].name.toLowerCase().endsWith('.json')) {
        setBundle(readBundle(JSON.parse(await files[0].text())))
      } else {
        const items = await Promise.all(
          Array.from(files).map(async (file) => {
            if (!/\.md$/i.test(file.name)) throw new Error()
            const markdown_content = await file.text()
            return {
              markdown_content,
              title: /^\uFEFF?---\r?\n/.test(markdown_content) ? undefined : file.name.slice(0, -3),
            }
          }),
        )
        setBundle({ items, categories: [] })
      }
    } catch {
      notify('文件无法读取，请选一个档案包或一组文档。', 'error')
    } finally {
      setBusy(false)
    }
  }
  async function submit(preview: boolean) {
    if (!bundle || busy || complete || (!preview && (!report || report.failed))) return
    if (
      !preview &&
      !(await ask(
        '确认导入？',
        '将新增 ' +
          report!.created +
          ' 份，更新 ' +
          report!.updated +
          ' 份。' +
          (replace ? '同时覆盖已有分类和审核策略。' : '') +
          '已写入的档案不会随其他档案失败而撤销。',
      ))
    )
      return
    setBusy(true)
    try {
      const verified = preview
        ? {
            items: bundle.items,
            categories: bundle.categories.filter((c) => replace || !affected.includes(c)),
          }
        : checked
      if (!verified) return
      const result = await mcp<ImportResult>('kb_import_bundle', {
        ...verified,
        on_conflict: conflict,
        dry_run: preview,
      })
      setChecked(verified)
      setReport(result)
      if (!preview) {
        setComplete(true)
        refresh()
      }
    } catch (e) {
      setReport(undefined)
      notify(e instanceof Error ? e.message : '导入失败，请核对档案后再试。', 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <Field
        label="选择档案包或一组 Markdown 文档"
        hint="导入正文、属性和关联。历史版本、日志、回收站状态不随文件恢复。"
      >
        <input
          disabled={busy}
          type="file"
          accept=".json,.md"
          multiple
          onChange={(e) => select(e.target.files)}
        />
      </Field>
      {bundle && (
        <>
          <span>
            {bundle.items.length} 份档案，新增 {bundle.categories.length - affected.length} 个分类
          </span>
          <Field label="遇到相同编号时">
            <Select
              disabled={busy || complete}
              value={conflict}
              onChange={(v) => {
                setConflict(v)
                setReport(undefined)
              }}
              options={[
                ['skip', '跳过，保留现有档案'],
                ['new_code', '作为新档案，分配新编号'],
                ['update', '更新现有档案'],
              ]}
            />
          </Field>
          {!!affected.length && (
            <label className="inline">
              <input
                disabled={busy || complete}
                type="checkbox"
                checked={replace}
                onChange={(e) => {
                  setReplace(e.target.checked)
                  setReport(undefined)
                }}
              />
              覆盖已有的 {affected.length} 个分类及审核策略
            </label>
          )}
          {!complete && (
            <Button variant="primary" disabled={busy || !!report?.failed} onClick={() => submit(!report)}>
              <Upload />
              {busy ? '处理中…' : report ? '确认导入' : '检查冲突并预览'}
            </Button>
          )}
          {report && (
            <Panel title={complete ? '导入结果' : '预览结果，尚未写入'}>
              <span>
                新增 {report.created}，更新 {report.updated}，跳过 {report.skipped}，失败 {report.failed}
              </span>
              {!!report.failed && <span className="danger-text">请修正失败项后重新选择文件。</span>}
              <ArchiveList
                items={report.items}
                empty="没有导入项"
                render={(item) => (
                  <Row
                    key={item.index}
                    title={
                      bundle.items[item.index]?.title || item.record_code || '第 ' + (item.index + 1) + ' 份'
                    }
                    description={item.error && explain(item.error)}
                    aside={
                      item.action === 'created'
                        ? '新增'
                        : item.action === 'updated'
                          ? '更新'
                          : item.action === 'skipped'
                            ? '跳过'
                            : '失败'
                    }
                  />
                )}
              />
            </Panel>
          )}
        </>
      )}
    </>
  )
}
