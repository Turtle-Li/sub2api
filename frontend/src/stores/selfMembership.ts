import { computed, ref, shallowRef, watch } from 'vue'
import { defineStore } from 'pinia'
import { useEventListener } from '@vueuse/core'
import { membershipAPI, onMembershipChanged } from '@/api/membership'
import { getStoredUserID } from '@/api/tokenRefresh'
import { membershipLevels, type Membership } from '@/types/membership'
import { useAuthStore } from './auth'

const FRESH_MS = 60_000
const FAILURE_COOLDOWN_MS = 15_000

/** One memory-only snapshot of /user/membership, shared by the shell and personal views. */
export const useSelfMembershipStore = defineStore('selfMembership', () => {
  const auth = useAuthStore()
  const account = computed(() => auth.isAuthenticated ? auth.user?.id ?? null : null)
  const sessionMismatch = ref(false)
  const owner = computed(() => sessionMismatch.value ? null : account.value)
  const data = shallowRef<Membership | null>(null)
  const loading = ref(false)
  const failed = ref(false)
  const revision = ref(0)
  let pending: Promise<void> | null = null
  let validUntil = 0

  function invalidate() {
    pending = null
    validUntil = 0
    data.value = null
    loading.value = failed.value = false
    revision.value++
  }
  watch(owner, invalidate, { flush: 'sync' })
  watch(account, () => { sessionMismatch.value = false }, { flush: 'sync' })
  // Another tab can sign out/switch before this tab receives its next auth profile.
  useEventListener('storage', (event: StorageEvent) => {
    if (event.key !== null && event.key !== 'auth_token' && event.key !== 'auth_user') return
    if (event.storageArea && event.storageArea !== localStorage) return
    sessionMismatch.value = !localStorage.getItem('auth_token') || getStoredUserID() !== account.value
  })
  // createEventHook removes the listener when this store's scope is disposed.
  onMembershipChanged(target => {
    if (owner.value !== null && (target === 'catalog' || target === owner.value)) invalidate()
  })

  function read(id: number, fresh = false): Promise<void> {
    if (id !== owner.value) return Promise.resolve()
    if (pending) return pending
    if (!fresh && Date.now() < validUntil) return Promise.resolve()
    const generation = revision.value
    loading.value = true
    failed.value = false
    pending = membershipAPI.mine(id).then(result => {
      if (generation !== revision.value) return
      if (!membershipLevels.includes(result?.level) || !Array.isArray(result.tiers)) {
        throw new Error('Invalid self membership')
      }
      data.value = result
      validUntil = Date.now() + FRESH_MS
    }).catch(() => {
      if (generation !== revision.value) return
      data.value = null // No invented default tier or stale title after a failed read.
      failed.value = true
      validUntil = Date.now() + FAILURE_COOLDOWN_MS
    }).finally(() => {
      if (generation === revision.value) { pending = null; loading.value = false }
    })
    return pending
  }
  return { owner, data, loading, failed, revision, read }
})
