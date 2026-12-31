import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { mcp } from './api'
import { ask, Empty, Field, notify, Pager, Rich, scopes, Select, FilterChips, Tag } from './ui'
import {
  categoryName,
  findCategory,
  stateNames,
  type Category,
  type Content,
  type Field as TemplateField,
} from './ArchiveData'

export const ArchiveContext = createContext<{
  categories: Category[]
  frequent: { tag: string; count: number }[]
  open: (code: string) => void
  refresh: () => void
  revision: number
}>({ categories: [], frequent: [], open: () => {}, refresh: () => {}, revision: 0 })

export function useArchiveWrite() {
  const { refresh } = useContext(ArchiveContext)
  const [busy, setBusy] = useState(false)
  async function write(
    tool: string,
    params: object,
    message: string,
    done: (code?: string) => void,
    confirm?: [string, string],
  ) {
    if (busy || (confirm && !(await ask(...confirm)))) return
    setBusy(true)
    try {
      const result = await mcp(tool, params)
      if (result.pending_review) notify('已提交审核，通过后才会写入。')
      else notify(message + (result.redacted_secrets ? '，敏感内容已隐藏' : ''))
      refresh()
      done(result.record?.record_code)
    } catch (e) {
      notify(e instanceof Error ? e.message : '操作未完成，请重新加载档案核对。', 'error')
    } finally {
      setBusy(false)
    }
  }
  return { busy, write }
}

export function ArchiveList<T>({
  items,
  render,
  empty,
  size = 6,
  initialPage = 1,
}: {
  items: T[]
  render: (item: T, index: number) => ReactNode
  empty: string
  size?: number
  initialPage?: number
}) {
  const [current, setCurrent] = useState(initialPage)
  if (!items.length) return <Empty title={empty} />
  const page = Math.min(current, Math.ceil(items.length / size))
  const offset = (page - 1) * size
  return (
    <>
      <div className="list">
        {items.slice(offset, offset + size).map((item, i) => render(item, offset + i))}
      </div>
      {items.length > size && <Pager page={page} onChange={setCurrent} total={items.length} size={size} />}
    </>
  )
}

export function useDelayed<T>(value: T) {
  const [delayed, setDelayed] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setDelayed(value), 300)
    return () => clearTimeout(timer)
  }, [value])
  return delayed
}

export function CategorySelect({
  value,
  onChange,
  all = true,
}: {
  value: string
  onChange: (slug: string) => void
  all?: boolean
}) {
  const { categories } = useContext(ArchiveContext)
  const options: [string, string][] = categories.map((c) => [c.slug, c.name])
  if (all) options.unshift(['', '全部分类'])
  if (all) return <FilterChips label="分类" value={value} options={options} onChange={onChange} />
  return <Select label="分类" value={value} options={options} onChange={onChange} />
}

const labelFor: Record<string, string> = {
  planning: '规划中',
  active: '进行中',
  paused: '已暂停',
  completed: '已完成',
  low: '低',
  medium: '中',
  high: '高',
  prod: '生产',
  staging: '预发布',
  dev: '开发',
  local: '本地',
}
function fieldValue(value: string) {
  return Object.hasOwn(labelFor, value) ? labelFor[value] : value
}

export function CustomInput({
  field,
  value,
  onChange,
  filter = false,
}: {
  field: TemplateField
  value: string
  onChange: (v: string) => void
  filter?: boolean
}) {
  const options = field.options || []
  const required = field.required && !filter
  return (
    <Field label={(field.label || field.key) + (required ? ' *' : '')}>
      {field.type === 'enum' ? (
        <select value={value} required={required} onChange={(e) => onChange(e.target.value)}>
          <option value="">{filter ? '不限' : '请选择'}</option>
          {value && !options.includes(value) && <option value={value}>{value}</option>}
          {options.map((option) => (
            <option key={option} value={option}>
              {fieldValue(option)}
            </option>
          ))}
        </select>
      ) : (
        <input
          type={field.type}
          step={field.type === 'number' ? 'any' : undefined}
          required={required}
          value={value}
          placeholder={field.placeholder}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </Field>
  )
}

export function readable(value: unknown): string {
  if (Array.isArray(value)) return value.map(readable).join('、')
  if (value && typeof value === 'object')
    return Object.entries(value)
      .map(([k, v]) => k.replaceAll('_', ' ') + ' ' + readable(v))
      .join('，')
  if (typeof value === 'boolean') return value ? '是' : '否'
  return String(value ?? '')
}

export function Contents({ record }: { record: Partial<Content> }) {
  const { categories, open } = useContext(ArchiveContext)
  const schema = findCategory(categories, record.category_slug || '')?.field_schema || []
  const attributes = Object.entries(record.metadata || {})
  return (
    <article className="stack archive-contents">
      {record.title && <h2>{record.title}</h2>}
      <div className="inline">
        {record.category_slug && <Tag tone="violet">{categoryName(categories, record.category_slug)}</Tag>}
        {record.status && <Tag>{stateNames[record.status]}</Tag>}
        {record.scope_domain && (
          <Tag tone="blue">{scopes.find(([k]) => record.scope_domain === k)?.[1] || '其他'}</Tag>
        )}
        {record.tags?.map((tag) => (
          <span key={tag} className="muted small">
            #{tag}
          </span>
        ))}
      </div>
      {record.summary && (
        <div className="archive-summary">
          <Rich text={record.summary} />
        </div>
      )}
      {!!attributes.length && (
        <dl className="archive-attributes">
          {attributes.map(([k, v]) => {
            const field = schema.find((f) => f.key === k)
            return (
              <div key={k}>
                <dt>{field?.label || k.replaceAll('_', ' ')}</dt>
                <dd>
                  <Rich text={(field?.type === 'enum' ? fieldValue(readable(v)) : readable(v)) || '未填写'} />
                </dd>
              </div>
            )
          })}
        </dl>
      )}
      {record.body_markdown && <Rich text={record.body_markdown} onArchive={open} />}
    </article>
  )
}
