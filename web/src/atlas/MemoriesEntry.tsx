import { Retention } from './Retention'
import { useState } from 'react'
import { Clock3, MessagesSquare, PencilLine, Pin, Trash2 } from 'lucide-react'
import { api, mcp } from './api'
import {
  ask,
  Button,
  Empty,
  Field,
  go,
  Modal,
  notify,
  Pager,
  Panel,
  Rich,
  scopeName,
  scopes,
  Select,
  State,
  Tag,
  useLoad,
  when,
} from './ui'
import {
  asInstant,
  channels,
  choices,
  content,
  detail,
  editedTemplate,
  factSubject,
  factValue,
  kinds,
  localDate,
  policies,
  predicates,
  trustStates,
  useWrite,
  visibleSource,
  type People,
  type RecordItem,
} from './MemoriesData'

type Close = { close: () => void; refresh: () => void }

export function ForgetText({ close, refresh }: Close) {
  const [scope, setScope] = useState('')
  const [text, setText] = useState('')
  const [reason, setReason] = useState('')
  const { busy, run } = useWrite()
  const submit = () =>
    run(async () => {
      const claim = text.trim()
      if (!scope || !claim) return
      if (
        !(await ask(
          '遗忘所有匹配的记录？',
          '「' +
            scopeName(scope) +
            '」中包含“' +
            claim +
            '”的记忆、事实和经历会被移除。即使现在没有匹配项，未来也会阻止相近内容写入。此操作无法撤回。',
        ))
      )
        return
      const result = await mcp<{ episodes_forgotten: number; edges_rejected: number }>('memory_forget', {
        claim,
        scope_domain: scope,
        reason: reason.trim(),
      })
      notify(
        '已启用遗忘保护，移除 ' +
          result.episodes_forgotten +
          ' 条记忆和 ' +
          result.edges_rejected +
          ' 条事实。',
      )
      refresh()
      close()
    })
  return (
    <Modal
      title="按内容遗忘"
      onClose={close}
      footer={
        <>
          <Button onClick={close} disabled={busy}>
            取消
          </Button>
          <Button variant="danger" onClick={submit} disabled={busy || !scope || !text.trim()}>
            遗忘匹配内容
          </Button>
        </>
      }
    >
      <div>输入一段确切的原文，移除选定情境内包含这段话的所有记忆、事实和经历。来源对话仍会保留。</div>
      <Field label="情境">
        <Select
          label="遗忘范围"
          value={scope}
          onChange={setScope}
          options={[['', '选择一个情境'], ...scopes]}
        />
      </Field>
      <Field label="要遗忘的原文" hint="尽量使用完整句子。词语过短可能误删无关内容。">
        <textarea value={text} onChange={(e) => setText(e.target.value)} rows={4} />
      </Field>
      <Field label="原因（选填）">
        <input value={reason} onChange={(e) => setReason(e.target.value)} />
      </Field>
      <div className="small danger-text">此操作无法撤回，也会阻止以后写入相近内容。</div>
    </Modal>
  )
}
const isPending = (record: RecordItem) => ['candidate', 'quarantined'].includes(record.trust_state)
const needsVerification = (record: RecordItem) =>
  record.trust_state === 'quarantined' ||
  ['external_tool_untrusted', 'system_runtime'].includes(record.source_trust_tier)

export function Trust({ record }: { record: RecordItem }) {
  const state = record.trust_state
  if ('edge_id' in record && record.superseded) return <Tag tone="gray">历史事实</Tag>
  return (
    <Tag tone={state === 'quarantined' ? 'rose' : state === 'candidate' ? 'amber' : 'mint'}>
      {choices(trustStates, state, '未确认')}
    </Tag>
  )
}

export function MemoryDetail({ id, close, refresh }: Close & { id: string }) {
  const { data, loading, error, reload } = useLoad(() => detail(id), [id])
  const [editing, setEditing] = useState(false)
  if (editing && data)
    return <EntryEditor record={data} refresh={refresh} close={close} cancel={() => setEditing(false)} />
  return (
    <Modal title={data && 'edge_id' in data ? '事实详情' : '记忆详情'} onClose={close}>
      <State loading={loading} error={error} retry={reload}>
        {data ? (
          <RecordBody record={data} edit={() => setEditing(true)} close={close} refresh={refresh} />
        ) : (
          <Empty title="这条内容已移除或被新记录取代" />
        )}
      </State>
    </Modal>
  )
}

