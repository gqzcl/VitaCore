import { useState } from 'react'
import { ArrowUpRight, ChevronLeft, ChevronRight, Orbit, X } from 'lucide-react'
import { api } from './api'
import { preview, type Snapshot } from './MemoriesData'
import { go, scopeName, scopes, State, useLoad, when } from './ui'

// Fixed stops keep touch targets separated at narrow widths.
const stops = [
  [12, 59],
  [24, 34],
  [39, 48],
  [50, 20],
  [66, 32],
  [88, 20],
  [82, 53],
  [64, 63],
  [49, 82],
  [30, 73],
]
const colors: Record<string, string> = {
  work: '#bfabff',
  personal_life: '#ffa6c9',
  project: '#87cfff',
  knowledge: '#ffcc7a',
  general: '#74efd7',
}
export default function StarMap({ close, revision }: { close: () => void; revision: number }) {
  const [scope, filter] = useState('')
  const [page, turn] = useState(1)
  const [index, select] = useState(0)
  const list = useLoad(
    () =>
      api<Snapshot>(
        '/memories?' +
          new URLSearchParams({
            view: 'episodes',
            limit: String(stops.length),
            scope,
            offset: String((page - 1) * stops.length),
          }),
      ),
    [scope, page, revision],
  )
  const rows = list.data?.episodes || []
  const current = rows[index] || rows[0]
  const move = (p: number) => {
    select(0)
    turn(p)
  }
  return (
    <section className="constellation">
      <div className="heading">
        <h2 className="inline">
          <Orbit size={20} />
          记忆星图
        </h2>
        <button onClick={close} className="inline">
          <X size={16} />
          收起
        </button>
      </div>
      <div className="inline legend-picker">
        {[['', '全部'], ...scopes].map(([key, title]) => (
          <button
            key={key}
            aria-pressed={scope === key}
            onClick={() => {
              filter(key)
              move(1)
            }}
          >
            {key && <i style={{ background: colors[key] }} />}
            {title}
          </button>
        ))}
      </div>
      <State {...list} retry={list.reload}>
        {current ? (
          <div className="starlight">
            <div className="sky-field" aria-label="按收录时间从新到旧排列">
              <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
                <polyline
                  points={stops
                    .slice(0, rows.length)
                    .map((p) => p.join(','))
                    .join(' ')}
                  fill="none"
                  stroke="#cbc2ff90"
                  strokeWidth="1"
                  vectorEffect="non-scaling-stroke"
                />
              </svg>
              {rows.map((row, i) => (
                <button
                  key={row.episode_id}
                  style={{
                    left: stops[i][0] + '%',
                    top: stops[i][1] + '%',
                    color: colors[row.scope_domain] || '#fff',
                  }}
                  aria-label={scopeName(row.scope_domain) + '，' + preview(row.summary_text).slice(0, 48)}
                  aria-pressed={row === current}
                  onClick={() => select(i)}
                  onFocus={() => select(i)}
                  title={when(row.created_at)}
                >
                  <i />
                </button>
              ))}
            </div>
            <div className="sky-caption">
              <span style={{ color: colors[current.scope_domain] }}>
                {scopeName(current.scope_domain)}　{when(current.created_at)}
              </span>
              <button className="star-read" onClick={() => go('memories', { id: current.episode_id })}>
                <span>{preview(current.summary_text)}</span>
                <strong>
                  阅读记忆 <ArrowUpRight size={16} />
                </strong>
              </button>
            </div>
          </div>
        ) : (
          <p>这个情境下还没有记忆。</p>
        )}
        <div className="sky-foot">
          <span>每颗星代表一条记忆，沿线由新到旧</span>
          <div className="inline">
            <button aria-label="星图上一页" disabled={page === 1} onClick={() => move(page - 1)}>
              <ChevronLeft size={18} />
            </button>
            第 {page} 页
            <button aria-label="星图下一页" disabled={!list.data?.has_more} onClick={() => move(page + 1)}>
              <ChevronRight size={18} />
            </button>
          </div>
        </div>
      </State>
    </section>
  )
}
