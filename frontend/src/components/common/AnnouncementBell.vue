<template>
  <div ref="containerRef" class="relative">
    <!-- Message Center Trigger -->
    <button
      type="button"
      data-test="announcement-trigger"
      :aria-label="triggerAriaLabel"
      :aria-expanded="isPanelOpen"
      aria-haspopup="dialog"
      :title="t('announcements.centerTitle')"
      @click="togglePanel"
      class="group/msg relative inline-flex h-8 shrink-0 items-center justify-center rounded-full border transition-all duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-violet-400/70 active:scale-[0.98]"
      :class="[
        totalBadgeCount > 0 ? 'gap-1.5 pl-2.5 pr-1.5' : 'w-8',
        triggerToneClass
      ]"
    >
      <!-- Custom Geometric Message Bubble Icon -->
      <svg
        class="h-[15px] w-[15px] shrink-0 transition-transform duration-150 group-hover/msg:scale-[1.04]"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="1.85"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M4 7.5A2.5 2.5 0 0 1 6.5 5h11A2.5 2.5 0 0 1 20 7.5v7A2.5 2.5 0 0 1 17.5 17H9l-4.2 3.15A.5.5 0 0 1 4 19.75V7.5Z" />
        <path d="M8.5 10.5h7" />
        <path d="M8.5 13.5h4.5" />
      </svg>

      <!-- Static Violet Count Pill (Announcements + Actionable Reminders) -->
      <span
        v-if="totalBadgeCount > 0"
        data-test="announcement-unread-badge"
        class="inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-[#7c5cff] px-1.5 font-mono text-[10.5px] font-semibold leading-none text-white tabular-nums shadow-[0_2px_8px_rgba(124,92,255,0.42)]"
      >
        {{ formattedBadgeCount }}
      </span>
    </button>

    <!-- Anchored Top-Right Message Center Popover -->
    <Transition name="popover-panel">
      <div
        v-if="isPanelOpen"
        role="dialog"
        :aria-label="t('announcements.centerTitle')"
        data-test="announcement-popover"
        class="absolute right-0 top-full z-50 mt-2.5 w-[380px] max-w-[calc(100vw-1rem)] overflow-hidden rounded-2xl border backdrop-blur-xl"
        :class="
          isStudio
            ? 'border-white/[0.12] bg-[#161b28]/[0.97] text-[#eef2ff] shadow-[0_26px_64px_rgba(0,0,0,0.65),inset_0_1px_0_rgba(255,255,255,0.08)]'
            : 'border-gray-200/90 bg-white/[0.97] text-gray-900 shadow-[0_22px_50px_rgba(15,23,42,0.14)] dark:border-white/[0.12] dark:bg-[#161b28]/[0.97] dark:text-[#eef2ff] dark:shadow-[0_26px_64px_rgba(0,0,0,0.65),inset_0_1px_0_rgba(255,255,255,0.08)]'
        "
      >
        <!-- Popover Header -->
        <div
          class="border-b px-4 pb-3 pt-3.5"
          :class="isStudio ? 'border-white/[0.08]' : 'border-gray-100 dark:border-white/[0.08]'"
        >
          <div class="flex items-center justify-between gap-2">
            <div class="flex min-w-0 items-center gap-2">
              <h2
                class="truncate text-[13.5px] font-semibold tracking-[-0.01em]"
                :class="isStudio ? 'text-white' : 'text-gray-900 dark:text-white'"
              >
                {{ t('announcements.centerTitle') }}
              </h2>
              <span
                v-if="totalBadgeCount > 0"
                class="inline-flex shrink-0 items-center rounded-full px-2 py-0.5 font-mono text-[10.5px] font-semibold tabular-nums"
                :class="
                  isStudio
                    ? 'border border-violet-400/25 bg-violet-500/15 text-violet-200'
                    : 'border border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-400/25 dark:bg-violet-500/15 dark:text-violet-200'
                "
              >
                {{ formattedBadgeCount }}
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-1">
              <button
                v-if="unreadCount > 0 && activeTab !== 'messages'"
                type="button"
                :disabled="loading"
                data-test="announcement-mark-all-read"
                @click="markAllAsRead"
                class="rounded-lg px-2 py-1 text-[11.5px] font-medium transition-colors disabled:opacity-50"
                :class="
                  isStudio
                    ? 'text-violet-300 hover:bg-white/[0.06] hover:text-violet-200'
                    : 'text-violet-600 hover:bg-violet-50 hover:text-violet-700 dark:text-violet-300 dark:hover:bg-white/[0.06] dark:hover:text-violet-200'
                "
              >
                {{ t('announcements.markAllRead') }}
              </button>
              <button
                type="button"
                :aria-label="t('common.close')"
                @click="closePanel"
                class="inline-flex h-7 w-7 items-center justify-center rounded-lg transition-colors"
                :class="
                  isStudio
                    ? 'text-[#8d96ab] hover:bg-white/[0.07] hover:text-white'
                    : 'text-gray-400 hover:bg-gray-100 hover:text-gray-700 dark:text-[#8d96ab] dark:hover:bg-white/[0.07] dark:hover:text-white'
                "
              >
                <Icon name="x" size="xs" />
              </button>
            </div>
          </div>

          <!-- Compact Filter Tabs -->
          <div
            role="tablist"
            class="mt-2.5 inline-flex w-full items-center rounded-xl border p-0.5"
            :class="
              isStudio
                ? 'border-white/[0.08] bg-white/[0.035]'
                : 'border-gray-200/80 bg-gray-100/80 dark:border-white/[0.08] dark:bg-white/[0.035]'
            "
          >
            <button
              v-for="tab in filterTabs"
              :key="tab.id"
              type="button"
              role="tab"
              :aria-selected="activeTab === tab.id"
              :data-test="`message-tab-${tab.id}`"
              @click="activeTab = tab.id"
              class="inline-flex flex-1 items-center justify-center gap-1.5 rounded-[9px] px-2.5 py-1 text-[11.5px] font-medium transition-all duration-150"
              :class="
                activeTab === tab.id
                  ? isStudio
                    ? 'bg-white/[0.13] text-white shadow-[inset_0_1px_0_rgba(255,255,255,0.14)]'
                    : 'bg-white text-gray-900 shadow-xs dark:bg-white/[0.13] dark:text-white dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.14)]'
                  : isStudio
                    ? 'text-[#8c96ac] hover:text-[#dbe2f2]'
                    : 'text-gray-500 hover:text-gray-800 dark:text-[#8c96ac] dark:hover:text-[#dbe2f2]'
              "
            >
              <span>{{ tab.label }}</span>
              <span
                v-if="tab.count > 0"
                class="inline-flex min-w-[16px] items-center justify-center rounded-full px-1 font-mono text-[10px] font-semibold leading-[15px] tabular-nums"
                :class="
                  activeTab === tab.id
                    ? isStudio
                      ? 'bg-violet-400/25 text-violet-100'
                      : 'bg-violet-100 text-violet-700 dark:bg-violet-400/25 dark:text-violet-100'
                    : isStudio
                      ? 'bg-white/[0.08] text-[#aeb7cb]'
                      : 'bg-gray-200/90 text-gray-600 dark:bg-white/[0.08] dark:text-[#aeb7cb]'
                "
              >
                {{ tab.count > 99 ? '99+' : tab.count }}
              </span>
            </button>
          </div>
        </div>

        <!-- Popover Body -->
        <div class="announcement-scroll max-h-[420px] overflow-y-auto">
          <!-- Loading -->
          <div v-if="loading && activeTab !== 'messages' && actionMessages.length === 0" class="flex items-center justify-center py-12">
            <div
              class="h-6 w-6 animate-spin rounded-full border-2"
              :class="
                isStudio
                  ? 'border-white/15 border-t-violet-400'
                  : 'border-gray-200 border-t-violet-600 dark:border-white/15 dark:border-t-violet-400'
              "
            />
          </div>

          <template v-else>
            <!-- Actionable Reminders Section -->
            <section v-if="showActionSection && actionMessages.length > 0" data-test="message-reminders-section">
              <div
                v-if="activeTab === 'all'"
                class="flex items-center justify-between px-4 pb-1.5 pt-2.5 text-[10.5px] font-semibold uppercase tracking-[0.06em]"
                :class="isStudio ? 'text-[#7f899f]' : 'text-gray-400 dark:text-[#7f899f]'"
              >
                <span>{{ t('announcements.actionSection') }}</span>
                <span class="font-mono tabular-nums">{{ actionTotalCount }}</span>
              </div>

              <div
                class="divide-y"
                :class="isStudio ? 'divide-white/[0.06]' : 'divide-gray-100 dark:divide-white/[0.06]'"
              >
                <button
                  v-for="entry in actionMessages"
                  :key="entry.id"
                  type="button"
                  data-test="message-reminder-item"
                  @click="openActionMessage(entry)"
                  class="group flex w-full items-center gap-3 px-4 py-3 text-left transition-colors"
                  :class="
                    isStudio
                      ? 'bg-violet-500/[0.045] hover:bg-white/[0.065]'
                      : 'bg-violet-50/40 hover:bg-violet-50/80 dark:bg-violet-500/[0.045] dark:hover:bg-white/[0.065]'
                  "
                >
                  <!-- Semantic Category Icon -->
                  <span
                    class="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border"
                    :class="categoryBadgeClass(entry.category)"
                    aria-hidden="true"
                  >
                    <svg v-if="entry.category === 'team'" class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
                      <circle cx="9" cy="7" r="3.5" />
                      <path d="M22 21v-2a4 4 0 0 0-3-3.87" />
                      <path d="M16 3.13a3.5 3.5 0 0 1 0 6.74" />
                    </svg>
                    <svg v-else-if="entry.category === 'invoice'" class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M6 3h12a1 1 0 0 1 1 1v16l-3-2-2 2-2-2-2 2-2-2-3 2V4a1 1 0 0 1 1-1Z" />
                      <path d="M9 8h6" />
                      <path d="M9 12h4" />
                    </svg>
                    <svg v-else-if="entry.category === 'support'" class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                      <circle cx="12" cy="12" r="9" />
                      <path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3" />
                      <path d="M12 17h.01" />
                    </svg>
                    <svg v-else class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M12 3 14.3 9.7 21 12l-6.7 2.3L12 21l-2.3-6.7L3 12l6.7-2.3L12 3Z" />
                    </svg>
                  </span>

                  <div class="min-w-0 flex-1">
                    <div
                      class="truncate text-[13px] font-semibold leading-snug"
                      :class="isStudio ? 'text-white' : 'text-gray-900 dark:text-white'"
                    >
                      {{ entry.title }}
                    </div>
                    <div
                      class="mt-0.5 truncate text-[11.5px]"
                      :class="isStudio ? 'text-[#8c96ac]' : 'text-gray-500 dark:text-[#8c96ac]'"
                    >
                      {{ entry.subtitle }}
                    </div>
                  </div>

                  <span
                    class="inline-flex h-5 min-w-[20px] shrink-0 items-center justify-center rounded-full px-1.5 font-mono text-[10.5px] font-semibold tabular-nums"
                    :class="
                      isStudio
                        ? 'border border-violet-400/30 bg-violet-500/20 text-violet-200'
                        : 'border border-violet-200 bg-violet-100 text-violet-700 dark:border-violet-400/30 dark:bg-violet-500/20 dark:text-violet-200'
                    "
                  >
                    {{ entry.count > 99 ? '99+' : entry.count }}
                  </span>

                  <svg
                    class="h-4 w-4 shrink-0 transition-transform duration-150 group-hover:translate-x-0.5"
                    :class="
                      isStudio
                        ? 'text-[#6c768d] group-hover:text-white'
                        : 'text-gray-300 group-hover:text-gray-600 dark:text-[#6c768d] dark:group-hover:text-white'
                    "
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    stroke-width="2"
                    aria-hidden="true"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" />
                  </svg>
                </button>
              </div>
            </section>

            <!-- Announcements Section (Jimeng-inspired scannable cards + direct jump when linked) -->
            <section v-if="showNoticeSection && announcements.length > 0" data-test="message-notices-section">
              <div
                v-if="activeTab === 'all' && actionMessages.length > 0"
                class="flex items-center justify-between border-t px-4 pb-1.5 pt-2.5 text-[10.5px] font-semibold uppercase tracking-[0.06em]"
                :class="
                  isStudio
                    ? 'border-white/[0.08] text-[#7f899f]'
                    : 'border-gray-100 text-gray-400 dark:border-white/[0.08] dark:text-[#7f899f]'
                "
              >
                <span>{{ t('announcements.noticeSection') }}</span>
                <span v-if="unreadCount > 0" class="font-mono tabular-nums">{{ unreadCount }}</span>
              </div>

              <div
                class="divide-y"
                :class="isStudio ? 'divide-white/[0.06]' : 'divide-gray-100 dark:divide-white/[0.06]'"
              >
                <div
                  v-for="item in announcementEntries"
                  :key="item.announcement.id"
                  data-test="announcement-item"
                  role="button"
                  tabindex="0"
                  class="group relative flex w-full cursor-pointer items-start gap-3 px-4 py-3 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-violet-400/60"
                  :class="[
                    isStudio
                      ? !item.announcement.read_at
                        ? 'bg-violet-500/[0.06] hover:bg-white/[0.06]'
                        : 'hover:bg-white/[0.045]'
                      : !item.announcement.read_at
                        ? 'bg-violet-50/45 hover:bg-violet-50/80 dark:bg-violet-500/[0.06] dark:hover:bg-white/[0.06]'
                        : 'hover:bg-gray-50/90 dark:hover:bg-white/[0.045]'
                  ]"
                  @click="openDetail(item.announcement)"
                  @keydown.enter.prevent="openDetail(item.announcement)"
                  @keydown.space.prevent="openDetail(item.announcement)"
                >
                  <!-- Static Status Dot -->
                  <span
                    class="mt-[6px] h-2 w-2 shrink-0 rounded-full transition-colors"
                    :class="
                      !item.announcement.read_at
                        ? isStudio
                          ? 'bg-violet-400 shadow-[0_0_8px_rgba(167,139,250,0.65)]'
                          : 'bg-violet-500 dark:bg-violet-400 dark:shadow-[0_0_8px_rgba(167,139,250,0.65)]'
                        : isStudio
                          ? 'bg-white/[0.16]'
                          : 'bg-gray-300 dark:bg-white/[0.16]'
                    "
                    aria-hidden="true"
                  />

                  <!-- Item Content: Title + Excerpt + Meta/Direct Jump -->
                  <div class="min-w-0 flex-1">
                    <div
                      class="truncate text-[13px] leading-snug"
                      :class="
                        !item.announcement.read_at
                          ? isStudio
                            ? 'font-semibold text-white'
                            : 'font-semibold text-gray-900 dark:text-white'
                          : isStudio
                            ? 'font-medium text-[#c5cde0]'
                            : 'font-medium text-gray-700 dark:text-[#c5cde0]'
                      "
                    >
                      {{ item.announcement.title }}
                    </div>

                    <p
                      v-if="item.excerpt"
                      class="mt-1 line-clamp-2 text-[11.5px] leading-relaxed"
                      :class="isStudio ? 'text-[#8c96ac]' : 'text-gray-500 dark:text-[#8c96ac]'"
                    >
                      {{ item.excerpt }}
                    </p>

                    <div class="mt-2 flex items-center justify-between gap-2 text-[11px]">
                      <div class="flex items-center gap-2">
                        <time :class="isStudio ? 'text-[#747f96]' : 'text-gray-400 dark:text-[#747f96]'">
                          {{ formatRelativeTime(item.announcement.created_at) }}
                        </time>
                        <span
                          v-if="!item.announcement.read_at"
                          class="inline-flex items-center rounded px-1.5 py-0.5 text-[10px] font-medium leading-none"
                          :class="
                            isStudio
                              ? 'bg-violet-500/15 text-violet-200'
                              : 'bg-violet-100 text-violet-700 dark:bg-violet-500/15 dark:text-violet-200'
                          "
                        >
                          {{ t('announcements.unread') }}
                        </span>
                      </div>

                      <button
                        v-if="item.primaryAction"
                        type="button"
                        data-test="announcement-direct-jump"
                        @click.stop="openAnnouncementDirectLink(item.announcement, item.primaryAction.to)"
                        class="inline-flex shrink-0 items-center gap-1 rounded-full border px-2.5 py-0.5 text-[10.5px] font-medium transition-colors"
                        :class="
                          isStudio
                            ? 'border-white/[0.14] bg-white/[0.06] text-[#e5eaf5] hover:border-violet-300/45 hover:bg-violet-500/20 hover:text-white'
                            : 'border-violet-200/80 bg-white text-violet-950 hover:border-violet-300 hover:bg-violet-50 hover:text-violet-700 dark:border-white/[0.14] dark:bg-white/[0.06] dark:text-[#e5eaf5] dark:hover:border-violet-300/45 dark:hover:bg-violet-500/20 dark:hover:text-white'
                        "
                      >
                        <span>{{ item.primaryAction.label }}</span>
                        <span aria-hidden="true">→</span>
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </section>

            <!-- Empty State (Context-Aware by Active Tab) -->
            <div v-if="isCurrentViewEmpty" class="flex flex-col items-center justify-center px-6 py-11 text-center">
              <div
                class="mb-3 flex h-11 w-11 items-center justify-center rounded-2xl border"
                :class="
                  isStudio
                    ? 'border-white/[0.1] bg-white/[0.04] text-[#8d96ab]'
                    : 'border-gray-200/80 bg-gray-50 text-gray-400 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-[#8d96ab]'
                "
              >
                <svg
                  class="h-5 w-5"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.8"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="M4 7.5A2.5 2.5 0 0 1 6.5 5h11A2.5 2.5 0 0 1 20 7.5v7A2.5 2.5 0 0 1 17.5 17H9l-4.2 3.15A.5.5 0 0 1 4 19.75V7.5Z" />
                  <path d="M9 11h6" />
                </svg>
              </div>
              <p
                class="text-[13px] font-medium"
                :class="isStudio ? 'text-[#e5eaf5]' : 'text-gray-900 dark:text-[#e5eaf5]'"
              >
                {{ activeTab === 'messages' ? t('announcements.actionEmpty') : t('announcements.empty') }}
              </p>
              <p
                class="mt-1 text-[11.5px] leading-relaxed"
                :class="isStudio ? 'text-[#7f899f]' : 'text-gray-500 dark:text-[#7f899f]'"
              >
                {{ activeTab === 'messages' ? t('announcements.actionEmptyDescription') : t('announcements.emptyDescription') }}
              </p>
            </div>
          </template>
        </div>
      </div>
    </Transition>

    <!-- Announcement Detail Modal (Seamless Open-as-Read Release Card, Zero Legacy Footer) -->
    <Teleport to="body">
      <Transition name="modal-fade">
        <div
          v-if="detailModalOpen && selectedAnnouncement"
          data-test="announcement-detail-modal"
          class="fixed inset-0 z-[110] flex items-start justify-center overflow-y-auto bg-black/68 p-4 pt-[7vh] backdrop-blur-sm"
          @click="closeDetail"
        >
          <div
            role="dialog"
            aria-modal="true"
            :aria-label="selectedAnnouncement.title"
            class="relative w-full max-w-[640px] overflow-hidden rounded-2xl border"
            :class="
              isStudio
                ? 'border-white/[0.12] bg-[#121621] text-[#eef2ff] shadow-[0_32px_90px_rgba(0,0,0,0.75),inset_0_1px_0_rgba(255,255,255,0.08)]'
                : 'border-gray-200/90 bg-white text-gray-900 shadow-[0_24px_64px_rgba(15,23,42,0.16)] dark:border-white/[0.12] dark:bg-[#121621] dark:text-[#eef2ff] dark:shadow-[0_32px_90px_rgba(0,0,0,0.75),inset_0_1px_0_rgba(255,255,255,0.08)]'
            "
            @click.stop
          >
            <!-- Subtle Top Highlight Hairline -->
            <div
              class="pointer-events-none absolute inset-x-0 top-0 h-px bg-gradient-to-r from-transparent via-violet-400/60 to-transparent"
              aria-hidden="true"
            />
            <div
              class="pointer-events-none absolute inset-x-0 top-0 h-44"
              :class="
                isStudio
                  ? 'bg-[radial-gradient(68%_110%_at_14%_0%,rgba(139,92,246,0.17),transparent_74%)]'
                  : 'bg-[radial-gradient(68%_110%_at_14%_0%,rgba(124,58,237,0.07),transparent_72%)] dark:bg-[radial-gradient(68%_110%_at_14%_0%,rgba(139,92,246,0.17),transparent_74%)]'
              "
              aria-hidden="true"
            />

            <!-- Seamless Detail Header -->
            <div class="relative px-6 pb-4 pt-6 sm:px-8 sm:pt-7">
              <div class="flex items-start justify-between gap-4">
                <div class="min-w-0 flex-1">
                  <div class="mb-3 flex flex-wrap items-center gap-2">
                    <span
                      class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold tracking-[0.01em]"
                      :class="
                        isStudio
                          ? 'border-violet-400/30 bg-violet-500/[0.14] text-violet-200'
                          : 'border-violet-200/90 bg-violet-50/90 text-violet-700 dark:border-violet-400/30 dark:bg-violet-500/[0.14] dark:text-violet-200'
                      "
                    >
                      <svg
                        class="h-3 w-3 shrink-0 text-violet-400"
                        viewBox="0 0 24 24"
                        fill="currentColor"
                        aria-hidden="true"
                      >
                        <path d="M12 2L14.6 9.4L22 12L14.6 14.6L12 22L9.4 14.6L2 12L9.4 9.4L12 2Z" />
                      </svg>
                      <span>{{ t('announcements.releaseBadge') }}</span>
                    </span>
                    <time
                      class="text-[11.5px]"
                      :class="isStudio ? 'text-[#8d96ab]' : 'text-gray-500 dark:text-[#8d96ab]'"
                    >
                      {{ formatRelativeWithDateTime(selectedAnnouncement.created_at) }}
                    </time>
                  </div>

                  <h2
                    class="text-[21px] font-semibold leading-snug tracking-[-0.025em] sm:text-[23px]"
                    :class="isStudio ? 'text-white' : 'text-gray-950 dark:text-white'"
                  >
                    {{ selectedAnnouncement.title }}
                  </h2>
                </div>

                <button
                  type="button"
                  :aria-label="t('common.close')"
                  @click="closeDetail"
                  class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full border transition-colors"
                  :class="
                    isStudio
                      ? 'border-white/[0.12] bg-white/[0.05] text-[#9aa4ba] hover:border-white/[0.24] hover:bg-white/[0.1] hover:text-white'
                      : 'border-gray-200/90 bg-white/85 text-gray-500 hover:bg-gray-100 hover:text-gray-900 dark:border-white/[0.12] dark:bg-white/[0.05] dark:text-[#9aa4ba] dark:hover:border-white/[0.24] dark:hover:bg-white/[0.1] dark:hover:text-white'
                  "
                >
                  <Icon name="x" size="xs" />
                </button>
              </div>
            </div>

            <!-- Detail Body -->
            <div
              class="announcement-scroll relative max-h-[60vh] overflow-y-auto px-6 sm:px-8"
              :class="selectedPrimaryAction ? 'pb-4 pt-1' : 'pb-7 pt-1'"
              @click="handleDetailContentClick"
            >
              <div
                class="markdown-body prose prose-sm max-w-none dark:prose-invert"
                v-html="renderMarkdown(selectedAnnouncement.content)"
              />
            </div>

            <!-- Direct Jump CTA (Only when linked to a feature route; no legacy 'Mark as Read' bar) -->
            <div
              v-if="selectedPrimaryAction"
              class="relative flex items-center justify-end px-6 pb-6 pt-2 sm:px-8 sm:pb-7"
            >
              <button
                type="button"
                data-test="announcement-detail-action"
                @click="navigateFromDetail(selectedPrimaryAction.to)"
                class="inline-flex items-center gap-1.5 rounded-full px-5 py-2 text-[13px] font-semibold transition-all active:scale-[0.98]"
                :class="
                  isStudio
                    ? 'bg-white text-[#0e1118] hover:bg-[#eaeef6]'
                    : 'bg-gray-900 text-white hover:bg-gray-800 dark:bg-white dark:text-[#0e1118] dark:hover:bg-[#eaeef6]'
                "
              >
                <span>{{ selectedPrimaryAction.label }}</span>
                <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2" aria-hidden="true">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M13.5 4.5 21 12m0 0-7.5 7.5M21 12H3" />
                </svg>
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, getCurrentInstance, inject, onMounted, onBeforeUnmount, watch } from 'vue'
import { routerKey, type Router } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { storeToRefs } from 'pinia'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { useAppStore } from '@/stores/app'
import { useAnnouncementStore } from '@/stores/announcements'
import { tryUseReminderStore } from '@/stores/reminders'
import { formatRelativeTime, formatRelativeWithDateTime } from '@/utils/format'
import {
  extractAnnouncementPreviewText,
  extractPrimaryInternalAction,
  isSafeInternalAnnouncementPath,
} from '@/utils/announcementContent'
import {
  buildActionableMessages,
  type ActionableMessageCategory,
  type ActionableMessageEntry,
} from '@/utils/messageCenter'
import type { UserAnnouncement } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import '@/styles/announcement-markdown.css'

