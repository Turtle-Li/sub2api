import { rewardsAPI } from '@/api/rewards'
import type { RewardActionType } from '@/types/rewards'

type UserId = number | null
export interface RewardChallenge {
  challengeId: string
  issuedAt: number
  minDelayMs: number
  expiresAt: number
  userId: UserId
}

interface ChallengeSlot {
  userId: UserId
  cached?: RewardChallenge
  prefetch?: Promise<RewardChallenge | null>
}

// Replacing a slot invalidates its generation, but cannot cancel a write already sent to Ext.
const slots = new Map<RewardActionType, ChallengeSlot>()
const pending = new Map<RewardActionType, Promise<RewardChallenge>>()
const checkingIn = new Set<UserId>()

export function invalidateRewardChallenge(action?: RewardActionType) {
  if (action) slots.delete(action)
  else slots.clear()
}

function slotFor(action: RewardActionType, userId: UserId): ChallengeSlot {
  let slot = slots.get(action)
  if (!slot || slot.userId !== userId) {
    slot = { userId }
    slots.set(action, slot)
  }
  return slot
}

async function issue(action: RewardActionType, userId: UserId) {
  const previous = pending.get(action)
  const request = (async () => {
    // Ext replaces the previous challenge on every POST. Preserve request order even on failure.
    if (previous) await previous.catch(() => null)
    const ch = await rewardsAPI.createChallenge(action)
    const issuedAt = Date.now()
    return {
      challengeId: ch.challenge_id,
      issuedAt,
      minDelayMs: Math.max(0, Number(ch.min_delay_ms || 0)),
      expiresAt: issuedAt + Math.max(10, Number(ch.expires_in_seconds || 60) - 8) * 1000,
      userId,
    }
  })()
  pending.set(action, request)
  try {
    return await request
  } finally {
    if (pending.get(action) === request) pending.delete(action)
  }
}

export function prefetchRewardChallenge(action: RewardActionType, userId: UserId): Promise<RewardChallenge | null> {
  if (action === 'checkin' && checkingIn.has(userId)) return Promise.resolve(null)
  const slot = slotFor(action, userId)
  if (slot.cached && Date.now() < slot.cached.expiresAt) return Promise.resolve(slot.cached)
  if (slot.prefetch) return slot.prefetch

  slot.prefetch = issue(action, userId)
    .then((token) => {
      if (slots.get(action) !== slot) return null
      slot.cached = token
      return token
    })
    .catch(() => null)
    .finally(() => { slot.prefetch = undefined })
  return slot.prefetch
}

export async function consumeRewardChallenge(action: RewardActionType, userId: UserId) {
  const slot = slotFor(action, userId)
  if (slot.prefetch) await slot.prefetch
  const token = slot.cached
  slot.cached = undefined
  if (slots.get(action) === slot && token && Date.now() < token.expiresAt) return token
  return issue(action, userId)
}

export function issueExclusiveRewardChallenge(action: RewardActionType, userId: UserId) {
  invalidateRewardChallenge(action)
  return issue(action, userId)
}

export function isInvalidChallengeError(err: unknown) {
  const error = err as { reason?: string; code?: string } | null
  return error?.reason === 'INVALID_CHALLENGE' || error?.code === 'INVALID_CHALLENGE'
}

export async function waitForChallengeMinDelay(token: RewardChallenge) {
  const elapsed = Date.now() - token.issuedAt
  if (token.minDelayMs > 0 && elapsed < token.minDelayMs) {
    await new Promise((resolve) => setTimeout(resolve, token.minDelayMs - elapsed + 50))
  }
}

export async function submitSilentCheckin(userId: UserId, stillEligible: () => boolean) {
  if (checkingIn.has(userId)) return null
  checkingIn.add(userId)
  try {
    const token = await consumeRewardChallenge('checkin', userId)
    await waitForChallengeMinDelay(token)
    if (!stillEligible()) return null
    try {
      return await rewardsAPI.checkin({ challenge_id: token.challengeId })
    } catch (err) {
      if (!isInvalidChallengeError(err) || !stillEligible()) throw err
      const fresh = await issueExclusiveRewardChallenge('checkin', userId)
      await waitForChallengeMinDelay(fresh)
      if (!stillEligible()) return null
      return await rewardsAPI.checkin({ challenge_id: fresh.challengeId })
    }
  } finally {
    checkingIn.delete(userId)
  }
}
