import { describe, expect, it } from 'vitest';
import type { TimelineLink, TimelineNode } from '../api/types';
import { mergeTimelineLinks, mergeTimelineNodes, visibleTimelineLinks } from './timeline';

const node = (id: string, summary = id): TimelineNode => ({
  id,
  kind: 'event',
  summary,
  scope: 'project',
  occurred_at: '2026-12-20T10:00:00Z',
  recorded_at: '2026-12-20T10:00:00Z',
});

describe('timeline helpers', () => {
  it('merges nodes without duplicates while preserving order', () => {
    const merged = mergeTimelineNodes(
      [node('a', 'first'), node('b', 'second')],
      [node('b', 'duplicate'), node('c', 'third')]
    );
    expect(merged.map((n) => n.id)).toEqual(['a', 'b', 'c']);
    expect(merged[1].summary).toBe('second');
  });

  it('merges links without duplicates', () => {
    const l1: TimelineLink = { from: 'a', to: 'b', relation: 'derived_from' };
    const l2: TimelineLink = { from: 'a', to: 'b', relation: 'related' };
    const l3: TimelineLink = { from: 'b', to: 'c', relation: 'continues' };
    const merged = mergeTimelineLinks([l1, l2], [{ ...l1 }, l3]);
    expect(merged).toEqual([l1, l2, l3]);
  });

  it('filters links to endpoints present in loaded node map', () => {
    const map = new Map<string, TimelineNode>([
      ['a', node('a')],
      ['b', node('b')],
    ]);
    const links: TimelineLink[] = [
      { from: 'a', to: 'b', relation: 'related' },
      { from: 'b', to: 'c', relation: 'derived_from' },
      { from: 'x', to: 'a', relation: 'supports' },
    ];
    expect(visibleTimelineLinks(links, map)).toEqual([{ from: 'a', to: 'b', relation: 'related' }]);
  });
});