type MessageCenterTab = 'all' | 'messages' | 'notices'

const props = withDefaults(
  defineProps<{
    variant?: 'default' | 'studio'
  }>(),
  {
    variant: 'default',
  }
)

const { t, locale } = useI18n()
const appStore = useAppStore()
const announcementStore = useAnnouncementStore()
const reminderStore = tryUseReminderStore()
const currentInstance = getCurrentInstance()
const injectedRouter = inject(routerKey, null)

marked.setOptions({
  breaks: true,
  gfm: true,
})

const { announcements, loading } = storeToRefs(announcementStore)
const unreadCount = computed(() => announcementStore.unreadCount)
const isStudio = computed(() => props.variant === 'studio')
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const announcementEntries = computed(() =>
  announcements.value.map((announcement) => ({
    announcement,
    excerpt: extractAnnouncementPreviewText(announcement.content, 68),
    primaryAction: extractPrimaryInternalAction(announcement.content),
  }))
)

const actionMessages = computed(() =>
  buildActionableMessages(reminderStore?.summary.items ?? [], isEnLocale.value)
)
const actionTotalCount = computed(() =>
  actionMessages.value.reduce((sum, entry) => sum + entry.count, 0)
)
const totalBadgeCount = computed(() => unreadCount.value + actionTotalCount.value)
const formattedBadgeCount = computed(() =>
  totalBadgeCount.value > 99 ? '99+' : String(totalBadgeCount.value)
)

