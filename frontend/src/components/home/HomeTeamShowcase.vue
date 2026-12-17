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

      <!-- Visual-Text 50/50 Balanced Layout: Left Cinema Team Studio Photo x Right Clean 2x2 Cards -->
      <div class="mt-9 grid items-stretch gap-5 lg:grid-cols-12">
        <!-- Left 6 Columns: Full-Bleed Real-World Studio Photography with Floating Glass Ledger Pill -->
        <div class="tt-team-visual group lg:col-span-6">
          <img
            :src="teamStudioImg"
            :alt="t('home.ttai.team.preview.workspaceName')"
            class="tt-team-photo"
          />
          <div class="tt-team-scrim" aria-hidden="true"></div>

          <div class="relative z-10 flex h-full min-h-[340px] flex-col justify-between p-5 sm:p-6">
            <!-- Top Row: Subtle Status Tags -->
            <div class="flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-2 rounded-full border border-white/18 bg-black/45 px-3 py-1 text-[11.5px] font-medium text-white/95 backdrop-blur-md">
                <span class="h-1.5 w-1.5 rounded-full bg-[#34d399]"></span>
                <span>{{ t('home.ttai.team.preview.workspaceName') }}</span>
              </span>
              <span class="rounded-full border border-white/18 bg-black/45 px-3 py-1 text-[11px] text-white/85 backdrop-blur-md">
                {{ t('home.ttai.team.preview.invoiceReady') }}
              </span>
            </div>

            <!-- Bottom Floating Liquid-Glass Summary Dock (Concise, zero text wall) -->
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

        <!-- Right 6 Columns: Crisp 2x2 Glass Capability Grid -->
        <div class="grid gap-4 sm:grid-cols-2 lg:col-span-6">
          <div
            v-for="feat in teamFeatures"
            :key="feat.num"
            class="tt-glass-card tt-feat-card"
            :class="`tt-feat-tone-${feat.tone}`"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="font-mono text-[11px] text-[var(--tt-ink-faint)]">{{ feat.num }}</span>
              <span class="tt-feat-dot" aria-hidden="true"></span>
            </div>
            <h3 class="tt-h3 mt-4">{{ t(feat.titleKey) }}</h3>
            <p class="tt-body mt-2">{{ t(feat.descKey) }}</p>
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

/* Right 2x2 Bento Feature Cards */
.tt-feat-card {
  display: flex;
  flex-direction: column;
  padding: 22px 20px;
  overflow: hidden;
}

.tt-feat-card::before {
  content: '';
  position: absolute;
  inset: 0 0 auto 0;
  height: 92px;
  pointer-events: none;
}

.tt-feat-tone-indigo::before {
  background: radial-gradient(88% 100% at 90% 0%, rgba(129, 140, 248, 0.2), transparent 72%);
}

.tt-feat-tone-sky::before {
  background: radial-gradient(88% 100% at 90% 0%, rgba(56, 189, 248, 0.2), transparent 72%);
}

.tt-feat-tone-mint::before {
  background: radial-gradient(88% 100% at 90% 0%, rgba(52, 211, 153, 0.18), transparent 72%);
}

.tt-feat-tone-amber::before {
  background: radial-gradient(88% 100% at 90% 0%, rgba(251, 191, 36, 0.15), transparent 72%);
}

.tt-feat-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
}

.tt-feat-tone-indigo .tt-feat-dot {
  background: #818cf8;
  box-shadow: 0 0 10px rgba(129, 140, 248, 0.7);
}

.tt-feat-tone-sky .tt-feat-dot {
  background: #38bdf8;
  box-shadow: 0 0 10px rgba(56, 189, 248, 0.7);
}

.tt-feat-tone-mint .tt-feat-dot {
  background: #34d399;
  box-shadow: 0 0 10px rgba(52, 211, 153, 0.7);
}

.tt-feat-tone-amber .tt-feat-dot {
  background: #fbbf24;
  box-shadow: 0 0 10px rgba(251, 191, 36, 0.65);
}
</style>
