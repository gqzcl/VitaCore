import { useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from 'react';
import type { KBGraphEdge, KBGraphNode } from '../../api/types';
import { SCOPES } from '../../data/model';
import { fitKBGroup, layoutKBGraph } from '../../lib/kbGraphLayout';

interface KBGraphSVGProps {
  nodes: KBGraphNode[];
  edges: KBGraphEdge[];
  selectedCode?: string;
  onSelectCode: (code: string) => void;
}

const relations: Record<string, string> = {
  related: '关联', references: '引用', depends_on: '依赖', supersedes: '取代', part_of: '属于',
};

function scopeColor(node: KBGraphNode) {
  return SCOPES.find(scope => scope.id === node.scope_domain)?.hue ?? 'var(--ink-2)';
}

export function KBGraphSVG({ nodes, edges, selectedCode, onSelectCode }: KBGraphSVGProps) {
  const layout = useMemo(() => layoutKBGraph(nodes, edges), [nodes, edges]);
  const { isolated, byCode, links } = layout;
  const field = useRef<HTMLDivElement>(null);
  const [availableWidth, setAvailableWidth] = useState(0);
  useLayoutEffect(() => {
    const container = field.current;
    if (!container) return;
    const measure = () => setAvailableWidth(container.clientWidth);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    return () => observer.disconnect();
  }, [layout]);
  const groups = useMemo(() => layout.groups.map(group => fitKBGroup(group, availableWidth)), [layout, availableWidth]);
  const [hovered, setHovered] = useState('');
  const [focused, setFocused] = useState('');
  const activeCode = hovered || focused;
  const active = byCode.get(activeCode);
  const secondary = groups.slice(1);
  const stackSmallerGroups = secondary.length > 1 &&
    secondary.reduce((sum, group) => sum + group.height, 0) <= groups[0].height * 1.25;

  if (!nodes.length) {
    return <p className="empty-note">没有找到档案，请检查中心编号或切换分类。</p>;
  }

  function renderGroup(group: (typeof groups)[number]) {
    const { width, height, points } = group;
    return (
      <div className="kb-star-group" key={points[0].node.record_code} style={{ flexBasis: width, minWidth: width, minHeight: height }}>
        <svg className="kb-graph-svg" viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" aria-label="档案关联" role="img">
          {group.paths.map(({ edge, source, target, path }) => {
            const lit = activeCode === edge.src_code || activeCode === edge.dst_code;
            return (
              <g key={edge.link_id} className={`kb-connection ${lit ? 'lit' : active ? 'dimmed' : ''}`}>
                <title>{source.node.title} → {target.node.title} · {relations[edge.relation_type] ?? edge.relation_type}</title>
                <path d={path} />
                <path className="kb-edge-hit" d={path} />
              </g>
            );
          })}
        </svg>
        {points.map(point => {
          const { node, neighbors } = point;
          const code = node.record_code;
          const dimmed = active && activeCode !== code && !active.neighbors.has(code);
          return (
            <button
              type="button" key={code}
              className={`kb-gnode ${dimmed ? 'dimmed' : ''} ${code === selectedCode ? 'center' : ''}`}
              style={{ left: `${point.x / width * 100}%`, top: `${point.y / height * 100}%`, '--scope': scopeColor(node), '--size': `${Math.min(28, 12 + neighbors.size * 4)}px` } as CSSProperties}
              onMouseEnter={() => setHovered(code)} onMouseLeave={() => setHovered('')}
              onFocus={() => setFocused(code)} onBlur={() => setFocused('')}
              onClick={() => onSelectCode(code)}
              aria-label={`${node.title}，${code}，关联 ${neighbors.size} 份档案`}
            >
              <i className="kb-star" />
              <span className="kb-star-title">{node.title}</span>
              <span className="kb-star-code" aria-hidden="true">{code}</span>
            </button>
          );
        })}
      </div>
    );
  }

  return (
    <>
      <div className="kb-graph-key">
        <span>{nodes.length} 份档案 · {links.length} 条关联</span>
        {SCOPES.filter(scope => nodes.some(node => node.scope_domain === scope.id)).map(scope => (
          <span key={scope.id}><i style={{ background: scope.hue }} />{scope.label}</span>
        ))}
      </div>
      {groups.length > 0 && (
        <div className="kb-star-field" ref={field} role="region" aria-label="知识档案关联网络">
          {stackSmallerGroups ? (
            <>
              {renderGroup(groups[0])}
              <div className="kb-star-clusters">{secondary.map(renderGroup)}</div>
            </>
          ) : groups.map(renderGroup)}
        </div>
      )}
      {isolated.length > 0 && (
        <details className="kb-isolated" open>
          <summary>当前图中未关联的档案（{isolated.length}）</summary>
          <div>
            {isolated.map(node => (
              <button key={node.record_code} type="button" title={`${node.title} · ${node.record_code}`} onClick={() => onSelectCode(node.record_code)}>
                <i style={{ background: scopeColor(node) }} />
                <span>{node.title}</span>
              </button>
            ))}
          </div>
        </details>
      )}
    </>
  );
}
