import { describe, expect, it } from 'vitest'
import { modelChanges, sourceVersion } from './Models'

const original = {
  title: '星云',
  markdown_content: '# 星云\n\n早期记录',
  version_no: 1,
  origin: 'dream',
  is_pinned_briefing: true,
  dream_run_id: 'first',
  updated_at: '2026-12-10T10:00:00Z',
} as const
const latest = {
  ...original,
  title: '星云观察',
  markdown_content: '# 星云观察\n\n早期记录',
  version_no: 2,
  origin: 'admin',
  dream_run_id: undefined,
  model_page_id: 'model',
  scope_domain: 'knowledge',
  masks: [],
  evidence_count: 3,
  history: [original],
} as const
const model = { ...latest, masks: [], history: [original] }

describe('心智模型版本', () => {
  it('沿来源梦境追溯到实际采纳的旧版', () => {
    expect(sourceVersion(model, 'first')).toBe(original)
    expect(sourceVersion(model, 'unknown')).toBeUndefined()
    expect(sourceVersion(model, '')).toBe(model)
    expect(sourceVersion({ ...model, dream_run_id: 'second' }, 'second')?.version_no).toBe(2)
  })
  it('标题同步到首行时不误报正文修改', () => {
    expect(modelChanges(original, latest)).toEqual(['标题'])
  })
  it('分别提示正文和简报置顶状态变更', () => {
    expect(
      modelChanges(original, { ...original, markdown_content: '另一份记录', is_pinned_briefing: false }),
    ).toEqual(['正文', '简报置顶状态'])
  })
})
