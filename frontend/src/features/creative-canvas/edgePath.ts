import { getBezierPath, Position } from '@xyflow/vue'

export interface CanvasEdgeObstacle {
  readonly left: number
  readonly top: number
  readonly right: number
  readonly bottom: number
}

export interface CanvasEdgeGeometryInput {
  readonly sourceX: number
  readonly sourceY: number
  readonly sourcePosition: Position
  readonly targetX: number
  readonly targetY: number
  readonly targetPosition: Position
  /** Rendered height of the source node; defaults to the standard video-draft card height (412px). */
  readonly sourceHeight?: number
  /** Rendered height of the target node; defaults to the standard video-draft card height (412px). */
  readonly targetHeight?: number
  /** Optional card rectangles (excluding source, target and groups) used to avoid crossing cards on multi-row jumps. */
  readonly obstacles?: readonly CanvasEdgeObstacle[]
}

export interface CanvasEdgeGeometryResult {
  readonly path: string
  readonly labelX: number
  readonly labelY: number
  readonly isWrapCorridor: boolean
}

interface WrapPathGeometry {
  readonly sx: number
  readonly sy: number
  readonly tx: number
  readonly ty: number
  readonly outX: number
  readonly inX: number
  readonly midY: number
  readonly c1StartY: number
  readonly c1EndX: number
  readonly c2StartX: number
  readonly c2EndY: number
  readonly c3StartY: number
  readonly c3EndX: number
}

const DEFAULT_CARD_HEIGHT = 412
const ROW_CORRIDOR_HALF_GAP = 48 // half of backend canvasDirectorShotGapY (96px)
const ADJACENT_ROW_EXTRA_GAP = 120
const WRAP_IN_STUB_PX = 14
const WRAP_MIN_VERTICAL_SPAN = 120
const WRAP_BACKTRACK_THRESHOLD = 24
const WRAP_CORNER_RADIUS = 12
const OBSTACLE_PAD_PX = 4

function roundCoord(v: number): number {
  return Math.round(v * 100) / 100
}

function normalizeHeight(value?: number): number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : DEFAULT_CARD_HEIGHT
}

function computeCornerRadius(
  sy: number,
  ty: number,
  midY: number,
  outX: number,
  inX: number,
  maxRadius = WRAP_CORNER_RADIUS,
): number {
  const minSpanY = Math.min(Math.abs(midY - sy), Math.abs(ty - midY))
  const spanX = Math.abs(outX - inX)
  return roundCoord(Math.max(4, Math.min(maxRadius, minSpanY / 2, spanX / 4, WRAP_IN_STUB_PX)))
}

/**
 * Single source of truth for the exact numerical coordinates used by both collision verification
 * and SVG path serialization so checked geometry and emitted SVG curves are bit-for-bit identical.
 */
function buildWrapPathGeometry(
  sx: number,
  sy: number,
  tx: number,
  ty: number,
  outX: number,
  inX: number,
  midY: number,
  r: number,
  roundY = true,
): WrapPathGeometry {
  const dirY = ty > sy ? 1 : -1
  const finalMidY = roundY ? roundCoord(midY) : midY
  return {
    sx,
    sy,
    tx,
    ty,
    outX,
    inX,
    midY: finalMidY,
    c1StartY: roundY ? roundCoord(finalMidY - dirY * r) : finalMidY - dirY * r,
    c1EndX: roundCoord(outX - r),
    c2StartX: roundCoord(inX + r),
    c2EndY: roundY ? roundCoord(finalMidY + dirY * r) : finalMidY + dirY * r,
    c3StartY: roundCoord(ty - dirY * r),
    c3EndX: roundCoord(inX + r),
  }
}

