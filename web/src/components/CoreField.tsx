import { useEffect, useMemo, useRef, useState } from 'react';
import type { GraphQueryResult, GraveyardEntry } from '../api/types';
import { SCOPES, type Mote } from '../data/model';
import { ARCHIVE_AT, DEPRIORITISE_AT, LIFE_LABEL, lifeState, retention, strengthDays } from '../lib/forgetting';

interface Props {
  motes: Mote[];
  graph: GraphQueryResult;
  graveyard: GraveyardEntry[];
  blocked: string[];
  sealText: string;
  swapTick: number;
  theme: string;
  selectedId?: string;
  onSelect: (m: Mote | null) => void;
}

interface Placed {
  m: Mote;
  r: number;
  s: number;
  angle: number;
  radius: number; // 0..1 of field
  size: number;
}

const BAND_IN = 0.45;
const BAND_SPAN = 0.4;
const radiusFor = (r: number) => BAND_IN + (1 - r) * BAND_SPAN;

function hash(s: string) {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 16777619);
  return ((h >>> 0) % 10000) / 10000;
}

function scopeIndex(scope: string) {
  const i = SCOPES.findIndex((s) => s.id === scope);
  return i < 0 ? 3 : i;
}

const SECTOR = (Math.PI * 2) / SCOPES.length;
const START = -Math.PI / 2 - SECTOR / 2;

