import { apiClient } from './client'
import { createEventHook } from '@vueuse/core'
import type { AdminMembership, Membership, MembershipCatalog, MembershipLevel } from '@/types/membership'

// A successful write invalidates a self read; an administrator's wider response
// must never be used as the source for somebody's personal interface.
const changes = createEventHook<number | 'catalog'>()
export const onMembershipChanged = changes.on
export const notifyMembershipChanged = (owner: number | 'catalog') => { void changes.trigger(owner) }

export const membershipAPI = {
  async catalog() {
    return (await apiClient.get<MembershipCatalog>('/admin/membership/tiers')).data
  },
  async publish(catalog: MembershipCatalog) {
    const { data } = await apiClient.put<MembershipCatalog>('/admin/membership/tiers', catalog)
    notifyMembershipChanged('catalog')
    return data
  },
  async mine(owner: number) {
    return (await apiClient.get<Membership>('/user/membership', { sessionUserId: owner })).data
  },
  async forUser(id: number) {
    return (await apiClient.get<AdminMembership>(`/admin/users/${id}/membership`)).data
  },
  async assign(id: number, level: MembershipLevel, reason: string) {
    const { data } = await apiClient.put<AdminMembership>(`/admin/users/${id}/membership`, { level, reason })
    notifyMembershipChanged(id)
    return data
  },
  async restore(id: number) {
    const { data } = await apiClient.delete<AdminMembership>(`/admin/users/${id}/membership`)
    notifyMembershipChanged(id)
    return data
  },
}