const activeTab = ref<MessageCenterTab>('all')

const filterTabs = computed(() => [
  { id: 'all' as const, label: t('announcements.tabAll'), count: totalBadgeCount.value },
  { id: 'messages' as const, label: t('announcements.tabMessages'), count: actionTotalCount.value },
  { id: 'notices' as const, label: t('announcements.tabNotices'), count: unreadCount.value },
])

const showActionSection = computed(() => activeTab.value === 'all' || activeTab.value === 'messages')
const showNoticeSection = computed(() => activeTab.value === 'all' || activeTab.value === 'notices')

const isCurrentViewEmpty = computed(() => {
  if (activeTab.value === 'messages') return actionMessages.value.length === 0
  if (activeTab.value === 'notices') return announcements.value.length === 0
  return actionMessages.value.length === 0 && announcements.value.length === 0
})

const triggerAriaLabel = computed(() =>
  totalBadgeCount.value > 0
    ? `${t('announcements.centerTitle')} (${totalBadgeCount.value})`
    : t('announcements.centerTitle')
)

const triggerToneClass = computed(() => {
  if (isStudio.value) {
    if (isPanelOpen.value) {
      return 'border-violet-400/45 bg-violet-500/[0.14] text-white shadow-[0_0_0_1px_rgba(167,139,250,0.2),inset_0_1px_0_rgba(255,255,255,0.12)]'
    }
    if (totalBadgeCount.value > 0) {
      return 'border-violet-400/28 bg-gradient-to-b from-white/[0.075] to-white/[0.035] text-[#eef2ff] shadow-[inset_0_1px_0_rgba(255,255,255,0.09)] hover:border-violet-300/45 hover:bg-white/[0.11] hover:text-white'
    }
    return 'border-white/[0.12] bg-gradient-to-b from-white/[0.065] to-white/[0.03] text-[#cfd8ea] shadow-[inset_0_1px_0_rgba(255,255,255,0.08)] hover:border-white/[0.24] hover:bg-white/[0.1] hover:text-white'
  }

  if (isPanelOpen.value) {
    return 'border-violet-500/40 bg-violet-50/90 text-violet-700 dark:border-violet-400/45 dark:bg-violet-500/[0.14] dark:text-white'
  }
  if (totalBadgeCount.value > 0) {
    return 'border-violet-300/70 bg-white/95 text-violet-950 shadow-[inset_0_1px_0_rgba(255,255,255,0.9)] hover:border-violet-400 hover:bg-violet-50/45 dark:border-violet-400/30 dark:bg-white/[0.06] dark:text-[#eef2ff] dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.08)] dark:hover:border-violet-300/45 dark:hover:text-white'
  }
  return 'border-gray-200/90 bg-white/85 text-gray-600 shadow-[inset_0_1px_0_rgba(255,255,255,0.9)] hover:border-gray-300 hover:bg-gray-50 hover:text-gray-900 dark:border-white/[0.12] dark:bg-white/[0.05] dark:text-slate-300 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.07)] dark:hover:border-white/[0.24] dark:hover:bg-white/[0.1] dark:hover:text-white'
})

