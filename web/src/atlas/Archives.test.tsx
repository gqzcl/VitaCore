import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import {
  blankFilters,
  changedContent,
  excerpt,
  pageSize,
  readBundle,
  searchParams,
  type Content,
} from './ArchiveData'
import { Contents } from './ArchiveKit'

describe('档案查询', () => {
  it('翻页保留实际搜索方式、标签、属性和日期', () => {
    const page = searchParams(
      {
        ...blankFilters,
        query: ' 手册 ',
        mode: 'hybrid',
        category: 'tech',
        fields: { importance: '0', owner: '' },
        tags: '研发，项目, 研发',
        from: '2026-08-15',
        to: '2026-08-16',
      },
      false,
      3,
      'lexical',
    )
    expect(page).toMatchObject({
      query: '手册',
      search_mode: 'lexical',
      category_slug: 'tech',
      tags: ['研发', '项目'],
      metadata_filters: { importance: '0' },
      offset: 2 * pageSize,
      include_body: false,
    })
    expect(page.metadata_filters).not.toHaveProperty('owner')
    expect(page.updated_after).toBe(new Date(2026, 7, 15).toISOString())
    expect(page.updated_before).toBe(new Date(2026, 7, 16, 23, 59, 59, 999).toISOString())
  })

  it('浏览回收站时不发送无效搜索方式，直接取回正文', () => {
    const page = searchParams(blankFilters, true, 2, 'browse')
    expect(page.search_mode).toBeUndefined()
    expect(page).toMatchObject({ offset: pageSize, include_body: true, deleted_mode: 'only_deleted' })
  })

  it('只提交修改后的字段，允许清空摘要', () => {
    const original: Content = {
      title: '草案',
      category_slug: 'notes',
      body_markdown: '说明',
      summary: '摘要',
      tags: ['想法'],
      scope_domain: 'work',
      metadata: { owner: '读者' },
      status: 'draft',
    }
    const patch = changedContent(original, { ...original, summary: '', tags: ['想法'], status: 'active' })
    expect(patch.map(([key]) => key)).toEqual(['status', 'summary'])
  })
})

describe('档案内容', () => {
  it('展示正文和附加说明，忽略外部图片与不安全链接', () => {
    const html = renderToStaticMarkup(
      <Contents
        record={{
          title: '读书笔记',
          summary: '**上卷**',
          metadata: { 场景: ['室内', '室外'] },
          body_markdown: '# 阅读\n\n[链接](javascript:alert) ![外部图片](https://example.invalid/image.png)',
        }}
      />,
    )
    expect(html).toContain('<strong>上卷</strong>')
    expect(html).toContain('室内、室外')
    expect(html).toContain('<h1>阅读</h1>')
    expect(html).not.toMatch(/<img|javascript:|example.invalid/)
    expect(excerpt('## 阅读 **上卷** [笔记](https://example.invalid)')).toBe('阅读 上卷 笔记')
  })

  it('从导出包提取正文与关联，忽略文件自带的操作参数', () => {
    const untrusted = JSON.parse(
      JSON.stringify({
        tenant_id: 'outside',
        dry_run: false,
        actor: 'unknown',
        on_conflict: 'update',
        categories: [{ slug: ' NOTES ', name: '笔记', code_prefix: 'NOTE', tenant_id: 'outside' }],
        records: [
          {
            record: {
              title: '地理',
              body_markdown: '山水',
              metadata: { 区域: '江南' },
              tenant_id: 'outside',
              source_actor: 'unknown',
            },
            outgoing_links: [{ peer_record_code: 'NOTE-1010' }],
          },
        ],
      }),
    )
    const snapshot = readBundle(untrusted)
    expect(snapshot.categories[0].slug).toBe('notes')
    expect(snapshot.items[0]).toMatchObject({
      title: '地理',
      metadata: { 区域: '江南' },
      related_codes: ['NOTE-1010'],
    })
    expect(JSON.stringify(snapshot)).not.toMatch(/outside|dry_run|unknown|on_conflict/)
    expect(() => readBundle({ records: [] })).toThrow()
  })
})
