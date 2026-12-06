/** Lightweight indentation-based YAML subset parser for specimen mode and L0 form views. */

function stripComment(line: string): string {
  let quote: '"' | "'" | null = null;
  let escaped = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (escaped) {
      escaped = false;
      continue;
    }
    if (quote === '"' && ch === '\\') {
      escaped = true;
      continue;
    }
    if (quote) {
      if (ch === quote) quote = null;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === '#' && (i === 0 || /\s/.test(line[i - 1]))) {
      return line.slice(0, i);
    }
  }
  return line;
}

export function unquoteYaml(raw: string): string {
  const t = raw.trim();
  if (t.startsWith('"') && t.endsWith('"') && t.length >= 2) {
    try {
      return String(JSON.parse(t));
    } catch {
      return t.slice(1, -1);
    }
  }
  if (t.startsWith("'") && t.endsWith("'") && t.length >= 2) {
    return t.slice(1, -1).replace(/''/g, "'");
  }
  return t;
}

function splitInlineArray(raw: string): string[] {
  const inner = raw.slice(1, -1).trim();
  if (!inner) return [];
  const items: string[] = [];
  let cur = '';
  let quote: '"' | "'" | null = null;
  let esc = false;
  for (let i = 0; i < inner.length; i++) {
    const ch = inner[i];
    if (esc) {
      cur += ch;
      esc = false;
      continue;
    }
    if (quote === '"' && ch === '\\') {
      cur += ch;
      esc = true;
      continue;
    }
    if (quote) {
      cur += ch;
      if (ch === quote) quote = null;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      cur += ch;
    } else if (ch === ',') {
      items.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  if (cur.trim()) items.push(cur.trim());
  return items;
}

export function parseScalarYaml(raw: string): unknown {
  const t = raw.trim();
  if (t === '' || t === 'null' || t === '~') return '';
  if (t === 'true') return true;
  if (t === 'false') return false;
  if (t === '[]') return [];
  if (t === '{}') return {};
  if (t.startsWith('[') && t.endsWith(']')) {
    return splitInlineArray(t).map((el) => parseScalarYaml(el));
  }
  if ((t.startsWith('"') && t.endsWith('"')) || (t.startsWith("'") && t.endsWith("'"))) {
    return unquoteYaml(t);
  }
  if (/^-?\d+(\.\d+)?$/.test(t)) return Number(t);
  return t;
}

function splitKeyValue(body: string): [string, string] | null {
  let quote: '"' | "'" | null = null;
  let esc = false;
  for (let i = 0; i < body.length; i++) {
    const ch = body[i];
    if (esc) {
      esc = false;
      continue;
    }
    if (quote === '"' && ch === '\\') {
      esc = true;
      continue;
    }
    if (quote) {
      if (ch === quote) quote = null;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === ':' && (i + 1 === body.length || /\s/.test(body[i + 1]))) {
      const key = unquoteYaml(body.slice(0, i));
      const val = body.slice(i + 1).trim();
      return [key, val];
    }
  }
  return null;
}

interface Line {
  indent: number;
  text: string;
}

export function parseYamlDoc(text: string): Record<string, unknown> {
  const lines: Line[] = [];
  for (const raw of text.split(/\r?\n/)) {
    const cleaned = stripComment(raw);
    if (!cleaned.trim()) continue;
    const indent = cleaned.length - cleaned.trimStart().length;
    lines.push({ indent, text: cleaned.trim() });
  }
  if (lines.length === 0) return {};

  const parseBlock = (idx: number, minIndent: number): [unknown, number] => {
    if (idx >= lines.length || lines[idx].indent < minIndent) return [null, idx];
    const baseIndent = lines[idx].indent;
    if (lines[idx].text.startsWith('- ') || lines[idx].text === '-') {
      const arr: unknown[] = [];
      let i = idx;
      while (i < lines.length && lines[i].indent === baseIndent && (lines[i].text.startsWith('- ') || lines[i].text === '-')) {
        const afterDash = lines[i].text === '-' ? '' : lines[i].text.slice(2).trim();
        if (!afterDash) {
          const [child, nextI] = parseBlock(i + 1, baseIndent + 1);
          arr.push(child);
          i = nextI;
          continue;
        }
        const kv = splitKeyValue(afterDash);
        if (kv) {
          const obj: Record<string, unknown> = {};
          const [k, v] = kv;
          if (v === '') {
            const [child, nextI] = parseBlock(i + 1, baseIndent + 2);
            obj[k] = child ?? {};
            i = nextI;
          } else {
            obj[k] = parseScalarYaml(v);
            i++;
          }
          if (i < lines.length && lines[i].indent > baseIndent) {
            const [rest, nextI] = parseBlock(i, baseIndent + 2);
            if (rest && typeof rest === 'object' && !Array.isArray(rest)) {
              Object.assign(obj, rest);
            }
            i = nextI;
          }
          arr.push(obj);
          continue;
        }
        arr.push(parseScalarYaml(afterDash));
        i++;
      }
      return [arr, i];
    }

    const obj: Record<string, unknown> = {};
    let i = idx;
    while (i < lines.length && lines[i].indent === baseIndent) {
      if (lines[i].text.startsWith('- ') || lines[i].text === '-') break;
      const kv = splitKeyValue(lines[i].text);
      if (!kv) {
        i++;
        continue;
      }
      const [k, v] = kv;
      if (v === '' || v === '|' || v === '|-' || v === '>') {
        if (v === '|' || v === '|-' || v === '>') {
          const buf: string[] = [];
          let j = i + 1;
          while (j < lines.length && lines[j].indent > baseIndent) {
            buf.push(lines[j].text);
            j++;
          }
          obj[k] = buf.join('\n');
          i = j;
        } else {
          const [child, nextI] = parseBlock(i + 1, baseIndent + 1);
          obj[k] = child ?? {};
          i = nextI;
        }
      } else {
        obj[k] = parseScalarYaml(v);
        i++;
      }
    }
    return [obj, i];
  };

  const [parsed] = parseBlock(0, 0);
  if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
    return parsed as Record<string, unknown>;
  }
  return {};
}
