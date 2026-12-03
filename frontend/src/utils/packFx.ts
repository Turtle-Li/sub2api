import type { CardRarity } from '@/types/rewards'

// ==================== Web Audio Procedural Pack & "出金" Sound Engine ====================

let sharedAudioCtx: AudioContext | null = null

function getAudioContext(): AudioContext | null {
  if (typeof window === 'undefined') return null
  const Ctor = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  if (!Ctor) return null
  if (!sharedAudioCtx) {
    try {
      sharedAudioCtx = new Ctor()
    } catch {
      return null
    }
  }
  if (sharedAudioCtx.state === 'suspended') {
    void sharedAudioCtx.resume().catch(() => {})
  }
  return sharedAudioCtx
}

function playTone(
  ctx: AudioContext,
  freq: number,
  startAt: number,
  duration: number,
  gainPeak: number,
  type: OscillatorType = 'triangle',
  endFreq?: number,
) {
  const osc = ctx.createOscillator()
  const gain = ctx.createGain()
  osc.type = type
  osc.frequency.setValueAtTime(freq, startAt)
  if (endFreq !== undefined) {
    osc.frequency.exponentialRampToValueAtTime(Math.max(20, endFreq), startAt + duration)
  }
  gain.gain.setValueAtTime(0.0001, startAt)
  gain.gain.linearRampToValueAtTime(gainPeak, startAt + Math.min(0.025, duration * 0.2))
  gain.gain.exponentialRampToValueAtTime(0.0001, startAt + duration)
  osc.connect(gain)
  gain.connect(ctx.destination)
  osc.start(startAt)
  osc.stop(startAt + duration + 0.02)
}

function playFilteredNoise(
  ctx: AudioContext,
  startAt: number,
  duration: number,
  startFreq: number,
  endFreq: number,
  gainPeak: number,
) {
  const sampleCount = Math.max(1, Math.floor(ctx.sampleRate * duration))
  const buffer = ctx.createBuffer(1, sampleCount, ctx.sampleRate)
  const channel = buffer.getChannelData(0)
  for (let i = 0; i < sampleCount; i += 1) {
    channel[i] = Math.random() * 2 - 1
  }
  const src = ctx.createBufferSource()
  src.buffer = buffer
  const filter = ctx.createBiquadFilter()
  filter.type = 'bandpass'
  filter.Q.setValueAtTime(1.8, startAt)
  filter.frequency.setValueAtTime(startFreq, startAt)
  filter.frequency.exponentialRampToValueAtTime(Math.max(120, endFreq), startAt + duration)

  const gain = ctx.createGain()
  gain.gain.setValueAtTime(0.0001, startAt)
  gain.gain.linearRampToValueAtTime(gainPeak, startAt + 0.03)
  gain.gain.exponentialRampToValueAtTime(0.0001, startAt + duration)

  src.connect(filter)
  filter.connect(gain)
  gain.connect(ctx.destination)
  src.start(startAt)
  src.stop(startAt + duration + 0.02)
}

