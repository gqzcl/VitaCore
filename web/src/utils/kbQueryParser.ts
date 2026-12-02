import type { KBSearchMode, PersonaMode } from '../api/types';

const SEARCH_MODES = ['hybrid', 'lexical', 'semantic', 'exact_code'] as const;
const PERSONA_MODES = ['work_engineering', 'work_analysis', 'casual_chat', 'incognito'] as const;
const STATUSES = ['draft', 'active', 'archived', 'deprecated'];
const FILTER = /^(cat|category|status|tag|scope|mode|attr):/i;
const ARCHIVE_CODE = /^(?=.{3,32}$)[a-z0-9][a-z0-9_-]*[-_]\d+$/i;

export interface KBQueryFilters {
  category_slug?: string;
  status?: string;
  tags?: string[];
  scope_domain?: string;
  search_mode?: KBSearchMode;
  mode?: PersonaMode;
  metadata_filters?: Record<string, string>;
}

export interface KBParsedQuery {
  code?: string;
  query: string;
  filters: KBQueryFilters;
  errors: string[];
}

function isOption<T extends string>(options: readonly T[], value: string): value is T {
  return options.some((option) => option === value);
}

function tokenize(input: string) {
  const tokens: Array<{ raw: string; value: string; unclosed: boolean }> = [];
  let start = -1;
  let value = '';
  let quote = '';
  for (let index = 0; index <= input.length; index++) {
    const char = input[index];
    if (char === undefined || (!quote && /\s/.test(char))) {
      if (start !== -1) {
        tokens.push({ raw: input.slice(start, index), value, unclosed: Boolean(quote) });
      }
      start = -1;
      value = '';
      continue;
    }
    if (start === -1) start = index;
    if (quote) {
      if (char === '\\' && (input[index + 1] === quote || input[index + 1] === '\\')) {
        value += input[++index];
      } else if (char === quote) {
        quote = '';
      } else {
        value += char;
      }
    } else if ((char === '"' || char === "'") && (index === start || /[:=]/.test(input[index - 1]))) {
      quote = char;
    } else {
      value += char;
    }
  }
  return tokens;
}

export function parseKBQuery(input: string): KBParsedQuery {
  const tokens = tokenize(input);
  const filters: KBQueryFilters = {};
  const errors: string[] = [];
  if (tokens.length === 1 && ARCHIVE_CODE.test(tokens[0].raw)) {
    return { code: tokens[0].raw.toUpperCase(), query: '', filters, errors };
  }

  const text: string[] = [];
  const tags = new Set<string>();
  const attributes = new Map<string, string>();

  for (const token of tokens) {
    const match = FILTER.exec(token.raw);
    if (!match) {
      text.push(token.value);
      if (token.unclosed) errors.push('查询中的引号尚未闭合。');
      continue;
    }
    const key = match[1].toLowerCase();
    const value = token.value.slice(match[0].length).trim();
    if (!value || token.unclosed) {
      errors.push(`请补全 ${key}: 的值。`);
      continue;
    }
    switch (key) {
      case 'cat':
      case 'category':
        filters.category_slug = value.toLowerCase();
        break;
      case 'status':
        if (isOption(STATUSES, value.toLowerCase())) filters.status = value.toLowerCase();
        else errors.push(`未知档案状态 ${value}。`);
        break;
      case 'tag':
        tags.add(value);
        break;
      case 'scope':
        filters.scope_domain = value.toLowerCase();
        break;
      case 'mode': {
        const mode = value.toLowerCase();
        if (isOption(SEARCH_MODES, mode)) filters.search_mode = mode;
        else if (isOption(PERSONA_MODES, mode)) filters.mode = mode;
        else errors.push(`未知检索或人格模式 ${value}。`);
        break;
      }
      case 'attr': {
        const equals = value.indexOf('=');
        const field = value.slice(0, equals).trim();
        const fieldValue = value.slice(equals + 1).trim();
        if (equals < 1 || !field || !fieldValue) errors.push('属性筛选格式为 attr:字段=值。');
        else attributes.set(field, fieldValue);
        break;
      }
    }
  }
  if (tags.size) filters.tags = [...tags];
  if (attributes.size) filters.metadata_filters = Object.fromEntries(attributes);
  return { query: text.join(' ').trim(), filters, errors };
}
