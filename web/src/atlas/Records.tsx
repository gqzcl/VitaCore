import Originals from './Originals'
import { useState } from 'react'
import {
  FileSearch,
  ArchiveX,
  CheckCircle2,
  Clock3,
  MessagesSquare,
  MoonStar,
  RefreshCw,
  Trash2,
} from 'lucide-react'
import { api, mcp } from './api'
import { preview, useWrite, type People } from './MemoriesData'
import {
  Button,
  Empty,
  Field,
  Modal,
  Page,
  Pager,
  Panel,
  Rich,
  Row,
  Search,
  FilterChips,
  State,
  Tabs,
  Tag,
  Toolbar,
  go,
  notify,
  scopeName,
  scopes,
  useDebounced,
  useLoad,
  useParam,
  when,
} from './ui'

type Results<T> = { items: T[]; has_more: boolean; total?: number }
type Session = {
  title: string
  latest: string
  scope_domain: string
  channel: string
  session_id: string
  turns: number
}
type Turn = {
  role: 'user' | 'assistant'
  body: string
  created_at: string
  scope_domain: string
  channel: string
}

function channel(source: string) {
  if (source.startsWith('qq')) return 'QQ'
  switch (source) {
    case 'codex':
      return 'Codex'
    case 'antigravity':
      return 'Antigravity'
    case 'mcp':
      return '助手对话'
    case 'openai':
      return 'OpenAI'
    case 'anthropic':
      return 'Claude'
    default:
      return '对话'
  }
}
export function Sessions() {
  const [id, open] = useParam('id')
  const [initial] = useParam('q')
  const [original, showOriginal] = useParam('original')
  const [, setMatch] = useParam('match')
  const [version, change] = useState(0)
  return (
    <Page
      title="对话记录"
      description="按最后一次交流时间排列。打开对话可以查找原话。"
      actions={
        <Button onClick={() => showOriginal('1')}>
          <FileSearch />
          原文检索
        </Button>
      }
    >
      {original && <Originals close={() => showOriginal('')} />}
      <SessionList key={initial} initial={initial} open={open} version={version} />
      {id && (
        <Reader
          key={id}
          id={id}
          close={() => {
            setMatch('')
            open('')
          }}
          refresh={() => change((v) => v + 1)}
        />
      )}
    </Page>
  )
}
function SessionList({
  initial,
  open,
  version,
}: {
  initial: string
  open: (id: string) => void
  version: number
}) {
  const [search, setSearch] = useState(initial)
  const [scope, setScope] = useState('')
  const [page, turn] = useState(1)
  const q = useDebounced(search.trim())
  const list = useLoad(
    () => api<Results<Session>>('/sessions?' + new URLSearchParams({ q, scope, page: String(page) })),
    [q, scope, page, version],
  )
  return (
    <Panel>
      <Toolbar>
        <Search
          placeholder="搜索对话中的文字"
          value={search}
          onChange={(v) => {
            turn(1)
            setSearch(v)
          }}
        />
        <FilterChips
          value={scope}
          onChange={(v) => {
            turn(1)
            setScope(v)
          }}
          options={[['', '全部情境'], ...scopes]}
        />
      </Toolbar>
      <State {...list} retry={list.reload}>
        <div className="list">
          {list.data?.items.map((s) => (
            <Row
              key={s.session_id}
              icon={<MessagesSquare />}
              title={<span className="clamp">{preview(s.title) || '对话'}</span>}
              meta={
                <>
                  <Tag>{scopeName(s.scope_domain)}</Tag>
                  {channel(s.channel)}　{s.turns} 条消息　{when(s.latest)}
                </>
              }
              onClick={() => open(s.session_id)}
            />
          ))}
        </div>
        {!list.data?.items.length && <Empty title="没有找到对话" />}
        <Pager page={page} onChange={turn} total={list.data?.total} hasNext={list.data?.has_more} />
      </State>
    </Panel>
  )
}
function Reader({ id, close, refresh }: { id: string; close: () => void; refresh: () => void }) {
  const [page, turn] = useState(1)
  const [match] = useParam('match')
  const [search, setSearch] = useState(match)
  const [forget, setForget] = useState(false)
  const [confirm, setConfirm] = useState('')
  const q = useDebounced(search.trim())
  const names = useLoad(() => api<People>('/participants'), [])
  const list = useLoad(
    () => api<Results<Turn>>('/sessions?' + new URLSearchParams({ id, q, page: String(page), size: '8' })),
    [id, q, page],
  )
  const { run, busy } = useWrite()
  const remove = () =>
    run(async () => {
      await mcp('memory_forget', { session_id: id, reason: '管理员在对话记录中选择永久遗忘' })
      close()
      refresh()
      notify('已遗忘这段对话及其衍生记忆')
    })
  return (
    <Modal
      wide
      title="对话原文"
      onClose={close}
      footer={
        <>
          {!q && !!list.data?.items.length && (
            <Button variant="danger" onClick={() => setForget(true)}>
              <Trash2 />
              遗忘整段对话
            </Button>
          )}
          <Button onClick={close}>关闭</Button>
        </>
      }
    >
      <Search
        value={search}
        placeholder="在本次对话中查找"
        onChange={(v) => {
          turn(1)
          setSearch(v)
        }}
      />
      <State {...list} retry={list.reload}>
        {list.data && !list.data.items.length && (
          <Empty title={q ? '对话中没有这段文字' : '原文不可用，可能已遗忘或不在可见范围内'} />
        )}
        {list.data && (page > 1 || list.data.has_more) && (
          <div className="heading">
            <span className="small muted">每页按对话顺序阅读，下一页更早。</span>
            <Pager
              page={page}
              onChange={turn}
              total={list.data.total}
              size={8}
              hasNext={list.data.has_more}
            />
          </div>
        )}
        {list.data?.items
          .slice()
          .reverse()
          .map((line, i) => (
            <Panel
              key={i}
              title={
                <span className="inline">
                  <Tag tone={line.role === 'user' ? 'blue' : 'violet'}>
                    {line.role === 'user' ? names.data?.owner || '本人' : names.data?.agent || '助手'}
                  </Tag>
                  <span className="small muted">
                    {channel(line.channel)}　{when(line.created_at)}
                  </span>
                </span>
              }
            >
              <Rich text={line.body} />
            </Panel>
          ))}
      </State>
      {forget && (
        <Modal
          title="永久遗忘对话"
          onClose={() => setForget(false)}
          footer={
            <>
              <Button onClick={() => setForget(false)}>取消</Button>
              <Button disabled={busy || confirm !== '永久遗忘'} variant="danger" onClick={remove}>
                永久遗忘
              </Button>
            </>
          }
        >
          <p>
            这将清除整段对话，取消相关任务，移除衍生记忆和心智模型，清理关联梦境，并阻止同一对话再次入库。此操作无法撤销。
          </p>
          <Field label="请输入「永久遗忘」确认">
            <input value={confirm} onChange={(e) => setConfirm(e.target.value)} />
          </Field>
        </Modal>
      )}
    </Modal>
  )
}

