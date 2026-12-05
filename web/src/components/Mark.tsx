export function Mark({ size = 28 }: { size?: number }) {
  return (
    <svg className="mark" width={size} height={size} viewBox="0 0 64 64" aria-hidden="true">
      <circle cx="32" cy="32" r="29" className="mark-orbit" />
      <path d="M8 40 C 20 18, 44 10, 58 14 C 46 18, 38 24, 34 32" className="mark-wing" />
      <circle cx="32" cy="32" r="15" className="mark-orb" />
      <circle cx="32" cy="32" r="3.6" className="mark-seal" />
    </svg>
  );
}