function serializeWrapPath(g: WrapPathGeometry): string {
  return [
    `M ${g.sx} ${g.sy}`,
    `L ${g.outX} ${g.c1StartY}`,
    `Q ${g.outX} ${g.midY} ${g.c1EndX} ${g.midY}`,
    `L ${g.c2StartX} ${g.midY}`,
    `Q ${g.inX} ${g.midY} ${g.inX} ${g.c2EndY}`,
    `L ${g.inX} ${g.c3StartY}`,
    `Q ${g.inX} ${g.ty} ${g.c3EndX} ${g.ty}`,
    `L ${g.tx} ${g.ty}`,
  ].join(' ')
}

function segmentHitsObstacle(
  x1: number,
  y1: number,
  x2: number,
  y2: number,
  obs: CanvasEdgeObstacle,
  pad = OBSTACLE_PAD_PX,
): boolean {
  const minX = Math.min(x1, x2)
  const maxX = Math.max(x1, x2)
  const minY = Math.min(y1, y2)
  const maxY = Math.max(y1, y2)
  return (
    maxX > obs.left - pad &&
    minX < obs.right + pad &&
    maxY > obs.top - pad &&
    minY < obs.bottom + pad
  )
}

/**
 * Exact parameter t-interval in [0, 1] where a monotone quadratic coordinate
 * f(t) = a + d * t^2 (fromEnd=false) or f(t) = a + d * (1 - t)^2 (fromEnd=true)
 * lies strictly inside the open interval (low, high). Returns null when empty.
 */
function quadraticCoordOpenInterval(
  a: number,
  d: number,
  fromEnd: boolean,
  low: number,
  high: number,
): [number, number] | null {
  if (d === 0) {
    return a > low && a < high ? [0, 1] : null
  }
  const bound0 = (low - a) / d
  const bound1 = (high - a) / d
  const u2Min = Math.min(bound0, bound1)
  const u2Max = Math.max(bound0, bound1)
  if (u2Max <= 0 || u2Min >= 1) return null
  const uMin = u2Min <= 0 ? 0 : Math.sqrt(u2Min)
  const uMax = u2Max >= 1 ? 1 : Math.sqrt(u2Max)
  if (uMin >= uMax) return null
  return fromEnd ? [1 - uMax, 1 - uMin] : [uMin, uMax]
}

/**
 * Exact analytical intersection check between an axis-aligned 90-degree quadratic corner
 * (where x(t) and y(t) are strictly monotone) and a padded obstacle rectangle.
 */
function cornerHitsObstacle(
  xA: number,
  xD: number,
  xFromEnd: boolean,
  yA: number,
  yD: number,
  yFromEnd: boolean,
  obs: CanvasEdgeObstacle,
  pad: number,
): boolean {
  const tx = quadraticCoordOpenInterval(xA, xD, xFromEnd, obs.left - pad, obs.right + pad)
  if (!tx) return false
  const ty = quadraticCoordOpenInterval(yA, yD, yFromEnd, obs.top - pad, obs.bottom + pad)
  if (!ty) return false
  return Math.max(tx[0], ty[0]) < Math.min(tx[1], ty[1])
}

/**
 * Counts how many obstacles intersect the exact rendered SVG wrap path
 * (all 4 straight segments AND all 3 quadratic Bezier corners) using the emitted coordinates directly.
 */
function countWrapGeometryHits(
  g: WrapPathGeometry,
  obstacles: readonly CanvasEdgeObstacle[],
  pad = OBSTACLE_PAD_PX,
): number {
  let hits = 0
  for (const obs of obstacles) {
    const hit =
      // Segment 1: right vertical from (outX, sy) to (outX, c1StartY)
      segmentHitsObstacle(g.outX, g.sy, g.outX, g.c1StartY, obs, pad) ||
      // Corner 1: Q (outX, c1StartY) -> (outX, midY) -> (c1EndX, midY)
      cornerHitsObstacle(g.outX, g.c1EndX - g.outX, false, g.midY, g.c1StartY - g.midY, true, obs, pad) ||
      // Segment 2: horizontal corridor from (c1EndX, midY) to (c2StartX, midY)
      segmentHitsObstacle(g.c2StartX, g.midY, g.c1EndX, g.midY, obs, pad) ||
      // Corner 2: Q (c2StartX, midY) -> (inX, midY) -> (inX, c2EndY)
      cornerHitsObstacle(g.inX, g.c2StartX - g.inX, true, g.midY, g.c2EndY - g.midY, false, obs, pad) ||
      // Segment 3: left vertical from (inX, c2EndY) to (inX, c3StartY)
      segmentHitsObstacle(g.inX, g.c2EndY, g.inX, g.c3StartY, obs, pad) ||
      // Corner 3: Q (inX, c3StartY) -> (inX, ty) -> (c3EndX, ty)
      cornerHitsObstacle(g.inX, g.c3EndX - g.inX, false, g.ty, g.c3StartY - g.ty, true, obs, pad) ||
      // Segment 4: short horizontal entry into target handle
      segmentHitsObstacle(g.c3EndX, g.ty, g.tx, g.ty, obs, pad)
    if (hit) {
      hits += 1
    }
  }
  return hits
}

