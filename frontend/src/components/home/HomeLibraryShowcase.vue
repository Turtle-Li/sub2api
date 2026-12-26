<template>
  <section id="library-spotlight" class="pb-8 pt-2" data-test="home-library-spotlight">
    <div class="tt-container">
      <div class="relative overflow-hidden rounded-2xl border border-white/[0.1] bg-[#10141f] px-6 py-6 shadow-[0_24px_60px_-28px_rgba(0,0,0,0.65)] sm:px-8 sm:py-7">
        <div
          class="pointer-events-none absolute inset-0"
          aria-hidden="true"
          style="
            background:
              radial-gradient(520px 220px at 8% 0%, rgba(16, 185, 129, 0.14), transparent 65%),
              radial-gradient(460px 220px at 92% 100%, rgba(139, 92, 246, 0.16), transparent 65%);
          "
        ></div>

        <!-- Header Row -->
        <div class="relative z-10 flex flex-col gap-5 lg:flex-row lg:items-end lg:justify-between">
          <div class="max-w-xl space-y-2">
            <div class="inline-flex items-center gap-2 font-mono text-[11px] font-semibold uppercase tracking-[0.08em] text-emerald-300">
              <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
              <span>{{ t('home.ttai.library.eyebrow') }}</span>
            </div>
            <h2 class="text-[20px] font-semibold tracking-[-0.02em] text-white sm:text-[24px]">
              {{ t('home.ttai.library.title') }}
            </h2>
            <p class="text-[13.5px] leading-relaxed text-[#a8b2c7]">
              {{ t('home.ttai.library.desc') }}
            </p>
          </div>

          <div class="flex shrink-0 flex-wrap items-center gap-2.5 lg:flex-nowrap">
            <div
              v-if="hasLivePreview"
              class="inline-flex items-center gap-1 rounded-full border border-white/[0.1] bg-white/[0.04] p-1"
              role="tablist"
              aria-label="首页精选素材频道"
            >
              <button
                v-for="tab in previewTabs"
                :key="tab.id"
                type="button"
                role="tab"
                :aria-selected="activeTab === tab.id"
                :data-test="`home-library-tab-${tab.id}`"
                class="home-lib-tab inline-flex items-center rounded-full px-3.5 py-1 text-[12px] font-medium transition-all"
                :class="{ 'is-active': activeTab === tab.id }"
                @click="activeTab = tab.id"
              >
                <span>{{ tab.label }}</span>
              </button>
            </div>

            <router-link
              :to="resolveEntryTarget('/library')"
              data-test="home-library-cta"
              class="inline-flex items-center gap-2 rounded-full bg-white px-5 py-2 text-[12.5px] font-semibold text-[#0e1118] transition-all hover:bg-white/90 active:scale-[0.98]"
            >
              <span>{{ isAuthenticated ? t('home.ttai.library.ctaAuthed') : t('home.ttai.library.ctaGuest') }}</span>
              <Icon name="arrowRight" size="xs" />
            </router-link>
          </div>
        </div>

        <!-- Live Public Visual Preview Cards -->
        <div v-if="activeCards.length > 0" class="relative z-10 mt-6">
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <router-link
              v-for="(card, idx) in activeCards"
              :key="`${activeTab}-${card.id}`"
              :to="resolveCardTarget(card)"
              :data-test="`home-library-card-${card.id}`"
              class="group flex flex-col overflow-hidden rounded-xl border border-white/[0.09] bg-[#141926]/95 transition-all duration-300 hover:-translate-y-0.5 hover:border-white/[0.24] hover:shadow-[0_18px_38px_rgba(0,0,0,0.46)]"
            >
              <div class="relative aspect-[16/10] w-full overflow-hidden bg-[#0c0f18]">
                <LibraryLiveTile
                  v-if="activeTab !== 'aso'"
                  :poster="cardPoster(card)"
                  :video-src="cardVideo(card)"
                  :alt="cardTitle(card)"
                  :mode="activeTab === 'skills' ? 'viewport' : 'hover'"
                  :position="activeTab === 'skills' ? 'top center' : 'center'"
                  :eager="idx < 4"
                  fallback-label=""
                />
                <div v-else class="grid h-full w-full grid-cols-3 gap-1.5 bg-[#0e121c] p-2">
                  <img
                    v-for="(shot, sIdx) in asoThumbs(card)"
                    :key="shot"
                    :src="shot"
                    :alt="`${cardTitle(card)} ${sIdx + 1}`"
                    loading="lazy"
                    class="h-full w-full rounded-md object-cover object-top"
                  />
                </div>
                <span
                  v-if="cardVideo(card)"
                  class="pointer-events-none absolute left-2.5 top-2.5 inline-flex items-center gap-1 rounded-full border border-white/15 bg-black/55 px-2 py-0.5 font-mono text-[10px] font-medium text-white/90 backdrop-blur-md"
                >
                  <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
                  <span>{{ activeTab === 'skills' ? 'LIVE' : 'VIDEO' }}</span>
                </span>
              </div>

              <div class="flex flex-1 flex-col gap-1 px-3.5 py-3">
                <div class="flex items-center justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-1.5">
                    <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-400"></span>
                    <h3 class="truncate text-[13.5px] font-semibold tracking-[-0.01em] text-white">
                      {{ cardTitle(card) }}
                    </h3>
                  </div>
                  <span v-if="cardStat(card)" class="shrink-0 font-mono text-[11px] text-[#9aa4bb] tabular-nums">
                    {{ cardStat(card) }}
                  </span>
                </div>
                <p v-if="card.summary" class="line-clamp-2 text-[12px] leading-relaxed text-[#8d96ab]">
                  {{ card.summary }}
                </p>
              </div>
            </router-link>
          </div>
        </div>

        <!-- Graceful Fallback Strip (when preview disabled or offline) -->
        <div v-else class="relative z-10 mt-6 grid grid-cols-2 gap-3 border-t border-white/[0.08] pt-5 lg:grid-cols-4">
          <router-link
            :to="resolveEntryTarget('/library/skills')"
            class="group rounded-xl border border-white/[0.07] bg-white/[0.03] px-4 py-3.5 transition-colors hover:border-emerald-400/35 hover:bg-white/[0.06]"
          >
            <div class="text-[13.5px] font-semibold text-white">{{ t('home.ttai.library.statSkills') }}</div>
            <div class="mt-1 text-[11.5px] text-[#7f8aa1]">{{ t('home.ttai.library.statSkillsSub') }}</div>
          </router-link>
          <router-link
            :to="resolveEntryTarget('/library/ads')"
            class="group rounded-xl border border-white/[0.07] bg-white/[0.03] px-4 py-3.5 transition-colors hover:border-emerald-400/35 hover:bg-white/[0.06]"
          >
            <div class="text-[13.5px] font-semibold text-white">{{ t('home.ttai.library.statAds') }}</div>
            <div class="mt-1 text-[11.5px] text-[#7f8aa1]">{{ t('home.ttai.library.statAdsSub') }}</div>
          </router-link>
          <router-link
            :to="resolveEntryTarget('/library/aso')"
            class="group rounded-xl border border-white/[0.07] bg-white/[0.03] px-4 py-3.5 transition-colors hover:border-emerald-400/35 hover:bg-white/[0.06]"
          >
            <div class="text-[13.5px] font-semibold text-white">{{ t('home.ttai.library.statAso') }}</div>
            <div class="mt-1 text-[11.5px] text-[#7f8aa1]">{{ t('home.ttai.library.statAsoSub') }}</div>
          </router-link>
          <router-link
            :to="resolveEntryTarget('/library/playbooks')"
            class="group rounded-xl border border-white/[0.07] bg-white/[0.03] px-4 py-3.5 transition-colors hover:border-emerald-400/35 hover:bg-white/[0.06]"
          >
            <div class="text-[13.5px] font-semibold text-white">{{ t('home.ttai.library.statGuides') }}</div>
            <div class="mt-1 text-[11.5px] text-[#7f8aa1]">{{ t('home.ttai.library.statGuidesSub') }}</div>
          </router-link>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import {
  getLibraryPublicPreview,
  type LibraryPreviewCard,
  type LibraryPublicPreview,
} from '@/api/library'
import LibraryLiveTile from '@/features/library/LibraryLiveTile.vue'
import {
  formatCompactCount,
  formatStarCount,
  formatUsdMonthly,
  toNumeric,
} from '@/features/library/formatters'

