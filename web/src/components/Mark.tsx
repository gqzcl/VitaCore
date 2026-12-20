export function Mark({ size = 30 }: { size?: number }) {
  return (
    <svg className="mark" width={size} height={size} viewBox="0 0 64 64" aria-hidden="true">
      {/* 顶部星轨虚弧 */}
      <path d="M12.5 14 A 24.5 24.5 0 0 1 51.5 14" className="mark-halo" />
      {/* 内层孔雀青蓝翎羽 */}
      <path d="M29.4 42.5 C20.2 35.0, 15.8 22.8, 17.2 11.4 C23.8 17.6, 28.0 27.2, 30.2 38.2 Z" className="mark-plume" />
      <path d="M34.6 42.5 C43.8 35.0, 48.2 22.8, 46.8 11.4 C40.2 17.6, 36.0 27.2, 33.8 38.2 Z" className="mark-plume" />
      <circle cx="20.6" cy="19.6" r="1.45" className="mark-gold" />
      <circle cx="43.4" cy="19.6" r="1.45" className="mark-gold" />
      {/* 外层纯白 / 深海蓝羽翼，天然折出 V 字 */}
      <path d="M28.2 46.4 C15.2 41.2, 7.6 29.8, 6.4 16.4 C15.4 19.6, 23.0 27.8, 28.2 39.2 Z" className="mark-wing" />
      <path d="M35.8 46.4 C48.8 41.2, 56.4 29.8, 57.6 16.4 C48.6 19.6, 41.0 27.8, 35.8 39.2 Z" className="mark-wing" />
      <path d="M27.8 44.2 C18.2 37.8, 12.2 28.5, 9.6 20.5" className="mark-spine" />
      <path d="M36.2 44.2 C45.8 37.8, 51.8 28.5, 54.4 20.5" className="mark-spine" />
      {/* 底部鎏金菱扣 */}
      <path d="M32 39.2 L38.2 47.0 L32 54.8 L25.8 47.0 Z" className="mark-clasp" />
      <path d="M32 42.4 L35.2 47.0 L32 51.6 L28.8 47.0 Z" className="mark-clasp-inner" />
      <circle cx="32" cy="47.0" r="1.5" className="mark-gold" />
      {/* 悬浮晨星核心 */}
      <path d="M32 9.4 L34.6 18.0 L43.2 20.6 L34.6 23.2 L32 31.8 L29.4 23.2 L20.8 20.6 L29.4 18.0 Z" className="mark-star" />
      <circle cx="32" cy="20.6" r="2.0" className="mark-gold" />
    </svg>
  );
}