function categoryBadgeClass(category: ActionableMessageCategory): string {
  if (category === 'team') {
    return isStudio.value
      ? 'border-violet-400/25 bg-violet-500/14 text-violet-300'
      : 'border-violet-200 bg-violet-50 text-violet-600 dark:border-violet-400/25 dark:bg-violet-500/14 dark:text-violet-300'
  }
  if (category === 'invoice') {
    return isStudio.value
      ? 'border-sky-400/25 bg-sky-500/14 text-sky-300'
      : 'border-sky-200 bg-sky-50 text-sky-600 dark:border-sky-400/25 dark:bg-sky-500/14 dark:text-sky-300'
  }
  if (category === 'support') {
    return isStudio.value
      ? 'border-emerald-400/25 bg-emerald-500/14 text-emerald-300'
      : 'border-emerald-200 bg-emerald-50 text-emerald-600 dark:border-emerald-400/25 dark:bg-emerald-500/14 dark:text-emerald-300'
  }
  return isStudio.value
    ? 'border-white/[0.12] bg-white/[0.06] text-[#cbd5e1]'
    : 'border-gray-200 bg-gray-100 text-gray-600 dark:border-white/[0.12] dark:bg-white/[0.06] dark:text-[#cbd5e1]'
}

const containerRef = ref<HTMLElement | null>(null)
const isPanelOpen = ref(false)
const detailModalOpen = ref(false)
const selectedAnnouncement = ref<UserAnnouncement | null>(null)

