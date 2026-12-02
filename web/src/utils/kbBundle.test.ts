import { describe, expect, it } from 'vitest';
import type { KBExportBundle } from '../api/types';
import { makeKBMarkdownBundle, readKBJsonBundle, readKBMarkdownBundle } from './kbBundle';

describe('archive import and export formats', () => {
  it('converts an export snapshot into the import schema', () => {
    const exported = {
      tenant_id: 'source-only',
      categories: [{ slug: 'tech', name: '技术', field_schema: null, next_seq: 2 }],
      records: [{
        record: { record_id: 'source-id', record_code: 'TECH-0001', title: '归档', body_markdown: '# 内容', deleted_at: '2026-01-01' },
        entries: [{ entry_text: '历史记录' }],
        outgoing_links: [{ peer_record_code: 'PROJ-0002' }, { peer_record_code: 'PROJ-0002' }],
      }],
    };
    expect(readKBJsonBundle(JSON.stringify(exported))).toEqual({
      categories: [{ slug: 'tech', name: '技术', field_schema: [] }],
      items: [{ record_code: 'TECH-0001', title: '归档', body_markdown: '# 内容', related_codes: ['PROJ-0002'] }],
    });
  });

  it('accepts raw import items and rejects JSON with no item array', () => {
    expect(readKBJsonBundle('\uFEFF[{"title":"归档","markdown_content":"正文"}]').items).toEqual([
      { title: '归档', markdown_content: '正文' },
    ]);
    expect(() => readKBJsonBundle('{"items":{}}')).toThrow('items 或 records');
  });

  it('uses an uploaded filename or Markdown heading for documents without frontmatter', () => {
    expect(readKBMarkdownBundle('# 部署笔记 ###\n\n正文  ', 'upload.md')).toEqual([
      { title: '部署笔记', markdown_content: '# 部署笔记 ###\n\n正文  ' },
    ]);
    expect(readKBMarkdownBundle('\n    echo test', '运维.markdown')).toEqual([
      { title: '运维', markdown_content: '\n    echo test' },
    ]);
    expect(readKBMarkdownBundle('  \n')).toEqual([]);
  });

  it('round-trips Markdown whitespace and literal bundle delimiters', () => {
    const docs = ['---\ntitle: First\n---\n\n正文  \n<!-- vc-0 -->', '---\ntitle: Second\n---\n    Indent\n'];
    const bundle = { records: docs.map((markdown_file) => ({ markdown_file })) } as KBExportBundle;
    expect(readKBMarkdownBundle(makeKBMarkdownBundle(bundle))).toEqual(
      docs.map((markdown_content) => ({ markdown_content }))
    );
  });
});
