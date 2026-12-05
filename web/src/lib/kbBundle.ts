import type { KBExportBundle } from '../api/types';
import { isKBObject } from './kbSchema';

export interface KBImportBundleInput {
  categories?: unknown[];
  items: unknown[];
}

const RECORD_FIELDS = ['record_code', 'category_slug', 'title', 'summary', 'body_markdown', 'markdown_content', 'tags', 'status', 'scope_domain', 'metadata', 'related_codes'];
const CATEGORY_FIELDS = ['slug', 'code_prefix', 'name', 'description', 'field_schema', 'agent_write_policy'];

function pickFields(value: unknown, fields: string[], label: string) {
  if (!isKBObject(value)) throw new Error(`${label}必须是 JSON 对象。`);
  return Object.fromEntries(Object.entries(value).filter(([key]) => fields.includes(key)));
}

export function readKBJsonBundle(content: string): KBImportBundleInput {
  const value: unknown = JSON.parse(content.replace(/^\uFEFF/, ''));
  if (!Array.isArray(value) && !isKBObject(value)) throw new Error('导入内容必须是记录数组或 JSON 包。');
  const bundle = isKBObject(value) ? value : { items: value };
  const items = bundle.items ?? bundle.records;
  if (!Array.isArray(items) && items !== null) throw new Error('JSON 包需要 items 或 records 数组。');
  if (bundle.categories != null && !Array.isArray(bundle.categories)) throw new Error('categories 必须是数组。');
  const categories = bundle.categories?.map((item: unknown) => {
    const category = pickFields(item, CATEGORY_FIELDS, '分类');
    if (category.field_schema === null) category.field_schema = [];
    if (!category.agent_write_policy) delete category.agent_write_policy;
    return category;
  });
  return {
    categories,
    items: (items ?? []).map((item, index) => {
      const wrapped = isKBObject(item) && Object.hasOwn(item, 'record');
      const result = pickFields(wrapped ? item.record : item, RECORD_FIELDS, `第 ${index + 1} 条记录`);
      if (wrapped && typeof item.markdown_file === 'string' && result.body_markdown === undefined) {
        result.markdown_content = item.markdown_file;
      }
      if (wrapped && Array.isArray(item.outgoing_links)) {
        const codes = item.outgoing_links.flatMap((link: unknown) =>
          isKBObject(link) && typeof link.peer_record_code === 'string' ? [link.peer_record_code] : []
        );
        if (codes.length) result.related_codes = [...new Set(codes)];
      }
      return result;
    }),
  };
}

export function readKBMarkdownBundle(content: string, filename?: string) {
  const text = content.replace(/^\uFEFF/, '');
  const header = /^<!-- vitacore-kb-markdown-bundle: (vc-\d+) -->\r?\n\r?\n/.exec(text);
  const documents = header
    ? text.slice(header[0].length).split(new RegExp(`\\r?\\n\\r?\\n<!-- ${header[1]} -->\\r?\\n\\r?\\n`))
    : [text];
  return documents.filter((document) => document.trim()).map((document) => {
    if (/^---\r?\n/.test(document)) return { markdown_content: document };
    const heading = /^#\s+(.+)$/m.exec(document)?.[1].replace(/\s+#+\s*$/, '').trim();
    const title = heading || filename?.replace(/\.(md|markdown)$/i, '') || document.trim().split(/\r?\n/, 1)[0].slice(0, 120);
    return { markdown_content: document, title };
  });
}

export function makeKBMarkdownBundle(bundle: KBExportBundle): string {
  const documents = (bundle.records ?? []).map(({ record, markdown_file }) => {
    if (markdown_file) return markdown_file;
    const frontMatter: Record<string, unknown> = {
      record_code: record.record_code, category_slug: record.category_slug,
      title: record.title, summary: record.summary, tags: record.tags ?? [],
      status: record.status, scope_domain: record.scope_domain, metadata: record.metadata ?? {},
    };
    return [
      '---',
      ...Object.entries(frontMatter).map(([key, value]) => `${key}: ${JSON.stringify(value)}`),
      '---',
      '',
      record.body_markdown ?? '',
    ].join('\n');
  });
  if (documents.length === 1) return documents[0];
  let index = 0;
  while (documents.some((document) => document.includes(`<!-- vc-${index} -->`))) index++;
  return `<!-- vitacore-kb-markdown-bundle: vc-${index} -->\n\n${documents.join(`\n\n<!-- vc-${index} -->\n\n`)}`;
}
