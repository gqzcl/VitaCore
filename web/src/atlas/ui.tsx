import { findAndReplace } from 'mdast-util-find-and-replace'
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ButtonHTMLAttributes,
  type DependencyList,
  type ReactNode as Node,
} from 'react'
import { createPortal } from 'react-dom'
import { ChevronLeft, ChevronRight, Inbox, RotateCw, Search as SearchIcon, X } from 'lucide-react'
import Markdown from 'react-markdown'
import gfm from 'remark-gfm'

const watch = (fn: () => void) => {
  window.addEventListener('hashchange', fn)
  return () => window.removeEventListener('hashchange', fn)
}
export function useHash() {
  return useSyncExternalStore(
    watch,
    () => location.hash,
    () => '',
  )
}
export function go(route: string, params: Record<string, string> = {}) {
  const query = new URLSearchParams(params).toString()
  location.hash = '/' + route + (query ? '?' + query : '')
}
export function useParam(key: string, fallback = ''): [string, (v: string) => void] {
  const hash = useHash()
  const update = useCallback(
    (v: string) => {
      const [base, q] = location.hash.split('?')
      const query = new URLSearchParams(q)
      if (v) query.set(key, v)
      else query.delete(key)
      history.replaceState(null, '', (base || '#/home') + (query.size ? '?' + query : ''))
      window.dispatchEvent(new Event('hashchange'))
    },
    [key],
  )
  return [new URLSearchParams(hash.split('?')[1]).get(key) ?? fallback, update]
}

export function useLoad<T>(fetcher: () => Promise<T>, deps: DependencyList) {
  const [attempt, change] = useState(0)
  const reload = useCallback(() => change((n) => n + 1), [])
  const [result, set] = useState<{ data?: T; error: string; loading: boolean }>({ loading: true, error: '' })
  useEffect(() => {
    let valid = true
    set({ loading: true, error: '' })
    Promise.resolve()
      .then(fetcher)
      .then(
        (data) => {
          if (valid) set({ data, loading: false, error: '' })
        },
        (err) => {
          if (valid) set({ loading: false, error: err instanceof Error ? err.message : '加载失败' })
        },
      )
    return () => {
      valid = false
    }
  }, [attempt, ...deps])
  return { data: result.data, error: result.error, loading: result.loading, reload }
}
export function useDebounced(value: string, delay = 280) {
  const [pending, set] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => set(value), delay)
    return () => clearTimeout(t)
  }, [value, delay])
  return pending
}
export const scopes: [string, string][] = [
  ['general', '通用'],
  ['work', '工作'],
  ['project', '项目'],
  ['knowledge', '知识'],
  ['personal_life', '生活'],
]
export function scopeName(v: string) {
  return scopes.find(([k]) => k === v)?.[1] || '其他'
}
export function when(v?: string | null) {
  if (!v || !Number.isFinite(Date.parse(v))) return '—'
  return new Date(v).toLocaleString('zh-CN', {
    year: 'numeric',
    month: 'long',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  })
}

