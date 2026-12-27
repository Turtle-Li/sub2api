import { afterEach, describe, expect, it, vi } from 'vitest'
import { rewardsAPI } from '@/api/rewards'
import {
  consumeRewardChallenge,
  invalidateRewardChallenge,
  issueExclusiveRewardChallenge,
  prefetchRewardChallenge,
  submitSilentCheckin,
} from '@/utils/rewardChallengeCache'

vi.mock('@/api/rewards', () => ({ rewardsAPI: { createChallenge: vi.fn(), checkin: vi.fn() } }))

const create = vi.mocked(rewardsAPI.createChallenge)
const response = (challenge_id: string) => ({ challenge_id, expires_in_seconds: 60, min_delay_ms: 0 })

function deferFirst() {
  let resolve!: (value: ReturnType<typeof response>) => void
  create.mockReturnValueOnce(new Promise((done) => { resolve = done }))
  return () => resolve(response('first'))
}

describe('reward challenge cache', () => {
  afterEach(() => {
    invalidateRewardChallenge()
    vi.resetAllMocks()
    vi.useRealTimers()
  })

  it('coalesces hover, focus and page prefetch, and lets an immediate click consume only once', async () => {
    const finish = deferFirst()
    create.mockResolvedValueOnce(response('second'))
    const hover = prefetchRewardChallenge('checkin', 1)
    expect(prefetchRewardChallenge('checkin', 1)).toBe(hover)
    const page = prefetchRewardChallenge('checkin', 1)
    const click = consumeRewardChallenge('checkin', 1)
    expect(create).toHaveBeenCalledTimes(1)
    finish()
    expect(await click).toBe(await page)
    expect(await hover).toMatchObject({ challengeId: 'first', userId: 1 })
    expect(await consumeRewardChallenge('checkin', 1)).toMatchObject({ challengeId: 'second' })
    expect(create).toHaveBeenCalledTimes(2)
  })

  it('shares a settled entry until its safety margin and keeps actions independent', async () => {
    vi.useFakeTimers()
    create.mockResolvedValueOnce(response('first')).mockResolvedValueOnce(response('draw')).mockResolvedValueOnce(response('new'))
    const first = await prefetchRewardChallenge('checkin', null)
    await prefetchRewardChallenge('lottery', null)
    vi.advanceTimersByTime(51999)
    expect(await prefetchRewardChallenge('checkin', null)).toBe(first)
    vi.advanceTimersByTime(1)
    expect(await consumeRewardChallenge('checkin', null)).toMatchObject({ challengeId: 'new' })
    expect(create).toHaveBeenCalledTimes(3)
  })

  it('orders exclusive issuance after outstanding writes and never caches the exclusive proof', async () => {
    const finish = deferFirst()
    create.mockResolvedValueOnce(response('modal')).mockResolvedValueOnce(response('next'))
    const stale = prefetchRewardChallenge('checkin', 1)
    const modal = issueExclusiveRewardChallenge('checkin', 1)
    expect(create).toHaveBeenCalledTimes(1)
    finish()
    expect(await stale).toBeNull()
    expect(await modal).toMatchObject({ challengeId: 'modal' })
    expect(await consumeRewardChallenge('checkin', 1)).toMatchObject({ challengeId: 'next' })
  })

  it('invalidates a previously cached silent proof when opening a modal', async () => {
    create.mockResolvedValueOnce(response('cached')).mockResolvedValueOnce(response('modal')).mockResolvedValueOnce(response('next'))
    await prefetchRewardChallenge('checkin', 1)
    await issueExclusiveRewardChallenge('checkin', 1)
    expect(await consumeRewardChallenge('checkin', 1)).toMatchObject({ challengeId: 'next' })
  })

  it.each(['switch', 'invalidate', 'clear'])('discards stale writes on %s', async (mode) => {
    const finish = deferFirst()
    create.mockResolvedValueOnce(response('new'))
    const old = prefetchRewardChallenge('checkin', 1)
    if (mode === 'clear') invalidateRewardChallenge()
    if (mode === 'invalidate') invalidateRewardChallenge('checkin')
    const uid = mode === 'switch' ? 2 : 1
    const next = prefetchRewardChallenge('checkin', uid)
    finish()
    expect(await old).toBeNull()
    expect(await next).toMatchObject({ challengeId: 'new', userId: uid })
    expect(await consumeRewardChallenge('checkin', uid)).toBe(await next)
    expect(create).toHaveBeenCalledTimes(2)
  })

  it('recovers after failed prefetch without suppressing direct issuance errors', async () => {
    create.mockRejectedValueOnce(new Error('offline')).mockRejectedValueOnce(new Error('still offline'))
    expect(await prefetchRewardChallenge('checkin', 1)).toBeNull()
    await expect(consumeRewardChallenge('checkin', 1)).rejects.toThrow('still offline')
    create.mockResolvedValueOnce(response('recovered'))
    expect(await prefetchRewardChallenge('checkin', 1)).toMatchObject({ challengeId: 'recovered' })
  })

  it('waits for both minimum delays, suppresses interfering hover and stops after one retry', async () => {
    vi.useFakeTimers()
    create.mockResolvedValue({ ...response('delayed'), min_delay_ms: 100 })
    vi.mocked(rewardsAPI.checkin).mockRejectedValue({ reason: 'INVALID_CHALLENGE' })
    const result = expect(submitSilentCheckin(1, () => true)).rejects.toMatchObject({ reason: 'INVALID_CHALLENGE' })
    await vi.advanceTimersByTimeAsync(149)
    expect(rewardsAPI.checkin).not.toHaveBeenCalled()
    expect(await prefetchRewardChallenge('checkin', 1)).toBeNull()
    await vi.advanceTimersByTimeAsync(150)
    expect(rewardsAPI.checkin).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    await result
    expect(create).toHaveBeenCalledTimes(2)
    expect(rewardsAPI.checkin).toHaveBeenCalledTimes(2)
  })
})
