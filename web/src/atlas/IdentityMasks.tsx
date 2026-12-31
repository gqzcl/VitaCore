import { useState } from 'react'
import { Cat, Drama, Fish, Plus, Sparkles } from 'lucide-react'
import { api } from './api'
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
  matchesFilter,
  State,
  Tabs,
  Tag,
  Toolbar,
  ask,
  useDebounced,
  useLoad,
  useParam,
} from './ui'
import { Paged, Toggle, match, useSave } from './IdentityKit'
import { preview } from './MemoriesData'

interface Mask {
  id: string
  name: string
  style: string
  enabled: boolean
  capture: boolean
  dream: boolean
}
type Client = 'aurabot' | 'hakimipara'
interface MasksConfig {
  masks: Mask[]
  bindings: Record<Client, string>
  revision: string
}
interface Lesson {
  id: string
  mask_id: string
  kind: 'event' | 'lesson' | 'memory'
  status: 'pending' | 'approved'
  summary: string
  lesson: string
}
const clients = { aurabot: 'Aurabot', hakimipara: 'HakimiPara' }
const clientKeys = Object.keys(clients) as Client[]
const kinds = { event: '经历', lesson: '经验', memory: '记忆' }
const blank: Mask = { id: '', name: '', style: '', enabled: true, capture: false, dream: false }

function MaskEditor({
  mask,
  config,
  close,
  refresh,
}: {
  mask: Mask
  config: MasksConfig
  close: () => void
  refresh: () => void
}) {
  const [draft, setDraft] = useState(mask)
  const { busy, save, error } = useSave()
  const inUse = clientKeys
    .filter((client) => config.bindings[client] === mask.id)
    .map((client) => clients[client])
  function update(data: Partial<Mask>) {
    setDraft({ ...draft, ...data })
  }
  async function submit() {
    if (
      draft.capture &&
      !mask.capture &&
      !(await ask('开启私聊采集？', '之后配对主人的完整私聊将进入共享个人记忆的提炼队列。'))
    )
      return ''
    if (
      !draft.enabled &&
      mask.enabled &&
      inUse.length &&
      !(await ask(
        '停用假面？',
        '停用后，' + inUse.join(' 和 ') + ' 将暂时无法使用这张假面。已记录的经历会保留。',
      ))
    )
      return ''
    const next = { ...draft, name: draft.name.trim(), style: draft.style.trim() }
    const masks = mask.id
      ? config.masks.map((item) => (item.id === mask.id ? next : item))
      : [...config.masks, { ...next, id: 'm' + crypto.randomUUID().slice(0, 24) }]
    await api('/masks', 'PUT', { ...config, masks })
    close()
    refresh()
    return mask.id ? '已更新假面' : '假面已创建，可以在客户端绑定中选择'
  }
  return (
    <Modal
      title={mask.id ? mask.name : '新建假面'}
      onClose={close}
      footer={
        <>
          <Button onClick={close}>取消</Button>
          <Button
            variant="primary"
            disabled={busy || !draft.name.trim() || !draft.style.trim()}
            onClick={() => save(submit)}
          >
            {mask.id ? '保存假面' : '创建假面'}
          </Button>
        </>
      }
    >
      <Field label="名字">
        <input maxLength={48} value={draft.name} onChange={(e) => update({ name: e.target.value })} />
      </Field>
      <Field label="表达风格" hint="写下自称、说话的语气和偏好。">
        <textarea
          rows={6}
          maxLength={2000}
          value={draft.style}
          onChange={(e) => update({ style: e.target.value })}
        />
      </Field>
      <Toggle
        label="启用假面"
        hint="停用后保留已有经历。"
        value={draft.enabled}
        onChange={(enabled) => update({ enabled })}
      />
      <Toggle
        label="采集主人私聊"
        hint="将已配对的完整私聊交给系统提炼个人记忆。"
        value={draft.capture}
        onChange={(capture) => update({ capture })}
      />
      <Toggle
        label="参与梦境"
        hint="允许提炼假面课业，在同一主人的私聊中使用已采纳的经验。"
        value={draft.dream}
        onChange={(dream) => update({ dream })}
      />
      {!mask.id && <p className="muted small">新假面创建后可以停用，无法删除。</p>}
      {error}
    </Modal>
  )
}

