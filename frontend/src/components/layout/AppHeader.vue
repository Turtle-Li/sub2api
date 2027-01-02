<template>
  <header
    :class="
      isUserShellHeader
        ? 'us-top-header sticky top-0 z-40 border-b border-white/[0.08]'
        : 'glass sticky top-0 z-40 border-b border-gray-200/50 dark:border-dark-700/50'
    "
  >
    <div
      class="flex h-16 min-w-0 items-center justify-between px-2 sm:px-4 md:px-6"
      :class="isUserShellHeader ? 'mx-auto w-full max-w-[1440px] gap-4 lg:px-4 xl:px-8' : 'gap-1.5 sm:gap-2'"
    >
      <!-- Left: Mobile Menu Toggle + User Top Nav or Page Title -->
      <div class="flex min-w-0 flex-1 items-center gap-2 sm:gap-4">
        <button
          @click="toggleMobileSidebar"
          class="btn-ghost btn-icon shrink-0 lg:hidden"
          :aria-label="t('common.toggleMenu')"
        >
          <Icon name="menu" size="md" />
        </button>

        <!-- Studio Dark Full-Width Top Navigation (No Desktop Left Sidebar) -->
        <div v-if="isUserShellHeader" class="us-top-sections hidden min-w-0 flex-1 items-center gap-6 lg:flex">
          <router-link
            to="/dashboard"
            :aria-label="siteName"
            class="flex shrink-0 items-center gap-2.5 text-[15px] font-semibold tracking-tight transition-opacity hover:opacity-90"
          >
            <span class="flex h-8 w-8 items-center justify-center overflow-hidden rounded-xl border border-white/14 bg-white/[0.06] shadow-[inset_0_1px_0_rgba(255,255,255,0.12)]">
              <img :src="userShellLogo" alt="Logo" class="h-full w-full object-contain" />
            </span>
            <span class="us-top-brand max-w-24 truncate tracking-[-0.02em]">{{ siteName }}</span>
          </router-link>

          <nav class="us-top-nav" aria-label="Workspace sections">
            <div
              v-for="tab in userTopNavTabs"
              :key="tab.key"
              :data-test="`top-nav-${tab.key}`"
              class="relative"
              @mouseenter="openTopNav(tab)"
              @mouseleave="scheduleTopNavClose"
              @focusin="openTopNav(tab)"
              @focusout="onTopNavFocusOut"
              @keydown.esc="escapeTopNav"
              @click="closeTopNav"
            >
              <router-link
                :to="tab.to"
                class="us-top-nav-item"
                :aria-expanded="tab.children?.length ? openTopNavKey === tab.key : undefined"
                @mouseenter="scheduleTopNavPrefetch(tab.to)"
                @focus="scheduleTopNavPrefetch(tab.to)"
                @mouseleave="cancelTopNavPrefetch"
                @blur="cancelTopNavPrefetch"
                :class="{ 'is-active': tab.active }"
              >
                <span>{{ tab.label }}</span>
                <span
                  v-if="tab.badge"
                  class="us-top-badge ml-1 rounded-full border border-emerald-400/35 bg-emerald-400/15 px-1.5 py-[1px] font-mono text-[9px] font-semibold leading-none tracking-[0.04em] text-emerald-300"
                >
                  {{ tab.badge }}
                </span>
                <ReminderBadge
                  v-if="topNavTabReminderCount(tab) > 0"
                  :count="topNavTabReminderCount(tab)"
                  corner
                  class="absolute -right-0.5 -top-0.5 !ring-[#0d1018]"
                />
                <svg
                  v-if="tab.children?.length"
                  class="ml-1 h-3 w-3 opacity-55 transition-transform duration-150"
                  :class="{ 'rotate-180': openTopNavKey === tab.key }"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <path stroke-linecap="round" stroke-linejoin="round" d="M19.5 8.25l-7.5 7.5-7.5-7.5" />
                </svg>
              </router-link>

              <div
                v-if="tab.children?.length && openTopNavKey === tab.key"
                class="absolute left-0 top-full z-50 pt-2.5"
              >
                <div
                  class="us-top-submenu min-w-[232px] rounded-2xl p-1.5"
                  :class="{ 'us-top-submenu-mega max-w-[calc(100vw-2rem)]': tab.groups }"
                >
                    <div
                      v-for="(group, groupIdx) in tab.groups ?? [{ label: '', items: tab.children }]"
                      :key="group.label"
                      class="us-top-submenu-group"
                    >
                      <h3 v-if="group.label">{{ group.label }}</h3>
                      <div
                        v-for="child in group.items"
                        :key="topNavPathOf(child.to)"
                        class="us-top-submenu-row"
                        :class="{ 'has-shortcut': Boolean(child.shortcut) }"
                      >
                        <router-link
                          :to="child.to"
                          class="us-top-submenu-item"
                          :class="{
                            'is-active': route.path === topNavPathOf(child.to),
                            'has-icon': Boolean(child.icon),
                          }"
                          @mouseenter="scheduleTopNavPrefetch(child.to)"
                          @focus="scheduleTopNavPrefetch(child.to)"
                          @mouseleave="cancelTopNavPrefetch"
                          @blur="cancelTopNavPrefetch"
                        >
                          <span
                            v-if="child.icon"
                            class="us-top-submenu-icon"
                            :class="child.tone ? `is-${child.tone}` : ''"
                            aria-hidden="true"
                          >
                            <svg v-if="child.icon === 'image'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                              <rect x="3.5" y="3.5" width="17" height="17" rx="3" />
                              <circle cx="8.75" cy="8.75" r="1.5" />
                              <path d="m20.5 15.5-4.8-4.8L5.5 20.5" />
                            </svg>
                            <svg v-else-if="child.icon === 'video'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                              <rect x="2.5" y="5.5" width="13.5" height="13" rx="2.5" />
                              <path d="m16 10 5.5-2.8v9.6L16 14z" />
                            </svg>
                            <svg v-else-if="child.icon === 'audio'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                              <path d="M9 18V5.5l11-2V16" />
                              <circle cx="6.25" cy="18" r="2.75" />
                              <circle cx="17.25" cy="16" r="2.75" />
                            </svg>
                            <svg v-else-if="child.icon === 'canvas'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                              <rect x="3" y="3.5" width="7" height="6" rx="1.5" />
                              <rect x="14" y="3.5" width="7" height="6" rx="1.5" />
                              <rect x="8.5" y="14.5" width="7" height="6" rx="1.5" />
                              <path d="M6.5 9.5v2.2c0 .7.6 1.3 1.3 1.3h8.4c.7 0 1.3-.6 1.3-1.3V9.5M12 13v1.5" />
                            </svg>
                            <svg v-else-if="child.icon === 'tools'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                              <path d="M12 3l1.7 4.8L18.5 9.5l-4.8 1.7L12 16l-1.7-4.8L5.5 9.5l4.8-1.7L12 3z" />
                              <path d="M18.5 15.5l.8 2.2 2.2.8-2.2.8-.8 2.2-.8-2.2-2.2-.8 2.2-.8.8-2.2z" />
                            </svg>
                            <svg v-else-if="child.icon === 'lab'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                              <path d="M10 3v5.2L5.3 16.7A2.4 2.4 0 0 0 7.4 20h9.2a2.4 2.4 0 0 0 2.1-3.3L14 8.2V3" />
                              <path d="M8.5 3h7" />
                              <path d="M7.8 14.5h8.4" />
                            </svg>
                            <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                              <rect x="3" y="4.5" width="18" height="15" rx="2.5" />
                              <path d="M7.5 4.5v15M16.5 4.5v15M3 9.5h4.5M3 14.5h4.5M16.5 9.5H21M16.5 14.5H21" />
                              <path d="m10.8 9.6 3.6 2.4-3.6 2.4z" fill="currentColor" stroke="none" />
                            </svg>
                          </span>
                          <span class="us-top-submenu-body">
                            <span class="us-top-submenu-head">
                              <span class="relative inline-flex max-w-full items-center text-[12.5px] font-medium">
                                <span class="truncate">{{ child.label }}</span>
                                <ReminderBadge
                                  v-if="topNavChildReminderCount(child) > 0"
                                  :count="topNavChildReminderCount(child)"
                                  corner
                                  class="absolute -right-4 -top-1 !ring-[#151a26]"
                                />
                              </span>
                            </span>
                            <span v-if="child.desc" class="us-top-submenu-desc">{{ child.desc }}</span>
                          </span>
                        </router-link>
                        <router-link
                          v-if="child.shortcut"
                          :to="child.shortcut.to"
                          class="us-top-submenu-shortcut"
                          @mouseenter="scheduleTopNavPrefetch(child.shortcut.to)"
                          @focus="scheduleTopNavPrefetch(child.shortcut.to)"
                          @mouseleave="cancelTopNavPrefetch"
                          @blur="cancelTopNavPrefetch"
                        >{{ child.shortcut.label }}</router-link>
                      </div>

                      <div
                        v-if="tab.key === 'studio' && tab.groups && groupIdx === tab.groups.length - 1"
                        class="us-top-submenu-foot"
                      >
                        <div class="us-top-submenu-foot-copy">
                          <strong>{{ isEnLocale ? 'Assets & Inspiration' : '创作灵感与资产联动' }}</strong>
                          <span>{{ isEnLocale ? 'Pick a reference or IP card and launch straight in' : '挑好视觉配方或角色卡，一键带入工坊' }}</span>
                        </div>
                        <div class="us-top-submenu-foot-links">
                          <router-link
                            to="/gallery"
                            class="us-top-submenu-chip"
                            @mouseenter="scheduleTopNavPrefetch('/gallery')"
                            @focus="scheduleTopNavPrefetch('/gallery')"
                            @mouseleave="cancelTopNavPrefetch"
                            @blur="cancelTopNavPrefetch"
                          >
                            {{ isEnLocale ? 'Gallery' : '逛画廊' }}
                          </router-link>
                          <router-link
                            to="/library"
                            class="us-top-submenu-chip"
                            @mouseenter="scheduleTopNavPrefetch('/library')"
                            @focus="scheduleTopNavPrefetch('/library')"
                            @mouseleave="cancelTopNavPrefetch"
                            @blur="cancelTopNavPrefetch"
                          >
                            {{ isEnLocale ? 'Library' : '找灵感' }}
                          </router-link>
                          <router-link
                            to="/assets"
                            class="us-top-submenu-chip"
                            @mouseenter="scheduleTopNavPrefetch('/assets')"
                            @focus="scheduleTopNavPrefetch('/assets')"
                            @mouseleave="cancelTopNavPrefetch"
                            @blur="cancelTopNavPrefetch"
                          >
                            {{ isEnLocale ? 'Personal Assets' : '角色与资产' }}
                          </router-link>
                        </div>
                      </div>
                    </div>
                  </div>
                </div>
            </div>
          </nav>
        </div>

        <div v-else class="hidden min-w-0 flex-1 lg:block">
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

      <!-- Right: Studio Minimal Utility Cluster (Next User Shell) -->
      <div
        v-if="isUserShellHeader && user"
        class="us-top-utilities flex shrink-0 items-center gap-2.5"
        data-test="studio-header-right"
      >
        <!-- Compact Direct Docs Entry -->
        <a
          v-if="docUrl"
          :href="docUrl"
          target="_blank"
          rel="noopener noreferrer"
          :title="isEnLocale ? 'Documentation' : '官方文档'"
          :aria-label="isEnLocale ? 'Documentation' : '官方文档'"
          data-test="header-docs-link"
          class="us-cli-cta inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 py-1 text-[12px] font-medium tracking-[0.01em] transition-all active:scale-[0.98]"
        >
          <Icon name="book" size="xs" class="shrink-0 opacity-85" aria-hidden="true" />
          <span>{{ isEnLocale ? 'Docs' : '文档' }}</span>
        </a>

        <!-- Compact Direct CLI Entry -->
        <router-link
          to="/settings/cli"
          :title="isEnLocale ? 'AI CLI Setup' : 'CLI 一键配置'"
          :aria-label="isEnLocale ? 'AI CLI Setup' : 'CLI 一键配置'"
          data-test="header-ai-cli"
          class="us-cli-cta inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 py-1 text-[12px] font-medium tracking-[0.01em] transition-all active:scale-[0.98]"
          :class="{ 'is-active': route.path.startsWith('/settings/cli') }"
        >
          <Icon name="terminal" size="xs" class="shrink-0 opacity-85" aria-hidden="true" />
          <span>CLI</span>
        </router-link>

        <!-- Unified Message Center Trigger -->
        <AnnouncementBell variant="studio" class="us-studio-bell shrink-0" />

        <!-- Active Subscription Compact Pill (renders only when user has active subscriptions) -->
        <SubscriptionProgressMini v-if="subscriptionFeatureEnabled" class="us-studio-sub shrink-0" />

        <!-- Integrated Credit Dock: Spark Balance + Inline Top-Up Action -->
        <div
          class="us-credit-dock group relative hidden shrink-0 items-center sm:flex"
          data-test="header-balance-pill"
        >
          <div class="flex items-center gap-2 pl-3 pr-2.5 py-1.5">
            <!-- Original 4-point Studio Spark Icon (replaces legacy green banknote wallet) -->
            <svg
              class="h-3.5 w-3.5 shrink-0 text-violet-300"
              viewBox="0 0 24 24"
              fill="currentColor"
              aria-hidden="true"
            >
              <path d="M12 2L14.6 9.4L22 12L14.6 14.6L12 22L9.4 14.6L2 12L9.4 9.4L12 2Z" />
            </svg>
            <span
              class="us-top-amount font-mono text-[13px] font-semibold tracking-[-0.01em] tabular-nums"
              data-test="header-balance-amount"
            >
              {{ formatHeaderMoney(availableBalance) }}
            </span>
            <span
              v-if="frozenBalance > 0"
              class="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-400 shadow-[0_0_8px_rgba(251,191,36,0.75)]"
              :title="balanceFrozenLabel"
            ></span>
          </div>

          <router-link
            v-if="paymentFeatureEnabled"
            to="/purchase"
            class="us-cta-light mr-1 inline-flex items-center rounded-full px-3 py-1 text-[11.5px] font-semibold transition-all active:scale-[0.97]"
          >
            {{ isEnLocale ? 'Top Up' : '充值' }}
          </router-link>

          <!-- Clean Hover Asset Sheet -->
          <div
            class="pointer-events-none invisible absolute right-0 top-full z-40 pt-2.5 opacity-0 transition-all duration-150 group-hover:pointer-events-auto group-hover:visible group-hover:opacity-100"
          >
            <div
              class="us-asset-sheet w-72 whitespace-normal rounded-2xl p-4 text-xs"
              data-test="header-balance-popover"
            >
              <div class="flex items-center justify-between border-b border-white/[0.08] pb-2.5">
                <span class="text-[12px] font-semibold text-white">
                  {{ isEnLocale ? 'Account Credits' : '账户算力资产' }}
                </span>
                <router-link
                  to="/redeem"
                  class="text-[11px] font-medium text-violet-300 transition-colors hover:text-violet-200"
                >
                  {{ isEnLocale ? 'Redeem Code' : '兑换码充值' }}
                </router-link>
              </div>

              <div class="mt-3 space-y-2">
                <div v-if="bonusBalance > 0" class="flex items-center justify-between">
                  <span class="text-[#8d96ab]">{{ balancePermanentText }}</span>
                  <span class="font-mono font-medium text-white tabular-nums">{{ formatHeaderMoney(permanentBalance) }}</span>
                </div>
                <div v-else class="flex items-center justify-between">
                  <span class="text-[#8d96ab]">{{ balanceAvailableText }}</span>
                  <span class="font-mono font-medium text-white tabular-nums">{{ formatHeaderMoney(availableBalance) }}</span>
                </div>

                <div
                  v-if="bonusBalance > 0"
                  class="rounded-xl border border-emerald-400/20 bg-emerald-500/[0.08] p-2.5"
                  data-test="header-bonus-breakdown"
                >
                  <div class="flex items-center justify-between">
                    <span class="font-medium text-emerald-200">{{ balanceBonusText }}</span>
                    <span class="font-mono font-semibold text-emerald-300 tabular-nums">{{ formatHeaderMoney(bonusBalance) }}</span>
                  </div>
                  <p class="mt-1 text-[11px] leading-snug text-emerald-200/75">
                    {{ balanceBonusScopeHint }}
                  </p>
                  <div v-if="activeBonusBuckets.length > 0" class="mt-2 space-y-1.5 border-t border-emerald-400/15 pt-2">
                    <div
                      v-for="(bucket, idx) in activeBonusBuckets"
                      :key="bucket.id || bucket.bucket_key"
                      class="flex items-center justify-between gap-2 text-[11px]"
                    >
                      <div class="flex min-w-0 items-center gap-1.5">
                        <span class="truncate font-mono text-[#d4dbea]">{{ bucket.bucket_key }}</span>
                        <span
                          v-if="idx === 0"
                          class="shrink-0 rounded bg-emerald-400/15 px-1 py-0.5 text-[10px] font-medium text-emerald-200"
                        >
                          {{ balanceBonusPriorityText }}
                        </span>
                      </div>
                      <div class="shrink-0 text-right">
                        <span class="font-mono font-semibold text-emerald-300 tabular-nums">
                          {{ formatHeaderMoney(bucket.remaining_amount) }}
                        </span>
                        <span class="ml-1.5 text-[10px] text-[#8d96ab]">
                          {{ formatBucketExpiry(bucket.expires_at) }}
                        </span>
                      </div>
                    </div>
                  </div>
                </div>

                <div v-if="frozenBalance > 0" class="flex items-center justify-between">
                  <span class="inline-flex items-center gap-1.5 text-[#8d96ab]">
                    <span class="h-1.5 w-1.5 rounded-full bg-amber-400"></span>
                    <span>{{ balanceFrozenText }}</span>
                  </span>
                  <span class="font-mono font-medium text-amber-300 tabular-nums">{{ formatHeaderMoney(frozenBalance) }}</span>
                </div>
              </div>

              <div class="mt-3 flex items-center justify-between border-t border-white/[0.08] pt-2.5">
                <span class="text-[#8d96ab]">{{ balanceTotalText }}</span>
                <span class="font-mono font-semibold text-white tabular-nums">{{ formatHeaderMoney(totalBalance) }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- Pure Circular Avatar Trigger (No Ornate Frame) + Studio Account Panel -->
        <div class="relative shrink-0" ref="dropdownRef">
          <button
            ref="userMenuButtonRef"
            type="button"
            @click="toggleDropdown"
            @mouseenter="prefetchQuickCheckinOnIntent"
            @focus="prefetchQuickCheckinOnIntent"
            class="us-avatar-trigger group relative flex h-9 w-9 items-center justify-center overflow-hidden rounded-full transition-all duration-200"
            :class="[
              identity ? 'us-avatar-trigger--tiered' : 'border border-white/[0.16] bg-white/[0.06] hover:border-white/[0.32]',
              dropdownOpen && 'is-open',
            ]"
            :style="pillTierStyle"
            :aria-label="identity ? `${t('common.userMenu')} · ${identity.displayName}` : t('common.userMenu')"
            :title="identity ? `${displayName} · ${identity.displayName}` : displayName"
            :aria-expanded="dropdownOpen"
            aria-haspopup="menu"
          >
            <img
              v-if="avatarUrl"
              :src="avatarUrl"
              :alt="displayName"
              class="h-full w-full rounded-full object-cover"
              data-test="header-avatar"
            />
            <span
              v-else
              class="flex h-full w-full items-center justify-center rounded-full text-[12px] font-semibold tracking-tight"
              :class="identity ? 'us-avatar-initials--tiered' : 'bg-[#22283a] text-[#e5eaf5]'"
              data-test="header-avatar-initials"
            >
              {{ userInitials }}
            </span>
          </button>

          <!-- Studio Account Command Panel (Dark-adapted to Membership Tier Accent) -->
          <transition name="dropdown">
            <div
              v-if="dropdownOpen"
              class="us-account-panel absolute right-0 z-50 mt-2.5 w-[296px] max-w-[calc(100vw-1rem)] overflow-hidden rounded-2xl"
              :class="identity && 'us-account-panel--tiered'"
              :style="pillTierStyle"
            >
              <!-- Profile Identity Strip (Tier-tinted subtle dark wash) -->
              <div
                class="us-account-head flex items-center gap-3 border-b border-white/[0.08] px-4 py-3.5"
                data-test="membership-shell-card"
              >
                <div
                  class="flex h-10 w-10 shrink-0 items-center justify-center overflow-hidden rounded-full"
                  :class="identity ? 'us-avatar-initials--tiered ring-1 ring-white/10' : 'bg-[#22283a] text-[#e5eaf5]'"
                >
                  <img
                    v-if="avatarUrl"
                    :src="avatarUrl"
                    :alt="displayName"
                    class="h-full w-full object-cover"
                  />
                  <span v-else class="text-[13px] font-semibold">{{ userInitials }}</span>
                </div>
                <div class="min-w-0 flex-1">
                  <div class="flex items-center gap-2">
                    <span class="truncate text-[14px] font-semibold text-white" data-test="header-username">
                      {{ displayName }}
                    </span>
                    <router-link
                      v-if="identity"
                      to="/membership"
                      @click="closeDropdown"
                      class="us-tier-badge inline-flex shrink-0 items-center rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-opacity hover:opacity-90"
                      data-test="dropdown-tier-pill"
                    >
                      {{ identity.displayName }}
                    </router-link>
                  </div>
                  <div class="mt-0.5 truncate text-[11.5px] text-[#8d96ab]">{{ user.email }}</div>
                </div>
              </div>

              <!-- Mobile Balance Strip -->
              <div class="flex items-center justify-between border-b border-white/[0.08] px-4 py-2.5 sm:hidden">
                <div>
                  <div class="text-[11px] text-[#8d96ab]">{{ balanceAvailableText }}</div>
                  <div class="font-mono text-sm font-semibold text-white tabular-nums">
                    {{ formatHeaderMoney(availableBalance) }}
                  </div>
                </div>
                <router-link
                  v-if="paymentFeatureEnabled"
                  to="/purchase"
                  @click="closeDropdown"
                  class="us-cta-light rounded-full px-3 py-1 text-xs font-semibold"
                >
                  {{ isEnLocale ? 'Top Up' : '充值' }}
                </router-link>
              </div>

              <!-- Quick Check-in Strip (Direct 1-Click Check-in Action) -->
              <div
                v-if="showQuickCheckinRow"
                class="flex h-[58px] items-center border-b border-white/[0.08] px-4"
                data-test="dropdown-quick-checkin"
              >
                <div class="flex w-full items-center justify-between gap-2.5">
                  <div class="flex min-w-0 items-center gap-2.5">
                    <span
                      class="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border"
                      :class="
                        quickCheckedIn
                          ? 'border-emerald-400/25 bg-emerald-500/12 text-emerald-300'
                          : 'us-checkin-icon'
                      "
                    >
                      <svg v-if="quickCheckedIn" class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.4">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 12.75l6 6 9-13.5" />
                      </svg>
                      <svg v-else class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.9">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M6.75 3v2.25M17.25 3v2.25M3 18.75V7.5a2.25 2.25 0 012.25-2.25h13.5A2.25 2.25 0 0121 7.5v11.25m-18 0A2.25 2.25 0 005.25 21h13.5A2.25 2.25 0 0021 18.75m-18 0v-7.5A2.25 2.25 0 015.25 9h13.5A2.25 2.25 0 0121 11.25v7.5m-9-3.75l1.5 1.5 3-3.75" />
                      </svg>
                    </span>
                    <div class="min-w-0">
                      <div class="truncate text-[12.5px] font-semibold text-white">
                        {{ quickCheckedIn ? quickCheckinDoneText : quickCheckinTitleText }}
                      </div>
                      <div
                        class="truncate text-[11px]"
                        :class="quickCheckinEarned !== null ? 'font-medium text-emerald-300' : 'text-[#8d96ab]'"
                      >
                        {{ quickCheckinSubtext }}
                      </div>
                    </div>
                  </div>
                  <span
                    v-if="quickLoadingState"
                    data-test="dropdown-quick-checkin-loading"
                    class="inline-flex h-7 w-12 shrink-0 items-center justify-center rounded-full border border-white/10 bg-white/[0.05] text-violet-300"
                    aria-busy="true"
                  >
                    <svg class="h-3.5 w-3.5 animate-spin" viewBox="0 0 24 24" fill="none">
                      <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3.5" />
                      <path class="opacity-85" fill="currentColor" d="M4 12a8 8 0 018-8v3.5a4.5 4.5 0 00-4.5 4.5H4z" />
                    </svg>
                  </span>
                  <button
                    v-else-if="quickCanCheckin"
                    type="button"
                    data-test="dropdown-quick-checkin-btn"
                    :disabled="quickCheckingIn"
                    @click.stop="handleQuickCheckin"
                    class="us-cta-light inline-flex h-7 min-w-[54px] shrink-0 items-center justify-center rounded-full px-3 text-[11.5px] font-semibold disabled:opacity-60"
                  >
                    {{ quickCheckingIn ? quickCheckinSubmittingText : quickCheckinActionText }}
                  </button>
                  <router-link
                    v-else
                    to="/rewards"
                    data-test="dropdown-quick-checkin-link"
                    @click="closeDropdown"
                    class="inline-flex h-7 shrink-0 items-center rounded-full border border-white/12 bg-white/[0.05] px-2.5 text-[11px] font-medium text-[#d5dceb] transition-colors hover:border-white/25 hover:text-white"
                  >
                    {{ quickCheckinViewText }}
                  </router-link>
                </div>
              </div>

              <!-- Streamlined Core Account Actions (3 Essential Items Only) -->
              <div class="grid grid-cols-3 gap-1.5 p-2.5">
                <router-link to="/profile" @click="closeDropdown" class="us-account-tile us-account-tile--compact">
                  <Icon name="user" size="xs" class="text-[#9aa3b8]" />
                  <span>{{ t('nav.profile') }}</span>
                </router-link>
                <router-link to="/keys" @click="closeDropdown" class="us-account-tile us-account-tile--compact">
                  <Icon name="key" size="xs" class="text-[#9aa3b8]" />
                  <span>{{ isEnLocale ? 'API Keys' : '密钥' }}</span>
                </router-link>
                <router-link to="/orders" @click="closeDropdown" class="us-account-tile us-account-tile--compact">
                  <Icon name="creditCard" size="xs" class="text-[#9aa3b8]" />
                  <span>{{ isEnLocale ? 'Orders' : '订单' }}</span>
                </router-link>
              </div>

              <!-- Admin Console Entry (Admin Only) -->
              <div v-if="authStore.isAdmin" class="border-t border-white/[0.08] px-2.5 py-2">
                <router-link
                  to="/admin/dashboard"
                  data-test="dropdown-admin-panel-link"
                  @click="closeDropdown"
                  class="flex items-center justify-between rounded-xl border border-violet-400/20 bg-violet-500/[0.1] px-3 py-2 text-[12.5px] font-medium text-violet-200 transition-colors hover:border-violet-400/40 hover:bg-violet-500/[0.18] hover:text-white"
                >
                  <span class="flex items-center gap-2">
                    <Icon name="shield" size="sm" />
                    <span>{{ isEnLocale ? 'Admin Console' : '进入管理后台' }}</span>
                  </span>
                  <svg class="h-3.5 w-3.5 opacity-70" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                    <path stroke-linecap="round" stroke-linejoin="round" d="M8.25 4.5l7.5 7.5-7.5 7.5" />
                  </svg>
                </router-link>
              </div>

              <!-- Preferences Row: Unified Segmented Language Switch + Classic UI Toggle -->
              <div class="space-y-2 border-t border-white/[0.08] px-3.5 py-3">
                <div class="flex items-center justify-between">
                  <span class="text-[11.5px] text-[#8d96ab]">{{ isEnLocale ? 'Language' : '界面语言' }}</span>
                  <div
                    role="group"
                    :aria-label="isEnLocale ? 'Switch language' : '切换界面语言'"
                    class="inline-flex h-7 items-center rounded-full border border-white/[0.12] bg-white/[0.045] p-[2.5px] shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]"
                  >
                    <button
                      type="button"
                      :aria-pressed="!isEnLocale"
                      @mouseenter="preloadLocale?.('zh')"
                      @focus="preloadLocale?.('zh')"
                      @click="handleStudioLocale('zh')"
                      class="inline-flex h-[21px] min-w-[30px] items-center justify-center rounded-full px-2.5 text-[11px] font-semibold transition-all duration-150"
                      :class="
                        !isEnLocale
                          ? 'bg-white/[0.16] text-white shadow-[inset_0_1px_0_rgba(255,255,255,0.18),0_1px_2px_rgba(0,0,0,0.28)]'
                          : 'text-[#8d98b0] hover:text-white'
                      "
                    >
                      中
                    </button>
                    <button
                      type="button"
                      :aria-pressed="isEnLocale"
                      @mouseenter="preloadLocale?.('en')"
                      @focus="preloadLocale?.('en')"
                      @click="handleStudioLocale('en')"
                      class="inline-flex h-[21px] min-w-[30px] items-center justify-center rounded-full px-2.5 text-[11px] font-semibold transition-all duration-150"
                      :class="
                        isEnLocale
                          ? 'bg-white/[0.16] text-white shadow-[inset_0_1px_0_rgba(255,255,255,0.18),0_1px_2px_rgba(0,0,0,0.28)]'
                          : 'text-[#8d98b0] hover:text-white'
                      "
                    >
                      EN
                    </button>
                  </div>
                </div>

                <button
                  v-if="isUserRoute"
                  type="button"
                  data-test="dropdown-ui-version-toggle"
                  @click="handleToggleUiVersion"
                  class="flex w-full items-center justify-between rounded-xl px-2 py-1.5 text-[12px] text-[#aeb6c8] transition-colors hover:bg-white/[0.06] hover:text-white"
                >
                  <span class="flex items-center gap-2">
                    <Icon name="swap" size="xs" />
                    <span>{{ isEnLocale ? 'Switch to Classic UI' : '切回经典旧版界面' }}</span>
                  </span>
                </button>
              </div>

              <!-- Footer: Support & Logout -->
              <div class="border-t border-white/[0.08] px-2.5 py-2">
                <div v-if="contactInfo" class="px-2 pb-1.5 text-[11px] text-[#7f899f]">
                  {{ t('common.contactSupport') }}: <span class="text-[#c5cde0]">{{ contactInfo }}</span>
                </div>
                <button
                  type="button"
                  @click="handleLogout"
                  class="flex w-full items-center gap-2 rounded-xl px-2.5 py-2 text-[12.5px] font-medium text-rose-400 transition-colors hover:bg-rose-500/12 hover:text-rose-300"
                >
                  <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.6">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      d="M15.75 9V5.25A2.25 2.25 0 0013.5 3h-6a2.25 2.25 0 00-2.25 2.25v13.5A2.25 2.25 0 007.5 21h6a2.25 2.25 0 002.25-2.25V15M12 9l-3 3m0 0l3 3m-3-3h12.75"
                    />
                  </svg>
                  <span>{{ t('nav.logout') }}</span>
                </button>
              </div>
            </div>
          </transition>
        </div>
      </div>

        <!-- Right: Classic / Admin Header Controls -->
      <div v-else class="flex shrink-0 items-center gap-1 sm:gap-2 min-[1400px]:gap-3">
        <!-- UI Version Switcher (Classic <-> Next, User Routes Only) -->
        <button
          v-if="user && isUserRoute"
          type="button"
          data-test="header-ui-version-btn"
          @click="handleToggleUiVersion"
          :class="
            isNextUi
              ? 'hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border border-white/[0.12] bg-white/[0.05] px-3 py-1 text-xs font-medium text-[#c7cedd] transition-all hover:border-white/[0.22] hover:bg-white/[0.1] hover:text-white md:inline-flex'
              : 'hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border border-violet-500/30 bg-violet-50 px-3 py-1 text-xs font-semibold text-violet-700 transition-all hover:border-violet-500/50 hover:bg-violet-100 dark:border-violet-400/35 dark:bg-violet-500/15 dark:text-violet-200 dark:hover:bg-violet-500/25 md:inline-flex'
          "
        >
          <span
            v-if="!isNextUi"
            class="h-1.5 w-1.5 rounded-full bg-violet-500 dark:bg-violet-300"
          ></span>
          <Icon v-else name="swap" size="xs" />
          <span>
            {{
              isNextUi
                ? (isEnLocale ? 'Classic UI' : '切回旧版')
                : (isEnLocale ? 'Try New UI' : '体验新版')
            }}
          </span>
        </button>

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
          :class="
            isUserShellHeader
              ? 'hidden h-9 w-9 shrink-0 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.04] text-[#b4bdd1] transition-colors hover:border-white/[0.16] hover:bg-white/[0.09] hover:text-white sm:inline-flex'
              : 'hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white sm:flex min-[1400px]:px-2.5'
          "
        >
          <Icon name="book" size="sm" />
          <span v-if="!isUserShellHeader" class="hidden min-[1400px]:inline">{{ t('nav.docs') }}</span>
        </a>

        <router-link
          v-if="!isUserShellHeader && user && channelStatusEnabled"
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
          v-if="!isUserShellHeader && user && modelPlazaEnabled"
          :to="{ path: '/model-plaza', query: { embedded: '1' } }"
          :title="t('nav.modelPlaza')"
          :aria-label="t('nav.modelPlaza')"
          data-test="header-model-plaza"
          class="hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white sm:flex min-[1400px]:px-2.5"
        >
          <Icon name="grid" size="sm" />
          <span class="hidden min-[1400px]:inline">{{ t('nav.modelPlaza') }}</span>
        </router-link>

        <!-- AI CLI Entry (in user menu below sm, icon-only until 1400px) -->
        <router-link
          v-if="!isUserShellHeader && user"
          to="/settings/cli"
          :title="t('cli.headerNavLabel')"
          :aria-label="t('cli.headerNavLabel')"
          data-test="header-ai-cli"
          class="hidden shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white sm:flex min-[1400px]:px-2.5"
        >
          <Icon name="terminal" size="sm" />
          <span class="hidden min-[1400px]:inline">{{ t('cli.headerNavLabel') }}</span>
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
            @mouseenter="prefetchQuickCheckinOnIntent"
            @focus="prefetchQuickCheckinOnIntent"
            class="header-user-pill group flex items-center gap-2 rounded-xl border px-1.5 py-1 pr-2 transition-all duration-200"
            :class="[
              identity ? `pill-tier-${identity.level}` : 'pill-neutral',
              dropdownOpen && 'is-open',
            ]"
            :style="pillTierStyle"
            :aria-label="identity ? `${t('common.userMenu')} · ${identityLabel}` : t('common.userMenu')"
            :title="identityLabel || undefined"
            :aria-expanded="dropdownOpen"
            aria-haspopup="menu"
          >
            <MemberAvatarFrame
              :level="identity?.level ?? null"
              :avatar-url="avatarUrl"
              :initials="userInitials"
              :alt="displayName"
              size="xs"
              variant="subtle"
              :show-badge="false"
              :interactive="true"
              avatar-data-test="header-avatar"
              initials-data-test="header-avatar-initials"
            />
            <div class="hidden min-w-0 text-left md:block">
              <div class="max-w-[6rem] truncate text-[13px] font-medium leading-tight text-gray-900 dark:text-white xl:max-w-[7.5rem] min-[1400px]:max-w-[10rem]" data-test="header-username">
                {{ displayName }}
              </div>
              <div class="max-w-[6rem] truncate text-[11px] leading-tight text-gray-500 dark:text-dark-400 xl:max-w-[7.5rem] min-[1400px]:max-w-[10rem]" data-test="header-user-role">
                {{ t('admin.users.roles.' + user.role) }}
              </div>
            </div>
            <Icon
              name="chevronDown"
              size="sm"
              class="hidden shrink-0 text-gray-400 transition-transform duration-200 md:block"
              :class="dropdownOpen && 'rotate-180'"
            />
          </button>

          <!-- Dropdown Menu -->
          <transition name="dropdown">
            <div
              v-if="dropdownOpen"
              class="dropdown dropdown-themed right-0 mt-2 w-64 max-w-[calc(100vw-1rem)] overflow-hidden"
              :class="identity && `menu-tier-${identity.level}`"
              :style="pillTierStyle"
            >
              <!-- Member Identity Header Card -->
              <div
                class="dropdown-member-card relative border-b px-4 py-3.5"
                :class="identity && `card-tier-${identity.level}`"
                data-test="membership-shell-card"
              >
                <div class="relative z-[1] flex items-center gap-3">
                  <MemberAvatarFrame
                    :level="identity?.level ?? null"
                    :avatar-url="avatarUrl"
                    :initials="userInitials"
                    :alt="displayName"
                    size="sm"
                    variant="subtle"
                    :show-badge="false"
                  />
                  <div class="min-w-0 flex-1">
                    <div class="truncate text-sm font-semibold text-gray-900 dark:text-white">
                      {{ displayName }}
                    </div>
                    <div class="truncate text-xs text-gray-500 dark:text-dark-300">{{ user.email }}</div>
                    <div v-if="identity" class="mt-1.5 flex items-center gap-1.5">
                      <router-link
                        to="/membership"
                        @click="closeDropdown"
                        class="header-tier-chip inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-semibold transition-transform hover:scale-[1.02]"
                        :class="`chip-tier-${identity.level}`"
                        data-test="dropdown-tier-pill"
                      >
                        <span>{{ identity.displayName }}</span>
                      </router-link>
                    </div>
                  </div>
                </div>
              </div>

              <!-- Quick Check-in Strip (Fixed 56px Slot — Zero Dropdown Height Shift) -->
              <div
                v-if="showQuickCheckinRow"
                class="dropdown-quick-checkin flex h-[56px] items-center border-b border-gray-100 px-3.5 dark:border-dark-700"
                data-test="dropdown-quick-checkin"
              >
                <div class="flex w-full items-center justify-between gap-2.5">
                  <div class="flex min-w-0 items-center gap-2">
                    <span
                      class="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg"
                      :class="
                        quickCheckedIn
                          ? 'bg-emerald-500/12 text-emerald-600 dark:bg-emerald-500/20 dark:text-emerald-300'
                          : 'bg-primary-500/12 text-primary-600 dark:bg-primary-500/20 dark:text-primary-300'
                      "
                    >
                      <svg v-if="quickCheckedIn" class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.4">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 12.75l6 6 9-13.5" />
                      </svg>
                      <svg v-else class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.9">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M6.75 3v2.25M17.25 3v2.25M3 18.75V7.5a2.25 2.25 0 012.25-2.25h13.5A2.25 2.25 0 0121 7.5v11.25m-18 0A2.25 2.25 0 005.25 21h13.5A2.25 2.25 0 0021 18.75m-18 0v-7.5A2.25 2.25 0 015.25 9h13.5A2.25 2.25 0 0121 11.25v7.5m-9-3.75l1.5 1.5 3-3.75" />
                      </svg>
                    </span>
                    <div class="min-w-0">
                      <div class="truncate text-xs font-semibold text-gray-900 dark:text-white">
                        {{ quickCheckedIn ? quickCheckinDoneText : quickCheckinTitleText }}
                      </div>
                      <div
                        class="truncate text-[11px] leading-tight"
                        :class="
                          quickCheckinEarned !== null
                            ? 'font-medium text-emerald-600 dark:text-emerald-300'
                            : 'text-gray-500 dark:text-dark-400'
                        "
                      >
                        {{ quickCheckinSubtext }}
                      </div>
                    </div>
                  </div>

                  <span
                    v-if="quickLoadingState"
                    data-test="dropdown-quick-checkin-loading"
                    class="inline-flex h-[30px] w-[52px] shrink-0 items-center justify-center rounded-lg border border-gray-200/80 bg-gray-100/80 text-primary-600 dark:border-dark-600 dark:bg-dark-800/80 dark:text-primary-300"
                    aria-busy="true"
                  >
                    <svg class="h-3.5 w-3.5 animate-spin" viewBox="0 0 24 24" fill="none">
                      <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3.5" />
                      <path class="opacity-85" fill="currentColor" d="M4 12a8 8 0 018-8v3.5a4.5 4.5 0 00-4.5 4.5H4z" />
                    </svg>
                  </span>
                  <button
                    v-else-if="quickCanCheckin"
                    type="button"
                    data-test="dropdown-quick-checkin-btn"
                    :disabled="quickCheckingIn"
                    @click.stop="handleQuickCheckin"
                    class="inline-flex h-[30px] min-w-[52px] shrink-0 items-center justify-center gap-1 rounded-lg bg-primary-600 px-3 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-primary-700 disabled:cursor-not-allowed disabled:opacity-60"
                  >
                    <svg v-if="quickCheckingIn" class="h-3 w-3 animate-spin" viewBox="0 0 24 24" fill="none">
                      <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
                      <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v4a4 4 0 00-4 4H4z" />
                    </svg>
                    <span>{{ quickCheckingIn ? quickCheckinSubmittingText : quickCheckinActionText }}</span>
                  </button>
                  <router-link
                    v-else
                    to="/rewards"
                    data-test="dropdown-quick-checkin-link"
                    @click="closeDropdown"
                    class="inline-flex h-[30px] shrink-0 items-center gap-0.5 rounded-lg border border-gray-200/80 bg-white/80 px-2.5 text-[11px] font-medium text-gray-600 transition-colors hover:border-primary-300 hover:text-primary-600 dark:border-dark-600 dark:bg-dark-800/80 dark:text-dark-200 dark:hover:border-primary-500/50 dark:hover:text-primary-300"
                  >
                    <span>{{ quickCheckinViewText }}</span>
                    <span aria-hidden="true">›</span>
                  </router-link>
                </div>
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
                <router-link
                  to="/settings/cli"
                  @click="closeDropdown"
                  class="dropdown-item min-h-[40px]"
                  data-test="dropdown-ai-cli-link"
                >
                  <Icon name="terminal" size="sm" />
                  {{ t('cli.headerNavLabel') }}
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

                <template v-if="isUserShellHeader">
                  <router-link to="/rewards" @click="closeDropdown" class="dropdown-item">
                    <Icon name="gift" size="sm" />
                    {{ isEnLocale ? 'Daily Check-in' : '每日签到与奖励' }}
                  </router-link>
                  <router-link to="/affiliate" @click="closeDropdown" class="dropdown-item">
                    <Icon name="users" size="sm" />
                    {{ isEnLocale ? 'Referral & Rewards' : '邀请返利' }}
                  </router-link>
                  <router-link to="/orders" @click="closeDropdown" class="dropdown-item">
                    <Icon name="creditCard" size="sm" />
                    {{ isEnLocale ? 'My Orders' : '我的订单' }}
                  </router-link>
                </template>

                <!-- Admin Console Shortcut when viewing User New UI as Admin -->
                <router-link
                  v-if="authStore.isAdmin && isUserShellHeader"
                  to="/admin/dashboard"
                  data-test="dropdown-admin-panel-link"
                  @click="closeDropdown"
                  class="dropdown-item"
                >
                  <Icon name="shield" size="sm" />
                  <span>{{ isEnLocale ? 'Admin Console' : '进入管理后台' }}</span>
                </router-link>

                <!-- New / Classic UI Version Switcher (User Routes Only) -->
                <button
                  v-if="isUserRoute"
                  type="button"
                  data-test="dropdown-ui-version-toggle"
                  @click="handleToggleUiVersion"
                  class="dropdown-item w-full justify-between"
                >
                  <span class="flex items-center gap-2">
                    <Icon name="swap" size="sm" />
                    <span>
                      {{
                        isNextUi
                          ? (isEnLocale ? 'Switch to Classic UI' : '切回经典旧版')
                          : (isEnLocale ? 'Try New UI' : '体验全新工作台')
                      }}
                    </span>
                  </span>
                  <span
                    v-if="!isNextUi"
                    class="rounded-full bg-violet-500/15 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-violet-600 dark:text-violet-300"
                  >
                    NEW
                  </span>
                </button>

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

    <RewardCaptchaModal
      v-if="quickCaptchaOpen"
      :open="quickCaptchaOpen"
      action="checkin"
      :captcha-required="Boolean(quickOverview?.captcha.required)"
      @close="quickCaptchaOpen = false"
      @confirmed="submitQuickCheckin"
    />
  </header>