export function playPackTearSfx(rarity: CardRarity, muted: boolean): void {
  if (muted) return
  const ctx = getAudioContext()
  if (!ctx) return
  const now = ctx.currentTime

  // 1. Crisp metallic foil tear rip
  playFilteredNoise(ctx, now, 0.24, 1400, 5200, 0.14)
  // 2. Energy build-up whoosh into impact
  playTone(ctx, 220, now, 0.2, 0.06, 'sine', rarity === 'mythic' ? 740 : rarity === 'legendary' ? 620 : 440)

  // 3. Burst impact at the slash apex (t + 0.19s)
  const hit = now + 0.19
  if (rarity === 'mythic') {
    playTone(ctx, 148, hit, 0.56, 0.24, 'sine', 34)
    playTone(ctx, 74, hit, 0.48, 0.16, 'triangle', 32)
    ;[587.33, 739.99, 880, 1108.73, 1318.51, 1760].forEach((f, idx) => {
      playTone(ctx, f, hit + idx * 0.048, 0.62, 0.075, 'triangle')
    })
  } else if (rarity === 'legendary') {
    playTone(ctx, 128, hit, 0.42, 0.22, 'sine', 38)
    playTone(ctx, 64, hit, 0.34, 0.14, 'triangle', 36)
    ;[523.25, 659.25, 783.99, 987.77, 1174.66].forEach((f, idx) => {
      playTone(ctx, f, hit + idx * 0.045, 0.52, 0.075, 'triangle')
    })
  } else if (rarity === 'epic') {
    playTone(ctx, 110, hit, 0.28, 0.14, 'sine', 48)
    ;[440, 554.37, 659.25, 880].forEach((f, idx) => {
      playTone(ctx, f, hit + idx * 0.04, 0.36, 0.055, 'triangle')
    })
  } else {
    playTone(ctx, 392, hit, 0.22, 0.055, 'triangle', 587.33)
  }
}

export function playCardRevealSfx(rarity: CardRarity, muted: boolean): void {
  if (muted) return
  const ctx = getAudioContext()
  if (!ctx) return
  const now = ctx.currentTime

  // Snappy card flip flick
  playFilteredNoise(ctx, now, 0.09, 1800, 3800, 0.07)

  if (rarity === 'mythic') {
    // Thunderous Mythic bass drop + shimmering prismatic celestial arpeggio
    playTone(ctx, 160, now + 0.03, 0.62, 0.26, 'sine', 34)
    playTone(ctx, 80, now + 0.03, 0.5, 0.16, 'triangle', 32)
    ;[587.33, 739.99, 880, 1108.73, 1318.51, 1760, 2349.32].forEach((f, idx) => {
      playTone(ctx, f, now + 0.04 + idx * 0.052, 0.72, 0.08, idx % 2 === 0 ? 'triangle' : 'sine')
    })
  } else if (rarity === 'legendary') {
    // Classic "出金!" resonant heavy sub hit + warm golden fanfare chime
    playTone(ctx, 136, now + 0.03, 0.46, 0.24, 'sine', 38)
    playTone(ctx, 68, now + 0.03, 0.36, 0.14, 'triangle', 36)
    ;[523.25, 659.25, 783.99, 1046.5, 1318.51].forEach((f, idx) => {
      playTone(ctx, f, now + 0.04 + idx * 0.048, 0.58, 0.08, 'triangle')
    })
  } else if (rarity === 'epic') {
    playTone(ctx, 118, now + 0.02, 0.28, 0.14, 'sine', 52)
    ;[440, 554.37, 659.25, 880].forEach((f, idx) => {
      playTone(ctx, f, now + 0.03 + idx * 0.042, 0.36, 0.06, 'triangle')
    })
  } else if (rarity === 'rare') {
    playTone(ctx, 523.25, now + 0.02, 0.18, 0.05, 'triangle')
    playTone(ctx, 659.25, now + 0.07, 0.22, 0.055, 'sine')
  } else {
    playTone(ctx, 440, now + 0.02, 0.14, 0.04, 'sine', 520)
  }
}

// ==================== High-FPS Canvas 2D Physics Particle & Shockwave Engine ====================

interface SparkParticle {
  kind: 'spark' | 'foil' | 'ember'
  x: number
  y: number
  vx: number
  vy: number
  drag: number
  gravity: number
  size: number
  color: string
  alpha: number
  life: number
  maxLife: number
  rot: number
  vRot: number
}

interface ShockRing {
  x: number
  y: number
  radius: number
  maxRadius: number
  color: string
  lineWidth: number
  life: number
  maxLife: number
}

interface SlashLine {
  x: number
  y: number
  width: number
  color: string
  life: number
  maxLife: number
}

