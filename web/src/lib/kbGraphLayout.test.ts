import { describe, expect, it } from 'vitest';
import type { KBGraphNode } from '../api/types';
import { fitKBGroup, layoutKBGraph } from './kbGraphLayout';

function node(code: string): KBGraphNode {
  return {
    record_id: code, record_code: code, category_slug: 'tech',
    title: '跨模型持续主体与记忆归属', status: 'active', scope_domain: 'project',
  };
}

function link(src: string, dst: string) {
  return { link_id: `${src}-${dst}`, src_code: src, dst_code: dst, relation_type: 'related' };
}

describe('knowledge graph layout', () => {
  it('keeps cycles together, retains link directions and separates unlinked records', () => {
    const nodes = ['a', 'b', 'c', 'd', 'e', 'f'].map(node);
    const edges = [link('a', 'b'), link('c', 'b'), link('c', 'd'), link('d', 'b'), link('f', 'outside')];
    const layout = layoutKBGraph(nodes, edges);
    expect(layout.groups.map(group => group.points.length)).toEqual([4]);
    expect(layout.groups[0].links).toEqual(edges.slice(0, 4));
    expect(layout.isolated).toEqual(nodes.slice(4));
  });

  it('keeps disconnected groups separate and handles empty results', () => {
    const nodes = ['a', 'b', 'c', 'd', 'e'].map(node);
    const layout = layoutKBGraph(nodes, [link('a', 'b'), link('c', 'd'), link('e', 'd')]);
    expect(layout.groups.map(group => group.points.length)).toEqual([3, 2]);
    expect(layoutKBGraph(nodes, []).isolated).toEqual(nodes);
    expect(layoutKBGraph([], []).groups).toEqual([]);
  });

  it.each([318, 558, 904, 1464])('fits labels without collisions at %i px', width => {
    const nodes = Array.from({ length: 40 }, (_, index) => node(`TECH-LONG-RECORD-${index}`));
    const edges = nodes.slice(1).map((child, index) => link(nodes[Math.floor(index / 3)].record_code, child.record_code));
    const [group] = layoutKBGraph(nodes, edges).groups;
    const fitted = fitKBGroup(group, width);
    expect(fitted.width).toBeLessThanOrEqual(width);
    expect(fitted.paths).toHaveLength(edges.length);
    expect(fitted.points).toHaveLength(nodes.length);
    for (const [index, point] of fitted.points.entries()) {
      expect(point.x).toBeGreaterThanOrEqual(82);
      expect(point.x).toBeLessThanOrEqual(fitted.width - 82);
      expect(point.y).toBeLessThanOrEqual(fitted.height - 100);
      for (const peer of fitted.points.slice(index + 1)) {
        expect(Math.abs(point.x - peer.x) >= 164 || Math.abs(point.y - peer.y) >= 100).toBe(true);
      }
    }
  });
});