interface Interval {
  readonly start: number
  readonly end: number
}

/**
 * Computes all closed Y intervals within [rangeMin, rangeMax] where the complete rendered wrap path
 * (segments 1-3 + quadratic corners 1-2 with radius r) has zero overlap with any padded obstacle.
 */
function findFreeCorridorIntervals(
  rangeMin: number,
  rangeMax: number,
  sy: number,
  ty: number,
  outX: number,
  inX: number,
  r: number,
  obstacles: readonly CanvasEdgeObstacle[],
  pad = OBSTACLE_PAD_PX,
): Interval[] {
  if (rangeMax < rangeMin) return []
  const dirY = ty > sy ? 1 : -1
  const blocked: Interval[] = []

  const addBlocked = (start: number, end: number) => {
    const s = Math.max(rangeMin, start)
    const e = Math.min(rangeMax, end)
    if (e > s) {
      blocked.push({ start: s, end: e })
    }
  }

  for (const obs of obstacles) {
    const top = obs.top - pad
    const bottom = obs.bottom + pad
    const left = obs.left - pad
    const right = obs.right + pad

    // Segment 1: right vertical at x = outX, y in [sy, midY - dirY * r]
    if (outX > left && outX < right) {
      if (dirY > 0 && sy < bottom) {
        addBlocked(top + r, rangeMax)
      } else if (dirY < 0 && sy > top) {
        addBlocked(rangeMin, bottom - r)
      }
    }

    // Corner 1: x(t) = outX - r * t^2, y(t) = midY - dirY * r * (1 - t)^2
    const c1tx = quadraticCoordOpenInterval(outX, -r, false, left, right)
    if (c1tx) {
      const [t0, t1] = c1tx
      const off0 = r * (1 - t0) * (1 - t0)
      const off1 = r * (1 - t1) * (1 - t1)
      if (dirY > 0) {
        addBlocked(top + off1, bottom + off0)
      } else {
        addBlocked(top - off0, bottom - off1)
      }
    }

    // Segment 2: horizontal corridor [inX + r, outX - r] at y = midY
    if (outX - r > left && inX + r < right) {
      addBlocked(top, bottom)
    }

    // Corner 2: x(t) = inX + r * (1 - t)^2, y(t) = midY + dirY * r * t^2
    const c2tx = quadraticCoordOpenInterval(inX, r, true, left, right)
    if (c2tx) {
      const [t0, t1] = c2tx
      const off0 = r * t0 * t0
      const off1 = r * t1 * t1
      if (dirY > 0) {
        addBlocked(top - off1, bottom - off0)
      } else {
        addBlocked(top + off0, bottom + off1)
      }
    }

    // Segment 3: left vertical at x = inX, y in [midY + dirY * r, ty - dirY * r]
    if (inX > left && inX < right) {
      if (dirY > 0 && ty - r > top) {
        addBlocked(rangeMin, bottom - r)
      } else if (dirY < 0 && ty + r < bottom) {
        addBlocked(top + r, rangeMax)
      }
    }
  }

  if (blocked.length === 0) {
    return [{ start: rangeMin, end: rangeMax }]
  }

  blocked.sort((a, b) => a.start - b.start || a.end - b.end)
  const merged: Interval[] = []
  for (const seg of blocked) {
    const prev = merged[merged.length - 1]
    // Open intervals (a, b) and (b, c) leave exact boundary point b collision-free
    if (!prev || seg.start >= prev.end) {
      merged.push(seg)
    } else if (seg.end > prev.end) {
      merged[merged.length - 1] = { start: prev.start, end: seg.end }
    }
  }

  const free: Interval[] = []
  let cursor = rangeMin
  for (const seg of merged) {
    if (seg.start >= cursor) {
      free.push({ start: cursor, end: seg.start })
    }
    cursor = Math.max(cursor, seg.end)
  }
  if (cursor <= rangeMax) {
    free.push({ start: cursor, end: rangeMax })
  }
  return free
}

