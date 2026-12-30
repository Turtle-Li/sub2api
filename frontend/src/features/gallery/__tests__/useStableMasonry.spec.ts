import { describe, expect, it } from 'vitest'
import { computeJustifiedGalleryLayout, ratioAspectValue } from '../useStableMasonry'

const MIXED_24 = [
  '16:9', '9:16', '9:16', '16:9', '1:1', '9:16', '16:9', '3:4',
  '9:16', '16:9', '9:16', '4:3', '16:9', '9:16', '16:9', '9:16',
  '16:9', '16:9', '16:9', '1:1', '3:4', '4:3', '16:9', '9:16',
] as const

describe('computeJustifiedGalleryLayout', () => {
  it.each([1440, 1360, 1180, 768, 375])('produces zero-gap edge-to-edge uniform-height rows at %ipx', (width) => {
    const layout = computeJustifiedGalleryLayout(MIXED_24, {
      containerWidth: width,
      getRatio: (r) => r,
    })

    expect(layout.placements).toHaveLength(MIXED_24.length)
    expect(layout.totalHeight).toBeGreaterThan(0)

    const rows = new Map<number, typeof layout.placements>()
    for (const p of layout.placements) {
      const bucket = rows.get(p.row) ?? []
      bucket.push(p)
      rows.set(p.row, bucket)
    }

    let expectedY = 0
    for (let r = 0; r < layout.rowCount; r += 1) {
      const row = rows.get(r)!
      expect(row.length).toBeGreaterThan(0)

      const rowH = row[0].height
      expect(row[0].x).toBe(0)
      expect(row[0].y).toBe(expectedY)

      for (let i = 0; i < row.length; i += 1) {
        const card = row[i]
        expect(card.y).toBe(expectedY)
        expect(card.height).toBe(rowH)
        if (i > 0) {
          const prev = row[i - 1]
          expect(card.x).toBe(prev.x + prev.width + layout.gap)
        }
      }

      const rightEdge = row[row.length - 1].x + row[row.length - 1].width
      if (row[0].rowJustified) {
        expect(rightEdge).toBe(width)
      } else {
        expect(rightEdge).toBeLessThanOrEqual(width)
      }

      expectedY += rowH + layout.gap
    }
  })

  it('gives widescreen 16:9 hero plate >3x width of adjacent 9:16 portrait cards in row 0', () => {
    const layout = computeJustifiedGalleryLayout(MIXED_24, {
      containerWidth: 1360,
      getRatio: (r) => r,
    })

    const hero = layout.placements[0]
    const portrait = layout.placements[1]
    expect(hero.row).toBe(0)
    expect(portrait.row).toBe(0)
    expect(hero.isHero).toBe(true)
    expect(hero.isWide).toBe(true)
    expect(hero.height).toBe(portrait.height)
    expect(hero.width / portrait.width).toBeGreaterThan(2.9)
    expect(Math.abs(hero.width / hero.height - ratioAspectValue('16:9'))).toBeLessThan(0.06)
  })

  it('locks all sealed rows at 0px drift when appending a second page', () => {
    const page1 = computeJustifiedGalleryLayout(MIXED_24.slice(0, 16), {
      containerWidth: 1360,
      getRatio: (r) => r,
    })
    const page2 = computeJustifiedGalleryLayout(MIXED_24, {
      containerWidth: 1360,
      getRatio: (r) => r,
    })

    // Every sealed row prior to any incomplete trailing row in page1 must stay pixel-identical
    const lastPage1Row = page1.placements[page1.placements.length - 1].row
    const lockedCount = page1.placements.filter((p) => p.rowJustified && p.row < lastPage1Row).length
    expect(lockedCount).toBeGreaterThanOrEqual(10)

    for (let i = 0; i < lockedCount; i += 1) {
      const a = page1.placements[i]
      const b = page2.placements[i]
      expect({ row: b.row, col: b.col, x: b.x, y: b.y, width: b.width, height: b.height }).toEqual({
        row: a.row,
        col: a.col,
        x: a.x,
        y: a.y,
        width: a.width,
        height: a.height,
      })
    }
  })

  it('handles pure 16:9, pure 9:16, and pure 1:1 filtered streams cleanly without distortion', () => {
    for (const ratio of ['16:9', '9:16', '1:1'] as const) {
      const items = Array.from({ length: 12 }, () => ratio)
      const layout = computeJustifiedGalleryLayout(items, {
        containerWidth: 1360,
        getRatio: (r) => r,
      })
      const targetAspect = ratioAspectValue(ratio)
      for (const p of layout.placements) {
        expect(Math.abs(p.width / p.height - targetAspect)).toBeLessThan(0.08)
        expect(p.width).toBeGreaterThanOrEqual(160)
      }
    }
  })
})