type PreviewTab = 'skills' | 'ads' | 'aso'

const props = defineProps<{
  isAuthenticated: boolean
}>()

const { t } = useI18n()

const preview = ref<LibraryPublicPreview | null>(null)
const activeTab = ref<PreviewTab>('skills')
let controller: AbortController | null = null

const hasLivePreview = computed(() => {
  if (!preview.value?.enabled) return false
  const tabs = preview.value.tabs || {}
  return Boolean(tabs.skills?.length || tabs.ads?.length || tabs.aso?.length)
})

const activeCards = computed<LibraryPreviewCard[]>(() => {
  const tabs = preview.value?.tabs
  if (!tabs) return []
  return (tabs[activeTab.value] || []).slice(0, 4)
})

const previewTabs = computed<Array<{ id: PreviewTab; label: string }>>(() => {
  const list: Array<{ id: PreviewTab; label: string }> = []
  if (preview.value?.tabs?.skills?.length) {
    list.push({ id: 'skills', label: '设计 Skill' })
  }
  if (preview.value?.tabs?.ads?.length) {
    list.push({ id: 'ads', label: '爆款广告' })
  }
  if (preview.value?.tabs?.aso?.length) {
    list.push({ id: 'aso', label: '商店页 ASO' })
  }
  return list
})

