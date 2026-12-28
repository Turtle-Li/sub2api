<template>
  <component
    :is="isEmbedded ? AppLayout : 'div'"
    data-testid="model-series-detail"
    :class="isEmbedded ? '' : 'min-h-screen bg-[#080a0f] text-[#f4f6fb]'"
  >
    <!-- Top Sticky Glass Bar (Standalone public mode only) -->
    <header
      v-if="!isEmbedded"
      class="sticky top-0 z-40 border-b border-white/[0.08] bg-[#080a0f]/82 backdrop-blur-xl"
    >
      <div class="mx-auto flex h-16 max-w-7xl items-center justify-between gap-4 px-5 sm:px-8">
        <div class="flex min-w-0 items-center gap-3">
          <router-link to="/home" class="flex shrink-0 items-center gap-2.5 text-white">
            <TtaiBrandMark :src="siteLogo" :alt="siteName" size="sm" />
            <span class="text-[15px] font-bold tracking-[-0.02em]">{{ siteName }}</span>
          </router-link>
          <span class="text-white/25">/</span>
          <router-link
            to="/model-plaza"
            class="truncate text-[13px] font-medium text-white/65 transition-colors hover:text-white"
          >
            {{ isEn ? 'Model Plaza' : '模型广场' }}
          </router-link>
          <template v-if="series">
            <span class="hidden text-white/25 sm:inline">/</span>
            <span class="hidden truncate text-[13px] font-semibold text-white sm:inline">{{ series.title }}</span>
          </template>
        </div>

        <div class="flex shrink-0 items-center gap-2.5">
          <LocaleSwitcher :reload-on-change="false" />
          <router-link
            :to="isAuthenticated ? dashboardPath : '/login'"
            class="inline-flex h-9 items-center gap-1.5 rounded-full bg-white px-4 text-[12.5px] font-semibold text-[#080a0f] transition-opacity hover:opacity-90"
          >
            <span>{{ isAuthenticated ? (isEn ? 'Console' : '控制台') : (isEn ? 'Sign In' : '立即开始') }}</span>
            <Icon name="arrowRight" size="xs" />
          </router-link>
        </div>
      </div>
    </header>

    <main class="mx-auto max-w-7xl px-5 py-8 sm:px-8 sm:py-10">
      <div
        v-if="!series"
        class="rounded-3xl border border-white/10 bg-[#0e1119] px-6 py-16 text-center"
      >
        <p class="text-lg font-semibold text-white">{{ isEn ? 'Model series not found' : '未找到该模型系列' }}</p>
        <p class="mt-2 text-sm text-white/55">
          {{ isEn ? 'Browse all available models and live resolution pricing in Model Plaza.' : '返回模型广场查看全部在售模型与实时分辨率定价。' }}
        </p>
        <router-link
          to="/model-plaza"
          class="mt-6 inline-flex items-center gap-2 rounded-full bg-white px-6 py-2.5 text-sm font-semibold text-[#080a0f]"
        >
          <span>{{ isEn ? 'Explore Model Plaza' : '浏览完整模型广场' }}</span>
          <Icon name="arrowRight" size="xs" />
        </router-link>
      </div>

      <div v-else class="space-y-8">
        <!-- Cinematic Series Hero -->
        <section class="relative overflow-hidden rounded-3xl border border-white/[0.1] bg-[#0e1119]">
          <div class="pointer-events-none absolute inset-0">
            <img
              :src="series.poster"
              :alt="series.title"
              class="h-full w-full object-cover object-center opacity-55"
            />
            <video
              v-if="series.video && allowVideo"
              :src="series.video"
              :poster="series.poster"
              autoplay
              muted
              loop
              playsinline
              preload="metadata"
              class="absolute inset-0 h-full w-full object-cover object-center opacity-60"
            />
            <div
              class="absolute inset-0"
              style="background: linear-gradient(95deg, rgba(8,10,15,0.95) 0%, rgba(8,10,15,0.78) 52%, rgba(8,10,15,0.34) 100%), linear-gradient(180deg, rgba(8,10,15,0.22) 0%, rgba(8,10,15,0.86) 100%);"
            ></div>
          </div>

          <div class="relative z-10 flex flex-col justify-between gap-6 p-6 sm:p-9 lg:flex-row lg:items-end">
            <div class="max-w-2xl space-y-4">
              <div class="flex flex-wrap items-center gap-2">
                <span
                  class="inline-flex items-center gap-1.5 rounded-full border border-white/15 bg-black/45 px-3 py-1 font-mono text-[11px] font-semibold text-white backdrop-blur-md"
                >
                  <span class="h-1.5 w-1.5 rounded-full" :style="{ backgroundColor: series.accent }"></span>
                  <span>{{ series.badge }}</span>
                </span>
                <span
                  class="inline-flex items-center rounded-full border border-emerald-400/30 bg-emerald-500/15 px-3 py-1 font-mono text-[11px] font-semibold text-emerald-300"
                >
                  {{ series.startingPriceText }}
                </span>
                <span
                  v-if="series.durationText"
                  class="inline-flex items-center rounded-full border border-white/12 bg-white/[0.06] px-2.5 py-1 font-mono text-[11px] text-white/80"
                >
                  {{ series.durationText }}
                </span>
              </div>

              <div>
                <h1 class="text-3xl font-bold tracking-[-0.03em] text-white sm:text-4xl lg:text-[44px] lg:leading-[1.12]">
                  {{ series.title }}
                </h1>
                <p class="mt-2.5 text-[15px] leading-relaxed text-white/82">
                  {{ series.summary }}
                </p>
              </div>

              <div class="flex flex-wrap gap-2 pt-1">
                <span
                  v-for="item in series.highlights"
                  :key="item"
                  class="inline-flex items-center gap-1.5 rounded-lg border border-white/[0.09] bg-black/45 px-3 py-1.5 text-[12px] text-white/82 backdrop-blur-md"
                >
                  <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
                  <span>{{ item }}</span>
                </span>
              </div>
            </div>

            <div class="flex shrink-0 flex-wrap items-center gap-3">
              <router-link
                :to="resolveEntryTarget(series.studioRoute)"
                data-testid="series-open-studio"
                class="inline-flex h-11 items-center gap-2 rounded-full bg-white px-6 text-[13.5px] font-semibold text-[#080a0f] transition-transform hover:-translate-y-0.5 hover:bg-white/95"
              >
                <span>{{ series.studioLabel }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
              <button
                type="button"
                class="inline-flex h-11 items-center gap-2 rounded-full border border-white/20 bg-black/45 px-5 font-mono text-[12.5px] font-medium text-white backdrop-blur-md transition-colors hover:border-white/40 hover:bg-black/65"
                @click="copyText(activeModelId, 'hero')"
              >
                <Icon :name="copiedTag === 'hero' ? 'check' : 'copy'" size="xs" />
                <span>{{ copiedTag === 'hero' ? (isEn ? 'Copied ID' : '已复制 ID') : activeModelId }}</span>
              </button>
            </div>
          </div>
        </section>

        <!-- ==================== PROGRESSIVE PRICING SKELETON ==================== -->
        <section
          v-if="loading && !catalog"
          data-testid="series-pricing-skeleton"
          class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-5 sm:p-7"
        >
          <div class="flex items-center justify-between gap-4 border-b border-white/[0.08] pb-4">
            <div class="space-y-2">
              <div class="h-3 w-36 animate-pulse rounded bg-white/10"></div>
              <div class="h-6 w-72 animate-pulse rounded bg-white/12"></div>
            </div>
            <span class="font-mono text-[11px] text-white/45">
              {{ isEn ? 'Syncing live tariff...' : '正在同步实时定价...' }}
            </span>
          </div>
          <div class="mt-5 grid gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
            <div v-for="n in 3" :key="n" class="h-28 animate-pulse rounded-2xl border border-white/[0.08] bg-white/[0.04]"></div>
          </div>
        </section>

        <!-- ==================== VIDEO & DIGITAL HUMAN PRICING MATRIX ==================== -->
        <section
          v-else-if="(series.kind === 'video' || series.kind === 'digital_human') && series.videoModels.length > 0"
          class="space-y-6"
          data-testid="series-video-pricing"
        >
          <!-- Variant Selector + Duration Control -->
          <div class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-5 sm:p-7">
            <div class="flex flex-col justify-between gap-4 border-b border-white/[0.08] pb-5 lg:flex-row lg:items-center">
              <div>
                <p class="font-mono text-[11px] font-semibold uppercase tracking-[0.14em] text-white/45">
                  {{ isEn ? 'RESOLUTION & DURATION PRICING' : '按分辨率与时长实时定价' }}
                </p>
                <h2 class="mt-1.5 text-xl font-semibold tracking-[-0.02em] text-white">
                  {{ isEn ? 'Choose edition & preview exact per-resolution tariff' : '选择系列版本，查看各分辨率实时单价与成片估算' }}
                </h2>
              </div>

              <!-- Duration Picker -->
              <div v-if="durationChoices.length > 0" class="flex flex-wrap items-center gap-2">
                <span class="text-[12px] text-white/50">{{ isEn ? 'Clip Length' : '试算时长' }}</span>
                <div class="inline-flex items-center gap-1 rounded-full border border-white/10 bg-[#080a0f] p-1">
                  <button
                    v-for="sec in durationChoices"
                    :key="sec"
                    type="button"
                    :data-testid="`series-duration-${sec}`"
                    class="rounded-full px-3 py-1 font-mono text-[12px] font-semibold tabular-nums transition-colors"
                    :class="
                      selectedSeconds === sec
                        ? 'bg-white text-[#080a0f]'
                        : 'text-white/60 hover:text-white'
                    "
                    @click="selectedSeconds = sec"
                  >
                    {{ sec }}s
                  </button>
                </div>
              </div>
            </div>

            <!-- Variant Tabs -->
            <div class="mt-5 flex flex-wrap gap-2" role="tablist">
              <button
                v-for="m in series.videoModels"
                :key="m.id"
                type="button"
                role="tab"
                :aria-selected="activeVideoModel?.id === m.id"
                :data-testid="`series-variant-${m.id}`"
                class="inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-left transition-all"
                :class="
                  activeVideoModel?.id === m.id
                    ? 'border-white/50 bg-white/[0.1] text-white shadow-[0_6px_24px_rgba(0,0,0,0.35)]'
                    : 'border-white/[0.08] bg-[#131722]/75 text-white/65 hover:border-white/20 hover:text-white'
                "
                @click="selectVideoVariant(m)"
              >
                <span class="text-[13px] font-semibold">{{ m.label }}</span>
                <span class="font-mono text-[11px] text-white/45">{{ m.id }}</span>
                <span
                  v-if="m.recommended"
                  class="rounded-full bg-emerald-500/20 px-2 py-0.5 text-[10px] font-semibold text-emerald-300"
                >
                  {{ isEn ? 'Top' : '推荐' }}
                </span>
              </button>
            </div>

            <!-- Active Variant Details & Resolution Tier Cards -->
            <div v-if="activeVideoModel" class="mt-5 space-y-4">
              <div class="flex flex-wrap items-center justify-between gap-3 text-[13px] text-white/70">
                <p v-if="activeVideoModel.best_for" class="max-w-3xl leading-relaxed text-white/75">
                  {{ activeVideoModel.best_for }}
                </p>
                <div class="flex flex-wrap items-center gap-2 font-mono text-[11.5px]">
                  <span v-if="activeVideoModel.min_seconds && activeVideoModel.max_seconds" class="rounded-md bg-white/[0.06] px-2.5 py-1 text-white/80">
                    {{ activeVideoModel.min_seconds }}–{{ activeVideoModel.max_seconds }}s
                  </span>
                  <span v-if="activeVideoModel.supports_frames" class="rounded-md bg-sky-500/15 px-2.5 py-1 text-sky-300">
                    {{ isEn ? 'First / Last Frame' : '支持首尾帧' }}
                  </span>
                  <span v-if="activeVideoModel.supports_audio" class="rounded-md bg-emerald-500/15 px-2.5 py-1 text-emerald-300">
                    {{ isEn ? 'Native Audio' : '原生音效' }}
                  </span>
                  <span
                    v-if="activeVideoModel.long_clip_threshold_seconds && (activeVideoModel.long_clip_surcharge_multiplier || 1) > 1"
                    class="rounded-md bg-amber-500/15 px-2.5 py-1 text-amber-300"
                  >
                    {{
                      isEn
                        ? `>${activeVideoModel.long_clip_threshold_seconds}s: ${activeVideoModel.long_clip_surcharge_multiplier}×`
                        : `超 ${activeVideoModel.long_clip_threshold_seconds}s 部分 ${activeVideoModel.long_clip_surcharge_multiplier}×`
                    }}
                  </span>
                </div>
              </div>

              <!-- Resolution Tier Cards -->
              <div class="grid gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
                <button
                  v-for="tier in activeVideoModel.tiers"
                  :key="tier.label"
                  type="button"
                  :data-testid="`series-res-tier-${tier.label}`"
                  class="group flex flex-col justify-between rounded-2xl border p-5 text-left transition-all"
                  :class="
                    selectedResolution === tier.label
                      ? 'border-emerald-400/55 bg-emerald-500/[0.08]'
                      : 'border-white/[0.09] bg-[#131722] hover:border-white/25'
                  "
                  @click="selectedResolution = tier.label"
                >
                  <div class="flex items-center justify-between gap-2">
                    <span class="text-[15px] font-bold tracking-[-0.01em] text-white">{{ formatResolutionDisplay(tier.label) }}</span>
                    <span class="rounded-full border border-white/12 bg-black/35 px-2.5 py-0.5 font-mono text-[11px] text-white/75">
                      {{ formatVideoTierRate(activeVideoModel, tier) }}
                    </span>
                  </div>

                  <div class="mt-4 flex items-baseline justify-between gap-2 border-t border-white/[0.08] pt-3.5">
                    <span class="text-[12px] text-white/50">
                      {{ isEn ? `Est. ${selectedSeconds}s clip` : `${selectedSeconds} 秒成片预估` }}
                    </span>
                    <span class="font-mono text-[22px] font-bold tracking-[-0.02em] text-white tabular-nums">
                      {{ formatEstimatedVideoCost(activeVideoModel, tier, selectedSeconds) }}
                    </span>
                  </div>
                </button>
              </div>
            </div>

            <!-- Full Series Side-by-Side Comparison Table -->
            <div v-if="series.videoModels.length > 1" class="mt-7 overflow-x-auto rounded-2xl border border-white/[0.08] bg-[#0a0d14]">
              <table class="w-full min-w-[640px] text-left text-[13px]">
                <thead class="border-b border-white/[0.08] font-mono text-[11px] uppercase tracking-[0.08em] text-white/45">
                  <tr>
                    <th class="px-4 py-3">{{ isEn ? 'Edition' : '版本型号' }}</th>
                    <th class="px-4 py-3">{{ isEn ? 'Resolution Tiers' : '分辨率单价明细' }}</th>
                    <th class="px-4 py-3">{{ isEn ? 'Duration' : '支持时长' }}</th>
                    <th class="px-4 py-3 text-right">{{ isEn ? 'Model ID' : '调用 ID' }}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-white/[0.06]">
                  <tr
                    v-for="m in series.videoModels"
                    :key="m.id"
                    class="transition-colors hover:bg-white/[0.03]"
                    :class="activeVideoModel?.id === m.id ? 'bg-white/[0.035]' : ''"
                  >
                    <td class="px-4 py-3.5">
                      <button
                        type="button"
                        class="text-left font-semibold text-white hover:text-emerald-300"
                        @click="selectVideoVariant(m)"
                      >
                        {{ m.label }}
                      </button>
                    </td>
                    <td class="px-4 py-3.5">
                      <div class="flex flex-wrap gap-1.5">
                        <span
                          v-for="tier in m.tiers"
                          :key="`${m.id}-${tier.label}`"
                          class="inline-flex items-center gap-1.5 rounded-md border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 font-mono text-[11.5px]"
                        >
                          <span class="text-white/55">{{ formatResolutionDisplay(tier.label) }}</span>
                          <span class="font-semibold text-white">{{ formatVideoTierRate(m, tier) }}</span>
                        </span>
                      </div>
                    </td>
                    <td class="whitespace-nowrap px-4 py-3.5 font-mono text-[12px] text-white/65">
                      {{ m.min_seconds && m.max_seconds ? `${m.min_seconds}–${m.max_seconds}s` : '—' }}
                    </td>
                    <td class="whitespace-nowrap px-4 py-3.5 text-right">
                      <button
                        type="button"
                        class="inline-flex items-center gap-1.5 rounded-full border border-white/12 bg-white/[0.04] px-3 py-1 font-mono text-[11.5px] text-white/80 transition-colors hover:border-white/30 hover:text-white"
                        @click="copyText(m.id, m.id)"
                      >
                        <span>{{ copiedTag === m.id ? (isEn ? 'Copied' : '已复制') : m.id }}</span>
                      </button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </section>

        <!-- ==================== IMAGE SERIES PRICING MATRIX ==================== -->
        <section
          v-else-if="series.kind === 'image' && series.imageModels.length > 0"
          class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-5 sm:p-7"
          data-testid="series-image-pricing"
        >
          <div class="border-b border-white/[0.08] pb-5">
            <p class="font-mono text-[11px] font-semibold uppercase tracking-[0.14em] text-white/45">
              {{ isEn ? 'RESOLUTION & ASPECT RATIO MATRIX' : '按分辨率与画幅实时定价' }}
            </p>
            <h2 class="mt-1.5 text-xl font-semibold tracking-[-0.02em] text-white">
              {{ isEn ? '1K / 2K / 4K per-image pricing across all editions' : '全系列 1K / 2K / 4K 分辨率按张直算' }}
            </h2>
          </div>

          <div class="mt-5 flex flex-wrap gap-2" role="tablist">
            <button
              v-for="m in series.imageModels"
              :key="m.id"
              type="button"
              role="tab"
              :aria-selected="activeImageModel?.id === m.id"
              class="inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-left transition-all"
              :class="
                activeImageModel?.id === m.id
                  ? 'border-white/50 bg-white/[0.1] text-white'
                  : 'border-white/[0.08] bg-[#131722]/75 text-white/65 hover:border-white/20 hover:text-white'
              "
              @click="selectImageVariant(m)"
            >
              <span class="text-[13px] font-semibold">{{ m.label }}</span>
            </button>
          </div>

          <div v-if="activeImageModel" class="mt-5 space-y-5">
            <div class="grid gap-3.5 sm:grid-cols-3">
              <button
                v-for="tier in activeImageModel.tiers"
                :key="tier.label"
                type="button"
                class="flex items-center justify-between rounded-2xl border p-5 text-left transition-all"
                :class="
                  selectedResolution === tier.label
                    ? 'border-emerald-400/55 bg-emerald-500/[0.08]'
                    : 'border-white/[0.09] bg-[#131722] hover:border-white/25'
                "
                @click="selectedResolution = tier.label"
              >
                <div>
                  <p class="text-[16px] font-bold text-white">{{ tier.label }}</p>
                  <p class="mt-1 text-[12px] text-white/50">{{ isEn ? 'Per generated image' : '每张图像实付' }}</p>
                </div>
                <span class="font-mono text-[22px] font-bold text-white tabular-nums">
                  {{ formatCatalogMoney(tier.min, activeImageModel.currency) }}
                </span>
              </button>
            </div>

            <div v-if="activeImageModel.aspect_ratios?.length" class="flex flex-wrap items-center gap-2">
              <span class="text-[12px] text-white/50">{{ isEn ? 'Supported Ratios:' : '支持画幅比例：' }}</span>
              <span
                v-for="ratio in activeImageModel.aspect_ratios"
                :key="ratio"
                class="rounded-md border border-white/[0.08] bg-white/[0.04] px-2.5 py-0.5 font-mono text-[11.5px] text-white/80"
              >
                {{ ratio }}
              </span>
            </div>
          </div>

          <div class="mt-6 overflow-x-auto rounded-2xl border border-white/[0.08] bg-[#0a0d14]">
            <table class="w-full min-w-[600px] text-left text-[13px]">
              <thead class="border-b border-white/[0.08] font-mono text-[11px] uppercase tracking-[0.08em] text-white/45">
                <tr>
                  <th class="px-4 py-3">{{ isEn ? 'Model' : '生图型号' }}</th>
                  <th class="px-4 py-3">{{ isEn ? '1K / 2K / 4K Tiers' : '各分辨率单价' }}</th>
                  <th class="px-4 py-3 text-right">{{ isEn ? 'Model ID' : '调用 ID' }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-white/[0.06]">
                <tr v-for="m in series.imageModels" :key="m.id" class="hover:bg-white/[0.03]">
                  <td class="px-4 py-3.5">
                    <button type="button" class="font-semibold text-white hover:text-emerald-300" @click="selectImageVariant(m)">
                      {{ m.label }}
                    </button>
                  </td>
                  <td class="px-4 py-3.5">
                    <div class="flex flex-wrap gap-1.5">
                      <span
                        v-for="tier in m.tiers"
                        :key="`${m.id}-${tier.label}`"
                        class="inline-flex items-center gap-1.5 rounded-md border border-white/[0.08] bg-white/[0.04] px-2 py-0.5 font-mono text-[11.5px]"
                      >
                        <span class="text-white/55">{{ tier.label }}</span>
                        <span class="font-semibold text-white">{{ formatCatalogMoney(tier.min, m.currency) }}</span>
                      </span>
                    </div>
                  </td>
                  <td class="whitespace-nowrap px-4 py-3.5 text-right">
                    <button
                      type="button"
                      class="rounded-full border border-white/12 bg-white/[0.04] px-3 py-1 font-mono text-[11.5px] text-white/80 hover:border-white/30 hover:text-white"
                      @click="copyText(m.id, m.id)"
                    >
                      {{ copiedTag === m.id ? (isEn ? 'Copied' : '已复制') : m.id }}
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>

        <!-- ==================== CHAT / LLM SERIES PRICING MATRIX ==================== -->
        <section
          v-else-if="series.kind === 'chat' && series.chatModels.length > 0"
          class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-5 sm:p-7"
          data-testid="series-chat-pricing"
        >
          <div class="border-b border-white/[0.08] pb-5">
            <p class="font-mono text-[11px] font-semibold uppercase tracking-[0.14em] text-white/45">
              {{ isEn ? 'TOKEN PRICING & MULTIPLIERS' : '百万 TOKEN 实付价格与倍率' }}
            </p>
            <h2 class="mt-1.5 text-xl font-semibold tracking-[-0.02em] text-white">
              {{ isEn ? 'All models in this series · click any row to update code sample' : '本系列全部模型实付价目（点击任意型号即时联动下方代码）' }}
            </h2>
          </div>

          <div class="mt-5 overflow-x-auto rounded-2xl border border-white/[0.08] bg-[#0a0d14]">
            <table class="w-full min-w-[680px] text-left text-[13px]">
              <thead class="border-b border-white/[0.08] font-mono text-[11px] uppercase tracking-[0.08em] text-white/45">
                <tr>
                  <th class="px-4 py-3">{{ isEn ? 'Model' : '模型版本' }}</th>
                  <th class="px-4 py-3">{{ isEn ? 'Multiplier' : '实付倍率' }}</th>
                  <th class="px-4 py-3">{{ isEn ? 'Input / 1M' : '输入 / 百万 Token' }}</th>
                  <th class="px-4 py-3">{{ isEn ? 'Output / 1M' : '输出 / 百万 Token' }}</th>
                  <th class="px-4 py-3 text-right">{{ isEn ? 'Model ID' : '一键复制 ID' }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-white/[0.06]">
                <tr
                  v-for="m in series.chatModels"
                  :key="m.id"
                  class="cursor-pointer transition-colors hover:bg-white/[0.04]"
                  :class="activeModelId === m.id ? 'bg-emerald-500/[0.07]' : ''"
                  @click="selectedModelId = m.id"
                >
                  <td class="px-4 py-3.5">
                    <div class="font-semibold text-white">{{ m.label }}</div>
                    <div class="mt-0.5 font-mono text-[11px] text-white/45">{{ m.id }}</div>
                  </td>
                  <td class="whitespace-nowrap px-4 py-3.5">
                    <span class="rounded-full border border-emerald-400/30 bg-emerald-500/15 px-2.5 py-0.5 font-mono text-[11.5px] font-semibold text-emerald-300">
                      {{ formatRateMultiplier(m.min_rate_multiplier) }}×
                    </span>
                  </td>
                  <td class="whitespace-nowrap px-4 py-3.5 font-mono font-semibold text-white tabular-nums">
                    {{ formatCatalogMoney(m.best_input_per_million, m.best_currency || catalog?.currency) }}
                  </td>
                  <td class="whitespace-nowrap px-4 py-3.5 font-mono font-semibold text-white tabular-nums">
                    {{ formatCatalogMoney(m.best_output_per_million, m.best_currency || catalog?.currency) }}
                  </td>
                  <td class="whitespace-nowrap px-4 py-3.5 text-right">
                    <button
                      type="button"
                      class="rounded-full border border-white/12 bg-white/[0.04] px-3 py-1 font-mono text-[11.5px] text-white/80 hover:border-white/30 hover:text-white"
                      @click.stop="copyText(m.id, m.id)"
                    >
                      {{ copiedTag === m.id ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy ID' : '复制 ID') }}
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>

        <!-- ==================== AUDIO & MUSIC SUITE ==================== -->
        <section
          v-else-if="series.kind === 'audio'"
          class="grid gap-4 lg:grid-cols-3"
          data-testid="series-audio-pricing"
        >
          <div class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-6">
            <p class="font-mono text-[11px] uppercase tracking-[0.12em] text-rose-300">VOICE CLONE</p>
            <h3 class="mt-2 text-lg font-semibold text-white">{{ isEn ? 'Custom Voice Cloning' : '高保真音色克隆' }}</h3>
            <p class="mt-4 font-mono text-3xl font-bold text-white tabular-nums">
              {{ formatCatalogMoney(series.voiceClone?.price_per_voice ?? 0.5, series.voiceClone?.currency || 'CNY') }}
              <span class="font-sans text-xs font-normal text-white/50">/ {{ isEn ? 'voice' : '音色' }}</span>
            </p>
            <p class="mt-3 text-[13px] leading-relaxed text-white/65">
              {{ isEn ? 'Build reusable voice personas for comic characters, brand hosts and multilingual narration.' : '上传清晰人声样本即可沉淀专属角色音色，直接用于漫剧配音与数字人口播。' }}
            </p>
          </div>

          <div class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-6">
            <p class="font-mono text-[11px] uppercase tracking-[0.12em] text-sky-300">MULTI-ENGINE TTS</p>
            <h3 class="mt-2 text-lg font-semibold text-white">{{ isEn ? 'Speech Synthesis (TTS)' : '多引擎语音合成' }}</h3>
            <p class="mt-4 font-mono text-3xl font-bold text-white tabular-nums">
              {{ formatCatalogMoney(series.ttsModels[0]?.price_per_10k_chars ?? 2, series.ttsModels[0]?.currency || 'CNY') }}
              <span class="font-sans text-xs font-normal text-white/50">/ {{ isEn ? '10k chars' : '万字符' }}</span>
            </p>
            <div class="mt-3 flex flex-wrap gap-1.5">
              <button
                v-for="m in series.ttsModels"
                :key="m.id"
                type="button"
                class="rounded-md border px-2 py-1 font-mono text-[11px] transition-colors"
                :class="activeModelId === m.id ? 'border-white/50 bg-white/10 text-white' : 'border-white/10 bg-white/[0.04] text-white/70 hover:text-white'"
                @click="selectedModelId = m.id"
              >
                {{ m.id }}
              </button>
            </div>
          </div>

          <div class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-6">
            <p class="font-mono text-[11px] uppercase tracking-[0.12em] text-emerald-300">ORIGINAL BGM</p>
            <h3 class="mt-2 text-lg font-semibold text-white">{{ series.bgmModels[0]?.label || 'Suno V6.1' }}</h3>
            <p class="mt-4 font-mono text-3xl font-bold text-white tabular-nums">
              {{ formatCatalogMoney(series.bgmModels[0]?.price_per_track ?? 0.756, series.bgmModels[0]?.currency || 'CNY') }}
              <span class="font-sans text-xs font-normal text-white/50">/ {{ isEn ? 'track' : '首完整配乐' }}</span>
            </p>
            <p class="mt-3 text-[13px] leading-relaxed text-white/65">
              {{ isEn ? 'Full-length commercial BGM & vocal tracks with curated cinematic presets.' : `完整原创影视级配乐直出，内置 ${series.bgmPresetCount || 6} 套精选风格预设。` }}
            </p>
          </div>
        </section>

        <!-- ==================== LIVE API & CLI CODE QUICKSTART ==================== -->
        <section class="grid gap-6 lg:grid-cols-12">
          <div class="rounded-3xl border border-white/[0.09] bg-[#0e1119] p-5 sm:p-6 lg:col-span-8">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="inline-flex items-center gap-1 rounded-full border border-white/10 bg-[#080a0f] p-1">
                <button
                  type="button"
                  class="rounded-full px-3.5 py-1 font-mono text-[12px] font-semibold transition-colors"
                  :class="codeTab === 'curl' ? 'bg-white text-[#080a0f]' : 'text-white/60 hover:text-white'"
                  @click="codeTab = 'curl'"
                >
                  REST API · cURL
                </button>
                <button
                  type="button"
                  class="rounded-full px-3.5 py-1 font-mono text-[12px] font-semibold transition-colors"
                  :class="codeTab === 'cli' ? 'bg-white text-[#080a0f]' : 'text-white/60 hover:text-white'"
                  @click="codeTab = 'cli'"
                >
                  TTAPI CLI
                </button>
              </div>

              <button
                type="button"
                class="inline-flex items-center gap-1.5 rounded-full border border-white/12 bg-white/[0.05] px-3.5 py-1.5 text-[12px] font-medium text-white/85 transition-colors hover:border-white/30 hover:text-white"
                @click="copyText(activeCodeSnippet, 'code')"
              >
                <Icon :name="copiedTag === 'code' ? 'check' : 'copy'" size="xs" />
                <span>{{ copiedTag === 'code' ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy Snippet' : '复制代码') }}</span>
              </button>
            </div>

            <pre class="mt-4 overflow-x-auto rounded-2xl border border-white/[0.07] bg-[#07090e] p-4 font-mono text-[12.5px] leading-relaxed text-[#dbe6ff]"><code>{{ activeCodeSnippet }}</code></pre>
          </div>

          <div class="flex flex-col justify-between rounded-3xl border border-white/[0.09] bg-[#0e1119] p-6 lg:col-span-4">
            <div>
              <p class="font-mono text-[11px] font-semibold uppercase tracking-[0.14em] text-emerald-300">
                {{ isEn ? 'END-TO-END PIPELINE ROLE' : '在全流程中的协同角色' }}
              </p>
              <h3 class="mt-2 text-lg font-semibold text-white">
                {{ isEn ? 'Built into the unified workflow' : '不止单点接口，已打通全站工坊' }}
              </h3>
              <p class="mt-3 text-[13.5px] leading-relaxed text-white/70">
                {{ series.workflowRole }}
              </p>
            </div>

            <div class="mt-6 space-y-2.5 border-t border-white/[0.08] pt-5">
              <router-link
                :to="resolveEntryTarget(series.studioRoute)"
                class="flex w-full items-center justify-between rounded-xl bg-white px-4 py-2.5 text-[13px] font-semibold text-[#080a0f] transition-opacity hover:opacity-90"
              >
                <span>{{ series.studioLabel }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
              <router-link
                to="/model-plaza"
                class="flex w-full items-center justify-between rounded-xl border border-white/12 bg-white/[0.04] px-4 py-2.5 text-[13px] font-medium text-white/85 transition-colors hover:border-white/25 hover:text-white"
              >
                <span>{{ isEn ? 'Compare in Model Plaza' : '在模型广场横向对比全部模型' }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
            </div>
          </div>
        </section>

        <!-- ==================== RELATED SERIES EXPLORER ==================== -->
        <section class="border-t border-white/[0.08] pt-8">
          <div class="flex items-center justify-between gap-4">
            <h2 class="text-lg font-semibold text-white">
              {{ isEn ? 'Explore Other Model Series' : '继续探索其他模型系列' }}
            </h2>
            <router-link to="/model-plaza" class="text-[13px] font-medium text-white/60 hover:text-white">
              {{ isEn ? 'View all →' : '查看全部 →' }}
            </router-link>
          </div>
          <div class="mt-4 grid gap-3.5 sm:grid-cols-2 lg:grid-cols-4">
            <router-link
              v-for="item in relatedSeries"
              :key="item.slug"
              :to="`/model-plaza/series/${item.slug}`"
              class="group overflow-hidden rounded-2xl border border-white/[0.08] bg-[#0e1119] transition-all hover:-translate-y-0.5 hover:border-white/25"
            >
              <div class="relative aspect-[16/9] overflow-hidden bg-black">
                <img
                  :src="item.poster"
                  :alt="item.title"
                  loading="lazy"
                  class="h-full w-full object-cover transition-transform duration-500 group-hover:scale-105"
                />
                <div class="absolute inset-0 bg-gradient-to-t from-[#0e1119] via-transparent to-transparent"></div>
                <span class="absolute bottom-2.5 left-3 rounded-full border border-white/15 bg-black/55 px-2.5 py-0.5 font-mono text-[10.5px] text-white backdrop-blur-md">
                  {{ item.startingPriceText }}
                </span>
              </div>
              <div class="p-3.5">
                <div class="truncate text-[14px] font-semibold text-white">{{ item.title }}</div>
                <div class="mt-0.5 truncate text-[12px] text-white/55">{{ item.tagline }}</div>
              </div>
            </router-link>
          </div>
        </section>
      </div>
    </main>
  </component>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import TtaiBrandMark from '@/components/home/TtaiBrandMark.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { sanitizeUrl } from '@/utils/url'
import {
  getPublicModelCatalog,
  type PublicImageModel,
  type PublicModelCatalog,
  type PublicVideoModel,
  type PublicVideoPriceTier,
} from './api'
import {
  buildModelSeriesList,
  buildSeriesCodeSnippets,
  findModelSeriesBySlug,
} from './series'
import {
  estimateVideoTierCost,
  formatCatalogMoney,
  formatRateMultiplier,
  videoDurationPresets,
} from './vendors'

const route = useRoute()
const { locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()

const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const isAuthenticated = computed(() => authStore.isAuthenticated)
const dashboardPath = computed(() => (authStore.isAdmin ? '/admin/dashboard' : '/dashboard'))
const isEmbedded = computed(() => route.query.embedded === '1' && authStore.isAuthenticated)

const siteName = computed(() => {
  const raw = (appStore.cachedPublicSettings?.site_name || appStore.siteName || '').trim()
  if (!raw || raw === 'Sub2API' || raw === 'TTAI') return 'TTAPI'
  return raw
})
const siteLogo = computed(() =>
  sanitizeUrl(appStore.cachedPublicSettings?.site_logo || appStore.siteLogo || '', {
    allowRelative: true,
    allowDataUrl: true,
  }),
)

const catalog = ref<PublicModelCatalog | null>(null)
const loading = ref(true)
const allowVideo = ref(true)
const codeTab = ref<'curl' | 'cli'>('curl')
const copiedTag = ref('')
let copyTimer: number | undefined
const controller = new AbortController()

const slug = computed(() => String(route.params.slug || '').trim().toLowerCase())
const allSeries = computed(() => buildModelSeriesList(catalog.value, isEn.value))
const series = computed(() => findModelSeriesBySlug(catalog.value, slug.value, isEn.value))

const selectedModelId = ref('')
const selectedResolution = ref('')
const selectedSeconds = ref(5)

const activeVideoModel = computed<PublicVideoModel | null>(() => {
  if (!series.value || series.value.videoModels.length === 0) return null
  return (
    series.value.videoModels.find((m) => m.id === selectedModelId.value) ||
    series.value.videoModels[0]
  )
})

const activeImageModel = computed<PublicImageModel | null>(() => {
  if (!series.value || series.value.imageModels.length === 0) return null
  return (
    series.value.imageModels.find((m) => m.id === selectedModelId.value) ||
    series.value.imageModels[0]
  )
})

const activeModelId = computed(() => {
  if (!series.value) return ''
  if (selectedModelId.value) return selectedModelId.value
  return series.value.primaryModelId
})

const durationChoices = computed<number[]>(() => {
  if (!activeVideoModel.value) return []
  return videoDurationPresets(activeVideoModel.value)
})

const activeCodeSnippet = computed(() => {
  if (!series.value) return ''
  const snippets = buildSeriesCodeSnippets(
    series.value,
    activeModelId.value,
    selectedResolution.value || undefined,
    selectedSeconds.value,
  )
  return codeTab.value === 'curl' ? snippets.curl : snippets.cli
})

const relatedSeries = computed(() => {
  if (!series.value) return []
  const sameKind = allSeries.value.filter(
    (s) => s.slug !== series.value?.slug && s.kind === series.value?.kind,
  )
  const others = allSeries.value.filter(
    (s) => s.slug !== series.value?.slug && s.kind !== series.value?.kind && s.featuredOnHome,
  )
  return [...sameKind, ...others].slice(0, 4)
})

function syncSelectionForSeries() {
  const s = series.value
  if (!s) return
  const queryModel = typeof route.query.model === 'string' ? route.query.model.trim() : ''
  if (s.kind === 'video' || s.kind === 'digital_human') {
    const matched = s.videoModels.find((m) => m.id === queryModel) || s.videoModels[0]
    selectedModelId.value = matched?.id || s.primaryModelId
    selectedResolution.value = matched?.tiers?.[0]?.label || s.resolutionChips[0] || '720p'
    const presets = matched ? videoDurationPresets(matched) : [5]
    selectedSeconds.value = matched?.default_seconds || presets[0] || 5
  } else if (s.kind === 'image') {
    const matched = s.imageModels.find((m) => m.id === queryModel) || s.imageModels[0]
    selectedModelId.value = matched?.id || s.primaryModelId
    selectedResolution.value = matched?.tiers?.[0]?.label || '1K'
  } else if (s.kind === 'chat') {
    const matched = s.chatModels.find((m) => m.id === queryModel) || s.chatModels[0]
    selectedModelId.value = matched?.id || s.primaryModelId
    selectedResolution.value = ''
  } else {
    selectedModelId.value = queryModel || s.primaryModelId
    selectedResolution.value = ''
  }
}

function selectVideoVariant(m: PublicVideoModel) {
  selectedModelId.value = m.id
  selectedResolution.value = m.tiers?.[0]?.label || '720p'
  const presets = videoDurationPresets(m)
  if (!presets.includes(selectedSeconds.value)) {
    selectedSeconds.value = m.default_seconds || presets[0] || 5
  }
}

function selectImageVariant(m: PublicImageModel) {
  selectedModelId.value = m.id
  selectedResolution.value = m.tiers?.[0]?.label || '1K'
}

function formatResolutionDisplay(label: string): string {
  const clean = (label || '').trim()
  if (/^\d+k$/i.test(clean)) return clean.toUpperCase()
  return clean
}

function formatVideoTierRate(model: PublicVideoModel, tier: PublicVideoPriceTier): string {
  if (tier.price_per_second && tier.price_per_second > 0) {
    return `${formatCatalogMoney(tier.price_per_second, model.currency)} / s`
  }
  if (tier.base_price && tier.step_price) {
    return `${formatCatalogMoney(tier.base_price, model.currency)} + ${formatCatalogMoney(tier.step_price, model.currency)}/s`
  }
  if (tier.price_per_video) {
    return `${formatCatalogMoney(tier.price_per_video, model.currency)} / ${isEn.value ? 'clip' : '条'}`
  }
  return '—'
}

function formatEstimatedVideoCost(
  model: PublicVideoModel,
  tier: PublicVideoPriceTier,
  seconds: number,
): string {
  const est = estimateVideoTierCost(model.pricing_mode, tier, seconds, {
    longClipThresholdSeconds: model.long_clip_threshold_seconds,
    longClipSurchargeMultiplier: model.long_clip_surcharge_multiplier,
  })
  return formatCatalogMoney(est, model.currency)
}

function resolveEntryTarget(routePath: string) {
  if (isAuthenticated.value) return routePath
  return { path: '/login', query: { redirect: routePath } }
}

async function copyText(text: string, tag: string) {
  if (!text) return
  try {
    await navigator?.clipboard?.writeText?.(text)
    copiedTag.value = tag
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      copiedTag.value = ''
    }, 1800)
  } catch {
    copiedTag.value = ''
  }
}

watch([slug, catalog], () => {
  syncSelectionForSeries()
})

onMounted(async () => {
  const prefersReduced =
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  allowVideo.value = !prefersReduced
  authStore.checkAuth()
  if (!appStore.publicSettingsLoaded) {
    void appStore.fetchPublicSettings()
  }
  try {
    catalog.value = await getPublicModelCatalog({ signal: controller.signal })
  } catch {
    // Graceful fallback to series metadata if offline
  } finally {
    loading.value = false
    syncSelectionForSeries()
  }
})

onUnmounted(() => {
  controller.abort()
  window.clearTimeout(copyTimer)
})
</script>
