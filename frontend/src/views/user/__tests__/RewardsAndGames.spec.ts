import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zhRewards from '@/i18n/locales/zh/fork/rewards'
import enRewards from '@/i18n/locales/en/fork/rewards'
import zhMembership from '@/i18n/locales/zh/fork/membership'
import enMembership from '@/i18n/locales/en/fork/membership'
import AppHeader from '@/components/layout/AppHeader.vue'
import { resetCardAlbumCache } from '@/composables/useCardAlbumCache'
import { resetGamesHubCache } from '@/composables/useGamesHubCache'
import { invalidateRewardChallenge } from '@/utils/rewardChallengeCache'
import RewardsView from '../RewardsView.vue'
import GamesHubView from '../GamesHubView.vue'
import CardCollectionView from '../CardCollectionView.vue'
import ComputeFarmGame from '@/components/games/ComputeFarmGame.vue'
import RewardsAdminView from '../../admin/RewardsAdminView.vue'
import type {
  AdminRewardsConfigResponse,
  AdminRewardsStats,
  CardsOverview,
  FarmOverview,
  LotteryOverview,
  MinigamesOverview,
  RewardsOverview,
} from '@/types/rewards'

const mockOverview: RewardsOverview = {
  enabled: true,
  checkin_enabled: true,
  lottery_enabled: true,
  farm_enabled: true,
  minigames_enabled: true,
  timezone: 'Asia/Shanghai',
  eligibility: {
    eligible: false,
    reason: 'RECHARGE_OR_LEVEL_REQUIRED',
    current_recharged: 20,
    min_total_recharged: 50,
    current_level: 0,
    min_membership_level: 1,
    match_mode: 'or',
  },
  membership: {
    level: 2,
    display_name: '黄金',
    multiplier_bps: 13000,
    multiplier_percent: 130,
    unlocked_plots: 6,
    monthly_makeup_limit: 1,
    monthly_makeup_used: 0,
  },
  bonus_balance: {
    total_remaining: 0.85,
    max_active_limit: 5,
    expire_weeks_after_bucket: 1,
    current_bucket_key: '2026-W49',
    current_bucket_expires_at: '2026-12-13T16:00:00Z',
    active_buckets: [
      {
        id: 101,
        bucket_key: '2026-W48',
        granted_amount: 0.5,
        remaining_amount: 0.3,
        expires_at: '2026-12-06T16:00:00Z',
        status: 'active',
      },
      {
        id: 102,
        bucket_key: '2026-W49',
        granted_amount: 0.55,
        remaining_amount: 0.55,
        expires_at: '2026-12-13T16:00:00Z',
        status: 'active',
      },
    ],
  },
  checkin: {
    today_date: '2026-12-02',
    checked_in_today: false,
    cycle_day: 3,
    cycle_days: 7,
    current_streak: 3,
    longest_streak: 10,
    total_checkins: 18,
    reward_mode: 'random_range',
    estimated_min_credit: 0.065,
    estimated_max_credit: 0.195,
    streak_bonus_credit: 0.2,
    streak_bonus_lottery_tickets: 1,
    daily_water_drops: 1,
    recent_records: [],
  },
  wallet: {
    lottery_tickets: 2,
    farm_coins: 180,
    water_drops: 4,
    seed_inventory: { cache_lotus: 1 },
  },
  captcha: {
    required: true,
    provider_configured: true,
  },
  minigame_daily_claimed: false,
}

const mockLottery: LotteryOverview = {
  enabled: true,
  tickets: 2,
  daily_draws_used: 0,
  daily_draw_limit: 10,
  prizes: [
    { id: 'bonus_small', name: '小额算力包', type: 'bonus_credit', amount: 0.15, probability_percent: 60 },
    { id: 'coins', name: '丰收算力果', type: 'farm_coins', amount: 120, probability_percent: 40 },
  ],
  recent_records: [],
}

const mockFarm: FarmOverview = {
  enabled: true,
  eligible: true,
  unlocked_plots: 6,
  water_speedup_percent: 20,
  daily_pest_clears_used: 0,
  daily_pest_clear_limit: 5,
  pest_clear_coins: 5,
  server_time: '2026-12-02T03:00:00Z',
  plots: [
    { plot_index: 0, unlocked: true, crop_key: 'flash_sprout', watered: false, pest_active: false, ready: true },
    { plot_index: 1, unlocked: true, crop_key: 'sonnet_berry', watered: true, pest_active: false, ready: false },
  ],
  crops: [],
  exchange_items: [],
  wallet: mockOverview.wallet,
}

const mockMinigames: MinigamesOverview = {
  enabled: true,
  daily_claim_enabled: true,
  daily_claimed_today: false,
  daily_reward_coins: 40,
  daily_reward_water_drops: 1,
  daily_reward_bonus_credit: 0,
  thresholds: { turtle_run: 300, '2048': 256, minesweeper: 1 },
  records: [
    { game_key: 'turtle_run', best_score: 480, best_meta: {}, play_count: 3, last_played_at: '2026-12-02T02:00:00Z' },
  ],
}

