import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import DigitalAssetsAdminView from '../DigitalAssetsAdminView.vue'

const {
  getOverview,
  listUsers,
  updateUserPolicy,
  listTeams,
  updateTeamPolicy,
  stepUpRun,
  showSuccess,
  showError,
} = vi.hoisted(() => ({
  getOverview: vi.fn(),
  listUsers: vi.fn(),
  updateUserPolicy: vi.fn(),
  listTeams: vi.fn(),
  updateTeamPolicy: vi.fn(),
  stepUpRun: vi.fn((fn: () => Promise<unknown>) => fn()),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('@/api/digitalAsset', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/digitalAsset')>()
  return {
    ...actual,
    adminDigitalAssetAPI: {
      getOverview,
      listUsers,
      updateUserPolicy,
      listTeams,
      updateTeamPolicy,
    },
  }
})

vi.mock('@/composables/useStepUp', () => ({
  useStepUp: () => ({
    visible: { value: false },
    blockedReason: { value: '' },
    run: stepUpRun,
  }),
  isStepUpCancelled: () => false,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess,
    showError,
  }),
}))

beforeEach(() => {
  vi.clearAllMocks()
  getOverview.mockResolvedValue({
    total_persistent_assets: 42,
    personal_assets: 30,
    team_assets: 12,
    active_shares: 6,
    by_type: {
      voice: 10,
      character_turnaround: 12,
      digital_human_plate: 8,
      audio_asset: 7,
      reference_media: 5,
    },
    persistent_bytes: 512 * 1024 * 1024,
    ephemeral_bytes: 2 * 1024 * 1024 * 1024,
    restricted_users: 1,
    restricted_teams: 0,
  })
  listUsers.mockResolvedValue([
    {
      user_id: 89,
      username: 'alice',
      email: 'alice@example.com',
      membership_level: 2,
      persistent_count: 6,
      voice_count: 2,
      turnaround_count: 2,
      digital_human_count: 1,
      audio_asset_count: 1,
      reference_media_count: 0,
      persistent_bytes: 128 * 1024 * 1024,
      ephemeral_bytes: 300 * 1024 * 1024,
      effective_storage_quota_mb: 2048,
      effective_max_persistent_assets: 15,
      disabled: false,
      disabled_reason: '',
    },
  ])
  listTeams.mockResolvedValue([
    {
      team_id: 7,
      team_name: '众妙文化',
      team_status: 'active',
      membership_level: 3,
      persistent_count: 8,
      voice_count: 3,
      turnaround_count: 2,
      digital_human_count: 2,
      audio_asset_count: 1,
      reference_media_count: 0,
      shared_in_count: 4,
      persistent_bytes: 256 * 1024 * 1024,
      base_storage_quota_mb: 1024,
      effective_storage_quota_mb: 4096,
      base_max_persistent_assets: 15,
      effective_max_persistent_assets: 30,
      assets_disabled: false,
    },
  ])
})

describe('DigitalAssetsAdminView (Privacy-Preserving Governance)', () => {
  it('renders aggregate metadata only and submits step-up user restriction policy', async () => {
    updateUserPolicy.mockResolvedValue({ ok: true })

    const wrapper = mount(DigitalAssetsAdminView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TotpStepUpDialog: true,
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    expect(wrapper.get('[data-test="admin-assets-privacy-banner"]').text()).toContain('不提供也不展示')
    expect(wrapper.get('[data-test="admin-assets-overview"]').text()).toContain('42')
    expect(wrapper.get('[data-test="admin-user-row-89"]').text()).toContain('alice')

    await wrapper.get('[data-test="edit-user-policy-btn-89"]').trigger('click')
    await wrapper.get('[data-test="user-policy-disabled-checkbox"]').setValue(true)
    await wrapper.get('[data-test="user-policy-reason-input"]').setValue('检测到异常高频上传')
    await wrapper.get('[data-test="user-policy-max-persistent-input"]').setValue('5')
    await wrapper.get('#admin-user-policy-form').trigger('submit')
    await flushPromises()

    expect(stepUpRun).toHaveBeenCalled()
    expect(updateUserPolicy).toHaveBeenCalledWith(89, {
      disabled: true,
      disabled_reason: '检测到异常高频上传',
      max_persistent_assets: 5,
      clear_storage_quota_mb: true,
    })
    expect(showSuccess).toHaveBeenCalled()
  })
})