interface CorridorCandidate {
  readonly y: number
  readonly roundY: boolean
}

function pickRoundedCandidates(interval: Interval, primaryY: number): CorridorCandidate[] {
  const width = interval.end - interval.start
  const rawList: CorridorCandidate[] = []
  if (width <= 0) {
    rawList.push({ y: roundCoord(interval.start), roundY: true })
    rawList.push({ y: interval.start, roundY: false })
  } else {
    const comfortPad = Math.min(width / 2, 12)
    const innerMin = interval.start + comfortPad
    const innerMax = interval.end - comfortPad
    if (primaryY >= innerMin && primaryY <= innerMax) {
      rawList.push({ y: roundCoord(primaryY), roundY: true })
    }
    const exactMid = (interval.start + interval.end) / 2
    rawList.push({ y: roundCoord(exactMid), roundY: true })
    const ceilStart = Math.ceil(interval.start * 100) / 100
    const floorEnd = Math.floor(interval.end * 100) / 100
    if (ceilStart <= interval.end) rawList.push({ y: ceilStart, roundY: true })
    if (floorEnd >= interval.start) rawList.push({ y: floorEnd, roundY: true })
    // Always include the unrounded IEEE-754 midpoint with roundY=false so values arbitrarily close
    // to a 2-decimal boundary (e.g. 933.4999999999997) are never snapped outside the valid interval.
    rawList.push({ y: exactMid, roundY: false })
  }
  const unique: CorridorCandidate[] = []
  for (const cand of rawList) {
    if (!unique.some(existing => existing.y === cand.y && existing.roundY === cand.roundY)) {
      unique.push(cand)
    }
  }
  return unique
}