</template>

<script setup lang="ts">
import { ref, computed, watch, defineAsyncComponent, onMounted, onBeforeUnmount } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { prefetchRouteTarget } from '@/composables/useRoutePrefetch'
import { useI18n } from 'vue-i18n'
import { setLocale, preloadLocale, ensureLocaleChunks } from '@/i18n'
import { useAppStore, useAuthStore, useOnboardingStore } from '@/stores'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { tryUseReminderStore } from '@/stores/reminders'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import SubscriptionProgressMini from '@/components/common/SubscriptionProgressMini.vue'
import AnnouncementBell from '@/components/common/AnnouncementBell.vue'
import ReminderBadge from '@/components/common/ReminderBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { BRAND_MEDIA } from '@/config/brandMedia'
import { useUserUiVersion } from '@/composables/useUserUiVersion'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { useFlagshipModels } from '@/features/model-catalog/flagships'
import { resolveRouteMetaKeys } from '@/router/title'
import { resolveSiteBillingMode } from '@/utils/siteBillingMode'
import { useShellMembership } from '@/composables/useShellMembership'
import MemberAvatarFrame from '@/components/membership/MemberAvatarFrame.vue'
import { levelTag } from '@/components/membership/presentation'
import { tierVars } from '@/components/membership/tierArt'
import { onRewardsChanged, rewardsAPI } from '@/api/rewards'
import { invalidateRewardChallenge, prefetchRewardChallenge, submitSilentCheckin } from '@/utils/rewardChallengeCache'
import type { CaptchaSubmission, RewardsOverview } from '@/types/rewards'

