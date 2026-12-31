import { useState } from 'react'
import {
  Activity,
  ArrowUpRight,
  Drama,
  KeyRound,
  Orbit,
  Plus,
  RefreshCw,
  ShieldCheck,
  UserRound,
  Vault,
} from 'lucide-react'
import { api } from './api'
import {
  Button,
  Field,
  Modal,
  Page,
  Panel,
  Rich,
  Row,
  Search,
  FilterChips,
  matchesFilter,
  State,
  Tabs,
  Tag,
  Toolbar,
  ask,
  go,
  scopeName,
  scopes,
  useLoad,
  useParam,
  when,
} from './ui'
import { Paged, Toggle, match, useSave } from './IdentityKit'

interface Runtime {
  overview: { display_name: string; archetype?: string }
  recall_fuse?: { last_observed_at?: string; last_degraded?: boolean }
}
interface Person {
  id: string
  name: string
  context: string
  scope: string
}
interface Participants {
  owner: string
  agent: string
  revision: number
  people: Person[]
}
interface Service {
  enabled: boolean
  base_url: string
  model: string
  has_key: boolean
  source: 'database' | 'environment' | 'locked'
}
interface Account {
  username: string
  issuer: string
}
interface Tool {
  name: string
  title_zh: string
  function_summary_zh: string
  when_to_use_zh?: string
  group: string
  access_mode: 'read' | 'write' | 'destructive'
  admin_only: boolean
  default_description: string
  effective_description: string
  overridden: boolean
  updated_at?: string
}
interface Catalog {
  tools: Tool[]
  agent_instructions: string
  default_instructions: string
  effective_instructions: string
  instructions_overridden: boolean
  instructions_updated_at?: string
}
const groups = new Map([
  ['session', '会话'],
  ['memory_read', '查询记忆'],
  ['memory_write', '整理记忆'],
  ['dream', '梦境'],
  ['kb_read', '查询档案'],
  ['kb_write', '整理档案'],
  ['kb_admin', '管理档案'],
])
const access = { read: '只读', write: '可写入', destructive: '可更改已有内容' }
const instructions = '__server_instructions__'

// Tool documentation serves MCP developers too. The management list needs
// short task labels. The actual instructions stay intact in the reader.
const guides: Record<string, [string, string]> = {
  maintenance_status: ['查看待审概况', '汇总仍需审核的梦境、课业、记忆与档案。'],
  bootstrap_session: ['加载会话人格与记忆', '在会话开始时加载人格、表达风格、记忆简报和档案索引。'],
  recall_memory: ['回忆查询', '查找相关事实、仅供参考的线索与过往的失败经验。'],
  memory_fs: ['查阅原文', '查找档案、心智模型、记忆和脱敏后的对话原文。'],
  memory_briefing: ['主题记忆简报', '围绕主题汇总心智模型、重要事实和失败提醒。'],
  memory_timeline: ['经历时间线', '按时间查看事情经过与相关记录。'],
  code_search: ['源码搜索', '在项目主干的只读副本中查找代码。'],
  query_graph: ['查询事实关系', '查阅人物与事物之间的关联，回溯过去某一天的情况。'],
  check_dead_ends: ['查找失败经验', '查看失败做法、原因和已验证的替代方案。'],
  record_insight: ['记录新发现', '记下经历、偏好与事实。相互冲突的独占事实会进入待审队列。'],
  update_memory: ['更正记忆', '修改记忆正文或更新事实，保留旧事实成立的时间。'],
  commit_memory: ['提交对话', '交给后台提炼值得长期保存的内容。'],
  propose_memory_edit: ['提议修订记忆', '提交一项需要管理员审核的修订。'],
  memory_forget: ['永久遗忘', '清除指定内容及相关记录，并防止再次收录。'],
  dream_inspect: ['查看梦境', '检查梦境中的变更提案、证据和处理结果。'],
  dream_trigger: ['安排梦境', '选定时间范围，安排后台整理记忆。'],
  dream_decide: ['审批梦境', '采纳全部或部分提案，也可以拒绝整批。'],
  kb_list_categories: ['查看档案分类', '浏览分类、标签、记录数量和审核方式。'],
  kb_upsert_category: ['管理档案分类', '新建分类或调整分类名称、编号、填写要求和审核方式。'],
  kb_search: ['搜索知识档案', '根据话题、原文或档案编号寻找相关记录。'],
  kb_get_record: ['读取档案详情', '查看完整正文、时间线、关联档案和历史版本。'],
  kb_create_record: ['创建知识档案', '在指定分类下创建档案。受限分类的变更需要审核。'],
  kb_update_record: ['修订知识档案', '修改正文与属性，同时保存版本历史。'],
  kb_record_history: ['查看档案历史', '浏览历史版本，对比两次修订的差异。'],
  kb_rollback_record: ['恢复档案版本', '将历史内容恢复为新版本，保留中间的修订记录。'],
  kb_manage_links: ['修改档案关联', '增减两篇档案之间的引用、依赖或其他关系。'],
  kb_delete_record: ['删除档案', '将档案移入回收站。管理员还可选择永久删除。'],
  kb_list_proposals: ['查看档案提案', '按审核进度查找受保护分类的变更。'],
  kb_export_bundle: ['导出档案', '按分类和状态打包档案正文、日志与关联。'],
  kb_import_bundle: ['导入档案', '先预览更改，再决定如何处理重复档案。'],
}
function readableTool(tool: Tool): Tool {
  const guide = Object.hasOwn(guides, tool.name) && guides[tool.name]
  return guide ? { ...tool, title_zh: guide[0], function_summary_zh: guide[1] } : tool
}

