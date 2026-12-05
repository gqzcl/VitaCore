import { useMemo } from 'react';
import type { KBGraphEdge, KBGraphNode } from '../../api/types';
import { SCOPES } from '../../data/model';

interface KBGraphSVGProps {
  nodes: KBGraphNode[];
  edges: KBGraphEdge[];
  selectedCode?: string;
  onSelectCode: (code: string) => void;
}

export function KBGraphSVG({ nodes, edges, selectedCode, onSelectCode }: KBGraphSVGProps) {
  const W = 720;
  const H = 380;
  const cx = W / 2;
  const cy = H / 2;

  const layout = useMemo(() => {
    const map = new Map<string, { x: number; y: number; node: KBGraphNode }>();
    const total = nodes.length;
    if (total === 0) return { map, list: [] as Array<{ x: number; y: number; node: KBGraphNode }> };

    const centerNode = (selectedCode && nodes.find((n) => n.record_code === selectedCode)) || nodes[0];
    const rest = nodes.filter((n) => n.record_code !== centerNode.record_code);
    map.set(centerNode.record_code, { x: cx, y: cy, node: centerNode });

    const rx = 240;
    const ry = 135;
    rest.forEach((node, i) => {
      const a = (i / Math.max(1, rest.length)) * Math.PI * 2 - Math.PI / 2;
      map.set(node.record_code, {
        x: cx + Math.cos(a) * rx,
        y: cy + Math.sin(a) * ry,
        node,
      });
    });

    return { map, list: Array.from(map.values()) };
  }, [nodes, selectedCode, cx, cy]);

  if (nodes.length === 0) {
    return <p className="empty-note">当前过滤条件下没有可绘制的知识关联图谱节点。</p>;
  }

  return (
    <svg className="kb-graph-svg" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="知识档案库关联网络图谱">
      {edges.map((e, i) => {
        const p0 = layout.map.get(e.src_code);
        const p1 = layout.map.get(e.dst_code);
        if (!p0 || !p1) return null;
        const dx = p1.x - p0.x;
        const dy = p1.y - p0.y;
        const len = Math.hypot(dx, dy) || 1;
        const bow = (i % 2 === 0 ? -1 : 1) * 20;
        const mx = (p0.x + p1.x) / 2 + (-dy / len) * bow;
        const my = (p0.y + p1.y) / 2 + (dx / len) * bow;
        const lx = 0.25 * p0.x + 0.5 * mx + 0.25 * p1.x;
        const ly = 0.25 * p0.y + 0.5 * my + 0.25 * p1.y;
        const active = selectedCode && (e.src_code === selectedCode || e.dst_code === selectedCode);
        const d = `M ${p0.x} ${p0.y} Q ${mx} ${my} ${p1.x} ${p1.y}`;
        return (
          <g key={e.link_id} className={`c-edge ${active ? 'sel' : ''}`}>
            <path d={d} className="c-hit" />
            <path d={d} />
            <text x={lx} y={ly} dy={-4} textAnchor="middle">
              {e.relation_type}
            </text>
          </g>
        );
      })}

      {layout.list.map(({ x, y, node }) => {
        const isSel = node.record_code === selectedCode;
        const hue = SCOPES.find((s) => s.id === node.scope_domain)?.hue ?? 'var(--ink)';
        return (
          <g
            key={node.record_code}
            className={`kb-gnode ${isSel ? 'on' : ''}`}
            onClick={() => onSelectCode(node.record_code)}
          >
            <circle cx={x} cy={y} r={isSel ? 11 : 8} fill={hue} />
            <text x={x} y={y - (isSel ? 16 : 13)} textAnchor="middle" className="kb-gcode">
              {node.record_code}
            </text>
            <text x={x} y={y + (isSel ? 23 : 20)} textAnchor="middle" className="kb-gtitle">
              {node.title.length > 16 ? `${node.title.slice(0, 15)}…` : node.title}
            </text>
          </g>
        );
      })}
    </svg>
  );
}