const RewardCaptchaModal = defineAsyncComponent(async () => {
  const [, component] = await Promise.all([
    ensureLocaleChunks?.(['rewards'], undefined, { sticky: true }),
    import('@/components/rewards/RewardCaptchaModal.vue')
  ])
  return component
})

const router = useRouter()
const route = useRoute()
const { t, locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const adminSettingsStore = useAdminSettingsStore()
const onboardingStore = useOnboardingStore()
const reminderStore = tryUseReminderStore()

function topNavPathOf(to: string | { path: string; query?: Record<string, string> }): string {
  return typeof to === 'string' ? to : to.path
}

function topNavChildReminderCount(child: TopNavChild): number {
  if (!reminderStore) return 0
  return reminderStore.getPathCount(topNavPathOf(child.to))
}

function topNavTabReminderCount(tab: TopNavTab): number {
  if (!reminderStore) return 0
  let total = reminderStore.getPathCount(topNavPathOf(tab.to))
  if (tab.children?.length) {
    const seen = new Set<string>([topNavPathOf(tab.to)])
    for (const child of tab.children) {
      const p = topNavPathOf(child.to)
      if (seen.has(p)) continue
      seen.add(p)
      total += reminderStore.getPathCount(p)
    }
  }
  return total
}

watch(
  () => authStore.isAuthenticated,
  (authed) => {
    if (!reminderStore) return
    if (authed) {
      void reminderStore.fetchSummary()
    } else {
      reminderStore.reset()
    }
  },
  { immediate: true }
)

const { isNextUi, toggleUserUiVersion } = useUserUiVersion()
const { flagships } = useFlagshipModels()
const isUserRoute = computed(() => !route.path.startsWith('/admin'))
const isUserShellHeader = computed(() => isUserRoute.value && isNextUi.value)
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const siteName = computed(() => appStore.siteName || appStore.cachedPublicSettings?.site_name || 'TTAPI')
const userShellLogo = computed(() => {
  const custom = sanitizeUrl(appStore.siteLogo || appStore.cachedPublicSettings?.site_logo || '', {
    allowRelative: true,
    allowDataUrl: true,
  })
  return custom || BRAND_MEDIA.brandMark
})

const paymentFeatureEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.payment))

