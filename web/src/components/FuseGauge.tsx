interface Props {
  latency: number | null;
  ok: boolean;
  limit?: number;
  degraded?: boolean;
  waiting?: boolean;
  idleLabel?: string;
}

/** 半圆仪表：指针为服务端实测召回延迟，红色扇区为熔断阈值之后的熔断区。 */
export function FuseGauge({
  latency,
  ok,
  limit = 200,
  degraded = false,
  waiting = false,
  idleLabel = '尚无召回采样',
}: Props) {
  const safeLimit = Math.max(1, limit);
  const max = safeLimit * 1.5;
  const W = 220;
  const H = 124;
  const cx = W / 2;
  const cy = 112;
  const r = 92;
  const ang = (v: number) => Math.PI + (Math.min(max, Math.max(0, v)) / max) * Math.PI;
  const pt = (a: number, rr = r) => [cx + Math.cos(a) * rr, cy + Math.sin(a) * rr];
  const arc = (v0: number, v1: number, rr = r) => {
    const [x0, y0] = pt(ang(v0), rr);
    const [x1, y1] = pt(ang(v1), rr);
    return `M${x0},${y0} A${rr},${rr} 0 0 1 ${x1},${y1}`;
  };
  const v = latency ?? 0;
  const [nx, ny] = pt(ang(v), r - 14);
  const ticks = Array.from({ length: 7 }, (_, i) => (max * i) / 6);
  const tripped = Boolean(degraded) || (latency !== null && latency > safeLimit);
  const statusText = waiting
    ? '探测中'
    : !ok
      ? '不可达 · 透传 L0 壳'
      : tripped
        ? '已熔断 · 降级'
        : latency === null
          ? idleLabel
          : '在线内';
  const readClass = tripped || (!waiting && !ok) ? 'tripped' : latency === null ? 'idle' : '';
  return (
    <div className="gauge">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`服务端召回延迟 ${latency ?? '暂无采样'} 毫秒，熔断阈值 ${safeLimit} 毫秒`}
      >
        <path d={arc(0, safeLimit)} className="g-track" />
        <path d={arc(safeLimit, max)} className="g-fuse" />
        {latency !== null && <path d={arc(0, v)} className="g-val" />}
        {ticks.map((t) => {
          const [x0, y0] = pt(ang(t), r + 6);
          const [x1, y1] = pt(ang(t), r + 11);
          return <line key={t} x1={x0} y1={y0} x2={x1} y2={y1} className="g-tick" />;
        })}
        <line x1={cx} y1={cy} x2={nx} y2={ny} className="g-needle" />
        <circle cx={cx} cy={cy} r={4} className="g-hub" />
      </svg>
      <div className={`g-read ${readClass}`.trim()}>
        <b>{latency ?? '—'}</b>
        <span>ms</span>
        <em>{statusText}</em>
      </div>
    </div>
  );
}
