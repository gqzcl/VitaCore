import { useState } from 'react'
import { Search as SearchIcon, ArrowUpRight } from 'lucide-react'
import { mcp } from './api'
import {
  Button,
  Empty,
  go,
  Modal,
  Pager,
  Panel,
  Row,
  scopeName,
  scopes,
  Search,
  FilterChips,
  State,
  Tag,
  Toolbar,
  useLoad,
  useParam,
  when,
} from './ui'
import { preview } from './MemoriesData'

const domains: [string, string][] = [
  ['', '全部来源'],
  ['/memories', '记忆与经验'],
  ['/kb', '知识档案'],
  ['/models', '心智模型'],
  ['/sessions', '对话记录'],
]
const names: Record<string, string> = {
  episode: '记忆',
  impression: '印象',
  fact: '事实',
  event: '经历',
  lesson: '经验',
  rule: '行动规则',
  judgment: '判断依据',
  graveyard: '失败经验',
  kb: '知识档案',
  kb_entry: '档案日志',
  session_turn: '对话记录',
  mental_model: '心智模型',
}
type Hit = {
  path: string
  kind: string
  scope_domain: string
  record_ref: string
  snippet: string
  timestamp?: string
}
type Matches = { matches: Hit[]; total_matches: number; has_more?: boolean; truncated?: boolean }
const limit = 8
export function sourceOf(hit: Hit, q: string): [string, Record<string, string>] {
  const id = hit.record_ref
  switch (hit.kind) {
    case 'kb':
      return ['archives', { id }]
    case 'kb_entry':
      return ['archives', { id: hit.path.split('/').at(-1)!.slice(0, -3), entry: id }]
    case 'session_turn':
      return ['sessions', { id: decodeURIComponent(hit.path.slice('/sessions/'.length, -3)), match: q }]
    case 'mental_model':
      return ['growth', { tab: 'models', topic: id, scope: hit.scope_domain }]
    case 'event':
      return ['timeline', { id }]
    case 'rule':
    case 'judgment':
    case 'graveyard':
      return ['growth', { tab: 'rules', q }]
    case 'fact':
      return ['memories', { tab: 'edges', id }]
    default:
      return ['memories', { id }]
  }
}
export function excerpt(hit: Hit, q: string) {
  const text = preview(
    hit.snippet
      .replace(/^\[(user|assistant)\]\s*/, (_, role) => (role === 'user' ? '本人　' : '助手　'))
      .replace(/^\[[a-z_]+\]\s*/, '')
      .replace(/(?:^|\s)#{1,6}\s+/g, ' ')
      .replace(/\[\[([\w-]+)\]\]/g, '$1'),
  )
  const truncate = (str: string, limit: number, end = false) => {
    const chars = Array.from(str)
    if (chars.length <= limit) return str
    return end ? '…' + chars.slice(-limit).join('') : chars.slice(0, limit).join('') + '…'
  }
  const pos = text.toLowerCase().indexOf(q.toLowerCase())
  if (pos < 0) return truncate(text, 82)
  return (
    <>
      {truncate(text.slice(0, pos), 28, true)}
      <mark>{text.slice(pos, pos + q.length)}</mark>
      {truncate(text.slice(pos + q.length), 52)}
    </>
  )
}
export default function Originals({ close }: { close: () => void }) {
  const [q, search] = useParam('text')
  const [scope, setScope] = useParam('scope')
  const [requested, setDomain] = useParam('domain')
  const domain = domains
    .map(([key]) => key)
    .filter((key) => key && requested.split(',').includes(key))
    .join(',')
  const [pageText, setPage] = useParam('page', '1')
  const page = Math.max(1, Math.min(100000, parseInt(pageText) || 1))
  const [draft, edit] = useState(q)
  const tooLong = new TextEncoder().encode(draft.trim()).length > 256
  const list = useLoad(async () => {
    if (!q) return
    const paths = domain ? domain.split(',') : ['/']
    let skip = (page - 1) * limit
    const result: Matches = { matches: [], total_matches: 0 }
    // Sources do not overlap. Page through them in stable order, requesting
    // just their count once the current page has been filled.
    for (const path of paths) {
      const remaining = limit - result.matches.length
      const { grep } = await mcp<{ grep: Matches }>('memory_fs', {
        op: 'grep',
        pattern: q,
        path,
        limit: remaining || 1,
        offset: skip,
        ...(scope ? { scopes: scope.split(',') } : {}),
      })
      if (remaining) result.matches.push(...grep.matches)
      result.total_matches += grep.total_matches
      result.truncated ||= grep.truncated
      skip = Math.max(0, skip - grep.total_matches)
    }
    result.has_more = result.total_matches > page * limit
    return result
  }, [domain, q, scope, page])
  const start = () => {
    if (tooLong || !draft.trim()) return
    setPage('')
    if (q === draft.trim() && page === 1) list.reload()
    else search(draft.trim())
  }
  return (
    <Modal wide title="原文检索" onClose={close}>
      <Panel>
        <Toolbar>
          <Search placeholder="输入记得的原话" value={draft} onChange={edit} onSubmit={start} />
          <FilterChips
            label="检索来源"
            value={domain}
            options={domains}
            onChange={(d) => {
              setPage('')
              setDomain(d)
            }}
          />
          <FilterChips
            label="检索情境"
            value={scope}
            options={[['', '全部情境'], ...scopes]}
            onChange={(s) => {
              setPage('')
              setScope(s)
            }}
          />
          <Button variant="primary" onClick={start} disabled={!draft.trim() || tooLong || list.loading}>
            <SearchIcon />
            查找
          </Button>
        </Toolbar>
        {tooLong && <div className="danger-text">这段话太长，请缩短后再查找。</div>}
        {!q ? (
          <Empty title="记得一句话，想知道在哪里说过？">
            输入一段文字，可跨记忆、档案、心智模型和对话逐字查找。
          </Empty>
        ) : (
          <State {...list} retry={list.reload}>
            {list.data && (
              <>
                <p className="small muted">
                  “{q}” 的匹配片段{list.data.truncated ? '　只检索了部分内容，缩小范围可以查得更全。' : ''}
                </p>
                <div className="list">
                  {list.data.matches.map((hit) => (
                    <Row
                      key={hit.kind + hit.record_ref + hit.path}
                      title={excerpt(hit, q)}
                      meta={
                        <>
                          <Tag>{names[hit.kind] || '原文'}</Tag>
                          {scopeName(hit.scope_domain)}　{when(hit.timestamp)}
                        </>
                      }
                      onClick={() => go(...sourceOf(hit, q))}
                    />
                  ))}
                </div>
                {!list.data.matches.length && (
                  <Empty title="没有找到完整匹配的片段">
                    <Button onClick={() => go('memories', { tab: 'recall', q })}>
                      按意思回忆 <ArrowUpRight />
                    </Button>
                  </Empty>
                )}
                <Pager
                  page={page}
                  total={list.data.total_matches}
                  size={limit}
                  hasNext={!!list.data.has_more}
                  onChange={(v) => setPage(String(v))}
                />
              </>
            )}
          </State>
        )}
      </Panel>
    </Modal>
  )
}
