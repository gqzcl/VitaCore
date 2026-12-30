import { useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Empty, Pager, notify } from './ui'

export function useSave() {
  const lock = useRef(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function save(task: () => Promise<string>) {
    if (lock.current) return
    lock.current = true
    setBusy(true)
    setError('')
    try {
      const message = await task()
      if (message) notify(message)
    } catch (e) {
      setError(e instanceof Error ? e.message : '操作失败，请重试')
    } finally {
      setBusy(false)
      lock.current = false
    }
  }
  return {
    busy,
    save,
    error: error ? (
      <div className="danger-text" role="alert">
        {error}
      </div>
    ) : null,
  }
}

export function Paged<T>({
  items,
  children,
  size = 8,
  empty,
}: {
  items: T[]
  children: (item: T, index: number) => ReactNode
  size?: number
  empty?: string
}) {
  const [page, setPage] = useState(1)
  if (!items.length) return <Empty title={empty || '没有符合条件的内容'} />
  const current = Math.min(page, Math.ceil(items.length / size))
  const start = (current - 1) * size
  return (
    <>
      <div className="list">{items.slice(start, start + size).map((item, i) => children(item, i + start))}</div>
      {items.length > size && <Pager page={current} onChange={setPage} total={items.length} size={size} />}
    </>
  )
}

export function Toggle({
  label,
  hint,
  value,
  onChange,
  disabled = false,
}: {
  label: string
  hint?: string
  value: boolean
  onChange: (value: boolean) => void
  disabled?: boolean
}) {
  return (
    <label className="id-toggle">
      <span>
        {label}
        {hint && <span className="muted small">{hint}</span>}
      </span>
      <input
        type="checkbox"
        role="switch"
        checked={value}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
    </label>
  )
}

export function match(query: string, ...terms: (string | undefined)[]) {
  return terms.join(' ').toLowerCase().includes(query.toLowerCase().trim())
}