const selectedPrimaryAction = computed(() =>
  extractPrimaryInternalAction(selectedAnnouncement.value?.content)
)

function resolveRouter(): Router | undefined {
  return (
    injectedRouter ??
    ((currentInstance?.proxy as { $router?: Router } | null)?.$router) ??
    (currentInstance?.appContext.config.globalProperties.$router as Router | undefined)
  )
}

function renderMarkdown(content: string): string {
  if (!content) return ''
  const html = marked.parse(content) as string
  return DOMPurify.sanitize(html)
}

function togglePanel() {
  isPanelOpen.value = !isPanelOpen.value
  if (isPanelOpen.value) {
    void reminderStore?.fetchSummary()
  }
}

function closePanel() {
  isPanelOpen.value = false
}

function openActionMessage(entry: ActionableMessageEntry) {
  closePanel()
  const targetRouter = resolveRouter()
  if (targetRouter) {
    void targetRouter.push(entry.to)
  }
}

function openAnnouncementDirectLink(announcement: UserAnnouncement, to: string) {
  closePanel()
  if (!announcement.read_at) {
    void markAsRead(announcement.id)
  }
  const targetRouter = resolveRouter()
  if (targetRouter) {
    void targetRouter.push(to)
  }
}

function openDetail(announcement: UserAnnouncement) {
  isPanelOpen.value = false
  selectedAnnouncement.value = announcement
  detailModalOpen.value = true
  if (!announcement.read_at) {
    void markAsRead(announcement.id)
  }
}