export function CoreField(props: Props) {
  const { motes, graph, graveyard, blocked, sealText, swapTick, theme, selectedId, onSelect } = props;
  const wrapRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const [hover, setHover] = useState<{ p: Placed; x: number; y: number } | null>(null);
  const hoverRef = useRef<Placed | null>(null);
  const swapRef = useRef({ tick: swapTick, at: 0 });

  const placed = useMemo<Placed[]>(() => {
    return motes
      .filter((m) => m.kind !== 'rule')
      .map((m) => {
        const s = strengthDays(m);
        const r = m.pinned ? Math.max(0.55, retention(m.ageDays, s)) : retention(m.ageDays, s);
        const idx = scopeIndex(String(m.scope));
        const jitter = hash(m.id + m.text);
        const angle = START + idx * SECTOR + SECTOR * (0.12 + 0.76 * jitter);
        return { m, r, s, angle, radius: radiusFor(r), size: 2.6 + m.importance * 5.2 };
      });
  }, [motes]);

  const rules = useMemo(() => motes.filter((m) => m.kind === 'rule'), [motes]);

  useEffect(() => {
    if (swapTick !== swapRef.current.tick) swapRef.current = { tick: swapTick, at: performance.now() };
  }, [swapTick]);

  useEffect(() => {
    const canvas = canvasRef.current!;
    const wrap = wrapRef.current!;
    const ctx = canvas.getContext('2d')!;
    let raf = 0;
    let w = 0;
    let h = 0;
    const dpr = Math.min(2, window.devicePixelRatio || 1);
    const css = getComputedStyle(document.documentElement);
    const v = (n: string) => css.getPropertyValue(n).trim();
    const C = {
      ink: v('--ink'),
      ink2: v('--ink-2'),
      ink3: v('--ink-3'),
      line: v('--line'),
      orb: v('--orb'),
      orbShade: v('--orb-shade'),
      seal: v('--seal'),
      accent: v('--accent') || v('--seal'),
      gold: v('--gold') || v('--ink-2'),
      paper: v('--paper'),
      glow: v('--orb-glow'),
      scope: SCOPES.map((s) => v(s.hue.slice(4, -1))),
    };

    const resize = () => {
      const rect = wrap.getBoundingClientRect();
      w = rect.width;
      h = rect.height;
      canvas.width = w * dpr;
      canvas.height = h * dpr;
      canvas.style.width = `${w}px`;
      canvas.style.height = `${h}px`;
    };
    resize();
    const ro = new ResizeObserver(resize);
    ro.observe(wrap);

    const nodes = (graph.seed_entities ?? []).slice(0, 14);
    const edges = graph.edges ?? [];

    const draw = (now: number) => {
      const t = now / 1000;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, w, h);
      const cx = w / 2;
      const cy = h / 2;
      const R = Math.min(w, h) / 2 - 18;
      const rot = t * 0.004;

      // --- sectors & veils -------------------------------------------
      SCOPES.forEach((sc, i) => {
        const a0 = START + i * SECTOR + rot;
        const a1 = a0 + SECTOR;
        const isBlocked = blocked.includes('*') || blocked.includes(sc.id);
        ctx.save();
        ctx.beginPath();
        ctx.moveTo(cx + Math.cos(a0) * R * 0.42, cy + Math.sin(a0) * R * 0.42);
        ctx.lineTo(cx + Math.cos(a0) * R * 0.9, cy + Math.sin(a0) * R * 0.9);
        ctx.strokeStyle = C.line;
        ctx.lineWidth = 1;
        ctx.stroke();
        if (isBlocked) {
          ctx.beginPath();
          ctx.arc(cx, cy, R * 0.9, a0, a1);
          ctx.arc(cx, cy, R * 0.42, a1, a0, true);
          ctx.closePath();
          ctx.clip();
          ctx.fillStyle = C.paper;
          ctx.globalAlpha = 0.72;
          ctx.fill();
          ctx.globalAlpha = 0.35;
          ctx.strokeStyle = C.ink3;
          for (let k = -R; k < R * 2; k += 7) {
            ctx.beginPath();
            ctx.moveTo(cx - R + k, cy - R);
            ctx.lineTo(cx - R + k + R, cy + R);
            ctx.stroke();
          }
        }
        ctx.restore();
        // label
        const am = a0 + SECTOR / 2;
        const lr = R * 0.965;
        ctx.save();
        ctx.translate(cx + Math.cos(am) * lr, cy + Math.sin(am) * lr);
        ctx.rotate(am + Math.PI / 2 + (Math.sin(am) > 0.2 ? Math.PI : 0));
        ctx.fillStyle = isBlocked ? C.seal : C.ink2;
        ctx.font = '500 11px "JetBrains Mono", monospace';
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        ctx.fillText(isBlocked ? `${sc.label} · 已隔离` : `${sc.label} ${sc.id.toUpperCase()}`, 0, 0);
        ctx.restore();
      });

      // --- forgetting thresholds --------------------------------------
      const ring = (rr: number, dash: number[], color: string, label?: string, labelAngle = 0) => {
        ctx.save();
        ctx.beginPath();
        ctx.setLineDash(dash);
        ctx.arc(cx, cy, rr * R, 0, Math.PI * 2);
        ctx.strokeStyle = color;
        ctx.lineWidth = 1;
        ctx.stroke();
        ctx.restore();
        if (label) {
          const lx = cx + rr * R * Math.cos(labelAngle);
          const ly = cy + rr * R * Math.sin(labelAngle);
          ctx.save();
          ctx.translate(lx, ly);
          let rotAng = labelAngle + Math.PI / 2;
          if (Math.sin(labelAngle) > 0.15) rotAng += Math.PI;
          ctx.rotate(rotAng);
          ctx.font = '10px "JetBrains Mono", monospace';
          const tw = ctx.measureText(label).width + 8;
          ctx.fillStyle = C.paper;
          ctx.globalAlpha = 0.88;
          ctx.fillRect(-tw / 2, -7, tw, 14);
          ctx.globalAlpha = 0.85;
          ctx.fillStyle = C.ink3;
          ctx.textAlign = 'center';
          ctx.textBaseline = 'middle';
          ctx.fillText(label, 0, 0);
          ctx.restore();
        }
      };
      ring(BAND_IN, [], C.line);
      ring(radiusFor(DEPRIORITISE_AT), [2, 5], C.line, 'R 0.25 退潮', START + SECTOR * 2 + rot);
      ring(radiusFor(ARCHIVE_AT), [1, 6], C.line, 'R 0.08 沉底', START + SECTOR * 4 + rot);
      ring(0.9, [], C.line);

      // --- L1 entities & filaments -------------------------------------
      const r1 = R * 0.335;
      const pos = new Map<string, [number, number]>();
      nodes.forEach((nd, i) => {
        const a = (i / Math.max(1, nodes.length)) * Math.PI * 2 - rot * 3 - Math.PI / 2;
        pos.set(nd.entity_id, [cx + Math.cos(a) * r1, cy + Math.sin(a) * r1]);
        pos.set(nd.canonical_name, [cx + Math.cos(a) * r1, cy + Math.sin(a) * r1]);
      });
      ctx.save();
      edges.forEach((e, i) => {
        const p0 = pos.get(e.src_entity_id) ?? pos.get(e.src_name);
        const p1 = (e.dst_entity_id && pos.get(e.dst_entity_id)) || (e.dst_name && pos.get(e.dst_name));
        if (!p0 || !p1) return;
        const isBlocked = blocked.includes(e.scope_domain) || blocked.includes('*');
        ctx.beginPath();
        ctx.moveTo(p0[0], p0[1]);
        const mx = (p0[0] + p1[0]) / 2;
        const my = (p0[1] + p1[1]) / 2;
        ctx.quadraticCurveTo(mx + (cx - mx) * 0.6, my + (cy - my) * 0.6, p1[0], p1[1]);
        ctx.strokeStyle = e.conflict_flag ? C.seal : C.ink2;
        ctx.globalAlpha = isBlocked ? 0.05 : 0.18 + 0.12 * Math.sin(t * 0.8 + i);
        ctx.setLineDash(e.trust_state === 'candidate' ? [3, 3] : []);
        ctx.lineWidth = 1;
        ctx.stroke();
      });
      ctx.restore();
      nodes.forEach((nd) => {
        const p = pos.get(nd.entity_id)!;
        const isBlocked = blocked.includes(nd.scope_domain) || blocked.includes('*');
        ctx.beginPath();
        ctx.arc(p[0], p[1], 2.5 + Math.min(4, (nd.mention_count ?? 1) / 14), 0, Math.PI * 2);
        ctx.fillStyle = isBlocked ? C.ink3 : C.ink;
        ctx.globalAlpha = isBlocked ? 0.25 : 0.9;
        ctx.fill();
        ctx.globalAlpha = isBlocked ? 0.2 : 0.75;
        ctx.font = '11px "Noto Sans CJK SC", sans-serif';
        ctx.fillStyle = C.ink2;
        ctx.textAlign = p[0] < cx ? 'right' : 'left';
        ctx.fillText(isBlocked ? '▒▒' : nd.canonical_name, p[0] + (p[0] < cx ? -7 : 7), p[1] + 4);
        ctx.globalAlpha = 1;
      });

      // --- L2 motes -------------------------------------------------------
      placed.forEach((p, i) => {
        const isBlocked = blocked.includes('*') || blocked.includes(String(p.m.scope));
        const drift = Math.sin(t * 0.6 + i * 1.7) * 0.006;
        const a = p.angle + rot + Math.cos(t * 0.3 + i) * 0.01;
        const rr = (p.radius + drift) * R;
        const x = cx + Math.cos(a) * rr;
        const y = cy + Math.sin(a) * rr;
        (p as Placed & { x: number; y: number }).x = x;
        (p as Placed & { x: number; y: number }).y = y;
        const col = C.scope[scopeIndex(String(p.m.scope))];
        const alpha = isBlocked ? 0.08 : 0.18 + 0.82 * p.r;
        const isHover = hoverRef.current?.m.id === p.m.id || selectedId === p.m.id;
        ctx.save();
        ctx.globalAlpha = alpha;
        if (isHover) {
          ctx.beginPath();
          ctx.arc(x, y, p.size + 7, 0, Math.PI * 2);
          ctx.strokeStyle = C.ink;
          ctx.lineWidth = 1;
          ctx.globalAlpha = 1;
          ctx.stroke();
          ctx.globalAlpha = alpha;
        }
        if (p.m.kind === 'mental_model') {
          ctx.fillStyle = col;
          ctx.fillRect(x - p.size, y - p.size, p.size * 2, p.size * 2);
        } else if (p.m.channel === 'subconscious') {
          ctx.beginPath();
          ctx.arc(x, y, p.size, 0, Math.PI * 2);
          ctx.setLineDash([2, 2]);
          ctx.strokeStyle = col;
          ctx.lineWidth = 1.4;
          ctx.stroke();
        } else {
          ctx.beginPath();
          ctx.arc(x, y, p.size, 0, Math.PI * 2);
          ctx.fillStyle = col;
          ctx.fill();
        }
        if (p.m.pinned && !isBlocked) {
          ctx.globalAlpha = 1;
          ctx.beginPath();
          ctx.arc(x, y, 1.8, 0, Math.PI * 2);
          ctx.fillStyle = C.seal;
          ctx.fill();
        }
        ctx.restore();
      });

      // --- L3 rules & graveyard on the outer rim ----------------------
      const rimR = R * 0.9;
      rules.forEach((rule, i) => {
        const a = -Math.PI / 2 + (i - (rules.length - 1) / 2) * 0.09 + rot;
        const x = cx + Math.cos(a) * rimR;
        const y = cy + Math.sin(a) * rimR;
        ctx.save();
        ctx.translate(x, y);
        ctx.rotate(Math.PI / 4);
        ctx.fillStyle = C.ink;
        ctx.fillRect(-4, -4, 8, 8);
        ctx.restore();
        void rule;
      });
      graveyard.slice(0, 8).forEach((_, i) => {
        const a = Math.PI / 2 + (i - (Math.min(8, graveyard.length) - 1) / 2) * 0.08 + rot;
        const x = cx + Math.cos(a) * rimR;
        const y = cy + Math.sin(a) * rimR;
        ctx.save();
        ctx.strokeStyle = C.ink3;
        ctx.lineWidth = 1.4;
        ctx.beginPath();
        ctx.moveTo(x, y - 6);
        ctx.lineTo(x, y + 6);
        ctx.moveTo(x - 4, y - 2);
        ctx.lineTo(x + 4, y - 2);
        ctx.stroke();
        ctx.restore();
      });

      // --- L0 orb (孑遗千星 · 纯白星核与羽翼星轨) -------------------------
      const r0 = R * 0.205;
      const breathe = 1 + Math.sin(t * 0.9) * 0.008;
      ctx.save();
      const halo = ctx.createRadialGradient(cx, cy, r0 * 0.75, cx, cy, r0 * 2.45);
      halo.addColorStop(0, C.glow);
      halo.addColorStop(0.6, 'rgba(56, 217, 232, 0.08)');
      halo.addColorStop(1, 'rgba(0,0,0,0)');
      ctx.fillStyle = halo;
      ctx.beginPath();
      ctx.arc(cx, cy, r0 * 2.45, 0, Math.PI * 2);
      ctx.fill();

      // 对称羽翎星弧（随时间极缓慢旋转）
      ctx.save();
      ctx.translate(cx, cy);
      ctx.rotate(-t * 0.04);
      ctx.strokeStyle = C.accent;
      ctx.globalAlpha = 0.34;
      ctx.lineWidth = 1.2;
      ctx.beginPath();
      ctx.arc(0, 0, r0 * 1.44, -Math.PI * 0.82, -Math.PI * 0.18);
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(0, 0, r0 * 1.44, Math.PI * 0.18, Math.PI * 0.82);
      ctx.stroke();
      ctx.strokeStyle = C.gold;
      ctx.globalAlpha = 0.42;
      ctx.setLineDash([2, 6]);
      ctx.beginPath();
      ctx.arc(0, 0, r0 * 1.58, 0, Math.PI * 2);
      ctx.stroke();
      ctx.restore();

      const g = ctx.createRadialGradient(cx - r0 * 0.35, cy - r0 * 0.45, r0 * 0.1, cx, cy, r0 * breathe);
      g.addColorStop(0, C.orb);
      g.addColorStop(0.72, C.orb);
      g.addColorStop(1, C.orbShade);
      ctx.fillStyle = g;
      ctx.shadowColor = 'rgba(11, 131, 153, 0.22)';
      ctx.shadowBlur = 42;
      ctx.shadowOffsetY = 12;
      ctx.beginPath();
      ctx.arc(cx, cy, r0 * breathe, 0, Math.PI * 2);
      ctx.fill();
      ctx.restore();
      ctx.beginPath();
      ctx.arc(cx, cy, r0 * breathe, 0, Math.PI * 2);
      ctx.strokeStyle = C.accent;
      ctx.globalAlpha = 0.35;
      ctx.lineWidth = 1.2;
      ctx.stroke();
      ctx.globalAlpha = 1;

      // seal text ring
      const sinceSwap = (now - swapRef.current.at) / 1000;
      const flash = swapRef.current.at > 0 && sinceSwap < 1.6 ? 1 - sinceSwap / 1.6 : 0;
      const text = sealText;
      const tr = r0 * 1.21;
      ctx.save();
      ctx.font = '500 10px "JetBrains Mono", monospace';
      ctx.fillStyle = flash > 0 ? C.accent : C.ink2;
      ctx.globalAlpha = 0.7 + flash * 0.3;
      const step = (Math.PI * 2) / text.length;
      for (let i = 0; i < text.length; i++) {
        const a = i * step - t * 0.05;
        ctx.save();
        ctx.translate(cx + Math.cos(a) * tr, cy + Math.sin(a) * tr);
        ctx.rotate(a + Math.PI / 2);
        ctx.textAlign = 'center';
        ctx.fillText(text[i], 0, 0);
        ctx.restore();
      }
      ctx.restore();

      // centre four-point star & peacock core
      ctx.save();
      ctx.translate(cx, cy);
      ctx.fillStyle = C.accent;
      ctx.globalAlpha = 0.85;
      ctx.beginPath();
      const sOut = 9.5;
      const sIn = 2.6;
      for (let i = 0; i < 8; i++) {
        const rad = (i % 2 === 0 ? sOut : sIn);
        const ang = (i * Math.PI) / 4 - Math.PI / 2;
        if (i === 0) ctx.moveTo(Math.cos(ang) * rad, Math.sin(ang) * rad);
        else ctx.lineTo(Math.cos(ang) * rad, Math.sin(ang) * rad);
      }
      ctx.closePath();
      ctx.fill();
      ctx.beginPath();
      ctx.arc(0, 0, 2.5, 0, Math.PI * 2);
      ctx.fillStyle = C.gold;
      ctx.globalAlpha = 1;
      ctx.fill();
      ctx.restore();

      // swap wave: 引擎换了，核未动
      if (flash > 0) {
        const wr = R * (1.05 - (1 - flash) * 0.75);
        ctx.beginPath();
        ctx.arc(cx, cy, wr, 0, Math.PI * 2);
        ctx.strokeStyle = C.accent;
        ctx.globalAlpha = flash * 0.65;
        ctx.lineWidth = 1.8;
        ctx.stroke();
        ctx.beginPath();
        ctx.arc(cx, cy, wr * 0.86, 0, Math.PI * 2);
        ctx.strokeStyle = C.gold;
        ctx.globalAlpha = flash * 0.45;
        ctx.lineWidth = 1.1;
        ctx.stroke();
        ctx.globalAlpha = 1;
      }

      raf = requestAnimationFrame(draw);
    };
    raf = requestAnimationFrame(draw);
    return () => {
      cancelAnimationFrame(raf);
      ro.disconnect();
    };
  }, [placed, rules, graph, graveyard, blocked, sealText, theme, selectedId]);

  const pick = (ev: React.MouseEvent) => {
    const rect = canvasRef.current!.getBoundingClientRect();
    const x = ev.clientX - rect.left;
    const y = ev.clientY - rect.top;
    let best: Placed | null = null;
    let bd = 14;
    for (const p of placed as Array<Placed & { x?: number; y?: number }>) {
      if (p.x === undefined || p.y === undefined) continue;
      if (blocked.includes('*') || blocked.includes(String(p.m.scope))) continue;
      const d = Math.hypot(p.x - x, p.y - y);
      if (d < bd) {
        bd = d;
        best = p;
      }
    }
    return { best, x, y };
  };

  return (
    <div
      ref={wrapRef}
      className="core-field"
      onMouseMove={(e) => {
        const { best, x, y } = pick(e);
        hoverRef.current = best;
        if (!best) {
          setHover(null);
          return;
        }
        const cw = wrapRef.current?.clientWidth ?? 520;
        const clampedX = Math.max(120, Math.min(cw - 120, x));
        const clampedY = Math.max(92, y);
        setHover({ p: best, x: clampedX, y: clampedY });
      }}
      onMouseLeave={() => {
        hoverRef.current = null;
        setHover(null);
      }}
      onClick={(e) => onSelect(pick(e).best?.m ?? null)}
      style={{ cursor: hover ? 'pointer' : 'default' }}
    >
      <canvas ref={canvasRef} aria-label="VitaCore 记忆核心：中心为只读 L0 人格，内环为 L1 图谱，外围为按留存度漂移的 L2 记忆" />
      {hover && (
        <div className="mote-tip" style={{ left: hover.x, top: hover.y }}>
          <div className="mote-tip-meta">
            <span>{SCOPES[scopeIndex(String(hover.p.m.scope))].label}</span>
            <span>{hover.p.m.channel === 'subconscious' ? '潜意识' : '明示'}</span>
            <span>{LIFE_LABEL[lifeState(hover.p.r, hover.p.m.pinned)]}</span>
          </div>
          <p>{hover.p.m.text}</p>
          <div className="mote-tip-num">
            R {hover.p.r.toFixed(2)} · S {hover.p.s.toFixed(0)} 天{hover.p.m.estimated ? ' · 估算' : ''}
          </div>
        </div>
      )}
    </div>
  );
}