const mockAdminConfig: AdminRewardsConfigResponse = {
  revision: 4,
  updated_at: '2026-12-02T02:00:00Z',
  captcha_status: { configured: true, active_provider: 'turnstile' },
  config: {
    enabled: true,
    checkin_enabled: true,
    lottery_enabled: true,
    farm_enabled: true,
    minigames_enabled: true,
    timezone: 'Asia/Shanghai',
    eligibility: { min_total_recharged: 50, min_membership_level: 1, match_mode: 'or' },
    anti_abuse: {
      require_captcha: true,
      min_challenge_delay_ms: 800,
      max_checkins_per_ip_daily: 3,
      max_active_bonus_balance: 5,
      daily_global_credit_budget: 200,
    },
    bonus_policy: { expire_weeks_after_bucket: 1 },
    checkin: {
      reward_mode: 'random_range',
      fixed_credit: 0.1,
      min_credit: 0.05,
      max_credit: 0.15,
      cycle_days: 7,
      streak_bonus_credit: 0.2,
      streak_bonus_lottery_tickets: 1,
      daily_water_drops: 1,
      level_multipliers_bps: [10000, 11500, 13000, 15000, 17500, 20000, 25000],
      monthly_makeup_protection_by_level: [0, 0, 1, 1, 2, 2, 3],
    },
    lottery: {
      daily_draw_limit: 10,
      prizes: [
        { id: 'p1', name: '小额包', type: 'bonus_credit', amount: 0.2, weight: 50, enabled: true },
        { id: 'p2', name: '算力果', type: 'farm_coins', amount: 100, weight: 50, enabled: true },
      ],
    },
    farm: {
      plots_by_level: [4, 5, 6, 7, 8, 9, 12],
      water_speedup_percent: 20,
      daily_pest_clear_limit: 5,
      pest_clear_coins: 5,
      crops: [],
      exchange_items: [],
    },
    minigames: {
      daily_claim_enabled: true,
      daily_reward_coins: 40,
      daily_reward_water_drops: 1,
      daily_reward_bonus_credit: 0,
      thresholds: { turtle_run: 300, '2048': 256, minesweeper: 1 },
    },
  },
}

const mockAdminStats: AdminRewardsStats = {
  today_date: '2026-12-02',
  today_issued_credit: 12.4,
  daily_global_credit_budget: 200,
  active_bonus_pool_total: 88.5,
  active_bonus_user_count: 24,
  expired_last_7d_credit: 19.2,
  today_checkin_count: 35,
  today_lottery_draws: 6,
  today_farm_exchanges: 4,
  today_minigame_claims: 9,
}

const { authState, appState, routeState, rewardsApiMock } = vi.hoisted(() => ({
  authState: {
    user: {
      id: 7,
      username: 'tester',
      email: 'tester@example.com',
      role: 'admin',
      balance: 10,
      frozen_balance: 2,
      bonus_balance: 0.85,
      bonus_balance_buckets: [
        { id: 102, bucket_key: '2026-W49', granted_amount: 0.55, remaining_amount: 0.55, expires_at: '2026-12-13T16:00:00Z' },
        { id: 101, bucket_key: '2026-W48', granted_amount: 0.5, remaining_amount: 0.3, expires_at: '2026-12-06T16:00:00Z' },
      ],
      avatar_url: '',
    },
    isAdmin: true,
    isSimpleMode: false,
    logout: vi.fn(),
    refreshUser: vi.fn().mockResolvedValue(undefined),
  },
  appState: {
    contactInfo: '',
    docUrl: '',
    cachedPublicSettings: null,
    toggleMobileSidebar: vi.fn(),
    showError: vi.fn(),
    showSuccess: vi.fn(),
  },
  routeState: {
    name: 'Rewards',
    path: '/rewards',
    params: {},
    meta: { title: '福利签到' },
  },
  rewardsApiMock: {
    getOverview: vi.fn(),
    getLottery: vi.fn(),
    getCredits: vi.fn(),
    createChallenge: vi.fn(),
    checkin: vi.fn(),
    getFarm: vi.fn(),
    plantFarm: vi.fn(),
    waterFarm: vi.fn(),
    harvestFarm: vi.fn(),
    clearFarmPest: vi.fn(),
    getMinigames: vi.fn(),
    getCards: vi.fn(),
    markCardsSeen: vi.fn(),
    openCardPack: vi.fn(),
    salvageCards: vi.fn(),
    upgradeCardHolo: vi.fn(),
    updateCardShowcase: vi.fn(),
    getAdminConfig: vi.fn(),
    getAdminStats: vi.fn(),
    getAdminBuckets: vi.fn(),
    publishAdminConfig: vi.fn(),
  },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => appState,
  useAuthStore: () => authState,
  useOnboardingStore: () => ({ replay: vi.fn() }),
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))

vi.mock('@/composables/useShellMembership', async () => {
  const { computed } = await import('vue')
  return { useShellMembership: () => ({ identity: computed(() => null) }) }
})

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-router')>()
  return {
    ...actual,
    useRoute: () => routeState,
    useRouter: () => ({ push: vi.fn() }),
  }
})

vi.mock('@/api/rewards', () => ({
  onRewardsChanged: () => ({ off: vi.fn() }),
  notifyRewardsChanged: vi.fn(),
  rewardsAPI: rewardsApiMock,
}))

enableAutoUnmount(afterEach)

const makeI18n = () =>
  createI18n({
    legacy: false,
    locale: 'zh',
    messages: {
      zh: {
        rewards: zhRewards,
        membership: zhMembership,
        common: {
          toggleMenu: '切换菜单',
          userMenu: '用户菜单',
          balance: '余额',
          availableBalance: '可用余额',
          permanentBalance: '永久余额',
          bonusBalance: '限时免费余额',
          bonusBalanceShort: '赠额',
          bonusBalanceScopeHint: '可用于对话与生图，按过期时间优先扣除，不可用于视频生成',
          bonusPriorityFirst: '优先扣除',
          bonusExpiresAt: '{time} 过期',
          frozenBalance: '冻结金额',
          totalBalance: '总余额',
          contactSupport: '联系客服',
          saving: '保存中...',
          unknownError: '未知错误',
        },
        nav: { docs: '文档', channelStatus: '状态', modelPlaza: '广场', profile: '资料', apiKeys: '密钥', logout: '退出' },
        admin: { users: { roles: { user: '用户', admin: '管理员' } } },
        onboarding: { restartTour: '重新引导' },
      },
      en: { rewards: enRewards, membership: enMembership },
    },
  })