function RecordBody({ record, edit, close, refresh }: Close & { record: RecordItem; edit: () => void }) {
  const ep = 'episode_id' in record ? record : null
  const fact = 'edge_id' in record ? record : null
  const [quotePage, setQuotePage] = useState(1)
  const [check, setCheck] = useState(false)
  const [reason, setReason] = useState('')
  const [remove, setRemove] = useState(false)
  const [permanent, setPermanent] = useState(true)
  const { busy, run } = useWrite()
  const pending = isPending(record)
  const checkFirst = pending && needsVerification(record)
  const inTimeline =
    !pending &&
    record.disclosure_channel === 'explicit' &&
    ['explicit_ask_only', 'proactive_ok'].includes(record.mention_policy) &&
    (!fact ||
      (!fact.superseded &&
        Date.parse(fact.valid_from) <= Date.now() &&
        (!fact.valid_to || Date.parse(fact.valid_to) > Date.now())))
  const quotes = fact?.source_quotes || []
  const id = ep?.episode_id || fact!.edge_id
  const verb = pending ? '驳回' : '移除'
  const decide = (approve: boolean) =>
    run(async () => {
      if (approve) {
        const effect = fact?.is_exclusive
          ? '同一时段内冲突的旧事实将被替换或提前失效。'
          : '这条记录将转为已确认，可按提及设置参与回忆。'
        if (!(await ask('确认采纳这条' + (fact ? '事实' : '记忆') + '？', effect))) return
      } else if (
        !(await ask(
          '确认' + verb + '这条记录？',
          permanent
            ? '此操作无法撤回。相同或相近的内容也会被阻止再次写入。'
            : '记录将被移除，日后同样的内容可以再次写入。',
        ))
      )
        return
      const action = approve ? 'approve' : 'reject'
      if (fact) {
        await api('/memories/edge', 'PUT', {
          edge_id: id,
          action,
          reason: reason.trim(),
          allow_untrusted_bypass: checkFirst && check && approve,
        })
      } else if (pending || approve) {
        await api('/memories/episode', 'PUT', {
          episode_id: id,
          action,
          reason: reason.trim(),
          create_tombstone: !approve && permanent,
        })
      } else {
        await api(
          '/memories/episode?' +
            new URLSearchParams({ episode_id: id, tombstone: String(permanent), reason: reason.trim() }),
          'DELETE',
        )
      }
      notify(approve ? '已经采纳' : '已' + verb)
      refresh()
      close()
    })
  return (
    <>
      <div className="inline">
        <Tag>{scopeName(record.scope_domain)}</Tag>
        <Trust record={record} />
        {ep?.is_pinned && <Tag tone="amber">已置顶</Tag>}
        <span className="muted small">{visibleSource(record.source_trust_tier)}</span>
      </div>
      <Rich text={content(record)} />
      {ep && <Retention episode={ep} />}
      {fact && (
        <>
          <Panel title={factSubject(fact)}>
            <Rich text={factValue(fact)} />
            <div className="small muted">
              自 {when(fact.valid_from)} 起
              {fact.valid_to ? '，到 ' + when(fact.valid_to) + ' 失效' : '，未设截止时间'}。
            </div>
          </Panel>
          {fact.conflicting_edges?.length ? (
            <Panel title="采纳后会影响以下事实">
              {fact.conflicting_edges.map((other) => (
                <div className="stack" key={other.edge_id}>
                  <Rich text={other.fact_sentence} />
                  <span className="small muted">自 {when(other.valid_from)} 生效</span>
                </div>
              ))}
            </Panel>
          ) : null}
          {quotes.length > 0 && (
            <Panel title="对话原文">
              <Rich text={quotes[quotePage - 1]} />
              {quotes.length > 1 && (
                <Pager page={quotePage} size={1} total={quotes.length} onChange={setQuotePage} />
              )}
            </Panel>
          )}
        </>
      )}
      <div className="small muted">
        {ep && (
          <>
            发生于 {when(ep.occurred_at)}
            <br />
          </>
        )}
        记录于 {when(ep?.created_at || fact?.system_from)}
        {ep && (
          <>
            ，已被回忆 {ep.recall_count} 次
            {ep.contradiction_cnt > 0 && '，遇到 ' + ep.contradiction_cnt + ' 次分歧'}
          </>
        )}
        <br />
        {choices(channels, record.disclosure_channel)} · {choices(policies, record.mention_policy)}
      </div>
      <div className="inline">
        {!pending && !fact?.superseded && (
          <Button onClick={edit}>
            <PencilLine />
            修改
          </Button>
        )}
        {record.source_session_id && !record.source_session_id.startsWith('admin:') && (
          <Button onClick={() => go('sessions', { id: record.source_session_id })}>
            <MessagesSquare />
            来源对话
          </Button>
        )}
        {inTimeline && (
          <Button onClick={() => go('timeline', { id })}>
            <Clock3 />
            查看关联
          </Button>
        )}
      </div>
      {pending && (
        <Panel title="审核">
          {checkFirst && (
            <label className="inline">
              <input type="checkbox" checked={check} onChange={(e) => setCheck(e.target.checked)} />
              我已独立核实这项外部来源的内容
            </label>
          )}
          <div className="inline">
            <Button variant="primary" disabled={busy || (checkFirst && !check)} onClick={() => decide(true)}>
              采纳
            </Button>
            <Button variant="danger" disabled={busy} onClick={() => setRemove(true)}>
              驳回
            </Button>
          </div>
        </Panel>
      )}
      {!pending && !remove && (
        <div>
          <Button variant="danger" onClick={() => setRemove(true)}>
            <Trash2 />
            移除记录
          </Button>
        </div>
      )}
      {remove && (
        <Panel title={verb + '这条记录'}>
          <Field label="原因（选填）">
            <input value={reason} onChange={(e) => setReason(e.target.value)} />
          </Field>
          {ep ? (
            <label className="inline">
              <input type="checkbox" checked={permanent} onChange={(e) => setPermanent(e.target.checked)} />
              阻止相近的内容再次写入
            </label>
          ) : (
            <span className="muted small">这条事实和相近的内容将被阻止再次写入。</span>
          )}
          <div className="inline">
            <Button disabled={busy} onClick={() => setRemove(false)}>
              取消
            </Button>
            <Button variant="danger" disabled={busy} onClick={() => decide(false)}>
              确认{verb}
            </Button>
          </div>
        </Panel>
      )}
    </>
  )
}

