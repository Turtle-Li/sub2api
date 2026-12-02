<template>
  <header class="glass sticky top-0 z-30 border-b border-gray-200/50 dark:border-dark-700/50">
    <div class="flex h-16 min-w-0 items-center justify-between gap-1.5 px-2 sm:gap-2 sm:px-4 md:px-6">
      <!-- Left: Mobile Menu Toggle + Page Title -->
      <div class="flex min-w-0 flex-1 items-center gap-2 sm:gap-4">
        <button
          @click="toggleMobileSidebar"
          class="btn-ghost btn-icon shrink-0 lg:hidden"
          :aria-label="t('common.toggleMenu')"
        >
          <Icon name="menu" size="md" />
        </button>

        <div class="hidden min-w-0 flex-1 lg:block">
          <h1
            class="truncate text-lg font-semibold text-gray-900 dark:text-white"
            :title="pageTitle || undefined"
          >
            {{ pageTitle }}
          </h1>
          <p
            v-if="pageDescription"
            class="truncate text-xs text-gray-500 dark:text-dark-400"
            :title="pageDescription"
          >
            {{ pageDescription }}
          </p>
        </div>
      </div>

      <!-- Right: Announcements + Docs + Language + Subscriptions + Balance + User Dropdown -->
      <div class="flex shrink-0 items-center gap-1 sm:gap-2 min-[1400px]:gap-3">
        <!-- Announcement Bell -->
        <AnnouncementBell v-if="user" class="shrink-0" />

        <!-- Docs Link -->
        <a
          v-if="docUrl"
          :href="docUrl"
          target="_blank"
          rel="noopener noreferrer"
          :title="t('nav.docs')"
          :aria-label="t('nav.docs')"
          class="hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white sm:flex min-[1400px]:px-2.5"
        >
          <Icon name="book" size="sm" />
          <span class="hidden min-[1400px]:inline">{{ t('nav.docs') }}</span>
        </a>

        <router-link
          v-if="user && channelStatusEnabled"
          to="/monitor"
          :title="t('nav.channelStatus')"
          :aria-label="t('nav.channelStatus')"
          data-test="header-channel-status"
          class="hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white sm:flex min-[1400px]:px-2.5"
        >
          <Icon name="chart" size="sm" />
          <span class="hidden min-[1400px]:inline">{{ t('nav.channelStatus') }}</span>
        </router-link>
        <!-- Model Plaza Entry (in user menu below sm, icon-only until 1400px) -->
        <router-link
          v-if="user && modelPlazaEnabled"
          :to="{ path: '/model-plaza', query: { embedded: '1' } }"
          :title="t('nav.modelPlaza')"
          :aria-label="t('nav.modelPlaza')"
          data-test="header-model-plaza"
          class="hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white sm:flex min-[1400px]:px-2.5"
        >
          <Icon name="grid" size="sm" />
          <span class="hidden min-[1400px]:inline">{{ t('nav.modelPlaza') }}</span>
        </router-link>

        <!-- Language Switcher -->
        <LocaleSwitcher class="shrink-0" />

        <!-- Subscription Progress (for users with active subscriptions; not mounted at all when the feature is off) -->
        <SubscriptionProgressMini v-if="user && subscriptionFeatureEnabled" class="shrink-0" />

        <!-- Balance Display -->
        <div
          v-if="user"
          class="group relative hidden shrink-0 items-center gap-2 whitespace-nowrap rounded-xl bg-primary-50 px-2.5 py-1.5 dark:bg-primary-900/20 sm:flex xl:px-3"
          data-test="header-balance-pill"
        >
          <svg
            class="h-4 w-4 text-primary-600 dark:text-primary-400"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            stroke-width="1.5"
          >
            <path
              stroke-linecap="round"
              stroke-linejoin="round"
              d="M2.25 18.75a60.07 60.07 0 0115.797 2.101c.727.198 1.453-.342 1.453-1.096V18.75M3.75 4.5v.75A.75.75 0 013 6h-.75m0 0v-.375c0-.621.504-1.125 1.125-1.125H20.25M2.25 6v9m18-10.5v.75c0 .414.336.75.75.75h.75m-1.5-1.5h.375c.621 0 1.125.504 1.125 1.125v9.75c0 .621-.504 1.125-1.125 1.125h-.375m1.5-1.5H21a.75.75 0 00-.75.75v.75m0 0H3.75m0 0h-.375a1.125 1.125 0 01-1.125-1.125V15m1.5 1.5v-.75A.75.75 0 003 15h-.75M15 10.5a3 3 0 11-6 0 3 3 0 016 0zm3 0h.008v.008H18V10.5zm-12 0h.008v.008H6V10.5z"
            />
          </svg>
          <span class="text-sm font-semibold text-primary-700 dark:text-primary-300" data-test="header-balance-amount">
            {{ formatHeaderMoney(availableBalance) }}
          </span>
          <span
            v-if="frozenBalance > 0"
            class="hidden rounded-full bg-amber-100 px-1.5 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/40 dark:text-amber-200 xl:inline-flex"
          >
            {{ balanceFrozenLabel }}
          </span>
          <div
            class="pointer-events-none absolute right-0 top-full z-40 mt-2 hidden w-72 whitespace-normal rounded-xl border border-gray-200 bg-white p-3.5 text-xs shadow-xl group-hover:block dark:border-dark-700 dark:bg-dark-800"
            data-test="header-balance-popover"
          >
            <div v-if="bonusBalance > 0" class="flex items-center justify-between">
              <span class="text-gray-500 dark:text-dark-400">{{ balancePermanentText }}</span>
              <span class="font-medium text-gray-900 dark:text-white">{{ formatHeaderMoney(permanentBalance) }}</span>
            </div>
            <div v-else class="flex items-center justify-between">
              <span class="text-gray-500 dark:text-dark-400">{{ balanceAvailableText }}</span>
              <span class="font-medium text-gray-900 dark:text-white">{{ formatHeaderMoney(availableBalance) }}</span>
            </div>

            <div
              v-if="bonusBalance > 0"
              class="mt-2.5 rounded-lg border border-emerald-200/70 bg-emerald-50/70 p-2.5 dark:border-emerald-800/60 dark:bg-emerald-950/30"
              data-test="header-bonus-breakdown"
            >
              <div class="flex items-center justify-between">
                <span class="font-medium text-emerald-800 dark:text-emerald-200">{{ balanceBonusText }}</span>
                <span class="font-semibold text-emerald-700 dark:text-emerald-300">{{ formatHeaderMoney(bonusBalance) }}</span>
              </div>
              <p class="mt-1 text-[11px] leading-snug text-emerald-700/80 dark:text-emerald-300/80">
                {{ balanceBonusScopeHint }}
              </p>
              <div v-if="activeBonusBuckets.length > 0" class="mt-2 space-y-1.5 border-t border-emerald-200/60 pt-2 dark:border-emerald-800/50">
                <div
                  v-for="(bucket, idx) in activeBonusBuckets"
                  :key="bucket.id || bucket.bucket_key"
                  class="flex items-center justify-between gap-2 text-[11px]"
                >
                  <div class="flex min-w-0 items-center gap-1.5">
                    <span class="truncate font-mono text-gray-700 dark:text-dark-200">{{ bucket.bucket_key }}</span>
                    <span
                      v-if="idx === 0"
                      class="shrink-0 rounded bg-emerald-600/15 px-1 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-200"
                    >
                      {{ balanceBonusPriorityText }}
                    </span>
                  </div>
                  <div class="shrink-0 text-right">
                    <span class="font-semibold text-emerald-700 dark:text-emerald-300">
                      {{ formatHeaderMoney(bucket.remaining_amount) }}
                    </span>
                    <span class="ml-1.5 text-[10px] text-gray-500 dark:text-dark-400">
                      {{ formatBucketExpiry(bucket.expires_at) }}
                    </span>
                  </div>
                </div>
              </div>
            </div>

            <div class="mt-2 flex items-center justify-between">
              <span class="text-gray-500 dark:text-dark-400">{{ balanceFrozenText }}</span>
              <span class="font-medium text-amber-700 dark:text-amber-200">{{ formatHeaderMoney(frozenBalance) }}</span>
            </div>
            <div class="mt-2 border-t border-gray-100 pt-2 dark:border-dark-700">
              <div class="flex items-center justify-between">
                <span class="text-gray-500 dark:text-dark-400">{{ balanceTotalText }}</span>
                <span class="font-semibold text-gray-900 dark:text-white">{{ formatHeaderMoney(totalBalance) }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- User Dropdown -->
        <div v-if="user" class="relative shrink-0" ref="dropdownRef">
          <button
            ref="userMenuButtonRef"
            type="button"
            @click="toggleDropdown"
            class="flex items-center gap-2 rounded-xl p-1.5 transition-colors hover:bg-gray-100 dark:hover:bg-dark-800"
            :aria-label="identity ? `${t('common.userMenu')} · ${identityLabel}` : t('common.userMenu')"
            :title="identityLabel || undefined"
            :aria-expanded="dropdownOpen"
            aria-haspopup="menu"
          >
            <div class="relative h-8 w-8 shrink-0">
              <div
                class="flex h-8 w-8 items-center justify-center overflow-hidden rounded-xl bg-gradient-to-br from-primary-500 to-primary-600 text-sm font-medium text-white shadow-sm"
                :class="avatarTierStyle && 'header-avatar-inset'"
                :style="avatarTierStyle"
                :data-tier="avatarTierLevel"
                data-test="header-avatar"
              >
                <img
                  v-if="avatarUrl"
                  :src="avatarUrl"
                  :alt="displayName"
                  class="h-full w-full object-cover"
                >
                <span v-else data-test="header-avatar-initials">{{ userInitials }}</span>
              </div>
              <MembershipBadge
                v-if="identity"
                :level="identity.level"
                class="pointer-events-none absolute -bottom-[4.5px] -right-0.5 h-3.5 w-3.5 select-none"
                data-test="header-avatar-badge"
              />
            </div>
            <div class="hidden min-w-0 text-left md:block">
              <div class="max-w-[6rem] truncate text-sm font-medium text-gray-900 dark:text-white xl:max-w-[7.5rem] min-[1400px]:max-w-[10rem]">
                {{ displayName }}
              </div>
              <div class="max-w-[6rem] truncate text-xs text-gray-500 dark:text-dark-400 xl:max-w-[7.5rem] min-[1400px]:max-w-[10rem]">
                {{ t('admin.users.roles.' + user.role) }}
              </div>
            </div>
            <Icon name="chevronDown" size="sm" class="hidden shrink-0 text-gray-400 md:block" />
          </button>

          <!-- Dropdown Menu -->
          <transition name="dropdown">
            <div v-if="dropdownOpen" class="dropdown right-0 mt-2 w-56 max-w-[calc(100vw-1rem)]">
              <!-- User Info -->
              <div class="border-b border-gray-100 px-4 py-3 dark:border-dark-700">
                <div class="truncate text-sm font-medium text-gray-900 dark:text-white">
                  {{ displayName }}
                </div>
                <div class="truncate text-xs text-gray-500 dark:text-dark-400">{{ user.email }}</div>
              </div>

              <!-- Balance (mobile only) -->
              <div class="border-b border-gray-100 px-4 py-2 dark:border-dark-700 sm:hidden">
                <div class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('common.balance') }}
                </div>
                <div class="text-sm font-semibold text-primary-600 dark:text-primary-400">
                  {{ formatHeaderMoney(availableBalance) }}
                </div>
                <div v-if="bonusBalance > 0" class="mt-1 text-xs text-emerald-600 dark:text-emerald-300">
                  {{ balanceBonusText }} {{ formatHeaderMoney(bonusBalance) }}
                  <span v-if="activeBonusBuckets[0]" class="text-[11px] opacity-80">
                    ({{ formatBucketExpiry(activeBonusBuckets[0].expires_at) }})
                  </span>
                </div>
                <div v-if="frozenBalance > 0" class="mt-1 text-xs text-amber-600 dark:text-amber-300">
                  {{ balanceFrozenText }} {{ formatHeaderMoney(frozenBalance) }}
                </div>
              </div>

              <!-- Mobile Header Shortcuts (hidden on sm+ where they appear in the top bar) -->
              <div
                v-if="channelStatusEnabled || modelPlazaEnabled || docUrl"
                class="border-b border-gray-100 py-1 dark:border-dark-700 sm:hidden"
                data-test="dropdown-mobile-shortcuts"
              >
                <router-link
                  v-if="channelStatusEnabled"
                  to="/monitor"
                  @click="closeDropdown"
                  class="dropdown-item min-h-[40px]"
                  data-test="dropdown-channel-status-link"
                >
                  <Icon name="chart" size="sm" />
                  {{ t('nav.channelStatus') }}
                </router-link>
                <router-link
                  v-if="modelPlazaEnabled"
                  :to="{ path: '/model-plaza', query: { embedded: '1' } }"
                  @click="closeDropdown"
                  class="dropdown-item min-h-[40px]"
                  data-test="dropdown-model-plaza-link"
                >
                  <Icon name="grid" size="sm" />
                  {{ t('nav.modelPlaza') }}
                </router-link>
                <a
                  v-if="docUrl"
                  :href="docUrl"
                  target="_blank"
                  rel="noopener noreferrer"
                  @click="closeDropdown"
                  class="dropdown-item min-h-[40px]"
                  data-test="dropdown-docs-link"
                >
                  <Icon name="book" size="sm" />
                  {{ t('nav.docs') }}
                </a>
              </div>

              <div class="py-1">
                <router-link to="/profile" @click="closeDropdown" class="dropdown-item">
                  <Icon name="user" size="sm" />
                  {{ t('nav.profile') }}
                </router-link>

                <router-link to="/keys" @click="closeDropdown" class="dropdown-item">
                  <Icon name="key" size="sm" />
                  {{ t('nav.apiKeys') }}
                </router-link>

                <router-link v-if="identity" to="/membership" @click="closeDropdown" class="dropdown-item" data-test="dropdown-membership-link">
                  <Icon name="badge" size="sm" />
                  {{ t('membership.center') }}
                </router-link>

                <a
                  v-if="authStore.isAdmin"
                  href="https://github.com/Wei-Shaw/sub2api"
                  target="_blank"
                  rel="noopener noreferrer"
                  @click="closeDropdown"
                  class="dropdown-item"
                >
                  <svg class="h-4 w-4" fill="currentColor" viewBox="0 0 24 24">
                    <path
                      fill-rule="evenodd"
                      clip-rule="evenodd"
                      d="M12 2C6.477 2 2 6.477 2 12c0 4.42 2.865 8.17 6.839 9.49.5.092.682-.217.682-.482 0-.237-.008-.866-.013-1.7-2.782.604-3.369-1.34-3.369-1.34-.454-1.156-1.11-1.464-1.11-1.464-.908-.62.069-.608.069-.608 1.003.07 1.531 1.03 1.531 1.03.892 1.529 2.341 1.087 2.91.831.092-.646.35-1.086.636-1.336-2.22-.253-4.555-1.11-4.555-4.943 0-1.091.39-1.984 1.029-2.683-.103-.253-.446-1.27.098-2.647 0 0 .84-.269 2.75 1.025A9.578 9.578 0 0112 6.836c.85.004 1.705.114 2.504.336 1.909-1.294 2.747-1.025 2.747-1.025.546 1.377.203 2.394.1 2.647.64.699 1.028 1.592 1.028 2.683 0 3.842-2.339 4.687-4.566 4.935.359.309.678.919.678 1.852 0 1.336-.012 2.415-.012 2.743 0 .267.18.578.688.48C19.138 20.167 22 16.418 22 12c0-5.523-4.477-10-10-10z"
                    />
                  </svg>
                  {{ t('nav.github') }}
                </a>

              </div>

              <!-- Contact Support (only show if configured) -->
              <div
                v-if="contactInfo"
                class="border-t border-gray-100 px-4 py-2.5 dark:border-dark-700"
              >
                <div class="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
                  <svg
                    class="h-3.5 w-3.5 flex-shrink-0"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    stroke-width="1.5"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      d="M20.25 8.511c.884.284 1.5 1.128 1.5 2.097v4.286c0 1.136-.847 2.1-1.98 2.193-.34.027-.68.052-1.02.072v3.091l-3-3c-1.354 0-2.694-.055-4.02-.163a2.115 2.115 0 01-.825-.242m9.345-8.334a2.126 2.126 0 00-.476-.095 48.64 48.64 0 00-8.048 0c-1.131.094-1.976 1.057-1.976 2.192v4.286c0 .837.46 1.58 1.155 1.951m9.345-8.334V6.637c0-1.621-1.152-3.026-2.76-3.235A48.455 48.455 0 0011.25 3c-2.115 0-4.198.137-6.24.402-1.608.209-2.76 1.614-2.76 3.235v6.226c0 1.621 1.152 3.026 2.76 3.235.577.075 1.157.14 1.74.194V21l4.155-4.155"
                    />
                  </svg>
                  <span>{{ t('common.contactSupport') }}:</span>
                  <span class="font-medium text-gray-700 dark:text-gray-300">{{
                    contactInfo
                  }}</span>
                </div>
              </div>

              <div v-if="showOnboardingButton" class="border-t border-gray-100 py-1 dark:border-dark-700">
                <button @click="handleReplayGuide" class="dropdown-item w-full">
                  <svg class="h-4 w-4" fill="currentColor" viewBox="0 0 24 24">
                    <path
                      d="M12 2a10 10 0 100 20 10 10 0 000-20zm0 14a1 1 0 110 2 1 1 0 010-2zm1.07-7.75c0-.6-.49-1.25-1.32-1.25-.7 0-1.22.4-1.43 1.02a1 1 0 11-1.9-.62A3.41 3.41 0 0111.8 5c2.02 0 3.25 1.4 3.25 2.9 0 2-1.83 2.55-2.43 3.12-.43.4-.47.75-.47 1.23a1 1 0 01-2 0c0-1 .16-1.82 1.1-2.7.69-.64 1.82-1.05 1.82-2.06z"
                    />
                  </svg>
                  {{ $t('onboarding.restartTour') }}
                </button>
              </div>

              <div class="border-t border-gray-100 py-1 dark:border-dark-700">
                <button
                  @click="handleLogout"
                  class="dropdown-item w-full text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-900/20"
                >
                  <svg
                    class="h-4 w-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    stroke-width="1.5"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      d="M15.75 9V5.25A2.25 2.25 0 0013.5 3h-6a2.25 2.25 0 00-2.25 2.25v13.5A2.25 2.25 0 007.5 21h6a2.25 2.25 0 002.25-2.25V15M12 9l-3 3m0 0l3 3m-3-3h12.75"
                    />
                  </svg>
                  {{ t('nav.logout') }}
                </button>
              </div>
            </div>
          </transition>
        </div>
      </div>
    </div>
  </header>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore, useOnboardingStore } from '@/stores'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import SubscriptionProgressMini from '@/components/common/SubscriptionProgressMini.vue'
