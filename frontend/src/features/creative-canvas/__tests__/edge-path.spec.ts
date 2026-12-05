import { describe, expect, it } from 'vitest'
import { Position } from '@xyflow/vue'
import { buildCanvasEdgeGeometry, type CanvasEdgeObstacle } from '../edgePath'

function extractPathPoints(path: string): Array<{ x: number; y: number }> {
  const nums = path.match(/-?\d+(?:\.\d+)?/g)?.map(Number) ?? []
  const points: Array<{ x: number; y: number }> = []
  for (let i = 0; i + 1 < nums.length; i += 2) {
    points.push({ x: nums[i], y: nums[i + 1] })
  }
  return points
}

/**
 * Parses an M/L/Q SVG path and densely samples every straight segment and quadratic Bezier curve
 * to assert that no rendered point enters any card's interior.
 */
function sampleSvgPath(path: string, stepsPerSegment = 64): Array<{ x: number; y: number }> {
  const tokens = path.match(/[MLQ]|-?\d+(?:\.\d+)?/g) ?? []
  const samples: Array<{ x: number; y: number }> = []
  let i = 0
  let cx = 0
  let cy = 0
  while (i < tokens.length) {
    const cmd = tokens[i++]
    if (cmd === 'M') {
      cx = Number(tokens[i++])
      cy = Number(tokens[i++])
      samples.push({ x: cx, y: cy })
    } else if (cmd === 'L') {
      const nx = Number(tokens[i++])
      const ny = Number(tokens[i++])
      for (let s = 1; s <= stepsPerSegment; s++) {
        const t = s / stepsPerSegment
        samples.push({ x: cx + (nx - cx) * t, y: cy + (ny - cy) * t })
      }
      cx = nx
      cy = ny
    } else if (cmd === 'Q') {
      const qx = Number(tokens[i++])
      const qy = Number(tokens[i++])
      const nx = Number(tokens[i++])
      const ny = Number(tokens[i++])
      for (let s = 1; s <= stepsPerSegment; s++) {
        const t = s / stepsPerSegment
        const mt = 1 - t
        samples.push({
          x: mt * mt * cx + 2 * mt * t * qx + t * t * nx,
          y: mt * mt * cy + 2 * mt * t * qy + t * t * ny,
        })
      }
      cx = nx
      cy = ny
    }
  }
  return samples
}

interface Dyadic {
  readonly m: bigint
  readonly e: number
}

/** Exact IEEE-754 binary64 decoding into m * 2^e with zero rounding loss. */
function floatToDyadic(value: number): Dyadic {
  if (value === 0) return { m: 0n, e: 0 }
  const buf = new ArrayBuffer(8)
  new Float64Array(buf)[0] = value
  const bits = new BigUint64Array(buf)[0]
  const sign = (bits >> 63n) !== 0n ? -1n : 1n
  const expBits = Number((bits >> 52n) & 0x7ffn)
  const fracBits = bits & ((1n << 52n) - 1n)
  const mantissa = expBits === 0 ? fracBits : (1n << 52n) | fracBits
  const exp = expBits === 0 ? -1074 : expBits - 1075
  return { m: sign * mantissa, e: exp }
}

function scaleDyadicTo(d: Dyadic, minExp: number): bigint {
  return d.m << BigInt(d.e - minExp)
}

/** Exact quadratic algebraic number (p + s * sqrt(d)) / q with q > 0n, d >= 0n. */
interface AlgNum {
  readonly p: bigint
  readonly s: -1 | 0 | 1
  readonly d: bigint
  readonly q: bigint
}

const ALG_ZERO: AlgNum = { p: 0n, s: 0, d: 0n, q: 1n }
const ALG_ONE: AlgNum = { p: 1n, s: 0, d: 0n, q: 1n }

function bigSign(v: bigint): -1 | 0 | 1 {
  return v > 0n ? 1 : v < 0n ? -1 : 0
}

/** Exact sign of c + a * sqrt(d) for integers c, a and d >= 0n. */
function signOfLinSqrt(c: bigint, a: bigint, d: bigint): -1 | 0 | 1 {
  if (a === 0n || d === 0n) return bigSign(c)
  if (c === 0n) return bigSign(a)
  const sc = bigSign(c)
  const sa = bigSign(a)
  if (sc === sa) return sc
  const lhs = c * c
  const rhs = a * a * d
  if (lhs === rhs) return 0
  return lhs > rhs ? sc : sa
}