const switchingStudioLocale = ref(false)

async function handleStudioLocale(code: 'zh' | 'en') {
  if (switchingStudioLocale.value || String(locale.value).toLowerCase().startsWith(code)) return
  switchingStudioLocale.value = true
  try {
    await setLocale(code)
  } finally {
    switchingStudioLocale.value = false
  }
}

function handleToggleUiVersion() {
  const next = toggleUserUiVersion()
  closeDropdown()
  appStore.showSuccess(
    next === 'next'
      ? (isEnLocale.value ? 'Switched to the new workspace UI' : '已切换至全新暗夜工作台，可随时在右上角切回经典旧版')
      : (isEnLocale.value ? 'Switched back to Classic UI' : '已切回经典旧版，可随时点击顶栏「体验新版」')
  )
}

type TopNavStudioIcon = 'image' | 'video' | 'audio' | 'canvas' | 'tools' | 'breakdown' | 'lab'
type TopNavStudioTone = 'teal' | 'sky' | 'amber' | 'violet' | 'emerald' | 'rose'

interface TopNavChild {
  label: string
  desc?: string
  icon?: TopNavStudioIcon
  tone?: TopNavStudioTone
  shortcut?: { label: string; to: TopNavChild['to'] }
  to: string | { path: string; query?: Record<string, string> }
}
interface TopNavTab {
  key: string
  label: string
  badge?: string
  to: string | { path: string; query?: Record<string, string> }
  active: boolean
  children?: TopNavChild[]
  groups?: { label: string; items: TopNavChild[] }[]
}

