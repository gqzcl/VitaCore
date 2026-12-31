import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, credentials, explain, mcp, RequestError, savedKey } from './api'
import { Rich, Pager, FilterChips, matchesFilter, toggleFilter } from './ui'
import { outcomeText, reviewError } from './CodexReview'
import { decisionFor, diaryText, explainProposal, type Proposal } from './Dreams'

const base: Proposal = {
  proposal_id: 'one',
  action_type: 'upsert_mental_model',
  decision: 'pending',
  after_state: { title: '整理', markdown_content: '新正文' },
}
describe('梦境的实际写入后果', () => {
  it('区分审核入口缺失、登录失效和启动结果未知', () => {
    const message = (status: number) => reviewError(new RequestError(status, 'internal'), '启动结果未确认')
    expect(message(404)).toContain('远程访问配置')
    expect(message(403)).toContain('重新登录')
    expect(message(401)).toContain('重新登录')
    expect(message(0)).toBe('启动结果未确认')
  })
  it('显示 Codex 的实际裁决，未提交与空批次分别标记', () => {
    expect(outcomeText({ accepted: 3, rejected: 2 })).toBe('采纳 3 项 · 驳回 2 项')
    expect(outcomeText({ accepted: 0, rejected: 0 })).toBe('空批次已结束')
    expect(outcomeText({ accepted: 0, rejected: 0, issue: '未能安全提交' })).toBe('未能安全提交')
  })
  it('跨页选择只对待审提案生效', () => {
    const rows = Array.from({ length: 12 }, (_, i) => ({
      ...base,
      proposal_id: String(i),
      decision: i === 4 ? 'rejected' : 'pending',
    }))
    expect(decisionFor(rows, new Set(['1', '4', '7', '10', 'expired']))).toEqual({
      accepted: 8,
      rejected: 3,
      params: { action: 'partial_accept', exclude_proposal_ids: ['1', '7', '10'] },
    })
    expect(decisionFor(rows, new Set(rows.map((r) => r.proposal_id))).params).toEqual({ action: 'reject' })
    expect(decisionFor([], new Set()).params).toEqual({ action: 'accept' })
  })
  it('显示新旧正文，隐藏内部字段与被遗忘内容', () => {
    const p = { ...base, before_state: { markdown_content: '原文', embedding: [1, 2, 3] } }
    expect(explainProposal(p)).toMatchObject({ body: '新正文', original: '原文' })
    expect(explainProposal({ ...p, after_state: { redacted: true } }).original).toBe('')
    expect(Object.values(explainProposal(p)).join('')).not.toContain('embedding')
    expect(
      explainProposal(
        { ...base, action_type: 'update_cooccurrence', after_state: { cooccurrence_count: 3 } },
        { id: 'one', first: '海', second: '星' },
      ).body,
    ).toContain('「海」和「星」')
  })
  it('已有经验只更新验证，不替换正文', () => {
    const item = {
      ...base,
      action_type: 'create_l3_rule',
      before_state: { guidance_body: '保留的原文' },
      after_state: { guidance_body: '另一种说法' },
    }
    expect(explainProposal(item).body).toBe('保留的原文')
    expect(diaryText('## Light\n\n3 proposals for duplicates and co-occurrences.')).toContain('3 项去重')
  })
})
describe('阅读与分页', () => {
  it('渲染标题、表格与安全链接，不执行原文中的脚本或加载站外图片', () => {
    const html = renderToStaticMarkup(
      <Rich
        text={
          '# 标题\n\n| 项目 |\n|---|\n| **重点** |\n\n[查看](https://example.org) ![图](https://example.org/img) [不要](javascript:alert)\n\n<script>undesired()</script>'
        }
      />,
    )
    expect(html).toContain('<h1>标题</h1>')
    expect(html).toContain('<table>')
    expect(html).toContain('<strong>重点</strong>')
    expect(html).toContain('noopener noreferrer')
    expect(html).not.toMatch(/javascript:|<script|<img|undesired/)
  })
  it('已知总数和仅有下一页游标时都能正确回退', () => {
    expect(renderToStaticMarkup(<Pager page={1} onChange={() => {}} hasNext={false} />)).toBe('')
    const html = renderToStaticMarkup(<Pager page={2} onChange={() => {}} total={11} />)
    expect(html).toContain('第 2 / 2 页')
    expect(html).toMatch(/aria-label="下一页" disabled/)
  })
})
describe('同源管理连接', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    credentials('')
  })
  it('仅本机显式记住密钥，远程访问不读写存储', async () => {
    const storage = { getItem: vi.fn(), setItem: vi.fn(), removeItem: vi.fn() }
    vi.stubGlobal('location', { hostname: 'admin.example.org' })
    vi.stubGlobal('localStorage', storage)
    vi.resetModules()
    const remote = await import('./api')
    remote.credentials('fixture', true)
    expect(remote.savedKey()).toBe('')
    expect(storage.getItem).not.toHaveBeenCalled()
    expect(storage.setItem).not.toHaveBeenCalled()
    vi.stubGlobal('location', { hostname: '127.0.0.1' })
    vi.resetModules()
    const direct = await import('./api')
    direct.credentials('local')
    expect(storage.setItem).not.toHaveBeenCalled()
    direct.credentials('local', true)
    expect(storage.setItem).toHaveBeenCalledWith('vitacore.admin.apiKey', 'local')
    direct.credentials('', false)
    expect(storage.removeItem).toHaveBeenCalledOnce()
    expect(savedKey()).toBe('')
  })
  it('校验请求头、工具名及结构化返回，密钥不写入请求正文', async () => {
    credentials('fixture')
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string, init: RequestInit) => {
        expect(url).toBe('/mcp')
        expect(init.mode).toBe('same-origin')
        expect(init.redirect).toBe('error')
        expect(init.body).not.toContain('fixture')
        const body = JSON.parse(String(init.body))
        expect(init.headers).toMatchObject({
          'Mcp-Method': body.method,
          'Mcp-Name': body.params.name,
          'X-Admin-Api-Key': 'fixture',
        })
        expect(body.params._meta['io.modelcontextprotocol/protocolVersion']).toBe('2026-07-28')
        return Response.json({ id: body.id, result: { structuredContent: { dream_runs: 7 } } })
      }),
    )
    expect(await mcp('maintenance_status')).toEqual({ dream_runs: 7 })
  })
  it('登录切换后，丢弃原账号的慢响应', async () => {
    vi.stubGlobal('fetch', async () => Response.json({ owner: 'old' }))
    const r = api('/participants')
    credentials('next')
    await expect(r).rejects.toThrow('登录已切换')
    expect(explain('database: SQL details', 500)).not.toContain('SQL')
  })
})

describe('组合筛选', () => {
  it('同一类可以同时选择多个值、再次点击取消或一次清空', () => {
    const selected = toggleFilter(toggleFilter('', 'lesson'), 'impression')
    expect(selected).toBe(toggleFilter('impression', 'lesson'))
    expect(matchesFilter(selected, 'impression')).toBe(true)
    expect(matchesFilter(selected, 'lesson')).toBe(true)
    expect(matchesFilter(selected, 'pinned')).toBe(false)
    expect(toggleFilter(selected, 'lesson')).toBe('impression')
    expect(toggleFilter(selected, '')).toBe('')
    expect(matchesFilter('', 'work')).toBe(true)
    const group = renderToStaticMarkup(
      <FilterChips
        value={selected}
        onChange={() => {}}
        options={[
          ['', '全部类型'],
          ['lesson', '经验'],
          ['impression', '印象'],
        ]}
      />,
    )
    expect(group).toContain('aria-label="类型"')
    expect(group.match(/aria-pressed="true"/g)).toHaveLength(2)
  })
  it('对话内按每页八条计算总页数', () => {
    expect(
      renderToStaticMarkup(<Pager page={1} size={8} total={17} hasNext onChange={() => {}} />),
    ).toContain('第 1 / 3 页')
  })
})