import AnnouncementBell from '@/components/common/AnnouncementBell.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { resolveRouteMetaKeys } from '@/router/title'
import { resolveSiteBillingMode } from '@/utils/siteBillingMode'
import { useShellMembership } from '@/composables/useShellMembership'
import MembershipBadge from '@/components/membership/MembershipBadge.vue'
import { levelTag } from '@/components/membership/presentation'
import { tierVars } from '@/components/membership/tierArt'
import { onRewardsChanged } from '@/api/rewards'

const router = useRouter()
const route = useRoute()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const adminSettingsStore = useAdminSettingsStore()
const onboardingStore = useOnboardingStore()

const user = computed(() => authStore.user)
const { identity } = useShellMembership()
const identityLabel = computed(() =>
  identity.value
    ? t('membership.shell.currentLevel', {
      title: identity.value.displayName,
      level: levelTag(identity.value.level),
    })
    : ''
)
const avatarTierLevel = computed(() =>
  identity.value && identity.value.level >= 1 ? identity.value.level : undefined
)
const avatarTierStyle = computed(() =>
  avatarTierLevel.value ? tierVars(avatarTierLevel.value) : undefined
)
const dropdownOpen = ref(false)
const dropdownRef = ref<HTMLElement | null>(null)
const userMenuButtonRef = ref<HTMLButtonElement | null>(null)
const contactInfo = computed(() => appStore.contactInfo)
const docUrl = computed(() => sanitizeUrl(appStore.docUrl))
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))
const channelStatusEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.channelMonitor))
const avatarUrl = computed(() => user.value?.avatar_url?.trim() || '')
const permanentBalance = computed(() => Number(user.value?.balance || 0))
const bonusBalance = computed(() => Math.max(0, Number(user.value?.bonus_balance || 0)))
const activeBonusBuckets = computed(() => {
  const buckets = user.value?.bonus_balance_buckets ?? []
  return [...buckets]
    .filter((b) => Number(b.remaining_amount) > 0)
    .sort((a, b) => new Date(a.expires_at).getTime() - new Date(b.expires_at).getTime())
})
const availableBalance = computed(() => permanentBalance.value + bonusBalance.value)
const frozenBalance = computed(() => Number(user.value?.frozen_balance || 0))
const totalBalance = computed(() => availableBalance.value + frozenBalance.value)
const balanceAvailableText = computed(() => t('common.availableBalance') === 'common.availableBalance' ? '可用余额' : t('common.availableBalance'))
const balancePermanentText = computed(() => t('common.permanentBalance') === 'common.permanentBalance' ? '永久余额' : t('common.permanentBalance'))
const balanceBonusText = computed(() => t('common.bonusBalance') === 'common.bonusBalance' ? '限时免费余额' : t('common.bonusBalance'))
const balanceBonusScopeHint = computed(() => t('common.bonusBalanceScopeHint') === 'common.bonusBalanceScopeHint' ? '可用于对话与生图，按过期时间优先扣除，不可用于视频生成' : t('common.bonusBalanceScopeHint'))
const balanceBonusPriorityText = computed(() => t('common.bonusPriorityFirst') === 'common.bonusPriorityFirst' ? '优先扣除' : t('common.bonusPriorityFirst'))
const balanceFrozenText = computed(() => t('common.frozenBalance') === 'common.frozenBalance' ? '冻结金额' : t('common.frozenBalance'))
const balanceTotalText = computed(() => t('common.totalBalance') === 'common.totalBalance' ? '总余额' : t('common.totalBalance'))
const balanceFrozenLabel = computed(() => `${balanceFrozenText.value} ${formatHeaderMoney(frozenBalance.value)}`)

