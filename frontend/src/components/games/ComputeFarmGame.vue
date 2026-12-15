<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-5 pb-10">
      <!-- Top Bar -->
      <div class="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <div class="flex flex-wrap items-center gap-2.5">
            <router-link
              to="/games"
              class="inline-flex items-center gap-1 rounded-full border border-gray-200/80 bg-white px-3.5 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 dark:border-white/[0.1] dark:bg-[#1b202e]/90 dark:text-[#c7cedd] dark:hover:bg-white/[0.08] dark:hover:text-white"
            >
              ← {{ t('rewards.common.backToHub') }}
            </router-link>
            <h1 class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-[26px]">
              {{ t('rewards.games.farm.title') }}
            </h1>
            <span
              v-if="farm"
              class="hidden rounded-full px-2.5 py-0.5 text-[11px] font-semibold sm:inline-flex"
              :class="tierSkin.badgeClass"
            >
              {{ tierSkin.label }}
            </span>
          </div>
          <p class="mt-1.5 text-sm text-gray-500 dark:text-[#98a1b5]">
            {{ t('rewards.games.farm.subtitle') }}
          </p>
        </div>

        <div v-if="farm" class="flex flex-wrap items-center gap-2">
          <!-- Sky Mood Switcher -->
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-full border border-gray-200/80 bg-white px-3.5 py-2 text-xs font-medium text-gray-700 shadow-sm transition-colors hover:bg-gray-50 dark:border-white/[0.1] dark:bg-[#1b202e]/90 dark:text-[#d5dce8] dark:hover:bg-white/[0.08]"
            @click="cycleSkyTheme"
          >
            <span>{{ activeSky.icon }}</span>
            <span>{{ activeSky.label }}</span>
          </button>

          <!-- Compact Resource Pill -->
          <div class="flex items-center gap-3 rounded-full border border-gray-200/80 bg-white px-4 py-2 text-xs shadow-sm dark:border-white/[0.1] dark:bg-[#1b202e]/90">
            <span class="inline-flex items-center gap-1 font-semibold tabular-nums text-amber-600 dark:text-amber-300">
              <span>🍊</span>
              <span>{{ farm.wallet.farm_coins }}</span>
              <span class="font-normal opacity-80">{{ t('rewards.common.coinsUnit') }}</span>
            </span>
            <span class="text-gray-300 dark:text-white/15">|</span>
            <span class="inline-flex items-center gap-1 font-semibold tabular-nums text-sky-600 dark:text-sky-300">
              <span>💧</span>
              <span>{{ farm.wallet.water_drops }}</span>
              <span class="font-normal opacity-80">{{ t('rewards.common.dropsUnit') }}</span>
            </span>
            <span class="text-gray-300 dark:text-white/15">|</span>
            <span class="inline-flex items-center gap-1 font-semibold tabular-nums text-emerald-600 dark:text-emerald-300">
              <span>🎟️</span>
              <span>{{ farm.wallet.lottery_tickets }}</span>
              <span class="font-normal opacity-80">{{ t('rewards.common.ticketsUnit') }}</span>
            </span>
          </div>
        </div>
      </div>

      <div v-if="loading && !farm" class="h-96 animate-pulse rounded-3xl border border-gray-200/80 bg-gray-100/70 dark:border-white/[0.09] dark:bg-[#1b202e]/70" />

      <div
        v-else-if="farm && !farm.enabled"
        class="rounded-3xl border border-gray-200/80 bg-white/95 p-10 text-center dark:border-white/[0.095] dark:bg-[#1b202e]/90"
      >
        <p class="text-base font-medium text-gray-900 dark:text-white">{{ t('rewards.common.disabledTitle') }}</p>
        <p class="mt-1 text-sm text-gray-500 dark:text-[#98a1b5]">{{ t('rewards.common.disabledDesc') }}</p>
      </div>

      <div v-else-if="farm" class="grid gap-6 lg:grid-cols-12">
        <!-- Left 8 Cols: 2.5D Meadow Scene + Floating Game HUD -->
        <div class="space-y-4 lg:col-span-8">
          <div
            class="relative overflow-hidden rounded-3xl border shadow-lg transition-all duration-500"
            :class="tierSkin.outerBorderClass"
          >
            <!-- 1. Live Day/Night Sky Diorama Header -->
            <div class="relative h-32 w-full overflow-hidden transition-colors duration-700" :style="activeSky.skyStyle">
              <svg viewBox="0 0 800 150" class="h-full w-full" preserveAspectRatio="xMidYMax slice" aria-hidden="true">
                <!-- Stars for night / dusk -->
                <g v-if="activeSky.key === 'night' || activeSky.key === 'dusk'" fill="#fef9c3">
                  <circle cx="84" cy="24" r="1.6" opacity="0.85" />
                  <circle cx="192" cy="40" r="1.2" opacity="0.7" />
                  <circle cx="318" cy="18" r="1.8" opacity="0.9" />
                  <circle cx="445" cy="34" r="1.3" opacity="0.75" />
                  <circle cx="570" cy="20" r="1.6" opacity="0.85" />
                  <circle cx="678" cy="38" r="1.4" opacity="0.8" />
                  <circle cx="744" cy="22" r="1.8" opacity="0.9" />
                </g>

                <!-- Sun or Moon -->
                <g v-if="activeSky.key === 'night'">
                  <circle cx="684" cy="44" r="24" fill="#fef08a" opacity="0.16" />
                  <path d="M691 27 A17 17 0 1 0 698 58 A14 14 0 1 1 691 27 Z" fill="#fef9c3" />
                </g>
                <g v-else>
                  <circle :cx="activeSky.sunX" :cy="activeSky.sunY" r="34" :fill="activeSky.sunGlow" opacity="0.24" />
                  <circle :cx="activeSky.sunX" :cy="activeSky.sunY" r="18" :fill="activeSky.sunCore" />
                </g>

                <!-- Drifting Soft Clouds -->
                <g class="farm-cloud-slow" :fill="activeSky.cloudColor" opacity="0.78">
                  <ellipse cx="145" cy="44" rx="34" ry="12" />
                  <ellipse cx="165" cy="38" rx="22" ry="11" />
                  <ellipse cx="470" cy="52" rx="40" ry="13" />
                  <ellipse cx="496" cy="46" rx="24" ry="11" />
                </g>

                <!-- Distant Rolling Hills -->
                <path d="M0 116 Q160 72 340 108 T700 96 L800 102 L800 150 L0 150 Z" :fill="activeSky.hillFar" />
                <path d="M0 128 Q210 92 430 122 T800 114 L800 150 L0 150 Z" :fill="activeSky.hillNear" />

                <!-- Cozy Wooden Windmill (left ridge) -->
                <g transform="translate(88 54)">
                  <polygon points="10,60 18,16 30,16 38,60" fill="#92400e" opacity="0.92" />
                  <polygon points="14,16 24,4 34,16" fill="#b45309" />
                  <rect x="20" y="34" width="8" height="10" rx="2" fill="#fef08a" :opacity="activeSky.key === 'night' ? 0.95 : 0.45" />
                  <g class="farm-windmill-blades" style="transform-origin: 24px 18px;">
                    <rect x="22.5" y="-8" width="3" height="52" rx="1.5" fill="#fef3c7" />
                    <rect x="-2" y="16.5" width="52" height="3" rx="1.5" fill="#fef3c7" />
                    <circle cx="24" cy="18" r="3.5" fill="#f59e0b" />
                  </g>
                </g>

                <!-- Cute Wooden Fence -->
                <g :stroke="activeSky.fenceColor" stroke-width="2.5" opacity="0.75">
                  <line x1="0" y1="132" x2="800" y2="132" />
                  <line x1="0" y1="141" x2="800" y2="141" />
                  <line v-for="x in 16" :key="x" :x1="x * 50 - 25" y1="126" :x2="x * 50 - 25" y2="148" />
                </g>

                <!-- Patrolling Little Turtle Mascot -->
                <g class="farm-turtle-walk" transform="translate(540 110)">
                  <ellipse cx="18" cy="24" rx="14" ry="4" fill="#000" opacity="0.2" />
                  <path d="M7 20 C7 9 29 9 29 20 Z" fill="#10b981" stroke="#065f46" stroke-width="1.5" />
                  <path d="M13 13 L18 19 L23 13" fill="none" stroke="#a7f3d0" stroke-width="1.2" />
                  <circle cx="33" cy="17" r="4.5" fill="#6ee7b7" />
                  <circle cx="34.5" cy="16" r="1" fill="#064e3b" />
                  <circle cx="11" cy="22" r="2.5" fill="#34d399" />
                  <circle cx="24" cy="22" r="2.5" fill="#34d399" />
                </g>
              </svg>

              <!-- Overlay Farm Telemetry Strip -->
              <div class="absolute inset-x-4 top-3 flex flex-wrap items-center justify-between gap-2 text-[11px] font-medium">
                <span class="rounded-full bg-black/30 px-2.5 py-1 text-white backdrop-blur-md">
                  {{ t('rewards.games.farmStatusUnlocked', { count: farm.unlocked_plots }) }}
                </span>
                <span class="rounded-full bg-black/30 px-2.5 py-1 text-white backdrop-blur-md">
                  {{
                    t('rewards.games.farm.pestQuotaLabel', {
                      used: farm.daily_pest_clears_used,
                      limit: farm.daily_pest_clear_limit,
                    })
                  }}
                </span>
              </div>
            </div>

            <!-- 2. 2.5D Isometric-Feel Meadow Plot Field -->
            <div class="relative p-4 sm:p-5" :class="activeSky.meadowClass">
              <div class="grid grid-cols-2 gap-3.5 sm:grid-cols-3 md:grid-cols-4">
                <div
                  v-for="plot in farm.plots"
                  :key="plot.plot_index"
                  class="farm-plot group relative flex min-h-[160px] flex-col justify-between rounded-2xl border-2 p-3 transition-all duration-200"
                  :class="plotCardClass(plot)"
                  @click="handlePlotPrimaryClick(plot)"
                >
                  <!-- Floating Feedback Pop (+coins / water ripple) -->
                  <transition name="farm-float">
                    <div
                      v-if="plotFeedback[plot.plot_index]"
                      class="pointer-events-none absolute -top-2 right-2 z-20 rounded-full px-2.5 py-0.5 text-[11px] font-bold shadow-md"
                      :class="plotFeedback[plot.plot_index].badgeClass"
                    >
                      {{ plotFeedback[plot.plot_index].text }}
                    </div>
                  </transition>

                  <!-- Top Row: Plot Number & State Pill -->
                  <div class="flex items-center justify-between text-[11px]">
                    <span class="rounded-md bg-black/10 px-1.5 py-0.5 font-mono text-[10px] font-semibold dark:bg-white/10">
                      #{{ plot.plot_index + 1 }}
                    </span>
                    <span
                      v-if="!plot.unlocked"
                      class="rounded-full bg-gray-200/90 px-2 py-0.5 text-[10px] font-medium text-gray-600 dark:bg-white/[0.08] dark:text-[#98a1b5]"
                    >
                      {{ t('rewards.games.farm.plotLockedTag') }}
                    </span>
                    <span
                      v-else-if="plotIsReady(plot)"
                      class="animate-bounce rounded-full bg-amber-400 px-2 py-0.5 text-[10px] font-bold text-amber-950 shadow-sm"
                    >
                      ✦ {{ t('rewards.games.farm.plotReady') }}
                    </span>
                    <span
                      v-else-if="plot.pest_active"
                      class="animate-pulse rounded-full bg-rose-500 px-2 py-0.5 text-[10px] font-bold text-white shadow-sm"
                    >
                      🐞 429
                    </span>
                    <span
                      v-else-if="plot.crop_key && plot.watered"
                      class="rounded-full bg-sky-500/15 px-2 py-0.5 text-[10px] font-semibold text-sky-700 dark:bg-sky-400/20 dark:text-sky-200"
                    >
                      💧 {{ t('rewards.games.farm.plotWatered') }}
                    </span>
                  </div>

                  <!-- Center 2.5D Soil Bed & Crop Artwork -->
                  <div class="my-1.5 flex flex-col items-center justify-center">
                    <template v-if="!plot.unlocked">
                      <div class="flex h-11 w-11 items-center justify-center rounded-2xl bg-gray-200/70 text-gray-400 dark:bg-white/[0.07] dark:text-[#7f889e]">
                        <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.6">
                          <path stroke-linecap="round" stroke-linejoin="round" d="M16.5 10.5V6.75a4.5 4.5 0 10-9 0v3.75m-.75 11.25h10.5a2.25 2.25 0 002.25-2.25v-6.75a2.25 2.25 0 00-2.25-2.25H6.75a2.25 2.25 0 00-2.25 2.25v6.75a2.25 2.25 0 002.25 2.25z" />
                        </svg>
                      </div>
                      <span class="mt-1.5 text-center text-[11px] text-gray-400 dark:text-[#7f889e]">
                        {{ t('rewards.games.farm.plotLocked') }}
                      </span>
                    </template>

                    <template v-else-if="!plot.crop_key">
                      <!-- 2.5D Furrowed Empty Soil Mound -->
                      <svg viewBox="0 0 88 54" class="h-12 w-20 transition-transform duration-200 group-hover:scale-105" aria-hidden="true">
                        <path d="M10 34 L44 20 L78 34 L44 48 Z" fill="#92400e" opacity="0.82" />
                        <path d="M10 34 L44 48 L44 52 L10 38 Z" fill="#78350f" />
                        <path d="M78 34 L44 48 L44 52 L78 38 Z" fill="#451a03" opacity="0.85" />
                        <path d="M24 34 L44 26 L64 34" fill="none" stroke="#b45309" stroke-width="1.6" stroke-dasharray="4 3" />
                        <circle cx="44" cy="24" r="9" fill="#fef3c7" opacity="0.9" />
                        <path d="M44 20 V28 M40 24 H48" stroke="#b45309" stroke-width="2" stroke-linecap="round" />
                      </svg>
                      <span class="mt-1 text-center text-[11px] font-semibold text-amber-900/80 dark:text-amber-200/85">
                        {{ t('rewards.games.farm.plotEmpty') }}
                      </span>
                    </template>

                    <template v-else>
                      <!-- 2.5D Soil Bed + 4-Stage Crop SVG -->
                      <svg
                        viewBox="0 0 92 64"
                        class="h-14 w-20"
                        :class="plotIsReady(plot) ? 'farm-crop-ready' : 'farm-crop-sway'"
                        aria-hidden="true"
                      >
                        <!-- 2.5D Isometric Soil Base -->
                        <path d="M10 46 L46 33 L82 46 L46 58 Z" :fill="plot.watered ? '#5c2d0e' : '#92400e'" />
                        <path d="M10 46 L46 58 L46 62 L10 50 Z" fill="#6b300d" />
                        <path d="M82 46 L46 58 L46 62 L82 50 Z" fill="#451a03" />

                        <!-- Stage 1: Seed / Early Sprout (< 25%) -->
                        <g v-if="plotProgress(plot) < 0.25 && !plotIsTimeMature(plot)">
                          <ellipse cx="46" cy="44" rx="10" ry="4" fill="#78350f" />
                          <path d="M46 43 Q46 34 42 30" stroke="#4ade80" stroke-width="3" fill="none" stroke-linecap="round" />
                          <ellipse cx="40" cy="30" rx="5.5" ry="3" transform="rotate(-28 40 30)" fill="#86efac" />
                          <ellipse cx="51" cy="33" rx="4.5" ry="2.5" transform="rotate(24 51 33)" fill="#22c55e" />
                        </g>

                        <!-- Stage 2: Young Foliage (25% ~ 65%) -->
                        <g v-else-if="plotProgress(plot) < 0.65 && !plotIsTimeMature(plot)">
                          <path d="M46 45 L46 24" stroke="#16a34a" stroke-width="3.5" stroke-linecap="round" />
                          <ellipse cx="35" cy="33" rx="10" ry="5" transform="rotate(-24 35 33)" fill="#4ade80" />
                          <ellipse cx="57" cy="31" rx="10" ry="5" transform="rotate(24 57 31)" fill="#22c55e" />
                          <ellipse cx="46" cy="22" rx="6" ry="4" fill="#86efac" />
                        </g>

                        <!-- Stage 3: Budding / Flowering (65% ~ 99%) -->
                        <g v-else-if="!plotIsTimeMature(plot)">
                          <path d="M46 46 L46 18" stroke="#15803d" stroke-width="3.8" stroke-linecap="round" />
                          <ellipse cx="33" cy="35" rx="11" ry="5.5" transform="rotate(-25 33 35)" fill="#22c55e" />
                          <ellipse cx="59" cy="33" rx="11" ry="5.5" transform="rotate(25 59 33)" fill="#16a34a" />
                          <circle cx="46" cy="18" r="8" :fill="cropAccent(plot.crop_key)" opacity="0.92" />
                          <circle cx="44" cy="16" r="2.5" fill="#fff" opacity="0.7" />
                        </g>

                        <!-- Stage 4: Mature Luminous Harvest (Species-specific!) -->
                        <g v-else>
                          <circle cx="46" cy="24" r="20" :fill="cropAccent(plot.crop_key)" opacity="0.24" />
                          <path d="M46 46 L46 22" stroke="#15803d" stroke-width="4" stroke-linecap="round" />
                          <ellipse cx="30" cy="39" rx="11" ry="5" transform="rotate(-18 30 39)" fill="#22c55e" />
                          <ellipse cx="62" cy="39" rx="11" ry="5" transform="rotate(18 62 39)" fill="#16a34a" />

                          <!-- Opus Golden Melon -->
                          <template v-if="plot.crop_key.includes('opus')">
                            <ellipse cx="46" cy="28" rx="15" ry="12" fill="#f59e0b" stroke="#fef08a" stroke-width="1.6" />
                            <ellipse cx="46" cy="28" rx="8" ry="12" fill="#fbbf24" />
                            <path d="M46 16 Q49 10 54 12" stroke="#15803d" stroke-width="2.5" fill="none" stroke-linecap="round" />
                          </template>
                          <!-- Sonnet Berry Cluster -->
                          <template v-else-if="plot.crop_key.includes('sonnet')">
                            <circle cx="37" cy="29" r="7.5" fill="#38bdf8" stroke="#e0f2fe" stroke-width="1.2" />
                            <circle cx="55" cy="29" r="7.5" fill="#0284c7" stroke="#bae6fd" stroke-width="1.2" />
                            <circle cx="46" cy="20" r="8.5" fill="#0ea5e9" stroke="#fef08a" stroke-width="1.5" />
                          </template>
                          <!-- Cache Koi Lotus -->
                          <template v-else-if="plot.crop_key.includes('lotus') || plot.crop_key.includes('cache')">
                            <ellipse cx="36" cy="27" rx="8" ry="11" transform="rotate(-28 36 27)" fill="#f472b6" />
                            <ellipse cx="56" cy="27" rx="8" ry="11" transform="rotate(28 56 27)" fill="#ec4899" />
                            <ellipse cx="46" cy="23" rx="8" ry="13" fill="#fbcfe8" stroke="#fef08a" stroke-width="1.4" />
                            <circle cx="46" cy="24" r="3.5" fill="#fde047" />
                          </template>
                          <!-- Flash Emerald Sprout Fruit -->
                          <template v-else>
                            <circle cx="38" cy="28" r="7" fill="#4ade80" />
                            <circle cx="54" cy="28" r="7" fill="#22c55e" />
                            <circle cx="46" cy="21" r="8.5" fill="#10b981" stroke="#fef08a" stroke-width="1.6" />
                          </template>

                          <!-- Harvest Sparkles -->
                          <path d="M24 14 L25.5 18 L29.5 19.5 L25.5 21 L24 25 L22.5 21 L18.5 19.5 L22.5 18 Z" fill="#fef08a" />
                          <path d="M68 12 L69 15 L72 16 L69 17 L68 20 L67 17 L64 16 L67 15 Z" fill="#ffffff" />
                        </g>

                        <!-- Water Splash Ring when watered -->
                        <ellipse v-if="plot.watered && !plotIsTimeMature(plot)" cx="46" cy="46" rx="22" ry="6" fill="none" stroke="#38bdf8" stroke-width="1.4" stroke-dasharray="4 4" opacity="0.7" />
                      </svg>
                      <span class="text-xs font-semibold text-gray-900 dark:text-white">{{ cropName(plot.crop_key) }}</span>
                    </template>
                  </div>

                  <!-- Bottom Row: Timer + Quick Water / Pest Buttons -->
                  <div v-if="plot.unlocked && plot.crop_key" class="space-y-1.5">
                    <div v-if="!plotIsTimeMature(plot)" class="space-y-1">
                      <div class="h-1.5 overflow-hidden rounded-full bg-black/10 dark:bg-white/10">
                        <div
                          class="h-full rounded-full bg-gradient-to-r from-emerald-500 to-lime-400 transition-all"
                          :style="{ width: `${Math.round(plotProgress(plot) * 100)}%` }"
                        />
                      </div>
                      <div class="flex items-center justify-between font-mono text-[10px] text-gray-600 dark:text-dark-300">
                        <span>{{ formatCountdown(plot.mature_at) }}</span>
                        <span>{{ Math.round(plotProgress(plot) * 100) }}%</span>
                      </div>
                    </div>
                    <div
                      v-else-if="plot.pest_active"
                      data-test="farm-plot-mature-pest-hint"
                      class="rounded-lg bg-rose-500/15 px-2 py-1 text-center text-[10px] font-semibold text-rose-700 dark:bg-rose-500/20 dark:text-rose-200"
                    >
                      {{ t('rewards.games.farm.plotMatureNeedsPestClear') }}
                    </div>

                    <div class="flex flex-wrap gap-1">
                      <button
                        v-if="!plotIsTimeMature(plot) && !plot.watered"
                        type="button"
                        data-test="farm-plot-water-btn"
                        class="w-full rounded-lg bg-sky-600 px-2 py-1 text-[10px] font-semibold text-white shadow-sm transition-colors hover:bg-sky-700 disabled:opacity-45"
                        :disabled="busy"
                        @click.stop="handleWater(plot.plot_index)"
                      >
                        💧 {{ t('rewards.games.farm.plotWaterBtn', { percent: farm.water_speedup_percent }) }}
                      </button>
                      <button
                        v-if="plot.pest_active"
                        type="button"
                        data-test="farm-plot-pest-btn"
                        class="w-full rounded-lg bg-rose-600 px-2 py-1 text-[10px] font-semibold text-white shadow-sm transition-colors hover:bg-rose-700 disabled:opacity-45"
                        :disabled="busy"
                        @click.stop="handleClearPest(plot.plot_index)"
                      >
                        🐞
                        {{
                          farm.daily_pest_clears_used < farm.daily_pest_clear_limit
                            ? t('rewards.games.farm.plotPestBtn', { coins: farm.pest_clear_coins })
                            : t('rewards.games.farm.plotPestBtnNoReward')
                        }}
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <!-- 3. Bottom Game HUD Dock (Seeds + One-Tap Batch Actions) -->
            <div class="border-t border-black/10 bg-white/95 p-4 backdrop-blur-md dark:border-white/[0.09] dark:bg-[#1b202e]/95">
              <div
                v-if="farmNotice"
                data-test="farm-inline-notice"
                role="status"
                class="mb-3 flex items-center justify-between gap-2 rounded-xl border px-3 py-2 text-xs font-medium"
                :class="
                  farmNotice.tone === 'error'
                    ? 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-400/25 dark:bg-rose-500/15 dark:text-rose-200'
                    : farmNotice.tone === 'warning'
                      ? 'border-amber-200 bg-amber-50 text-amber-800 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-200'
                      : 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-200'
                "
              >
                <span>{{ farmNotice.message }}</span>
                <button
                  type="button"
                  class="shrink-0 rounded-md px-1.5 py-0.5 text-[11px] opacity-70 transition-opacity hover:opacity-100"
                  @click="clearFarmNotice"
                >
                  ✕
                </button>
              </div>
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-xs font-semibold text-gray-700 dark:text-[#d5dce8]">
                  🌱 {{ t('rewards.games.farm.seedBarTitle') }}
                </span>
                <div class="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    class="rounded-full bg-gradient-to-r from-emerald-600 to-teal-600 px-4 py-1.5 text-xs font-semibold text-white shadow-sm transition-all hover:brightness-110 disabled:cursor-not-allowed disabled:opacity-45"
                    :disabled="readyPlotIndexes.length === 0 || busy"
                    @click="handleHarvest()"
                  >
                    🧺 {{ t('rewards.games.farm.harvestAll', { count: readyPlotIndexes.length }) }}
                  </button>
                  <button
                    type="button"
                    data-test="farm-plant-all-btn"
                    class="rounded-full border border-violet-300 bg-violet-50 px-4 py-1.5 text-xs font-semibold text-violet-700 transition-colors hover:bg-violet-100 disabled:cursor-not-allowed disabled:opacity-45 dark:border-violet-400/30 dark:bg-violet-500/15 dark:text-violet-200 dark:hover:bg-violet-500/25"
                    :disabled="emptyUnlockedPlotIndexes.length === 0 || !selectedCropKey || busy"
                    @click="handlePlantAllEmpty"
                  >
                    🌾
                    {{
                      plantableEmptyPlotIndexes.length > 0 && plantableEmptyPlotIndexes.length < emptyUnlockedPlotIndexes.length
                        ? t('rewards.games.farm.plantPartialEmpty', {
                            available: plantableEmptyPlotIndexes.length,
                            total: emptyUnlockedPlotIndexes.length,
                          })
                        : t('rewards.games.farm.plantAllEmpty', { count: emptyUnlockedPlotIndexes.length })
                    }}
                  </button>
                </div>
              </div>

              <div class="mt-3 grid grid-cols-2 gap-2.5 sm:grid-cols-4">
                <button
                  v-for="crop in enabledCrops"
                  :key="crop.key"
                  type="button"
                  class="flex flex-col rounded-2xl border p-3 text-left transition-all"
                  :class="
                    selectedCropKey === crop.key
                      ? 'border-violet-500 bg-violet-50/80 shadow-sm ring-1 ring-violet-400/40 dark:border-violet-400/60 dark:bg-violet-500/15'
                      : 'border-gray-200 bg-gray-50/70 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[#131723]/75 dark:hover:border-white/[0.18]'
                  "
                  @click="selectedCropKey = crop.key"
                >
                  <div class="flex items-center justify-between gap-1">
                    <span class="truncate text-xs font-semibold text-gray-900 dark:text-white">{{ crop.name }}</span>
                    <span class="h-2.5 w-2.5 shrink-0 rounded-full shadow-sm" :style="{ backgroundColor: cropAccent(crop.key) }" />
                  </div>
                  <div class="mt-1 text-[11px] text-gray-500 dark:text-[#98a1b5]">
                    {{ t('rewards.games.farm.growDuration', { hours: formatHours(crop.grow_minutes) }) }} ·
                    {{ t('rewards.games.farm.harvestYield', { coins: crop.harvest_coins }) }}
                  </div>
                  <div class="mt-1.5 text-[11px] font-semibold" :class="crop.rare_only ? 'text-fuchsia-600 dark:text-fuchsia-300' : 'text-amber-600 dark:text-amber-300'">
                    {{
                      crop.rare_only
                        ? t('rewards.games.farm.rareSeedStock', { count: farm.wallet.seed_inventory[crop.key] || 0 })
                        : t('rewards.games.farm.seedCostLabel', { cost: crop.seed_cost })
                    }}
                  </div>
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- Right 4 Cols: Cozy Farm Exchange Stand -->
        <aside class="space-y-4 lg:col-span-4">
          <div class="overflow-hidden rounded-3xl border border-amber-200/80 bg-white/95 shadow-sm dark:border-white/[0.095] dark:bg-[#1b202e]/90 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]">
            <div class="border-b border-amber-200/60 bg-gradient-to-r from-amber-50 via-orange-50/60 to-emerald-50/60 px-5 py-4 dark:border-white/[0.08] dark:from-amber-500/15 dark:via-[#1e2435] dark:to-emerald-500/10">
              <h2 class="flex items-center gap-2 text-base font-semibold text-gray-900 dark:text-white">
                <span>🏡</span>
                <span>{{ t('rewards.games.farm.exchangeTitle') }}</span>
              </h2>
              <p class="mt-1 text-xs text-gray-500 dark:text-[#98a1b5]">
                {{ t('rewards.games.farm.exchangeDesc') }}
              </p>
            </div>

            <div class="space-y-3 p-4">
              <div
                v-for="item in enabledExchangeItems"
                :key="item.id"
                class="rounded-2xl border border-gray-200/80 bg-gray-50/75 p-3.5 transition-colors hover:border-amber-300/70 dark:border-white/[0.08] dark:bg-[#131723]/75 dark:hover:border-white/[0.16]"
              >
                <div class="flex items-start justify-between gap-2">
                  <div>
                    <div class="text-sm font-semibold text-gray-900 dark:text-white">{{ item.name }}</div>
                    <div class="mt-0.5 text-[11px] text-gray-500 dark:text-[#98a1b5]">
                      {{
                        t('rewards.games.farm.weeklyRemaining', {
                          left: item.remaining_this_week,
                          limit: item.weekly_limit,
                        })
                      }}
                    </div>
                  </div>
                  <span
                    class="rounded-full px-2.5 py-0.5 text-[11px] font-semibold"
                    :class="
                      item.target_type === 'bonus_credit'
                        ? 'bg-emerald-100 text-emerald-700 dark:border dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-200'
                        : item.target_type === 'lottery_ticket'
                          ? 'bg-violet-100 text-violet-700 dark:border dark:border-violet-400/25 dark:bg-violet-500/15 dark:text-violet-200'
                          : 'bg-sky-100 text-sky-700 dark:border dark:border-sky-400/25 dark:bg-sky-500/15 dark:text-sky-200'
                    "
                  >
                    {{
                      item.target_type === 'bonus_credit'
                        ? `$${item.reward_amount.toFixed(2)}`
                        : `×${item.reward_amount}`
                    }}
                  </span>
                </div>

                <button
                  type="button"
                  class="mt-3 w-full rounded-full bg-gray-900 px-3 py-2 text-xs font-semibold text-white transition-colors hover:bg-gray-800 disabled:cursor-not-allowed disabled:opacity-45 dark:bg-white dark:text-[#11141d] dark:hover:bg-[#edeff5]"
                  :disabled="busy || item.remaining_this_week <= 0 || farm.wallet.farm_coins < item.cost_coins || !farm.eligible"
                  @click="startExchange(item.id, item.target_type)"
                >
                  {{ t('rewards.games.farm.exchangeBtn', { cost: item.cost_coins }) }}
                </button>
              </div>
            </div>
          </div>
        </aside>
      </div>

      <RewardCaptchaModal
        :open="exchangeCaptchaOpen"
        action="farm_exchange"
        :captcha-required="captchaRequired"
        @close="exchangeCaptchaOpen = false"
        @confirmed="confirmExchangeWithProof"
      />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import RewardCaptchaModal from '@/components/rewards/RewardCaptchaModal.vue'
import { useGamesHubCache } from '@/composables/useGamesHubCache'
import { useAppStore } from '@/stores'
import { rewardsAPI } from '@/api/rewards'
import type { CaptchaSubmission, FarmExchangeTargetType, FarmOverview, FarmPlot } from '@/types/rewards'

const { t, locale } = useI18n()
const appStore = useAppStore()
const {
  farm: cachedFarm,
  captchaRequired: cachedCaptchaRequired,
  ensureFarmData,
  ensureRewardsCaptchaRequired,
  setCachedFarmData,
} = useGamesHubCache()

const loading = ref(false)
const busy = ref(false)
const farm = ref<FarmOverview | null>(cachedFarm.value)
const captchaRequired = ref(cachedCaptchaRequired.value ?? true)
const selectedCropKey = ref('')
const nowMs = ref(Date.now())
const serverOffsetMs = ref(
  cachedFarm.value?.server_time ? new Date(cachedFarm.value.server_time).getTime() - Date.now() : 0,
)

const exchangeCaptchaOpen = ref(false)
const pendingExchangeItemId = ref('')

type SkyKey = 'morning' | 'day' | 'dusk' | 'night'
type FarmNoticeTone = 'success' | 'warning' | 'error'
const manualSky = ref<SkyKey | null>(null)
const plotFeedback = ref<Record<number, { text: string; badgeClass: string }>>({})
const farmNotice = ref<{ tone: FarmNoticeTone; message: string } | null>(null)

let tickTimer: number | null = null
let noticeTimer: number | null = null

function clearFarmNotice() {
  if (noticeTimer !== null) {
    window.clearTimeout(noticeTimer)
    noticeTimer = null
  }
  farmNotice.value = null
}

function showFarmNotice(tone: FarmNoticeTone, message: string, durationMs = 4500) {
  if (noticeTimer !== null) {
    window.clearTimeout(noticeTimer)
    noticeTimer = null
  }
  farmNotice.value = { tone, message }
  if (durationMs > 0) {
    noticeTimer = window.setTimeout(() => {
      farmNotice.value = null
      noticeTimer = null
    }, durationMs)
  }
}

function formatFarmError(err: any): string {
  const code = String(err?.code || err?.reason || err?.response?.data?.reason || err?.response?.data?.code || '').toUpperCase()
  const rawMessage = String(err?.message || err?.response?.data?.message || '')
  const lowerMessage = rawMessage.toLowerCase()
  if (code === 'INSUFFICIENT_COINS' || lowerMessage.includes('not enough farm coins')) {
    return t('rewards.games.farm.insufficientCoins')
  }
  if (code === 'INSUFFICIENT_SEEDS' || lowerMessage.includes('not enough rare seeds')) {
    return t('rewards.games.farm.insufficientRareSeeds')
  }
  if (code === 'INSUFFICIENT_WATER_DROPS' || lowerMessage.includes('no acceleration water drops')) {
    return t('rewards.games.farm.insufficientDrops')
  }
  if (code === 'CANNOT_WATER_PLOT' || lowerMessage.includes('unwatered growing crop')) {
    return t('rewards.games.farm.cannotWaterPlot')
  }
  if (code === 'PLOT_OCCUPIED' || lowerMessage.includes('already contains a crop')) {
    return t('rewards.games.farm.plotOccupied')
  }
  if (code === 'PLOT_NOT_READY' || lowerMessage.includes('not ready or has an active pest')) {
    return t('rewards.games.farm.plotNotReady')
  }
  if (code === 'NO_ACTIVE_PEST' || lowerMessage.includes('no active pest')) {
    return t('rewards.games.farm.noActivePest')
  }
  if (code === 'FARM_PEST_DAILY_LIMIT' || lowerMessage.includes('daily pest clear limit')) {
    return t('rewards.games.farm.pestDailyLimit')
  }
  if (code === 'FARM_WEEKLY_LIMIT' || lowerMessage.includes('weekly exchange limit')) {
    return t('rewards.games.farm.weeklyExchangeLimit')
  }
  if (code === 'REWARD_INELIGIBLE') {
    return t('rewards.center.eligibilityBlockedTitle')
  }
  return rawMessage || t('common.unknownError')
}

const isZh = computed(() => String(locale.value || '').toLowerCase().startsWith('zh'))

const defaultSkyKey = computed<SkyKey>(() => {
  const hour = new Date(nowMs.value).getHours()
  if (hour >= 5 && hour < 10) return 'morning'
  if (hour >= 10 && hour < 17) return 'day'
  if (hour >= 17 && hour < 20) return 'dusk'
  return 'night'
})

const SKY_PRESETS = computed<Record<SkyKey, {
  key: SkyKey
  icon: string
  label: string
  skyStyle: Record<string, string>
  sunX: number
  sunY: number
  sunCore: string
  sunGlow: string
  cloudColor: string
  hillFar: string
  hillNear: string
  fenceColor: string
  meadowClass: string
}>>(() => ({
  morning: {
    key: 'morning',
    icon: '🌅',
    label: isZh.value ? '清晨暖阳' : 'Dawn',
    skyStyle: { background: 'linear-gradient(180deg, #38bdf8 0%, #bae6fd 52%, #fef3c7 100%)' },
    sunX: 640,
    sunY: 56,
    sunCore: '#fde047',
    sunGlow: '#fef08a',
    cloudColor: '#ffffff',
    hillFar: '#86efac',
    hillNear: '#4ade80',
    fenceColor: '#b45309',
    meadowClass: 'bg-gradient-to-b from-emerald-100/90 via-lime-50/80 to-amber-50/70 dark:from-emerald-950/45 dark:via-[#1b2131] dark:to-[#141824]',
  },
  day: {
    key: 'day',
    icon: '☀️',
    label: isZh.value ? '午后晴空' : 'Daylight',
    skyStyle: { background: 'linear-gradient(180deg, #0284c7 0%, #7dd3fc 62%, #e0f2fe 100%)' },
    sunX: 665,
    sunY: 36,
    sunCore: '#fef08a',
    sunGlow: '#ffffff',
    cloudColor: '#ffffff',
    hillFar: '#4ade80',
    hillNear: '#22c55e',
    fenceColor: '#92400e',
    meadowClass: 'bg-gradient-to-b from-emerald-100/80 via-green-50/70 to-amber-50/60 dark:from-emerald-950/40 dark:via-[#1b2131] dark:to-[#141824]',
  },
  dusk: {
    key: 'dusk',
    icon: '🌇',
    label: isZh.value ? '黄昏晚霞' : 'Sunset',
    skyStyle: { background: 'linear-gradient(180deg, #312e81 0%, #db2777 48%, #fb923c 100%)' },
    sunX: 635,
    sunY: 72,
    sunCore: '#fed7aa',
    sunGlow: '#fb923c',
    cloudColor: '#fde68a',
    hillFar: '#6d28d9',
    hillNear: '#15803d',
    fenceColor: '#78350f',
    meadowClass: 'bg-gradient-to-b from-amber-100/70 via-orange-50/50 to-emerald-50/50 dark:from-indigo-950/50 dark:via-[#1b2131] dark:to-[#141824]',
  },
  night: {
    key: 'night',
    icon: '🌙',
    label: isZh.value ? '深夜星月' : 'Starlight',
    skyStyle: { background: 'linear-gradient(180deg, #0b1024 0%, #1e1b4b 58%, #312e81 100%)' },
    sunX: 684,
    sunY: 44,
    sunCore: '#fef9c3',
    sunGlow: '#fef08a',
    cloudColor: '#818cf8',
    hillFar: '#1e3a5f',
    hillNear: '#064e3b',
    fenceColor: '#64748b',
    meadowClass: 'bg-gradient-to-b from-[#1a2033]/95 via-emerald-950/35 to-[#141824] text-slate-100',
  },
}))

const activeSky = computed(() => SKY_PRESETS.value[manualSky.value || defaultSkyKey.value])

function cycleSkyTheme() {
  const order: SkyKey[] = ['morning', 'day', 'dusk', 'night']
  const cur = manualSky.value || defaultSkyKey.value
  const next = order[(order.indexOf(cur) + 1) % order.length]
  manualSky.value = next
}

const tierSkin = computed(() => {
  const plots = farm.value?.unlocked_plots || 4
  if (plots >= 12) {
    return {
      label: isZh.value ? '星穹王者庄园' : 'Starlight Estate',
      badgeClass: 'bg-gradient-to-r from-amber-400 to-fuchsia-500 text-white shadow-sm',
      outerBorderClass: 'border-amber-400/70 dark:border-amber-500/60',
    }
  }
  if (plots >= 8) {
    return {
      label: isZh.value ? '玻璃花房庄园' : 'Crystal Conservatory',
      badgeClass: 'bg-sky-100 text-sky-700 dark:bg-sky-900/40 dark:text-sky-300',
      outerBorderClass: 'border-sky-300/80 dark:border-sky-700/60',
    }
  }
  if (plots >= 6) {
    return {
      label: isZh.value ? '鎏金石板农庄' : 'Gilded Meadow',
      badgeClass: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300',
      outerBorderClass: 'border-amber-300/80 dark:border-amber-800/60',
    }
  }
  return {
    label: isZh.value ? '原木治愈田园' : 'Cozy Timber Farm',
    badgeClass: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300',
    outerBorderClass: 'border-emerald-200/80 dark:border-emerald-900/50',
  }
})

function triggerPlotFeedback(indexes: number[], text: string, badgeClass: string) {
  const next = { ...plotFeedback.value }
  for (const idx of indexes) {
    next[idx] = { text, badgeClass }
  }
  plotFeedback.value = next
  window.setTimeout(() => {
    const cleaned = { ...plotFeedback.value }
    for (const idx of indexes) {
      if (cleaned[idx]?.text === text) delete cleaned[idx]
    }
    plotFeedback.value = cleaned
  }, 1500)
}

const enabledCrops = computed(() => (farm.value?.crops || []).filter((c) => c.enabled))
const enabledExchangeItems = computed(() => (farm.value?.exchange_items || []).filter((i) => i.enabled))

const effectiveNow = computed(() => nowMs.value + serverOffsetMs.value)

function plotIsTimeMature(plot: FarmPlot): boolean {
  if (!plot.crop_key) return false
  if (plot.ready) return true
  if (!plot.mature_at) return false
  return new Date(plot.mature_at).getTime() <= effectiveNow.value
}

function plotIsReady(plot: FarmPlot): boolean {
  if (!plot.crop_key || plot.pest_active) return false
  return plotIsTimeMature(plot)
}

function plotProgress(plot: FarmPlot): number {
  if (!plot.planted_at || !plot.mature_at) return 0
  const start = new Date(plot.planted_at).getTime()
  const end = new Date(plot.mature_at).getTime()
  if (end <= start) return 1
  return Math.max(0, Math.min(1, (effectiveNow.value - start) / (end - start)))
}

const readyPlotIndexes = computed(() =>
  (farm.value?.plots || []).filter((p) => plotIsReady(p)).map((p) => p.plot_index),
)

const emptyUnlockedPlotIndexes = computed(() =>
  (farm.value?.plots || []).filter((p) => p.unlocked && !p.crop_key).map((p) => p.plot_index),
)

const selectedCrop = computed(() =>
  farm.value?.crops.find((c) => c.key === selectedCropKey.value) || null,
)

const maxAffordablePlots = computed(() => {
  if (!farm.value || !selectedCrop.value) return 0
  if (selectedCrop.value.rare_only) {
    return Math.max(0, farm.value.wallet.seed_inventory[selectedCrop.value.key] || 0)
  }
  if (selectedCrop.value.seed_cost <= 0) {
    return emptyUnlockedPlotIndexes.value.length
  }
  return Math.floor(farm.value.wallet.farm_coins / selectedCrop.value.seed_cost)
})

const plantableEmptyPlotIndexes = computed(() =>
  emptyUnlockedPlotIndexes.value.slice(0, maxAffordablePlots.value),
)

function cropName(key: string): string {
  return farm.value?.crops.find((c) => c.key === key)?.name || key
}

function cropAccent(key: string): string {
  if (key.includes('flash')) return '#22c55e'
  if (key.includes('sonnet')) return '#0ea5e9'
  if (key.includes('opus')) return '#f59e0b'
  if (key.includes('lotus') || key.includes('cache')) return '#ec4899'
  return '#10b981'
}

function formatHours(minutes: number): string {
  const h = minutes / 60
  return Number.isInteger(h) ? String(h) : h.toFixed(1)
}

function formatCountdown(matureAt?: string | null): string {
  if (!matureAt) return '--:--'
  const diffSec = Math.max(0, Math.floor((new Date(matureAt).getTime() - effectiveNow.value) / 1000))
  const h = Math.floor(diffSec / 3600)
  const m = Math.floor((diffSec % 3600) / 60)
  const s = diffSec % 60
  if (h > 0) return `${h}h ${String(m).padStart(2, '0')}m`
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

function plotCardClass(plot: FarmPlot): string {
  const isNight = activeSky.value.key === 'night'
  if (!plot.unlocked) {
    return isNight
      ? 'cursor-not-allowed border-dashed border-white/[0.12] bg-[#161b29]/65 text-[#7f889e]'
      : 'cursor-not-allowed border-dashed border-gray-300/80 bg-white/45 text-gray-500 dark:border-white/[0.1] dark:bg-[#161b29]/60'
  }
  if (plotIsReady(plot)) {
    return 'cursor-pointer border-amber-400 bg-gradient-to-b from-amber-50/95 to-yellow-100/85 shadow-[0_6px_0_0_rgba(217,119,6,0.35)] hover:-translate-y-0.5 dark:border-amber-400/70 dark:from-amber-950/55 dark:to-[#1e2435]'
  }
  if (!plot.crop_key) {
    return isNight
      ? 'cursor-pointer border-amber-700/50 bg-[#231d21]/75 shadow-[0_5px_0_0_rgba(69,26,3,0.45)] hover:-translate-y-0.5 hover:border-amber-400'
      : 'cursor-pointer border-amber-700/30 bg-amber-50/85 shadow-[0_5px_0_0_rgba(146,64,14,0.2)] hover:-translate-y-0.5 hover:border-violet-400 dark:border-amber-600/40 dark:bg-[#231f27]/70'
  }
  return isNight
    ? 'border-emerald-600/55 bg-[#1b2232]/90 shadow-[0_5px_0_0_rgba(6,78,59,0.45)]'
    : 'border-emerald-300/80 bg-white/90 shadow-[0_5px_0_0_rgba(16,185,129,0.2)] dark:border-emerald-500/40 dark:bg-[#1b2232]/90'
}

function applyFarmSnapshot(fm: FarmOverview) {
  farm.value = fm
  if (fm.server_time) {
    serverOffsetMs.value = new Date(fm.server_time).getTime() - Date.now()
  }
  if (!selectedCropKey.value && enabledCrops.value.length > 0) {
    const regular = enabledCrops.value.find((c) => !c.rare_only) || enabledCrops.value[0]
    selectedCropKey.value = regular.key
  }
}

if (farm.value) {
  applyFarmSnapshot(farm.value)
}

async function loadFarm() {
  const hadWarmCache = Boolean(farm.value)
  if (!hadWarmCache) {
    loading.value = true
  }
  void ensureRewardsCaptchaRequired().then((req) => {
    if (req !== null) captchaRequired.value = req
  })
  try {
    const fm = await ensureFarmData({ force: !hadWarmCache, silent: hadWarmCache })
    if (fm) {
      applyFarmSnapshot(fm)
    }
  } catch (err: any) {
    if (!hadWarmCache) {
      appStore.showError(formatFarmError(err))
    }
  } finally {
    loading.value = false
  }
}

function handlePlotPrimaryClick(plot: FarmPlot) {
  if (!plot.unlocked || busy.value) return
  if (plotIsReady(plot)) {
    void handleHarvest([plot.plot_index])
  } else if (!plot.crop_key && selectedCropKey.value) {
    void handlePlant([plot.plot_index])
  }
}

async function handlePlantAllEmpty() {
  if (!farm.value || emptyUnlockedPlotIndexes.value.length === 0 || !selectedCropKey.value) return
  const crop = selectedCrop.value
  if (!crop) return
  const totalEmpty = emptyUnlockedPlotIndexes.value.length
  const targets = plantableEmptyPlotIndexes.value
  if (targets.length === 0) {
    showFarmNotice(
      'warning',
      crop.rare_only ? t('rewards.games.farm.insufficientRareSeeds') : t('rewards.games.farm.insufficientCoins'),
    )
    return
  }
  await handlePlant(targets, { requestedTotal: totalEmpty })
}

async function handlePlant(indexes: number[], options?: { requestedTotal?: number }) {
  if (!farm.value || indexes.length === 0 || !selectedCropKey.value) return
  const crop = farm.value.crops.find((c) => c.key === selectedCropKey.value)
  if (!crop) return
  const affordable = crop.rare_only
    ? Math.max(0, farm.value.wallet.seed_inventory[crop.key] || 0)
    : crop.seed_cost > 0
      ? Math.floor(farm.value.wallet.farm_coins / crop.seed_cost)
      : indexes.length
  const targetIndexes = indexes.slice(0, affordable)
  if (targetIndexes.length === 0) {
    showFarmNotice(
      'warning',
      crop.rare_only ? t('rewards.games.farm.insufficientRareSeeds') : t('rewards.games.farm.insufficientCoins'),
    )
    return
  }

  const requestedTotal = options?.requestedTotal ?? indexes.length
  busy.value = true
  try {
    const res = await rewardsAPI.plantFarm(targetIndexes, selectedCropKey.value)
    farm.value.plots = res.plots
    farm.value.wallet = res.wallet
    setCachedFarmData(farm.value)
    triggerPlotFeedback(targetIndexes, '🌱 +1', 'bg-emerald-500 text-white')
    if (res.planted_count < requestedTotal) {
      showFarmNotice(
        'warning',
        t(
          crop.rare_only
            ? 'rewards.games.farm.plantPartialSeedsSuccess'
            : 'rewards.games.farm.plantPartialCoinsSuccess',
          { planted: res.planted_count, total: requestedTotal },
        ),
      )
    } else {
      showFarmNotice('success', t('rewards.games.farm.plantSuccess', { count: res.planted_count }))
    }
  } catch (err: any) {
    showFarmNotice('error', formatFarmError(err))
  } finally {
    busy.value = false
  }
}

async function handleWater(plotIndex: number) {
  if (!farm.value) return
  if (farm.value.wallet.water_drops <= 0) {
    showFarmNotice('warning', t('rewards.games.farm.insufficientDrops'))
    return
  }
  busy.value = true
  try {
    const res = await rewardsAPI.waterFarm(plotIndex)
    farm.value.plots = farm.value.plots.map((p) => (p.plot_index === plotIndex ? res.plot : p))
    farm.value.wallet = res.wallet
    setCachedFarmData(farm.value)
    triggerPlotFeedback([plotIndex], `💧 -${farm.value.water_speedup_percent}%`, 'bg-sky-500 text-white')
    showFarmNotice('success', t('rewards.games.farm.waterSuccess'))
  } catch (err: any) {
    showFarmNotice('error', formatFarmError(err))
  } finally {
    busy.value = false
  }
}

async function handleHarvest(indexes?: number[]) {
  if (!farm.value) return
  const targetIndexes = indexes && indexes.length > 0 ? indexes : readyPlotIndexes.value
  busy.value = true
  try {
    const res = await rewardsAPI.harvestFarm(indexes)
    farm.value.plots = res.plots
    farm.value.wallet = res.wallet
    setCachedFarmData(farm.value)
    if (res.coins_gained > 0 && targetIndexes.length > 0) {
      const perPlot = Math.max(1, Math.round(res.coins_gained / targetIndexes.length))
      triggerPlotFeedback(targetIndexes, `+${perPlot} 🍊`, 'bg-amber-400 text-amber-950')
    }
    if (res.card_drops && res.card_drops.length > 0) {
      appStore.showSuccess(t('rewards.cards.droppedHint', { count: res.card_drops.length }))
    }
    if (res.tickets_gained > 0) {
      showFarmNotice(
        'success',
        t('rewards.games.farm.harvestSuccessWithTickets', {
          count: res.harvested_count,
          coins: res.coins_gained,
          tickets: res.tickets_gained,
        }),
      )
    } else {
      showFarmNotice(
        'success',
        t('rewards.games.farm.harvestSuccess', {
          count: res.harvested_count,
          coins: res.coins_gained,
        }),
      )
    }
  } catch (err: any) {
    showFarmNotice('error', formatFarmError(err))
  } finally {
    busy.value = false
  }
}

async function handleClearPest(plotIndex: number) {
  if (!farm.value) return
  busy.value = true
  try {
    const res = await rewardsAPI.clearFarmPest(plotIndex)
    farm.value.plots = farm.value.plots.map((p) => (p.plot_index === plotIndex ? res.plot : p))
    farm.value.wallet = res.wallet
    farm.value.daily_pest_clears_used = res.daily_pest_clears_used
    setCachedFarmData(farm.value)
    if (res.coins_gained > 0) {
      triggerPlotFeedback([plotIndex], `+${res.coins_gained} 🍊`, 'bg-rose-500 text-white')
      showFarmNotice('success', t('rewards.games.farm.pestSuccess', { coins: res.coins_gained }))
    } else {
      triggerPlotFeedback([plotIndex], '✓', 'bg-emerald-500 text-white')
      showFarmNotice('success', t('rewards.games.farm.pestSuccessNoReward'))
    }
  } catch (err: any) {
    showFarmNotice('error', formatFarmError(err))
  } finally {
    busy.value = false
  }
}

async function startExchange(itemId: string, targetType: FarmExchangeTargetType) {
  pendingExchangeItemId.value = itemId
  if (targetType === 'bonus_credit') {
    exchangeCaptchaOpen.value = true
    return
  }
  if (targetType === 'lottery_ticket') {
    busy.value = true
    try {
      const ch = await rewardsAPI.createChallenge('farm_exchange')
      if (ch.min_delay_ms > 0) {
        await new Promise((resolve) => setTimeout(resolve, ch.min_delay_ms + 60))
      }
      await confirmExchangeWithProof({ challenge_id: ch.challenge_id })
    } catch (err: any) {
      appStore.showError(formatFarmError(err))
      busy.value = false
    }
    return
  }
  await confirmExchangeWithProof({})
}

async function confirmExchangeWithProof(proof: CaptchaSubmission) {
  exchangeCaptchaOpen.value = false
  if (!pendingExchangeItemId.value || !farm.value) return
  busy.value = true
  try {
    const res = await rewardsAPI.exchangeFarm(pendingExchangeItemId.value, proof)
    farm.value.wallet = res.wallet
    farm.value.exchange_items = farm.value.exchange_items.map((it) =>
      it.id === res.item_id
        ? { ...it, used_this_week: res.used_this_week, remaining_this_week: res.remaining_this_week }
        : it,
    )
    setCachedFarmData(farm.value)
    if (res.balance_capped && res.reward_amount <= 0) {
      appStore.showError(t('rewards.center.checkinCappedNote'))
    } else {
      appStore.showSuccess(t('rewards.games.farm.exchangeSuccess'))
    }
  } catch (err: any) {
    appStore.showError(formatFarmError(err))
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  void loadFarm()
  tickTimer = window.setInterval(() => {
    nowMs.value = Date.now()
  }, 1000)
})

onBeforeUnmount(() => {
  clearFarmNotice()
  if (tickTimer !== null) {
    window.clearInterval(tickTimer)
  }
})
</script>

<style scoped>
@keyframes windmillSpin {
  to {
    transform: rotate(360deg);
  }
}
@keyframes cloudDrift {
  0%,
  100% {
    transform: translateX(0px);
  }
  50% {
    transform: translateX(18px);
  }
}
@keyframes turtleStroll {
  0%,
  100% {
    transform: translate(540px, 110px);
  }
  50% {
    transform: translate(566px, 109px);
  }
}
@keyframes cropSway {
  0%,
  100% {
    transform: rotate(-1.5deg);
  }
  50% {
    transform: rotate(1.5deg);
  }
}
@keyframes cropReadyPulse {
  0%,
  100% {
    transform: scale(1) translateY(0);
  }
  50% {
    transform: scale(1.04) translateY(-2px);
  }
}

.farm-windmill-blades {
  animation: windmillSpin 14s linear infinite;
}
.farm-cloud-slow {
  animation: cloudDrift 16s ease-in-out infinite;
}
.farm-turtle-walk {
  animation: turtleStroll 9s ease-in-out infinite;
}
.farm-crop-sway {
  transform-origin: center bottom;
  animation: cropSway 3.6s ease-in-out infinite;
}
.farm-crop-ready {
  transform-origin: center bottom;
  animation: cropReadyPulse 2.2s ease-in-out infinite;
}

.farm-float-enter-active {
  transition: all 0.25s cubic-bezier(0.2, 1, 0.3, 1);
}
.farm-float-leave-active {
  transition: all 0.45s ease-in;
}
.farm-float-enter-from {
  opacity: 0;
  transform: translateY(10px) scale(0.85);
}
.farm-float-leave-to {
  opacity: 0;
  transform: translateY(-16px);
}

@media (prefers-reduced-motion: reduce) {
  .farm-windmill-blades,
  .farm-cloud-slow,
  .farm-turtle-walk,
  .farm-crop-sway,
  .farm-crop-ready {
    animation: none;
  }
}
</style>
