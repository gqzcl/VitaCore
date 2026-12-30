import { useRef, useState } from 'react'
import { api } from './api'
import { notify, scopeName } from './ui'

export const pageSize = 10
export type Options = [string, string][]
export const channels: Options = [
  ['explicit', '可引用'],
  ['subconscious', '仅静默参考'],
]
export const policies: Options = [
  ['explicit_ask_only', '问起时再提'],
  ['proactive_ok', '可主动提起'],
  ['implicit_only', '只影响表达'],
  ['never_cross_domain', '仅限当前情境'],
]
export const predicates: Options = [
  ['lives_in', '常住地'],
  ['works_at', '任职单位'],
  ['primary_lang', '主力开发语言'],
  ['prefers_editor', '首选编辑器'],
  ['uses_tech', '使用的技术'],
  ['works_on', '参与的项目'],
  ['knows_person', '认识的人'],
  ['prefers_style', '偏好'],
  ['dislikes', '不喜欢的事物'],
  ['decided_on', '决定'],
]
export const sources: Options = [
  ['user_explicit', '本人明确说明'],
  ['user_implicit', '从对话中提取'],
  ['assistant_derived', '由助手归纳'],
  ['external_tool_untrusted', '外部工具提供'],
  ['system_runtime', '系统运行记录'],
]
export const kinds: Options = [
  ['memory', '记忆'],
  ['episode', '记忆'],
  ['event', '经历'],
  ['lesson', '经验'],
  ['fact', '事实'],
  ['impression', '印象'],
  ['rule', '规则'],
  ['shared_experience', '共同经历'],
  ['mental_model', '心智模型'],
  ['graveyard', '失败经验'],
]
export const trustStates: Options = [
  ['verified', '已确认'],
  ['corroborated', '已印证'],
  ['candidate', '待审核'],
  ['quarantined', '已隔离'],
]
export const choices = (options: Options, key: string, fallback = '') =>
  options.find((o) => o[0] === key)?.[1] || fallback
export const visibleSource = (key: string) => choices(sources, key, '其他来源')

export type People = {
  owner: string
  agent: string
  people: { id: string; name: string; context: string; scope: string }[]
}
type Stored = {
  source_session_id: string
  scope_domain: string
  source_trust_tier: string
  disclosure_channel: string
  mention_policy: string
  trust_state: string
}
export type Episode = Stored & {
  episode_id: string
  summary_text: string
  summary_template?: string
  thematic_scope: string
  created_at: string
  occurred_at: string
  is_pinned: boolean
  importance_score: number
  arousal_score: number
  last_accessed_at: string
  recall_count: number
  contradiction_cnt: number
  lifecycle_state: string
}
export type Fact = Stored & {
  edge_id: string
  fact_sentence: string
  src_name: string
  predicate: string
  dst_name?: string
  dst_entity_id?: string
  literal_value?: string
  is_exclusive: boolean
  valid_from: string
  valid_to?: string
  system_from: string
  source_quotes?: string[]
  conflicting_edges?: Fact[]
  conflict_flag: boolean
  superseded?: boolean
}
export type RecordItem = Episode | Fact
export type Proposal = {
  proposal_id: string
  target_table: string
  target_id?: string
  scope_domain: string
  source_trust_tier: string
  status: string
  reason: string
  created_at: string
  decided_at?: string
  proposed_change: unknown
}
export type Snapshot = {
  counts: {
    episodes_total: number
    edges_total: number
    pending_episodes: number
    pending_edges: number
    pending_proposals: number
  }
  episodes: Episode[]
  edges: Fact[]
  candidate_facts: Fact[]
  edit_proposals: Proposal[]
  routing?: {
    job_id: string
    kind: string
    is_event?: boolean
    scope_domain: string
    created_at: string
    reason: string
    method: string
    episode_id?: string
    preview?: string
  }[]
  has_more: boolean
}

export const factValue = (fact: Fact) => fact.dst_name || fact.literal_value || ''
export const factSubject = (fact: Fact) => fact.src_name + '的' + choices(predicates, fact.predicate, '关联')
export const content = (row: RecordItem) => ('episode_id' in row ? row.summary_text : row.fact_sentence)
export function detail(id: string): Promise<RecordItem | undefined> {
  return api<Snapshot>('/memories?view=detail&id=' + encodeURIComponent(id)).then(
    (data) => data.candidate_facts[0] || data.edges[0] || data.episodes[0],
  )
}

