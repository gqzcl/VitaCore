import { useEffect, useRef } from 'react'

const tau = 2 * Math.PI
function randomSequence() {
  let seed = 71283
  return () => (seed = (seed * 16807) % 2147483647) / 2147483647
}

// Paint the arms once in their orbital plane. Only the projection and nearby
// stars change every frame, so a dense galaxy doesn't need a particle loop.
function spiral() {
  const layer = document.createElement('canvas')
  layer.width = layer.height = 1400
  const c = layer.getContext('2d')!
  const rand = randomSequence()
  const noise = () => rand() + rand() + rand() - 1.5
  c.translate(700, 700)
  c.globalCompositeOperation = 'lighter'
  function bloom(size: number, tint: string) {
    const glow = c.createRadialGradient(0, 0, 0, 0, 0, size)
    glow.addColorStop(0, tint)
    glow.addColorStop(1, 'transparent')
    c.fillStyle = glow
    c.fillRect(-size, -size, size * 2, size * 2)
  }
  bloom(650, '#552aa6')
  for (let i = 0; i < 46000; i++) {
    const distance = rand() ** 1.35
    const r = distance * 606
    const arm = i % 3
    const a = (arm * tau) / 3 + distance * 5.15 + noise() * (0.18 + 0.44 * distance)
    const x = r * Math.cos(a) + noise() * 34
    const y = r * Math.sin(a) + noise() * 34
    const dust = i < 8000
    const size = dust ? rand() * 22 + 4 : rand() ** 6 * 2.3 + 0.6
    c.globalAlpha = (1 - distance ** 3) * (dust ? 0.016 : 0.35 + rand() * 0.6)
    c.fillStyle = rand() < 0.2 ? '#ffccb2' : arm === 1 ? '#6dbeff' : arm === 2 ? '#bb82ff' : '#a69fff'
    c.beginPath()
    c.arc(x, y, size, 0, tau)
    c.fill()
  }
  c.globalAlpha = 1
  bloom(185, '#ec80c7')
  bloom(90, '#ffbc8a')
  return layer
}
export default function Galaxy({
  expanded = false,
  paused = false,
}: {
  expanded?: boolean
  paused?: boolean
}) {
  const ref = useRef<HTMLCanvasElement>(null)
  const play = useRef<((stop: boolean) => void) | null>(null)
  useEffect(() => {
    const canvas = ref.current!
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    const host = canvas.parentElement!
    let stopped = false
    play.current = (stop) => {
      stopped = stop
      sync()
    }
    const motion = matchMedia('(prefers-reduced-motion: reduce)')
    const rand = randomSequence()
    const disc = spiral()
    const stars = Array.from({ length: 600 }, () => ({
      x: rand(),
      y: rand(),
      depth: rand() ** 4,
      phase: rand() * tau,
    }))
    let w = 0,
      h = 0,
      frame = 0,
      visible = false,
      prev = 0,
      t = 0
    let dx = 0,
      dy = 0,
      px = 0,
      py = 0
    function draw(c: CanvasRenderingContext2D) {
      const radius = Math.min(Math.max(w * 0.36, 240), h * 1.75)
      const cx = w * (expanded ? 0.37 : w < 620 ? 0.83 : 0.71) + px * 7,
        cy = h * (expanded ? 0.5 : 0.51) + py * 5
      c.clearRect(0, 0, w, h)
      c.save()
      c.translate(cx, cy)
      c.rotate(-0.26)
      c.scale(1, 0.39)
      c.rotate(t * 0.052 - 0.8)
      c.globalAlpha = expanded ? 0.29 : 0.87
      c.drawImage(disc, -radius, -radius, 2 * radius, 2 * radius)
      c.restore()
      c.save()
      c.globalCompositeOperation = 'lighter'
      const halo = c.createRadialGradient(cx, cy, 0, cx, cy, radius * 0.29)
      halo.addColorStop(0, '#fff9d2')
      halo.addColorStop(0.12, '#ffb9ad99')
      halo.addColorStop(0.46, '#9764e930')
      halo.addColorStop(1, '#532fed00')
      c.globalAlpha = expanded ? 0.08 : 0.63
      c.fillStyle = halo
      c.fillRect(0, 0, w, h)
      c.fillStyle = '#e0efff'
      for (const s of stars) {
        const x = s.x * w + px * s.depth * 15 + Math.cos(t * 0.18 + s.phase) * s.depth * 6
        const y = s.y * h + py * s.depth * 12 + Math.sin(t * 0.18 + s.phase) * s.depth * 6
        const pulse = 0.66 + 0.34 * Math.sin(t * (0.7 + s.depth) + s.phase)
        c.globalAlpha = pulse * (0.45 + 0.55 * s.depth)
        const size = 0.65 + s.depth * 1.75
        c.fillRect(x - size / 2, y - size / 2, size, size)
        if (s.depth > 0.94) {
          c.globalAlpha = pulse * 0.7
          c.fillRect(x - 5 * pulse, y - 0.4, 10 * pulse, 0.8)
          c.fillRect(x - 0.4, y - 7 * pulse, 0.8, 14 * pulse)
        }
      }
      const streak = (t + 2) % 9
      if (streak < 1.2) {
        const x = w * (0.94 - 0.47 * streak),
          y = h * (0.02 + 0.65 * streak)
        const tail = c.createLinearGradient(x, y, x + 108, y - 42)
        tail.addColorStop(0, '#fffffc')
        tail.addColorStop(1, '#97cbff00')
        c.globalAlpha = Math.sin((streak / 1.2) * Math.PI)
        c.strokeStyle = tail
        c.beginPath()
        c.moveTo(x, y)
        c.lineTo(x + 108, y - 42)
        c.stroke()
      }
      c.restore()
    }
    function tick(now: number) {
      if (now - prev >= 33) {
        t += Math.min(60, now - prev) / 1000
        prev = now
        px += (dx - px) * 0.08
        py += (dy - py) * 0.08
        draw(ctx!)
      }
      frame = requestAnimationFrame(tick)
    }
    function sync() {
      cancelAnimationFrame(frame)
      if (!visible || document.hidden) return
      draw(ctx!)
      if (!motion.matches && !stopped) frame = requestAnimationFrame(tick)
    }
    const resize = new ResizeObserver(() => {
      const ratio = Math.min(devicePixelRatio, 2)
      w = canvas.clientWidth
      h = canvas.clientHeight
      canvas.width = Math.round(w * ratio)
      canvas.height = Math.round(h * ratio)
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0)
      sync()
    })
    const view = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      sync()
    })
    resize.observe(host)
    view.observe(host)
    function point(e: PointerEvent) {
      const rect = host.getBoundingClientRect()
      dx = ((e.clientX - rect.left) / rect.width) * 2 - 1
      dy = ((e.clientY - rect.top) / rect.height) * 2 - 1
    }
    function reset() {
      dx = dy = 0
    }
    host.addEventListener('pointermove', point)
    host.addEventListener('pointerleave', reset)
    document.addEventListener('visibilitychange', sync)
    motion.addEventListener('change', sync)
    return () => {
      play.current = null
      resize.disconnect()
      view.disconnect()
      cancelAnimationFrame(frame)
      host.removeEventListener('pointermove', point)
      host.removeEventListener('pointerleave', reset)
      document.removeEventListener('visibilitychange', sync)
      motion.removeEventListener('change', sync)
    }
  }, [expanded])
  useEffect(() => {
    play.current?.(paused)
  }, [paused, expanded])
  return <canvas ref={ref} className="galaxy" aria-hidden="true" />
}