function chooseWrapGeometry(
  sx: number,
  sy: number,
  tx: number,
  ty: number,
  outX: number,
  inX: number,
  srcH: number,
  tgtH: number,
  obstacles?: readonly CanvasEdgeObstacle[],
): WrapPathGeometry {
  const dy = ty - sy
  const absDy = Math.abs(dy)
  const dirY = dy > 0 ? 1 : -1
  const minY = Math.min(sy, ty)
  const maxY = Math.max(sy, ty)
  const margin = Math.min(absDy / 4, 24)

  const sourceEdgeMid = sy + dirY * (srcH / 2)
  const targetEdgeMid = ty - dirY * (tgtH / 2)
  const interCardGap = (targetEdgeMid - sourceEdgeMid) * dirY
  const hasInterCardGap = interCardGap > 0
  const gapMinY = Math.min(sourceEdgeMid, targetEdgeMid)
  const gapMaxY = Math.max(sourceEdgeMid, targetEdgeMid)
  // Whenever any positive vertical gap exists between source and target cards (even < 8px),
  // keep corridor candidates strictly inside that inter-card gap so the curve never enters source/target.
  const clearPad = hasInterCardGap ? Math.min(interCardGap / 2, OBSTACLE_PAD_PX) : 0
  const clearMinY = hasInterCardGap ? gapMinY + clearPad : minY + margin
  const clearMaxY = hasInterCardGap ? gapMaxY - clearPad : maxY - margin
  const clampClearCorridor = (y: number): number => Math.max(clearMinY, Math.min(clearMaxY, y))

  const adjacentMid = clampClearCorridor((sourceEdgeMid + targetEdgeMid) / 2)
  const nearSourceCorridor = clampClearCorridor(sy + dirY * (srcH / 2 + ROW_CORRIDOR_HALF_GAP))
  const nearTargetCorridor = clampClearCorridor(ty - dirY * (tgtH / 2 + ROW_CORRIDOR_HALF_GAP))
  const isAdjacentRow = absDy < srcH / 2 + tgtH / 2 + ADJACENT_ROW_EXTRA_GAP

  // Adjacent rows take the exact gap midpoint; multi-row jumps stay in the row-gap corridor near the source row
  // instead of taking (sy + ty) / 2 which would slice straight through intermediate-row cards.
  const primaryY = roundCoord(isAdjacentRow ? adjacentMid : nearSourceCorridor)
  const makeGeom = (candY: number, maxRadius = WRAP_CORNER_RADIUS, roundY = true): WrapPathGeometry => {
    const r = computeCornerRadius(sy, ty, candY, outX, inX, maxRadius)
    return buildWrapPathGeometry(sx, sy, tx, ty, outX, inX, candY, r, roundY)
  }

  if (!obstacles || obstacles.length === 0) {
    return makeGeom(primaryY)
  }

  const structuredCandidates: number[] = []
  const pushUnique = (list: number[], y: number) => {
    const clamped = roundCoord(clampClearCorridor(y))
    if (!list.some(existing => Math.abs(existing - clamped) < 0.5)) {
      list.push(clamped)
    }
  }
  pushUnique(structuredCandidates, primaryY)
  pushUnique(structuredCandidates, nearSourceCorridor)
  pushUnique(structuredCandidates, nearTargetCorridor)
  pushUnique(structuredCandidates, adjacentMid)

  // 1. Prefer clean standard inter-row corridors whenever the exact emitted path is unobstructed.
  for (const cand of structuredCandidates) {
    const geom = makeGeom(cand)
    if (countWrapGeometryHits(geom, obstacles, OBSTACLE_PAD_PX) === 0) {
      return geom
    }
  }

  // 2. Exact 1D interval subtraction accounting for all segments and quadratic Bezier corners.
  // Try standard 12px radius first (with 4px breathing pad, then exact 0px card clearance);
  // only tighten corner radius if no collision-free path exists at full radius.
  const exactRangeMin = hasInterCardGap ? gapMinY : minY + margin
  const exactRangeMax = hasInterCardGap ? gapMaxY : maxY - margin
  const searchPasses: Array<{ rangeMin: number; rangeMax: number; pad: number; maxRadius: number }> = [
    { rangeMin: clearMinY, rangeMax: clearMaxY, pad: OBSTACLE_PAD_PX, maxRadius: WRAP_CORNER_RADIUS },
    { rangeMin: exactRangeMin, rangeMax: exactRangeMax, pad: 0, maxRadius: WRAP_CORNER_RADIUS },
    { rangeMin: exactRangeMin, rangeMax: exactRangeMax, pad: 0, maxRadius: 4 },
  ]
  for (const pass of searchPasses) {
    const probeR = computeCornerRadius(sy, ty, primaryY, outX, inX, pass.maxRadius)
    const freeIntervals = findFreeCorridorIntervals(
      pass.rangeMin,
      pass.rangeMax,
      sy,
      ty,
      outX,
      inX,
      probeR,
      obstacles,
      pass.pad,
    )
    let bestFree: WrapPathGeometry | null = null
    let bestFreeWide = false
    let bestFreeDist = Number.POSITIVE_INFINITY
    for (const interval of freeIntervals) {
      const isWide = interval.end - interval.start >= 16
      for (const candidate of pickRoundedCandidates(interval, primaryY)) {
        const geom = makeGeom(candidate.y, pass.maxRadius, candidate.roundY)
        if (countWrapGeometryHits(geom, obstacles, pass.pad) !== 0) {
          continue
        }
        const dist = Math.abs(geom.midY - primaryY)
        if (
          bestFree === null ||
          (isWide && !bestFreeWide) ||
          (isWide === bestFreeWide && dist < bestFreeDist)
        ) {
          bestFree = geom
          bestFreeWide = isWide
          bestFreeDist = dist
        }
      }
    }
    if (bestFree !== null) {
      return bestFree
    }
  }

  // 3. Fallback when every possible corridor intersects at least one obstacle: minimize exact hit count.
  const fallbackCandidates: number[] = [...structuredCandidates]
  pushUnique(fallbackCandidates, (sy + ty) / 2)
  for (const obs of obstacles) {
    if (obs.right + OBSTACLE_PAD_PX > inX && obs.left - OBSTACLE_PAD_PX < outX) {
      pushUnique(fallbackCandidates, obs.top - OBSTACLE_PAD_PX)
      pushUnique(fallbackCandidates, obs.bottom + OBSTACLE_PAD_PX)
    }
  }

  let bestGeom = makeGeom(primaryY)
  let bestHits = Number.POSITIVE_INFINITY
  let bestDist = Number.POSITIVE_INFINITY
  for (const cand of fallbackCandidates) {
    const geom = makeGeom(cand)
    const hits = countWrapGeometryHits(geom, obstacles, 0)
    const dist = Math.abs(geom.midY - primaryY)
    if (hits < bestHits || (hits === bestHits && dist < bestDist)) {
      bestGeom = geom
      bestHits = hits
      bestDist = dist
    }
  }
  return bestGeom
}

