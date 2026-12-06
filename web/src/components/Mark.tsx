export function Mark({ size = 30 }: { size?: number }) {
  return (
    <svg className="mark" width={size} height={size} viewBox="0 0 64 64" aria-hidden="true">
      {/* 外层星轨环 */}
      <circle cx="32" cy="32" r="29" className="mark-orbit" />
      <path d="M12 18 A 26 26 0 0 1 52 18" className="mark-arc" />
      {/* 孔雀翎羽双翼弧线 */}
      <path d="M7 42 C 18 18, 42 10, 58 14 C 46 18, 38 24, 34 32" className="mark-wing" />
      <path d="M11 49 C 22 32, 39 24, 54 27" className="mark-wing-sub" />
      <circle cx="52" cy="16" r="2.2" className="mark-gold" />
      {/* 中心纯白星核与四芒星 */}
      <circle cx="32" cy="32" r="14" className="mark-orb" />
      <path
        d="M32 21 L34.6 29.4 L43 32 L34.6 34.6 L32 43 L29.4 34.6 L21 32 L29.4 29.4 Z"
        className="mark-star"
      />
      <circle cx="32" cy="32" r="2.4" className="mark-seal" />
    </svg>
  );
}
