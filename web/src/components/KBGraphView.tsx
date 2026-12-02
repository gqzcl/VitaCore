import { useEffect, useId, useMemo, useState } from 'react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { KBGraphNode, KBGraphResult, PersonaMode } from '../api/types';
import { ErrorNotice } from './ErrorNotice';
import { StatusBadge } from './StatusBadge';

interface KBGraphViewProps {
  client: VitaCoreMcpClient;
  tenant?: string;
  category?: string;
  mode?: PersonaMode;
  center?: string;
  selectedCode: string;
  revision: number;
  onOpenRecord: (code: string) => void;
  onCenterChange: (code?: string) => void;
}

const MAX_NODES = 45;
const COLORS = 6;
const WIDTH = 1000;
const HEIGHT = 830;
const CENTER = { x: WIDTH / 2, y: HEIGHT / 2 };
const RELATION_LABELS: Record<string, string> = {
  related: '相关', references: '引用', depends_on: '依赖', supersedes: '替代', part_of: '属于',
};

function categoryColor(slug: string) {
  let hash = 0;
  for (const char of slug) hash = (hash * 31 + char.charCodeAt(0)) % COLORS;
  return `vc-kb-graph-color-${hash}`;
}

function placeNodes(nodes: KBGraphNode[], centered: boolean) {
  const points = new Map<string, { x: number; y: number }>();
  let next = 0;
  if (nodes.length && (centered || nodes.length === 1)) {
    points.set(nodes[0].record_code, CENTER);
    next = 1;
  }
  for (const [index, [radius, capacity]] of [[118, 8], [240, 16], [353, 23]].entries()) {
    const ring = nodes.slice(next, next + capacity);
    ring.forEach((node, i) => {
      const angle = -Math.PI / 2 + ((i + (index % 2) / 2) / ring.length) * Math.PI * 2;
      points.set(node.record_code, {
        x: CENTER.x + Math.cos(angle) * radius * 1.18,
        y: CENTER.y + Math.sin(angle) * radius,
      });
    });
    next += capacity;
  }
  return points;
}

