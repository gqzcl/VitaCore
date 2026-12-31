import { useEffect, useState } from 'react'
import { Bot, ChevronRight } from 'lucide-react'
import { api, RequestError } from './api'
import { Button, Pager, when } from './ui'

type Counts = { accepted: number; rejected: number }
type Outcome = Counts & { id: string; started_at: string; issue?: string }
type Report = Counts & {
  running: boolean
  total: number
  completed: number
  skipped: number
  started_at: string
  results: Outcome[] | null
}
const endpoint = '/dreams/review-all'

export function reviewError(error: unknown, fallback: string) {
  if (error instanceof RequestError) {
    if (error.status === 404) return '当前入口找不到审核服务，请检查管理台版本和远程访问配置。'
    if (error.status === 401 || error.status === 403) return '无法验证管理权限，请刷新页面重新登录。'
  }
  return fallback
}

export function outcomeText(row: Counts & { issue?: string }) {
  if (row.issue) return row.issue
  if (!row.accepted && !row.rejected) return '空批次已结束'
  return '采纳 ' + row.accepted + ' 项 · 驳回 ' + row.rejected + ' 项'
}

export default function CodexReview({
  open,
  refresh,
  empty,
}: {
  open: (id: string) => void
  refresh: () => void
  empty: boolean
}) {
  const [report, setReport] = useState<Report>()
  const [page, turn] = useState(1)
  const [starting, start] = useState(false)
  const [error, fail] = useState('')
  useEffect(() => {
    let active = true
    let timer: number | undefined
    if (starting || error) return
    async function poll() {
      try {
        const next = await api<Report>(endpoint + '?page=' + page)
        if (!active) return
        setReport(next)
        if (next.running) timer = window.setTimeout(poll, 2200)
      } catch (e) {
        if (active) fail(reviewError(e, '未能读取审核进度，请刷新进度。'))
      }
    }
    void poll()
    return () => {
      active = false
      window.clearTimeout(timer)
    }
  }, [page, starting, error])

  useEffect(() => {
    if (report?.completed) {
      refresh()
      window.dispatchEvent(new Event('vitachange'))
    }
  }, [report?.started_at, report?.completed, refresh])

  async function run() {
    if (starting || report?.running) return
    start(true)
    turn(1)
    fail('')
    try {
      const result = await api<Report>(endpoint, 'POST', { reviewer: 'codex' })
      setReport(result)
      if (!result.total) refresh()
    } catch (e) {
      fail(reviewError(e, '启动结果未确认，请刷新进度。'))
    } finally {
      start(false)
    }
  }
  const active = starting || report?.running
  return (
    <div className="auto-dream">
      <div className="heading">
        <div>
          <h2 className="inline">
            <Bot size={19} />
            Codex 自动审核
          </h2>
          <p className="small muted">
            Codex 会核对相关对话、记忆和心智模型，自动采纳或驳回全部待审提案。包含所有页，不受搜索条件影响。
          </p>
        </div>
        <Button variant="primary" disabled={!!active || !report || !!error || empty} onClick={run}>
          {active ? '审核中…' : '一键全部审核'}
        </Button>
      </div>
      {error && (
        <div role="alert" className="inline">
          {error}
          <Button onClick={() => fail('')}>刷新进度</Button>
        </div>
      )}
      {report && report.total > 0 && (
        <>
          <div className="auto-dream-status" role="status">
            <span>
              {report.running ? '正在审核' : '上次审核'} · {report.completed} / {report.total} 批
            </span>
            <span>
              采纳 {report.accepted} 项　驳回 {report.rejected} 项
            </span>
            {!!report.skipped && <span className="auto-skipped">{report.skipped} 批未提交</span>}
          </div>
          {report.running && <progress aria-label="批次进度" value={report.completed} max={report.total} />}
          {report.completed > 0 && (
            <details>
              <summary>批次结果 · {when(report.started_at)}</summary>
              {report.results?.map((item) => (
                <button key={item.id} onClick={() => open(item.id)}>
                  <span>{when(item.started_at)}</span>
                  <span className={item.issue ? 'auto-skipped' : ''}>{outcomeText(item)}</span>
                  <ChevronRight size={15} />
                </button>
              ))}
              {report.completed > 6 && (
                <Pager total={report.completed} size={6} page={page} onChange={turn} />
              )}
            </details>
          )}
        </>
      )}
    </div>
  )
}
