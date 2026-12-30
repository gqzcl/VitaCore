// Public fields used by the archive reader. Internal identifiers never become labels.
export const stateNames: Record<string, string> = {
  active: '使用中',
  draft: '草稿',
  archived: '已归档',
  deprecated: '已停用',
}
export function author(actor: string) {
  switch (actor) {
    case 'agent':
      return '助手'
    case 'user':
      return '管理员'
    case 'external':
      return '外部工具'
    case 'system':
      return '系统'
    default:
      return actor
  }
}
export function excerpt(text?: string) {
  return text
    ?.replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/(?:^|\s)(?:#{1,6}|>|-|\*)\s+/g, ' ')
    .replace(/\*\*|__|~~|`/g, '')
    .trim()
}
export const linkNames: Record<string, string> = {
  related: '关联',
  references: '引用',
  depends_on: '依赖',
  supersedes: '取代',
  part_of: '隶属',
}
export const entryNames: Record<string, string> = {
  log: '进展',
  note: '笔记',
  milestone: '里程碑',
  incident: '事件',
}
export const actions: Record<string, string> = {
  create: '新建档案',
  update: '修订档案',
  append: '追加日志',
  rollback: '恢复历史版本',
  delete: '移入回收站',
  link: '更改关联',
}
export const reviewNames: Record<string, string> = {
  pending: '待审核',
  approved: '已通过',
  rejected: '已驳回',
}

export interface Field {
  key: string
  label: string
  type: string
  options?: string[]
  required?: boolean
  placeholder?: string
}
export interface Category {
  slug: string
  code_prefix: string
  name: string
  description: string
  field_schema: Field[]
  agent_write_policy: string
  record_count: number
}
export interface Content {
  category_slug: string
  title: string
  summary: string
  body_markdown?: string
  tags: string[]
  status: string
  scope_domain: string
  metadata: Record<string, unknown>
}
export const changes: [keyof Content, string][] = [
  ['title', '标题'],
  ['category_slug', '分类'],
  ['scope_domain', '情境'],
  ['status', '状态'],
  ['summary', '摘要'],
  ['tags', '标签'],
  ['metadata', '附加信息'],
  ['body_markdown', '正文'],
]
export function changedContent(a: Content, b: Content) {
  return changes.filter(([key]) => JSON.stringify(a[key]) !== JSON.stringify(b[key]))
}
export interface Dossier extends Content {
  record_code: string
  source_actor: string
  current_version: number
  created_at: string
  updated_at: string
  deleted_at?: string
}
export interface Version extends Content {
  version_no: number
  change_note: string
  editor_actor: string
  rolled_back_from_version?: number
  created_at: string
}
export interface Entry {
  entry_id: string
  entry_kind: string
  entry_text: string
  created_at: string
  author_actor: string
}
export interface Link {
  direction: string
  relation_type: string
  note: string
  peer_record_code: string
  peer_title: string
}
export interface Detail {
  record: Dossier
  outgoing_links: Link[]
  incoming_links: Link[]
  entries: Entry[]
  code_aliases?: string[]
  redirected_from?: string
  versions?: Version[]
}
export interface Search {
  search_mode_used: string
  degraded_semantic: boolean
  has_more: boolean
  total_count: number
  total_is_exact: boolean
  items: { record: Dossier; snippet: string }[]
}
export interface Proposal {
  proposal_id: string
  action_type: string
  target_record_code?: string
  category_slug: string
  proposed_payload: Partial<Content> & {
    record_code?: string
    expected_version?: number
    target_version?: number
    reason?: string
    entry_kind?: string
    entry_text?: string
    action?: string
    src_code?: string
    dst_code?: string
    related_codes?: string[]
    relation_type?: string
    note?: string
  }
  change_note: string
  proposer_actor: string
  status: string
  review_note?: string
  created_at: string
  decided_at?: string
}
export interface Graph {
  nodes: Pick<Dossier, 'record_code' | 'title' | 'category_slug'>[]
  edges: { src_code: string; dst_code: string; relation_type: string; note?: string }[]
}
export function tagsOf(value: string) {
  return [
    ...new Set(
      value
        .split(/[，,、\n]/)
        .map((tag) => tag.trim())
        .filter(Boolean),
    ),
  ]
}
export const pageSize = 8
export const blankFilters = {
  query: '',
  category: '',
  scope: '',
  mode: 'hybrid',
  status: '',
  order: '',
  tags: '',
  from: '',
  to: '',
  fields: {} as Record<string, string>,
}
export function searchParams(filters: typeof blankFilters, trash: boolean, page: number, pinnedMode?: string) {
  const { query, category, scope, mode, status, order, tags, from, to, fields } = filters
  return {
    query: query.trim() || undefined,
    category_slug: category || undefined,
    scope_domain: scope || undefined,
    search_mode: query.trim() ? pinnedMode || mode : undefined,
    status: status || undefined,
    sort_by: order || undefined,
    tags: tagsOf(tags),
    updated_after: from ? new Date(from + 'T00:00').toISOString() : undefined,
    updated_before: to ? new Date(to + 'T23:59:59.999').toISOString() : undefined,
    metadata_filters: Object.fromEntries(Object.entries(fields).filter(([, v]) => v !== '')),
    deleted_mode: trash ? 'only_deleted' : 'active',
    // Deleted dossiers cannot be fetched with kb_get_record.
    include_body: trash,
    offset: (page - 1) * pageSize,
    limit: pageSize,
  }
}

export function findCategory(categories: Category[], slug: string) {
  return categories.find((item) => item.slug === slug)
}

export function categoryName(categories: Category[], slug: string) {
  return findCategory(categories, slug)?.name || '其他分类'
}

export interface ExportBundle {
  categories: Category[]
  records: { record: Dossier; outgoing_links?: Link[]; markdown_file?: string }[]
}
export interface ImportBundle {
  categories: Omit<Category, 'record_count'>[]
  items: (Partial<Content> & { record_code?: string; markdown_content?: string; related_codes?: string[] })[]
}
export interface ImportResult {
  created: number
  updated: number
  skipped: number
  failed: number
  items: { index: number; record_code: string; action: string; error?: string }[]
}

// Rebuild allowed input fields explicitly. Never trust actor, tenant or dry-run flags from a file.
export function readBundle(data: Partial<ExportBundle & ImportBundle>): ImportBundle {
  const categories = (data.categories || []).map(
    ({ slug, name, description, field_schema, code_prefix, agent_write_policy }) => ({
      slug: slug.trim().toLowerCase(),
      name,
      description,
      field_schema: field_schema || [],
      code_prefix,
      agent_write_policy,
    }),
  )
  const records =
    data.records?.map(({ record, outgoing_links }) => ({
      ...record,
      related_codes: outgoing_links?.map((link) => link.peer_record_code),
    })) ??
    data.items ??
    []
  const items = records.map(
    ({
      record_code,
      category_slug,
      title,
      summary,
      body_markdown,
      markdown_content,
      tags,
      status,
      scope_domain,
      metadata,
      related_codes,
    }: ImportBundle['items'][number]) => ({
      record_code,
      category_slug,
      title,
      summary,
      body_markdown,
      markdown_content,
      tags: tags ?? undefined,
      status,
      scope_domain,
      metadata: metadata ?? undefined,
      related_codes,
    }),
  )
  if (!items.length) throw Error('文件里没有可导入的档案。')
  return { categories, items }
}