const PALETTES: Record<CardRarity, string[]> = {
  common: ['#e2e8f0', '#cbd5e1', '#94a3b8'],
  rare: ['#7dd3fc', '#38bdf8', '#e0f2fe', '#60a5fa'],
  epic: ['#e879f9', '#c084fc', '#a855f7', '#f5d0fe'],
  legendary: ['#fef08a', '#fbbf24', '#f59e0b', '#fffbeb', '#fb923c'],
  mythic: ['#67e8f9', '#f0abfc', '#fde047', '#ffffff', '#38bdf8', '#fb7185'],
}

export interface PackFxEngine {
  burst: (x: number, y: number, rarity: CardRarity, mode: 'tear' | 'flip') => void
  slam: (x: number, y: number, kind?: 'pack' | 'card', rarity?: CardRarity) => void
  seamSpray: (x: number, y: number, spreadW: number, rarity: CardRarity, intensity?: number) => void
  clear: () => void
  destroy: () => void
}

export function createPackFxEngine(canvas: HTMLCanvasElement): PackFxEngine {
  const ctx = canvas.getContext('2d')
  const particles: SparkParticle[] = []
  const rings: ShockRing[] = []
  const slashes: SlashLine[] = []
  let rafId = 0
  let lastTs = 0
  let destroyed = false

  function syncSize() {
    const parent = canvas.parentElement
    if (!parent) return { w: 0, h: 0 }
    const rect = parent.getBoundingClientRect()
    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    const targetW = Math.max(1, Math.round(rect.width * dpr))
    const targetH = Math.max(1, Math.round(rect.height * dpr))
    if (canvas.width !== targetW || canvas.height !== targetH) {
      canvas.width = targetW
      canvas.height = targetH
    }
    ctx?.setTransform(dpr, 0, 0, dpr, 0, 0)
    return { w: rect.width, h: rect.height }
  }

  function step(ts: number) {
    if (destroyed || !ctx) return
    const dt = lastTs ? Math.min(0.05, (ts - lastTs) / 1000) : 0.016
    lastTs = ts

    const { w, h } = syncSize()
    ctx.clearRect(0, 0, w, h)
    ctx.save()
    ctx.globalCompositeOperation = 'lighter'

    // 1. Slash flash lines
    for (let i = slashes.length - 1; i >= 0; i -= 1) {
      const s = slashes[i]
      s.life += dt
      if (s.life >= s.maxLife) {
        slashes.splice(i, 1)
        continue
      }
      const t = s.life / s.maxLife
      const alpha = Math.sin(Math.min(1, t * 2.2) * Math.PI * 0.5) * (1 - t)
      const len = s.width * (0.4 + Math.min(1, t * 3.5) * 0.85)
      ctx.save()
      ctx.translate(s.x, s.y)
      ctx.rotate(-0.14)
      const grad = ctx.createLinearGradient(-len / 2, 0, len / 2, 0)
      grad.addColorStop(0, 'rgba(255,255,255,0)')
      grad.addColorStop(0.5, s.color)
      grad.addColorStop(1, 'rgba(255,255,255,0)')
      ctx.globalAlpha = Math.max(0, alpha)
      ctx.fillStyle = grad
      ctx.fillRect(-len / 2, -6 * (1 - t * 0.6), len, 12 * (1 - t * 0.6))
      ctx.fillStyle = '#ffffff'
      ctx.fillRect(-len * 0.42, -2, len * 0.84, 4)
      ctx.restore()
    }

    // 2. Expanding shockwave rings
    for (let i = rings.length - 1; i >= 0; i -= 1) {
      const r = rings[i]
      r.life += dt
      if (r.life <= 0) continue
      if (r.life >= r.maxLife) {
        rings.splice(i, 1)
        continue
      }
      const t = Math.min(1, r.life / r.maxLife)
      const ease = 1 - Math.pow(1 - t, 3)
      r.radius = Math.max(0.5, r.maxRadius * ease)
      ctx.save()
      ctx.beginPath()
      ctx.arc(r.x, r.y, r.radius, 0, Math.PI * 2)
      ctx.strokeStyle = r.color
      ctx.globalAlpha = (1 - t) * 0.92
      ctx.lineWidth = Math.max(1, r.lineWidth * (1 - t * 0.78))
      ctx.stroke()
      ctx.restore()
    }

    // 3. Kinetic sparks, tumbling gold foil & floating embers
    for (let i = particles.length - 1; i >= 0; i -= 1) {
      const p = particles[i]
      p.life += dt
      if (p.life >= p.maxLife) {
        particles.splice(i, 1)
        continue
      }
      const dragPow = Math.pow(p.drag, dt * 60)
      p.vx *= dragPow
      p.vy = p.vy * dragPow + p.gravity * dt
      p.x += p.vx * dt
      p.y += p.vy * dt
      p.rot += p.vRot * dt

      const t = p.life / p.maxLife
      const fade = t < 0.12 ? t / 0.12 : 1 - (t - 0.12) / 0.88
      ctx.save()
      ctx.globalAlpha = Math.max(0, Math.min(1, fade * p.alpha))
      ctx.fillStyle = p.color

      if (p.kind === 'spark') {
        const speed = Math.hypot(p.vx, p.vy)
        const angle = Math.atan2(p.vy, p.vx)
        const streakLen = Math.min(34, Math.max(p.size * 1.8, speed * 0.042))
        ctx.translate(p.x, p.y)
        ctx.rotate(angle)
        ctx.beginPath()
        ctx.ellipse(0, 0, streakLen, p.size * 0.45, 0, 0, Math.PI * 2)
        ctx.fill()
      } else if (p.kind === 'foil') {
        ctx.translate(p.x, p.y)
        ctx.rotate(p.rot)
        const flutter = Math.max(0.22, Math.abs(Math.cos(p.life * 9 + p.rot)))
        ctx.fillRect(-p.size, -p.size * 0.55 * flutter, p.size * 2, p.size * 1.1 * flutter)
      } else {
        // Twinkling 4-point star ember
        const pulse = 0.65 + 0.35 * Math.sin(p.life * 14 + p.rot)
        const r = p.size * pulse
        ctx.translate(p.x, p.y)
        ctx.beginPath()
        ctx.moveTo(0, -r * 1.8)
        ctx.quadraticCurveTo(0, 0, r * 1.8, 0)
        ctx.quadraticCurveTo(0, 0, 0, r * 1.8)
        ctx.quadraticCurveTo(0, 0, -r * 1.8, 0)
        ctx.quadraticCurveTo(0, 0, 0, -r * 1.8)
        ctx.fill()
      }
      ctx.restore()
    }

    ctx.restore()

    if (particles.length > 0 || rings.length > 0 || slashes.length > 0) {
      rafId = window.requestAnimationFrame(step)
    } else {
      rafId = 0
      lastTs = 0
    }
  }

  function ensureRunning() {
    if (!rafId && !destroyed && typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
      lastTs = 0
      rafId = window.requestAnimationFrame(step)
    }
  }

  function burst(x: number, y: number, rarity: CardRarity, mode: 'tear' | 'flip') {
    if (destroyed || !ctx) return
    const { w, h } = syncSize()
    const cx = Number.isFinite(x) ? x : w / 2
    const cy = Number.isFinite(y) ? y : h / 2
    const colors = PALETTES[rarity]
    const isMythic = rarity === 'mythic'
    const isGold = rarity === 'legendary'
    const isEpic = rarity === 'epic'

    // Slash line on pack tear or Mythic/Gold reveal
    if (mode === 'tear' || isMythic || isGold) {
      slashes.push({
        x: cx,
        y: cy,
        width: mode === 'tear' ? Math.max(w * 0.85, 520) : isMythic ? 460 : 340,
        color: isMythic ? '#f0abfc' : isGold ? '#fbbf24' : isEpic ? '#c084fc' : '#7dd3fc',
        life: 0,
        maxLife: 0.38,
      })
    }

    // Concentric Shockwave Rings
    const ringMax = mode === 'tear'
      ? (isMythic ? 360 : isGold ? 310 : isEpic ? 240 : 180)
      : (isMythic ? 240 : isGold ? 200 : isEpic ? 150 : 105)
    rings.push({
      x: cx,
      y: cy,
      radius: 10,
      maxRadius: ringMax,
      color: colors[0],
      lineWidth: isMythic || isGold ? 6 : 3.5,
      life: 0,
      maxLife: isMythic ? 0.62 : isGold ? 0.54 : 0.42,
    })
    if (isMythic || isGold) {
      rings.push({
        x: cx,
        y: cy,
        radius: 6,
        maxRadius: ringMax * 0.72,
        color: isMythic ? '#67e8f9' : '#fffbeb',
        lineWidth: 3.5,
        life: -0.06,
        maxLife: 0.56,
      })
    }

    // Kinetic velocity sparks
    const sparkCount = mode === 'tear'
      ? (isMythic ? 95 : isGold ? 76 : isEpic ? 48 : 28)
      : (isMythic ? 72 : isGold ? 56 : isEpic ? 32 : 16)
    for (let i = 0; i < sparkCount; i += 1) {
      const angle = Math.random() * Math.PI * 2
      const baseSpeed = mode === 'tear' ? 260 : 180
      const speed = baseSpeed + Math.random() * (isMythic ? 540 : isGold ? 460 : 280)
      particles.push({
        kind: 'spark',
        x: cx + (Math.random() - 0.5) * 18,
        y: cy + (Math.random() - 0.5) * 18,
        vx: Math.cos(angle) * speed,
        vy: Math.sin(angle) * speed - (mode === 'flip' ? 90 : 40),
        drag: 0.92,
        gravity: 340,
        size: 2.2 + Math.random() * (isMythic || isGold ? 3.2 : 2.1),
        color: colors[i % colors.length],
        alpha: 0.98,
        life: 0,
        maxLife: 0.48 + Math.random() * 0.46,
        rot: 0,
        vRot: 0,
      })
    }

    // Golden / Prismatic Foil Confetti & Twinkling Embers for SSR / MYTHIC / Epic
    const foilCount = isMythic ? 52 : isGold ? 38 : isEpic ? 14 : 0
    for (let i = 0; i < foilCount; i += 1) {
      const spreadX = (Math.random() - 0.5) * (mode === 'tear' ? 560 : 380)
      const liftY = -(180 + Math.random() * (isMythic ? 340 : 270))
      particles.push({
        kind: i % 3 === 0 ? 'ember' : 'foil',
        x: cx + (Math.random() - 0.5) * 60,
        y: cy + (Math.random() - 0.5) * 30,
        vx: spreadX,
        vy: liftY,
        drag: 0.965,
        gravity: i % 3 === 0 ? 110 : 260,
        size: 3 + Math.random() * 3.6,
        color: colors[i % colors.length],
        alpha: 0.95,
        life: 0,
        maxLife: 1.2 + Math.random() * 1.15,
        rot: Math.random() * Math.PI * 2,
        vRot: (Math.random() - 0.5) * 10,
      })
    }

    ensureRunning()
  }

  // Heavy physical slam impact (new pack slamming onto center table, or fast-mode card slamming into slot)
  function slam(x: number, y: number, kind: 'pack' | 'card' = 'pack', rarity?: CardRarity) {
    if (destroyed || !ctx) return
    const { w, h } = syncSize()
    const cx = Number.isFinite(x) ? x : w / 2
    const cy = Number.isFinite(y) ? y : h / 2
    const isPack = kind === 'pack'
    const colors = rarity ? PALETTES[rarity] : ['#f8fafc', '#cbd5e1', '#fde68a', '#94a3b8']

    // Heavy ground shockwave ring
    rings.push({
      x: cx,
      y: cy,
      radius: 12,
      maxRadius: isPack ? 260 : rarity === 'mythic' ? 210 : rarity === 'legendary' ? 175 : 115,
      color: isPack ? 'rgba(226, 232, 240, 0.85)' : colors[0],
      lineWidth: isPack ? 5.5 : rarity === 'mythic' || rarity === 'legendary' ? 5 : 3,
      life: 0,
      maxLife: isPack ? 0.44 : 0.36,
    })
    if (isPack || rarity === 'legendary' || rarity === 'mythic') {
      rings.push({
        x: cx,
        y: cy,
        radius: 8,
        maxRadius: isPack ? 175 : 140,
        color: isPack ? '#fbbf24' : '#ffffff',
        lineWidth: 2.8,
        life: -0.05,
        maxLife: 0.38,
      })
    }

    // Horizontal dust & metallic debris blast outward from landing contact
    const debrisCount = isPack ? 42 : rarity === 'mythic' ? 38 : rarity === 'legendary' ? 28 : 14
    for (let i = 0; i < debrisCount; i += 1) {
      const side = i % 2 === 0 ? 1 : -1
      const angle = isPack
        ? Math.random() * Math.PI * 2
        : (side > 0 ? 0 : Math.PI) + (Math.random() - 0.5) * 1.15
      const speed = (isPack ? 190 : 140) + Math.random() * (isPack ? 380 : 280)
      particles.push({
        kind: 'spark',
        x: cx + (Math.random() - 0.5) * (isPack ? 120 : 60),
        y: cy + (Math.random() - 0.5) * (isPack ? 80 : 40),
        vx: Math.cos(angle) * speed,
        vy: Math.sin(angle) * speed * (isPack ? 0.72 : 0.85) - (isPack ? 30 : 50),
        drag: 0.89,
        gravity: 380,
        size: (isPack ? 2.4 : 2) + Math.random() * 2.4,
        color: colors[i % colors.length],
        alpha: 0.92,
        life: 0,
        maxLife: 0.34 + Math.random() * 0.28,
        rot: 0,
        vRot: 0,
      })
    }

    ensureRunning()
  }

  // Pressurized light sparks spraying out of the scissor cut seam during cut & camera-surge anticipation
  function seamSpray(x: number, y: number, spreadW: number, rarity: CardRarity, intensity = 1) {
    if (destroyed || !ctx) return
    const { w, h } = syncSize()
    const cx = Number.isFinite(x) ? x : w / 2
    const cy = Number.isFinite(y) ? y : h / 2
    const colors = PALETTES[rarity]
    const count = Math.max(6, Math.round(14 * intensity))
    for (let i = 0; i < count; i += 1) {
      const offsetX = (Math.random() - 0.5) * spreadW
      const angle = -Math.PI * 0.5 + (Math.random() - 0.5) * 2.3
      const speed = (140 + Math.random() * 340) * Math.max(0.7, intensity)
      particles.push({
        kind: i % 4 === 0 ? 'ember' : 'spark',
        x: cx + offsetX,
        y: cy + (Math.random() - 0.5) * 10,
        vx: Math.cos(angle) * speed + offsetX * 1.4,
        vy: Math.sin(angle) * speed,
        drag: 0.91,
        gravity: 220,
        size: 1.8 + Math.random() * (rarity === 'mythic' || rarity === 'legendary' ? 3 : 2.1),
        color: colors[i % colors.length],
        alpha: 0.96,
        life: 0,
        maxLife: 0.32 + Math.random() * 0.34,
        rot: Math.random() * Math.PI * 2,
        vRot: (Math.random() - 0.5) * 8,
      })
    }
    ensureRunning()
  }

  function clear() {
    particles.length = 0
    rings.length = 0
    slashes.length = 0
    if (ctx) {
      ctx.clearRect(0, 0, canvas.width, canvas.height)
    }
  }

  function destroy() {
    destroyed = true
    if (rafId) {
      window.cancelAnimationFrame(rafId)
      rafId = 0
    }
    clear()
  }

  return { burst, slam, seamSpray, clear, destroy }
}