const openTopNavKey = ref<string | null>(null)
let topNavCloseTimer: ReturnType<typeof setTimeout> | undefined
let topNavPrefetchTimer: ReturnType<typeof setTimeout> | undefined

function cancelTopNavPrefetch() {
  clearTimeout(topNavPrefetchTimer)
}

function scheduleTopNavPrefetch(to: TopNavChild['to']) {
  cancelTopNavPrefetch()
  topNavPrefetchTimer = setTimeout(() => void prefetchRouteTarget(router, to), 60)
}

function openTopNav(tab: TopNavTab) {
  clearTimeout(topNavCloseTimer)
  openTopNavKey.value = tab.children?.length ? tab.key : null
}

function closeTopNav() {
  clearTimeout(topNavCloseTimer)
  cancelTopNavPrefetch()
  openTopNavKey.value = null
}

function scheduleTopNavClose() {
  cancelTopNavPrefetch()
  clearTimeout(topNavCloseTimer)
  topNavCloseTimer = setTimeout(closeTopNav, 120)
}

function onTopNavFocusOut(event: FocusEvent) {
  if (!(event.currentTarget as HTMLElement).contains(event.relatedTarget as Node | null)) closeTopNav()
}

function escapeTopNav(event: KeyboardEvent) {
  if (!openTopNavKey.value) return
  event.preventDefault()
  const tab = event.currentTarget as HTMLElement
  tab.querySelector<HTMLElement>('.us-top-nav-item')?.focus()
  closeTopNav()
}

