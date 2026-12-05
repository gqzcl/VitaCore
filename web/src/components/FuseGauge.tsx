interface Props {
  latency: number | null;
  ok: boolean;
  limit?: number;
}

/** 半圆仪表：指针为实测延迟，红色扇区为 200ms 之后的熔断区。 */
export function FuseGauge({ latency, ok, limit = 200 }: Props) {
  const max = limit * 1.5;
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
  const ticks = [0, 50, 100, 150, 200, 250, 300];
  const tripped = latency !== null && latency > limit;
  return (
    <div className="gauge">
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`召回延迟 ${latency ?? '未知'} 毫秒，熔断阈值 ${limit} 毫秒`}>
        <path d={arc(0, limit)} className="g-track" />
        <path d={arc(limit, max)} className="g-fuse" />
        {latency !== null && <path d={arc(0, v)} className="g-val" />}
        {ticks.map((t) => {
          const [x0, y0] = pt(ang(t), r + 6);
          const [x1, y1] = pt(ang(t), r + 11);
          return <line key={t} x1={x0} y1={y0} x2={x1} y2={y1} className="g-tick" />;
        })}
        <line x1={cx} y1={cy} x2={nx} y2={ny} className="g-needle" />
        <circle cx={cx} cy={cy} r={4} className="g-hub" />
      </svg>
      <div className={`g-read ${tripped ? 'tripped' : ''}`}>
        <b>{latency ?? '—'}</b>
        <span>ms</span>
        <em>{latency === null ? '探测中' : !ok ? '不可达 · 透传 L0 壳' : tripped ? '已熔断 · 降级' : '在线内'}</em>
      </div>
    </div>
  );
}
