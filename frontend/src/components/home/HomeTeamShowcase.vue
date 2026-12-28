<template>
  <section id="team-workspace" class="tt-section scroll-mt-20">
    <div class="tt-container">
      <!-- Balanced Top Header -->
      <div class="flex flex-col justify-between gap-6 lg:flex-row lg:items-end">
        <div class="max-w-2xl">
          <p class="tt-eyebrow">{{ t('home.ttai.team.eyebrow') }}</p>
          <h2 class="tt-h2 mt-3">{{ t('home.ttai.team.title') }}</h2>
          <p class="tt-lead mt-3.5">{{ t('home.ttai.team.desc') }}</p>
        </div>

        <div class="flex flex-wrap items-center gap-3.5">
          <router-link :to="teamEntryTo" class="tt-btn-primary">
            <span>{{ t('home.ttai.team.primaryCta') }}</span>
            <Icon name="arrowRight" size="xs" />
          </router-link>
          <router-link :to="teamJoinTo" class="tt-btn-ghost">
            <span>{{ t('home.ttai.team.secondaryCta') }}</span>
          </router-link>
        </div>
      </div>

      <!-- Visual-First Studio Showcase: 7-col Full Photography x 5-col Compact 4-Row Spec Rail -->
      <div class="mt-8 grid items-stretch gap-5 lg:grid-cols-12">
        <div class="tt-team-visual group lg:col-span-7">
          <img
            :src="teamStudioImg"
            :alt="t('home.ttai.team.preview.workspaceName')"
            class="tt-team-photo"
          />
          <div class="tt-team-scrim" aria-hidden="true"></div>

          <div class="relative z-10 flex h-full min-h-[320px] flex-col justify-between p-5 sm:p-6">
            <div class="flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-2 rounded-full border border-white/18 bg-black/45 px-3 py-1 text-[11.5px] font-medium text-white/95 backdrop-blur-md">
                <span class="h-1.5 w-1.5 rounded-full bg-[#34d399]"></span>
                <span>{{ t('home.ttai.team.preview.workspaceName') }}</span>
              </span>
              <span class="rounded-full border border-white/18 bg-black/45 px-3 py-1 text-[11px] text-white/85 backdrop-blur-md">
                {{ t('home.ttai.team.preview.invoiceReady') }}
              </span>
            </div>

            <div class="tt-team-dock">
              <div class="grid grid-cols-3 gap-3">
                <div class="min-w-0">
                  <div class="truncate text-[10.5px] text-white/60">{{ t('home.ttai.team.preview.walletLabel') }}</div>
                  <div class="mt-0.5 truncate text-[13px] font-semibold text-white">{{ t('home.ttai.team.preview.walletValue') }}</div>
                </div>
                <div class="min-w-0 border-l border-white/12 pl-3">
                  <div class="truncate text-[10.5px] text-white/60">{{ t('home.ttai.team.preview.billingLaneLabel') }}</div>
                  <div class="mt-0.5 truncate text-[13px] font-semibold text-white">{{ t('home.ttai.team.preview.billingLaneValue') }}</div>
                </div>
                <div class="min-w-0 border-l border-white/12 pl-3">
                  <div class="truncate text-[10.5px] text-white/60">{{ t('home.ttai.team.preview.voicePoolTitle') }}</div>
                  <div class="mt-0.5 truncate text-[13px] font-semibold text-[#7dd3fc]">{{ t('home.ttai.team.preview.row3Cap') }}</div>
                </div>
              </div>
            </div>
          </div>
        </div>

        <div class="flex flex-col justify-between gap-3 lg:col-span-5">
          <div
            v-for="feat in teamFeatures"
            :key="feat.num"
            class="tt-glass-card tt-feat-card flex items-start gap-3.5 !p-4"
            :class="`tt-feat-tone-${feat.tone}`"
          >
            <span class="mt-0.5 font-mono text-[11px] font-semibold text-[var(--tt-ink-faint)]">{{ feat.num }}</span>
            <div class="min-w-0">
              <h3 class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--tt-ink)]">{{ t(feat.titleKey) }}</h3>
              <p class="mt-1 line-clamp-2 text-[12.5px] leading-relaxed text-[var(--tt-ink-muted)]">{{ t(feat.descKey) }}</p>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { HOME_SECTION_VISUALS } from '@/components/home/homeShowcaseData'

const props = defineProps<{
  isAuthenticated: boolean
}>()

const { t } = useI18n()

const teamStudioImg = HOME_SECTION_VISUALS.teamStudio

const teamEntryTo = computed(() =>
  props.isAuthenticated ? '/teams' : { path: '/login', query: { redirect: '/teams' } },
)
const teamJoinTo = computed(() =>
  props.isAuthenticated ? '/teams/join' : { path: '/login', query: { redirect: '/teams/join' } },
)

const teamFeatures = [
  {
    num: '01',
    tone: 'indigo',
    titleKey: 'home.ttai.team.features.walletTitle',
    descKey: 'home.ttai.team.features.walletDesc',
  },
  {
    num: '02',
    tone: 'sky',
    titleKey: 'home.ttai.team.features.attributionTitle',
    descKey: 'home.ttai.team.features.attributionDesc',
  },
  {
    num: '03',
    tone: 'mint',
    titleKey: 'home.ttai.team.features.voicesTitle',
    descKey: 'home.ttai.team.features.voicesDesc',
  },
  {
    num: '04',
    tone: 'amber',
    titleKey: 'home.ttai.team.features.seatsTitle',
    descKey: 'home.ttai.team.features.seatsDesc',
  },
]
</script>

<style scoped>
/* Left Cinema Studio Photography Showcase */
.tt-team-visual {
  position: relative;
  border-radius: 22px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background-color: #101624;
  box-shadow:
    0 24px 70px -28px rgba(0, 0, 0, 0.72),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
}

.tt-team-photo {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center;
  transition: transform 0.65s cubic-bezier(0.22, 1, 0.36, 1);
}

.tt-team-visual:hover .tt-team-photo {
  transform: scale(1.035);
}

.tt-team-scrim {
  position: absolute;
  inset: 0;
  background: linear-gradient(
    180deg,
    rgba(10, 14, 24, 0.28) 0%,
    rgba(10, 14, 24, 0.08) 44%,
    rgba(10, 14, 24, 0.84) 100%
  );
}

.tt-team-dock {
  padding: 13px 16px;
  border-radius: 15px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(12, 17, 28, 0.68);
  backdrop-filter: blur(22px) saturate(140%);
  -webkit-backdrop-filter: blur(22px) saturate(140%);
}

/* Right 2x2 Machined Obsidian Feature Cards */
.tt-feat-card {
  display: flex;
  flex-direction: column;
  padding: 22px 20px;
  overflow: hidden;
  border-top-width: 2px;
}

.tt-feat-tone-indigo {
  border-top-color: #38bdf8;
}

.tt-feat-tone-sky {
  border-top-color: #2dd4bf;
}

.tt-feat-tone-mint {
  border-top-color: #34d399;
}

.tt-feat-tone-amber {
  border-top-color: #f59e0b;
}

.tt-feat-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
}

.tt-feat-tone-indigo .tt-feat-dot {
  background: #38bdf8;
}

.tt-feat-tone-sky .tt-feat-dot {
  background: #2dd4bf;
}

.tt-feat-tone-mint .tt-feat-dot {
  background: #34d399;
}

.tt-feat-tone-amber .tt-feat-dot {
  background: #f59e0b;
}
</style>
