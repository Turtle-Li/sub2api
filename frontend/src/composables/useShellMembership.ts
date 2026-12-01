import { computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useSelfMembershipStore } from '@/stores/selfMembership'
import { useTierLabels } from '@/components/membership/presentation'
import type { MembershipLevel } from '@/types/membership'

interface ShellIdentity { level: MembershipLevel; displayName: string }

/** Personal authenticated routes only; this deliberately does not expose the ladder or recharge amounts. */
export function useShellMembership() {
  const route = useRoute()
  const auth = useAuthStore()
  const self = useSelfMembershipStore()
  const { title } = useTierLabels()
  const owner = computed(() => route?.meta?.requiresAuth === true && !route.meta.requiresAdmin ? self.owner : null)
  // Reuse the app's existing profile refresh and normal navigation rather than adding a poller.
  watch([owner, () => route?.path, () => auth.user, () => self.revision], () => {
    if (owner.value !== null) void self.read(owner.value)
  }, { immediate: true })
  const identity = computed<ShellIdentity | null>(() => {
    const current = self.data
    return owner.value !== null && current ? { level: current.level, displayName: title(current.level, current.tiers) } : null
  })
  return { identity }
}
