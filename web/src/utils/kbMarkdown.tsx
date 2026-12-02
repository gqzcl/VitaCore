import React from 'react';

export type MarkdownBlock =
  | { type: 'heading'; level: 1 | 2 | 3; text: string }
  | { type: 'code'; lang: string; content: string }
  | { type: 'blockquote'; lines: string[] }
  | { type: 'ul'; items: string[] }
  | { type: 'ol'; items: string[] }
  | { type: 'hr' }
  | { type: 'paragraph'; text: string };

export type InlineToken =
  | { type: 'text'; value: string }
  | { type: 'code'; value: string }
  | { type: 'strong'; value: string }
  | { type: 'archive_ref'; code: string; label: string };

const ARCHIVE_REF_RE = /\[\[([A-Z0-9]{2,8}-\d{3,6})\]\]|\b([A-Z]{2,8}-\d{3,6})\b/;

export function parseMarkdownBlocks(markdown: string): MarkdownBlock[] {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n');
  const blocks: MarkdownBlock[] = [];
  let i = 0;

  while (i < lines.length) {
    const raw = lines[i];
    const trimmed = raw.trim();

    if (trimmed === '') {
      i++;
      continue;
    }

    if (trimmed.startsWith('```')) {
      const lang = trimmed.slice(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      blocks.push({ type: 'code', lang, content: codeLines.join('\n') });
      continue;
    }

    if (/^(---|\*\*\*|___)$/.test(trimmed)) {
      blocks.push({ type: 'hr' });
      i++;
      continue;
    }

    const headingMatch = /^(#{1,3})\s+(.+)$/.exec(trimmed);
    if (headingMatch) {
      const level = headingMatch[1].length as 1 | 2 | 3;
      blocks.push({ type: 'heading', level, text: headingMatch[2].trim() });
      i++;
      continue;
    }

    if (trimmed.startsWith('>')) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith('>')) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ''));
        i++;
      }
      blocks.push({ type: 'blockquote', lines: quoteLines });
      continue;
    }

    if (/^[-*+]\s+/.test(trimmed)) {
      const items: string[] = [];
      while (i < lines.length && /^[-*+]\s+/.test(lines[i].trim())) {
        items.push(lines[i].trim().replace(/^[-*+]\s+/, ''));
        i++;
      }
      blocks.push({ type: 'ul', items });
      continue;
    }

    if (/^\d+\.\s+/.test(trimmed)) {
      const items: string[] = [];
      while (i < lines.length && /^\d+\.\s+/.test(lines[i].trim())) {
        items.push(lines[i].trim().replace(/^\d+\.\s+/, ''));
        i++;
      }
      blocks.push({ type: 'ol', items });
      continue;
    }

    const paraLines: string[] = [];
    while (i < lines.length) {
      const cur = lines[i].trim();
      if (
        cur === '' ||
        cur.startsWith('```') ||
        cur.startsWith('>') ||
        /^(---|\*\*\*|___)$/.test(cur) ||
        /^#{1,3}\s+/.test(cur) ||
        /^[-*+]\s+/.test(cur) ||
        /^\d+\.\s+/.test(cur)
      ) {
        break;
      }
      paraLines.push(lines[i].trimEnd());
      i++;
    }
    blocks.push({ type: 'paragraph', text: paraLines.join('\n') });
  }

  return blocks;
}