/**
 * Computes the SVG path & label anchor for a canvas edge.
 * - Normal forward connections (left-to-right or note-to-shot) use smooth cubic Bezier curves.
 * - Cross-row wrap-around continuations (row end -> next row start where targetX < sourceX)
 *   drop cleanly from the right handle (clearing the quick-branch '+' button to its right),
 *   travel through a clear inter-row corridor, and re-enter the target left handle inside the
 *   group's left padding without slicing through cards or group boundaries.
 */
export function buildCanvasEdgeGeometry(input: CanvasEdgeGeometryInput): CanvasEdgeGeometryResult {
  const { sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition } = input
  const dy = targetY - sourceY
  const isRowWrap =
    sourcePosition === Position.Right &&
    targetPosition === Position.Left &&
    targetX < sourceX - WRAP_BACKTRACK_THRESHOLD &&
    Math.abs(dy) >= WRAP_MIN_VERTICAL_SPAN

  if (isRowWrap) {
    // Drop straight from sourceX so the line never crosses the '+' quick-branch button
    // positioned immediately to the right of the source handle ([sourceX, sourceX + 30]).
    const sx = roundCoord(sourceX)
    const sy = roundCoord(sourceY)
    const tx = roundCoord(targetX)
    const ty = roundCoord(targetY)
    const outX = sx
    // Keep the left stub compact (14px) so even with the left handle's outward offset (~10-12.5px)
    // the wrap stays comfortably inside a note-less group's 32px left padding.
    const inX = roundCoord(targetX - WRAP_IN_STUB_PX)
    const srcH = normalizeHeight(input.sourceHeight)
    const tgtH = normalizeHeight(input.targetHeight)
    const geom = chooseWrapGeometry(sx, sy, tx, ty, outX, inX, srcH, tgtH, input.obstacles)

    return {
      path: serializeWrapPath(geom),
      labelX: roundCoord((outX + inX) / 2),
      labelY: geom.midY,
      isWrapCorridor: true,
    }
  }

  const [path, rawLabelX, rawLabelY] = getBezierPath({
    sourceX,
    sourceY,
    sourcePosition,
    targetX,
    targetY,
    targetPosition,
  })
  const dist = Math.hypot(targetX - sourceX, dy)
  const liftY = dist < 180 ? -18 : -10

  return {
    path,
    labelX: rawLabelX,
    labelY: rawLabelY + liftY,
    isWrapCorridor: false,
  }
}
