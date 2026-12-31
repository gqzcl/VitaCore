import { useState } from 'react'
import { BookMarked, CheckCheck, History, Plus, RefreshCw } from 'lucide-react'
import { api, mcp } from './api'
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
  go,
  scopeName,
  scopes,
  useDebounced,
  useLoad,
  useParam,
  when,
} from './ui'
import { Paged, useSave } from './IdentityKit'
import {
  choices,
  content,
  detail,
  preview,
  trustStates,
  type Episode,
  type Options,
  type Snapshot,
} from './MemoriesData'
import './Identity.css'

type Scoped = { scope_domain: string }
interface Experience {
  title: string
  trigger_condition?: string
  abandoned_approach?: string
  failure_reason?: string
  working_alternative?: string
  guidance_body?: string
}
interface Rule extends Experience, Scoped {
  rule_kind: string
  created_at: string
  trust_state: string
  recurrence_sessions: number
}
interface Habit {
  habit: string
  intensity: string
  revision: number
  prompt?: string
}
interface Trial extends Scoped {
  trial_id: string
  status: 'trying' | 'kept' | 'review'
  round: number
  occasion: string
  method: string
  ends_at: string
  revision: number
  helpful: number
  mixed: number
  unhelpful: number
  evidence_ids?: string[]
}
type Recent = Scoped & { summary: string; occurred_at: string; id: string }
interface Briefing {
  recent_memories?: Recent[]
  impressions?: Recent[]
  timeline?: (Scoped & {
    topic?: string
    summary: string
    steps?: { date: string; label: string; text: string }[]
  })[]
  mental_models?: (Scoped & { title: string; markdown_content: string; updated_at: string })[]
  key_facts?: (Scoped & { content: string; id: string })[]
  archive_reviews?: (Scoped & {
    record_code: string
    sessions: number
    sources?: { excerpt: string; occurred_at: string; predates_version: boolean }[]
  })[]
  dead_ends?: Experience[]
  practices?: Habit[]
  practice_trials?: Trial[]
  continuity_degraded?: boolean
  practice_degraded?: boolean
  review_degraded?: boolean
}
const allScopes: Options = [['', '全部情境'], ...scopes]
const types: Options = [
  ['graveyard', '失败经验'],
  ['rule', '行动规则'],
  ['judgment', '判断依据'],
]
const occasions: Options = [
  ['resume', '接续旧话题时'],
  ['decision', '准备给出建议时'],
  ['finish', '事情告一段落时'],
  ['correction', '收到纠正时'],
]
const methods: Options = [
  ['check_context', '核对上次结论和这次的条件'],
  ['verify_result', '区分已尝试和已验证的结果'],
  ['seek_exception', '寻找可能改变判断的反例'],
  ['review_impression', '按当下表达复核对对方的印象'],
  ['find_thread', '检查上次未完成的事是否值得继续'],
]
const states = { trying: '试用中', kept: '已保留', review: '待复核' }
const intensities: Options = [
  ['off', '关闭'],
  ['brief', '简短提醒'],
  ['guided', '具体步骤'],
]
const habits = [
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

export function experienceText(row: Experience) {
  return [
    ['适用情形', row.trigger_condition],
    ['试过的做法', row.abandoned_approach],
    ['失败原因', row.failure_reason],
    ['有效替代方案', row.working_alternative],
    ['行动建议', row.guidance_body],
  ]
    .filter(([, value]) => value)
    .map(([key, value]) => '### ' + key + '\n\n' + value)
    .join('\n\n')
}

function Rules() {
  const [q0] = useParam('q')
  const [query, setQuery] = useState(q0)
  const [scope, setScope] = useState('')
  const [filter, setFilter] = useState('')
  const [page, setPage] = useState(1)
  const [active, setActive] = useState<Rule>()
  const q = useDebounced(query.trim())
  const params = new URLSearchParams({ scope, filter, q, page: String(page) })
  const { data, reload, ...state } = useLoad(
    () => api<{ items: Rule[]; has_more: boolean }>('/experience?' + params),
    [q, scope, filter, page],
  )
  return (
    <Panel>
      <Toolbar>
        <Search
          value={query}
          onChange={(v) => {
            setQuery(v)
            setPage(1)
          }}
          placeholder="搜索经验、失败原因或替代方案"
        />
        <FilterChips
          label="经验类型"
          options={[['', '全部类型'], ...types]}
          value={filter}
          onChange={(v) => {
            setFilter(v)
            setPage(1)
          }}
        />
        <FilterChips
          label="情境"
          options={allScopes}
          value={scope}
          onChange={(v) => {
            setScope(v)
            setPage(1)
          }}
        />
      </Toolbar>
      <State {...state} retry={reload}>
        {data && (
          <>
            {!data.items.length && <Empty title="没有符合条件的经验" />}
            <div className="list">
              {data.items.map((r, i) => (
                <Row
                  key={i}
                  title={preview(r.title) || choices(types, r.rule_kind)}
                  description={preview(r.trigger_condition || r.guidance_body || r.failure_reason || '')}
                  meta={
                    <>
                      <Tag tone={r.rule_kind === 'graveyard' ? 'amber' : 'blue'}>
                        {choices(types, r.rule_kind)}
                      </Tag>
                      <span>{scopeName(r.scope_domain)}</span>
                      <span>{when(r.created_at)}</span>
                    </>
                  }
                  aside={choices(
                    trustStates,
                    r.trust_state,
                    r.trust_state === 'rejected' ? '已驳回' : '待核对',
                  )}
                  onClick={() => setActive(r)}
                />
              ))}
            </div>
            <Pager page={page} hasNext={data.has_more} onChange={setPage} />
          </>
        )}
      </State>
      {active && (
        <Modal
          title={preview(active.title) || choices(types, active.rule_kind)}
          onClose={() => setActive(undefined)}
        >
          <div className="inline muted small">
            <Tag>{scopeName(active.scope_domain)}</Tag>
            {when(active.created_at)}
            {active.recurrence_sessions > 0 && <span>在 {active.recurrence_sessions} 次对话中出现</span>}
          </div>
          <Rich text={experienceText(active)} />
        </Modal>
      )}
    </Panel>
  )
}

interface Entry {
  group: string
  label: string
  text: string
  scope?: string
  stamp?: string
  link?: { route: string; id: string }
}
export function briefingItems(data: Briefing): Entry[] {
  const recent = (items: Recent[] = [], group: string) =>
    items.map((r) => ({
      group,
      label: group,
      text: r.summary,
      scope: r.scope_domain,
      stamp: r.occurred_at,
      link: { route: 'memories', id: r.id },
    }))
  return [
    ...recent(data.recent_memories, '近期记忆'),
    ...(data.timeline || []).map((t) => ({
      group: '时间线',
      label: t.topic || '事情经过',
      scope: t.scope_domain,
      text: [t.summary, ...(t.steps || []).map((s) => '### ' + s.date + ' ' + s.label + '\n' + s.text)].join(
        '\n\n',
      ),
    })),
    ...recent(data.impressions, '暂时印象'),
    ...(data.mental_models || []).map((m) => ({
      group: '心智模型',
      label: m.title,
      text: m.markdown_content,
      scope: m.scope_domain,
      stamp: m.updated_at,
    })),
    ...(data.key_facts || []).map((f) => ({
      group: '关键事实',
      label: '关键事实',
      text: f.content,
      scope: f.scope_domain,
      link: { route: 'memories', id: f.id },
    })),
    ...(data.dead_ends || []).map((r) => ({ group: '失败经验', label: r.title, text: experienceText(r) })),
    ...(data.archive_reviews || []).map((r) => ({
      group: '档案复核',
      label: '建议复核档案 ' + r.record_code,
      scope: r.scope_domain,
      link: { route: 'archives', id: r.record_code },
      text: [
        '有 ' + r.sessions + ' 次相关对话，需核对档案是否仍然准确。',
        ...(r.sources || []).map(
          (s) =>
            '### ' + when(s.occurred_at) + (s.predates_version ? '（早于当前版本）' : '') + '\n' + s.excerpt,
        ),
      ].join('\n\n'),
    })),
  ]
}

function Brief() {
  const [scope, setScope] = useState('')
  const [query, setQuery] = useState('')
  const [topic, setTopic] = useState('')
  const [group, setGroup] = useState('')
  const [active, setActive] = useState<Entry>()
  const { data, reload, ...state } = useLoad(
    () =>
      mcp<Briefing>('memory_briefing', {
        ...(topic && { topic }),
        ...(scope && { scopes: scope.split(',') }),
      }),
    [scope, topic],
  )
  const items = data ? briefingItems(data) : []
  const groups: Options = Array.from(new Set(items.map((i) => i.group)), (k) => [k, k])
  const apply = () => {
    setGroup('')
    if (query.trim() === topic) reload()
    else setTopic(query.trim())
  }
  return (
    <Panel title="记忆简报">
      <Toolbar>
        <Search
          value={query}
          onChange={setQuery}
          onSubmit={apply}
          placeholder="输入主题，查看相关记忆与整理建议"
        />
        <FilterChips
          label="情境"
          options={allScopes}
          value={scope}
          onChange={(v) => {
            setGroup('')
            setScope(v)
          }}
        />
        <Button variant="primary" onClick={apply}>
          查看简报
        </Button>
      </Toolbar>
      <State {...state} retry={reload}>
        {data && (
          <>
            <div className="inline">
              <FilterChips
                label="简报内容"
                value={group}
                onChange={setGroup}
                options={[['', '全部内容'], ...groups]}
              />
              <span className="muted small">
                {topic
                  ? '围绕「' + topic + '」整理，保留常用事实与失败提醒。'
                  : '新会话可参考的部分记忆。印象会随新经历调整。'}
              </span>
            </div>
            {(data.review_degraded || data.continuity_degraded) && (
              <div className="inline">
                <Tag tone="amber">部分内容未能读取</Tag>
                <Button onClick={reload}>重试</Button>
              </div>
            )}
            <Paged
              key={[scope, group, topic].join('|')}
              items={items.filter((i) => matchesFilter(group, i.group))}
            >
              {(item, i) => (
                <Row
                  key={i}
                  title={preview(item.label)}
                  description={preview(item.text)}
                  onClick={() => setActive(item)}
                  meta={
                    <>
                      {item.label !== item.group && <Tag>{item.group}</Tag>}
                      {item.scope && scopeName(item.scope)}
                      {item.stamp && <span>{when(item.stamp)}</span>}
                    </>
                  }
                />
              )}
            </Paged>
          </>
        )}
      </State>
      {active && (
        <Modal
          title={active.label}
          onClose={() => setActive(undefined)}
          footer={
            active.link && (
              <Button variant="primary" onClick={() => go(active.link!.route, { id: active.link!.id })}>
                查看原文
              </Button>
            )
          }
        >
          {active.group === '暂时印象' && <Tag tone="amber">仅供参考，随时可修正</Tag>}
          <Rich text={active.text} />
        </Modal>
      )}
    </Panel>
  )
}

function Habits({ items, reload }: { items: Habit[]; reload: () => void }) {
  const [active, setActive] = useState<(typeof habits)[number]>()
  const [level, setLevel] = useState('')
  const { error, busy, save } = useSave()
  const current = items.find((p) => p.habit === active?.key)
  async function update() {
    if (!active) return ''
    await mcp('set_practice', {
      habit: active.key,
      intensity: level,
      expected_revision: current?.revision || 0,
    })
    setActive(undefined)
    reload()
    return '已更新习惯提醒'
  }
  return (
    <Panel title="日常习惯">
      <p className="muted">这些提醒会出现在后续新会话的记忆简报中，对全部情境生效。</p>
      <div className="list">
        {habits.map((item) => {
          const value = items.find((p) => p.habit === item.key)?.intensity || 'off'
          return (
            <Row
              key={item.key}
              icon={<item.icon />}
              title={item.name}
              description={item.summary}
              aside={<Tag tone={value === 'off' ? 'gray' : 'mint'}>{choices(intensities, value)}</Tag>}
              onClick={() => {
                setActive(item)
                setLevel(value)
              }}
            />
          )
        })}
      </div>
      {active && (
        <Modal
          title={active.name}
          onClose={() => setActive(undefined)}
          footer={
            <Button
              variant="primary"
              disabled={busy || level === (current?.intensity || 'off')}
              onClick={() => save(update)}
            >
              保存提醒
            </Button>
          }
        >
          <Rich text={active.summary} />
          {current?.prompt && (
            <div className="id-inset">
              <strong>当前提醒</strong>
              <Rich
                text={current.prompt
                  .replace('用 link_memory 的 continues 从', '从')
                  .replace(
                    '有实际验证才把经历用 supports 或 challenges 连到经验。',
                    '有实际验证才标注这段经历支持还是挑战旧经验。',
                  )
                  .replace('确认修正后再用 corrects。', '确认修正后再关联新旧经验。')
                  .replace('用 memory_briefing 查主题', '按主题查简报')}
              />
            </div>
          )}
          <Field label="提醒方式">
            <select value={level} onChange={(e) => setLevel(e.target.value)}>
              {intensities.map(([key, label]) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          {error}
        </Modal>
      )}
    </Panel>
  )
}

function EvidencePicker({ trial, select }: { trial: Trial; select: (episode: Episode) => void }) {
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(1)
  const q = useDebounced(query.trim())
  const size = 6
  const params = new URLSearchParams({
    view: 'episodes',
    trial: trial.trial_id,
    scope: trial.scope_domain,
    limit: String(size),
    offset: String((page - 1) * size),
    q,
  })
  const { data, reload, ...state } = useLoad(
    () => api<Snapshot>('/memories?' + params),
    [trial.trial_id, q, page],
  )
  return (
    <>
      <Toolbar>
        <Search
          value={query}
          onChange={(v) => {
            setQuery(v)
            setPage(1)
          }}
          placeholder="按正文查找本轮试用的结果"
        />
      </Toolbar>
      <State {...state} retry={reload}>
        {data && (
          <>
            {!data.episodes.length && (
              <Empty title="暂无可引用的结果">
                需要同一情境、本轮试用期间的已确认记忆或经验，且允许主动提起。
              </Empty>
            )}
            <div className="list">
              {data.episodes.map((e) => (
                <Row
                  key={e.episode_id}
                  title={when(e.occurred_at)}
                  description={preview(e.summary_text)}
                  onClick={() => select(e)}
                />
              ))}
            </div>
            <Pager page={page} size={size} onChange={setPage} hasNext={data.has_more} />
          </>
        )}
      </State>
    </>
  )
}

function Evidence({ ids }: { ids: string[] }) {
  const { data, reload, ...state } = useLoad(() => Promise.all(ids.map(detail)), [ids])
  return (
    <State {...state} retry={reload}>
      {data?.map((item, i) => (
        <div className="id-inset" key={i}>
          <Rich text={item ? content(item) : '这条记忆已不可用'} />
        </div>
      ))}
    </State>
  )
}

type Operation = 'start' | 'adjust' | 'observe' | 'keep' | 'drop'
const verbs = {
  start: '开始试用',
  adjust: '开始新一轮',
  observe: '记录反馈',
  keep: '保留习惯',
  drop: '停止使用',
}
const routine = (t: Trial) => choices(occasions, t.occasion) + '，' + choices(methods, t.method) + '。'

function TrialEditor({
  trial,
  used,
  close,
  reload,
}: {
  trial?: Trial
  used: Trial[]
  close: () => void
  reload: () => void
}) {
  const [op, setOp] = useState<Operation | ''>(trial ? '' : 'start')
  const [scope, setScope] = useState(trial?.scope_domain || 'general')
  const [occasion, setOccasion] = useState(trial?.occasion || 'resume')
  const [method, setMethod] = useState(trial?.method || 'check_context')
  const [days, setDays] = useState('7')
  const [result, setResult] = useState('helpful')
  const [evidence, setEvidence] = useState<Episode>()
  const { busy, error, save } = useSave()
  const full = !trial && used.filter((t) => t.scope_domain === scope).length >= 2
  const disabled =
    busy ||
    full ||
    (op === 'observe' && !evidence) ||
    ((op === 'start' || op === 'adjust') && (!Number.isInteger(+days) || +days < 1 || +days > 30))
  async function submit(action: Operation) {
    if (action === 'drop' && !(await ask('停止使用这项习惯？', '后续简报将不再提醒，已记录的记忆会保留。')))
      return ''
    if (
      action === 'adjust' &&
      !(await ask('开始新一轮试用？', '会重新统计本轮反馈，之前的结果保留在原有记录中。'))
    )
      return ''
    await mcp('practice_trial', {
      operation: action,
      scope_domain: scope,
      expected_revision: trial?.revision || 0,
      ...(trial && { trial_id: trial.trial_id }),
      ...(action === 'start' || action === 'adjust' ? { occasion, method, days: +days } : {}),
      ...(action === 'observe' && evidence ? { result, evidence_id: evidence.episode_id } : {}),
    })
    close()
    reload()
    return '试用记录已更新'
  }
  return (
    <Modal
      title={op ? verbs[op] : '试用详情'}
      onClose={close}
      footer={
        op ? (
          <>
            {trial && <Button onClick={() => setOp('')}>返回</Button>}
            <Button variant="primary" disabled={disabled} onClick={() => save(() => submit(op))}>
              {verbs[op]}
            </Button>
          </>
        ) : (
          trial && (
            <>
              <Button variant="danger" disabled={busy} onClick={() => save(() => submit('drop'))}>
                停止使用
              </Button>
              <Button disabled={busy} onClick={() => setOp('adjust')}>
                调整方法
              </Button>
              {trial.status === 'trying' && (
                <Button variant="primary" disabled={busy} onClick={() => setOp('observe')}>
                  记录反馈
                </Button>
              )}
              {trial.status === 'review' && (
                <Button
                  variant="primary"
                  disabled={busy || !trial.helpful}
                  onClick={() => save(() => submit('keep'))}
                >
                  保留习惯
                </Button>
              )}
            </>
          )
        )
      }
    >
      {trial && (
        <>
          <div className="inline">
            <Tag>{scopeName(trial.scope_domain)}</Tag>
            <Tag tone="mint">{states[trial.status]}</Tag>第 {trial.round} 轮
          </div>
          <p>{routine(trial)}</p>
          {!op && (
            <>
              <div className="muted">本轮结束于 {when(trial.ends_at)}</div>
              <div className="inline">
                <Tag tone="mint">有帮助 {trial.helpful}</Tag>
                <Tag>有利有弊 {trial.mixed}</Tag>
                <Tag tone="amber">没帮助 {trial.unhelpful}</Tag>
              </div>
              {trial.status === 'review' && !trial.helpful && (
                <p className="muted">缺少仍可核查的正面反馈。可调整方法，重新试用。</p>
              )}
              {!!trial.evidence_ids?.length && (
                <>
                  <strong>最近的反馈依据</strong>
                  <Evidence ids={trial.evidence_ids} />
                </>
              )}
            </>
          )}
        </>
      )}
      {(op === 'start' || op === 'adjust') && (
        <>
          {!trial && (
            <Field
              label="在哪种情境使用"
              hint={full ? '此情境已使用两项习惯，请先复核已有试用。' : '每种情境最多保留两项。'}
            >
              <select value={scope} onChange={(e) => setScope(e.target.value)}>
                {scopes.map(([k, v]) => (
                  <option value={k} key={k}>
                    {v}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="什么时候提醒">
            <select value={occasion} onChange={(e) => setOccasion(e.target.value)}>
              {occasions.map(([k, v]) => (
                <option value={k} key={k}>
                  {v}
                </option>
              ))}
            </select>
          </Field>
          <Field label="具体做法">
            <select value={method} onChange={(e) => setMethod(e.target.value)}>
              {methods.map(([k, v]) => (
                <option value={k} key={k}>
                  {v}
                </option>
              ))}
            </select>
          </Field>
          <Field label="试用天数" hint="可选 1 到 30 天。到期后需要有帮助的反馈才能保留。">
            <input type="number" min={1} max={30} value={days} onChange={(e) => setDays(e.target.value)} />
          </Field>
        </>
      )}
      {op === 'observe' && trial && (
        <>
          <Field label="这次尝试效果如何">
            <select value={result} onChange={(e) => setResult(e.target.value)}>
              <option value="helpful">有帮助</option>
              <option value="mixed">有利有弊</option>
              <option value="unhelpful">没帮助</option>
            </select>
          </Field>
          <strong>反馈依据</strong>
          {evidence ? (
            <>
              <Rich text={evidence.summary_text} />
              <Button onClick={() => setEvidence(undefined)}>重新选择</Button>
            </>
          ) : (
            <EvidencePicker trial={trial} select={setEvidence} />
          )}
        </>
      )}
      {error}
    </Modal>
  )
}

function Trials({ items, reload }: { items: Trial[]; reload: () => void }) {
  const [active, setActive] = useState<Trial | 'new'>()
  const [scope, setScope] = useState('')
  return (
    <Panel
      title="情境试用"
      actions={
        <Button variant="primary" onClick={() => setActive('new')}>
          <Plus />
          试用新习惯
        </Button>
      }
    >
      <Toolbar>
        <FilterChips label="试用情境" value={scope} onChange={setScope} options={allScopes} />
        <span className="muted small">用真实结果记录反馈，到期再决定是否保留。</span>
      </Toolbar>
      <Paged
        key={scope}
        items={items.filter((t) => matchesFilter(scope, t.scope_domain))}
        empty="这个范围内还没有试用记录"
      >
        {(t) => (
          <Row
            key={t.trial_id}
            title={routine(t)}
            description={'第 ' + t.round + ' 轮，结束于 ' + when(t.ends_at)}
            meta={scopeName(t.scope_domain)}
            aside={<Tag tone={t.status === 'review' ? 'amber' : 'mint'}>{states[t.status]}</Tag>}
            onClick={() => setActive(t)}
          />
        )}
      </Paged>
      {active && (
        <TrialEditor
          trial={active === 'new' ? undefined : active}
          used={items}
          close={() => setActive(undefined)}
          reload={reload}
        />
      )}
    </Panel>
  )
}

function PracticeSetup({ trials }: { trials: boolean }) {
  const { data, reload, ...state } = useLoad(() => mcp<Briefing>('memory_briefing'), [trials])
  const degraded = trials ? data?.continuity_degraded : data?.practice_degraded
  return (
    <State
      {...state}
      error={degraded ? '未能读取最新习惯，重新读取后才能修改。' : state.error}
      retry={reload}
    >
      {data &&
        (trials ? (
          <Trials items={data.practice_trials || []} reload={reload} />
        ) : (
          <Habits items={data.practices || []} reload={reload} />
        ))}
    </State>
  )
}

export default function Practice() {
  const [tab, setTab] = useParam('tab', 'briefing')
  const [revision, refresh] = useState(0)
  return (
    <Page
      title="经验与习惯"
      actions={
        <Button onClick={() => refresh((n) => n + 1)}>
          <RefreshCw />
          刷新
        </Button>
      }
    >
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          ['briefing', '记忆简报'],
          ['rules', '经验库'],
          ['habits', '日常习惯'],
          ['trials', '情境试用'],
        ]}
      />
      {tab === 'rules' ? (
        <Rules key={revision} />
      ) : tab === 'briefing' ? (
        <Brief key={revision} />
      ) : (
        <PracticeSetup key={revision} trials={tab === 'trials'} />
      )}
    </Page>
  )
}