type Parent = { children: Node }
type Section = Parent & { title?: Node; actions?: Node; className?: string }
export function Page({
  title,
  description,
  actions,
  children,
}: Section & { title: string; description?: Node }) {
  return (
    <div className="page">
      <div className="heading">
        <div>
          <h1>{title}</h1>
          {description && <div className="sub">{description}</div>}
        </div>
        {actions && <div className="inline">{actions}</div>}
      </div>
      {children}
    </div>
  )
}
export function Panel({ title, actions, children, className = '' }: Section) {
  return (
    <section className={'panel stack ' + className}>
      {(title || actions) && (
        <div className="heading">
          <h2>{title}</h2>
          <div className="inline">{actions}</div>
        </div>
      )}
      {children}
    </section>
  )
}
type Options = { value: string; onChange: (v: string) => void }
export function Tabs({ value, onChange, items }: Options & { items: [string, string][] }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const active = ref.current?.querySelector<HTMLElement>('[aria-pressed=true]')
    if (active && ref.current && ref.current.scrollWidth > ref.current.clientWidth) {
      ref.current.scrollLeft +=
        active.getBoundingClientRect().left -
        ref.current.getBoundingClientRect().left -
        (ref.current.clientWidth - active.offsetWidth) / 2
    }
  }, [value])
  return (
    <div ref={ref} className="tabs">
      {items.map(([key, label]) => (
        <button key={key} aria-pressed={value === key} onClick={() => onChange(key)}>
          {label}
        </button>
      ))}
    </div>
  )
}
export function Toolbar({ children }: Parent) {
  return <div className="toolbar">{children}</div>
}
export function Search({
  value,
  onChange,
  placeholder = '搜索',
  onSubmit,
}: Options & { placeholder?: string; onSubmit?: () => void }) {
  return (
    <div className="search">
      <SearchIcon />
      <input
        type="search"
        aria-label={placeholder}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.nativeEvent.isComposing && onSubmit) {
            e.preventDefault()
            onSubmit()
          }
        }}
      />
    </div>
  )
}
export function Select({
  value,
  onChange,
  options,
  label,
  disabled,
}: Options & { options: [string, string][]; label?: string; disabled?: boolean }) {
  return (
    <select
      aria-label={label || options[0]?.[1]}
      value={value}
      disabled={disabled}
      onChange={(e) => onChange(e.target.value)}
    >
      {options.map(([k, v]) => (
        <option key={k} value={k}>
          {v}
        </option>
      ))}
    </select>
  )
}
export function Button({
  variant = 'default',
  className = '',
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'primary' | 'danger' | 'ghost' | 'default' }) {
  return <button type="button" className={'btn ' + variant + ' ' + className} {...props} />
}
export function Field({ label, hint, children }: Parent & { label: Node; hint?: Node }) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {hint && <span className="small muted">{hint}</span>}
    </label>
  )
}
export function Modal({
  title,
  children,
  onClose,
  footer,
  wide,
}: Parent & { title: Node; onClose: () => void; footer?: Node; wide?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    return () => dialog.close()
  }, [])
  return createPortal(
    <dialog
      ref={ref}
      aria-label={typeof title === 'string' ? title : '详情'}
      className={'sheet' + (wide ? ' wide' : '')}
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => {
        if (e.target === ref.current && e.clientX < ref.current.getBoundingClientRect().left) onClose()
      }}
    >
      <header className="heading">
        <h2>{title}</h2>
        <Button aria-label="关闭" variant="ghost" onClick={onClose}>
          <X />
        </Button>
      </header>
      <div className="sheet-body stack">{children}</div>
      {footer && <footer className="inline">{footer}</footer>}
    </dialog>,
    document.body,
  )
}
export function Row({
  title,
  description,
  meta,
  icon,
  aside,
  onClick,
}: {
  title: Node
  description?: Node
  meta?: Node
  icon?: Node
  aside?: Node
  onClick?: () => void
}) {
  const Item = onClick ? 'button' : 'div'
  return (
    <Item className="row" onClick={onClick} type={onClick ? 'button' : undefined}>
      {icon && <span className="row-icon">{icon}</span>}
      <span className="row-main">
        <span className="row-title">{title}</span>
        {meta && <span className="inline small muted">{meta}</span>}
        {description && <span className="row-desc">{description}</span>}
      </span>
      {aside && <span className="row-aside">{aside}</span>}
      {onClick && <ChevronRight className="muted" />}
    </Item>
  )
}
export function Tag({
  tone = 'violet',
  children,
}: Parent & { tone?: 'mint' | 'amber' | 'violet' | 'rose' | 'blue' | 'gray' }) {
  return <span className={'tag ' + tone}>{children}</span>
}
export function Pager({
  page,
  onChange,
  total,
  size = 10,
  hasNext,
}: {
  page: number
  onChange: (v: number) => void
  total?: number
  size?: number
  hasNext?: boolean
}) {
  const pages = total === undefined ? undefined : Math.max(1, Math.ceil(total / size))
  const more = hasNext ?? (pages !== undefined && page < pages)
  if (page <= 1 && !more && total === undefined) return null
  const move = (next: number, element: HTMLButtonElement) => {
    const parent = element.closest('.panel,.sheet-body,.page')
    if (parent && parent.getBoundingClientRect().top < 60) parent.scrollIntoView({ block: 'start' })
    onChange(next)
  }
  return (
    <div className="pager inline small muted">
      {total !== undefined && <span>共 {total.toLocaleString()} 条</span>}
      <Button aria-label="上一页" disabled={page <= 1} onClick={(e) => move(page - 1, e.currentTarget)}>
        <ChevronLeft />
      </Button>
      <span>
        第 {page} {pages !== undefined && '/ ' + pages} 页
      </span>
      <Button aria-label="下一页" disabled={!more} onClick={(e) => move(page + 1, e.currentTarget)}>
        <ChevronRight />
      </Button>
    </div>
  )
}
// Only transform plain Markdown text, never examples in code blocks or links.
function archiveRefs() {
  return (tree: Parameters<typeof findAndReplace>[0]) =>
    findAndReplace(
      tree,
      [
        /\[\[([A-Za-z0-9][A-Za-z0-9_-]{1,31})\]\]/g,
        (_, code: string) => ({
          type: 'link',
          url: '#archive/' + code,
          children: [{ type: 'text', value: code }],
        }),
      ],
      { ignore: ['link', 'linkReference'] },
    )
}
export function Rich({ text = '', onArchive }: { text?: string; onArchive?: (code: string) => void }) {
  return (
    <div className="rich">
      <Markdown
        skipHtml
        remarkPlugins={onArchive ? [gfm, archiveRefs] : [gfm]}
        components={{
          a: ({ href, children }) =>
            onArchive && href && /^#archive\/[A-Za-z0-9][A-Za-z0-9_-]{1,31}$/.test(href) ? (
              <button className="inline-reference" onClick={() => onArchive(href.slice(9))}>
                {children}
              </button>
            ) : /^https?:\/\//i.test(href ?? '') ? (
              <a href={href} target="_blank" rel="noopener noreferrer">
                {children}
              </a>
            ) : (
              <>{children}</>
            ),
          img: ({ alt }) => <>{alt}</>,
          table: ({ children }) => (
            <div className="scroll-table">
              <table>{children}</table>
            </div>
          ),
        }}
      >
        {text}
      </Markdown>
    </div>
  )
}
export function State({
  loading,
  error,
  retry,
  children,
}: {
  loading?: boolean
  error?: string
  retry?: () => void
  children?: Node
}) {
  if (loading)
    return (
      <div className="empty" role="status">
        <RotateCw className="spinner" />
        正在读取…
      </div>
    )
  if (error)
    return (
      <div className="empty" role="alert">
        {error}
        {retry && <Button onClick={retry}>重新加载</Button>}
      </div>
    )
  return <>{children}</>
}
export function Empty({ title = '这里还没有记录', children }: { title?: Node; children?: Node }) {
  return (
    <div className="empty">
      <Inbox />
      {title}
      {children}
    </div>
  )
}
let showNote: (message: string, error: boolean) => void = () => {}
export function notify(message: string, type?: 'success' | 'error') {
  showNote(message, type === 'error')
}
type Question = { title: string; message: string; resolve: (answer: boolean) => void }
let confirmNote: (q: Question) => void
export function ask(title: string, message: string): Promise<boolean> {
  return new Promise((resolve) => confirmNote({ title, message, resolve }))
}
export function Notices() {
  const [tip, setTip] = useState<{ message: string; error: boolean }>()
  const [question, setQuestion] = useState<Question>()
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    showNote = (message, error) => setTip({ message, error })
    confirmNote = setQuestion
  }, [])
  useEffect(() => {
    if (!tip) return
    ref.current?.showPopover?.()
    const id = setTimeout(() => setTip(undefined), tip.error ? 6500 : 2800)
    return () => clearTimeout(id)
  }, [tip])
  const finish = (ok: boolean) => {
    question?.resolve(ok)
    setQuestion(undefined)
  }
  return (
    <>
      {tip && (
        <div role="status" ref={ref} popover="manual" className={'toast' + (tip.error ? ' bad' : '')}>
          {tip.message}
        </div>
      )}
      {question && <Confirm question={question} finish={finish} />}
    </>
  )
}
function Confirm({ question, finish }: { question: Question; finish: (v: boolean) => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    ref.current?.showModal()
  }, [])
  return (
    <dialog className="confirm" ref={ref} onCancel={() => finish(false)}>
      <div className="stack">
        <h2>{question.title}</h2>
        <div className="muted">{question.message}</div>
        <div className="inline">
          <Button onClick={() => finish(false)}>取消</Button>
          <Button variant="primary" onClick={() => finish(true)}>
            确认
          </Button>
        </div>
      </div>
    </dialog>
  )
}