// 只在标准模式的管理员下显示新手引导按钮
const showOnboardingButton = computed(() => {
  return !authStore.isSimpleMode && user.value?.role === 'admin'
})

const userInitials = computed(() => {
  if (!user.value) return ''
  // Prefer username, fallback to email
  if (user.value.username) {
    return user.value.username.substring(0, 2).toUpperCase()
  }
  if (user.value.email) {
    // Get the part before @ and take first 2 chars
    const localPart = user.value.email.split('@')[0]
    return localPart.substring(0, 2).toUpperCase()
  }
  return ''
})

const displayName = computed(() => {
  if (!user.value) return ''
  return user.value.username || user.value.email?.split('@')[0] || ''
})

// 订阅功能关闭时不挂载顶栏订阅徽章（组件 onMounted 会拉取订阅接口）。
const subscriptionFeatureEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.subscription))

// /purchase 的标题/描述随站点计费模式切换，与 document.title 共用同一解析。
const routeMetaKeys = computed(() => resolveRouteMetaKeys(route, {
  billingMode: resolveSiteBillingMode(appStore.cachedPublicSettings),
}))

const pageTitle = computed(() => {
  // For custom pages, use the menu item's label instead of generic "自定义页面"
  if (route.name === 'CustomPage') {
    const id = route.params.id as string
    const publicItems = appStore.cachedPublicSettings?.custom_menu_items ?? []
    const menuItem = publicItems.find((item) => item.id === id)
      ?? (authStore.isAdmin ? adminSettingsStore.customMenuItems.find((item) => item.id === id) : undefined)
    if (menuItem?.label) return menuItem.label
  }
  const titleKey = routeMetaKeys.value.titleKey
  if (titleKey) {
    return t(titleKey)
  }
  return (route.meta.title as string) || ''
})

