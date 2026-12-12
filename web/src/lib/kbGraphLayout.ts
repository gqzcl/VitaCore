import type { KBGraphEdge, KBGraphNode } from '../api/types';

interface Point {
  node: KBGraphNode;
  neighbors: Set<string>;
  x: number;
  y: number;
}

function arrange(points: Point[]) {
  const count = points.length;
  points.forEach((point, index) => {
    const angle = index * 2.4;
    point.x = Math.sqrt(index) * Math.cos(angle);
    point.y = Math.sqrt(index) * Math.sin(angle);
  });

  const iterations = Math.min(100, Math.ceil(10000 / count));
  for (let step = 0; step < iterations; step++) {
    const cooling = (1 - step / iterations) ** 2;
    for (const [index, point] of points.entries()) {
      for (let next = index + 1; next < count; next++) {
        const peer = points[next];
        const dx = peer.x - point.x;
        const dy = peer.y - point.y;
        const distance = Math.hypot(dx, dy) || 0.001;
        const linked = point.neighbors.has(peer.node.record_code);
        const force = linked ? (distance - 1.02) * 0.2 : -0.035 / Math.max(0.25, distance * distance);
        const shift = Math.min(force * cooling, (distance - 1) / 2) / distance;
        point.x += dx * shift;
        point.y += dy * shift;
        peer.x -= dx * shift;
        peer.y -= dy * shift;
      }
    }
  }

  const midX = points.reduce((sum, point) => sum + point.x, 0) / count;
  const midY = points.reduce((sum, point) => sum + point.y, 0) / count;
  let covariance = 0;
  let variance = 0;
  for (const point of points) {
    const dx = point.x - midX;
    const dy = point.y - midY;
    covariance += 2 * dx * dy;
    variance += dx * dx - dy * dy;
  }
  const angle = -Math.atan2(covariance, variance) / 2 - (count > 4 ? 0.91 : 0.35);
  for (const point of points) {
    const { x, y } = point;
    point.x = x * Math.cos(angle) - y * Math.sin(angle);
    point.y = x * Math.sin(angle) + y * Math.cos(angle);
  }

  const minX = Math.min(...points.map(point => point.x));
  const minY = Math.min(...points.map(point => point.y));
  for (const point of points) {
    point.x = (point.x - minX) * 184;
    point.y = (point.y - minY) * 105;
  }
  return points;
}

export function fitKBGroup(group: { points: Point[]; links: KBGraphEdge[] }, availableWidth: number) {
  const span = Math.max(...group.points.map(point => point.x));
  const width = Math.min(span + 200, Math.max(availableWidth, 200));
  const scale = span ? (width - 200) / span : 1;
  const points = group.points.map(point => ({ ...point, x: 100 + point.x * scale, y: 46 + point.y }));
  points.sort((first, second) => first.y - second.y);
  for (const [index, point] of points.entries()) {
    const nearby = points.slice(0, index).filter(peer => Math.abs(peer.x - point.x) < 168);
    for (const peer of nearby.sort((first, second) => first.y - second.y)) {
      if (Math.abs(peer.y - point.y) < 110) point.y = peer.y + 110;
    }
  }
  const height = Math.max(...points.map(point => point.y)) + 106;
  const positions = new Map(points.map(point => [point.node.record_code, point]));
  const paths = group.links.map(edge => {
    const source = positions.get(edge.src_code)!;
    const target = positions.get(edge.dst_code)!;
    const [start, end] = source.y < target.y ? [source, target] : [target, source];
    const dx = end.x - start.x;
    const dy = end.y - start.y;
    const direction = dx < 0 ? -1 : 1;
    const clearance = Math.max(0, 126 - Math.abs(dx));
    const exitX = start.x + direction * Math.max(132, Math.abs(dx) * 0.58);
    const entryX = end.x + direction * clearance;
    const path = `M${start.x},${start.y} C${exitX},${start.y - Math.min(20, dy * 0.15)} ${entryX},${end.y - dy * 0.34} ${end.x},${end.y}`;
    return { edge, source, target, path };
  });
  return { points, paths, width, height };
}

export function layoutKBGraph(nodes: KBGraphNode[], edges: KBGraphEdge[]) {
  const byCode = new Map<string, Point>();
  for (const node of nodes) {
    byCode.set(node.record_code, { node, neighbors: new Set(), x: 0, y: 0 });
  }
  const links = edges.filter(edge => {
    const source = byCode.get(edge.src_code);
    const target = byCode.get(edge.dst_code);
    if (!source || !target || source === target) return false;
    source.neighbors.add(edge.dst_code);
    target.neighbors.add(edge.src_code);
    return true;
  });

  const isolated: KBGraphNode[] = [];
  const groups = [];
  const visited = new Set<string>();
  for (const [code, point] of byCode) {
    if (visited.has(code)) continue;
    if (!point.neighbors.size) {
      isolated.push(point.node);
      continue;
    }
    const members = new Set([code]);
    const points: Point[] = [];
    for (const member of members) {
      const current = byCode.get(member)!;
      visited.add(member);
      points.push(current);
      for (const peer of current.neighbors) members.add(peer);
    }
    groups.push({ points: arrange(points), links: links.filter(edge => members.has(edge.src_code)) });
  }
  groups.sort((first, second) => second.points.length - first.points.length);
  return { byCode, groups, isolated, links };
}