describe('Rewards, Weekly Bonus Balance & Mini Games UI', () => {
  beforeEach(() => {
    invalidateRewardChallenge()
    resetCardAlbumCache()
    resetGamesHubCache()
    window.sessionStorage.clear()
    vi.clearAllMocks()
  })

  it('shows combined available balance and sorted weekly bonus buckets in AppHeader', () => {
    const wrapper = mount(AppHeader, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          RouterLink: RouterLinkStub,
          LocaleSwitcher: true,
          SubscriptionProgressMini: true,
          AnnouncementBell: true,
          Icon: true,
          MembershipBadge: true,
        },
      },
    })

    // 10 permanent + 0.85 bonus = $10.85 displayed in the pill; bonus pill is hidden by default (popover only)
    expect(wrapper.get('[data-test="header-balance-amount"]').text()).toBe('$10.85')
    expect(wrapper.find('[data-test="header-bonus-tag"]').exists()).toBe(false)

    const popoverText = wrapper.get('[data-test="header-balance-popover"]').text()
    expect(popoverText).toContain('永久余额')
    expect(popoverText).toContain('$10.00')
    expect(popoverText).toContain('2026-W48')
    expect(popoverText).toContain('2026-W49')
    expect(popoverText).toContain('优先扣除')
    expect(popoverText).toContain('不可用于视频生成')
    // Earliest bucket (W48) appears before W49
    expect(popoverText.indexOf('2026-W48')).toBeLessThan(popoverText.indexOf('2026-W49'))
    // Total balance = 10 + 0.85 + 2 = $12.85
    expect(popoverText).toContain('$12.85')
  })

  it('renders RewardsView with tier multiplier, eligibility notice and weekly buckets', async () => {
    rewardsApiMock.getOverview.mockResolvedValue(mockOverview)
    rewardsApiMock.getLottery.mockResolvedValue(mockLottery)
    rewardsApiMock.getCredits.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 10 })

    const wrapper = mount(RewardsView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
          MembershipBadge: true,
          RewardCaptchaModal: true,
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('h1').text()).toBe('签到')
    expect(wrapper.get('[data-test="rewards-bonus-total"]').text()).toBe('$0.85')
    expect(wrapper.find('[data-test="rewards-eligibility-banner"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('130%')
    expect(wrapper.text()).toContain('2026-W48')
    expect((wrapper.get('[data-test="rewards-checkin-btn"]').element as HTMLButtonElement).disabled).toBe(true)
    // Lucky wheel hides probability percentages and credit amounts
    const wheelSection = wrapper.get('[data-test="rewards-lucky-wheel-section"]')
    expect(wheelSection.find('[data-test="lucky-wheel-disc"]').exists()).toBe(true)
    expect(wheelSection.text()).not.toContain('%')
    expect(wheelSection.text()).not.toContain('$0.15')
    // Ledger shows auto-prune retention window hint
    expect(wrapper.get('[data-test="rewards-ledger-retention-hint"]').text()).toContain('30')
  })

  async function mountEligibleRewards(captchaRequired = false) {
    const overview = {
      ...mockOverview,
      eligibility: { ...mockOverview.eligibility, eligible: true },
      captcha: { required: captchaRequired, provider_configured: true },
    }
    rewardsApiMock.getOverview.mockResolvedValue(overview)
    rewardsApiMock.getLottery.mockResolvedValue(mockLottery)
    rewardsApiMock.getCredits.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 10 })
    rewardsApiMock.createChallenge.mockResolvedValue({ challenge_id: 'original', expires_in_seconds: 60, min_delay_ms: 0 })
    const wrapper = mount(RewardsView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
          MembershipBadge: true,
          RewardCaptchaModal: true,
        },
      },
    })
    await flushPromises()
    return wrapper
  }

  it('shares the rewards page challenge with the header dropdown', async () => {
    await mountEligibleRewards()
    const header = mount(AppHeader, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: { RouterLink: RouterLinkStub, LocaleSwitcher: true, SubscriptionProgressMini: true, AnnouncementBell: true, Icon: true, MembershipBadge: true },
      },
    })
    await header.get('button[aria-expanded]').trigger('click')
    await flushPromises()
    expect(header.find('[data-test="dropdown-quick-checkin-btn"]').exists()).toBe(true)
    expect(rewardsApiMock.createChallenge).toHaveBeenCalledOnce()
    expect(rewardsApiMock.createChallenge).toHaveBeenCalledWith('checkin')
  })

  it('retries an invalid silent proof once with a fresh challenge and no error toast', async () => {
    const wrapper = await mountEligibleRewards()
    rewardsApiMock.checkin.mockRejectedValueOnce({ code: 'INVALID_CHALLENGE' }).mockResolvedValueOnce({
      final_credit: 1, streak_bonus_credit: 0, card_drops: [], expires_at: '2026-12-13T15:59:59Z',
    })
    rewardsApiMock.createChallenge.mockResolvedValueOnce({ challenge_id: 'retry', min_delay_ms: 0, expires_in_seconds: 60 })
    rewardsApiMock.getOverview.mockResolvedValueOnce({ ...mockOverview, checkin: { ...mockOverview.checkin, checked_in_today: true } })
    await wrapper.get('[data-test="rewards-checkin-btn"]').trigger('click')
    await flushPromises()
    expect(rewardsApiMock.checkin.mock.calls).toEqual([[{ challenge_id: 'original' }], [{ challenge_id: 'retry' }]])
    expect(rewardsApiMock.createChallenge).toHaveBeenCalledTimes(2)
    expect(appState.showError).not.toHaveBeenCalled()
    expect(appState.showSuccess).toHaveBeenCalledOnce()
  })

  it.each(['RATE_LIMITED', 'INVALID_CHALLENGE'])('restores the button after %s and bounds retries', async (reason) => {
    const wrapper = await mountEligibleRewards()
    rewardsApiMock.checkin.mockRejectedValue({ reason, message: 'rejected' })
    const button = wrapper.get('[data-test="rewards-checkin-btn"]')
    await button.trigger('click')
    await flushPromises()
    const attempts = reason === 'INVALID_CHALLENGE' ? 2 : 1
    expect(rewardsApiMock.createChallenge).toHaveBeenCalledTimes(attempts)
    expect(rewardsApiMock.checkin).toHaveBeenCalledTimes(attempts)
    expect(appState.showError).toHaveBeenCalledOnce()
    expect(appState.showError).toHaveBeenCalledWith('rejected')
    expect(button.attributes('disabled')).toBeUndefined()
  })

  it('never replays an interactive captcha proof on INVALID_CHALLENGE', async () => {
    const wrapper = await mountEligibleRewards(true)
    rewardsApiMock.checkin.mockRejectedValueOnce({ reason: 'INVALID_CHALLENGE', message: 'expired' })
    await wrapper.get('[data-test="rewards-checkin-btn"]').trigger('click')
    const modal = wrapper.getComponent({ name: 'RewardCaptchaModal' })
    expect(modal.props('open')).toBe(true)
    modal.vm.$emit('confirmed', { challenge_id: 'modal', turnstile_token: 'solved' })
    await flushPromises()
    expect(rewardsApiMock.checkin).toHaveBeenCalledOnce()
    expect(rewardsApiMock.createChallenge).not.toHaveBeenCalled()
    expect(appState.showError).toHaveBeenCalledWith('expired')
  })

  it('supports frictionless one-click check-in without opening captcha modal when captcha is not required', async () => {
    const eligibleOverview = {
      ...mockOverview,
      eligibility: { ...mockOverview.eligibility, eligible: true, reason: '' },
      captcha: { required: false, provider_configured: false },
      checkin: {
        ...mockOverview.checkin,
        daily_bonus_mode: 'random_one',
        daily_bonus_items: [{ id: 'checkin_shards', name: '图鉴星屑', type: 'card_shards', amount: 8 }],
      },
    }
    rewardsApiMock.getOverview.mockResolvedValue(eligibleOverview)
    rewardsApiMock.getLottery.mockResolvedValue(mockLottery)
    rewardsApiMock.getCredits.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 10, retention_days: 30 })
    rewardsApiMock.createChallenge.mockResolvedValue({ challenge_id: 'ch-silent-1', expires_in_seconds: 60, min_delay_ms: 0 })
    rewardsApiMock.checkin.mockResolvedValue({
      checkin_date: '2026-12-02',
      cycle_day: 3,
      current_streak: 3,
      base_credit: 0.6,
      multiplier_bps: 13000,
      final_credit: 0.78,
      streak_bonus_credit: 0,
      bonus_lottery_tickets: 0,
      bonus_water_drops: 0,
      bonus_card_shards: 8,
      bonus_extra_items: [{ id: 'checkin_shards', name: '图鉴星屑', type: 'card_shards', amount: 8 }],
      used_makeup_protection: false,
      balance_capped: false,
      bucket_key: '2026-W49',
      expires_at: '2026-12-13T15:59:59Z',
      total_bonus_balance: 1.63,
      card_drops: [],
    })

    const wrapper = mount(RewardsView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
          MembershipBadge: true,
          RewardCaptchaModal: true,
        },
      },
    })
    await flushPromises()

    await wrapper.get('[data-test="rewards-checkin-btn"]').trigger('click')
    await flushPromises()

    expect(rewardsApiMock.checkin).toHaveBeenCalledWith({ challenge_id: 'ch-silent-1' })
    const modal = wrapper.findComponent({ name: 'RewardCaptchaModal' })
    expect(modal.props('open')).toBe(false)
  })

  it('renders independent GamesHubView with 4 game cards and no public leaderboard', async () => {
    rewardsApiMock.getOverview.mockResolvedValue(mockOverview)
    rewardsApiMock.getFarm.mockResolvedValue(mockFarm)
    rewardsApiMock.getMinigames.mockResolvedValue(mockMinigames)

    const wrapper = mount(GamesHubView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
        },
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="game-card-farm"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="game-card-turtle_run"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="game-card-2048"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="game-card-minesweeper"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('Best 480')
    expect(wrapper.text()).not.toContain('排行榜')
  })

  it('renders RewardsAdminView with KPIs and live expected lottery cost calculation', async () => {
    rewardsApiMock.getAdminConfig.mockResolvedValue(mockAdminConfig)
    rewardsApiMock.getAdminStats.mockResolvedValue(mockAdminStats)

    const wrapper = mount(RewardsAdminView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
        },
      },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('v4')
    expect(wrapper.text()).toContain('$12.40')
    expect(wrapper.text()).toContain('$88.50')
    // Publish button disabled until draft modified
    expect((wrapper.get('[data-test="admin-rewards-publish-btn"]').element as HTMLButtonElement).disabled).toBe(true)
  })

  it('renders CardCollectionView with recent drops notification, zero-img unowned slots, and shard workshop', async () => {
    const mockCardsOverview: CardsOverview = {
      enabled: true,
      catalog_revision: 5,
      card_assets_base_url: '',
      server_time: '2026-12-02T05:00:00Z',
      progress: {
        owned: 1,
        total: 2,
        percent: 50,
        holo_owned: 1,
        holo_percent: 50,
        by_rarity: {
          common: { owned: 0, total: 1 },
          rare: { owned: 0, total: 0 },
          epic: { owned: 0, total: 0 },
          legendary: { owned: 0, total: 0 },
          mythic: { owned: 1, total: 1 },
        },
      },
      series: [
        {
          series_key: 'arcade_relics',
          name: '摸鱼街机与龟壳圣物',
          sort_order: 50,
          enabled: true,
          owned: 1,
          total: 2,
          holo_owned: 1,
          percent: 50,
        },
      ],
      wallet: {
        shards: 360,
        unopened_packs: 0,
        salvageable_copies: 1,
        salvage_value: 500,
        salvage_by_rarity: {
          common: { copies: 0, shards: 0 },
          rare: { copies: 0, shards: 0 },
          epic: { copies: 0, shards: 0 },
          legendary: { copies: 0, shards: 0 },
          mythic: { copies: 1, shards: 500 },
        },
      },
      owned: {
        arcade_astral_turtle: {
          count: 2,
          total_obtained: 2,
          is_holo: true,
          holo_obtained_at: '2026-12-02T04:00:00Z',
          first_obtained_at: '2026-12-02T04:00:00Z',
          first_source: 'api_usage',
          first_source_detail: 'claude-opus-5-5',
          last_obtained_at: '2026-12-02T04:30:00Z',
        },
      },
      recent_drops: [
        {
          event_id: 901,
          card_id: 'arcade_astral_turtle',
          source: 'api_usage',
          source_detail: 'claude-opus-5-5',
          is_new: true,
          is_holo: true,
          is_new_holo: true,
          is_duplicate: false,
          shards_awarded: 0,
          is_unread: true,
          created_at: '2026-12-02T04:30:00Z',
        },
      ],
      unread_count: 1,
      last_seen_drop_id: 0,
      showcase_card_ids: ['arcade_astral_turtle'],
      pricing: {
        packs: {
          all: { enabled: true, cost_shards: 120 },
          series: { enabled: true, cost_shards: 180 },
          premium: { enabled: true, cost_shards: 600 },
        },
        max_open_quantity: 10,
        holo_upgrade_shards: { common: 100, rare: 250, epic: 600, legendary: 1500, mythic: 4000 },
        salvage_shards: { common: 10, rare: 25, epic: 60, legendary: 180, mythic: 500 },
      },
      odds: {
        holo_chance: 0.03,
        rarity: { common: 0.58, rare: 0.26, epic: 0.11, legendary: 0.042, mythic: 0.008 },
        premium_rarity: { epic: 0.72, legendary: 0.23, mythic: 0.05 },
        sources: [{ source: 'api_usage', description: '0.2% ~ 6.0%' }],
      },
      catalog: [
        {
          card_id: 'arcade_turtle_runner',
          series_key: 'arcade_relics',
          code: 'A-01',
          name: '像素小乌龟跑酷手',
          rarity: 'common',
          lore: '只要起跳时机刚刚好。',
          sources: ['minigame'],
          image_key: 'arcade_turtle_runner',
          image_version: 1,
          popout_mode: 'none',
          has_popout: false,
          sort_order: 501,
          enabled: true,
        },
        {
          card_id: 'arcade_astral_turtle',
          series_key: 'arcade_relics',
          code: 'A-15',
          name: '量子星穹玄武',
          rarity: 'mythic',
          lore: '12ms 内辟出唯一绿色星轨。',
          sources: ['minigame', 'lottery'],
          image_key: 'arcade_astral_turtle',
          image_version: 1,
          popout_mode: 'right',
          has_popout: true,
          sort_order: 515,
          enabled: true,
        },
      ],
    }

    rewardsApiMock.getCards.mockResolvedValue(mockCardsOverview)
    rewardsApiMock.markCardsSeen.mockResolvedValue({ last_seen_drop_id: 901, unread_count: 0 })

    const wrapper = mount(CardCollectionView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
        },
      },
    })
    await flushPromises()

    // Cards render in the unified smooth-scrolling binder grid (owned first, then rarity high-to-low)
    expect(wrapper.get('[data-test="cards-wallet-shards"]').text()).toContain('360')
    const binderGrid = wrapper.get('[data-test="cards-binder-grid"]')
    const slots = binderGrid.findAll('.album-card-slot')
    expect(slots.length).toBe(2)
    // Owned mythic card comes first ahead of the unowned common card regardless of sort_order
    expect(slots[0].attributes('data-card-id')).toBe('arcade_astral_turtle')
    expect(slots[1].attributes('data-card-id')).toBe('arcade_turtle_runner')
    // In the binder grid of 2 cards (1 owned + 1 unowned), only the owned card renders an <img>
    const binderImgs = binderGrid.findAll('img')
    expect(binderImgs.length).toBe(1)

    // Bookmark edge tab switches to Progress view
    await wrapper.get('[data-test="album-tab-progress"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="cards-progress-percent"]').text()).toContain('50.0%')

    // Bookmark edge tab switches to Recent Drops view with replay & mark-all-seen
    await wrapper.get('[data-test="album-tab-drops"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="cards-replay-btn"]').exists()).toBe(true)

    await wrapper.get('[data-test="cards-mark-seen-btn"]').trigger('click')
    await flushPromises()
    expect(rewardsApiMock.markCardsSeen).toHaveBeenCalledWith(901)

    // Independent Shop / Workshop modal trigger exists
    expect(wrapper.find('[data-test="cards-open-shop-btn"]').exists()).toBe(true)

    // Re-mounting the album reuses warm cache without refetching or flashing cold loading state
    const callsBeforeRemount = rewardsApiMock.getCards.mock.calls.length
    const secondMount = mount(CardCollectionView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
        },
      },
    })
    expect(secondMount.find('[data-test="cards-loading-spread"]').exists()).toBe(false)
    expect(secondMount.get('[data-test="cards-wallet-shards"]').text()).toContain('360')
    await flushPromises()
    expect(rewardsApiMock.getCards.mock.calls.length).toBe(callsBeforeRemount)

    // Showcase tab: clicking the already-spotlighted showcase pedestal opens 3D inspect modal
    await secondMount.get('[data-test="album-tab-showcase"]').trigger('click')
    await flushPromises()
    const pedestalBtn = secondMount.find('.showcase-pedestal.is-selected button')
    expect(pedestalBtn.exists()).toBe(true)
    await pedestalBtn.trigger('click')
    await flushPromises()
    expect(secondMount.findComponent({ name: 'CardInspectModal' }).exists()).toBe(true)
  })

  it('shows chapter ribbon and archival mystery ? slots while card album cold-loads without grey empty screen', async () => {
    let resolveCards!: (value: CardsOverview) => void
    const pending = new Promise<CardsOverview>((resolve) => {
      resolveCards = resolve
    })
    rewardsApiMock.getCards.mockReturnValueOnce(pending)

    const wrapper = mount(CardCollectionView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
        },
      },
    })

    // Immediately shows chapter names (e.g. 算力圣殿) and 8 archival '?' slots before API returns
    expect(wrapper.text()).toContain('算力圣殿')
    expect(wrapper.get('[data-test="cards-loading-spread"]').findAll('.album-mystery-slot').length).toBe(8)

    resolveCards({
      enabled: true,
      catalog_revision: 5,
      card_assets_base_url: '',
      server_time: '2026-12-02T05:00:00Z',
      progress: {
        owned: 0,
        total: 1,
        percent: 0,
        holo_owned: 0,
        holo_percent: 0,
        by_rarity: {
          common: { owned: 0, total: 1 },
          rare: { owned: 0, total: 0 },
          epic: { owned: 0, total: 0 },
          legendary: { owned: 0, total: 0 },
          mythic: { owned: 0, total: 0 },
        },
      },
      series: [
        {
          series_key: 'neural_pantheon',
          name: '算力圣殿',
          sort_order: 20,
          enabled: true,
          owned: 0,
          total: 1,
          holo_owned: 0,
          percent: 0,
        },
      ],
      wallet: {
        shards: 0,
        unopened_packs: 0,
        salvageable_copies: 0,
        salvage_value: 0,
        salvage_by_rarity: {
          common: { copies: 0, shards: 0 },
          rare: { copies: 0, shards: 0 },
          epic: { copies: 0, shards: 0 },
          legendary: { copies: 0, shards: 0 },
          mythic: { copies: 0, shards: 0 },
        },
      },
      owned: {},
      recent_drops: [],
      unread_count: 0,
      last_seen_drop_id: 0,
      showcase_card_ids: [],
      pricing: {
        packs: {
          all: { enabled: true, cost_shards: 120 },
          series: { enabled: true, cost_shards: 180 },
          premium: { enabled: true, cost_shards: 600 },
        },
        max_open_quantity: 10,
        holo_upgrade_shards: { common: 100, rare: 250, epic: 600, legendary: 1500, mythic: 4000 },
        salvage_shards: { common: 10, rare: 25, epic: 60, legendary: 180, mythic: 500 },
      },
      odds: {
        holo_chance: 0.03,
        rarity: { common: 0.58, rare: 0.26, epic: 0.11, legendary: 0.042, mythic: 0.008 },
        premium_rarity: { epic: 0.72, legendary: 0.23, mythic: 0.05 },
        sources: [],
      },
      catalog: [
        {
          card_id: 'neural_token_imp',
          series_key: 'neural_pantheon',
          code: 'N-01',
          name: '词元小鬼',
          rarity: 'common',
          lore: '测试',
          sources: ['api_usage'],
          image_key: 'neural_token_imp',
          image_version: 1,
          popout_mode: 'none',
          has_popout: false,
          sort_order: 201,
          enabled: true,
        },
      ],
    })
    await flushPromises()
    expect(wrapper.find('[data-test="cards-loading-spread"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="cards-binder-grid"]').findAll('.album-card-slot').length).toBe(1)
  })

  it('sorts binder cards with owned cards first and higher rarities (mythic -> common) before lower ones', async () => {
    resetCardAlbumCache()
    const makeCard = (card_id: string, rarity: 'common' | 'rare' | 'epic' | 'legendary' | 'mythic', sort_order: number) => ({
      card_id,
      series_key: 'protocol_chronicles',
      code: card_id,
      name: card_id,
      rarity,
      lore: 'test',
      sources: ['api_usage' as const],
      image_key: card_id,
      image_version: 1,
      popout_mode: 'none' as const,
      has_popout: false,
      sort_order,
      enabled: true,
    })

    rewardsApiMock.getCards.mockResolvedValue({
      enabled: true,
      catalog_revision: 3,
      card_assets_base_url: '',
      server_time: '2026-12-03T03:00:00Z',
      progress: { owned: 3, total: 5, percent: 60, holo_owned: 0, holo_percent: 0, by_rarity: {} },
      series: [{ series_key: 'protocol_chronicles', name: '协议与状态码', sort_order: 10, enabled: true, owned: 3, total: 5, holo_owned: 0, percent: 60 }],
      wallet: { shards: 0, unopened_packs: 0, salvageable_copies: 0, salvage_value: 0, salvage_by_rarity: {} },
      owned: {
        owned_common: { count: 1, total_obtained: 1, is_holo: false, first_obtained_at: '2026-12-03T01:00:00Z', first_source: 'checkin', last_obtained_at: '2026-12-03T01:00:00Z' },
        owned_mythic: { count: 1, total_obtained: 1, is_holo: false, first_obtained_at: '2026-12-03T01:00:00Z', first_source: 'api_usage', last_obtained_at: '2026-12-03T01:00:00Z' },
        owned_legendary: { count: 1, total_obtained: 1, is_holo: false, first_obtained_at: '2026-12-03T01:00:00Z', first_source: 'lottery', last_obtained_at: '2026-12-03T01:00:00Z' },
      },
      recent_drops: [],
      unread_count: 0,
      last_seen_drop_id: 0,
      showcase_card_ids: [],
      pricing: {
        packs: { all: { enabled: true, cost_shards: 120 }, series: { enabled: true, cost_shards: 180 }, premium: { enabled: true, cost_shards: 600 } },
        max_open_quantity: 10,
        holo_upgrade_shards: { common: 100, rare: 250, epic: 600, legendary: 1500, mythic: 4000 },
        salvage_shards: { common: 10, rare: 25, epic: 60, legendary: 180, mythic: 500 },
      },
      odds: { holo_chance: 0.03, rarity: {}, premium_rarity: {}, sources: [] },
      catalog: [
        makeCard('owned_common', 'common', 1),
        makeCard('unowned_common', 'common', 2),
        makeCard('owned_legendary', 'legendary', 10),
        makeCard('unowned_mythic', 'mythic', 15),
        makeCard('owned_mythic', 'mythic', 14),
      ],
    })

    const wrapper = mount(CardCollectionView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: RouterLinkStub },
      },
    })
    await flushPromises()

    const orderedIds = wrapper
      .get('[data-test="cards-binder-grid"]')
      .findAll('.album-card-slot')
      .map((el) => el.attributes('data-card-id'))

    expect(orderedIds).toEqual([
      'owned_mythic',
      'owned_legendary',
      'owned_common',
      'unowned_mythic',
      'unowned_common',
    ])
  })

  it('omits the top-right check-in button in GamesHubView, renders cards immediately without waiting for overview, and warms cache for ComputeFarmGame', async () => {
    rewardsApiMock.getFarm.mockResolvedValue(mockFarm)
    rewardsApiMock.getMinigames.mockResolvedValue(mockMinigames)
    rewardsApiMock.getOverview.mockResolvedValue(mockOverview)

    const hubWrapper = mount(GamesHubView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: RouterLinkStub },
      },
    })

    // Cards render immediately on initial paint without blocking skeleton
    expect(hubWrapper.find('[data-test="games-hub-checkin-link"]').exists()).toBe(false)
    expect(hubWrapper.find('[data-test="game-card-farm"]').exists()).toBe(true)
    expect(hubWrapper.find('[data-test="game-card-turtle_run"]').exists()).toBe(true)

    await flushPromises()
    expect(rewardsApiMock.getOverview).not.toHaveBeenCalled()
    expect(rewardsApiMock.getFarm).toHaveBeenCalledTimes(1)
    expect(rewardsApiMock.getMinigames).toHaveBeenCalledTimes(1)

    // Navigating into ComputeFarmGame reuses the warm cache immediately with zero loading skeleton flash
    const farmWrapper = mount(ComputeFarmGame, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: RouterLinkStub },
      },
    })
    expect(farmWrapper.findAll('.farm-plot').length).toBeGreaterThan(0)
    await flushPromises()
    expect(rewardsApiMock.getFarm).toHaveBeenCalledTimes(1)
  })

  it('keeps Recent Drops tab open, clears NEW badge and decrements unread badge when inspecting dropped cards one by one', async () => {
    resetCardAlbumCache()
    const twoDropsOverview: CardsOverview = {
      enabled: true,
      catalog_revision: 6,
      card_assets_base_url: '',
      server_time: '2026-12-05T08:00:00Z',
      progress: {
        owned: 2,
        total: 2,
        percent: 100,
        holo_owned: 0,
        holo_percent: 0,
        by_rarity: { common: { owned: 1, total: 1 }, mythic: { owned: 1, total: 1 } },
      },
      series: [
        {
          series_key: 'arcade_relics',
          name: '摸鱼街机与龟壳圣物',
          sort_order: 50,
          enabled: true,
          owned: 2,
          total: 2,
          holo_owned: 0,
          percent: 100,
        },
      ],
      wallet: { shards: 0, unopened_packs: 0, salvageable_copies: 0, salvage_value: 0, salvage_by_rarity: {} },
      owned: {
        arcade_astral_turtle: {
          count: 1,
          total_obtained: 1,
          is_holo: false,
          first_obtained_at: '2026-12-05T07:00:00Z',
          first_source: 'api_usage',
          last_obtained_at: '2026-12-05T07:00:00Z',
        },
        arcade_turtle_runner: {
          count: 1,
          total_obtained: 1,
          is_holo: false,
          first_obtained_at: '2026-12-05T07:05:00Z',
          first_source: 'checkin',
          last_obtained_at: '2026-12-05T07:05:00Z',
        },
      },
      recent_drops: [
        {
          event_id: 1002,
          card_id: 'arcade_turtle_runner',
          source: 'checkin',
          source_detail: '',
          is_new: true,
          is_holo: false,
          is_new_holo: false,
          is_duplicate: false,
          shards_awarded: 0,
          is_unread: true,
          created_at: '2026-12-05T07:05:00Z',
        },
        {
          event_id: 1001,
          card_id: 'arcade_astral_turtle',
          source: 'api_usage',
          source_detail: '',
          is_new: true,
          is_holo: false,
          is_new_holo: false,
          is_duplicate: false,
          shards_awarded: 0,
          is_unread: true,
          created_at: '2026-12-05T07:00:00Z',
        },
      ],
      unread_count: 2,
      last_seen_drop_id: 0,
      showcase_card_ids: [],
      pricing: {
        packs: { all: { enabled: true, cost_shards: 120 }, series: { enabled: true, cost_shards: 180 }, premium: { enabled: true, cost_shards: 600 } },
        max_open_quantity: 10,
        holo_upgrade_shards: { common: 100, rare: 250, epic: 600, legendary: 1500, mythic: 4000 },
        salvage_shards: { common: 10, rare: 25, epic: 60, legendary: 180, mythic: 500 },
      },
      odds: { holo_chance: 0.03, rarity: {}, premium_rarity: {}, sources: [] },
      catalog: [
        {
          card_id: 'arcade_turtle_runner',
          series_key: 'arcade_relics',
          code: 'A-01',
          name: '像素小乌龟跑酷手',
          rarity: 'common',
          lore: '只要起跳时机刚刚好。',
          sources: ['checkin'],
          image_key: 'arcade_turtle_runner',
          image_version: 1,
          popout_mode: 'none',
          has_popout: false,
          sort_order: 501,
          enabled: true,
        },
        {
          card_id: 'arcade_astral_turtle',
          series_key: 'arcade_relics',
          code: 'A-15',
          name: '量子星穹玄武',
          rarity: 'mythic',
          lore: '12ms 内辟出唯一绿色星轨。',
          sources: ['api_usage'],
          image_key: 'arcade_astral_turtle',
          image_version: 1,
          popout_mode: 'right',
          has_popout: true,
          sort_order: 515,
          enabled: true,
        },
      ],
    }

    rewardsApiMock.getCards.mockResolvedValue(twoDropsOverview)
    rewardsApiMock.markCardsSeen
      .mockResolvedValueOnce({ last_seen_drop_id: 0, unread_count: 1 })
      .mockResolvedValueOnce({ last_seen_drop_id: 1002, unread_count: 0 })

    const wrapper = mount(CardCollectionView, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: RouterLinkStub,
          Teleport: true,
        },
      },
    })
    await flushPromises()

    await wrapper.get('[data-test="album-tab-drops"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="cards-recent-drops-strip"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-test="cards-drop-new-badge"]').length).toBe(2)

    // Click first drop -> stays on drops tab, opens modal, removes its NEW badge, marks event 1002 seen
    const dropItems = wrapper.findAll('[data-test="cards-drop-item"]')
    await dropItems[0].trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="cards-recent-drops-strip"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="card-inspect-modal"]').exists()).toBe(true)
    expect(rewardsApiMock.markCardsSeen).toHaveBeenCalledWith({ eventIds: [1002] })
    expect(wrapper.findAll('[data-test="cards-drop-new-badge"]').length).toBe(1)

    // Close modal and inspect the second drop -> unread count drops to 0 and mark-all-seen disappears
    await wrapper.get('[data-test="card-inspect-close-btn"]').trigger('click')
    await dropItems[1].trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="cards-recent-drops-strip"]').exists()).toBe(true)
    expect(rewardsApiMock.markCardsSeen).toHaveBeenCalledWith({ eventIds: [1001] })
    expect(wrapper.findAll('[data-test="cards-drop-new-badge"]').length).toBe(0)
    expect(wrapper.find('[data-test="cards-mark-seen-btn"]').exists()).toBe(false)
  })

  it('ComputeFarmGame plants as many plots as coins afford and displays inline Chinese feedback without English toast', async () => {
    const emptyPlots = Array.from({ length: 11 }, (_, idx) => ({
      plot_index: idx,
      unlocked: true,
      crop_key: '',
      watered: false,
      pest_active: false,
      ready: false,
    }))
    const farmState: FarmOverview = {
      ...mockFarm,
      unlocked_plots: 11,
      server_time: '2026-12-05T08:00:00Z',
      wallet: {
        lottery_tickets: 0,
        farm_coins: 150, // sonnet_berry costs 25 -> affords exactly 6 of 11 empty plots
        water_drops: 2,
        seed_inventory: {},
      },
      crops: [
        { key: 'sonnet_berry', name: 'Sonnet 浆果', seed_cost: 25, grow_minutes: 480, harvest_coins: 81, bonus_lottery_tickets: 0, rare_only: false, enabled: true },
      ],
      plots: emptyPlots,
    }
    rewardsApiMock.getFarm.mockResolvedValue(farmState)
    rewardsApiMock.getOverview.mockResolvedValue(mockOverview)
    rewardsApiMock.plantFarm.mockResolvedValue({
      plots: emptyPlots.map((p, idx) =>
        idx < 6
          ? { ...p, crop_key: 'sonnet_berry', planted_at: '2026-12-05T08:00:00Z', mature_at: '2026-12-05T16:00:00Z' }
          : p,
      ),
      wallet: { ...farmState.wallet, farm_coins: 0 },
      planted_count: 6,
      cost_coins: 150,
    })

    const wrapper = mount(ComputeFarmGame, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: RouterLinkStub },
      },
    })
    await flushPromises()

    const plantBtn = wrapper.get('[data-test="farm-plant-all-btn"]')
    expect(plantBtn.text()).toContain('6/11')

    await plantBtn.trigger('click')
    await flushPromises()

    expect(rewardsApiMock.plantFarm).toHaveBeenCalledWith([0, 1, 2, 3, 4, 5], 'sonnet_berry')
    expect(wrapper.get('[data-test="farm-inline-notice"]').text()).toContain('算力果仅够播种 6 块')
    expect(appState.showError).not.toHaveBeenCalled()

    // Clicking again with 0 coins shows inline Chinese message instead of calling backend or global error toast
    rewardsApiMock.plantFarm.mockClear()
    await plantBtn.trigger('click')
    await flushPromises()
    expect(rewardsApiMock.plantFarm).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="farm-inline-notice"]').text()).toContain('算力果不足')
    expect(appState.showError).not.toHaveBeenCalled()
  })

  it('ComputeFarmGame hides water button and shows clear-pest-to-harvest hint when a crop is time-mature but blocked by a pest', async () => {
    const farmWithMaturePest: FarmOverview = {
      ...mockFarm,
      unlocked_plots: 2,
      server_time: '2026-12-05T08:00:00Z',
      crops: [
        { key: 'sonnet_berry', name: 'Sonnet 浆果', seed_cost: 25, grow_minutes: 480, harvest_coins: 81, bonus_lottery_tickets: 0, rare_only: false, enabled: true },
      ],
      plots: [
        {
          plot_index: 0,
          unlocked: true,
          crop_key: 'sonnet_berry',
          planted_at: '2026-12-04T22:00:00Z',
          mature_at: '2026-12-05T06:00:00Z', // 2h past maturity, blocked only by pest
          watered: false,
          pest_active: true,
          ready: false,
        },
        {
          plot_index: 1,
          unlocked: true,
          crop_key: 'sonnet_berry',
          planted_at: '2026-12-05T06:00:00Z',
          mature_at: '2026-12-05T14:00:00Z', // still growing
          watered: false,
          pest_active: false,
          ready: false,
        },
      ],
    }
    rewardsApiMock.getFarm.mockResolvedValue(farmWithMaturePest)
    rewardsApiMock.getOverview.mockResolvedValue(mockOverview)

    const wrapper = mount(ComputeFarmGame, {
      global: {
        plugins: [createPinia(), makeI18n()],
        stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: RouterLinkStub },
      },
    })
    await flushPromises()

    const plots = wrapper.findAll('.farm-plot')
    // Plot 0: mature + pest -> NO water button, HAS mature-pest hint and pest clear button
    expect(plots[0].find('[data-test="farm-plot-water-btn"]').exists()).toBe(false)
    expect(plots[0].find('[data-test="farm-plot-mature-pest-hint"]').text()).toContain('已成熟 · 需先除虫收获')
    expect(plots[0].find('[data-test="farm-plot-pest-btn"]').exists()).toBe(true)

    // Plot 1: still growing -> HAS water button, NO mature-pest hint
    expect(plots[1].find('[data-test="farm-plot-water-btn"]').exists()).toBe(true)
    expect(plots[1].find('[data-test="farm-plot-mature-pest-hint"]').exists()).toBe(false)
  })
})
