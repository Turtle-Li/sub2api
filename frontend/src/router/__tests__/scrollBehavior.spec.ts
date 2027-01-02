import { describe, expect, it } from 'vitest'
import router from '@/router'

describe('route scroll restoration', () => {
  it('prioritizes history, preserves query-only changes and resets new paths', () => {
    const scroll = router.options.scrollBehavior!
    const from = router.resolve('/library/ads')
    const to = router.resolve('/library/ads?q=test')
    const saved = { left: 0, top: 480 }
    expect(scroll(to, from, saved)).toBe(saved)
    expect(scroll(to, from, null)).toBe(false)
    expect(scroll(router.resolve('/dashboard'), from, null)).toEqual({ top: 0, behavior: 'instant' })
  })
})
