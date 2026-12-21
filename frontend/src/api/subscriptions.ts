/**
 * User Subscription API
 * API for regular users to view their own subscriptions and progress
 */

import { apiClient } from './client'
import type { UserSubscription, SubscriptionProgress } from '@/types'
import type { ResetCardTierPolicy } from '@/types/payment'

/**
 * Subscription summary for user dashboard
 */
export interface SubscriptionSummary {
  active_count: number
  total_used_usd: number
  subscriptions: Array<{
    id: number
    group_id: number
    group_name: string
    status: string
    daily_used_usd?: number
    daily_limit_usd?: number
    weekly_used_usd?: number
    weekly_limit_usd?: number
    monthly_used_usd?: number
    monthly_limit_usd?: number
    expires_at?: string
  }>
}

/**
 * Get list of current user's subscriptions
 */
export async function getMySubscriptions(): Promise<UserSubscription[]> {
  const response = await apiClient.get<UserSubscription[]>('/subscriptions')
  return response.data
}

/**
 * Get current user's active subscriptions
 */
export async function getActiveSubscriptions(): Promise<UserSubscription[]> {
  const response = await apiClient.get<UserSubscription[]>('/subscriptions/active')
  return response.data
}

export interface SubscriptionProgressInfo {
  subscription: UserSubscription
  progress: SubscriptionProgress
}

/** Get the active subscriptions and progress calculated from the same snapshot. */
export async function getSubscriptionsProgress(): Promise<SubscriptionProgressInfo[]> {
  const response = await apiClient.get<SubscriptionProgressInfo[]>('/subscriptions/progress')
  return response.data
}

/**
 * Get subscription summary for dashboard display
 */
export async function getSubscriptionSummary(): Promise<SubscriptionSummary> {
  const response = await apiClient.get<SubscriptionSummary>('/subscriptions/summary')
  return response.data
}

/**
 * Get progress for a specific subscription
 */
export async function getSubscriptionProgress(
  subscriptionId: number
): Promise<SubscriptionProgress> {
  const response = await apiClient.get<SubscriptionProgress>(
    `/subscriptions/${subscriptionId}/progress`
  )
  return response.data
}

/**
 * Consume one reset card and reset all usage windows on an owned subscription.
 * Reuse idempotencyKey when retrying the same logical use.
 */
export async function useResetCard(
  subscriptionId: number,
  idempotencyKey: string
): Promise<UserSubscription> {
  const response = await apiClient.post<UserSubscription>(
    `/subscriptions/${subscriptionId}/use-reset-card`,
    undefined,
    { headers: { 'Idempotency-Key': idempotencyKey } }
  )
  return response.data
}

export interface ResetCardQuote {
  subscription_id: number
  group_id: number
  plan_id: number
  monthly_price: number
  price: number
  expires_at: string
  validity_days?: number
  reset_card_tier?: ResetCardTierPolicy
  /** Opaque binding for the exact compatibility policy observed by this quote. */
  reset_card_tier_revision?: string
}

export async function getResetCardQuote(subscriptionId: number): Promise<ResetCardQuote> {
  const response = await apiClient.get<ResetCardQuote>(`/subscriptions/${subscriptionId}/reset-card-quote`)
  return response.data
}

export default {
  getMySubscriptions,
  getActiveSubscriptions,
  getSubscriptionsProgress,
  getSubscriptionSummary,
  getSubscriptionProgress,
  useResetCard
}