watch(() => route.fullPath, () => {
  closeTopNav()
  closeDropdown()
})

const userTopNavTabs = computed<TopNavTab[]>(() => {
  const isEn = isEnLocale.value
  const p = route.path
  const latest = flagships.value
  const coreStudios: TopNavChild[] = [
    {
      label: isEn ? 'Image Studio' : '生图工作台',
      desc: `${latest.gptImage} · ${latest.seedream}`,
      icon: 'image',
      tone: 'teal',
      to: '/image-studio',
    },
  ]
  if (isFeatureFlagEnabled(FeatureFlags.videoStudio)) {
    coreStudios.push({
      label: isEn ? 'Video Studio / Digital Human' : '视频工作台 / 数字人',
      desc: isEn
        ? `${latest.seedance} · ${latest.klingEn} · Digital Human`
        : `${latest.seedance} · ${latest.klingZh} · 数字人口播`,
      icon: 'video',
      tone: 'sky',
      to: '/video-studio',
    })
  }
  if (isFeatureFlagEnabled(FeatureFlags.creativeCanvas)) {
    coreStudios.push(
      {
        label: isEn ? 'Audio Studio' : '音频工坊',
        desc: isEn
          ? `${latest.suno} Songs · TTS · Voice Cloning`
          : `${latest.suno} 写歌配乐 · 语音配音 · 声纹克隆`,
        icon: 'audio',
        tone: 'amber',
        to: '/audio-studio',
      },
      {
        label: isEn ? 'Infinite Canvas' : '无限创意画布',
        desc: isEn ? 'Node-based workflow' : '节点式图文视频编排',
        icon: 'canvas',
        tone: 'violet',
        to: '/creative-canvas',
      },
    )
  }
  const creatorTools: TopNavChild[] = [
    {
      label: isEn ? 'Media Tools' : '媒体工具箱',
      desc: t('mediaTools.menu'),
      icon: 'tools',
      tone: 'emerald',
      to: '/media-tools',
    },
    {
      label: isEn ? 'Video Breakdown' : '视频拆解复刻',
      desc: isEn ? 'Frame breakdown & viral clone recipes' : '逐帧拉片 · 爆款钩子与复刻配方',
      icon: 'breakdown',
      tone: 'rose',
      to: '/video-breakdown',
    },
  ]
  if (isFeatureFlagEnabled(FeatureFlags.playground)) {
    creatorTools.push({
      label: isEn ? 'AI Lab' : 'AI 实验室',
      desc: isEn ? 'Library sandbox · Live preview · Dual compare' : '灵感试跑 · 实时沙箱 · 双模型对比',
      icon: 'lab',
      tone: 'teal',
      to: '/playground',
    })
  }

  const modelsChildren: TopNavChild[] = []
  if (modelPlazaEnabled.value) {
    modelsChildren.push({
      label: isEn ? 'Model Plaza' : '模型广场',
      desc: isEn ? 'Catalog & live pricing' : '全线模型与实时定价',
      to: { path: '/model-plaza', query: { embedded: '1' } },
    })
  }
  if (channelStatusEnabled.value) {
    modelsChildren.push({
      label: isEn ? 'Model Status' : '模型状态',
      desc: isEn ? 'Live availability & latency' : '实时可用性与延迟监控',
      to: '/monitor',
    })
  }

  const devChildren: TopNavChild[] = [
    { label: isEn ? 'API Keys' : 'API 密钥管理', desc: isEn ? 'Keys, quotas & groups' : '创建密钥与分组配额', to: '/keys' },
    { label: isEn ? 'AI CLI Setup' : 'CLI 一键配置', desc: 'Claude Code · Codex · Gemini', to: '/settings/cli' },
  ]
  if (isFeatureFlagEnabled(FeatureFlags.mcp)) {
    devChildren.push({ label: 'MCP', desc: isEn ? 'Model Context Protocol' : '协议工具接入', to: '/settings/mcp' })
  }
  if (isFeatureFlagEnabled(FeatureFlags.availableChannels)) {
    devChildren.push({ label: isEn ? 'Channels' : '可用渠道', desc: isEn ? 'Routes & multipliers' : '路由池与倍率查看', to: '/available-channels' })
  }

  const billingChildren: TopNavChild[] = []
  if (isFeatureFlagEnabled(FeatureFlags.payment)) {
    billingChildren.push({ label: isEn ? 'Top Up & Plans' : '充值与订阅', desc: isEn ? 'Balance & monthly plans' : '余额充值与套餐购买', to: '/purchase' })
  }
  if (isFeatureFlagEnabled(FeatureFlags.subscription)) {
    billingChildren.push({ label: isEn ? 'My Subscriptions' : '我的订阅', desc: isEn ? 'Active quotas & reset' : '订阅周期进度与重置卡', to: '/subscriptions' })
  }
  billingChildren.push(
    { label: isEn ? 'Shop' : '精选商城', desc: isEn ? 'Reset cards & seats' : '重置卡与独立商品', to: '/shop' },
    { label: isEn ? 'Orders' : '我的订单', desc: isEn ? 'Invoices & receipts' : '交易与履约记录', to: '/orders' },
    { label: isEn ? 'Redeem Code' : '兑换码充值', desc: isEn ? 'Gift & voucher codes' : '礼品卡与额度兑换', to: '/redeem' },
  )

  const workspaceChildren: TopNavChild[] = [
    { label: isEn ? 'Workspace Home' : '聚合工作台', desc: isEn ? 'Web studios & developer entry' : '网页工坊与开发者直连入口', to: '/dashboard' },
  ]
  if (isFeatureFlagEnabled(FeatureFlags.teamWorkspace)) {
    workspaceChildren.push({
      label: isEn ? 'Team Workspace' : '团队工作区',
      desc: isEn ? 'Shared pool & seats' : '多人协作与共享配额',
      to: '/teams',
    })
  }

  workspaceChildren.push({
    label: isEn ? 'Personal Assets' : '个人数字资产',
    desc: isEn ? 'Characters, voices & persistent assets' : '角色卡 · 声纹 · 三视图 · 数字人底片',
    to: '/assets',
  })

  const tabs: TopNavTab[] = [
    {
      key: 'overview',
      label: isEn ? 'Workspace' : '工作台',
      to: '/dashboard',
      active: p === '/dashboard' || p.startsWith('/teams') || p.startsWith('/assets'),
      children: workspaceChildren,
    },
    {
      key: 'studio',
      label: isEn ? 'AI Studios' : '聚合工坊',
      to: '/image-studio',
      active:
        p.startsWith('/video-studio') ||
        p.startsWith('/image-studio') ||
        p.startsWith('/audio-studio') ||
        p.startsWith('/creative-canvas') ||
        p.startsWith('/media-tools') ||
        p.startsWith('/video-breakdown') ||
        p.startsWith('/playground') ||
        p.startsWith('/batch-image'),
      children: [...coreStudios, ...creatorTools],
      groups: [
        { label: isEn ? 'Core Studios' : '核心创作', items: coreStudios },
        { label: isEn ? 'Creator Tools' : '效率工具', items: creatorTools },
      ],
    },
    {
      key: 'library',
      label: isEn ? 'Inspiration' : '灵感广场',
      badge: 'NEW',
      to: '/gallery',
      active: p.startsWith('/gallery') || p.startsWith('/library'),
      children: [
        {
          label: isEn ? 'Gallery' : '作品画廊',
          desc: isEn ? 'AI video & image showcase · One-click remix' : '社区与官方 AI 作品 · 一键拍同款',
          to: '/gallery',
        },
        {
          label: isEn ? 'Skills & Ads Library' : '实测与 Skill 库',
          desc: isEn ? 'Skills · Viral Ads · ASO · Playbooks' : 'Skills · 爆款广告 · ASO · 创作配方',
          to: '/library',
        },
      ],
    },
  ]

  if (modelsChildren.length > 0) {
    tabs.push({
      key: 'models',
      label: modelsChildren[0].label,
      to: modelsChildren[0].to,
      active: p.startsWith('/model-plaza') || p.startsWith('/monitor') || p.startsWith('/status'),
      children: modelsChildren.length > 1 ? modelsChildren : undefined,
    })
  }

  tabs.push(
    {
      key: 'developer',
      label: isEn ? 'API & CLI' : 'API 与 CLI',
      to: '/keys',
      active:
        p.startsWith('/keys') ||
        p.startsWith('/available-channels') ||
        p.startsWith('/settings/cli') ||
        p.startsWith('/settings/mcp'),
      children: devChildren,
    },
    {
      key: 'usage',
      label: isEn ? 'Activity' : '使用记录',
      to: '/usage',
      active: p.startsWith('/usage'),
    },
    {
      key: 'billing',
      label: isEn ? 'Plans & Shop' : '订阅商城',
      to: billingChildren[0]?.to || '/shop',
      active:
        p.startsWith('/purchase') ||
        p.startsWith('/subscriptions') ||
        p.startsWith('/shop') ||
        p.startsWith('/orders') ||
        p.startsWith('/redeem'),
      children: billingChildren,
    },
  )

  return tabs
})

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
const pillTierStyle = computed(() =>
  identity.value ? tierVars(identity.value.level) : undefined
)
const dropdownOpen = ref(false)
const dropdownRef = ref<HTMLElement | null>(null)
const userMenuButtonRef = ref<HTMLButtonElement | null>(null)
const contactInfo = computed(() => appStore.contactInfo)
const docUrl = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.doc_url || appStore.docUrl || ''))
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