const pageDescription = computed(() => {
  const descKey = routeMetaKeys.value.descriptionKey
  if (descKey) {
    return t(descKey)
  }
  return (route.meta.description as string) || ''
})

function toggleMobileSidebar() {
  appStore.toggleMobileSidebar()
}

function toggleDropdown() {
  dropdownOpen.value = !dropdownOpen.value
}

function closeDropdown() {
  dropdownOpen.value = false
}

async function handleLogout() {
  closeDropdown()
  try {
    await authStore.logout()
  } catch (error) {
    // Ignore logout errors - still redirect to login
    console.error('Logout error:', error)
  }
  await router.push('/login')
}

function handleReplayGuide() {
  closeDropdown()
  onboardingStore.replay()
}

function formatHeaderMoney(value: number) {
  if (!Number.isFinite(value)) return '$0.00'
  return `$${value.toFixed(2)}`
}

function formatBucketExpiry(expiresAt: string) {
  const date = new Date(expiresAt)
  if (Number.isNaN(date.getTime())) return expiresAt
  const mm = String(date.getMonth() + 1).padStart(2, '0')
  const dd = String(date.getDate()).padStart(2, '0')
  const hh = String(date.getHours()).padStart(2, '0')
  const mi = String(date.getMinutes()).padStart(2, '0')
  const formatted = `${mm}/${dd} ${hh}:${mi}`
  const localized = t('common.bonusExpiresAt', { time: formatted })
  return localized === 'common.bonusExpiresAt' ? `${formatted} 过期` : localized
}

