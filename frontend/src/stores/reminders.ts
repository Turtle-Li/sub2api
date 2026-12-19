import { defineStore, getActivePinia } from 'pinia'
import { computed, ref } from 'vue'
import { remindersAPI, type PendingRemindersSummary } from '@/api/reminders'

const REFRESH_THROTTLE_MS = 30_000

function emptySummary(): PendingRemindersSummary {
  return {
    total: 0,
    items: [],
    by_path: {},
    team: {
      total: 0,
      by_team_id: {},
    },
    admin: {
      total: 0,
      pending_invoice_requests: 0,
      pending_support_kb_gaps: 0,
    },
  }
}

export const useReminderStore = defineStore('reminders', () => {
  const summary = ref<PendingRemindersSummary>(emptySummary())
  const loading = ref(false)
  const lastFetchedAt = ref(0)
  let inFlight: Promise<PendingRemindersSummary> | null = null

  const totalCount = computed(() => summary.value.total || 0)
  const teamTotalCount = computed(() => summary.value.team?.total || 0)
  const adminTotalCount = computed(() => summary.value.admin?.total || 0)
  const pendingInvoiceCount = computed(() => summary.value.admin?.pending_invoice_requests || 0)
  const pendingSupportGapCount = computed(() => summary.value.admin?.pending_support_kb_gaps || 0)

  function getPathCount(path?: string | null): number {
    if (!path) return 0
    return Number(summary.value.by_path?.[path] || 0)
  }

  function getTeamPendingCount(teamId?: number | null): number {
    if (!teamId) return 0
    const entry = summary.value.team?.by_team_id?.[String(teamId)]
    return Number(entry?.total || 0)
  }

  function getTeamVoicePendingCount(teamId?: number | null): number {
    if (!teamId) return 0
    const entry = summary.value.team?.by_team_id?.[String(teamId)]
    return Number(entry?.pending_voice_requests || 0)
  }

  async function fetchSummary(force = false): Promise<PendingRemindersSummary> {
    const now = Date.now()
    if (!force && lastFetchedAt.value > 0 && now - lastFetchedAt.value < REFRESH_THROTTLE_MS) {
      return summary.value
    }
    if (inFlight) {
      return inFlight
    }
    loading.value = true
    inFlight = remindersAPI
      .getSummary()
      .then((data) => {
        if (data && typeof data === 'object') {
          summary.value = {
            total: Number(data.total || 0),
            items: Array.isArray(data.items) ? data.items : [],
            by_path: data.by_path || {},
            team: {
              total: Number(data.team?.total || 0),
              by_team_id: data.team?.by_team_id || {},
            },
            admin: {
              total: Number(data.admin?.total || 0),
              pending_invoice_requests: Number(data.admin?.pending_invoice_requests || 0),
              pending_support_kb_gaps: Number(data.admin?.pending_support_kb_gaps || 0),
            },
          }
          lastFetchedAt.value = Date.now()
        }
        return summary.value
      })
      .catch(() => summary.value)
      .finally(() => {
        loading.value = false
        inFlight = null
      })
    return inFlight
  }

  function reset(): void {
    summary.value = emptySummary()
    lastFetchedAt.value = 0
  }

  return {
    summary,
    loading,
    lastFetchedAt,
    totalCount,
    teamTotalCount,
    adminTotalCount,
    pendingInvoiceCount,
    pendingSupportGapCount,
    getPathCount,
    getTeamPendingCount,
    getTeamVoicePendingCount,
    fetchSummary,
    reset,
  }
})

export function tryUseReminderStore() {
  const activePinia = getActivePinia()
  if (!activePinia) return null
  try {
    return useReminderStore(activePinia)
  } catch {
    return null
  }
}