type Job = {
  created_at: string
  completed_at?: string
  status: string
  job_type: string
  attempt_count: number
  run_after: string
}
type Task = {
  submitted_at?: string
  created_at: string
  expires_at: string
  lease_until?: string
  turns: number
  dream?: string
}
type Blocked = { target_kind: string; scope_domain: string; created_at: string }
const states: [string, string][] = [
  ['pending', '等待处理'],
  ['leased', '处理中'],
  ['completed', '已完成'],
  ['failed', '处理失败'],
  ['dead_letter', '已停止重试'],
]
const targets: Record<string, string> = {
  episode: '记忆',
  fact: '事实',
  rule: '经验',
  rtbf_subject: '相关内容',
}
export function Activity() {
  const [tab, setTab] = useParam('tab', 'jobs')
  return (
    <Page title="运行记录" actions={<Button onClick={() => go('settings')}>系统设置</Button>}>
      <Tabs
        items={[
          ['jobs', '后台任务'],
          ['tasks', '梦境委托'],
          ['forgotten', '遗忘与拦截'],
        ]}
        value={tab}
        onChange={setTab}
      />
      <ActivityList key={tab} tab={tab} />
    </Page>
  )
}
function ActivityList({ tab }: { tab: string }) {
  const [page, turn] = useState(1)
  const [value, set] = useState('')
  const forgotten = tab === 'forgotten'
  const list = useLoad(
    () =>
      api<Results<Job | Task | Blocked>>(
        '/activity?' +
          new URLSearchParams({ kind: tab, page: String(page), [forgotten ? 'scope' : 'filter']: value }),
      ),
    [tab, page, value],
  )
  const now = new Date().valueOf()
  return (
    <Panel>
      <Toolbar>
        {tab === 'tasks' ? (
          <span className="muted">已提交的委托可打开关联梦境。</span>
        ) : (
          <FilterChips
            value={value}
            options={forgotten ? [['', '全部情境'], ...scopes] : [['', '全部状态'], ...states]}
            onChange={(v) => {
              set(v)
              turn(1)
            }}
          />
        )}
        <span className="grow" />
        <Button onClick={list.reload}>
          <RefreshCw />
          刷新
        </Button>
      </Toolbar>
      {forgotten && <p className="muted">这里仅显示防止重复写入的拦截记录，已遗忘的内容不会重新显示。</p>}
      <State {...list} retry={list.reload}>
        {!list.data?.items.length && <Empty />}
        <div className="list">
          {list.data?.items.map((item, i) => {
            if ('target_kind' in item)
              return (
                <Row
                  key={i}
                  icon={<ArchiveX />}
                  title={'已拦截' + (targets[item.target_kind] || '内容')}
                  meta={
                    <>
                      <Tag>{scopeName(item.scope_domain)}</Tag>
                      {when(item.created_at)}
                    </>
                  }
                />
              )
            if ('expires_at' in item) {
              const status = item.submitted_at
                ? '已提交'
                : Date.parse(item.expires_at) < now
                  ? '已过期'
                  : item.lease_until && Date.parse(item.lease_until) > now
                    ? '整理中'
                    : '等待领取'
              return (
                <Row
                  key={i}
                  icon={<MoonStar />}
                  title={item.turns + ' 条对话材料'}
                  meta={'创建于 ' + when(item.created_at)}
                  description={
                    item.submitted_at
                      ? '提交于 ' + when(item.submitted_at)
                      : '到期时间 ' + when(item.expires_at)
                  }
                  aside={<Tag>{status}</Tag>}
                  onClick={item.dream ? () => go('dreams', { id: item.dream! }) : undefined}
                />
              )
            }
            const ok = item.status === 'completed',
              failed = ['dead_letter', 'failed'].includes(item.status)
            return (
              <Row
                key={i}
                icon={ok ? <CheckCircle2 /> : item.job_type === 'dream_run' ? <MoonStar /> : <Clock3 />}
                title={
                  item.job_type === 'dream_run'
                    ? '整理梦境'
                    : item.job_type.startsWith('extract')
                      ? '从对话中提炼记忆'
                      : '整理记忆'
                }
                meta={
                  <>
                    {when(item.created_at)}
                    {item.attempt_count > 1 ? '　已尝试 ' + item.attempt_count + ' 次' : ''}
                  </>
                }
                description={
                  ok && item.completed_at
                    ? '完成于 ' + when(item.completed_at)
                    : item.status === 'pending' && Date.parse(item.run_after) > now
                      ? '计划于 ' + when(item.run_after) + ' 处理'
                      : undefined
                }
                aside={
                  <Tag tone={ok ? 'mint' : failed ? 'rose' : 'amber'}>
                    {states.find(([k]) => k === item.status)?.[1] || '等待更新'}
                  </Tag>
                }
              />
            )
          })}
        </div>
        <Pager page={page} onChange={turn} hasNext={list.data?.has_more} />
      </State>
    </Panel>
  )
}
