import { useId } from 'react'
import { type Episode } from './MemoriesData'
import { Tag, when } from './ui'

// Match internal/dream/gates.go. Pinning prevents archival but not fading.
export function projection(e: Episode, now = Date.now()) {
  const age = (now - Date.parse(e.last_accessed_at || '')) / 86400000
  const strength = Math.max(
    1,
    7 *
      (1 + 1.5 * Math.log1p(Math.max(0, e.recall_count)) + 2.5 * e.importance_score + e.arousal_score) *
      Math.pow(0.5, Math.max(0, e.contradiction_cnt)),
  )
  if (!Number.isFinite(age + strength) || age < 0) return
  return {
    age,
    strength,
    fade: -Math.log(0.25) * strength,
    archive: e.is_pinned ? null : -Math.log(0.08) * strength,
  }
}

export function Retention({ episode: e }: { episode: Episode }) {
  const gradient = useId()
  const forecast = projection(e)
  if (!forecast || !['verified', 'corroborated'].includes(e.trust_state)) return null
  const { age, strength, fade, archive } = forecast
  const archived = e.lifecycle_state === 'archived'
  const faded = e.lifecycle_state === 'deprioritised'
  const horizon = Math.ceil(Math.max(age * 1.14, (archive || fade) * 1.35))
  const x = (day: number) => 12 + (336 * day) / horizon
  const y = (day: number) => 10 + 76 * (1 - Math.exp(-day / strength))
  const path = Array.from({ length: 81 }, (_, i) => {
    const day = horizon * (i / 80) ** 2
    return (i ? 'L' : 'M') + x(day).toFixed(2) + ',' + y(day).toFixed(2)
  }).join(' ')
  const now = x(age),
    until = (d: number) => Math.ceil(d - age)
  const note = archived
    ? '已归档，仍可在记忆库中查阅。'
    : archive && age >= archive
      ? '已到建议归档的阶段。实际归档需要审核。'
      : age >= fade || faded
        ? e.is_pinned
          ? '已置顶，整理时仍可能降低回忆优先级，但不会因时间推移归档。'
          : '如果没有再次访问，约 ' + until(archive!) + ' 天后可能建议归档，届时需要审核。'
        : '如果没有再次访问，约 ' +
          until(fade) +
          ' 天后可能降低回忆优先级。' +
          (e.is_pinned ? '置顶可防止自动归档。' : '')
  return (
    <section className="retention">
      <div className="heading">
        <strong>记忆留存趋势</strong>
        <Tag tone={archived ? 'gray' : faded ? 'amber' : 'mint'}>
          {archived ? '已归档' : faded ? '已降低优先级' : '正常使用'}
        </Tag>
      </div>
      <svg viewBox="0 0 360 110" role="img" aria-label={'从上次访问起的预计留存变化。' + note}>
        <defs>
          <linearGradient id={gradient} x1="0" y1="0" x2="1" y2="0">
            <stop stopColor="var(--mint)" />
            <stop offset=".6" stopColor="var(--accent)" />
            <stop offset="1" stopColor="var(--rose)" />
          </linearGradient>
        </defs>
        <path d={path + ' V86 H12 Z'} fill={'url(#' + gradient + ')'} opacity=".09" />
        <path d={path} fill="none" stroke={'url(#' + gradient + ')'} strokeWidth="2.3" />
        <path d={'M' + now + ',8 V86'} stroke="var(--muted)" strokeDasharray="3 4" />
        <circle cx={now} cy={y(age)} r="5" fill="var(--accent)" stroke="var(--panel)" strokeWidth="2" />
        <text x={now + 8} y={Math.max(18, y(age) - 7)}>
          今天
        </text>
        <text x="12" y="104">
          上次访问
        </text>
        <text x="348" y="104" textAnchor="end">
          第 {horizon} 天
        </text>
      </svg>
      <p>{note}</p>
      <span className="small muted">上次访问于 {when(e.last_accessed_at)} · 曲线为估算</span>
    </section>
  )
}
