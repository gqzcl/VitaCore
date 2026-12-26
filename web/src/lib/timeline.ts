import type { TimelineLink, TimelineNode } from '../api/types';

export function mergeTimelineNodes(prev: TimelineNode[], next: TimelineNode[]): TimelineNode[] {
  const seen = new Set<string>();
  const out: TimelineNode[] = [];
  for (const n of prev) {
    if (seen.has(n.id)) continue;
    seen.add(n.id);
    out.push(n);
  }
  for (const n of next) {
    if (seen.has(n.id)) continue;
    seen.add(n.id);
    out.push(n);
  }
  return out;
}

export function mergeTimelineLinks(prev: TimelineLink[], next: TimelineLink[]): TimelineLink[] {
  const seen = new Set<string>();
  const out: TimelineLink[] = [];
  const key = (l: TimelineLink) => `${l.from}|${l.relation}|${l.to}`;
  for (const l of prev) {
    const k = key(l);
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(l);
  }
  for (const l of next) {
    const k = key(l);
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(l);
  }
  return out;
}

export function visibleTimelineLinks(links: TimelineLink[], nodeMap: Map<string, TimelineNode>): TimelineLink[] {
  return links.filter((l) => nodeMap.has(l.from) && nodeMap.has(l.to));
}

// Storage points from the correction to its predecessor. Present only
// unambiguous visible chains in reading order. Keep branches as raw links.
export function correctionChains(links: TimelineLink[]): string[][] {
  const next = new Map<string, Set<string>>();
  const prev = new Map<string, Set<string>>();
  for (const { from, to, relation } of links) {
    if (relation !== 'corrects') continue;
    if (!next.has(to)) next.set(to, new Set());
    if (!prev.has(from)) prev.set(from, new Set());
    next.get(to)!.add(from);
    prev.get(from)!.add(to);
  }
  const chains: string[][] = [];
  for (const start of next.keys()) {
    if (prev.has(start)) continue;
    const path = [start];
    let current = start;
    while (next.get(current)?.size === 1) {
      const [id] = next.get(current)!;
      if (prev.get(id)?.size !== 1 || path.includes(id)) break;
      path.push(id);
      current = id;
    }
    if (path.length > 2 && !next.has(current)) chains.push(path);
  }
  return chains;
}
