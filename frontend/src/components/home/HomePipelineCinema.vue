<template>
  <section id="pipeline" ref="sectionRef" class="tt-section scroll-mt-20" data-test="home-pipeline-cinema">
    <div class="tt-container">
      <!-- Ultra-crisp minimal header -->
      <div class="flex flex-col justify-between gap-4 lg:flex-row lg:items-end">
        <div>
          <p class="tt-eyebrow">{{ t('home.ttai.pipeline.eyebrow') }}</p>
          <h2 class="tt-h2 mt-2.5">{{ t('home.ttai.pipeline.title') }}</h2>
        </div>
        <p class="max-w-md text-[14px] leading-relaxed text-[var(--tt-ink-muted)]">
          {{ t('home.ttai.pipeline.desc') }}
        </p>
      </div>

      <!-- Connected 5-Step Film Timeline Track -->
      <div
        class="mt-5 grid grid-cols-2 gap-2 sm:grid-cols-5"
        role="tablist"
        :aria-label="t('home.ttai.pipeline.trackAria')"
      >
        <button
          v-for="stage in pipelineStages"
          :key="stage.id"
          type="button"
          role="tab"
          :aria-selected="activeStage.id === stage.id"
          :data-test="`pipeline-step-${stage.id}`"
          class="tt-track-node group text-left"
          :class="{ 'is-active': activeStage.id === stage.id }"
          @click="activeId = stage.id"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="font-mono text-[11px] font-semibold text-white/45 group-[.is-active]:text-emerald-300">
              {{ stage.step }}
            </span>
            <span
              v-if="stage.status === 'upcoming'"
              class="rounded-full bg-amber-400/18 px-1.5 py-0.5 text-[9.5px] font-semibold text-amber-300"
            >
              {{ t('home.ttai.pipeline.evolving') }}
            </span>
            <span
              v-else
              class="h-1.5 w-1.5 rounded-full bg-white/20 transition-colors group-[.is-active]:bg-emerald-400"
            ></span>
          </div>
          <div class="mt-2 truncate text-[13.5px] font-semibold text-white/75 group-[.is-active]:text-white">
            {{ t(stage.shortTitleKey) }}
          </div>
        </button>
      </div>

      <!-- Full-Width Cinema Stage (Visual occupies >80% of surface) -->
      <div class="relative mt-4 overflow-hidden rounded-[26px] border border-white/[0.1] bg-[#0a0d14] shadow-[0_32px_90px_-36px_rgba(0,0,0,0.85)]">
        <div class="relative aspect-[16/10] w-full sm:aspect-[21/10] lg:aspect-auto lg:h-[440px]">
          <img
            :key="`${activeStage.id}-poster`"
            :src="activeStage.poster"
            :alt="t(activeStage.titleKey)"
            class="absolute inset-0 h-full w-full object-cover object-center"
          />
          <video
            v-if="allowVideoPlayback && shouldMountVideo"
            :key="`${activeStage.id}-video`"
            :src="activeStage.video"
            :poster="activeStage.poster"
            autoplay
            muted
            loop
            playsinline
            preload="metadata"
            class="absolute inset-0 h-full w-full object-cover object-center"
          />

          <!-- Gentle bottom vignette ONLY, keeping upper 70% crystal bright -->
          <div
            class="pointer-events-none absolute inset-0"
            style="background: linear-gradient(180deg, rgba(8,10,15,0.18) 0%, rgba(8,10,15,0.04) 42%, rgba(8,10,15,0.78) 82%, rgba(8,10,15,0.95) 100%);"
          ></div>

          <!-- Top-Left Minimal Flow Breadcrumb -->
          <div class="absolute left-4 top-4 right-4 z-10 flex flex-wrap items-center justify-between gap-2 sm:left-6 sm:right-6 sm:top-6">
            <span class="inline-flex items-center gap-2 rounded-full border border-white/18 bg-black/50 px-3.5 py-1.5 font-mono text-[11px] font-medium text-white/92 backdrop-blur-md">
              <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
              <span>{{ t(activeStage.flowChainKey, flagshipParams) }}</span>
            </span>

            <span
              v-if="activeStage.status === 'upcoming'"
              class="inline-flex items-center gap-1.5 rounded-full border border-amber-400/40 bg-amber-500/20 px-3 py-1 text-[11px] font-semibold text-amber-200 backdrop-blur-md"
            >
              <span class="h-1.5 w-1.5 rounded-full bg-amber-300"></span>
              <span>{{ t('home.ttai.pipeline.upcomingNote') }}</span>
            </span>
          </div>

          <!-- Bottom Floating Frosted Bar: Concise Title + Clickable Series Links + Studio CTA -->
          <div class="absolute inset-x-4 bottom-4 z-10 flex flex-col justify-between gap-4 sm:inset-x-6 sm:bottom-6 lg:flex-row lg:items-end">
            <div class="max-w-2xl">
              <h3 class="text-[22px] font-bold tracking-[-0.025em] text-white sm:text-[28px]">
                {{ t(activeStage.titleKey, flagshipParams) }}
              </h3>
              <p class="mt-1 text-[13.5px] leading-relaxed text-white/82">
                {{ t(activeStage.taglineKey, flagshipParams) }}
              </p>

              <!-- Direct jumps to Model Series Detail pages -->
              <div class="mt-3 flex flex-wrap items-center gap-1.5">
                <router-link
                  v-for="link in activeStage.seriesLinks"
                  :key="link.slug"
                  :to="`/model-plaza/series/${link.slug}`"
                  class="inline-flex items-center gap-1 rounded-full border border-white/20 bg-black/50 px-3 py-1 font-mono text-[11px] font-medium text-white/90 backdrop-blur-md transition-colors hover:border-emerald-300/60 hover:bg-black/75 hover:text-emerald-200"
                >
                  <span>{{ link.label }}</span>
                  <span aria-hidden="true" class="opacity-60">↗</span>
                </router-link>
              </div>
            </div>

            <router-link
              :to="resolveEntryTarget(activeStage.targetRoute)"
              data-test="pipeline-stage-cta"
              class="inline-flex h-10 shrink-0 items-center justify-center gap-2 self-start rounded-full bg-white px-5 text-[13px] font-semibold text-[#080a0f] transition-transform hover:-translate-y-0.5 hover:bg-white/95 lg:self-end"
            >
              <span>{{ t(activeStage.ctaKey) }}</span>
              <Icon name="arrowRight" size="xs" />
            </router-link>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { HOME_PIPELINE_STAGES, resolveHomePipelineStages, type PipelineStageItem } from './homeShowcaseData'
