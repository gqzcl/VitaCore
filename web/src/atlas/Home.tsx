import { lazy, Suspense, useEffect, useState } from 'react'
import {
  ListChecks as CheckList,
  ArrowUpRight,
  Orbit,
  BookOpenText,
  Brain,
  BriefcaseBusiness,
  CalendarDays,
  ChevronRight,
  CircleDot,
  Clock3,
  FolderKanban,
  Heart,
  Layers,
  MessageCircle,
  MoonStar,
  Plus,
  Pause,
  Play,
  Sparkles,
} from 'lucide-react'
import { api } from './api'
import { Button, Empty, go, Modal, scopeName, State, Tabs, useParam, useLoad, when } from './ui'
import { preview, type Snapshot } from './MemoriesData'
import Galaxy from './Galaxy'
import StarMap from './StarMap'
const Brief = lazy(() => import('./Practice').then((m) => ({ default: m.Brief })))
const Explore = lazy(() => import('./MemoriesExplore').then((m) => ({ default: m.Explore })))
const stats = [
  ['memories', '记忆总量', Brain, 'accent'],
  ['archives', '知识档案', BookOpenText, 'blue'],
  ['sessions', '对话记录', MessageCircle, 'mint'],
  ['dreams', '梦境次数', MoonStar, 'rose'],
] as const
type Metric = {
  kind: string
  total: number
  days?: Record<number, number>
  distribution?: Record<string, number>
}
const palettes: Record<string, string> = {
  work: 'accent',
  personal_life: 'rose',
  project: 'blue',
  general: 'mint',
  knowledge: 'amber',
}
const icons: Record<string, typeof Brain> = {
  general: Layers,
  work: BriefcaseBusiness,
  project: FolderKanban,
  personal_life: Heart,
  knowledge: BookOpenText,
}
function color(key: string) {
  return 'var(--' + (palettes[key] || 'muted') + ')'
}
function Sparkline({ metric, id }: { metric?: Metric; id: string }) {
  const values = Array.from({ length: 14 }, (_, i) => metric?.days?.[i] || 0)
  const max = Math.max(1, ...values)
  const [highlight, point] = useState<number>()
  const pts = values.map((v, i) => [i * 8, 35 - (30 * v) / max])
  const path = pts.reduce(
    (d, [x, y], i) =>
      i ? d + ' C' + (x - 4) + ' ' + pts[i - 1][1] + ' ' + (x - 4) + ' ' + y + ' ' + x + ' ' + y : 'M0 ' + y,
    '',
  )
  const stamp = new Date()
  stamp.setDate(stamp.getDate() + (highlight ?? 13) - 13)
  return (
    <span className="spark">
      {highlight !== undefined && (
        <span className="spark-tip">
          {stamp.getMonth() + 1}月{stamp.getDate()}日　新增 {values[highlight]}
        </span>
      )}
      <svg
        viewBox="0 0 104 44"
        aria-hidden="true"
        onMouseMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect()
          point(Math.min(13, Math.max(0, Math.round(((e.clientX - r.left) * 13) / r.width))))
        }}
        onMouseLeave={() => point(undefined)}
      >
        <defs>
          <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
            <stop stopColor="currentColor" stopOpacity=".32" />
            <stop offset="1" stopColor="currentColor" stopOpacity="0" />
          </linearGradient>
        </defs>
        <path d={path + ' L104 44 H0 Z'} fill={'url(#' + id + ')'} />
        <path d={path} fill="none" stroke="currentColor" strokeLinecap="round" strokeWidth="1.9" />
        {highlight !== undefined && (
          <circle cx={pts[highlight][0]} cy={pts[highlight][1]} r={3} fill="currentColor" />
        )}
      </svg>
    </span>
  )
}
function Distribution({ metric }: { metric?: Metric }) {
  const list = Object.entries(metric?.distribution || {}).sort((a, b) => b[1] - a[1])
  const total = metric?.total || 0
  return (
    <section className="panel breakdown">
      <div className="heading">
        <h2>记忆分布</h2>
        <span className="small muted">{total.toLocaleString()} 条</span>
      </div>
      {!total ? (
        <Empty title="还没有记忆" />
      ) : (
        <div className="spectrum">
          {list.map(([key, n]) => {
            const Icon = icons[key] || CircleDot
            const percent = (n * 100) / total
            return (
              <button key={key} style={{ color: color(key) }} onClick={() => go('memories', { scope: key })}>
                <Icon size={16} />
                <span>{scopeName(key)}</span>
                <i>
                  <i style={{ width: percent + '%' }} />
                </i>
                <b>{n.toLocaleString()}</b>
                <small>{percent < 0.1 && n ? '＜0.1' : Number(percent.toFixed(1))}%</small>
              </button>
            )
          })}
        </div>
      )}
    </section>
  )
}
function relative(time: string, now: Date) {
  const m = Math.floor((now.valueOf() - Date.parse(time)) / 60000)
  if (m < 1) return '刚刚'
  if (m < 60) return m + ' 分钟前'
  if (m < 1440) return Math.floor(m / 60) + ' 小时前'
  if (m < 10080) return Math.floor(m / 1440) + ' 天前'
  return new Date(time).toLocaleDateString('zh-CN', { month: 'short', day: 'numeric' })
}
export default function Home({
  agent,
  owner,
  count,
  write,
  revision,
}: {
  agent: string
  owner: string
  count?: number
  write: () => void
  revision: number
}) {
  const [tab, setTab] = useParam('tab', 'briefing')
  const [paused, pause] = useState(false)
  const [sky, showSky] = useState(false)
  const [recall, query] = useState(false)
  const [now, clock] = useState(() => new Date())
  const day = now.toDateString()
  const [filter, set] = useState('')
  const summary = useLoad(
    () => api<{ items: Metric[] }>('/overview?minutes=' + -now.getTimezoneOffset()),
    [day, revision],
  )
  const recent = useLoad(
    () =>
      tab === 'recent'
        ? api<Snapshot>('/memories?view=episodes&limit=5&scope=' + encodeURIComponent(filter))
        : Promise.resolve(undefined),
    [filter, day, revision, tab],
  )
  useEffect(() => {
    const t = setInterval(() => clock(new Date()), 60000)
    return () => clearInterval(t)
  }, [])
  const memory = summary.data?.items.find((m) => m.kind === 'memories')
  const h = now.getHours()
  const hello =
    h < 5 ? '夜深了' : h < 9 ? '早上好' : h < 12 ? '上午好' : h < 14 ? '中午好' : h < 18 ? '下午好' : '晚上好'
  const animation = (
    <button
      className="motion-toggle"
      aria-label={paused ? '播放星空' : '暂停星空'}
      onClick={() => pause(!paused)}
    >
      {paused ? <Play size={14} /> : <Pause size={14} />}
    </button>
  )
  return (
    <div className="home stack">
      {recall && (
        <Modal wide title="回忆查询" onClose={() => query(false)}>
          <Suspense fallback={<State loading />}>
            <Explore initial="" />
          </Suspense>
        </Modal>
      )}
      {sky ? (
        <StarMap paused={paused} animation={animation} revision={revision} close={() => showSky(false)} />
      ) : (
        <section className="sky">
          <Galaxy paused={paused} />
          {animation}
          <button className="sky-toggle" onClick={() => showSky(true)}>
            <Orbit size={17} />
            记忆星图
          </button>
          <span className="sky-date">
            <CalendarDays />
            {now.toLocaleDateString('zh-CN', { year: 'numeric', month: 'long', day: 'numeric' })}
            <span>{now.toLocaleDateString('zh-CN', { weekday: 'long' })}</span>
          </span>
          <h1>
            {hello}，{owner}
            <Sparkles />
          </h1>
          <p>
            {summary.data ? '今天新增了 ' + (memory?.days?.[13] || 0) + ' 条记忆。' : ''}
            {count === undefined ? (
              ''
            ) : count ? (
              <button onClick={() => go('review')}>
                有 <b>{count}</b> 项内容等你审核。
              </button>
            ) : (
              '待审内容已全部处理。'
            )}
          </p>
          <div className="inline">
            <Button variant="primary" onClick={write}>
              <Plus />
              写入记忆
            </Button>
            <Button onClick={() => query(true)}>
              <Brain />
              回忆查询
            </Button>
          </div>
        </section>
      )}
      <State error={summary.error} retry={summary.reload}>
        <div className="metrics">
          {stats.map(([key, name, Icon, tone]) => {
            const m = summary.data?.items.find((it) => it.kind === key)
            return (
              <button
                key={key}
                className="panel metric"
                style={{ color: 'var(--' + tone + ')' }}
                onClick={() => go(key)}
                aria-label={name + ' ' + (m?.total ?? 0) + '，近十四天每日新增量趋势'}
              >
                <span className="metric-label">
                  <Icon />
                  {name}
                </span>
                <ArrowUpRight className="metric-more" />
                <b>{summary.loading ? '—' : (m?.total || 0).toLocaleString()}</b>
                <Sparkline metric={m} id={key} />
              </button>
            )
          })}
        </div>
      </State>
      <div className="daily">
        <div className="stack">
          <Tabs
            value={tab}
            onChange={setTab}
            items={[
              ['briefing', '记忆简报'],
              ['recent', '最近写入'],
            ]}
          />
          {tab === 'recent' ? (
            <section className="panel fresh">
              <div className="heading">
                <h2>最近记忆</h2>
                <button onClick={() => go('memories', { scope: filter })}>
                  查看全部
                  <ChevronRight />
                </button>
              </div>
              <div className="filters">
                {[
                  ['', '全部'],
                  ['work', '工作'],
                  ['project', '项目'],
                  ['personal_life', '生活'],
                  ['general', '通用'],
                  ['knowledge', '知识'],
                ].map(([v, label]) => (
                  <button key={v} aria-pressed={filter === v} onClick={() => set(v)}>
                    {label}
                  </button>
                ))}
              </div>
              <State {...recent} retry={recent.reload}>
                {recent.data?.episodes.length ? (
                  <div className="list">
                    {recent.data.episodes.map((e) => {
                      const scope = e.scope_domain,
                        Icon = icons[scope] || CircleDot
                      return (
                        <button
                          className="recent"
                          key={e.episode_id}
                          onClick={() => go('memories', { id: e.episode_id })}
                        >
                          <span className="chip" style={{ color: color(scope) }}>
                            <Icon />
                          </span>
                          <span className="clamp">{preview(e.summary_text)}</span>
                          <time title={when(e.created_at)}>{relative(e.created_at, now)}</time>
                        </button>
                      )
                    })}
                  </div>
                ) : (
                  <Empty title="这个情境下还没有记忆" />
                )}
              </State>
            </section>
          ) : (
            <Suspense fallback={<State loading />}>
              <Brief revision={revision} owner={owner} agent={agent} />
            </Suspense>
          )}
        </div>
        <div className="stack side-info">
          <State loading={summary.loading} error={summary.error}>
            <Distribution metric={memory} />
          </State>
          <section className="panel jump">
            <h2>快捷入口</h2>
            <div>
              {(
                [
                  ['timeline', '时间线', Clock3],
                  ['growth', '认知与成长', Layers],
                  ['review', '待我审核', CheckList],
                ] as const
              ).map(([id, title, Icon]) => (
                <button key={id} onClick={() => go(id)}>
                  <Icon />
                  {title}
                </button>
              ))}
            </div>
          </section>
        </div>
      </div>
    </div>
  )
}