// A blank selection means all. Keep the query stable even if the user
// selects the same set in a different order.
export function toggleFilter(value: string, key: string) {
  if (!key) return ''
  const values = new Set(value ? value.split(',') : [])
  if (!values.delete(key)) values.add(key)
  return [...values].sort().join(',')
}
export function matchesFilter(filter: string, key: string) {
  return !filter || filter.split(',').includes(key)
}
export function FilterChips({
  options,
  value,
  onChange,
  label,
  disabled,
  single = false,
}: Options & { options: [string, string][]; label?: string; disabled?: boolean; single?: boolean }) {
  const all = options.find(([k]) => !k)
  const title = label || all?.[1].replace(/^全部/, '') || '筛选'
  const ordered = all && !single ? [all, ...options.filter(([k]) => k)] : options
  return (
    <div className="filter-chips" role="group" aria-label={title}>
      <span>{title}</span>
      <div>
        {ordered.map(([key, name]) => {
          const active = single || !key ? value === key : !!value && matchesFilter(value, key)
          return (
            <button
              key={key}
              type="button"
              aria-pressed={active}
              disabled={disabled}
              onClick={() => onChange(single ? key : toggleFilter(value, key))}
            >
              {!key && !single ? '全部' : name}
            </button>
          )
        })}
      </div>
    </div>
  )
}
