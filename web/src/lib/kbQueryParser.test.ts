import { describe, expect, it } from 'vitest';
import { parseKBQuery } from './kbQueryParser';

describe('parseKBQuery', () => {
  it('recognizes an entire archive code and normalizes its case', () => {
    expect(parseKBQuery('  tech-0001 ')).toEqual({
      code: 'TECH-0001', query: '', filters: {}, errors: [],
    });
    expect(parseKBQuery('A2_12345').code).toBe('A2_12345');
    expect(parseKBQuery('12345').code).toBeUndefined();
    expect(parseKBQuery('PostgreSQL-18 upgrade').code).toBeUndefined();
    expect(parseKBQuery('"TECH-0001"').query).toBe('TECH-0001');
  });

  it('combines filters, quoted values, and Unicode free text', () => {
    expect(parseKBQuery(`CAT:TECH status:ACTIVE tag:PG18 tag:"架构 记录" scope:WORK mode:LEXICAL attr:owner='猫 师傅' 双时态 "开放 上界"`)).toEqual({
      query: '双时态 开放 上界',
      filters: {
        category_slug: 'tech', status: 'active', tags: ['PG18', '架构 记录'],
        scope_domain: 'work', search_mode: 'lexical', metadata_filters: { owner: '猫 师傅' },
      },
      errors: [],
    });
  });

  it('uses the final scalar/attribute value and deduplicates repeated tags', () => {
    expect(parseKBQuery('cat:tech category:paper tag:a tag:a tag:b attr:rev=1 attr:rev=0').filters).toEqual({
      category_slug: 'paper', tags: ['a', 'b'], metadata_filters: { rev: '0' },
    });
  });

  it('supports persona mode independently of search mode', () => {
    expect(parseKBQuery('mode:work_analysis mode:semantic').filters).toEqual({
      mode: 'work_analysis', search_mode: 'semantic',
    });
    expect(parseKBQuery('mode:incognito').filters.mode).toBe('incognito');
    expect(parseKBQuery('mode:exact_code').filters.search_mode).toBe('exact_code');
  });

  it('leaves unknown keys, URLs, punctuation, and ordinary apostrophes searchable', () => {
    const query = "https://example.org/pg?a=b label:备忘 don't 14:20";
    expect(parseKBQuery(query)).toEqual({ query, filters: {}, errors: [] });
    expect(parseKBQuery('  \n  ')).toEqual({ query: '', filters: {}, errors: [] });
  });

  it('supports escaped quotes, embedded equals, and literal object keys', () => {
    const result = parseKBQuery('attr:topic="a = \\"b\\"" attr:__proto__=literal');
    expect(result.filters.metadata_filters?.topic).toBe('a = "b"');
    expect(Object.hasOwn(result.filters.metadata_filters ?? {}, '__proto__')).toBe(true);
    expect(result.errors).toEqual([]);
  });

  it('reports malformed filters without treating them as free text', () => {
    const result = parseKBQuery('主题 cat: attr:broken attr:=bad attr:field= status:missing mode:magic tag:"unfinished');
    expect(result.query).toBe('主题');
    expect(result.filters).toEqual({});
    expect(result.errors).toHaveLength(7);
    expect(parseKBQuery('"unfinished').errors).toHaveLength(1);
  });
});