/** Exact comparison of two quadratic algebraic numbers using pure BigInt arithmetic. */
function cmpAlg(x: AlgNum, y: AlgNum): -1 | 0 | 1 {
  const k = x.p * y.q - y.p * x.q
  const a = BigInt(x.s) * y.q
  const b = BigInt(y.s) * x.q
  if (b === 0n || y.d === 0n) return signOfLinSqrt(k, a, x.d)
  if (a === 0n || x.d === 0n) return signOfLinSqrt(k, -b, y.d)
  const sLeft = signOfLinSqrt(k, a, x.d)
  const sRight = bigSign(b)
  if (sLeft !== sRight) return sLeft > sRight ? 1 : -1
  // Same non-zero sign: compare (k + a*sqrt(x.d))^2 vs b^2 * y.d
  const sqSign = signOfLinSqrt(k * k + a * a * x.d - b * b * y.d, 2n * k * a, x.d)
  return sLeft > 0 ? sqSign : ((-sqSign) as -1 | 0 | 1)
}

type AlgInterval = readonly [AlgNum, AlgNum]

function intersectIntervalSets(a: readonly AlgInterval[], b: readonly AlgInterval[]): AlgInterval[] {
  const out: AlgInterval[] = []
  for (const [a0, a1] of a) {
    for (const [b0, b1] of b) {
      const lo = cmpAlg(a0, b0) >= 0 ? a0 : b0
      const hi = cmpAlg(a1, b1) <= 0 ? a1 : b1
      if (cmpAlg(lo, hi) < 0) out.push([lo, hi])
    }
  }
  return out
}

/** Exact open solution set in (0, 1) of A * t^2 + B * t + C > 0 for exact BigInt coefficients. */
function solveQuadPositiveOnUnitOpen(A: bigint, B: bigint, C: bigint): AlgInterval[] {
  if (A === 0n) {
    if (B === 0n) return C > 0n ? [[ALG_ZERO, ALG_ONE]] : []
    const root: AlgNum = B > 0n ? { p: -C, s: 0, d: 0n, q: B } : { p: C, s: 0, d: 0n, q: -B }
    const raw: AlgInterval =
      B > 0n ? [cmpAlg(root, ALG_ZERO) > 0 ? root : ALG_ZERO, ALG_ONE] : [ALG_ZERO, cmpAlg(root, ALG_ONE) < 0 ? root : ALG_ONE]
    return cmpAlg(raw[0], raw[1]) < 0 ? [raw] : []
  }

  const D = B * B - 4n * A * C
  if (D < 0n) {
    return A > 0n ? [[ALG_ZERO, ALG_ONE]] : []
  }
  if (D === 0n) {
    if (A < 0n) return []
    const root: AlgNum = { p: -B, s: 0, d: 0n, q: 2n * A }
    if (cmpAlg(root, ALG_ZERO) <= 0 || cmpAlg(root, ALG_ONE) >= 0) {
      return [[ALG_ZERO, ALG_ONE]]
    }
    return [
      [ALG_ZERO, root],
      [root, ALG_ONE],
    ]
  }

  if (A > 0n) {
    const q = 2n * A
    const rLow: AlgNum = { p: -B, s: -1, d: D, q }
    const rHigh: AlgNum = { p: -B, s: 1, d: D, q }
    const out: AlgInterval[] = []
    const leftHi = cmpAlg(rLow, ALG_ONE) < 0 ? rLow : ALG_ONE
    if (cmpAlg(ALG_ZERO, leftHi) < 0) out.push([ALG_ZERO, leftHi])
    const rightLo = cmpAlg(rHigh, ALG_ZERO) > 0 ? rHigh : ALG_ZERO
    if (cmpAlg(rightLo, ALG_ONE) < 0) out.push([rightLo, ALG_ONE])
    return out
  }

  const q = -2n * A
  const rLow: AlgNum = { p: B, s: -1, d: D, q }
  const rHigh: AlgNum = { p: B, s: 1, d: D, q }
  const lo = cmpAlg(rLow, ALG_ZERO) > 0 ? rLow : ALG_ZERO
  const hi = cmpAlg(rHigh, ALG_ONE) < 0 ? rHigh : ALG_ONE
  return cmpAlg(lo, hi) < 0 ? [[lo, hi]] : []
}

