import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { parse } from 'yaml'
import { chapters, readablePreview, revisedContent, sources, visible, type Repo } from './IdentityData'
import { Rich } from './ui'
import { Paged } from './IdentityKit'

const repo = {
  overview: { sections: [] },
  files: [
    {
      path: sources.profile,
      content: 'persona_id: hidden\nidentity:\n  display_name: "旅人"\n  playful_short_name: "小旅"\n',
    },
    { path: sources.rules, content: 'rules:\n  - id: hidden\n    title: 约定\n    statement: 说明经过\n' },
    {
      path: sources.voices,
      content:
        'default_mode: daily\nmodes:\n  daily:\n    label: 聊天\n    style_directive: 直接表达\n    allowed_domains: [work, project]\n',
    },
    {
      path: sources.models,
      content:
        'patches:\n  - model_family: claude\n    model_pattern: claude-%\n    calibration_rules: [保持简短]\n    cache_min_tokens: 123\n',
    },
    {
      path: sources.examples,
      content:
        'anchors:\n  - id: hidden\n    mode_tag: daily\n    user_utterance: 你好\n    assistant_exemplar: 早安\n',
    },
  ],
} as unknown as Repo

describe('人格表单', () => {
  it('分区展示可读文案，保留后台专用字段', () => {
    const labels = (section: keyof typeof sources) =>
      chapters(section, repo).flatMap((c) => c.fields.map(visible))
    expect(labels('profile')).toEqual(['旅人', '小旅'])
    expect(labels('rules')).toEqual(['约定', '说明经过'])
    expect(labels('voices')).toEqual(['聊天', '聊天', '直接表达'])
    expect(labels('models')).toEqual(['保持简短'])
    expect(labels('examples')).toEqual(['你好', '早安'])
    expect(chapters('examples', repo)[0].note).toBe('聊天')
  })

  it('只替换被编辑的文字，保留注释、其他叶子和多行文本后的换行', () => {
    const source = 'name: 旅人 # 原注释\nstyle: |\n  临时\n  内容\nextra: [a,b]\n'
    const name = '🌙 : 旅人'
    const style = '提醒\n# 另一行\n权限: "不可写"'
    const result = revisedContent(source, [
      { path: ['name'], label: '名字', text: name },
      { path: ['style'], label: '风格', text: style },
    ])
    expect(parse(result)).toEqual({ name, style, extra: ['a', 'b'] })
    expect(result).toContain('# 原注释')
    expect(result).toContain('extra: [a,b]\n')
    expect(() => revisedContent(source, [{ path: ['extra'], label: '无效', text: '拒绝覆盖' }])).toThrow()
  })

  it('按模型渲染示例和正文，隐藏模型包装标签和示例编号', () => {
    const content =
      '<persona>\n你是旅人\n</persona>\n<rules>\n- 守约\n</rules>\n<style_anchors>\n<example id="sample">\n<user>你好吗</user>\n<assistant>好呀</assistant>\n</example>\n</style_anchors>'
    const html = renderToStaticMarkup(<Rich text={readablePreview(content)} />)
    expect(html).toContain('<h2>人格</h2>')
    expect(html).toContain('守约')
    expect(html).toContain('你好吗')
    expect(html).toContain('好呀')
    expect(html).not.toMatch(/sample|persona|style_anchors|<user>/)
  })
})

it('只渲染当前页并保留翻页入口', () => {
  const html = renderToStaticMarkup(
    <Paged items={['前一条', '后一条']} size={1}>
      {(s) => <span key={s}>{s}</span>}
    </Paged>,
  )
  expect(html).toContain('前一条')
  expect(html).not.toContain('后一条')
  expect(html).toContain('下一页')
})