function MaskList({ config, refresh }: { config: MasksConfig; refresh: () => void }) {
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState('')
  const [active, setActive] = useState<Mask>()
  const [editing, setEditing] = useState(false)
  const visible = config.masks.filter(
    (m) => match(query, m.name, m.style) && matchesFilter(filter, m.enabled ? 'enabled' : 'disabled'),
  )
  function close() {
    setActive(undefined)
    setEditing(false)
  }
  return (
    <Panel>
      <Toolbar>
        <Search placeholder="搜索名字或表达风格" value={query} onChange={setQuery} />
        <FilterChips
          label="假面状态"
          value={filter}
          onChange={setFilter}
          options={[
            ['', '全部状态'],
            ['enabled', '启用中'],
            ['disabled', '已停用'],
          ]}
        />
        <Button
          variant="primary"
          disabled={config.masks.length >= 64}
          onClick={() => {
            setActive(blank)
            setEditing(true)
          }}
        >
          <Plus />
          新建假面
        </Button>
      </Toolbar>
      <Paged key={query + filter} items={visible}>
        {(mask) => {
          const Icon =
            ({ vita: Sparkles, dafeiyu: Fish, hakimi: Cat } as Record<string, typeof Drama>)[mask.id] || Drama
          return (
            <Row
              key={mask.id}
              icon={<Icon />}
              title={mask.name}
              description={preview(mask.style)}
              onClick={() => setActive(mask)}
              meta={
                <>
                  <Tag tone={mask.enabled ? 'mint' : 'gray'}>{mask.enabled ? '启用中' : '已停用'}</Tag>
                  {clientKeys
                    .filter((key) => config.bindings[key] === mask.id)
                    .map((key) => (
                      <Tag key={key} tone="violet">
                        {clients[key]}
                      </Tag>
                    ))}
                  {mask.capture && <Tag tone="amber">采集私聊</Tag>}
                  {mask.dream && <Tag tone="blue">参与梦境</Tag>}
                </>
              }
            />
          )
        }}
      </Paged>
      {active &&
        (editing ? (
          <MaskEditor mask={active} config={config} refresh={refresh} close={close} />
        ) : (
          <Modal
            title={active.name}
            onClose={close}
            footer={
              <Button variant="primary" onClick={() => setEditing(true)}>
                编辑假面
              </Button>
            }
          >
            <Rich text={active.style} />
            <div className="id-inset">
              <div>
                {active.enabled ? '已启用' : '已停用'}，{active.capture ? '采集主人私聊' : '不采集主人私聊'}，
                {active.dream ? '参与梦境' : '不参与梦境'}。
              </div>
              {clientKeys
                .filter((k) => config.bindings[k] === active.id)
                .map((k) => (
                  <div key={k}>{clients[k]} 使用这张假面。</div>
                ))}
            </div>
          </Modal>
        ))}
    </Panel>
  )
}

function Clients({ config, refresh }: { config: MasksConfig; refresh: () => void }) {
  const [bindings, setBindings] = useState(config.bindings)
  const { busy, save, error } = useSave()
  const changed = clientKeys.filter((key) => config.bindings[key] !== bindings[key])
  async function submit() {
    const details = changed
      .map((client) => {
        const mask = config.masks.find((m) => m.id === bindings[client])!
        return (
          clients[client] +
          ' 将使用「' +
          mask.name +
          '」' +
          (mask.capture ? '并采集主人私聊' : '，不采集主人私聊') +
          '。'
        )
      })
      .join(' ')
    if (!(await ask('应用新的假面绑定？', details))) return ''
    await api('/masks', 'PUT', { ...config, bindings })
    refresh()
    return '已更新客户端绑定'
  }
  return (
    <Panel title="客户端绑定">
      <p className="muted">为已在本机配对的 QQ 客户端选择假面。切换后共享个人记忆，短期对话各自保留。</p>
      {clientKeys.map((key) => {
        const selected = config.masks.find((m) => m.id === bindings[key])
        return (
          <Field
            key={key}
            label={clients[key]}
            hint={
              !selected?.enabled
                ? '当前绑定的假面已停用'
                : selected.capture
                  ? '采集已配对的主人私聊'
                  : '不采集私聊'
            }
          >
            <select
              value={bindings[key]}
              onChange={(e) => setBindings({ ...bindings, [key]: e.target.value })}
            >
              {config.masks.map((m) => (
                <option key={m.id} value={m.id} disabled={!m.enabled}>
                  {m.name}
                  {!m.enabled && '（已停用）'}
                </option>
              ))}
            </select>
          </Field>
        )
      })}
      {error}
      <div>
        <Button variant="primary" disabled={busy || !changed.length} onClick={() => save(submit)}>
          保存绑定
        </Button>
      </div>
    </Panel>
  )
}

