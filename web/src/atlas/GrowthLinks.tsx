import { useState } from 'react'
import { BookMarked, CheckCheck, History, Link2 } from 'lucide-react'
import { api } from './api'
import { choices, type Options } from './MemoriesData'
import {
  Button,
  FilterChips,
  Pager,
  Panel,
  Search,
  State,
  Tag,
  Toolbar,
  ask,
  go,
  notify,
  scopeName,
  useDebounced,
  useLoad,
} from './ui'
export const occasions: Options = [
  ['resume', '接续旧话题时'],
  ['decision', '准备给出建议时'],
  ['finish', '事情告一段落时'],
  ['correction', '收到纠正时'],
]
export const methods: Options = [
  ['check_context', '核对上次结论和这次的条件'],
  ['verify_result', '区分已尝试和已验证的结果'],
  ['seek_exception', '寻找可能改变判断的反例'],
  ['review_impression', '按当下表达复核对对方的印象'],
  ['find_thread', '检查上次未完成的事是否值得继续'],
]
export const habits = [
  {
    key: 'continuity',
    name: '接续旧事',
    icon: History,
    summary: '回到旧话题时，先沿时间线找到上次停下的位置。',
  },
  {
    key: 'evidence',
    name: '核对经验',
    icon: CheckCheck,
    summary: '复用经验前核对条件和实际结果，留意反例。',
  },
  { key: 'curation', name: '整理档案', icon: BookMarked, summary: '在合适的时机挑选一份档案复核。' },
]

const types = {
  model: '心智模型',
  rule: '经验规则',
  lesson: '实践经验',
  habit: '日常习惯',
  trial: '情境试用',
}
const tabs = { model: 'models', rule: 'rules', lesson: 'rules', habit: 'habits', trial: 'trials' }
type Kind = keyof typeof types
type Related = { kind: Kind; key: string; title: string; scope: string; linked: boolean; shared: boolean }
function label(r: Related) {
  if (r.kind === 'habit') return habits.find((h) => h.key === r.key)?.name || r.title
  if (r.kind === 'trial') {
    const [occasion, method] = r.title.split(':')
    return choices(occasions, occasion) + ' · ' + choices(methods, method)
  }
  return r.title
}
export function GrowthLinks({ kind, id }: { kind: Kind; id: string }) {
  const [browse, toggle] = useState(false),
    [query, search] = useState(''),
    [filter, setFilter] = useState(''),
    [page, setPage] = useState(1),
    [busy, wait] = useState(false)
  const q = useDebounced(query)
  const url = '/experience?view=growth&source=' + encodeURIComponent(kind + ':' + id)
  const args = new URLSearchParams({
    page: String(page),
    browse: browse ? '1' : '0',
    kind: browse ? filter : '',
    q: browse ? q : '',
  })
  const { data, reload, ...state } = useLoad(
    () => api<{ items: Related[]; more: boolean }>(url + '&' + args),
    [url, args.toString()],
  )
  function reset() {
    setPage(1)
    setFilter('')
    search('')
  }
  async function change(r: Related) {
    if (r.linked && !(await ask('解除关联？', '两边的原始内容和习惯设置都会保留。'))) return
    wait(true)
    try {
      await api(url, 'PUT', { target: r.kind + ':' + r.key, linked: !r.linked })
      notify(r.linked ? '已解除关联' : '已建立双向关联')
      reset()
      toggle(false)
      reload()
    } catch (e) {
      notify((e as Error).message, 'error')
      reload()
    } finally {
      wait(false)
    }
  }
  return (
    <Panel
      title="成长关联"
      actions={
        <Button
          onClick={() => {
            reset()
            toggle(!browse)
          }}
        >
          <Link2 />
          {browse ? '返回关联' : '添加关联'}
        </Button>
      }
    >
      {browse && (
        <Toolbar>
          <Search
            value={query}
            onChange={(v) => {
              search(v)
              setPage(1)
            }}
            placeholder="搜索模型或经验标题"
          />
          <FilterChips
            label="类型"
            single
            options={[['', '全部'], ...Object.entries(types).filter(([k]) => k !== kind)]}
            value={filter}
            onChange={(v) => {
              setFilter(v)
              setPage(1)
            }}
          />
        </Toolbar>
      )}
      <State {...state} retry={reload}>
        {data?.items.some((i) => i.shared && !i.linked) && (
          <p className="muted small">同源线索来自同一情境下的共同会话，确认后才会保存为关联。</p>
        )}
        {data && !data.items.length && (
          <p className="muted">
            {browse ? '没有匹配的条目。' : '暂无关联。可以连接相关认识、做法与习惯，关联不会自动启用提醒。'}
          </p>
        )}
        {data?.items.map((r) => (
          <div className="heading" key={r.kind + r.key}>
            <div className="stack" style={{ flex: '1 1 180px', gap: 5 }}>
              <div className="inline small muted">
                <Tag>{types[r.kind]}</Tag>
                {r.scope && scopeName(r.scope)}
                {r.linked ? <Tag tone="mint">已关联</Tag> : r.shared && <Tag tone="amber">同源线索</Tag>}
              </div>
              <button
                style={{ textAlign: 'left', color: 'var(--accent)', overflowWrap: 'anywhere' }}
                onClick={() => go('growth', { tab: tabs[r.kind], id: r.key })}
              >
                {label(r)}
              </button>
            </div>
            <Button disabled={busy} onClick={() => change(r)}>
              {r.linked ? '解除关联' : r.shared ? '确认关联' : '关联'}
            </Button>
          </div>
        ))}
        {(page > 1 || data?.more) && <Pager page={page} hasNext={!!data?.more} onChange={setPage} />}
      </State>
    </Panel>
  )
}
