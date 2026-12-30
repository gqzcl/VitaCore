import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as transport from './api'
import {
  asInstant,
  changeText,
  detail,
  editedTemplate,
  localDate,
  preview,
  reflectionText,
  renderNames,
  type Episode,
  type People,
  type Proposal,
} from './MemoriesData'
import { Rich } from './ui'

const names: People = {
  owner: '小林',
  agent: '旅人',
  people: [{ id: '01234567-89ab-4cde-9abc-0123456789ab', name: '小林', context: '同事', scope: 'work' }],
}
const token = '{{person·' + names.people[0].id + '}}'

describe('记忆正文', () => {
  it('仅在人物所属情境内展开称呼，区分本人和同名第三人', () => {
    const text = '{{owner}}和' + token + '请{{agent}}提供帮助'
    expect(renderNames(text, 'work', names)).toBe('小林和小林（同事）请旅人提供帮助')
    expect(renderNames(text, 'project', names)).toBe('小林和未确认人物请旅人提供帮助')
  })

  it('保留未编辑部分的绑定，避免给新增文字按名字批量替换', () => {
    const ep = {
      scope_domain: 'work',
      summary_template: '🌙{{owner}}见到了' + token + '和{{agent}}',
      summary_text: '🌙小林见到了小林（同事）和旅人',
    } as Episode
    expect(editedTemplate(ep, '🌙小林请小林通知小林（同事）和旅人', names)).toBe(
      '🌙{{owner}}请小林通知' + token + '和{{agent}}',
    )
    expect(editedTemplate(ep, '🌙小林见到了小林（朋友）和旅人', names)).toBe(
      '🌙{{owner}}见到了小林（朋友）和{{agent}}',
    )
  })

  it('列表展示可读文字，详情渲染标题与强调且不加载外部图片', () => {
    const text = '## 进度\n\n**完成** [说明](https://example.invalid) ![图](https://example.invalid/a.png)'
    expect(preview(text)).toBe('进度 完成 说明 图')
    const html = renderToStaticMarkup(<Rich text={text} />)
    expect(html).toContain('<h2>进度</h2>')
    expect(html).toContain('<strong>完成</strong>')
    expect(html).not.toContain('<img')
  })

  it('编辑时保留原事实时间精度，清空截止日期恢复长期有效', () => {
    const original = '2026-02-04T03:00:43.012345+08:00'
    expect(asInstant(localDate(original), original)).toBe(original)
    expect(asInstant('', original)).toBeUndefined()
  })
})

describe('记忆审核', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })
  it('通过单条详情获取冲突证据，不依赖最近列表', async () => {
    const fact = { edge_id: 'item', fact_sentence: '当前用甲' }
    const candidate = { ...fact, conflicting_edges: [{ fact_sentence: '此前用乙' }] }
    const api = vi
      .spyOn(transport, 'api')
      .mockResolvedValue({ edges: [fact], candidate_facts: [candidate], episodes: [] })
    expect(await detail('item')).toEqual(candidate)
    expect(api).toHaveBeenCalledWith('/memories?view=detail&id=item')
  })

  it('按审核实际生效的顺序选正文，缺少目标或可应用正文时不能采纳', () => {
    const proposal = {
      target_id: 'example',
      target_table: 'kg_edges',
      reason: '核实',
      proposed_change: {
        summary_text: ' ',
        summary: '首选甲',
        fact_sentence: '备用乙',
        object_value: '甲',
        metadata: { debug: 1 },
      },
    } as Proposal
    expect(changeText(proposal)).toEqual({
      target: '事实',
      body: '首选甲',
      reason: '核实',
      value: '甲',
      applies: true,
    })
    expect(changeText({ ...proposal, target_id: undefined }).applies).toBe(false)
    expect(changeText({ ...proposal, proposed_change: { content: { debug: 1 } } })).toMatchObject({
      applies: false,
      body: '',
    })
  })

  it('综合分析显示引用来源和经过，隐藏机器字段与原始时间格式', () => {
    const proposal = {
      target_table: 'mental_models',
      reason: 'evidence-backed reflection',
      proposed_change: {
        topic: '出发',
        markdown_content: '- [1] work · user_explicit · [发生于 2026-08-01T12:00:00Z] 出发',
      },
    } as Proposal
    const change = changeText(proposal)
    expect(change.applies).toBe(true)
    expect(reflectionText(change.body)).toContain('工作 · 本人明确说明')
    expect(reflectionText(change.body)).not.toMatch(/user_explicit|T12:00:00Z/)
  })
})
