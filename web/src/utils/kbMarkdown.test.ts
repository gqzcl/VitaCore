import { describe, expect, it } from 'vitest';
import { parseMarkdownBlocks, tokenizeInlineMarkdown } from './kbMarkdown';

describe('kbMarkdown parser', () => {
  it('parses headings, lists, blockquotes, code fences, and paragraphs', () => {
    const md = [
      '# 主标题',
      '',
      '参考 [[TECH-0001]] 与 `pgvector` 配置。',
      '',
      '> 重要提示：查看 PROJ-0002。',
      '',
      '- 条目 A',
      '- 条目 B',
      '',
      '```sql',
      'SELECT 1;',
      '```',
    ].join('\n');

    const blocks = parseMarkdownBlocks(md);
    expect(blocks.map((b) => b.type)).toEqual([
      'heading',
      'paragraph',
      'blockquote',
      'ul',
      'code',
    ]);
    expect(blocks[0]).toEqual({ type: 'heading', level: 1, text: '主标题' });
    expect(blocks[4]).toEqual({ type: 'code', lang: 'sql', content: 'SELECT 1;' });
  });

  it('tokenizes inline code, bold text, and archive references', () => {
    const tokens = tokenizeInlineMarkdown(
      '关联 **核心** 档案 [[TECH-0001]] 与 PROJ-0012，执行 `pavo kb search`。'
    );
    expect(tokens).toEqual([
      { type: 'text', value: '关联 ' },
      { type: 'strong', value: '核心' },
      { type: 'text', value: ' 档案 ' },
      { type: 'archive_ref', code: 'TECH-0001', label: 'TECH-0001' },
      { type: 'text', value: ' 与 ' },
      { type: 'archive_ref', code: 'PROJ-0012', label: 'PROJ-0012' },
      { type: 'text', value: '，执行 ' },
      { type: 'code', value: 'pavo kb search' },
      { type: 'text', value: '。' },
    ]);
  });
});