function General() {
  const { data, reload, ...state } = useLoad(() => api<Runtime>('/runtime-status'), [])
  const last = data?.recall_fuse
  return (
    <>
      <Panel
        title="运行概况"
        actions={
          <Button variant="ghost" onClick={reload}>
            <RefreshCw />
            刷新
          </Button>
        }
      >
        <State {...state} retry={reload}>
          {data && (
            <div className="list">
              <Row
                title={data.overview.display_name || '核心人格'}
                description={data.overview.archetype}
                icon={<Orbit />}
                onClick={() => go('persona')}
                aside={
                  <Tag tone={data.overview.display_name ? 'mint' : 'amber'}>
                    {data.overview.display_name ? '人格已加载' : '待检查'}
                  </Tag>
                }
              />
              <Row
                title="最近一次记忆召回"
                icon={<Activity />}
                description={
                  last?.last_observed_at
                    ? when(last.last_observed_at)
                    : last
                      ? '尚无召回记录'
                      : '暂时无法读取历史记录'
                }
                aside={
                  last?.last_observed_at && (
                    <Tag tone={last.last_degraded ? 'amber' : 'mint'}>
                      {last.last_degraded ? '简化回应' : '正常'}
                    </Tag>
                  )
                }
              />
            </div>
          )}
        </State>
      </Panel>
      <Panel title="常用入口">
        <div className="list">
          <Row
            title="假面与私聊"
            icon={<Drama />}
            description="配置假面风格、主人私聊采集和梦境课业"
            onClick={() => go('masks')}
          />
          <Row
            title="应用授权"
            icon={<KeyRound />}
            description="管理连接外部应用时使用的独立登录账号"
            onClick={() => go('settings', { tab: 'login' })}
          />
          <Row
            title="密匣"
            icon={<Vault />}
            description="在独立页面保管敏感资料，审核共享请求"
            aside={<ArrowUpRight size={18} />}
            onClick={() => window.open('/vault/', '_blank', 'noopener,noreferrer')}
          />
        </div>
      </Panel>
    </>
  )
}

