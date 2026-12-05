import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhTeam from '@/i18n/locales/zh/fork/team'
import {
  buildInviteShareUrl,
  computeBudgetState,
  extractTeamErrorMessage,
  formatCacheHitRate,
} from '../utils'
import BudgetProgressBar from '../components/BudgetProgressBar.vue'

const { apiClientMock } = vi.hoisted(() => ({
  apiClientMock: {
    get: vi.fn(),
    post: vi.fn(),
    patch: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
}))

vi.mock('@/api/client', () => ({
  apiClient: apiClientMock,
}))

import { adminTeamAPI, teamAPI } from '@/api/team'

describe('team-workspace utils', () => {
  it('computes budget tones accurately for unlimited, normal, warning, and danger', () => {
    expect(computeBudgetState(12, 0, 80)).toMatchObject({ hasCap: false, tone: 'neutral' })
    expect(computeBudgetState(50, 100, 80)).toMatchObject({ hasCap: true, percent: 50, tone: 'normal' })
    expect(computeBudgetState(80, 100, 80)).toMatchObject({ hasCap: true, percent: 80, tone: 'warning' })
    expect(computeBudgetState(125, 100, 80)).toMatchObject({ hasCap: true, clampedPercent: 100, tone: 'danger' })
  })

  it('formats weighted cache hit rate safely without dividing by zero', () => {
    expect(formatCacheHitRate(null)).toBe('—')
    expect(formatCacheHitRate(undefined)).toBe('—')
    expect(formatCacheHitRate(0.752)).toBe('75.2%')
  })

  it('places invitation tokens in URL hash fragment instead of path or query', () => {
    const shareUrl = buildInviteShareUrl('secret+token/123')
    expect(shareUrl).toContain('/teams/join#token=')
    expect(shareUrl).not.toContain('?token=')
  })

  it('maps team-specific export and feature error reasons to readable Chinese messages', () => {
    expect(extractTeamErrorMessage({ reason: 'TEAM_EXPORT_BUSY' })).toContain('正在导出')
    expect(extractTeamErrorMessage({ reason: 'TEAM_EXPORT_TOO_LARGE' })).toContain('50,000')
    expect(extractTeamErrorMessage({ reason: 'TEAM_WORKSPACE_DISABLED' })).toContain('尚未开启')
  })
})

describe('teamAPI & adminTeamAPI contract', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('sends Idempotency-Key header and skipAuthReplay on personal transfer-in', async () => {
    apiClientMock.post.mockResolvedValueOnce({ data: { id: 1, amount: 100 } })
    await teamAPI.transferIn(7, { amount: 100, acknowledge_non_refundable: true }, 'idem-123')
    expect(apiClientMock.post).toHaveBeenCalledWith(
      '/teams/7/wallet/transfer-in',
      { amount: 100, acknowledge_non_refundable: true },
      { headers: { 'Idempotency-Key': 'idem-123' }, skipAuthReplay: true }
    )
  })

  it('does not send empty body for body-less member freeze and team archive calls', async () => {
    apiClientMock.post.mockResolvedValue({ data: { ok: true } })
    await teamAPI.freezeMember(7, 42)
    await teamAPI.archiveTeam(7)
    expect(apiClientMock.post).toHaveBeenNthCalledWith(1, '/teams/7/members/42/freeze')
    expect(apiClientMock.post).toHaveBeenNthCalledWith(2, '/teams/7/archive')
  })

  it('passes invitation tokens only in POST JSON body', async () => {
    apiClientMock.post.mockResolvedValueOnce({ data: { team_id: 7, team_name: 'Alpha' } })
    await teamAPI.previewInvitation('tok-secret')
    expect(apiClientMock.post).toHaveBeenCalledWith('/teams/invitations/preview', { token: 'tok-secret' })
  })

  it('extracts filename on CSV export and parses JSON Blob errors on busy conflict', async () => {
    const csvBlob = new Blob(['id,model\n1,gpt-5\n'], { type: 'text/csv' })
    apiClientMock.get.mockResolvedValueOnce({
      data: csvBlob,
      headers: { 'content-disposition': 'attachment; filename="team-usage.csv"' },
    })
    const res = await teamAPI.exportReportCsv(7, { start_at: '2026-12-01T00:00:00Z', end_at: '2026-12-04T00:00:00Z' })
    expect(res.filename).toBe('team-usage.csv')
    expect(res.blob).toBe(csvBlob)

    const errBlob = new Blob([JSON.stringify({ code: 409, reason: 'TEAM_EXPORT_BUSY', message: 'busy' })], {
      type: 'application/json',
    })
    apiClientMock.get.mockRejectedValueOnce({ response: { status: 409, data: errBlob } })
    await expect(
      teamAPI.exportReportCsv(7, { start_at: '2026-12-01T00:00:00Z', end_at: '2026-12-04T00:00:00Z' })
    ).rejects.toMatchObject({ reason: 'TEAM_EXPORT_BUSY' })
  })

  it('sends admin wallet adjust payload with skipAuthReplay', async () => {
    apiClientMock.post.mockResolvedValueOnce({ data: { id: 9, amount: 500 } })
    await adminTeamAPI.adjustWallet(7, {
      amount: 500,
      reason: 'WeChat direct transfer',
      idempotency_key: 'adj-1',
      paid_amount: 450,
      bonus_amount: 50,
    })
    expect(apiClientMock.post).toHaveBeenCalledWith(
      '/admin/teams/7/wallet/adjust',
      {
        amount: 500,
        reason: 'WeChat direct transfer',
        idempotency_key: 'adj-1',
        paid_amount: 450,
        bonus_amount: 50,
      },
      { skipAuthReplay: true }
    )
  })
})

describe('BudgetProgressBar component', () => {
  it('renders warning tone when utilization crosses alert threshold', () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const wrapper = mount(BudgetProgressBar, {
      props: { label: '日预算', spent: 85, cap: 100, alertThresholdPct: 80 },
      global: { plugins: [i18n] },
    })
    expect(wrapper.text()).toContain('85%')
    expect(wrapper.find('.bg-amber-500').exists()).toBe(true)
  })
})
