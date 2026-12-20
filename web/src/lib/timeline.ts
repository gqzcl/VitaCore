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