function PersonForm({
  source,
  person,
  close,
  reload,
}: {
  source: Participants
  person?: Person
  close: () => void
  reload: () => void
}) {
  const [pair, setPair] = useState({ owner: source.owner, agent: source.agent })
  const [draft, setDraft] = useState(person)
  const { save, busy, error } = useSave()
  const people = source.people || []
  const title = !draft ? '修改称呼' : draft.id ? '编辑人物' : '添加人物'
  async function submit() {
    const names = { owner: pair.owner.trim(), agent: pair.agent.trim() }
    const next = draft && { ...draft, name: draft.name.trim(), context: draft.context.trim() }
    const updated = !next
      ? people
      : next.id
        ? people.map((p) => (p.id === next.id ? next : p))
        : [...people, next]
    await api('/participants', 'PUT', { ...source, ...names, people: updated })
    close()
    reload()
    return '称呼已保存'
  }
  return (
    <Modal
      title={title}
      onClose={close}
      footer={
        <>
          <Button onClick={close}>取消</Button>
          <Button
            variant="primary"
            onClick={() => save(submit)}
            disabled={busy || !pair.agent.trim() || !pair.owner.trim() || (!!draft && !draft.name.trim())}
          >
            保存
          </Button>
        </>
      }
    >
      {draft ? (
        <>
          <Field label="名字">
            <input
              maxLength={32}
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </Field>
          <Field label="区分说明" hint="有同名人物时，用简短的身份或关系区分。">
            <input
              maxLength={32}
              value={draft.context}
              onChange={(e) => setDraft({ ...draft, context: e.target.value })}
            />
          </Field>
          <Field label="所在情境" hint="保存后该人物将保留在这一情境，无法删除或迁移。">
            <select
              disabled={!!draft.id}
              value={draft.scope}
              onChange={(e) => setDraft({ ...draft, scope: e.target.value })}
            >
              {scopes.map(([key, label]) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
        </>
      ) : (
        <>
          <Field label="如何称呼你">
            <input
              value={pair.owner}
              maxLength={32}
              onChange={(e) => setPair({ ...pair, owner: e.target.value })}
            />
          </Field>
          <Field label="如何称呼助手">
            <input
              value={pair.agent}
              maxLength={32}
              onChange={(e) => setPair({ ...pair, agent: e.target.value })}
            />
          </Field>
        </>
      )}
      <div className="muted">改名会更新已关联的称呼，保留引语里的原话。</div>
      {error}
    </Modal>
  )
}

function People() {
  const { data, reload, ...state } = useLoad(() => api<Participants>('/participants'), [])
  const [active, setActive] = useState<Person | 'pair'>()
  const [q, setQ] = useState('')
  const [scope, setScope] = useState('')
  const people = data?.people || []
  const items = people.filter((p) => matchesFilter(scope, p.scope) && match(q, p.name, p.context))
  return (
    <State {...state} retry={reload}>
      {data && (
        <>
          <Panel title="对话中的称呼" actions={<Button onClick={() => setActive('pair')}>修改称呼</Button>}>
            <div className="split">
              <div className="inline">
                <UserRound size={17} />
                <span className="muted">你</span>
                <strong>{data.owner}</strong>
              </div>
              <div className="inline">
                <Orbit size={17} />
                <span className="muted">助手</span>
                <strong>{data.agent}</strong>
              </div>
            </div>
          </Panel>
          <Panel
            title="其他人物"
            actions={
              <Button
                variant="primary"
                disabled={people.length >= 512}
                onClick={() => setActive({ name: '', context: '', id: '', scope: 'general' })}
              >
                <Plus />
                添加人物
              </Button>
            }
          >
            <Toolbar>
              <Search value={q} onChange={setQ} placeholder="搜索名字或区分说明" />
              <FilterChips
                value={scope}
                onChange={setScope}
                options={[['', '全部情境'], ...scopes]}
                label="情境"
              />
            </Toolbar>
            <Paged
              items={items}
              key={q + scope}
              empty={people.length ? '未找到匹配的人物' : '添加人物后，可在时间线里关联具体称呼'}
            >
              {(p) => (
                <Row
                  key={p.id}
                  title={p.name}
                  description={p.context}
                  aside={<Tag>{scopeName(p.scope)}</Tag>}
                  onClick={() => setActive(p)}
                />
              )}
            </Paged>
          </Panel>
          {active && (
            <PersonForm
              person={active === 'pair' ? undefined : active}
              source={data}
              reload={reload}
              close={() => setActive(undefined)}
            />
          )}
        </>
      )}
    </State>
  )
}

function ExtractionForm({ source, reload }: { source: Service; reload: () => void }) {
  const { busy, error, save } = useSave()
  const [enabled, setEnabled] = useState(source.enabled)
  const [url, setURL] = useState(source.base_url)
  const [model, setModel] = useState(source.model)
  const [secret, setSecret] = useState('')
  const [clear, setClear] = useState(false)
  const [tested, setTested] = useState(false)
  const hasKey =
    !!secret.trim() || (source.has_key && source.base_url === url.trim().replace(/\/+$/, '') && !clear)
  const incomplete = !url.trim() || !model.trim() || !hasKey
  const mustReplace = source.has_key && !secret.trim() && !clear && !hasKey
  async function submit(test: boolean) {
    if (!test && clear && !(await ask('清除提炼密钥？', '将改用本地规则，并清除保存的密钥。'))) return ''
    if (
      !test &&
      enabled &&
      (!source.enabled || url !== source.base_url || model !== source.model) &&
      !(await ask(
        '使用模型提炼记忆？',
        '系统将把待提炼的对话和相关记忆发送给你选择的模型服务。请确认服务可信。',
      ))
    )
      return ''
    await api(test ? '/extraction/test' : '/extraction', 'PUT', {
      enabled,
      base_url: url.trim(),
      model: model.trim(),
      api_key: secret.trim(),
      clear_key: clear,
    })
    if (test) {
      setTested(true)
      return '连接测试通过，设置尚未保存'
    }
    setSecret('')
    reload()
    return '已保存提炼方式'
  }
  return (
    <Panel
      title="记忆提炼"
      actions={<Tag tone={source.enabled ? 'mint' : 'gray'}>{source.enabled ? '使用模型' : '本地规则'}</Tag>}
    >
      {source.source === 'locked' && (
        <div role="alert" className="danger-text">
          无法解锁已保存的服务信息，正在使用本地规则。保存会替换之前的配置。
        </div>
      )}
      {source.source === 'environment' && (
        <div className="muted small">正在使用服务启动时的设置，在这里保存后将优先使用新的配置。</div>
      )}
      <Toggle
        label="使用模型提炼"
        hint="关闭时按本地规则整理对话。开启后，模型也会参与后台复盘。"
        value={enabled}
        onChange={(value) => {
          setEnabled(value)
          setClear(false)
          setTested(false)
        }}
      />
      <Field label="服务地址" hint="远端使用安全连接，本机可以使用本地地址。">
        <input
          type="url"
          value={url}
          maxLength={1024}
          onChange={(e) => {
            setURL(e.target.value)
            setTested(false)
          }}
        />
      </Field>
      <Field label="模型名称">
        <input
          value={model}
          maxLength={180}
          onChange={(e) => {
            setModel(e.target.value)
            setTested(false)
          }}
        />
      </Field>
      <Field
        label="服务密钥"
        hint={
          mustReplace
            ? '服务地址已更改，请重新输入对应密钥。'
            : source.has_key && !clear
              ? '留空可保留现有密钥。'
              : '仅用于此模型服务。'
        }
      >
        <input
          type="password"
          autoComplete="new-password"
          disabled={clear}
          value={secret}
          maxLength={8192}
          onChange={(e) => {
            setSecret(e.target.value)
            setTested(false)
          }}
        />
      </Field>
      {!enabled && source.has_key && (
        <Toggle
          label="同时清除密钥"
          value={clear}
          onChange={(v) => {
            setClear(v)
            setSecret('')
            setTested(false)
          }}
        />
      )}
      {error}
      <div className="inline">
        <Button disabled={busy || clear || incomplete} onClick={() => save(() => submit(true))}>
          {tested ? '已通过测试' : '测试连接'}
        </Button>
        <Button
          variant="primary"
          disabled={busy || mustReplace || (enabled && incomplete)}
          onClick={() => save(() => submit(false))}
        >
          保存提炼设置
        </Button>
      </div>
    </Panel>
  )
}

function Extraction() {
  const { data, reload, ...state } = useLoad(() => api<Service>('/extraction'), [])
  return (
    <State {...state} retry={reload}>
      {data && <ExtractionForm source={data} reload={reload} />}
    </State>
  )
}

function AccountForm({ source, reload }: { source: Account; reload: () => void }) {
  const [username, setUsername] = useState(source.username)
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const { error, save, busy } = useSave()
  const enabled = !!source.username
  async function submit(remove: boolean) {
    if (
      enabled &&
      !(await ask(
        remove ? '关闭密码登录？' : '替换登录账号？',
        '之前的账号密码将失效，已经授权的应用仍可以继续连接。',
      ))
    )
      return ''
    if (remove) await api('/oauth-owner', 'DELETE')
    else await api('/oauth-owner', 'PUT', { username: username.trim(), password })
    setPassword('')
    setConfirm('')
    reload()
    return remove ? '已关闭密码登录' : '已保存登录账号'
  }
  return (
    <Panel
      title="应用授权"
      actions={<Tag tone={enabled ? 'mint' : 'gray'}>{enabled ? '密码登录已启用' : '密码登录未启用'}</Tag>}
    >
      <div className="id-inset">
        在 {source.issuer}{' '}
        授权外部应用访问记忆时使用。此账号无法登录管理台，关闭或重设密码也不会撤销已发出的授权。
      </div>
      <Field label="账号">
        <input
          autoComplete="username"
          maxLength={64}
          value={username}
          onChange={(e) => setUsername(e.target.value)}
        />
      </Field>
      <Field label="新密码" hint="使用独立密码，15 至 128 个字符。">
        <input
          type="password"
          autoComplete="new-password"
          maxLength={128}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
      </Field>
      <Field label="再输入一次" hint={confirm && confirm !== password ? '两次输入的密码不一致' : undefined}>
        <input
          type="password"
          autoComplete="new-password"
          maxLength={128}
          value={confirm}
          onChange={(e) => setConfirm(e.target.value)}
        />
      </Field>
      {error}
      <div className="inline">
        <Button
          variant="primary"
          disabled={busy || !username.trim() || [...password].length < 15 || password !== confirm}
          onClick={() => save(() => submit(false))}
        >
          {enabled ? '重设账号密码' : '启用密码登录'}
        </Button>
        {enabled && (
          <Button disabled={busy} variant="danger" onClick={() => save(() => submit(true))}>
            关闭密码登录
          </Button>
        )}
      </div>
    </Panel>
  )
}

function Login() {
  if (document.querySelector('meta[name="pavo-access"][content="owner"]')) {
    return <Panel title="应用授权">请在服务器本机的管理台设置应用登录账号。远程连接不能管理账号密码。</Panel>
  }
  return <LocalLogin />
}

function LocalLogin() {
  const { data, reload, ...state } = useLoad(() => api<Account>('/oauth-owner'), [])
  return (
    <State
      {...state}
      error={state.error ? '无法读取授权账号。请在启用了应用授权的服务器本机以管理员身份打开此页。' : ''}
      retry={reload}
    >
      {data && <AccountForm source={data} reload={reload} />}
    </State>
  )
}

function ToolDetail({
  tool,
  agentText,
  close,
  reload,
}: {
  tool: Tool
  agentText?: string
  close: () => void
  reload: () => void
}) {
  const { save, busy, error } = useSave()
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(tool.effective_description)
  async function submit(reset: boolean) {
    if (
      !(await ask(
        reset ? '恢复默认说明？' : '保存新的说明？',
        '新连接的模型将读到更新后的内容。已连接的客户端需要重新连接。',
      ))
    )
      return ''
    if (reset) await api('/mcp-tools?target_key=' + encodeURIComponent(tool.name), 'DELETE')
    else await api('/mcp-tools', 'PUT', { target_key: tool.name, description: draft.trim() })
    close()
    reload()
    return reset ? '已恢复默认说明' : '已保存说明'
  }
  return (
    <Modal
      title={tool.title_zh}
      onClose={close}
      wide
      footer={
        <>
          {tool.overridden && (
            <Button disabled={busy} onClick={() => save(() => submit(true))}>
              恢复默认
            </Button>
          )}
          {editing ? (
            <Button
              variant="primary"
              disabled={busy || !draft.trim() || draft.trim() === tool.effective_description.trim()}
              onClick={() => save(() => submit(false))}
            >
              保存说明
            </Button>
          ) : (
            <Button variant="primary" onClick={() => setEditing(true)}>
              编辑说明
            </Button>
          )}
        </>
      }
    >
      <Rich text={tool.function_summary_zh} />
      {tool.updated_at && <span className="muted small">上次修改于 {when(tool.updated_at)}</span>}
      {editing ? (
        <Field label="向模型展示的说明">
          <textarea rows={12} value={draft} onChange={(e) => setDraft(e.target.value)} />
        </Field>
      ) : (
        <details className="id-inset" open={tool.overridden}>
          <summary>{agentText && !tool.overridden ? '完整目录下的指令' : '向模型展示的说明'}</summary>
          <Rich text={tool.effective_description} />
        </details>
      )}
      {agentText && !tool.overridden && (
        <details className="id-inset">
          <summary>精简目录下的指令</summary>
          <Rich text={agentText} />
        </details>
      )}
      {tool.overridden && (
        <details className="id-inset">
          <summary>原始说明</summary>
          <Rich text={tool.default_description} />
        </details>
      )}
      {error}
    </Modal>
  )
}

function Tools() {
  const { data, reload, ...state } = useLoad(() => api<Catalog>('/mcp-tools'), [])
  const [query, setQuery] = useState('')
  const [group, setGroup] = useState('')
  const [filter, setFilter] = useState('')
  const [active, setActive] = useState<Tool>()
  const items =
    data?.tools
      .map(readableTool)
      .filter(
        (t) =>
          match(query, t.name, t.title_zh, t.function_summary_zh, t.effective_description) &&
          matchesFilter(group, t.group) &&
          (!filter ||
            (matchesFilter(filter, 'admin') && t.admin_only) ||
            (matchesFilter(filter, 'custom') && t.overridden)),
      ) || []
  const globalTool = data && {
    name: instructions,
    title_zh: '全局指令',
    group: 'session',
    admin_only: true,
    access_mode: 'read' as const,
    default_description: data.default_instructions,
    effective_description: data.effective_instructions,
    overridden: data.instructions_overridden,
    updated_at: data.instructions_updated_at,
    function_summary_zh: '每次模型连接时发送。自定义后，精简目录和完整目录的客户端都会使用同一份指令。',
  }
  return (
    <State {...state} retry={reload}>
      {data && globalTool && (
        <Panel
          title="工具说明"
          actions={
            <Button onClick={() => setActive(globalTool)}>
              <ShieldCheck />
              全局指令
            </Button>
          }
        >
          <Toolbar>
            <Search value={query} onChange={setQuery} placeholder="搜索工具或说明" />
            <FilterChips
              label="工具分组"
              value={group}
              onChange={setGroup}
              options={[['', '全部分组'], ...groups]}
            />
            <FilterChips
              label="工具筛选"
              value={filter}
              onChange={setFilter}
              options={[
                ['', '全部工具'],
                ['custom', '已自定义'],
                ['admin', '管理员专用'],
              ]}
            />
          </Toolbar>
          <Paged items={items} key={[query, group, filter].join('|')}>
            {(t) => (
              <Row
                key={t.name}
                title={t.title_zh || '其他操作'}
                description={t.function_summary_zh}
                meta={
                  <>
                    <Tag>{groups.get(t.group) || '其他'}</Tag>
                    <span>{access[t.access_mode]}</span>
                    {t.admin_only && <Tag tone="amber">管理员专用</Tag>}
                    {t.overridden && <Tag tone="mint">已自定义</Tag>}
                  </>
                }
                onClick={() => setActive(t)}
              />
            )}
          </Paged>
          {active && (
            <ToolDetail
              tool={active}
              agentText={active.name === instructions ? data.agent_instructions : undefined}
              close={() => setActive(undefined)}
              reload={reload}
            />
          )}
        </Panel>
      )}
    </State>
  )
}

export function Settings() {
  const [tab, setTab] = useParam('tab', 'general')
  return (
    <Page title="系统设置">
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          ['general', '运行概况'],
          ['people', '称呼与人物'],
          ['extraction', '记忆提炼'],
          ['tools', '工具说明'],
          ['login', '应用授权'],
        ]}
      />
      {tab === 'people' ? (
        <People />
      ) : tab === 'extraction' ? (
        <Extraction />
      ) : tab === 'tools' ? (
        <Tools />
      ) : tab === 'login' ? (
        <Login />
      ) : (
        <General />
      )}
    </Page>
  )
}