function closeDetail() {
  detailModalOpen.value = false
  selectedAnnouncement.value = null
}

function navigateFromDetail(to: string) {
  closeDetail()
  const targetRouter = resolveRouter()
  if (targetRouter) {
    void targetRouter.push(to)
  }
}

function handleDetailContentClick(event: MouseEvent) {
  const anchor = (event.target as HTMLElement | null)?.closest?.('a')
  if (!anchor) return
  const href = anchor.getAttribute('href')
  if (isSafeInternalAnnouncementPath(href)) {
    event.preventDefault()
    navigateFromDetail(href)
  }
}

async function markAsRead(id: number) {
  try {
    const markedResult = await announcementStore.markAsRead(id)
    if (!markedResult) appStore.showError(t('common.unknownError'))
    return markedResult
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
    return false
  }
}

async function markAllAsRead() {
  try {
    await announcementStore.markAllAsRead()
    appStore.showSuccess(t('announcements.allMarkedAsRead'))
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  }
}

function handleClickOutside(event: MouseEvent) {
  if (!isPanelOpen.value) return
  if (containerRef.value && !containerRef.value.contains(event.target as Node)) {
    closePanel()
  }
}

function handleEscape(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    if (detailModalOpen.value) {
      closeDetail()
    } else if (isPanelOpen.value) {
      closePanel()
    }
  }
}

