import { isScalar, parseDocument } from 'yaml'

export interface PersonaOverview {
  display_name: string
  playful_short_name?: string
  description?: string
  archetype?: string
  relationship_stance?: string
  sections: { key: string; title: string; items: { key: string; label: string; text: string }[] }[]
  rules: { title: string; statement: string }[]
  anchors: { user_utterance: string; assistant_exemplar: string; reminder?: string; rationale?: string }[]
  patches: { model_family: string; model_pattern: string; calibration_rules?: string[] }[]
  banned_slop: string[]
}
interface SourceFile {
  path: string
  content: string
}
export interface Repo {
  files: SourceFile[]
  writable: boolean
  disk_out_of_sync: boolean
  disk_validation_error?: string
  disk_changed_files: string[]
  overview: PersonaOverview
}
export interface Phrase {
  path: (string | number)[]
  label: string
  text: string
  options?: [string, string][]
}
export interface Chapter {
  title: string
  fields: Phrase[]
  note?: string
}
export const sources = {
  profile: 'persona.ir.yaml',
  rules: 'immutable_rules.yaml',
  voices: 'modes.yaml',
  examples: 'style_anchors.yaml',
  models: 'patches/model_patches.yaml',
}
export type Section = keyof typeof sources
export const titles: Record<Section, string> = {
  profile: '人格设定',
  rules: '行为边界',
  voices: '表达风格',
  examples: '对话示例',
  models: '模型预览',
}

const labels: Record<string, string> = {
  identity: '身份与关系',
  description: '简介',
  display_name: '名字',
  playful_short_name: '昵称',
  archetype: '角色定位',
  relationship_stance: '相处方式',
  core_temperament: '核心气质',
  core_psychology: '性格与判断',
  inner_core: '内在性格',
  hidden_contrast: '反差',
  future_bias_and_warmth: '关怀方式',
  voice_dna: '说话方式',
  primary_language: '主要语言',
  vocal_texture: '语气',
  lifestyle_tastes_desensitized: '生活偏好',
  hobbies: '爱好',
  title: '标题',
  statement: '规则',
  label: '名称',
  style_directive: '表达方式',
  name: '名称',
  user_utterance: '对方说',
  assistant_exemplar: '回应',
  reminder: '提醒',
  rationale: '缘由',
  zh: '中文',
  en: '英文',
  banned_slop_lexicon: '避免的词句',
  calibration_rules: '表达建议',
  three_layer_structure: '性格层次',
  surface_mask: '外在表现',
  emotional_elasticity: '情绪调节',
  anti_ooc_guardrails: '表达边界',
  working_principles: '工作与协作',
  communication_style: '沟通风格',
}
const families: Record<string, string> = {
  openai: 'OpenAI',
  claude: 'Claude',
  gemini: 'Gemini',
  deepseek: 'DeepSeek',
  qwen: '通义千问',
}
export function familyName(family: string) {
  return Object.hasOwn(families, family) ? families[family] : family
}
const display = (value: string) => value.replace(/_/g, ' ')
export const visible = (phrase: Phrase) =>
  phrase.options?.find(([key]) => key === phrase.text)?.[1] || phrase.text

function parse(source: string) {
  const doc = parseDocument(source)
  if (doc.errors.length) throw new Error('无法读取这份人格设定，请检查后再试。')
  return doc
}