let stopRewardsSync: (() => void) | null = null

function handleClickOutside(event: MouseEvent) {
  if (dropdownRef.value && !dropdownRef.value.contains(event.target as Node)) {
    closeDropdown()
  }
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && dropdownOpen.value) {
    event.preventDefault()
    closeDropdown()
    userMenuButtonRef.value?.focus()
  }
}

onMounted(() => {
  document.addEventListener('click', handleClickOutside)
  document.addEventListener('keydown', handleKeydown)
  const listener = onRewardsChanged(() => {
    if (typeof authStore.refreshUser === 'function') {
      void authStore.refreshUser().catch(() => {})
    }
  })
  stopRewardsSync = listener.off
})

onBeforeUnmount(() => {
  document.removeEventListener('click', handleClickOutside)
  document.removeEventListener('keydown', handleKeydown)
  stopRewardsSync?.()
})
</script>

<style scoped>
.header-avatar-inset {
  position: relative;
}

.header-avatar-inset::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  pointer-events: none;
  box-shadow: inset 0 0 0 2px var(--tier-core);
}

.header-avatar-inset[data-tier='1']::after {
  box-shadow:
    inset 0 0 0 1px color-mix(in srgb, var(--tier-ink) 50%, var(--tier-core)),
    inset 0 0 0 2px color-mix(in srgb, var(--tier-light) 55%, var(--tier-glow));
}