onMounted(() => {
  document.addEventListener('click', handleClickOutside)
  document.addEventListener('keydown', handleEscape)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', handleClickOutside)
  document.removeEventListener('keydown', handleEscape)
  document.body.style.overflow = ''
})

watch(
  [detailModalOpen, () => announcementStore.currentPopup],
  ([detail, popup]) => {
    document.body.style.overflow = detail || popup ? 'hidden' : ''
  }
)
</script>

<style scoped>
.popover-panel-enter-active {
  transition: opacity 0.16s cubic-bezier(0.16, 1, 0.3, 1), transform 0.16s cubic-bezier(0.16, 1, 0.3, 1);
}

.popover-panel-leave-active {
  transition: opacity 0.12s ease, transform 0.12s ease;
}

.popover-panel-enter-from,
.popover-panel-leave-to {
  opacity: 0;
  transform: translateY(-6px) scale(0.98);
}

.modal-fade-enter-active {
  transition: opacity 0.22s cubic-bezier(0.16, 1, 0.3, 1);
}

.modal-fade-leave-active {
  transition: opacity 0.16s ease;
}

.modal-fade-enter-from,
.modal-fade-leave-to {
  opacity: 0;
}

.modal-fade-enter-active > div {
  transition: transform 0.22s cubic-bezier(0.16, 1, 0.3, 1), opacity 0.22s ease;
}

.modal-fade-leave-active > div {
  transition: transform 0.15s ease, opacity 0.15s ease;
}

.modal-fade-enter-from > div {
  transform: scale(0.96) translateY(-8px);
  opacity: 0;
}

.modal-fade-leave-to > div {
  transform: scale(0.98) translateY(-4px);
  opacity: 0;
}

.announcement-scroll::-webkit-scrollbar {
  width: 6px;
}

.announcement-scroll::-webkit-scrollbar-track {
  background: transparent;
}

.announcement-scroll::-webkit-scrollbar-thumb {
  background: rgba(148, 163, 184, 0.32);
  border-radius: 999px;
}

.announcement-scroll::-webkit-scrollbar-thumb:hover {
  background: rgba(148, 163, 184, 0.52);
}
</style>
