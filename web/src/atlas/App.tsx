import { Component, lazy, Suspense, useEffect, useRef, useState, type ReactNode } from 'react'
import {
  Activity,
  Bookmark,
  GitFork,
  ArrowRight,
  Bell,
  BookOpenText,
  Brain,
  Cat,
  CheckCheck,
  ChevronDown,
  ChevronRight,
  Clock3,
  Fingerprint,
  KeyRound,
  LayoutGrid,
  LogOut,
  Menu,
  PenLine,
  MessageSquareText,
  Moon,
  MoonStar,
  PanelLeft,
  Search,
  Settings2,
  Sparkles,
  Sun,
  UsersRound,
  X,
} from 'lucide-react'
import { accessOwner, api, credentials, local, mcp, RequestError, savedKey } from './api'
import {
  Button,
  Empty,
  go,
  Modal,
  Notices,
  Page,
  Panel,
  Row,
  scopeName,
  State,
  Tag,
  useDebounced,
  useHash,
  useLoad,
  when,
} from './ui'
import Home from './Home'
import { preview, type Snapshot } from './MemoriesData'
import type { Search as ArchiveResults } from './ArchiveData'

const sections = [
  {
    group: '工作台',
    links: [
      ['home', '总览', LayoutGrid],
      ['review', '待我审核', CheckCheck],
    ],
  },
  {
    group: '记忆空间',
    links: [
      ['memories', '记忆库', Brain],
      ['timeline', '时间线', Clock3],
      ['sessions', '对话记录', MessageSquareText],
      ['archives', '知识档案', BookOpenText],
      ['library', '收藏室', Bookmark],
      ['codegraph', '代码图谱', GitFork],
    ],
  },
  {
    group: '心智与人格',
    links: [
      ['dreams', '梦境', MoonStar],
      ['growth', '认知与成长', Sparkles],
      ['persona', '人格设定', Fingerprint],
      ['masks', '假面管理', UsersRound],
    ],
  },
  {
    group: '系统',
    links: [
      ['activity', '运行记录', Activity],
      ['settings', '系统设置', Settings2],
    ],
  },
] as const
const links = sections.flatMap((g) =>
  g.links.map(([id, label, icon]) => ({ id, label, icon, group: g.group })),
)
const EntryEditor = lazy(() => import('./MemoriesEntry').then((m) => ({ default: m.EntryEditor })))
const pages: Record<string, React.ComponentType> = {
  memories: lazy(() => import('./Memories').then((m) => ({ default: m.Memories }))),
  timeline: lazy(() => import('./Memories').then((m) => ({ default: m.Timeline }))),
  archives: lazy(() => import('./Archives')),
  library: lazy(() => import('./Library')),
  codegraph: lazy(() => import('./CodeGraph')),
  persona: lazy(() => import('./Identity').then((m) => ({ default: m.Persona }))),
  settings: lazy(() => import('./Identity').then((m) => ({ default: m.Settings }))),
  masks: lazy(() => import('./Identity').then((m) => ({ default: m.Masks }))),
  dreams: lazy(() => import('./Dreams')),
  sessions: lazy(() => import('./Records').then((m) => ({ default: m.Sessions }))),
  activity: lazy(() => import('./Records').then((m) => ({ default: m.Activity }))),
  growth: lazy(() => import('./Practice')),
}
const shortcuts = [
  ['memories', '回忆查询', 'recall'],
  ['memories', '事实', 'edges'],
  ['memories', '自动整理', 'routing'],
  ['archives', '回收站', 'trash'],
  ['settings', '称呼与人物', 'people'],
  ['settings', '记忆提炼', 'extraction'],
  ['settings', '工具说明', 'tools'],
  ['settings', '应用授权', 'login'],
  ['settings', '密匣', 'general'],
  ['masks', '假面课业', 'review'],
  ['persona', '模型预览', 'models'],
  ['growth', '心智模型', 'models'],
  ['growth', '经验库', 'rules'],
  ['growth', '日常习惯', 'habits'],
  ['growth', '情境试用', 'trials'],
  ['home', '记忆简报', 'briefing'],
]
function Brand() {
  return (
    <span className="brand">
      <img src={import.meta.env.BASE_URL + 'assets/core.svg'} alt="" />
      VitaCore
    </span>
  )
}
type Identity = { owner: string; agent: string }
function Login({ enter, auto }: { enter: (person: Identity) => void; auto: boolean }) {
  const [value, set] = useState('')
  const [remember, rememberKey] = useState(!!savedKey())
  const [error, report] = useState('')
  const [loading, busy] = useState(auto)
  async function connect(automatic = false) {
    busy(true)
    report('')
    if (!automatic) credentials(value)
    try {
      const person = await api<Identity>('/participants').catch(async (e) => {
        if (!(e instanceof RequestError) || e.status < 500) throw e
        await api('/mcp-tools')
        return { owner: '管理员', agent: '助手' }
      })
      if (!automatic) credentials(value, remember)
      enter(person)
    } catch (e) {
      if (!(automatic && !savedKey() && e instanceof RequestError && e.status === 401))
        report(accessOwner ? '暂时无法验证你的身份。' : e instanceof Error ? e.message : '无法登录')
    } finally {
      busy(false)
    }
  }
  useEffect(() => {
    if (auto) void connect(true)
  }, [auto])
  return (
    <main className="welcome">
      <form
        onSubmit={(e) => {
          e.preventDefault()
          if (!loading) void connect(accessOwner)
        }}
      >
        <Brand />
        <h1>欢迎回来</h1>
        {accessOwner ? (
          <p>本页使用远程身份验证。若登录已过期，请刷新页面重新验证。</p>
        ) : (
          <>
            <p>登录管理台，继续探索你的记忆星海。</p>
            <label className="key">
              <KeyRound />
              <input
                aria-label="管理员密钥"
                type="password"
                value={value}
                onChange={(e) => set(e.target.value)}
                placeholder="管理员密钥"
                autoComplete="current-password"
              />
            </label>
            {local && (
              <label>
                <input type="checkbox" checked={remember} onChange={(e) => rememberKey(e.target.checked)} />
                在这台电脑上记住我
              </label>
            )}
          </>
        )}
        {error && (
          <div role="alert" className="danger-text">
            {error}
          </div>
        )}
        <Button type="submit" disabled={loading} variant="primary">
          {loading ? '正在连接…' : accessOwner ? '重新连接' : '进入管理台'}
          <ArrowRight />
        </Button>
        <span className="small muted">已通过远程身份验证时，可直接进入。</span>
      </form>
    </main>
  )
}
type Queue = {
  dream_runs: number
  mask_lessons: number
  memory_edits: number
  candidate_episodes: number
  candidate_facts: number
  archive_proposals: number
}
function queueItems(q: Queue) {
  return [
    {
      name: '记忆与事实',
      count: q.memory_edits + q.candidate_episodes + q.candidate_facts,
      to: 'memories',
      icon: Brain,
      info: '记忆修订、待确认的经历和事实',
    },
    {
      name: '知识档案',
      count: q.archive_proposals,
      to: 'archives',
      icon: BookOpenText,
      info: '需要确认的档案变更',
    },
    {
      name: '梦境',
      count: q.dream_runs,
      to: 'dreams',
      icon: MoonStar,
      info: '按批次核对提案、依据与新旧正文',
    },
    {
      name: '假面课业',
      count: q.mask_lessons,
      to: 'masks',
      icon: UsersRound,
      info: '核对各个假面整理的经验',
    },
  ].sort((a, b) => b.count - a.count)
}
function Review({ queue }: { queue: ReturnType<typeof useLoad<Queue>> }) {
  return (
    <Page
      title="待我审核"
      description="按来源查看需要确认的内容。梦境按批次计数。"
      actions={<Button onClick={queue.reload}>刷新</Button>}
    >
      <Panel>
        <State {...queue} retry={queue.reload}>
          <div className="list">
            {queue.data &&
              queueItems(queue.data).map(({ to, icon: Icon, name, info, count }) => (
                <Row
                  key={to}
                  title={name}
                  description={info}
                  icon={<Icon />}
                  aside={<Tag tone={count ? 'amber' : 'mint'}>{count ? count + ' 待审' : '已清空'}</Tag>}
                  onClick={() => go(to, { tab: 'review' })}
                />
              ))}
          </div>
        </State>
      </Panel>
    </Page>
  )
}
function Finder({ close }: { close: () => void }) {
  const [q, set] = useState('')
  const term = useDebounced(q.trim())
  const result = useLoad(async () => {
    if (!term) return []
    return Promise.allSettled([
      api<Snapshot>('/memories?view=episodes&limit=4&q=' + encodeURIComponent(term)).then((v) =>
        v.episodes.map((e) => ({
          id: e.episode_id,
          title: e.summary_text,
          sub: scopeName(e.scope_domain) + '记忆',
          date: e.created_at,
          to: 'memories',
        })),
      ),
      mcp<ArchiveResults>('kb_search', { query: term, search_mode: 'lexical', limit: 3 }).then((v) =>
        (v.items ?? []).map(({ record: e }) => ({
          id: e.record_code,
          title: e.title,
          sub: '知识档案',
          date: e.updated_at,
          to: 'archives',
        })),
      ),
      api<{ items: { session_id: string; title: string; latest: string }[] }>(
        '/sessions?size=3&q=' + encodeURIComponent(term),
      ).then((v) =>
        v.items.map((e) => ({
          id: e.session_id,
          title: e.title,
          sub: '对话记录',
          date: e.latest,
          to: 'sessions',
        })),
      ),
    ])
  }, [term])
  const jump = (page: string, params?: Record<string, string>) => {
    close()
    go(page, params)
  }
  const choices = [...links.map(({ id, label }) => [id, label, '']), ...shortcuts]
    .filter(([, label]) => label.includes(q.trim()))
    .slice(0, 6)
  const found = result.data?.flatMap((x) => (x.status === 'fulfilled' ? x.value : [])) || []
  return (
    <Modal title="全局搜索" onClose={close}>
      <label className="search finder">
        <Search />
        <input
          autoFocus
          aria-label="全局搜索"
          placeholder="搜索记忆、档案、对话或功能"
          value={q}
          onChange={(e) => set(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing && q.trim()) jump('memories', { q: q.trim() })
          }}
        />
      </label>
      <Button onClick={() => jump('sessions', { original: '1', text: q.trim() })}>
        <Search />
        原文检索
      </Button>
      {choices.length > 0 && (
        <div className="inline">
          {choices.map(([page, label, tab]) => (
            <Button key={label} onClick={() => jump(page, tab ? { tab } : undefined)}>
              {label}
            </Button>
          ))}
        </div>
      )}
      {term && term === q.trim() && (
        <State {...result} retry={result.reload}>
          {result.data?.some((x) => x.status === 'rejected') && (
            <div className="danger-text">部分来源读取失败，请稍后重试。</div>
          )}
          <div className="list">
            {found.map((r) => (
              <Row
                key={r.id}
                title={<span className="clamp">{preview(r.title)}</span>}
                meta={
                  <>
                    <Tag>{r.sub}</Tag>
                    {when(r.date)}
                  </>
                }
                onClick={() => jump(r.to, { id: r.id })}
              />
            ))}
          </div>
          {!found.length && <Empty title="没有找到匹配内容" />}
          <div className="small muted">查看全部结果</div>
          <div className="inline">
            {links
              .filter((l) => ['memories', 'archives', 'timeline', 'sessions', 'dreams'].includes(l.id))
              .map((l) => (
                <Button key={l.id} onClick={() => jump(l.id, { q: term })}>
                  {l.label}
                  <ChevronRight />
                </Button>
              ))}
          </div>
        </State>
      )}
    </Modal>
  )
}
class PageBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  render() {
    return this.state.failed ? (
      <State error="页面未能打开，请重新加载。" retry={() => location.reload()} />
    ) : (
      this.props.children
    )
  }
}
export default function App() {
  const [person, login] = useState<Identity | null>()
  return person ? (
    <ConsoleShell
      person={person}
      logout={() => {
        credentials('', false)
        login(null)
        go('home')
      }}
    />
  ) : (
    <Login enter={login} auto={person === undefined} />
  )
}
function ConsoleShell({ person, logout }: { person: Identity; logout: () => void }) {
  const hash = useHash()
  const route = hash.split('?')[0].replace(/^#\/?/, '')
  useEffect(() => {
    if (route === 'models' || route === 'practice') {
      const old = new URLSearchParams(hash.split('?')[1])
      if (route === 'practice' && (!old.has('tab') || old.get('tab') === 'briefing'))
        location.replace('#/home?tab=briefing')
      else {
        if (route === 'models') old.set('tab', 'models')
        location.replace('#/growth?' + old)
      }
    }
    if (route === 'originals') {
      const old = new URLSearchParams(hash.split('?')[1])
      old.set('original', '1')
      old.set('text', old.get('q') || '')
      old.delete('q')
      location.replace('#/sessions?' + old)
    }
  }, [route, hash])
  const active = links.find((l) => l.id === route) || links[0]
  const id = active.id
  const Content = pages[id]
  const [writing, write] = useState(false)
  const [revision, refresh] = useState(0)
  const [menu, showMenu] = useState(false),
    [mini, collapse] = useState(false),
    [search, find] = useState(false),
    [account, showAccount] = useState(false)
  const [light, theme] = useState(() => {
    try {
      return localStorage.getItem('vita.theme') === 'light'
    } catch {
      return false
    }
  })
  const self = useLoad(() => api<Identity>('/participants'), [id])
  const owner = self.data?.owner || person.owner
  const queue = useLoad(() => mcp<Queue>('maintenance_status'), [id])
  const count = queue.data && queueItems(queue.data).reduce((n, it) => n + it.count, 0)
  const trigger = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    document.documentElement.dataset.theme = light ? 'light' : 'dark'
    try {
      localStorage.setItem('vita.theme', light ? 'light' : 'dark')
    } catch {}
  }, [light])
  useEffect(() => {
    document.title = active.label + ' · VitaCore'
    showMenu(false)
    showAccount(false)
    window.scrollTo(0, 0)
  }, [id])
  useEffect(() => {
    const keydown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        showMenu(false)
        showAccount(false)
      }
      if (
        (e.ctrlKey || e.metaKey) &&
        e.key.toLowerCase() === 'k' &&
        !document.querySelector('dialog[open]')
      ) {
        e.preventDefault()
        find(true)
      }
    }
    const outside = (e: Event) => {
      if (!trigger.current?.parentElement?.contains(e.target as Node)) showAccount(false)
    }
    window.addEventListener('keydown', keydown)
    window.addEventListener('pointerdown', outside)
    return () => {
      window.removeEventListener('keydown', keydown)
      window.removeEventListener('pointerdown', outside)
    }
  }, [])
  useEffect(() => {
    const changed = () => {
      queue.reload()
      self.reload()
    }
    window.addEventListener('vitachange', changed)
    return () => window.removeEventListener('vitachange', changed)
  }, [queue.reload, self.reload])
  return (
    <div className={'shell' + (mini ? ' mini' : '') + (menu ? ' open' : '')}>
      {menu && <button className="veil" onClick={() => showMenu(false)} aria-label="关闭导航" />}
      <aside className="rail">
        <div className="brand-bar">
          <a href="#/home" aria-label="VitaCore 总览">
            <Brand />
          </a>
          <button className="mobile" onClick={() => showMenu(false)} aria-label="收起菜单">
            <X />
          </button>
        </div>
        <nav>
          {sections.map((s, i) => (
            <div className="group" key={s.group}>
              {i > 0 && <div className="group-title">{s.group}</div>}
              {s.links.map(([to, label, Icon]) => (
                <a
                  key={to}
                  href={'#/' + to}
                  title={label}
                  aria-current={id === to ? 'page' : undefined}
                  onClick={() => showMenu(false)}
                >
                  <Icon />
                  <span>{label}</span>
                  {to === 'review' && !!count && <b>{count}</b>}
                </a>
              ))}
            </div>
          ))}
        </nav>
        <a href="#/settings" className="rail-foot" onClick={() => showMenu(false)}>
          <i className={queue.error ? 'warn' : ''} />
          <span>{queue.error ? '连接异常' : queue.loading ? '正在同步' : '系统在线'}</span>
          <Activity />
        </a>
      </aside>
      <div className="workspace">
        <header className="bar">
          <button aria-label="展开菜单" className="mobile" onClick={() => showMenu(true)}>
            <Menu />
          </button>
          <button aria-label="切换侧栏" className="desktop" onClick={() => collapse(!mini)}>
            <PanelLeft />
          </button>
          <div className="crumb">
            <span>{active.group}</span>
            <ChevronRight />
            {active.label}
          </div>
          <div className="grow" />
          {id !== 'home' && id !== 'memories' && (
            <button className="quick-write" aria-label="随手记" title="随手记" onClick={() => write(true)}>
              <PenLine />
              <span>随手记</span>
            </button>
          )}
          <button className="global" aria-label="全局搜索" onClick={() => find(true)}>
            <Search />
            <span>搜索记忆、档案、对话…</span>
            <kbd>{/Mac/.test(navigator.platform) ? '⌘' : 'Ctrl'} K</kbd>
          </button>
          <button
            aria-label={light ? '深色模式' : '浅色模式'}
            title={light ? '深色模式' : '浅色模式'}
            onClick={() => theme(!light)}
          >
            {light ? <Moon /> : <Sun />}
          </button>
          <button className="bell" aria-label="待审核通知" onClick={() => go('review')}>
            <Bell />
            {!!count && <i />}
          </button>
          <div className="account">
            <button
              ref={trigger}
              aria-expanded={account}
              aria-label="管理员菜单"
              onClick={() => showAccount(!account)}
            >
              <span className="avatar">
                <Cat />
              </span>
              <span>{owner}</span>
              <ChevronDown />
            </button>
            {account && (
              <div className="account-card stack">
                <strong>{owner} · 管理员</strong>
                <Button
                  onClick={() => {
                    showAccount(false)
                    go('settings', { tab: 'people' })
                  }}
                >
                  称呼与人物
                </Button>
                <Button
                  onClick={() => {
                    showAccount(false)
                    go('settings')
                  }}
                >
                  系统设置
                </Button>
                <Button onClick={logout}>
                  <LogOut />
                  {accessOwner ? '离开管理台' : '退出并清除凭据'}
                </Button>
              </div>
            )}
          </div>
        </header>
        <main className="stage">
          <PageBoundary key={id}>
            <Suspense fallback={<State loading />}>
              {id === 'home' ? (
                <Home
                  agent={self.data?.agent || person.agent}
                  owner={owner}
                  count={count}
                  write={() => write(true)}
                  revision={revision}
                />
              ) : id === 'review' ? (
                <Review queue={queue} />
              ) : (
                <Content key={id === 'timeline' ? revision : id} />
              )}
            </Suspense>
          </PageBoundary>
        </main>
      </div>
      {writing && (
        <PageBoundary>
          <Suspense fallback={<State loading />}>
            <EntryEditor close={() => write(false)} refresh={() => refresh((v) => v + 1)} />
          </Suspense>
        </PageBoundary>
      )}
      {search && <Finder close={() => find(false)} />}
      <Notices />
    </div>
  )
}