import { buildFlagshipI18nParams, useFlagshipModels } from '@/features/model-catalog/flagships'

const props = defineProps<{
  isAuthenticated: boolean
  allowVideoPlayback: boolean
}>()

const { t, locale } = useI18n()
const { flagships } = useFlagshipModels({ autoFetch: false })
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const flagshipParams = computed(() => buildFlagshipI18nParams(flagships.value, isEn.value))
const pipelineStages = computed(() => resolveHomePipelineStages(flagships.value, isEn.value))
const activeId = ref<string>(HOME_PIPELINE_STAGES[0].id)
const sectionRef = ref<HTMLElement | null>(null)
const shouldMountVideo = ref(false)
let observer: IntersectionObserver | null = null

onMounted(() => {
  if (typeof IntersectionObserver === 'undefined' || !sectionRef.value) {
    shouldMountVideo.value = true
    return
  }
  observer = new IntersectionObserver(
    (entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        shouldMountVideo.value = true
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

const activeStage = computed<PipelineStageItem>(
  () => pipelineStages.value.find((s) => s.id === activeId.value) || pipelineStages.value[0],
)

function resolveEntryTarget(routePath: string) {
  if (props.isAuthenticated) return routePath
  return { path: '/login', query: { redirect: routePath } }
}
</script>

<style scoped>
.tt-track-node {
  position: relative;
  padding: 12px 14px;
  border-radius: 14px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(14, 17, 25, 0.72);
  cursor: pointer;
  transition: border-color 0.2s ease, background-color 0.2s ease, transform 0.2s ease;
}

.tt-track-node:hover {
  border-color: rgba(255, 255, 255, 0.2);
  background: rgba(22, 27, 40, 0.85);
}

.tt-track-node.is-active {
  border-color: rgba(52, 211, 153, 0.5);
  background: linear-gradient(180deg, rgba(52, 211, 153, 0.1) 0%, rgba(14, 17, 25, 0.95) 100%);
}
</style>