function ToneField({ name, value, set }: { name: string; value: number; set: (n: number) => void }) {
  const label = value < 0.3 ? '较低' : value > 0.7 ? '较高' : '适中'
  return (
    <Field label={name + ' · ' + label}>
      <input type="range" min={0} max={1} step={0.01} value={value} onChange={(e) => set(+e.target.value)} />
    </Field>
  )
}

export function EntryEditor({
  record,
  close,
  cancel = close,
  refresh,
}: Close & { record?: RecordItem; cancel?: () => void }) {
  const ep = record && 'episode_id' in record ? record : undefined
  const fact = record && 'edge_id' in record ? record : undefined
  const [kind, setKind] = useState(fact ? 'fact' : 'memory')
  const [text, setText] = useState(record ? content(record) : '')
  const [scope, setScope] = useState(record?.scope_domain || 'general')
  const [channel, setChannel] = useState(record?.disclosure_channel || 'explicit')
  const [policy, setPolicy] = useState(record?.mention_policy || 'proactive_ok')
  const [pinned, setPinned] = useState(!!ep?.is_pinned)
  const [importance, setImportance] = useState(ep?.importance_score ?? 0.5)
  const [arousal, setArousal] = useState(ep?.arousal_score ?? 0.3)
  const [at, setAt] = useState('')
  const [start, setStart] = useState(localDate(fact?.valid_from))
  const [end, setEnd] = useState(localDate(fact?.valid_to))
  const [subject, setSubject] = useState('')
  const [predicate, setPredicate] = useState(fact?.predicate || 'uses_tech')
  const [entity, setEntity] = useState(!!fact?.dst_entity_id)
  const [value, setValue] = useState(fact ? factValue(fact) : '')
  const [reason, setReason] = useState('')
  const [stage, setStage] = useState(false)
  const names = useLoad(() => api<People>('/participants'), [])
  const { busy, run } = useWrite()
  const event = kind === 'event'
  const isFact = kind === 'fact'
  const invalidWindow = !!end && new Date(end) <= (start ? new Date(start) : new Date())
  const future = !record && !isFact && !!at && Date.parse(at) > Date.now()
  const submit = () =>
    run(async () => {
      const summary = ep ? editedTemplate(ep, text.trim(), names.data) : text.trim()
      const target = {
        object_value: value.trim(),
        is_object_entity: entity,
        valid_from: asInstant(start, fact?.valid_from),
        valid_to: asInstant(end, fact?.valid_to),
      }
      const salience = { importance_score: importance, arousal_score: arousal }
      if (stage && record) {
        await mcp('propose_memory_edit', {
          target_table: fact ? 'kg_edges' : 'memory_episodes',
          target_id: fact?.edge_id || ep?.episode_id,
          scope_domain: record.scope_domain,
          proposed_change: fact
            ? { fact_sentence: summary, object_value: target.object_value }
            : { summary_text: summary },
          reason: reason.trim(),
        })
        notify('修订已提交，等待审核')
      } else if (ep) {
        await api('/memories/episode', 'PUT', {
          episode_id: ep.episode_id,
          action: 'update',
          summary_text: text === ep.summary_text ? undefined : summary,
          scope_domain: scope,
          disclosure_channel: channel,
          is_pinned: pinned,
          ...salience,
        })
        notify('记忆已更新')
      } else if (fact) {
        if (
          !(await ask(
            '确认修改事实？',
            fact.is_exclusive
              ? '新内容会替换原记录，并可能改变同一时段内其他事实的有效期。'
              : '新内容将替换当前事实。',
          ))
        )
          return
        await api('/memories/edge', 'PUT', {
          edge_id: fact.edge_id,
          action: 'update',
          fact_sentence: summary,
          scope_domain: scope,
          reason: reason.trim(),
          ...target,
        })
        notify('事实已更新')
      } else {
        // Session IDs distinguish independent events, including ones recorded at the same time.
        const session = 'admin:' + crypto.randomUUID()
        const result = await mcp<{
          blocked_by_tombstone: boolean
          trust_state: string
          conflict_flag?: boolean
          redacted_secrets?: number
        }>('record_insight', {
          kind,
          summary,
          scope_domain: scope,
          session_id: session,
          disclosure_channel: event ? 'explicit' : channel,
          mention_policy: policy,
          ...salience,
          ...(isFact
            ? { subject_entity: subject.trim() || 'User', predicate, ...target }
            : { occurred_at: asInstant(at) }),
        })
        if (result.blocked_by_tombstone) throw new Error('与已遗忘的内容相近，未写入。')
        notify(
          (result.conflict_flag
            ? '与已有事实冲突，已转入待审'
            : event
              ? '经历已写入时间线'
              : '已写入记忆库') + (result.redacted_secrets ? '，已隐藏敏感信息' : ''),
        )
      }
      refresh()
      close()
    })
  const disabled =
    busy ||
    future ||
    !text.trim() ||
    (stage && !reason.trim()) ||
    (isFact && (!value.trim() || (!stage && invalidWindow))) ||
    (!!ep && text !== ep.summary_text && !names.data)
  return (
    <Modal
      title={record ? '修改' + (fact ? '事实' : '记忆') : '写入记忆'}
      onClose={cancel}
      footer={
        <>
          <Button disabled={busy} onClick={cancel}>
            取消
          </Button>
          <Button variant="primary" disabled={disabled} onClick={submit}>
            {busy ? '正在保存…' : stage ? '提交审核' : record ? '保存修改' : '写入'}
          </Button>
        </>
      }
    >
      {!record && (
        <Field
          label="记录类型"
          hint={
            event
              ? '经历会进入时间线，可与其他记录关联。'
              : isFact
                ? '同步保存一条记忆和对应事实。与既有内容冲突时转入待审。'
                : undefined
          }
        >
          <Select
            value={kind}
            onChange={(k) => {
              setKind(k)
              setPolicy(k === 'impression' ? 'explicit_ask_only' : 'proactive_ok')
            }}
            options={kinds.filter(([k]) => ['memory', 'event', 'lesson', 'impression', 'fact'].includes(k))}
            label="记录类型"
          />
        </Field>
      )}
      {record && (
        <label className="inline">
          <input type="checkbox" checked={stage} onChange={(e) => setStage(e.target.checked)} />
          只提议修订正文{fact && '和取值'}，审核后生效
        </label>
      )}
      <Field label="正文">
        <textarea
          rows={6}
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="写下背景、经过或结论…"
        />
      </Field>
      {!!ep && names.error && <State error={names.error} retry={names.reload} />}
      {isFact && (
        <>
          {!fact && (
            <>
              <Field label="关于谁" hint="留空表示本人">
                <input
                  placeholder={names.data?.owner || '本人'}
                  value={subject}
                  onChange={(e) => setSubject(e.target.value)}
                />
              </Field>
              <Field label="描述哪方面">
                <Select value={predicate} onChange={setPredicate} label="事实类型" options={predicates} />
              </Field>
            </>
          )}
          <Field label={fact ? factSubject(fact) : choices(predicates, predicate)}>
            <input value={value} onChange={(e) => setValue(e.target.value)} />
          </Field>
          {!stage && (
            <>
              <label className="inline">
                <input type="checkbox" checked={entity} onChange={(e) => setEntity(e.target.checked)} />
                将这个名称作为独立对象加入关系图谱
              </label>
              <div className="split">
                <Field label="开始生效" hint="留空表示现在">
                  <input type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} />
                </Field>
                <Field label="失效时间" hint="留空表示长期有效">
                  <input type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} />
                </Field>
              </div>
              {invalidWindow && <div className="danger-text">失效时间应晚于开始时间。</div>}
            </>
          )}
          {stage && <div className="small muted">审核通过时新事实生效，不设失效时间。</div>}
        </>
      )}
      {(stage || fact) && (
        <Field label={stage ? '修订原因' : '修订原因（选填）'}>
          <input value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
      )}
      {!stage && (
        <>
          {!record && !isFact && (
            <Field label="发生时间（选填）" hint="留空表示以记录时间为准">
              <input
                type="datetime-local"
                max={localDate(new Date().toISOString())}
                value={at}
                onChange={(e) => setAt(e.target.value)}
              />
            </Field>
          )}
          {future && <div className="danger-text">发生时间不能晚于现在。</div>}
          <Field label="情境">
            <Select label="情境" value={scope} onChange={setScope} options={scopes} />
          </Field>
          {event && (
            <Field label="何时提起">
              <Select
                label="何时提起"
                value={policy}
                onChange={setPolicy}
                options={policies.filter(([k]) => ['explicit_ask_only', 'proactive_ok'].includes(k))}
              />
            </Field>
          )}
          {!event && !fact && (
            <>
              <Field label="使用方式">
                <Select label="使用方式" value={channel} onChange={setChannel} options={channels} />
              </Field>
              {!record && (
                <Field label="何时提起" hint="仅静默参考的内容不会主动引用，部分事实还会受隐私限制。">
                  <Select label="何时提起" value={policy} onChange={setPolicy} options={policies} />
                </Field>
              )}
              <div className="split">
                <ToneField name="重要程度" value={importance} set={setImportance} />
                <ToneField name="情绪强度" value={arousal} set={setArousal} />
              </div>
              {ep && (
                <label className="inline">
                  <input type="checkbox" checked={pinned} onChange={(e) => setPinned(e.target.checked)} />
                  <Pin size={16} />
                  置顶这条记忆
                </label>
              )}
            </>
          )}
        </>
      )}
    </Modal>
  )
}