function tOr(key: string, fallback: string, params?: Record<string, unknown>) {
  const translated = params ? t(key, params) : t(key)
  return translated === key ? fallback : translated
}

// ==================== Quick Check-in in User Dropdown ====================
const QUICK_CHECKIN_CACHE_KEY = 'sub2api:quick-checkin:v1'

interface CachedQuickCheckin {
  uid: number
  date: string
  disabled: boolean
  overview: RewardsOverview | null
}

function localDateStamp(): string {
  const d = new Date()
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

function readCachedQuickCheckin(uid: number | undefined): CachedQuickCheckin | null {
  if (!uid || typeof sessionStorage === 'undefined') return null
  try {
    const raw = sessionStorage.getItem(QUICK_CHECKIN_CACHE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<CachedQuickCheckin>
    if (parsed.uid !== uid || parsed.date !== localDateStamp()) return null
    return {
      uid,
      date: parsed.date,
      disabled: Boolean(parsed.disabled),
      overview: parsed.overview ?? null,
    }
  } catch {
    return null
  }
}

function writeCachedQuickCheckin(uid: number, disabled: boolean, ov: RewardsOverview | null): void {
  if (typeof sessionStorage === 'undefined') return
  try {
    const payload: CachedQuickCheckin = {
      uid,
      date: localDateStamp(),
      disabled,
      overview: ov,
    }
    sessionStorage.setItem(QUICK_CHECKIN_CACHE_KEY, JSON.stringify(payload))
  } catch {
    // Ignore storage failures.
  }
}

function clearCachedQuickCheckin(): void {
  if (typeof sessionStorage === 'undefined') return
  try {
    sessionStorage.removeItem(QUICK_CHECKIN_CACHE_KEY)
  } catch {
    // Ignore storage failures.
  }
}

const initialQuickCache = readCachedQuickCheckin(user.value?.id)
const quickOverview = ref<RewardsOverview | null>(initialQuickCache?.overview ?? null)
// Leave live-fetch owner unset on cold session hydration so SWR still reconciles once per session.
const quickOverviewUserId = ref<number | null>(null)
const quickCheckinDisabled = ref<boolean>(initialQuickCache?.disabled ?? false)
const quickCheckingIn = ref(false)
const quickCaptchaOpen = ref(false)
const quickCheckinEarned = ref<number | null>(null)
let quickOverviewInFlight: Promise<void> | null = null

const quickCheckinFeatureAvailable = computed(
  () => Boolean(user.value) && !authStore.isSimpleMode && !appStore.backendModeEnabled
)
const showQuickCheckinRow = computed(
  () => quickCheckinFeatureAvailable.value && !quickCheckinDisabled.value
)
const quickLoadingState = computed(
  () => showQuickCheckinRow.value && quickOverview.value === null
)
const quickCheckedIn = computed(() => Boolean(quickOverview.value?.checkin?.checked_in_today))
const quickCanCheckin = computed(() =>
  Boolean(quickOverview.value?.eligibility?.eligible && !quickCheckedIn.value)
)

const quickCheckinTitleText = computed(() => tOr('rewards.center.quickCheckinTitle', '每日签到'))
const quickCheckinActionText = computed(() => tOr('rewards.center.quickCheckinAction', '签到'))
const quickCheckinSubmittingText = computed(() => tOr('rewards.center.quickCheckinSubmitting', '签到中...'))
const quickCheckinLoadingText = computed(() => tOr('rewards.center.quickCheckinLoading', '同步状态中...'))
const quickCheckinDoneText = computed(() => tOr('rewards.center.quickCheckinDone', '今日已签'))
const quickCheckinViewText = computed(() => tOr('rewards.center.quickCheckinViewPage', '详情'))
const quickCheckinSubtext = computed(() => {
  const ov = quickOverview.value
  if (!ov) return quickCheckinLoadingText.value
  if (quickCheckinEarned.value !== null) {
    const amount = formatHeaderMoney(quickCheckinEarned.value)
    return tOr(
      'rewards.center.quickCheckinEarned',
      `+${amount} · 连签 ${ov.checkin.current_streak} 天`,
      { amount, current: ov.checkin.current_streak }
    )
  }
  if (!ov.eligibility.eligible) {
    return tOr('rewards.center.quickCheckinIneligible', '未满足参与门槛')
  }
  if (ov.checkin.current_streak > 0) {
    return tOr(
      'rewards.center.quickCheckinStreak',
      `连签 ${ov.checkin.current_streak} 天 · ${ov.checkin.cycle_day}/${ov.checkin.cycle_days}`,
      {
        current: ov.checkin.current_streak,
        day: ov.checkin.cycle_day,
        total: ov.checkin.cycle_days,
      }
    )
  }
  return tOr('rewards.center.quickCheckinReadyHint', '点击领今日限时额度')
})

function prefetchQuickCheckinOnIntent() {
  if (!quickCheckinFeatureAvailable.value || quickCheckinDisabled.value) return
  if (quickOverview.value && quickOverviewUserId.value === user.value?.id) {
    void prefetchQuickChallenge()
    return
  }
  void loadQuickCheckinState()
}

function prefetchQuickChallenge() {
  const ov = quickOverview.value
  if (
    !ov ||
    !ov.enabled ||
    !ov.checkin_enabled ||
    !ov.eligibility.eligible ||
    ov.checkin.checked_in_today ||
    ov.captcha.required
  ) {
    invalidateRewardChallenge('checkin')
    return
  }
  void prefetchRewardChallenge('checkin', user.value?.id ?? null)
}

async function loadQuickCheckinState(force = false) {
  if (!quickCheckinFeatureAvailable.value || !user.value?.id) return
  const uid = user.value.id
  if (!force && quickOverview.value && quickOverviewUserId.value === uid) {
    void prefetchQuickChallenge()
    return
  }
  if (quickOverviewInFlight) return quickOverviewInFlight
  quickOverviewInFlight = (async () => {
    try {
      const ov = await rewardsAPI.getOverview()
      if (user.value?.id !== uid) return
      const disabled = !(ov?.enabled && ov?.checkin_enabled)
      quickCheckinDisabled.value = disabled
      quickOverview.value = disabled ? null : ov
      quickOverviewUserId.value = uid
      writeCachedQuickCheckin(uid, disabled, disabled ? null : ov)
      if (!disabled) {
        void prefetchQuickChallenge()
      }
    } catch {
      // Fail silently when rewards module is unavailable or unmocked.
      if (!quickOverview.value) {
        quickCheckinDisabled.value = true
      }
    } finally {
      quickOverviewInFlight = null
    }
  })()
  return quickOverviewInFlight
}

async function handleQuickCheckin() {
  if (!quickCanCheckin.value || quickCheckingIn.value || !quickOverview.value) return
  if (quickOverview.value.captcha.required) {
    closeDropdown()
    quickCaptchaOpen.value = true
    return
  }
  await submitQuickCheckin()
}

async function submitQuickCheckin(proof?: CaptchaSubmission) {
  quickCaptchaOpen.value = false
  quickCheckingIn.value = true
  const uid = user.value?.id ?? null
  try {
    const res = proof
      ? await rewardsAPI.checkin(proof)
      : await submitSilentCheckin(uid, () => (user.value?.id ?? null) === uid && quickOverview.value?.captcha.required === false)
    if (!res || (user.value?.id ?? null) !== uid) return
    const earned = Number(res.final_credit || 0) + Number(res.streak_bonus_credit || 0)
    quickCheckinEarned.value = earned
    if (quickOverview.value) {
      const updated: RewardsOverview = {
        ...quickOverview.value,
        checkin: {
          ...quickOverview.value.checkin,
          checked_in_today: true,
          current_streak: res.current_streak,
          cycle_day: res.cycle_day,
        },
      }
      quickOverview.value = updated
      if (user.value?.id) {
        writeCachedQuickCheckin(user.value.id, false, updated)
      }
    }
    if (typeof appStore.showSuccess === 'function') {
      if (res.card_drops && res.card_drops.length > 0) {
        appStore.showSuccess(
          tOr('rewards.cards.droppedHint', `掉落 ${res.card_drops.length} 张收藏卡`, {
            count: res.card_drops.length,
          })
        )
      } else {
        const title = tOr('rewards.center.checkinSuccessTitle', '签到成功')
        appStore.showSuccess(`${title} · +${formatHeaderMoney(earned)}`)
      }
    }
  } catch (err: any) {
    invalidateRewardChallenge('checkin')
    if (typeof appStore.showError === 'function') {
      appStore.showError(err?.message || t('common.unknownError'))
    }
  } finally {
    quickCheckingIn.value = false
  }
}

watch(dropdownOpen, (open) => {
  if (open) {
    void loadQuickCheckinState()
  }
})

watch(
  () => user.value?.id,
  (nextId, prevId) => {
    if (nextId !== prevId) {
      const cached = readCachedQuickCheckin(nextId)
      quickOverview.value = cached?.overview ?? null
      quickOverviewUserId.value = null
      quickCheckinDisabled.value = cached?.disabled ?? false
      quickCheckinEarned.value = null
      invalidateRewardChallenge('checkin')
      if (!nextId) clearCachedQuickCheckin()
    }
  }
)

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
  if (event.key !== 'Escape') return
  if (openTopNavKey.value) closeTopNav()
  if (dropdownOpen.value) {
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
    if (!quickCheckingIn.value) {
      quickOverviewUserId.value = null
      invalidateRewardChallenge('checkin')
      clearCachedQuickCheckin()
      if (dropdownOpen.value) {
        void loadQuickCheckinState(true)
      }
    }
  })
  stopRewardsSync = listener.off
})

