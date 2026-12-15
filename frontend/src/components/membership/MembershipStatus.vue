<template>
  <div class="space-y-4">
    <!-- Nameplate: the member's own original badge and tier colours lead the page. -->
    <section class="hero" :class="[`tier-${data.level}`, celebrating && 'is-celebrating']" :style="tierVars(data.level)" data-test="membership-status" :data-level="data.level">
      <div class="hero-bg" aria-hidden="true" />

      <div v-if="celebrating" class="levelup" role="status" data-test="level-up">
        <span class="levelup-mark" aria-hidden="true">▲</span>
        <p class="min-w-0"><strong>{{ t('membership.levelUpTitle') }}</strong> {{ t('membership.levelUpText', { title: currentTitle }) }}</p>
        <button type="button" class="levelup-close" @click="celebrating = false">{{ t('membership.dismiss') }}</button>
      </div>

      <div class="hero-main">
        <div class="stage">
          <span class="stage-rays" aria-hidden="true" />
          <span class="stage-ring" aria-hidden="true" />
          <span v-for="(s, i) in sparkles" :key="i" class="sparkle" :style="s" aria-hidden="true" />
          <span v-if="celebrating" class="burst" aria-hidden="true"><i v-for="n in 12" :key="n" :style="{ '--a': `${n * 30}deg` }" /></span>
          <MemberAvatarFrame
            v-if="showAvatarFrameStage"
            :level="data.level"
            :avatar-url="memberAvatarUrl"
            :initials="memberInitials"
            :alt="memberDisplayName"
            size="lg"
            :interactive="true"
            class="stage-avatar-frame"
          />
          <MembershipBadge
            v-else
            :level="data.level"
            :label="t('membership.badgeLabel', { title: currentTitle })"
            class="stage-badge"
          />
        </div>

        <div class="identity min-w-0">
          <p class="eyebrow">
            <span class="lv-plate">{{ levelTag(data.level) }}</span>
            <span>{{ t('membership.current') }}</span>
            <MembershipBadge
              v-if="showAvatarFrameStage"
              :level="data.level"
              :label="t('membership.badgeLabel', { title: currentTitle })"
              class="h-4 w-4 shrink-0"
            />
          </p>
          <h2 class="name" data-test="current-title">{{ currentTitle }}</h2>
          <p class="mt-2 flex flex-wrap gap-1.5">
            <span v-if="data.manual_level !== null" class="chip chip-manual">{{ t('membership.manual') }}</span>
            <span v-else-if="maxed" class="chip chip-max">{{ t('membership.maxedTitle') }}</span>
          </p>
        </div>

        <dl class="stats">
          <div class="stat"><dt>{{ t('membership.historyTotal') }}</dt><dd>{{ t('membership.credits', { amount: amount(data.total_recharged) }) }}</dd></div>
          <div class="stat"><dt>{{ t('membership.actualConcurrency') }}</dt><dd>{{ data.effective_concurrency ?? data.account_concurrency }}</dd></div>
        </dl>
      </div>

      <!-- Quest: current badge → XP bar → the one visible next badge, still locked. -->
      <div class="quest" aria-live="polite">
        <template v-if="scope.goal">
          <div class="quest-head">
            <p class="quest-title">{{ t('membership.questTitle') }}</p>
            <span v-if="near" class="chip chip-near">{{ t('membership.almost') }}</span>
          </div>
          <p class="goal" data-test="goal">{{ t('membership.untilNext', { title: title(scope.goal.level, data.tiers), amount: amount(scope.goal.remaining) }) }}</p>
          <div class="track" :style="tierVars(scope.goal.level, 'next')">
            <MembershipBadge :level="data.level" class="node" />
            <div class="xp" role="progressbar" :aria-label="t('membership.progress')" aria-valuemin="0" :aria-valuemax="scope.goal.target" :aria-valuenow="Math.min(data.total_recharged, scope.goal.target)">
              <span class="xp-fill" :style="{ width: `${percent}%` }"><i class="xp-head" /></span>
              <span class="xp-ticks" aria-hidden="true" />
            </div>
            <div class="node-next" :class="near && 'is-near'">
              <MembershipBadge :level="scope.goal.level" locked class="node" />
              <span class="lock" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="M5 7V5a3 3 0 0 1 6 0v2h.5A1.5 1.5 0 0 1 13 8.5v5a1.5 1.5 0 0 1-1.5 1.5h-7A1.5 1.5 0 0 1 3 13.5v-5A1.5 1.5 0 0 1 4.5 7zm1.5 0h3V5a1.5 1.5 0 0 0-3 0z" fill="currentColor" /></svg></span>
            </div>
          </div>
          <div class="track-foot">
            <span>{{ t('membership.toward', { total: amount(data.total_recharged), target: amount(scope.goal.target) }) }}</span>
            <span class="font-semibold">{{ t('membership.percentDone', { n: percent }) }}</span>
          </div>
        </template>
        <div v-else class="idle" :class="`idle-${idleKind}`">
          <span v-if="idleKind !== 'manual'" class="idle-bar" aria-hidden="true"><span /></span>
          <p class="text-sm" data-test="idle">{{ t(idleStatusKey(data)) }}</p>
        </div>
      </div>
    </section>

    <section v-if="scope.current" class="space-y-2" :aria-label="t('membership.tierDetails')">
      <h3 class="px-1 text-sm font-semibold text-gray-900 dark:text-white">{{ t('membership.tierDetails') }}</h3>
      <ol class="tier-grid">
        <li v-for="item in tierCards" :key="item.tier.level" class="card tier-card" :class="`is-${item.kind}`" :style="tierVars(item.tier.level)" :aria-current="item.kind === 'current' ? 'step' : undefined" :data-tier="item.tier.level">
          <div class="flex items-start gap-3">
            <MembershipBadge :level="item.tier.level" :locked="item.kind === 'next'" class="h-11 w-11 shrink-0" />
            <div class="min-w-0">
              <p class="kind">{{ t(item.kind === 'current' ? 'membership.current' : 'membership.nextLevel') }}<template v-if="item.kind === 'next'"> · {{ t('membership.lockedTier') }}</template></p>
              <h4 class="mt-0.5 flex flex-wrap items-baseline gap-x-2 font-semibold text-gray-900 dark:text-white"><span class="break-words">{{ title(item.tier.level, data.tiers) }}</span><span class="level-tag">{{ levelTag(item.tier.level) }}</span></h4>
            </div>
          </div>
          <dl class="mt-3 space-y-1.5 text-sm">
            <div v-if="item.kind === 'next' && scope.goal" class="tier-line"><dt class="sr-only">{{ t('membership.threshold') }}</dt><dd>{{ t('membership.upgradeAt', { amount: amount(scope.goal.target) }) }}</dd></div>
            <div v-if="item.tier.reference_concurrency != null" class="tier-line"><dt>{{ t('membership.referenceConcurrency') }}</dt><dd class="font-medium tabular-nums text-gray-900 dark:text-white">{{ item.tier.reference_concurrency }}</dd></div>
            <div v-if="item.tier.media_storage_quota_mb != null" class="tier-line"><dt>{{ t('membership.cloudQuotaLabel') }}</dt><dd class="font-medium tabular-nums text-gray-900 dark:text-white">{{ formatStorageQuotaMB(item.tier.media_storage_quota_mb) }}</dd></div>
            <div v-if="item.tier.media_retention_days != null" class="tier-line"><dt>{{ t('membership.retentionDaysLabel') }}</dt><dd class="font-medium tabular-nums text-gray-900 dark:text-white">{{ t('membership.retentionDaysValue', { days: item.tier.media_retention_days }) }}</dd></div>
          </dl>
          <p v-if="item.tier.benefit_note" class="mt-2 whitespace-pre-line break-words text-sm text-gray-600 dark:text-dark-300">{{ item.tier.benefit_note }}</p>
          <p v-else-if="item.kind === 'current' && item.tier.reference_concurrency == null && item.tier.media_storage_quota_mb == null && item.tier.media_retention_days == null" class="mt-2 text-sm text-gray-400 dark:text-dark-400">{{ t('membership.noDetails') }}</p>
        </li>
      </ol>
    </section>

    <div class="space-y-1 px-1 text-xs leading-relaxed text-gray-500 dark:text-dark-400">
      <p>{{ t('membership.historyNote') }}</p>
      <p v-if="showsReference">{{ t('membership.referenceNote') }}</p>
      <p v-if="showsCloud">{{ t('membership.cloudNote') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getActivePinia } from 'pinia'
import { formatStorageQuotaMB } from '@/api/mediaCloud'
import { useAuthStore } from '@/stores/auth'
import { membershipLevels, type Membership, type MembershipTierInfo } from '@/types/membership'
import MemberAvatarFrame from './MemberAvatarFrame.vue'
import MembershipBadge from './MembershipBadge.vue'
import { idleStatusKey, levelTag, memberScope, useTierLabels } from './presentation'
import { tierVars } from './tierArt'

// seenKey: per-user storage key; when set, a rise in the automatic level since the last visit is celebrated once.
const props = defineProps<{ data: Membership; seenKey?: string }>()
const { t } = useI18n()
const { title, amount } = useTierLabels()
const authStore = getActivePinia() ? useAuthStore() : null
const memberAvatarUrl = computed(() => authStore?.user?.avatar_url?.trim() || '')
const memberDisplayName = computed(() => authStore?.user?.username?.trim() || authStore?.user?.email?.split('@')[0] || '')
const memberInitials = computed(() => (memberDisplayName.value ? memberDisplayName.value.substring(0, 2).toUpperCase() : 'U'))
const showAvatarFrameStage = computed(() => Boolean(authStore?.user))
const scope = computed(() => memberScope(props.data))
const currentTitle = computed(() => title(props.data.level, props.data.tiers))
const percent = computed(() => {
  const goal = scope.value.goal
  if (!goal || goal.target <= 0) return 0
  const raw = Math.max(0, Math.min(100, (props.data.total_recharged / goal.target) * 100))
  // Never display 100% while a remainder is still owed.
  return goal.remaining > 0 ? Math.min(99, Math.floor(raw)) : Math.floor(raw)
})
const near = computed(() => !!scope.value.goal && percent.value >= 80)
const maxed = computed(() => props.data.manual_level === null && props.data.level === 6)
const idleKind = computed(() => props.data.manual_level !== null ? 'manual' : props.data.level === 6 ? 'max' : props.data.level > 0 ? 'top' : 'closed')
const tierCards = computed(() => {
  const cards: { kind: 'current' | 'next'; tier: MembershipTierInfo }[] = []
  if (scope.value.current) cards.push({ kind: 'current', tier: scope.value.current })
  if (scope.value.next) cards.push({ kind: 'next', tier: scope.value.next })
  return cards
})
const showsReference = computed(() => tierCards.value.some(card => card.tier.reference_concurrency != null))
const showsCloud = computed(() => tierCards.value.some(card => card.tier.media_storage_quota_mb != null || card.tier.media_retention_days != null))

// Ornament grows with the tier: higher tiers earn more orbiting sparks around the badge.
const sparkSpots = [[8, 18], [86, 14], [92, 70], [14, 82], [50, 2], [2, 48]]
const sparkles = computed(() => sparkSpots.slice(0, Math.max(0, props.data.level - 1)).map(([x, y], i) => ({ left: `${x}%`, top: `${y}%`, animationDelay: `${i * 0.45}s` })))

const celebrating = ref(false)
watch([() => props.seenKey, () => props.data.level, () => props.data.manual_level], ([key, level, manual]) => {
  celebrating.value = false
  if (!key) return
  try {
    if (manual !== null) {
      // Restoring automatic after a manual assignment is not an earned upgrade.
      localStorage.removeItem(key)
      return
    }
    const stored = localStorage.getItem(key)
    const previous = membershipLevels.find(id => String(id) === stored)
    localStorage.setItem(key, String(level))
    celebrating.value = previous !== undefined && level > previous
  } catch { /* The badge and rank remain usable without browser storage. */ }
}, { immediate: true })
</script>

<style scoped>
/* ---------- Nameplate ----------
   Tier colour is a light wash over the site's own white / dark-800 card, so the
   nameplate sits in the page instead of on top of it. Saturation lives in the badge and XP bar. */
.hero { @apply relative isolate overflow-hidden rounded-2xl border p-5 sm:p-6; container-type: inline-size;
  border-color: color-mix(in srgb, var(--tier-core) 16%, #e5e7eb);
  box-shadow: 0 1px 3px rgb(0 0 0 / .04), 0 10px 28px -20px color-mix(in srgb, var(--tier-core) 30%, transparent); }
.hero-bg { position: absolute; inset: 0; z-index: -1;
  background:
    radial-gradient(26rem 16rem at 0% 0%, color-mix(in srgb, var(--tier-glow) 20%, transparent), transparent 70%),
    repeating-linear-gradient(135deg, transparent 0 22px, color-mix(in srgb, var(--tier-core) 3%, transparent) 22px 23px),
    linear-gradient(135deg, color-mix(in srgb, var(--tier-light) 42%, white) 0%, #fff 58%); }
.dark .hero { border-color: color-mix(in srgb, var(--tier-glow) 24%, rgba(255, 255, 255, 0.11)); box-shadow: 0 20px 44px -26px color-mix(in srgb, var(--tier-glow) 34%, transparent); }
.dark .hero-bg { background:
    radial-gradient(28rem 18rem at 0% 0%, color-mix(in srgb, var(--tier-glow) 22%, transparent), transparent 70%),
    repeating-linear-gradient(135deg, transparent 0 22px, color-mix(in srgb, var(--tier-glow) 4%, transparent) 22px 23px),
    linear-gradient(135deg, color-mix(in srgb, var(--tier-core) 16%, #1d2231) 0%, #181c28 64%); }

.hero-main { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 1rem 1.25rem; align-items: center; }
.stats { grid-column: 1 / -1; display: grid; grid-template-columns: 1fr 1fr; gap: .625rem; }
@container (min-width: 40rem) {
  .hero-main { grid-template-columns: auto minmax(0, 1fr) minmax(13rem, auto); }
  .stats { grid-column: auto; grid-template-columns: 1fr; }
}

/* Badge stage: halo, slow light rays, tier-scaled sparks. */
.stage { position: relative; width: 6.5rem; height: 6rem; display: grid; place-items: center; overflow: visible; }
@container (min-width: 30rem) { .stage { width: 9rem; height: 8.5rem; } }
.stage-avatar-frame { margin: 0 !important; }
.stage-badge { position: relative; width: 78%; height: 78%; filter: drop-shadow(0 5px 9px color-mix(in srgb, var(--tier-ink) 24%, transparent)); animation: bob 5s ease-in-out infinite; }
.stage-ring { position: absolute; inset: 6%; border-radius: 9999px;
  background: radial-gradient(circle, color-mix(in srgb, var(--tier-glow) 34%, transparent) 0%, transparent 68%);
  box-shadow: inset 0 0 0 1.5px color-mix(in srgb, var(--tier-core) 20%, transparent); }
.stage-rays { position: absolute; inset: -14%; border-radius: 9999px; opacity: calc(.08 + var(--ray, 0) * .045);
  background: repeating-conic-gradient(from 0deg, color-mix(in srgb, var(--tier-glow) 80%, transparent) 0 7deg, transparent 7deg 22deg);
  -webkit-mask: radial-gradient(circle, #000 30%, transparent 70%); mask: radial-gradient(circle, #000 30%, transparent 70%);
  animation: spin 40s linear infinite; }
.tier-0 .stage-rays { display: none; }
.tier-1 { --ray: 0 } .tier-2 { --ray: 1 } .tier-3 { --ray: 2 } .tier-4 { --ray: 3 } .tier-5 { --ray: 4 } .tier-6 { --ray: 6 }
.tier-6 .stage-ring { box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--tier-glow) 70%, transparent), 0 0 0 4px color-mix(in srgb, var(--tier-glow) 18%, transparent); }
.sparkle { position: absolute; width: 9px; height: 9px; margin: -4.5px 0 0 -4.5px; background: var(--tier-glow);
  clip-path: polygon(50% 0, 62% 38%, 100% 50%, 62% 62%, 50% 100%, 38% 62%, 0 50%, 38% 38%); animation: twinkle 2.6s ease-in-out infinite; }
.dark .sparkle { background: var(--tier-night); }

.eyebrow { @apply flex items-center gap-2 text-xs font-medium; color: color-mix(in srgb, var(--tier-ink) 80%, #6b7280); }
.dark .eyebrow { color: color-mix(in srgb, var(--tier-night) 75%, #9ca3af); }
.lv-plate { @apply rounded-md px-1.5 py-0.5 font-semibold tabular-nums tracking-wide text-white; background: linear-gradient(135deg, var(--tier-core), var(--tier-ink)); }
.name { @apply mt-1 break-words text-2xl font-bold tracking-tight sm:text-3xl; color: var(--tier-ink);
  background: linear-gradient(100deg, var(--tier-ink) 20%, var(--tier-core) 50%, var(--tier-ink) 80%); background-size: 220% 100%;
  -webkit-background-clip: text; background-clip: text; -webkit-text-fill-color: transparent; animation: sheen 7s ease-in-out infinite; }
.dark .name { color: var(--tier-night); background-image: linear-gradient(100deg, var(--tier-night) 20%, #fff 50%, var(--tier-night) 80%); }
.chip { @apply rounded-full px-2.5 py-0.5 text-xs font-medium; }
.chip-manual { @apply bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200; }
.chip-max { color: #fff; background: linear-gradient(135deg, var(--tier-glow), var(--tier-ink)); }
.chip-near { color: var(--next-ink, var(--tier-ink)); background: color-mix(in srgb, var(--tier-glow) 25%, transparent); animation: pulse-soft 1.8s ease-in-out infinite; }
.dark .chip-near { color: var(--tier-night); }

.stat { @apply rounded-xl px-3.5 py-2.5 backdrop-blur-sm; background: rgb(255 255 255 / .78); box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--tier-core) 12%, #e5e7eb); }
.dark .stat { background: rgb(19 22 32 / .55); box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--tier-glow) 22%, rgba(255, 255, 255, 0.09)); }
.stat dt { @apply text-xs text-gray-500 dark:text-slate-400; }
.stat dd { @apply mt-0.5 text-lg font-semibold tabular-nums text-gray-900 dark:text-white; }

/* ---------- Quest ---------- */
.quest { @apply mt-5 border-t pt-4; border-color: color-mix(in srgb, var(--tier-core) 12%, #e5e7eb); }
.dark .quest { border-color: color-mix(in srgb, var(--tier-glow) 14%, rgba(255, 255, 255, 0.08)); }
.quest-head { @apply flex items-center gap-2; }
.quest-title { @apply text-xs font-semibold uppercase tracking-wider; color: color-mix(in srgb, var(--tier-ink) 85%, #6b7280); }
.dark .quest-title { color: color-mix(in srgb, var(--tier-night) 80%, #9ca3af); }
.goal { @apply mt-1 text-base font-semibold text-gray-900 dark:text-white; }
.track { @apply mt-3 flex items-center gap-2.5; }
.track :deep(.node) { width: 2.5rem; height: 2.5rem; flex-shrink: 0; }
@container (min-width: 30rem) { .track :deep(.node) { width: 3rem; height: 3rem; } }
.xp { @apply relative h-3.5 min-w-0 flex-1 rounded-full; background: color-mix(in srgb, var(--tier-core) 8%, #e5e7eb); box-shadow: inset 0 1px 2px rgb(0 0 0 / .12); }
.dark .xp { background: color-mix(in srgb, var(--tier-glow) 14%, rgba(255, 255, 255, 0.08)); }
.xp-fill { position: absolute; inset: 0 auto 0 0; border-radius: inherit; overflow: visible;
  background: linear-gradient(90deg, var(--tier-core), var(--next-core)); box-shadow: 0 0 12px -2px var(--next-glow); transition: width .9s cubic-bezier(.2,.8,.2,1); }
.xp-fill::after { content: ''; position: absolute; inset: 0; border-radius: inherit;
  background: linear-gradient(100deg, transparent 30%, rgb(255 255 255 / .55) 50%, transparent 70%); background-size: 200% 100%; animation: sheen 2.8s linear infinite; }
.xp-head { position: absolute; right: -7px; top: 50%; width: 14px; height: 14px; margin-top: -7px; border-radius: 9999px; background: #fff;
  box-shadow: 0 0 0 3px var(--next-core), 0 0 14px 3px var(--next-glow); }
.xp-ticks { position: absolute; inset: 0; border-radius: inherit; pointer-events: none;
  background: repeating-linear-gradient(90deg, transparent 0 calc(10% - 1px), rgb(255 255 255 / .55) calc(10% - 1px) 10%); }
.dark .xp-ticks { background: repeating-linear-gradient(90deg, transparent 0 calc(10% - 1px), rgb(15 23 42 / .5) calc(10% - 1px) 10%); }
.node-next { position: relative; flex-shrink: 0; }
.node-next.is-near::before { content: ''; position: absolute; inset: -6px; border-radius: 9999px; background: radial-gradient(circle, var(--next-glow), transparent 70%); animation: pulse-soft 1.8s ease-in-out infinite; }
.lock { position: absolute; right: -4px; bottom: -4px; display: grid; place-items: center; width: 1.125rem; height: 1.125rem; border-radius: 9999px; color: #fff; background: var(--next-ink); box-shadow: 0 0 0 2px #fff; }
.dark .lock { box-shadow: 0 0 0 2px #111827; }
.lock svg { width: .625rem; height: .625rem; }
.track-foot { @apply mt-2 flex flex-wrap justify-between gap-x-4 gap-y-1 text-xs tabular-nums text-gray-600 dark:text-dark-300; }

.idle { @apply flex flex-col gap-2 text-gray-700 dark:text-dark-200; }
.idle-bar { @apply block h-2.5 overflow-hidden rounded-full; background: color-mix(in srgb, var(--tier-core) 8%, #e5e7eb); }
.dark .idle-bar { background: color-mix(in srgb, var(--tier-glow) 12%, #1f2937); }
.idle-bar > span { display: block; height: 100%; width: 100%; background: linear-gradient(90deg, var(--tier-core), var(--tier-glow), var(--tier-core)); background-size: 200% 100%; animation: sheen 4s linear infinite; }
.idle-closed .idle-bar > span { width: 0; }
.idle-max p { @apply font-semibold; color: var(--tier-ink); }
.dark .idle-max p { color: var(--tier-night); }

/* ---------- One-time level-up ---------- */
.levelup { @apply mb-4 flex items-center gap-3 rounded-xl px-3.5 py-2.5 text-sm text-white; background: linear-gradient(110deg, var(--tier-ink), var(--tier-core) 60%, var(--tier-glow)); animation: drop-in .6s cubic-bezier(.2,1.4,.4,1) both; }
.levelup-mark { @apply grid h-6 w-6 shrink-0 place-items-center rounded-full bg-white/25 text-xs; }
.levelup-close { @apply ml-auto shrink-0 rounded-lg bg-white/20 px-2.5 py-1 text-xs font-medium hover:bg-white/30; }
.is-celebrating .stage-badge { animation: pop .9s cubic-bezier(.2,1.6,.4,1) both, bob 5s ease-in-out .9s infinite; }
.burst { position: absolute; inset: 0; pointer-events: none; }
.burst i { position: absolute; left: 50%; top: 50%; width: 4px; height: 14px; margin: -7px 0 0 -2px; border-radius: 2px; background: var(--tier-glow);
  transform: rotate(var(--a)) translateY(0); opacity: 0; animation: burst 1.1s ease-out .25s both; }

/* ---------- King (Lv.6): satin obsidian & gold ----------
   The only tier whose nameplate is satin obsidian-bronze with gold foil for the rim,
   plate, name and bar, softened slightly in light mode so it sits harmoniously on light pages
   while remaining unmistakably distinct from Lv.2 gold. */
.hero.tier-6 { border-color: rgba(182, 146, 70, 0.48); box-shadow: 0 2px 6px rgb(40 31 16 / .12), 0 18px 38px -22px rgb(34 26 14 / .42); }
.dark .hero.tier-6 { border-color: rgb(201 162 74 / .38); box-shadow: 0 18px 40px -24px rgb(201 162 74 / .3); }
.hero.tier-6::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 2px; z-index: 1;
  background: linear-gradient(90deg, transparent, #9a7732 12%, #f1d99a 50%, #9a7732 88%, transparent); }
.hero.tier-6 .hero-bg { background:
    radial-gradient(24rem 15rem at 6% 0%, rgb(217 180 92 / .26), transparent 70%),
    repeating-linear-gradient(135deg, transparent 0 22px, rgb(217 180 92 / .055) 22px 23px),
    linear-gradient(135deg, #362e23 0%, #262018 52%, #1d1812 100%); }
.dark .hero.tier-6 .hero-bg { background:
    radial-gradient(24rem 15rem at 4% 0%, rgb(201 162 74 / .2), transparent 70%),
    repeating-linear-gradient(135deg, transparent 0 22px, rgb(201 162 74 / .05) 22px 23px),
    linear-gradient(135deg, #25211b 0%, #16140f 52%, #0e0d0b 100%); }
.hero.tier-6 .stage-ring { background: radial-gradient(circle, rgb(217 184 99 / .42) 0%, rgb(217 184 99 / .08) 55%, transparent 70%);
  box-shadow: inset 0 0 0 1.5px rgb(212 175 90 / .75), 0 0 0 4px rgb(212 175 90 / .12); }
.hero.tier-6 .stage-badge { filter: drop-shadow(0 0 8px rgb(236 210 144 / .35)) drop-shadow(0 4px 6px rgb(0 0 0 / .55)); }
.hero.tier-6 .sparkle { background: #e3c479; }
.hero.tier-6 .eyebrow { color: #c8b48c; }
.hero.tier-6 .lv-plate, .hero.tier-6 .chip-max { color: #17140f; background: linear-gradient(135deg, #f3dc98, #c9a24a 55%, #a07c32); box-shadow: inset 0 1px 0 rgb(255 248 220 / .6); }
.hero.tier-6 .name, .dark .hero.tier-6 .name { color: #e3c479; background-image: linear-gradient(100deg, #d9b863 18%, #fff4d0 50%, #d9b863 82%); }
.hero.tier-6 .stat { background: rgb(255 255 255 / .045); box-shadow: inset 0 0 0 1px rgb(201 162 74 / .3); }
.hero.tier-6 .stat dt { color: #a99c82; }
.hero.tier-6 .stat dd { color: #f5ecd6; }
.hero.tier-6 .quest { border-color: rgb(201 162 74 / .22); }
.hero.tier-6 .quest-title { color: #c8b48c; }
.hero.tier-6 .goal, .hero.tier-6 .idle { color: #e7dcc3; }
.hero.tier-6 .idle-max p { color: #e3c479; }
.hero.tier-6 .idle-bar { background: rgb(255 255 255 / .08); box-shadow: inset 0 0 0 1px rgb(201 162 74 / .18); }
.hero.tier-6 .idle-bar > span { background: linear-gradient(90deg, #6e5420, #c9a24a 35%, #f6e6b0 52%, #c9a24a 68%, #6e5420); background-size: 200% 100%; }
.hero.tier-6 .track-foot { color: #b9ab90; }
.hero.tier-6 .levelup { background: linear-gradient(110deg, #0e0d0b, #2b261e 55%, #8a6a2a); color: #f6e7bd; box-shadow: inset 0 0 0 1px rgb(201 162 74 / .35); }

/* ---------- Tier cards ---------- */
.tier-grid { display: grid; gap: .75rem; grid-template-columns: repeat(auto-fit, minmax(15rem, 1fr)); }
.tier-card { @apply relative overflow-hidden p-4; }
.tier-card::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 3px; background: linear-gradient(90deg, var(--tier-core), var(--tier-glow)); }
.tier-card.is-next::before { opacity: .45; }
.tier-card[data-tier="6"]::before { height: 4px; background: linear-gradient(90deg, #16130f 0 30%, #a8843a 55%, #ecd290 72%, #16130f); }
.kind { @apply text-xs font-medium; color: var(--tier-ink); }
.dark .kind { color: var(--tier-night); }
.tier-card.is-next .kind { @apply text-gray-500 dark:text-dark-300; }
.level-tag { @apply rounded-md bg-gray-100 px-1.5 py-0.5 text-xs font-medium tabular-nums text-gray-600 dark:bg-dark-700 dark:text-dark-200; }
.tier-line { @apply flex items-baseline gap-2 text-gray-600 dark:text-dark-300; }

@keyframes spin { to { transform: rotate(360deg); } }
@keyframes bob { 0%, 100% { transform: translateY(0); } 50% { transform: translateY(-3px); } }
@keyframes twinkle { 0%, 100% { opacity: .25; transform: scale(.6); } 50% { opacity: 1; transform: scale(1.1); } }
@keyframes sheen { 0% { background-position: 120% 0; } 100% { background-position: -120% 0; } }
@keyframes pulse-soft { 0%, 100% { opacity: .55; } 50% { opacity: 1; } }
@keyframes pop { 0% { transform: scale(.3) rotate(-12deg); opacity: 0; } 100% { transform: scale(1) rotate(0); opacity: 1; } }
@keyframes drop-in { from { transform: translateY(-8px); opacity: 0; } to { transform: none; opacity: 1; } }
@keyframes burst { 0% { opacity: 1; transform: rotate(var(--a)) translateY(-10px); } 100% { opacity: 0; transform: rotate(var(--a)) translateY(-70px); } }

@media (prefers-reduced-motion: reduce) {
  .stage-badge, .stage-rays, .sparkle, .name, .chip-near, .node-next.is-near::before, .xp-fill::after, .idle-bar > span, .levelup, .burst i { animation: none !important; }
  .xp-fill { transition: none; }
  .sparkle { opacity: .8; }
}
</style>