// Match the fields actually applied by AdminReviewEditProposal, including their precedence.
export function changeText(proposal: Proposal) {
  const change = proposal.proposed_change
  const field = (...keys: string[]) => {
    if (!change || typeof change !== 'object') return ''
    for (const key of keys) {
      const value = (change as Record<string, unknown>)[key]
      if (typeof value === 'string' && value.trim()) return value.trim()
    }
    return ''
  }
  const model = proposal.target_table === 'mental_models'
  const target =
    proposal.target_table === 'memory_episodes'
      ? '记忆'
      : proposal.target_table === 'kg_edges'
        ? '事实'
        : model
          ? '心智模型'
          : '其他'
  const body = model ? field('markdown_content') : field('summary_text', 'summary', 'fact_sentence', 'content')
  const applies = model
    ? proposal.reason === 'evidence-backed reflection' && !proposal.target_id && !!field('topic')
    : !!proposal.target_id && target !== '其他'
  return {
    target,
    body,
    applies: !!body && applies,
    value: target === '事实' ? field('object_value') : '',
    reason: proposal.reason === 'evidence-backed reflection' ? '根据多次经历和事实归纳' : proposal.reason,
  }
}

export function renderNames(text: string, scope: string, names?: People) {
  return text.replace(/\{\{(owner|agent|person·[0-9a-f-]{36})\}\}/g, (_, key: string) => {
    if (key === 'owner') return names?.owner || '本人'
    if (key === 'agent') return names?.agent || '助手'
    const p = names?.people?.find((person) => person.id === key.slice(7) && person.scope === scope)
    return p ? p.name + (p.context ? '（' + p.context + '）' : '') : '未确认人物'
  })
}

// Keep bindings in untouched portions of a sentence. Never substitute arbitrary
// names or guess which person a freshly typed mention represents.
export function editedTemplate(episode: Episode, next: string, names?: People) {
  const { summary_text: prev, summary_template: template, scope_domain: scope } = episode
  if (!template || renderNames(template, scope, names) !== prev) return next
  if (next === prev) return template
  let left = 0,
    right = 0
  while (left < Math.min(prev.length, next.length) && prev[left] === next[left]) left++
  while (right < Math.min(prev.length, next.length) - left && prev.at(-1 - right) === next.at(-1 - right))
    right++
  let offset = 0,
    result = '',
    last = 0
  for (const match of template.matchAll(/\{\{(?:owner|agent|person·[0-9a-f-]{36})\}\}/g)) {
    const label = renderNames(match[0], scope, names)
    const at = match.index - offset
    offset += match[0].length - label.length
    const pos = at + (at >= prev.length - right ? next.length - prev.length : 0)
    if (at + label.length <= left || at >= prev.length - right) {
      result += next.slice(last, pos) + match[0]
      last = pos + label.length
    }
  }
  return result + next.slice(last)
}

export function reflectionText(markdown: string) {
  return markdown
    .replace(
      /^(- \[\d+\] )(\w+) · (\w+) · /gm,
      (_, ref: string, scope: string, source: string) =>
        ref + scopeName(scope) + ' · ' + visibleSource(source) + ' · ',
    )
    .replace(
      /\[(发生于|有效期) ([^\]]+)\]/g,
      (_, label: string, dates: string) =>
        label +
        ' ' +
        dates.replace(/\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[-+]\d\d:\d\d)/g, (date) =>
          new Date(date).toLocaleString('zh-CN'),
        ) +
        ' ',
    )
}

export function preview(value: string) {
  return value
    .replace(/!\[([^\]]*)\]\([^)]+\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/^\s{0,3}(?:#+|>|[-*+])\s+/gm, '')
    .replace(/\*\*|~~|__|[\x60]/g, '')
    .replace(/\s+/g, ' ')
    .trim()
}
export function useWrite() {
  const locked = useRef(false)
  const [busy, setBusy] = useState(false)
  const run = async (task: () => Promise<void>) => {
    if (locked.current) return
    locked.current = true
    setBusy(true)
    try {
      await task()
    } catch (err) {
      notify(err instanceof Error ? err.message : '操作未完成，请重试。', 'error')
    } finally {
      locked.current = false
      setBusy(false)
    }
  }
  return { busy, run }
}
export function localDate(value?: string) {
  if (!value) return ''
  const date = new Date(value)
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
export function asInstant(value: string, previous?: string) {
  if (!value) return undefined
  if (previous && localDate(previous) === value) return previous
  return new Date(value).toISOString()
}
