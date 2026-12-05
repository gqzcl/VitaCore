import { ARCHIVE_AT, DEPRIORITISE_AT, daysUntil, retention, strengthDays, type StrengthInput } from '../lib/forgetting';

interface Props {
  input: StrengthInput;
  ageDays?: number;
  pinned?: boolean;
  height?: number;
  horizon?: number;
}

export function ForgettingCurve({ input, ageDays, pinned, height = 120, horizon }: Props) {
  const S = strengthDays(input);
  const W = 300;
  const H = height;
  const pad = { l: 4, r: 4, t: 8, b: 18 };
  const maxT = horizon ?? Math.max(60, Math.min(720, daysUntil(ARCHIVE_AT, S) * 1.25));
  const x = (d: number) => pad.l + (d / maxT) * (W - pad.l - pad.r);
  const y = (r: number) => pad.t + (1 - r) * (H - pad.t - pad.b);
  const pts: string[] = [];
  for (let i = 0; i <= 80; i++) {
    const d = (i / 80) * maxT;
    pts.push(`${x(d).toFixed(1)},${y(pinned ? Math.max(0.55, retention(d, S)) : retention(d, S)).toFixed(1)}`);
  }
  const area = `M${x(0)},${y(0)} L${pts.join(' L')} L${x(maxT)},${y(0)} Z`;
  const now = ageDays !== undefined ? Math.min(maxT, ageDays) : undefined;
  const rNow = now !== undefined ? retention(now, S) : undefined;
  const dDep = daysUntil(DEPRIORITISE_AT, S);
  const dArc = daysUntil(ARCHIVE_AT, S);
  return (
    <figure className="curve">
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={`遗忘曲线，记忆强度 ${S.toFixed(0)} 天`}>
        <path d={area} className="curve-area" />
        <polyline points={pts.join(' ')} className="curve-line" />
        <line x1={pad.l} x2={W - pad.r} y1={y(DEPRIORITISE_AT)} y2={y(DEPRIORITISE_AT)} className="curve-th" />
        <line x1={pad.l} x2={W - pad.r} y1={y(ARCHIVE_AT)} y2={y(ARCHIVE_AT)} className="curve-th curve-th-2" />
        {now !== undefined && rNow !== undefined && (
          <g>
            <line x1={x(now)} x2={x(now)} y1={pad.t} y2={H - pad.b} className="curve-now" />
            <circle cx={x(now)} cy={y(pinned ? Math.max(0.55, rNow) : rNow)} r={4} className="curve-dot" />
          </g>
        )}
        <text x={W - pad.r} y={H - 4} textAnchor="end" className="curve-axis">{Math.round(maxT)} 天</text>
        <text x={pad.l} y={H - 4} className="curve-axis">今天</text>
      </svg>
      <figcaption>
        <span>S = <b>{S.toFixed(1)}</b> 天</span>
        <span>{dDep < maxT * 4 ? `${Math.round(dDep)} 天后退潮` : '长期鲜活'}</span>
        <span>{pinned ? '已钉住 · 不沉底' : `${Math.round(dArc)} 天后沉底`}</span>
      </figcaption>
    </figure>
  );
}