// Read only user-facing prose. Metadata such as internal IDs, matcher expressions,
// thresholds and wire options stay in the file, outside the visual editor.
export function chapters(section: Section, repo: Repo): Chapter[] {
  const { files, overview } = repo
  const content = (key: Section) =>
    parse(files.find((f) => f.path === sources[key])?.content || '').toJS({ maxAliasCount: 20 })
  const source = content(section)
  const field = (label: string, path: Phrase['path'], text: string): Phrase => ({ label, path, text })
  const collect = (value: unknown, path: Phrase['path'], label: string): Phrase[] => {
    if (typeof value === 'string') return [field(label, path, value)]
    if (!value || typeof value !== 'object') return []
    if (Array.isArray(value)) return value.flatMap((v, i) => collect(v, [...path, i], label))
    return Object.entries(value).flatMap(([key, v]) => {
      if (key === 'id' || key.startsWith('_')) return []
      const translated = overview.sections.flatMap((s) => s.items).find((i) => i.key === key)?.label
      const title = Object.hasOwn(labels, key) ? labels[key] : display(translated || key)
      return collect(v, [...path, key], title)
    })
  }
  const phrases = (row: Record<string, string>, path: Phrase['path'], keys: string[]) =>
    keys.flatMap((key) => collect(row[key], [...path, key], labels[key]))
  if (section === 'profile') {
    const values = Object.keys(source).flatMap((key) => {
      if (['description', 'schema_version', 'persona_id', 'identity'].includes(key) || key.startsWith('_'))
        return []
      const title = Object.hasOwn(labels, key)
        ? labels[key]
        : display(overview.sections.find((s) => s.key === key)?.title || key)
      const fields = collect(source[key], [key], title)
      return fields.length ? [{ title, fields }] : []
    })
    return [
      {
        title: labels.identity,
        fields: [
          ...collect(source.identity, ['identity'], labels.identity),
          ...collect(source.description, ['description'], labels.description),
        ],
      },
      ...values,
    ]
  }
  if (section === 'rules')
    return source.rules.map((rule: Record<string, string>, i: number) => ({
      title: rule.title || '规则',
      fields: phrases(rule, ['rules', i], ['title', 'statement']),
    }))
  if (section === 'models')
    return (source.patches || []).map(
      (row: { model_family: string; calibration_rules?: string[] }, i: number) => ({
        title: familyName(row.model_family),
        fields: collect(row.calibration_rules, ['patches', i, 'calibration_rules'], '表达建议'),
      }),
    )
  const voices = section === 'voices' ? source : content('voices')
  const styles: [string, string][] = Object.keys(voices.modes).map((key) => [
    key,
    voices.modes[key].label || display(key),
  ])
  if (section === 'voices') {
    const list: Chapter[] = styles.map(([key, title]) => ({
      title,
      note: key === source.default_mode ? '当前使用' : '备用',
      fields: phrases(source.modes[key], ['modes', key], ['label', 'description', 'style_directive']),
    }))
    if (source.default_mode)
      list.unshift({
        title: '默认风格',
        fields: [{ ...field('默认风格', ['default_mode'], source.default_mode), options: styles }],
      })
    return list
  }
  return (source.anchors || []).map((anchor: Record<string, string>, i: number) => ({
    title: anchor.user_utterance || '对话示例',
    note: styles.find(([key]) => key === anchor.mode_tag)?.[1],
    fields: phrases(anchor, ['anchors', i], ['user_utterance', 'assistant_exemplar', 'reminder', 'rationale']),
  }))
}

// Replace only changed scalar ranges. Re-serializing whole documents could
// rewrite unrelated model settings or discard comments and formatting.
export function revisedContent(original: string, changes: Phrase[]) {
  const doc = parse(original)
  const edits = changes.map((phrase) => {
    const node = doc.getIn(phrase.path, true)
    if (!isScalar(node) || typeof node.value !== 'string' || !node.range) {
      throw new Error('这段内容无法单独编辑，请检查原始设定。')
    }
    const [start, end] = node.range
    const tail = original.slice(start, end).match(/(?:\r?\n)+$/)?.[0] || ''
    return { start, end, value: JSON.stringify(phrase.text) + tail }
  })
  let next = original
  for (const { start, end, value } of edits.sort((a, b) => b.start - a.start)) {
    next = next.slice(0, start) + value + next.slice(end)
  }
  const check = parse(next)
  if (changes.some((p) => check.getIn(p.path) !== p.text)) throw new Error('未能保留编辑后的文案，请重试。')
  return next
}

// The active preview may mix Markdown and model-specific XML. Recognize only
// wrappers emitted by renderInstructions / formatAnchor, then render safely.
export function readablePreview(text: string) {
  const headings: Record<string, string> = {
    persona: '人格',
    style: '表达风格',
    calibration: '表达建议',
    rules: '边界',
    style_anchors: '语气示例',
  }
  return text
    .replace(/^## L0 人格$/gm, '## 人格')
    .replace(/^<(persona|style|calibration|rules|style_anchors)>$/gm, (_, key: string) => '## ' + headings[key])
    .replace(/^<example id="[^"]*">$/gm, '')
    .replace(/^<\/(?:persona|style|calibration|rules|style_anchors|example)>$/gm, '')
    .replace(/^<user>/gm, '**对方说**　')
    .replace(/^<assistant>/gm, '**回应**　')
    .replace(/<\/(?:user|assistant)>$/gm, '\n')
    .replace(/([^\n])\n(?!\n)/g, '$1  \n')
}