function Review({
  item,
  name,
  close,
  refresh,
}: {
  item: Lesson
  name: string
  close: () => void
  refresh: () => void
}) {
  const { busy, save, error } = useSave()
  const [lesson, setLesson] = useState('')
  const pending = item.status === 'pending'
  const length = [...lesson.trim()].length
  const reject = pending ? '拒绝' : '撤回'
  async function decide(approved: boolean) {
    if (
      !approved &&
      !(await ask(
        reject + '这条课业？',
        pending ? '它会退出待审队列，原始经历保留。' : '后续私聊不再使用这条经验，原始经历保留。',
      ))
    )
      return ''
    await api('/mask-lessons', 'PUT', {
      id: item.id,
      status: approved ? 'approved' : 'rejected',
      lesson: approved ? lesson.trim() : '',
    })
    close()
    refresh()
    return approved ? '已采纳经验' : '已' + reject + '课业'
  }
  return (
    <Modal
      title={name + (pending ? '的待审课业' : '的已采纳经验')}
      onClose={close}
      footer={
        <>
          <Button variant="danger" disabled={busy} onClick={() => save(() => decide(false))}>
            {reject}课业
          </Button>
          {pending && (
            <Button
              variant="primary"
              disabled={busy || length < 10 || length > 500 || lesson.trim() === item.summary.trim()}
              onClick={() => save(() => decide(true))}
            >
              采纳并用于私聊
            </Button>
          )}
        </>
      }
    >
      <div className="id-prose">
        <strong>来源{kinds[item.kind]}</strong>
        <Rich text={item.summary} />
      </div>
      {pending ? (
        <Field
          label="提炼为通用经验"
          hint={'去掉个人隐私，用自己的话写 10 到 500 字，已写 ' + length + ' 字。'}
        >
          <textarea rows={6} value={lesson} onChange={(e) => setLesson(e.target.value)} />
        </Field>
      ) : (
        <div className="id-prose">
          <strong>已采纳的经验</strong>
          <Rich text={item.lesson} />
        </div>
      )}
      <p className="muted small">
        仅同一主人的已配对私聊可使用启用中、参与梦境的假面所贡献的经验。每次最多引用最近两条。
      </p>
      {error}
    </Modal>
  )
}

function Lessons({ masks }: { masks: Mask[] }) {
  const [status, setStatus] = useState('pending')
  const [mask, setMask] = useState('')
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(1)
  const [review, setReview] = useState<Lesson>()
  const size = 10
  const search = useDebounced(query)
  const params = new URLSearchParams({
    mask,
    status,
    q: search,
    limit: String(size),
    offset: String((page - 1) * size),
  })
  const { data, reload, ...state } = useLoad(
    () => api<{ items: Lesson[]; has_next: boolean }>('/mask-lessons?' + params),
    [search, mask, status, page],
  )
  const name = (item: Lesson) => masks.find((m) => m.id === item.mask_id)?.name || '假面'
  return (
    <Panel>
      <Toolbar>
        <Search
          value={query}
          placeholder="搜索课业或来源"
          onChange={(v) => {
            setQuery(v)
            setPage(1)
          }}
        />
        <FilterChips
          label="课业状态"
          value={status}
          onChange={(v) => {
            setStatus(v)
            setPage(1)
          }}
          options={[
            ['pending', '待审核'],
            ['approved', '已采纳'],
            ['', '全部状态'],
          ]}
        />
        <FilterChips
          label="来源假面"
          value={mask}
          onChange={(v) => {
            setMask(v)
            setPage(1)
          }}
          options={[['', '全部假面'], ...masks.map((m): [string, string] => [m.id, m.name])]}
        />
      </Toolbar>
      <State {...state} retry={reload}>
        {data && (
          <>
            {!data.items.length && <Empty title="没有符合条件的课业" />}
            <div className="list">
              {data.items.map((item) => (
                <Row
                  key={item.id}
                  title={name(item) + '的' + kinds[item.kind]}
                  description={preview(item.lesson || item.summary)}
                  aside={
                    <Tag tone={item.status === 'approved' ? 'mint' : 'amber'}>
                      {item.status === 'approved' ? '已采纳' : '待审核'}
                    </Tag>
                  }
                  onClick={() => setReview(item)}
                />
              ))}
            </div>
            <Pager page={page} onChange={setPage} hasNext={data.has_next} size={size} />
          </>
        )}
      </State>
      {review && (
        <Review
          item={review}
          name={name(review)}
          close={() => setReview(undefined)}
          refresh={() => (page > 1 && data?.items.length === 1 ? setPage(page - 1) : reload())}
        />
      )}
    </Panel>
  )
}

export function Masks() {
  const [tab, setTab] = useParam('tab', 'masks')
  const { data, reload, ...state } = useLoad(() => api<MasksConfig>('/masks'), [])
  return (
    <Page title="假面" description="每张假面有自己的表达方式，共享同一份人生。">
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          ['masks', '我的假面'],
          ['clients', '客户端绑定'],
          ['review', '假面课业'],
        ]}
      />
      <State {...state} retry={reload}>
        {data &&
          (tab === 'review' ? (
            <Lessons masks={data.masks} />
          ) : tab === 'clients' ? (
            <Clients key={data.revision} config={data} refresh={reload} />
          ) : (
            <MaskList config={data} refresh={reload} />
          ))}
      </State>
    </Page>
  )
}