export function KBGraphView({ client, tenant, category, mode, center, selectedCode, revision, onOpenRecord, onCenterChange }: KBGraphViewProps) {
  const marker = useId();
  const [graph, setGraph] = useState<KBGraphResult | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  const [refresh, setRefresh] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError(null);
    setGraph(null);
    void client.callTool<KBGraphResult>('kb_link_graph', {
      tenant_id: tenant, center_code: center, category_slug: category, active_mode: mode, max_nodes: MAX_NODES,
    }, { signal: controller.signal }).then(({ result }) => {
      if (!controller.signal.aborted) setGraph(result);
    }).catch((err: unknown) => {
      if (!controller.signal.aborted) setError(err);
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [client, tenant, category, mode, center, revision, refresh]);

  const { nodes, edges, points, categories } = useMemo(() => {
    const nodes = graph?.nodes ?? [];
    return {
      nodes,
      edges: graph?.edges ?? [],
      points: placeNodes(nodes, Boolean(center)),
      categories: [...new Set(nodes.map((node) => node.category_slug))].sort(),
    };
  }, [graph, center]);

  const selected = nodes.find((node) => node.record_code === selectedCode);
  const selectedEdges = edges.filter((edge) => edge.src_code === selectedCode || edge.dst_code === selectedCode);
  const edgeOrder = new Map<string, number>();

  return (
    <section className="vc-card vc-kb-graph" aria-label="关联网络图谱" aria-busy={loading}>
      <div className="vc-card__head">
        <div>
          <h3 className="vc-card__title">关联网络图谱</h3>
          {graph && <span className="vc-small vc-muted">{nodes.length} 条档案 · {edges.length} 条关联</span>}
        </div>
        <div className="vc-actions">
          {center ? (
            <button type="button" className="vc-btn vc-btn--secondary vc-btn--sm" onClick={() => onCenterChange()}>
              返回全图
            </button>
          ) : (
            <button type="button" className="vc-btn vc-btn--secondary vc-btn--sm" disabled={!selected} onClick={() => onCenterChange(selectedCode)}>
              聚焦所选档案
            </button>
          )}
          <button type="button" className="vc-btn vc-btn--secondary vc-btn--sm" disabled={loading} onClick={() => setRefresh((value) => value + 1)}>
            刷新图谱
          </button>
        </div>
      </div>
      <ErrorNotice error={error} title="加载关联网络失败" />
      {loading ? <div className="vc-empty">正在加载图谱…</div> : !error && !nodes.length ? (
        <div className="vc-empty">当前范围没有档案节点。</div>
      ) : nodes.length > 0 && (
        <>
          <div className="vc-kb-graph__canvas">
            <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} role="group" aria-label="档案节点和关联，可选择节点打开档案">
              <defs>
                <marker id={marker} markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto" markerUnits="userSpaceOnUse">
                  <path d="M 0 0 L 8 4 L 0 8 Z" className="vc-kb-graph__arrow" />
                </marker>
              </defs>
              {edges.map((edge) => {
                const src = points.get(edge.src_code);
                const dst = points.get(edge.dst_code);
                if (!src || !dst || src === dst) return null;
                const pair = [edge.src_code, edge.dst_code].sort().join('/');
                const count = edgeOrder.get(pair) ?? 0;
                edgeOrder.set(pair, count + 1);
                const dx = dst.x - src.x;
                const dy = dst.y - src.y;
                const length = Math.hypot(dx, dy);
                const xDir = dx / length;
                const yDir = dy / length;
                const offset = count ? Math.ceil(count / 2) * 28 * (count % 2 ? 1 : -1) : 0;
                const bend = edge.src_code < edge.dst_code ? offset : -offset;
                const centerX = (src.x + dst.x) / 2 - yDir * bend;
                const centerY = (src.y + dst.y) / 2 + xDir * bend;
                const emphasized = !selected || edge.src_code === selectedCode || edge.dst_code === selectedCode;
                return (
                  <g key={edge.link_id} className={`vc-kb-graph__edge ${emphasized ? '' : 'vc-kb-graph__edge--muted'}`}>
                    <title>{edge.src_code} → {edge.dst_code} · {edge.relation_type}{edge.note && ` · ${edge.note}`}</title>
                    <path
                      d={`M ${src.x + 13 * xDir} ${src.y + 13 * yDir} Q ${centerX} ${centerY} ${dst.x - 15 * xDir} ${dst.y - 15 * yDir}`}
                      markerEnd={`url(#${marker})`}
                    />
                    {emphasized && (selected || edges.length <= 22) && (
                      <text x={(centerX + (src.x + dst.x) / 2) / 2} y={(centerY + (src.y + dst.y) / 2) / 2 - 6}>
                        {RELATION_LABELS[edge.relation_type] ?? edge.relation_type}
                      </text>
                    )}
                  </g>
                );
              })}
              {nodes.map((node) => {
                const point = points.get(node.record_code);
                if (!point) return null;
                const active = selectedCode === node.record_code;
                const code = node.record_code.length > 16 ? `${node.record_code.slice(0, 15)}…` : node.record_code;
                return (
                  <g
                    key={node.record_id} transform={`translate(${point.x} ${point.y})`}
                    className={`vc-kb-graph__node ${categoryColor(node.category_slug)}`}
                    role="button" tabIndex={0} aria-pressed={active} aria-label={`打开 ${node.record_code} ${node.title}`}
                    onClick={() => onOpenRecord(node.record_code)}
                    onKeyDown={(event) => {
                      if (event.key === 'Enter' || event.key === ' ') {
                        event.preventDefault();
                        onOpenRecord(node.record_code);
                      }
                    }}
                  >
                    <title>{node.record_code} {node.title}（{node.category_slug}）</title>
                    <circle r="12" />
                    <rect x="-61" y="17" width="122" height="24" rx="5" />
                    <text y="34">{code}</text>
                  </g>
                );
              })}
            </svg>
          </div>
          <div className="vc-actions" aria-label="图谱分类图例">
            {categories.map((slug) => <span key={slug} className={`vc-kb-graph-category ${categoryColor(slug)}`}>{slug}</span>)}
          </div>
          {selected && (
            <div className="vc-kb-graph-selection">
              <div className="vc-actions"><code className="vc-kb-code">{selected.record_code}</code> <strong>{selected.title}</strong> <StatusBadge status={selected.status} /></div>
              {selectedEdges.length > 0 ? (
                <ul>
                  {selectedEdges.map((edge) => {
                    const outgoing = edge.src_code === selectedCode;
                    const peer = outgoing ? edge.dst_code : edge.src_code;
                    return (
                      <li key={edge.link_id}>
                        <span>{outgoing ? '指向' : '来自'} {RELATION_LABELS[edge.relation_type] ?? edge.relation_type} </span>
                        <button type="button" className="vc-kb-ref-link" onClick={() => onOpenRecord(peer)}>{peer}</button>
                        {edge.note && <span className="vc-muted"> {edge.note}</span>}
                      </li>
                    );
                  })}
                </ul>
              ) : <p className="vc-small vc-muted">图中没有与此档案相连的节点。</p>}
            </div>
          )}
        </>
      )}
    </section>
  );
}