function resolveEntryTarget(targetPath: string) {
  if (props.isAuthenticated) return targetPath
  return { path: '/login', query: { redirect: targetPath } }
}

function resolveCardTarget(card: LibraryPreviewCard) {
  const target = `/library/${activeTab.value}?item=${encodeURIComponent(card.id)}`
  if (props.isAuthenticated) {
    return { path: `/library/${activeTab.value}`, query: { item: card.id } }
  }
  return { path: '/login', query: { redirect: target } }
}

function cardTitle(card: LibraryPreviewCard): string {
  return (card.name || card.title || card.id).trim()
}

function cardPoster(card: LibraryPreviewCard): string {
  const m = card.media_urls || {}
  return m.thumb || m.thumbs?.[0] || m.icon || ''
}

function cardVideo(card: LibraryPreviewCard): string {
  const m = card.media_urls || {}
  if (activeTab.value === 'skills') return m.loop || ''
  if (activeTab.value === 'ads') return m.video || ''
  return ''
}

function asoThumbs(card: LibraryPreviewCard): string[] {
  const list = card.media_urls?.thumbs || []
  return list.filter(Boolean).slice(0, 3)
}

function cardStat(card: LibraryPreviewCard): string {
  if (activeTab.value === 'skills') {
    const stars = formatStarCount(card.stars)
    return stars ? `★ ${stars}` : ''
  }
  if (activeTab.value === 'ads') {
    const plays = formatCompactCount(card.plays)
    if (plays) return `${plays} 播`
    const days = toNumeric(card.days)
    return days && days > 0 ? `跑 ${Math.round(days)} 天` : ''
  }
  const rev = formatUsdMonthly(card.rev)
  if (rev) return rev
  const rat = toNumeric(card.rat)
  return rat && rat > 0 ? `★ ${rat.toFixed(1)}` : ''
}

onMounted(async () => {
  controller = new AbortController()
  try {
    const res = await getLibraryPublicPreview(controller.signal)
    if (!res?.enabled) return
    preview.value = res
    if (!res.tabs?.skills?.length) {
      if (res.tabs?.ads?.length) activeTab.value = 'ads'
      else if (res.tabs?.aso?.length) activeTab.value = 'aso'
    }
  } catch {
    // Gracefully keep static 4-stat teaser strip on error.
  }
})

onBeforeUnmount(() => {
  controller?.abort()
})
</script>

<style scoped>
.home-lib-tab {
  color: #aeb6c8;
  background: transparent;
}

.home-lib-tab:hover {
  color: #ffffff;
}

.home-lib-tab .home-lib-tab-count {
  color: #7c869c;
}

.home-lib-tab.is-active {
  background: #ffffff;
  color: #0e1118;
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.25);
}

.home-lib-tab.is-active .home-lib-tab-count {
  color: rgba(14, 17, 24, 0.62);
}
</style>