export function tokenizeInlineMarkdown(text: string): InlineToken[] {
  const tokens: InlineToken[] = [];
  let rest = text;

  while (rest.length > 0) {
    const codeIdx = rest.indexOf('`');
    const boldIdx = rest.indexOf('**');
    const refMatch = ARCHIVE_REF_RE.exec(rest);
    const refIdx = refMatch ? refMatch.index : -1;

    const candidates = [
      codeIdx >= 0 ? { kind: 'code' as const, idx: codeIdx } : null,
      boldIdx >= 0 ? { kind: 'strong' as const, idx: boldIdx } : null,
      refIdx >= 0 ? { kind: 'ref' as const, idx: refIdx } : null,
    ].filter((c): c is { kind: 'code' | 'strong' | 'ref'; idx: number } => c !== null);

    if (candidates.length === 0) {
      tokens.push({ type: 'text', value: rest });
      break;
    }

    candidates.sort((a, b) => a.idx - b.idx);
    const next = candidates[0];

    if (next.idx > 0) {
      tokens.push({ type: 'text', value: rest.slice(0, next.idx) });
    }

    if (next.kind === 'code') {
      const afterStart = rest.slice(next.idx + 1);
      const closeIdx = afterStart.indexOf('`');
      if (closeIdx >= 0) {
        tokens.push({ type: 'code', value: afterStart.slice(0, closeIdx) });
        rest = afterStart.slice(closeIdx + 1);
        continue;
      }
      tokens.push({ type: 'text', value: '`' });
      rest = afterStart;
      continue;
    }

    if (next.kind === 'strong') {
      const afterStart = rest.slice(next.idx + 2);
      const closeIdx = afterStart.indexOf('**');
      if (closeIdx >= 0) {
        tokens.push({ type: 'strong', value: afterStart.slice(0, closeIdx) });
        rest = afterStart.slice(closeIdx + 2);
        continue;
      }
      tokens.push({ type: 'text', value: '**' });
      rest = afterStart;
      continue;
    }

    if (refMatch) {
      const code = refMatch[1] || refMatch[2];
      tokens.push({ type: 'archive_ref', code, label: code });
      rest = rest.slice(next.idx + refMatch[0].length);
    }
  }

  return tokens;
}

export interface KBMarkdownProps {
  content: string;
  onSelectCode?: (code: string) => void;
}

const renderInline = (
  text: string,
  onSelectCode?: (code: string) => void
): React.ReactNode[] =>
  tokenizeInlineMarkdown(text).map((tok, idx) => {
    switch (tok.type) {
      case 'code':
        return (
          <code key={idx} className="vc-code-inline">
            {tok.value}
          </code>
        );
      case 'strong':
        return <strong key={idx}>{tok.value}</strong>;
      case 'archive_ref':
        return onSelectCode ? (
          <button
            key={idx}
            type="button"
            className="vc-kb-ref-link"
            onClick={() => onSelectCode(tok.code)}
            title={`跳转至档案 ${tok.code}`}
          >
            {tok.label}
          </button>
        ) : (
          <code key={idx} className="vc-code-inline">
            {tok.label}
          </code>
        );
      default:
        return <React.Fragment key={idx}>{tok.value}</React.Fragment>;
    }
  });

export const KBMarkdown: React.FC<KBMarkdownProps> = ({ content, onSelectCode }) => {
  const blocks = parseMarkdownBlocks(content);
  if (blocks.length === 0) {
    return <div className="vc-empty">暂无 Markdown 正文</div>;
  }

  return (
    <div className="vc-kb-markdown">
      {blocks.map((block, idx) => {
        switch (block.type) {
          case 'heading':
            if (block.level === 1) {
              return <h3 key={idx}>{renderInline(block.text, onSelectCode)}</h3>;
            }
            if (block.level === 2) {
              return <h4 key={idx}>{renderInline(block.text, onSelectCode)}</h4>;
            }
            return <h5 key={idx}>{renderInline(block.text, onSelectCode)}</h5>;
          case 'code':
            return (
              <pre key={idx} className="vc-pre">
                {block.lang ? `// ${block.lang}\n${block.content}` : block.content}
              </pre>
            );
          case 'blockquote':
            return (
              <blockquote key={idx} className="vc-kb-quote">
                {block.lines.map((line, lIdx) => (
                  <p key={lIdx}>{renderInline(line, onSelectCode)}</p>
                ))}
              </blockquote>
            );
          case 'ul':
            return (
              <ul key={idx}>
                {block.items.map((item, itemIdx) => (
                  <li key={itemIdx}>{renderInline(item, onSelectCode)}</li>
                ))}
              </ul>
            );
          case 'ol':
            return (
              <ol key={idx}>
                {block.items.map((item, itemIdx) => (
                  <li key={itemIdx}>{renderInline(item, onSelectCode)}</li>
                ))}
              </ol>
            );
          case 'hr':
            return <hr key={idx} className="vc-kb-hr" />;
          case 'paragraph':
            return <p key={idx}>{renderInline(block.text, onSelectCode)}</p>;
        }
      })}
    </div>
  );
};
