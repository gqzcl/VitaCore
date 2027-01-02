import { describe, expect, it } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { briefingItems, experienceText } from './Practice'
import { Rich } from './ui'

describe('认知与成长', () => {
  it('复盘保留可追溯的记忆来源和心境线索', () => {
    const [entry] = briefingItems({
      recent_memories: [
        {
          id: 'a',
          tier: 'hot',
          focus: '心境线索',
          nightly_focus: true,
          occurred_at: '2027-01-01',
          scope_domain: 'work',
          summary: '明确表达的感受',
        },
      ],
    })
    expect(entry.group).toBe('心境线索')
    expect(entry.label).toBe('心境线索 · 夜间整理')
    expect(entry.link).toEqual({ route: 'memories', id: 'a' })
  })
  it('区分热记忆与温记忆，置顶认知可以追溯', () => {
    const base = { occurred_at: '2027-01-01', scope_domain: 'work', summary: '已验证' }
    const rows = briefingItems({
      recent_memories: [
        { ...base, tier: 'hot', id: 'a' },
        { ...base, tier: 'warm', id: 'b' },
      ],
      mental_models: [
        {
          model_page_id: 'm',
          title: '判断',
          scope_domain: 'work',
          markdown_content: '依据',
          updated_at: '2027-01-01',
        },
      ],
    })
    expect(rows.map((x) => x.label)).toEqual(['近 7 天', '近 30 天补充', '判断'])
    expect(rows[2].link).toEqual({ route: 'growth', id: 'm' })
  })
  it('简报按内容分类，链接保留在导航参数，正文无内部编号', () => {
    const id = 'internalId'
    const items = briefingItems({
      impressions: [{ id, summary: '需要继续核实', scope_domain: 'work', occurred_at: '2026-01-01' }],
      key_facts: [{ id, content: '已经核实', scope_domain: 'work' }],
      timeline: [
        { summary: '经过摘要', scope_domain: 'work', steps: [{ date: '昨天', label: '结果', text: '通过' }] },
      ],
      archive_reviews: [
        {
          record_code: '计划-01',
          scope_domain: 'work',
          sessions: 2,
          sources: [{ excerpt: '相关经历', occurred_at: '2026-01-02', predates_version: true }],
        },
      ],
    })
    expect(items.map((i) => i.group)).toEqual(['时间线', '暂时印象', '关键事实', '档案复核'])
    expect(items[0].text).toContain('经过摘要')
    expect(items[0].text).toContain('通过')
    expect(items[1].link).toEqual({ route: 'memories', id })
    expect(items[3].text).toContain('早于当前版本')
    expect(items[3].text).toContain('相关经历')
    expect(items[3].link).toEqual({ route: 'archives', id: '计划-01' })
    expect(items.map((i) => i.text).join('')).not.toContain(id)
    expect(briefingItems({})).toEqual([])
  })

  it('只呈现实际记录过的条件、原因、建议和替代方案', () => {
    const text = experienceText({
      title: '报告',
      trigger_condition: '出现故障',
      failure_reason: '漏了**核对**',
      working_alternative: '重新核对',
    })
    const html = renderToStaticMarkup(<Rich text={text} />)
    expect(html).toContain('<h3>适用情形</h3>')
    expect(html).toContain('<strong>核对</strong>')
    expect(html).toContain('重新核对')
    expect(html).not.toMatch(/试过的做法|行动建议|failure_reason/)
  })
})
