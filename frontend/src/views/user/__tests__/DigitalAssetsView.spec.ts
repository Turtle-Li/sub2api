import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { clearStudioSession } from '@/features/studio-ui/sessionCache'
import DigitalAssetsView from '../DigitalAssetsView.vue'

const auth = vi.hoisted(() => ({ user: { id: 1 } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))

const {
  listPersonal,
  createPersonal,
  shareToTeam,
  unshareFromTeam,
  deleteAsset,
  listEphemeral,
  promoteEphemeral,
  showSuccess,
  showError,
} = vi.hoisted(() => ({
  listPersonal: vi.fn(),
  createPersonal: vi.fn(),
  shareToTeam: vi.fn(),
  unshareFromTeam: vi.fn(),
  deleteAsset: vi.fn(),
  listEphemeral: vi.fn(),
  promoteEphemeral: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('@/api/digitalAsset', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/digitalAsset')>()
  return {
    ...actual,
    digitalAssetAPI: {
      listPersonal,
      createPersonal,
      shareToTeam,
      unshareFromTeam,
      deleteAsset,
      listEphemeral,
      promoteEphemeral,
      updateAsset: vi.fn(),
      uploadItem: vi.fn(),
      deleteItem: vi.fn(),
      fetchItemBlobUrl: vi.fn(),
    },
  }
})

vi.mock('@/api/team', () => ({
  teamAPI: {
    deleteUserCustomVoice: vi.fn(),
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess,
    showError,
  }),
}))

it('reserves both quota cards, then reuses them only for the same account', async () => {
  const open = () => mount(DigitalAssetsView, {
    global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: true, BaseDialog: true } },
  })
  const first = open()
  expect(first.findAll('.cc-quota-strip[aria-hidden] .cc-quota-card')).toHaveLength(2)
  await flushPromises()
  first.unmount()
  listPersonal.mockReturnValue(new Promise(() => {}))
  const warm = open()
  expect(warm.get('.cc-quota-strip').text()).toContain('256.0 MB / 2 GB')
  expect(listPersonal).toHaveBeenCalledTimes(2)
  warm.unmount()
  auth.user.id = 2
  const other = open()
  expect(other.findAll('.cc-quota-strip[aria-hidden] .cc-quota-card')).toHaveLength(2)
  other.unmount()
})

beforeEach(() => {
  clearStudioSession()
  auth.user.id = 1
  vi.clearAllMocks()
  listPersonal.mockResolvedValue({
    space: 'personal',
    items: [
      {
        id: 'da_v_voice1',
        asset_type: 'voice',
        owner_space: 'personal',
        owner_user_id: 89,
        access_scope: 'personal',
        can_manage: true,
        can_share: true,
        name: '我的个人解说声纹',
        description: '个人空间声纹',
        tags: ['旁白'],
        status: 'ready',
        source_kind: 'custom_voice',
        source_ref_id: 'cv_voice1',
        spec: { target_model: 'qwen-audio-3.1-tts-plus', provider: 'dashscope' },
        shares: [],
        created_at: '2026-12-20T10:00:00Z',
        updated_at: '2026-12-20T10:00:00Z',
      },
    ],
    shareable_teams: [{ team_id: 2, team_name: '众妙文化', role: 'owner' }],
    type_counts: {
      voice: 1,
      character_turnaround: 0,
      digital_human_plate: 0,
    },
    types: [],
    storage_quota: {
      space: 'personal',
      membership_level: 2,
      base_quota_mb: 2048,
      membership_quota_mb: 2048,
      effective_quota_mb: 2048,
      quota_bytes: 2048 * 1024 * 1024,
      used_bytes: 256 * 1024 * 1024,
      digital_asset_bytes: 64 * 1024 * 1024,
      ephemeral_bytes: 192 * 1024 * 1024,
      remaining_bytes: 1792 * 1024 * 1024,
      retention_days: 14,
      persistent_count: 1,
      max_persistent_assets: 15,
      disabled: false,
      storage_enabled: true,
    },
  })
  listEphemeral.mockResolvedValue({
    membership_level: 2,
    retention_days: 14,
    total_bytes: 24 * 1024 * 1024,
    counts: { image: 1, video: 1, tts: 0, bgm: 0 },
    items: [
      {
        kind: 'video',
        source_kind: 'video_studio',
        source_id: 'vid_job_99',
        title: '口播数字人测试底片',
        model: 'seedance-2.5',
        mime_type: 'video/mp4',
        byte_size: 20 * 1024 * 1024,
        status: 'completed',
        can_promote: true,
        studio_path: '/video-studio',
        created_at: '2026-12-20T09:00:00Z',
        expires_at: '2027-01-03T09:00:00Z',
      },
    ],
  })
})

