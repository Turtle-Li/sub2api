<template>
  <section id="cases" ref="sectionRef" class="tt-section scroll-mt-20" data-test="home-case-gallery">
    <div class="tt-container">
      <div class="flex flex-col justify-between gap-4 lg:flex-row lg:items-end">
        <div>
          <p class="tt-eyebrow">{{ t('home.ttai.cases.eyebrow') }}</p>
          <h2 class="tt-h2 mt-2.5">{{ t('home.ttai.cases.title') }}</h2>
        </div>
        <p class="max-w-md text-[14px] leading-relaxed text-[var(--tt-ink-muted)]">
          {{ t('home.ttai.cases.desc') }}
        </p>
      </div>

      <!-- Asymmetric Moving Cinema Bento Grid (Data-Driven & Extensible) -->
      <div class="mt-7 grid gap-4 md:grid-cols-2 lg:grid-cols-3">
        <article
          v-for="item in featuredCases"
          :key="item.id"
          :data-test="`home-case-card-${item.id}`"
          class="group relative flex flex-col overflow-hidden rounded-[22px] border border-white/[0.09] bg-[#0c0f16]"
          :class="item.span === 'hero' ? 'md:col-span-2 lg:col-span-2' : ''"
        >
          <div
            class="relative w-full flex-1 overflow-hidden bg-black"
            :class="
              item.span === 'hero'
                ? 'aspect-[16/10] sm:aspect-[16/9]'
                : 'aspect-[16/10] lg:aspect-auto lg:h-full lg:min-h-[270px]'
            "
          >
            <img
              :src="item.poster"
              :alt="t(item.titleKey)"
              loading="lazy"
              decoding="async"
              class="h-full w-full object-cover object-center transition-transform duration-700 ease-out group-hover:scale-[1.03]"
            />
            <video
              v-if="allowVideoPlayback && shouldMountVideos"
              :src="item.video"
              :poster="item.poster"
              autoplay
              muted
              loop
              playsinline
              preload="metadata"
              class="absolute inset-0 h-full w-full object-cover object-center"
            />

            <!-- Light bottom gradient only so motion footage stays bright -->
            <div
              class="pointer-events-none absolute inset-0"
              style="background: linear-gradient(180deg, rgba(8,10,15,0.18) 0%, rgba(8,10,15,0.03) 42%, rgba(8,10,15,0.82) 84%, rgba(8,10,15,0.95) 100%);"
            ></div>

            <!-- Top-left Category & Status -->
            <div class="absolute inset-x-4 top-4 flex flex-wrap items-center justify-between gap-2">
              <span class="rounded-full border border-white/18 bg-black/50 px-3 py-1 text-[11px] font-semibold text-white backdrop-blur-md">
                {{ t(item.categoryKey) }}
              </span>
              <span
                v-if="item.status === 'upcoming'"
                class="inline-flex items-center gap-1.5 rounded-full border border-amber-400/40 bg-amber-500/20 px-2.5 py-1 text-[10.5px] font-semibold text-amber-200 backdrop-blur-md"
              >
                <span class="h-1.5 w-1.5 rounded-full bg-amber-300"></span>
                <span>{{ t('home.ttai.cases.upcomingPill') }}</span>
              </span>
              <span
                v-else
                class="rounded-full border border-white/14 bg-black/45 px-2.5 py-1 font-mono text-[10.5px] text-white/80 backdrop-blur-md"
              >
                {{ item.specLine }}
              </span>
            </div>

            <!-- Bottom Overlay: Title + Pipeline Chain Links -->
            <div class="absolute inset-x-4 bottom-4 sm:inset-x-5 sm:bottom-5">
              <div class="flex items-end justify-between gap-3">
                <h3
                  class="font-bold tracking-[-0.025em] text-white"
                  :class="item.span === 'hero' ? 'text-[20px] sm:text-[26px]' : 'text-[16px] sm:text-[18px]'"
                >
                  {{ t(item.titleKey) }}
                </h3>
                <router-link
                  :to="resolveEntryTarget(item.targetRoute)"
                  class="inline-flex shrink-0 items-center gap-1 rounded-full bg-white/95 px-3 py-1.5 text-[11.5px] font-semibold text-[#080a0f] transition-transform hover:scale-[1.03]"
                >
                  <span>{{ t('home.ttai.cases.trySimilar') }}</span>
                  <Icon name="arrowRight" size="xs" />
                </router-link>
              </div>

              <!-- Clickable Model Pipeline Breadcrumb -> /model-plaza/series/:slug -->
              <div class="mt-2.5 flex flex-wrap items-center gap-1.5">
                <router-link
                  v-for="m in item.pipelineModels"
                  :key="`${item.id}-${m.slug}-${m.label}`"
                  :to="`/model-plaza/series/${m.slug}`"
                  class="rounded-md border border-white/16 bg-black/55 px-2 py-0.5 font-mono text-[10.5px] text-white/88 backdrop-blur-sm transition-colors hover:border-emerald-300/60 hover:text-emerald-200"
                >
                  {{ m.label }}
                </router-link>
              </div>
            </div>
          </div>
        </article>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { resolveHomeFeaturedCases } from './homeShowcaseData'
import { useFlagshipModels } from '@/features/model-catalog/flagships'

const props = defineProps<{
  isAuthenticated: boolean
  allowVideoPlayback: boolean
}>()

const { t, locale } = useI18n()
const { flagships } = useFlagshipModels({ autoFetch: false })
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const featuredCases = computed(() => resolveHomeFeaturedCases(flagships.value, isEn.value))
const sectionRef = ref<HTMLElement | null>(null)
const shouldMountVideos = ref(false)
let observer: IntersectionObserver | null = null

onMounted(() => {
  if (typeof IntersectionObserver === 'undefined' || !sectionRef.value) {
    shouldMountVideos.value = true
    return
  }
  observer = new IntersectionObserver(
    (entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        shouldMountVideos.value = true
        observer?.disconnect()
        observer = null
      }
    },
    { rootMargin: '250px 0px' },
  )
  observer.observe(sectionRef.value)
})

onUnmounted(() => {
  observer?.disconnect()
  observer = null
})

function resolveEntryTarget(routePath: string) {
  if (props.isAuthenticated) return routePath
  return { path: '/login', query: { redirect: routePath } }
}
</script>