function exactBezierHitsCard(
  x0: number,
  y0: number,
  x1: number,
  y1: number,
  x2: number,
  y2: number,
  card: CanvasEdgeObstacle,
  isLine: boolean,
): boolean {
  const ds = [x0, y0, x1, y1, x2, y2, card.left, card.right, card.top, card.bottom].map(floatToDyadic)
  const minExp = Math.min(...ds.map(d => d.e))
  const [X0, Y0, X1, Y1, X2, Y2, L, R, T, B] = ds.map(d => scaleDyadicTo(d, minExp))

  // Check exact endpoints t = 0 and t = 1 first
  if ((X0 > L && X0 < R && Y0 > T && Y0 < B) || (X2 > L && X2 < R && Y2 > T && Y2 < B)) {
    return true
  }

  const ax = isLine ? 0n : X0 - 2n * X1 + X2
  const bx = isLine ? X2 - X0 : 2n * (X1 - X0)
  const ay = isLine ? 0n : Y0 - 2n * Y1 + Y2
  const by = isLine ? Y2 - Y0 : 2n * (Y1 - Y0)

  let valid: AlgInterval[] = [[ALG_ZERO, ALG_ONE]]
  valid = intersectIntervalSets(valid, solveQuadPositiveOnUnitOpen(ax, bx, X0 - L))
  if (valid.length === 0) return false
  valid = intersectIntervalSets(valid, solveQuadPositiveOnUnitOpen(-ax, -bx, R - X0))
  if (valid.length === 0) return false
  valid = intersectIntervalSets(valid, solveQuadPositiveOnUnitOpen(ay, by, Y0 - T))
  if (valid.length === 0) return false
  valid = intersectIntervalSets(valid, solveQuadPositiveOnUnitOpen(-ay, -by, B - Y0))
  return valid.length > 0
}

/**
 * Exact symbolic BigInt collision check over the full real interval t in [0, 1] for an M/L/Q SVG path.
 * Decodes every IEEE-754 float into an exact dyadic rational and compares quadratic algebraic roots
 * with zero floating-point rounding error, making forward and reversed curves mathematically identical.
 */
function findCurveCardCollision(path: string, cards: readonly CanvasEdgeObstacle[]): string | null {
  const tokens = path.match(/[MLQ]|-?\d+(?:\.\d+)?(?:e[+-]?\d+)?/gi) ?? []
  let i = 0
  let cx = 0
  let cy = 0
  let segmentCount = 0

  while (i < tokens.length) {
    const cmd = tokens[i++]
    if (cmd === 'M') {
      cx = Number(tokens[i++])
      cy = Number(tokens[i++])
      for (const card of cards) {
        if (cx > card.left && cx < card.right && cy > card.top && cy < card.bottom) {
          return `start (${cx}, ${cy}) hit card [${card.left},${card.top},${card.right},${card.bottom}]`
        }
      }
    } else if (cmd === 'L') {
      const nx = Number(tokens[i++])
      const ny = Number(tokens[i++])
      segmentCount += 1
      for (const card of cards) {
        if (exactBezierHitsCard(cx, cy, cx, cy, nx, ny, card, true)) {
          return `line (${cx},${cy})->(${nx},${ny}) hit card [${card.left},${card.top},${card.right},${card.bottom}]`
        }
      }
      cx = nx
      cy = ny
    } else if (cmd === 'Q') {
      const qx = Number(tokens[i++])
      const qy = Number(tokens[i++])
      const nx = Number(tokens[i++])
      const ny = Number(tokens[i++])
      segmentCount += 1
      for (const card of cards) {
        if (exactBezierHitsCard(cx, cy, qx, qy, nx, ny, card, false)) {
          return `quadratic (${cx},${cy})->(${qx},${qy})->(${nx},${ny}) hit card [${card.left},${card.top},${card.right},${card.bottom}]`
        }
      }
      cx = nx
      cy = ny
    }
  }
  expect(segmentCount).toBeGreaterThan(0)
  return null
}

function expectCurveAvoidsAllCards(path: string, cards: readonly CanvasEdgeObstacle[]): void {
  const hit = findCurveCardCollision(path, cards)
  expect(hit, hit ?? undefined).toBeNull()
}