onBeforeUnmount(() => {
  closeTopNav()
  document.removeEventListener('click', handleClickOutside)
  document.removeEventListener('keydown', handleKeydown)
  stopRewardsSync?.()
})
</script>

<style scoped>
/* Low-profile Member Identity Pill */
.header-user-pill {
  background: rgba(255, 255, 255, 0.56);
  border-color: rgba(226, 232, 240, 0.72);
  box-shadow: none;
}
.header-user-pill:hover,
.header-user-pill.is-open {
  background: rgba(255, 255, 255, 0.94);
  border-color: rgba(203, 213, 225, 0.92);
  box-shadow: 0 2px 8px -4px rgba(15, 23, 42, 0.14);
}

.dark .header-user-pill {
  background: rgba(30, 41, 59, 0.45);
  border-color: rgba(51, 65, 85, 0.65);
}
.dark .header-user-pill:hover,
.dark .header-user-pill.is-open {
  background: rgba(30, 41, 59, 0.88);
  border-color: rgba(100, 116, 139, 0.55);
  box-shadow: 0 4px 12px -6px rgba(0, 0, 0, 0.45);
}

.header-user-pill[class*='pill-tier-']:not(.pill-tier-0):not(.pill-tier-6) {
  border-color: color-mix(in srgb, var(--tier-core) 18%, #e2e8f0);
  background: color-mix(in srgb, var(--tier-light) 14%, rgba(255, 255, 255, 0.72));
}
.header-user-pill[class*='pill-tier-']:not(.pill-tier-0):not(.pill-tier-6):hover,
.header-user-pill[class*='pill-tier-']:not(.pill-tier-0):not(.pill-tier-6).is-open {
  border-color: color-mix(in srgb, var(--tier-core) 32%, #cbd5e1);
  background: rgba(255, 255, 255, 0.95);
}
.dark .header-user-pill[class*='pill-tier-']:not(.pill-tier-0):not(.pill-tier-6) {
  border-color: color-mix(in srgb, var(--tier-glow) 20%, #334155);
  background: color-mix(in srgb, var(--tier-core) 10%, rgba(15, 23, 42, 0.6));
}

/* Lv.6 King Subtle Warm Trim */
.header-user-pill.pill-tier-6 {
  border-color: rgba(182, 144, 68, 0.34);
  background: linear-gradient(135deg, rgba(251, 247, 238, 0.82) 0%, rgba(255, 255, 255, 0.86) 100%);
}
.header-user-pill.pill-tier-6:hover,
.header-user-pill.pill-tier-6.is-open {
  border-color: rgba(186, 142, 58, 0.54);
  background: #fdfbf5;
}
.header-user-pill.pill-tier-6 [data-test='header-username'] {
  color: #241d14;
}
.header-user-pill.pill-tier-6 [data-test='header-user-role'] {
  color: #705d42;
}

.dark .header-user-pill.pill-tier-6 {
  border-color: rgba(212, 175, 90, 0.36);
  background: linear-gradient(135deg, rgba(39, 33, 24, 0.78) 0%, rgba(21, 18, 13, 0.72) 100%);
}
.dark .header-user-pill.pill-tier-6:hover,
.dark .header-user-pill.pill-tier-6.is-open {
  border-color: rgba(242, 210, 124, 0.58);
  background: rgba(42, 35, 25, 0.92);
}
.dark .header-user-pill.pill-tier-6 [data-test='header-username'] {
  color: #fef3c7;
}
.dark .header-user-pill.pill-tier-6 [data-test='header-user-role'] {
  color: rgba(235, 212, 157, 0.78);
}

/* Miniature Metallic Tier Nameplate Chip */
.header-tier-chip {
  line-height: 1.25;
  border: 1px solid color-mix(in srgb, var(--tier-core) 28%, transparent);
  background: linear-gradient(135deg, color-mix(in srgb, var(--tier-light) 75%, white), color-mix(in srgb, var(--tier-glow) 22%, white));
  color: var(--tier-ink);
}
.dark .header-tier-chip {
  border-color: color-mix(in srgb, var(--tier-glow) 34%, transparent);
  background: linear-gradient(135deg, color-mix(in srgb, var(--tier-core) 38%, #0f172a), color-mix(in srgb, var(--tier-ink) 45%, #0f172a));
  color: var(--tier-night);
}
.header-tier-chip.chip-tier-6 {
  border-color: rgba(196, 156, 74, 0.72);
  background: linear-gradient(135deg, #3c3224 0%, #231d14 100%);
  color: #f8e09a;
}

/* Seamless Vertical-Gradient Dropdown Surface (Eliminates Harsh Pure-White Bottom Cut) */
.dropdown-themed {
  background: linear-gradient(180deg, #f8fafb 0%, #f4f7f9 100%) !important;
  border: 1px solid rgba(203, 213, 225, 0.78);
}
.dark .dropdown-themed {
  background: linear-gradient(180deg, #1b2434 0%, #111827 100%) !important;
  border-color: rgba(51, 65, 85, 0.85);
}

.dropdown-themed[class*='menu-tier-']:not(.menu-tier-0):not(.menu-tier-6) {
  background: linear-gradient(
    180deg,
    color-mix(in srgb, var(--tier-light) 42%, #ffffff) 0%,
    color-mix(in srgb, var(--tier-light) 20%, #f8fafc) 38%,
    color-mix(in srgb, var(--tier-light) 8%, #f6f8fa) 100%
  ) !important;
  border-color: color-mix(in srgb, var(--tier-core) 24%, #e2e8f0);
}
.dark .dropdown-themed[class*='menu-tier-']:not(.menu-tier-0):not(.menu-tier-6) {
  background: linear-gradient(
    180deg,
    color-mix(in srgb, var(--tier-core) 20%, #1b2434) 0%,
    color-mix(in srgb, var(--tier-core) 10%, #131b29) 42%,
    #0f172a 100%
  ) !important;
  border-color: color-mix(in srgb, var(--tier-glow) 26%, #334155);
}

/* Lv.6 Light Dropdown: Warm Obsidian-Gold Top Softly Blending Into Warm Champagne-Pearl Menu Body */
.dropdown-themed.menu-tier-6 {
  background: linear-gradient(180deg, #ece3cf 0%, #f4ede0 34%, #faf6ed 100%) !important;
  border-color: rgba(182, 144, 68, 0.42);
  box-shadow: 0 18px 38px -18px rgba(48, 36, 16, 0.28), 0 4px 12px -6px rgba(48, 36, 16, 0.14);
}
.dropdown-themed.menu-tier-6 :deep(.border-t),
.dropdown-themed.menu-tier-6 :deep(.border-b) {
  border-color: rgba(168, 132, 62, 0.16);
}
.dropdown-themed.menu-tier-6 :deep(.dropdown-item:hover) {
  background-color: rgba(182, 142, 66, 0.11);
}
.dark .dropdown-themed.menu-tier-6 {
  background: linear-gradient(180deg, #272118 0%, #1b1711 45%, #13100c 100%) !important;
  border-color: rgba(212, 175, 90, 0.34);
}
.dark .dropdown-themed.menu-tier-6 :deep(.border-t),
.dark .dropdown-themed.menu-tier-6 :deep(.border-b) {
  border-color: rgba(212, 175, 90, 0.16);
}

/* Dropdown Member Identity Banner */
.dropdown-member-card {
  border-bottom-color: rgba(148, 163, 184, 0.18);
  background: linear-gradient(180deg, rgba(241, 245, 249, 0.65) 0%, rgba(248, 250, 252, 0.15) 100%);
}
.dark .dropdown-member-card {
  border-bottom-color: rgba(71, 85, 105, 0.35);
  background: linear-gradient(180deg, rgba(30, 41, 59, 0.72) 0%, rgba(15, 23, 42, 0.18) 100%);
}
.dropdown-member-card[class*='card-tier-']:not(.card-tier-0):not(.card-tier-6) {
  border-bottom-color: color-mix(in srgb, var(--tier-core) 16%, transparent);
  background:
    radial-gradient(16rem 8rem at 0% 0%, color-mix(in srgb, var(--tier-glow) 22%, transparent), transparent 72%),
    linear-gradient(180deg, color-mix(in srgb, var(--tier-light) 55%, white) 0%, color-mix(in srgb, var(--tier-light) 18%, transparent) 100%);
}
.dark .dropdown-member-card[class*='card-tier-']:not(.card-tier-0):not(.card-tier-6) {
  border-bottom-color: color-mix(in srgb, var(--tier-glow) 18%, transparent);
  background:
    radial-gradient(16rem 8rem at 0% 0%, color-mix(in srgb, var(--tier-glow) 20%, transparent), transparent 72%),
    linear-gradient(180deg, color-mix(in srgb, var(--tier-core) 26%, #1e293b) 0%, rgba(15, 23, 42, 0.12) 100%);
}
.dropdown-member-card.card-tier-6 {
  background:
    radial-gradient(14rem 8rem at 8% 0%, rgba(226, 188, 98, 0.3), transparent 74%),
    linear-gradient(180deg, #3c3325 0%, #2d261c 74%, #473c2b 100%);
  border-bottom-color: rgba(212, 175, 90, 0.36);
}
.dark .dropdown-member-card.card-tier-6 {
  background:
    radial-gradient(14rem 8rem at 8% 0%, rgba(212, 175, 90, 0.26), transparent 72%),
    linear-gradient(180deg, #2b2419 0%, #1b1711 100%);
  border-bottom-color: rgba(212, 175, 90, 0.24);
}
.dropdown-member-card.card-tier-6 .text-gray-900 {
  color: #fef3c7;
}
.dropdown-member-card.card-tier-6 .text-gray-500 {
  color: rgba(242, 224, 178, 0.84);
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