describe('DigitalAssetsView (Personal Space)', () => {
  it('renders personal assets and lets the owner share a personal voice to their active team', async () => {
    shareToTeam.mockResolvedValue({
      id: 1,
      team_id: 2,
      team_name: '众妙文化',
      shared_by_user_id: 89,
      permission: 'use',
      created_at: '2026-12-20T10:10:00Z',
    })

    const wrapper = mount(DigitalAssetsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: { props: ['to'], template: '<a><slot /></a>' },
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    expect(wrapper.text()).toContain('个人数字资产')
    expect(wrapper.text()).toContain('我的个人解说声纹')
    expect(wrapper.text()).toContain('仅本人可用')
    expect(wrapper.get('[data-test="personal-storage-quota-bar"]').text()).toContain('个人会员 Lv.2')
    expect(wrapper.get('[data-test="personal-storage-quota-bar"]').text()).toContain('256.0 MB / 2 GB')

    await wrapper.get('[data-test="share-asset-btn-da_v_voice1"]').trigger('click')
    expect(wrapper.text()).toContain('众妙文化')

    await wrapper.get('[data-test="toggle-share-team-2"]').trigger('click')
    await flushPromises()

    expect(shareToTeam).toHaveBeenCalledWith('da_v_voice1', 2)
    expect(showSuccess).toHaveBeenCalled()
  })

  it('creates a personal character_turnaround asset archive', async () => {
    createPersonal.mockResolvedValue({ id: 'da_ct_new1' })

    const wrapper = mount(DigitalAssetsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: { props: ['to'], template: '<a><slot /></a>' },
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    await wrapper.get('[data-test="open-create-personal-asset-btn"]').trigger('click')
    await wrapper.get('[data-test="create-asset-name-input"]').setValue('品牌主播小夏三视图')
    await wrapper.get('#personal-asset-create-form').trigger('submit')
    await flushPromises()

    expect(createPersonal).toHaveBeenCalledWith({
      asset_type: 'character_turnaround',
      name: '品牌主播小夏三视图',
      description: '',
      tags: [],
    })
  })

  it('switches to ephemeral cloud tab and promotes a generated video to persistent digital human plate', async () => {
    promoteEphemeral.mockResolvedValue({ id: 'da_dh_promoted1' })

    const wrapper = mount(DigitalAssetsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: { props: ['to'], template: '<a><slot /></a>' },
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()
    expect(wrapper.get('[data-test="personal-persistent-count-bar"]').text()).toContain('1 / 15 个')

    await wrapper.get('[data-test="space-tier-ephemeral"]').trigger('click')
    await flushPromises()

    expect(listEphemeral).toHaveBeenCalled()
    expect(wrapper.get('[data-test="ephemeral-row-vid_job_99"]').text()).toContain('口播数字人测试底片')

    await wrapper.get('[data-test="promote-ephemeral-btn-vid_job_99"]').trigger('click')
    await wrapper.get('[data-test="promote-asset-name-input"]').setValue('万能数字人底片-小夏')
    await wrapper.get('#promote-ephemeral-form').trigger('submit')
    await flushPromises()

    expect(promoteEphemeral).toHaveBeenCalledWith({
      source_kind: 'video_studio',
      source_id: 'vid_job_99',
      target_asset_type: 'digital_human_plate',
      name: '万能数字人底片-小夏',
      description: '',
      target_space: 'personal',
      team_id: undefined,
    })
    expect(showSuccess).toHaveBeenCalled()
  })
})