.header-avatar-inset[data-tier='2']::after {
  box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--tier-core) 45%, var(--tier-glow));
}

.header-avatar-inset[data-tier='3']::after {
  box-shadow:
    inset 0 0 0 1px var(--tier-ink),
    inset 0 0 0 2px var(--tier-night);
}

.header-avatar-inset[data-tier='4']::after {
  box-shadow: inset 0 0 0 2px var(--tier-core);
}

.header-avatar-inset[data-tier='5']::after {
  box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--tier-core) 62%, var(--tier-glow));
}

.header-avatar-inset[data-tier='6']::after {
  box-shadow:
    inset 0 0 0 1px var(--tier-ink),
    inset 0 0 0 2px var(--tier-night);
}

.dark .header-avatar-inset::after {
  box-shadow: inset 0 0 0 2px var(--tier-glow);
}

.dark .header-avatar-inset[data-tier='1']::after {
  box-shadow: inset 0 0 0 2px var(--tier-night);
}

.dark .header-avatar-inset[data-tier='2']::after {
  box-shadow: inset 0 0 0 2px var(--tier-glow);
}

.dark .header-avatar-inset[data-tier='3']::after {
  box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--tier-night) 65%, var(--tier-glow));
}

.dark .header-avatar-inset[data-tier='4']::after {
  box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--tier-glow) 68%, var(--tier-core));
}

.dark .header-avatar-inset[data-tier='5']::after {
  box-shadow: inset 0 0 0 2px var(--tier-glow);
}

.dark .header-avatar-inset[data-tier='6']::after {
  box-shadow:
    inset 0 0 0 1px var(--tier-night),
    inset 0 0 0 2px var(--tier-ink);
}

.dropdown-enter-active,
.dropdown-leave-active {
  transition: all 0.2s ease;
}

.dropdown-enter-from,
.dropdown-leave-to {
  opacity: 0;
  transform: scale(0.95) translateY(-4px);
}
</style>