describe('buildCanvasEdgeGeometry', () => {
  it('uses smooth Bezier curve for forward left-to-right same-row connections', () => {
    const geom = buildCanvasEdgeGeometry({
      sourceX: 776,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 880,
      targetY: 286,
      targetPosition: Position.Left,
    })
    expect(geom.isWrapCorridor).toBe(false)
    expect(geom.path).toContain('C')
    expect(geom.labelY).toBeLessThan(286)
  })

  it('keeps note-less 2x2 wrap inside group bounds and clear of the right + quick-branch button', () => {
    // Note-less 2x2 storyboard:
    // Group left = 80 - 32 = 48.
    // Row 1 Shot 2 (x=480, w=296 -> right=776): right handle sits at cardRight + 12.5 = 788.5;
    //   '+' button circle occupies x in [788.5, 818.5], center (803.5, 286), radius 15.
    // Row 2 Shot 3 (x=80): left handle sits at cardLeft - 10 = 70 (or 67.5 on 1.5px border).
    for (const targetX of [70, 67.5]) {
      const sourceX = 788.5
      const sourceY = 286
      const geom = buildCanvasEdgeGeometry({
        sourceX,
        sourceY,
        sourcePosition: Position.Right,
        targetX,
        targetY: 794,
        targetPosition: Position.Left,
      })
      expect(geom.isWrapCorridor).toBe(true)
      expect(geom.path).toContain('Q ')
      expect(geom.labelY).toBe(540)

      const points = extractPathPoints(geom.path)
      const minX = Math.min(...points.map(p => p.x))
      const maxX = Math.max(...points.map(p => p.x))
      // Strictly inside the group's left boundary (x=48)
      expect(minX).toBeGreaterThan(48)
      // Never enters the '+' quick-branch button to the right of sourceX (x > sourceX)
      expect(maxX).toBeLessThanOrEqual(sourceX)
      // Every sampled point stays outside the '+' button circle centered at (sourceX + 15, sourceY)
      for (const pt of sampleSvgPath(geom.path, 48)) {
        expect(Math.hypot(pt.x - (sourceX + 15), pt.y - sourceY)).toBeGreaterThanOrEqual(15 - 1e-6)
      }
    }
  })

  it('routes multi-row wrap (row 1 -> row 3) through the clear inter-row corridor without slicing row 2 cards', () => {
    const geom = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 1302,
      targetPosition: Position.Left,
    })
    expect(geom.isWrapCorridor).toBe(true)
    expect(geom.labelY).toBe(540)
    expect(geom.labelY).toBeLessThan(588)
    expect(geom.labelY).toBeGreaterThan(492)
    expect(geom.path).not.toContain('NaN')
  })

  it('switches to an unobstructed corridor when a custom-placed obstacle blocks the primary row gap', () => {
    const obstacles: CanvasEdgeObstacle[] = [
      { left: 420, top: 460, right: 716, bottom: 872 },
    ]
    const geom = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 1302,
      targetPosition: Position.Left,
      obstacles,
    })
    expect(geom.isWrapCorridor).toBe(true)
    expect(geom.labelY).toBe(1048)
    expectCurveAvoidsAllCards(geom.path, obstacles)
  })

  it('finds narrow collision-free corridors in both directions when dragged row-2 cards encroach on standard gaps', () => {
    const sourceDown: CanvasEdgeObstacle = { left: 880, top: 80, right: 1176, bottom: 492 }
    const targetDown: CanvasEdgeObstacle = { left: 80, top: 1096, right: 376, bottom: 1508 }
    const downObstacles: CanvasEdgeObstacle[] = [
      { left: 80, top: 80, right: 376, bottom: 492 },
      { left: 480, top: 80, right: 776, bottom: 492 },
      { left: 80, top: 588, right: 376, bottom: 1000 },
      { left: 480, top: 588, right: 776, bottom: 1000 },
      { left: 900, top: 514, right: 1196, bottom: 926 },
      { left: 480, top: 1096, right: 776, bottom: 1508 },
      { left: 880, top: 1096, right: 1176, bottom: 1508 },
    ]
    const downward = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 1302,
      targetPosition: Position.Left,
      obstacles: downObstacles,
    })
    expect(downward.isWrapCorridor).toBe(true)
    expect(downward.labelY).toBeGreaterThanOrEqual(496)
    expect(downward.labelY).toBeLessThanOrEqual(510)
    expectCurveAvoidsAllCards(downward.path, [sourceDown, targetDown, ...downObstacles])

    const sourceUp: CanvasEdgeObstacle = { left: 880, top: 1096, right: 1176, bottom: 1508 }
    const targetUp: CanvasEdgeObstacle = { left: 80, top: 80, right: 376, bottom: 492 }
    const upwardObstacles: CanvasEdgeObstacle[] = [
      { left: 480, top: 80, right: 776, bottom: 492 },
      { left: 880, top: 80, right: 1176, bottom: 492 },
      { left: 80, top: 588, right: 376, bottom: 1000 },
      { left: 480, top: 588, right: 776, bottom: 1000 },
      { left: 900, top: 662, right: 1196, bottom: 1074 },
      { left: 80, top: 1096, right: 376, bottom: 1508 },
      { left: 480, top: 1096, right: 776, bottom: 1508 },
    ]
    const upward = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 1302,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 286,
      targetPosition: Position.Left,
      obstacles: upwardObstacles,
    })
    expect(upward.isWrapCorridor).toBe(true)
    expect(upward.labelY).toBeGreaterThanOrEqual(1078)
    expect(upward.labelY).toBeLessThanOrEqual(1092)
    expectCurveAvoidsAllCards(upward.path, [sourceUp, targetUp, ...upwardObstacles])
  })

  it('accounts for actual quadratic Bezier corners so tight-corner obstacles are never clipped', () => {
    // 5-card regression: source (880,80), target (80,1096), obstacles at (480,491), (892,514), (480,934).
    // Straight segments at Y=930 clear (892,514) whose right=1188 < outX=1188.5, but the 12px Q corner
    // at Y=930 clips (1187.42, 924.12) inside (892,514). Exact corner-aware routing picks ~933.8.
    const source: CanvasEdgeObstacle = { left: 880, top: 80, right: 1176, bottom: 492 }
    const target: CanvasEdgeObstacle = { left: 80, top: 1096, right: 376, bottom: 1508 }
    const obstacles: CanvasEdgeObstacle[] = [
      { left: 480, top: 491, right: 776, bottom: 903 },
      { left: 892, top: 514, right: 1188, bottom: 926 },
      { left: 480, top: 934, right: 776, bottom: 1346 },
    ]
    const geom = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 1302,
      targetPosition: Position.Left,
      obstacles,
    })
    expect(geom.isWrapCorridor).toBe(true)
    expect(geom.labelY).toBeGreaterThan(933.6)
    expect(geom.labelY).toBeLessThanOrEqual(934)
    expectCurveAvoidsAllCards(geom.path, [source, target, ...obstacles])

    // Sub-pixel gap extension: adding (1187.99, 926.04) narrows the valid corridor to ~0.00125px wide;
    // emitted SVG coordinates must match the checked coordinates without rounding drift into (892, 514).
    const tightObstacles: CanvasEdgeObstacle[] = [
      ...obstacles,
      { left: 1187.99, top: 926.04, right: 1483.99, bottom: 1338.04 },
    ]
    const tightGeom = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 1302,
      targetPosition: Position.Left,
      obstacles: tightObstacles,
    })
    expect(tightGeom.isWrapCorridor).toBe(true)
    expectCurveAvoidsAllCards(tightGeom.path, [source, target, ...tightObstacles])

    // Sub-micrometer (~3.85e-7px) valid corridor: unrounded IEEE-754 midpoint must be preserved
    // so emitted coordinates never round outside the valid [933.886873323, 933.886873708] band.
    const ultraTightObstacles: CanvasEdgeObstacle[] = [
      { left: 480, top: 491, right: 776, bottom: 903 },
      { left: 892.07, top: 514, right: 1188.07, bottom: 926 },
      { left: 480, top: 934, right: 776, bottom: 1346 },
      { left: 1186.1, top: 930.22, right: 1482.1, bottom: 1342.22 },
      { left: 100, top: 520, right: 396, bottom: 932 },
    ]
    const ultraTightGeom = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 1302,
      targetPosition: Position.Left,
      obstacles: ultraTightObstacles,
    })
    expect(ultraTightGeom.isWrapCorridor).toBe(true)
    expect(ultraTightGeom.labelY).toBeGreaterThan(933.8868733)
    expect(ultraTightGeom.labelY).toBeLessThan(933.8868738)
    expectCurveAvoidsAllCards(ultraTightGeom.path, [source, target, ...ultraTightObstacles])

    // Midpoint within 3e-13 of a 2-decimal value (933.4999999999997 vs 933.5) must NOT be snapped back.
    const card = (x: number, y: number): CanvasEdgeObstacle => ({ left: x, top: y, right: x + 296, bottom: y + 412 })
    const nearDecimalSource = card(879.63, 80)
    const nearDecimalObstacles: CanvasEdgeObstacle[] = [
      card(480, 491),
      card(890.66, 516.43),
      card(480, 934),
      card(1186.66, 928.43),
      card(100, 520),
    ]
    const nearDecimalGeom = buildCanvasEdgeGeometry({
      sourceX: 1188.13,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 1302,
      targetPosition: Position.Left,
      obstacles: nearDecimalObstacles,
    })
    expect(nearDecimalGeom.isWrapCorridor).toBe(true)
    expect(nearDecimalGeom.labelY).toBeLessThan(933.5)
    expect(nearDecimalGeom.labelY).toBeGreaterThan(933.49)
    expectCurveAvoidsAllCards(nearDecimalGeom.path, [nearDecimalSource, target, ...nearDecimalObstacles])

    // Verify the analytical test helper catches sub-ULP clips at large 1e7 coordinates in both directions.
    const largeCard = [{ left: 9999704, top: 509.89, right: 10000000, bottom: 921.89 }]
    expect(
      findCurveCardCollision('M 10000000 921.8897 Q 10000000 933.8897 9999988 933.8897', largeCard),
    ).not.toBeNull()
    expect(
      findCurveCardCollision(
        'M 9999988 933.8899999 Q 10000000 933.8899999 10000000 921.8899999',
        largeCard,
      ),
    ).not.toBeNull()
    const nearZeroCard = [{ left: 9999704, top: -412, right: 10000000, bottom: 0 }]
    expect(
      findCurveCardCollision(
        'M 9999716 11.999999999999998 Q 9999704 11.999999999999998 9999704 -1.7763568394002505e-15',
        nearZeroCard,
      ),
    ).not.toBeNull()
    expect(
      findCurveCardCollision(
        'M 9999704 -1.7763568394002505e-15 Q 9999704 11.999999999999998 9999716 11.999999999999998',
        nearZeroCard,
      ),
    ).not.toBeNull()
    const midQuadCard = [
      { left: -298.9975, top: -414.9975, right: -2.9974999999999987, bottom: -2.9974999999999996 },
    ]
    expect(findCurveCardCollision('M 0 -11.99 Q 0 0 -11.99 0', midQuadCard)).not.toBeNull()
    expect(findCurveCardCollision('M -11.99 0 Q 0 0 0 -11.99', midQuadCard)).not.toBeNull()
    const midLineCard = [{ left: 0, top: -412, right: 296, bottom: 0 }]
    expect(findCurveCardCollision('M -1 -1.0000000000000002 L 1.0000000000000002 1', midLineCard)).not.toBeNull()
    expect(findCurveCardCollision('M 1.0000000000000002 1 L -1 -1.0000000000000002', midLineCard)).not.toBeNull()
  })

  it('stays inside tight <8px gaps between source and target cards without dipping into the target card', () => {
    // Source (880, 80, bottom=492), target (900, 496, top=496) => 4px inter-card gap [492..496].
    // Third card at (582, 81, right=878, bottom=493). Valid 12px-corner corridor lies in [493..496].
    const source: CanvasEdgeObstacle = { left: 880, top: 80, right: 1176, bottom: 492 }
    const target: CanvasEdgeObstacle = { left: 900, top: 496, right: 1196, bottom: 908 }
    const third: CanvasEdgeObstacle = { left: 582, top: 81, right: 878, bottom: 493 }
    const geom = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 286,
      sourcePosition: Position.Right,
      targetX: 890,
      targetY: 702,
      targetPosition: Position.Left,
      obstacles: [third],
    })
    expect(geom.isWrapCorridor).toBe(true)
    expect(geom.labelY).toBeGreaterThanOrEqual(493)
    expect(geom.labelY).toBeLessThanOrEqual(496)
    expectCurveAvoidsAllCards(geom.path, [source, target, third])
  })

  it('handles upward single-row and multi-row wraps cleanly without slicing middle-row cards or NaN', () => {
    const adjacent = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 794,
      sourcePosition: Position.Right,
      targetX: 470,
      targetY: 286,
      targetPosition: Position.Left,
    })
    expect(adjacent.isWrapCorridor).toBe(true)
    expect(adjacent.labelY).toBe(540)
    expect(adjacent.path).not.toContain('NaN')

    const skipRow = buildCanvasEdgeGeometry({
      sourceX: 1188.5,
      sourceY: 1302,
      sourcePosition: Position.Right,
      targetX: 70,
      targetY: 286,
      targetPosition: Position.Left,
    })
    expect(skipRow.isWrapCorridor).toBe(true)
    expect(skipRow.labelY).toBe(1048)
    expect(skipRow.labelY).toBeGreaterThan(1000)
    expect(skipRow.labelY).toBeLessThan(1096)
    expect(skipRow.path).not.toContain('NaN')
  })
})
