import { renderToStaticMarkup } from 'react-dom/server'
import { describe, it, expect } from 'vitest'
import { excerpt, sourceOf } from './Originals'
import { corrections } from './MemoriesTimeline'
import type { Episode } from './MemoriesData'
import { projection } from './Retention'
import { Rich } from './ui'

describe('原文与出处', () => {
  it('压缩长片段时保留关键词和上下文，清理行内标题', () => {
    const hit = {
      path: '/kb/tech/A.md',
      record_ref: 'A',
      kind: 'kb',
      scope_domain: 'work',
      snippet: '星'.repeat(60) + ' ## 观测日志 月亮' + '海'.repeat(100),
    }
    const html = renderToStaticMarkup(<>{excerpt(hit, '月亮')}</>)
    expect(html).toContain('观测日志 <mark>月亮</mark>')
    expect(html).not.toContain('##')
    expect(html.length).toBeLessThan(110)
  })
  it('还原会话名称，档案日志使用所属档案与目标日志', () => {
    const hit = {
      path: '/sessions/work%2Fnotes%20a.md',
      kind: 'session_turn',
      scope_domain: 'work',
      record_ref: 'id',
      snippet: '原话',
    }
    expect(sourceOf(hit, '原话')).toEqual(['sessions', { id: 'work/notes a', match: '原话' }])
    expect(sourceOf({ ...hit, kind: 'kb_entry', path: '/kb/tech/KB-12.md' }, '原话')).toEqual([
      'archives',
      { id: 'KB-12', entry: 'id' },
    ])
    expect(sourceOf({ ...hit, kind: 'mental_model' }, '原话')).toEqual([
      'growth',
      { tab: 'models', topic: 'id', scope: 'work' },
    ])
  })
  it('只在阅读档案时将正文引用转成入口，保留代码和链接', () => {
    const text = '详见 [[KB-12]] **[[AB23]]**。 `[[CODE]]` [看这里](https://example.org)'
    const html = renderToStaticMarkup(<Rich text={text} onArchive={() => {}} />)
    expect(html.match(/inline-reference/g)).toHaveLength(2)
    expect(html).toContain('<code>[[CODE]]</code>')
    expect(html).toContain('href="https://example.org"')
    expect(renderToStaticMarkup(<Rich text={text} />)).toContain('[[KB-12]]')
  })
})
describe('记忆变化', () => {
  it('上次访问是起点，置顶仍会降低优先级', () => {
    const e = {
      last_accessed_at: '2026-01-01T00:00:00Z',
      recall_count: 0,
      importance_score: 0,
      arousal_score: 0,
      contradiction_cnt: 0,
    } as Episode
    const now = Date.parse('2026-01-02T00:00:00Z')
    expect(projection(e, now)).toEqual({
      age: 1,
      strength: 7,
      fade: -Math.log(0.25) * 7,
      archive: -Math.log(0.08) * 7,
    })
    expect(projection({ ...e, is_pinned: true }, now)).toMatchObject({
      archive: null,
      fade: -Math.log(0.25) * 7,
    })
    expect(projection({ ...e, contradiction_cnt: 4 }, now)?.strength).toBe(1)
    expect(projection({ ...e, last_accessed_at: '' }, now)).toBeUndefined()
  })
  it('按明确的修正关系排序，跳过分叉、循环、缺失与普通关联', () => {
    const nodes = ['a', 'b', 'c', 'd'].map((id) => ({
      id,
      kind: 'fact',
      summary: id,
      recorded_at: '',
      occurred_at: '',
      scope: 'work',
    }))
    const link = (from: string, to: string, relation = 'corrects') => ({ from, to, relation })
    const check = (...links: ReturnType<typeof link>[]) =>
      corrections({ nodes, links, total: 4, has_more: false }).map((group) => group.map((n) => n.id))
    expect(check(link('c', 'b'), link('b', 'a'), link('d', 'a', 'supports'))).toEqual([['a', 'b', 'c']])
    expect(check(link('b', 'a'), link('c', 'b'), link('d', 'b'))).toEqual([])
    expect(check(link('b', 'a'), link('a', 'b'))).toEqual([])
    expect(check(link('b', 'a'), link('e', 'b'))).toEqual([])
  })
})
