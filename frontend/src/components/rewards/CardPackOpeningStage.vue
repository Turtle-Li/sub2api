<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cpos-backdrop fixed inset-0 z-[75] flex items-center justify-center bg-slate-950/92 p-4 backdrop-blur-md"
      data-test="card-pack-opening-stage"
      @click.self="handleBackdropClose"
    >
      <div
        ref="shellRef"
        class="cpos-shell relative flex max-h-[92vh] w-full max-w-4xl flex-col overflow-hidden rounded-3xl border border-white/15 bg-gradient-to-b from-[#0d111a] via-[#0a0e18] to-[#060910] text-white shadow-2xl"
        :class="[
          windowSlamming && 'is-window-slam',
          stageShake && `is-shaking-${stageShake}`,
          stageFlash && `is-flashing-${stageFlash}`,
          tearPhase === 'surge' && `is-surging-${highestRarity}`,
        ]"
      >
        <!-- Ambient Rarity Glow Aura (Neutral / Sealed Before Cutting to Prevent Spoilers!) -->
        <div class="cpos-aura pointer-events-none" :class="`aura-${activeAmbientRarity}`" aria-hidden="true" />

        <!-- Camera Surge Tunnel Vignette (Locks Focus Onto Pressurized Pack About to Explode) -->
        <div
          v-if="stage === 'tearing' && (tearPhase === 'cut' || tearPhase === 'surge')"
          class="cpos-surge-vignette pointer-events-none"
          :class="[`vignette-${highestRarity}`, tearPhase === 'surge' && 'is-peak']"
          aria-hidden="true"
        />

        <!-- Sky-Piercing Light Pillar (Pack Explosion Climax) -->
        <div
          v-if="stagePillar"
          class="cpos-stage-pillar pointer-events-none"
          :class="`pillar-${stagePillar}`"
          aria-hidden="true"
        >
          <span class="cpos-pillar-beam" />
          <span class="cpos-pillar-core" />
          <span class="cpos-pillar-flare" />
        </div>

        <!-- Full-Stage High-FPS Canvas 2D Particle / Slash / Shockwave / Slam Dust Layer -->
        <canvas
          ref="fxCanvasRef"
          class="cpos-fx-canvas pointer-events-none absolute inset-0 z-[28] h-full w-full"
          aria-hidden="true"
        />

        <!-- Full-Stage Rarity Overexposure Flash Veil -->
        <div
          v-if="stageFlash"
          class="cpos-stage-flash pointer-events-none"
          :class="`flash-${stageFlash}`"
          aria-hidden="true"
        />

        <!-- Top Stage Bar -->
        <header class="relative z-20 flex flex-wrap items-center justify-between gap-3 border-b border-white/10 px-6 py-4">
          <div class="flex items-center gap-2.5">
            <span class="flex h-8 w-8 items-center justify-center rounded-xl border border-amber-400/35 bg-amber-500/15 text-sm">
              {{ stage === 'reveal' ? '✨' : '✂' }}
            </span>
            <div>
              <h3 class="text-sm font-bold tracking-wide text-amber-50 sm:text-base">
                {{ headerTitle }}
              </h3>
              <p class="text-[11px] text-slate-400">
                {{ headerSubtitle }}
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2">
            <button
              v-if="stage === 'reveal' && !allRevealed && !slamCascadeActive"
              type="button"
              data-test="pack-reveal-all-btn"
              class="rounded-xl bg-gradient-to-r from-amber-500 to-orange-500 px-3.5 py-1.5 text-xs font-bold text-slate-950 shadow-sm transition-all hover:brightness-110"
              @click="revealAllCards"
            >
              ⚡ {{ t('rewards.cards.packRevealAllBtn') }}
            </button>
            <button
              type="button"
              data-test="pack-sfx-toggle-btn"
              :aria-label="sfxMuted ? t('rewards.cards.packSfxMuted') : t('rewards.cards.packSfxOn')"
              :title="sfxMuted ? t('rewards.cards.packSfxMuted') : t('rewards.cards.packSfxOn')"
              class="inline-flex items-center gap-1 rounded-xl border border-white/15 bg-white/10 px-2.5 py-1.5 text-xs font-semibold text-slate-100 transition-colors hover:bg-white/20"
              @click="toggleSfxMute"
            >
              <span aria-hidden="true">{{ sfxMuted ? '🔇' : '🔊' }}</span>
              <span class="hidden sm:inline">{{ sfxMuted ? t('rewards.cards.packSfxMuted') : t('rewards.cards.packSfxOn') }}</span>
            </button>
            <button
              type="button"
              data-test="pack-stage-close-btn"
              class="rounded-xl border border-white/15 bg-white/10 px-3 py-1.5 text-xs font-semibold text-slate-100 transition-colors hover:bg-white/20"
              @click="emit('close')"
            >
              {{ t('rewards.cards.closeModal') }}
            </button>
          </div>
        </header>

        <!-- ==================== STAGE 1: R6 ALPHA-PACK STYLE HEAVY SLAM & SCISSOR CUT ==================== -->
        <div
          v-if="stage === 'sealed' || stage === 'tearing'"
          class="relative z-10 flex min-h-[510px] flex-1 flex-col items-center justify-center overflow-hidden px-6 py-8"
          data-test="pack-stage-sealed"
        >
          <!-- Table Landing Impact Ring (Ignites When Heavy Pack Slams Down!) -->
          <div
            v-if="tableImpactPulse"
            class="cpos-table-impact pointer-events-none"
            aria-hidden="true"
          />

          <!-- Rotating Rarity God-Rays (HIDDEN While Sealed; Erupts Only Once Cut Starts!) -->
          <div
            class="cpos-pack-sunburst pointer-events-none"
            :class="[
              isColorRevealed && `rays-${highestRarity}`,
              stage === 'tearing' && 'is-active',
              tearPhase === 'surge' && 'is-surging',
              tearPhase === 'burst' && 'is-supernova',
            ]"
            :style="{ opacity: sunburstOpacity }"
            aria-hidden="true"
          />

          <!-- High-Rarity Pack Climax Banner (Appears During Surge Peak / Burst) -->
          <div
            v-if="stage === 'tearing' && (tearPhase === 'surge' || tearPhase === 'burst') && (highestRarity === 'legendary' || highestRarity === 'mythic')"
            class="cpos-tear-climax-banner pointer-events-none"
            :class="`climax-${highestRarity}`"
          >
            {{ highestRarity === 'mythic' ? t('rewards.cards.packTearClimaxMythic') : t('rewards.cards.packTearClimaxLegendary') }}
          </div>

          <!-- Tear Seam Energy Burst + Particle Sparks (Apex) -->
          <div
            v-if="stage === 'tearing' && tearPhase === 'burst'"
            class="cpos-tear-burst pointer-events-none"
            :class="`burst-${highestRarity}`"
            aria-hidden="true"
          >
            <span
              v-for="p in tearParticles"
              :key="p.id"
              class="cpos-spark"
              :style="{
                '--angle': `${p.angle}deg`,
                '--dist': `${p.dist}px`,
                '--size': `${p.size}px`,
                '--delay': `${p.delay}ms`,
              }"
            />
          </div>

          <!-- Interactive 3D Armored Foil Booster Pack -->
          <div
            class="cpos-pack-perspective"
            :class="[
              packSlamming && 'is-slamming-in',
              tearPhase === 'cut' && 'is-camera-lean',
              tearPhase === 'surge' && 'is-camera-surge',
              tearPhase === 'burst' && 'is-camera-burst',
            ]"
            @pointermove="onPackPointerMove"
            @pointerleave="onPackPointerLeave"
          >
            <button
              ref="packTriggerRef"
              type="button"
              class="cpos-pack-btn group"
              :class="[
                `pack-skin-${packType}`,
                isColorRevealed && `leak-${highestRarity}`,
                stage === 'tearing' && 'is-tearing',
                tearPhase === 'cut' && 'is-cutting',
                tearPhase === 'surge' && 'is-surging',
                tearPhase === 'burst' && 'is-bursting',
                isDraggingSeal && 'is-dragging',
              ]"
              :style="packInteractiveStyle"
              :disabled="stage === 'tearing'"
              data-test="pack-foil-trigger"
              @click="handlePackClick"
            >
              <!-- Pressurized Rarity Glow Bleed Behind Pack (Only Reveals Color After Cut Begins!) -->
              <div
                v-if="isColorRevealed"
                class="cpos-pack-backglow pointer-events-none"
                :class="[`backglow-${highestRarity}`, tearPhase === 'surge' && 'is-overdrive']"
                :style="{ opacity: backglowOpacity }"
                aria-hidden="true"
              />

              <!-- Glowing Cut Slit (Opens Progressively From Left -> Right Behind The Scissors!) -->
              <div
                class="cpos-seam-glow pointer-events-none"
                :class="[
                  isColorRevealed ? `seam-${highestRarity}` : 'seam-neutral',
                  tearPhase === 'surge' && 'is-rupturing',
                ]"
                :style="{
                  opacity: seamGlowOpacity,
                  transform: `scaleX(${seamScaleX})`,
                }"
                aria-hidden="true"
              />

              <!-- Metallic Scissors Runner Gliding Across The Top Tear Line -->
              <div
                class="cpos-scissor-track pointer-events-none"
                :class="[
                  tearPhase === 'cut' && 'is-auto-slicing',
                  (tearPhase === 'surge' || tearPhase === 'burst') && 'is-done',
                ]"
                aria-hidden="true"
              >
                <span
                  class="cpos-scissor-runner"
                  :class="isDraggingSeal && 'is-snapping'"
                  :style="scissorRunnerStyle"
                >
                  ✂
                </span>
              </div>

              <!-- Top Foil Tear Strip (Draggable Left-to-Right to Slice Open!) -->
              <div
                class="cpos-pack-cap"
                :style="capDragStyle"
                @pointerdown.stop="onSealPointerDown"
                @pointermove.stop="onSealPointerMove"
                @pointerup.stop="onSealPointerUp"
                @pointercancel.stop="onSealPointerUp"
              >
                <div class="cpos-crimp-top" aria-hidden="true" />
                <div class="cpos-tear-guide">
                  <span class="cpos-tear-line" />
                  <span class="cpos-tear-chip">{{ t('rewards.cards.packTearStripHint') }}</span>
                  <span class="cpos-tear-line" />
                </div>
              </div>

              <!-- Main Armored Foil Booster Body -->
              <div class="cpos-pack-body">
                <div class="cpos-foil-sheen" aria-hidden="true" />
                <div class="cpos-foil-pattern" aria-hidden="true" />
                <div class="cpos-foil-glare" :style="glareStyle" aria-hidden="true" />
                <!-- Pressurized Inner Color Wash Flooding Pack Shell As It Approaches Explosion -->
                <div
                  v-if="isColorRevealed"
                  class="cpos-inner-pressure pointer-events-none"
                  :class="[`pressure-${highestRarity}`, tearPhase === 'surge' && 'is-max']"
                  aria-hidden="true"
                />

                <div class="relative z-[2] flex h-full flex-col items-center justify-between px-5 py-6 text-center">
                  <div class="flex w-full items-center justify-between text-[10px] font-bold tracking-[0.18em] opacity-85">
                    <span>SUB2 ARCHIVE</span>
                    <span class="rounded-full border border-current/35 bg-black/25 px-2 py-0.5 font-mono">
                      ×{{ Math.max(quantity, items.length) }}
                    </span>
                  </div>

                  <!-- Center Emblem Medallion -->
                  <div class="my-3 flex flex-col items-center">
                    <div class="cpos-pack-emblem">
                      <span class="text-3xl">{{ packSkinMeta.icon }}</span>
                    </div>
                    <div class="mt-4 max-w-[196px] text-base font-extrabold leading-snug tracking-tight text-white drop-shadow">
                      {{ packSkinMeta.title }}
                    </div>
                    <div
                      v-if="packType === 'series' && seriesLabel"
                      class="mt-1 rounded-full border border-white/25 bg-black/25 px-3 py-0.5 text-[11px] font-semibold text-indigo-100"
                    >
                      {{ seriesLabel }}
                    </div>
                    <div class="mt-2 max-w-[190px] text-[11px] leading-snug text-white/80">
                      {{ packSkinMeta.tagline }}
                    </div>
                  </div>

                  <!-- Bottom Foil Seal -->
                  <div class="w-full border-t border-white/20 pt-3">
                    <div class="flex items-center justify-between font-mono text-[10px] uppercase tracking-[0.16em] text-white/75">
                      <span>{{ packSkinMeta.edition }}</span>
                      <span>3% ✦ HOLO</span>
                    </div>
                  </div>
                </div>

                <div class="cpos-crimp-bottom" aria-hidden="true" />
              </div>
            </button>
          </div>

          <!-- Action Controls: Cut Open Pack OR Skip Cut & Slam All Cards -->
          <div class="mt-8 flex flex-col items-center gap-2.5">
            <div class="flex flex-wrap items-center justify-center gap-2.5">
              <button
                type="button"
                data-test="pack-tear-action-btn"
                class="inline-flex items-center gap-2 rounded-2xl bg-gradient-to-r from-amber-400 via-amber-500 to-orange-500 px-7 py-2.5 text-sm font-extrabold text-slate-950 shadow-lg shadow-amber-500/25 transition-all hover:scale-[1.03] hover:brightness-105 disabled:opacity-60"
                :disabled="stage === 'tearing'"
                @click="triggerTear"
              >
                <span aria-hidden="true">✂</span>
                <span>{{ stage === 'tearing' ? t('rewards.cards.packCuttingLabel') : t('rewards.cards.packCutBtn') }}</span>
              </button>

              <button
                type="button"
                data-test="pack-quick-slam-btn"
                class="inline-flex items-center gap-1.5 rounded-2xl border border-white/20 bg-white/10 px-4 py-2.5 text-xs font-bold text-slate-100 transition-all hover:bg-white/20 disabled:opacity-45"
                :disabled="stage === 'tearing'"
                @click="startCardSlamCascade"
              >
                <span aria-hidden="true">⚡</span>
                <span>
                  {{
                    items.length > 1
                      ? t('rewards.cards.packQuickSlamBtn', { count: items.length })
                      : t('rewards.cards.packQuickSlamOneBtn')
                  }}
                </span>
              </button>
            </div>
            <p class="text-[11.5px] text-slate-400">
              {{ t('rewards.cards.packLockedHint') }}
              <template v-if="items.length > 1"> · {{ t('rewards.cards.packSummaryTotal', { count: items.length }) }}</template>
            </p>
          </div>
        </div>

        <!-- ==================== STAGE 2: VELVET MAT REVEAL (FLIP OR HEAVY SLAM CASCADE) ==================== -->
        <div
          v-else
          class="relative z-10 flex-1 overflow-y-auto px-5 py-6 sm:px-6"
          data-test="pack-stage-reveal"
        >
          <div
            class="mx-auto grid gap-4"
            :class="revealGridClass"
          >
            <div
              v-for="(drop, idx) in items"
              :key="`${drop.event_id}-${idx}`"
              class="cpos-card-slot relative flex flex-col items-center gap-2"
              :class="[
                revealStyle === 'slam' && !slammedIndices.includes(idx) && 'is-slot-awaiting',
                revealStyle === 'slam' && slammedIndices.includes(idx) && 'is-drop-slammed',
                revealStyle === 'slam' && justBurstIndices.includes(idx) && `is-drop-tier-${rarityOf(drop.card_id)}`,
                revealStyle === 'burst-direct' && 'is-burst-emerge',
                revealStyle === 'burst-direct' && `is-burst-emerge-${rarityOf(drop.card_id)}`,
                revealStyle === 'flip' && justBurstIndices.includes(idx) && `is-burst-${rarityOf(drop.card_id)}`,
                revealStyle === 'flip' && justBurstIndices.includes(idx) && (rarityOf(drop.card_id) === 'legendary' || rarityOf(drop.card_id) === 'mythic') && `is-slam-${rarityOf(drop.card_id)}`,
              ]"
              :style="{ '--deal-delay': revealStyle === 'flip' ? `${Math.min(idx, 9) * 65}ms` : '0ms' }"
            >
              <!-- Per-Card Sky-Piercing Light Pillar on SSR Gold / MYTHIC Reveal -->
              <div
                v-if="justBurstIndices.includes(idx) && (rarityOf(drop.card_id) === 'legendary' || rarityOf(drop.card_id) === 'mythic')"
                class="cpos-card-pillar pointer-events-none"
                :class="`card-pillar-${rarityOf(drop.card_id)}`"
                aria-hidden="true"
              />

              <!-- Per-Card Rarity Reveal Burst FX (Sunburst Rays + Shockwave + Particles) -->
              <div
                v-if="justBurstIndices.includes(idx)"
                class="cpos-card-fx pointer-events-none"
                :class="`fx-${rarityOf(drop.card_id)}`"
                aria-hidden="true"
              >
                <span class="cpos-fx-ring" />
                <span v-if="isHighRarity(rarityOf(drop.card_id))" class="cpos-fx-rays" />
                <span
                  v-for="sp in cardBurstParticles(rarityOf(drop.card_id))"
                  :key="sp.id"
                  class="cpos-fx-particle"
                  :style="{
                    '--a': `${sp.angle}deg`,
                    '--d': `${sp.dist}px`,
                    '--s': `${sp.size}px`,
                  }"
                />
              </div>

              <!-- Rarity Callout Ribbon (Floats Above Flipped/Slammed SR/SSR/MYTHIC Card) -->
              <div
                v-if="justBurstIndices.includes(idx) && rarityBannerText(rarityOf(drop.card_id))"
                class="cpos-rarity-callout pointer-events-none"
                :class="`callout-${rarityOf(drop.card_id)}`"
              >
                {{ rarityBannerText(rarityOf(drop.card_id)) }}
              </div>

              <!-- 3D Flip / Direct Burst / Heavy Slam Wrapper -->
              <div
                class="cpos-flip-scene"
                :class="[
                  isCardRevealed(idx) && 'is-flipped',
                  (revealStyle === 'slam' || revealStyle === 'burst-direct') && 'is-slam-mode',
                  `rarity-aura-${rarityOf(drop.card_id)}`,
                  drop.is_holo && isCardRevealed(idx) && 'is-holo-revealed',
                ]"
                :data-test="`pack-reveal-card-${idx}`"
                @click="handleCardSlotClick(idx, drop.card_id)"
              >
                <div class="cpos-flip-inner">
                  <!-- Face-Down Ornate Collector Card Back -->
                  <div class="cpos-face cpos-face-back">
                    <div class="cpos-back-rim-glow" :class="`rim-${rarityOf(drop.card_id)}`" aria-hidden="true" />
                    <div class="cpos-back-frame">
                      <div class="cpos-back-orb" :class="`orb-${rarityOf(drop.card_id)}`">
                        <span class="text-xl">{{ raritySymbol(rarityOf(drop.card_id)) }}</span>
                      </div>
                      <span class="mt-3 font-mono text-[10px] font-bold uppercase tracking-[0.22em] text-amber-200/80">
                        SUB2 ARCHIVE
                      </span>
                      <span class="mt-1.5 rounded-full border border-white/15 bg-white/10 px-2.5 py-0.5 text-[10px] font-semibold text-white/85">
                        {{ t('rewards.cards.packTapToFlip') }}
                      </span>
                    </div>
                  </div>

                  <!-- Face-Up Revealed Collectible Card -->
                  <div class="cpos-face cpos-face-front">
                    <CollectibleCard
                      v-if="catalogById[drop.card_id]"
                      :card="catalogById[drop.card_id]"
                      :owned="true"
                      :is-holo="drop.is_holo"
                      :is-new="drop.is_new"
                      :count="1"
                      :assets-base-url="assetsBaseUrl"
                      :compact="true"
                      :eager="true"
                    />
                    <span
                      v-if="drop.is_holo && justBurstIndices.includes(idx)"
                      class="cpos-holo-flash-sweep pointer-events-none"
                      aria-hidden="true"
                    />
                  </div>
                </div>
              </div>

              <!-- Post-Flip Badges -->
              <div class="min-h-[20px] text-center text-[11px]">
                <template v-if="isCardRevealed(idx)">
                  <span
                    v-if="drop.is_new"
                    class="mr-1 inline-flex rounded bg-emerald-500/20 px-1.5 py-0.5 text-[10px] font-bold text-emerald-300"
                  >
                    NEW
                  </span>
                  <span
                    v-if="drop.is_new_holo || drop.is_holo"
                    class="mr-1 inline-flex rounded bg-amber-500/20 px-1.5 py-0.5 text-[10px] font-bold text-amber-200"
                  >
                    ✦ HOLO
                  </span>
                  <span
                    v-if="drop.shards_awarded > 0"
                    class="font-mono font-semibold text-amber-300"
                  >
                    +{{ drop.shards_awarded }} 💎
                  </span>
                </template>
                <span v-else-if="revealStyle !== 'slam'" class="text-[10.5px]" :class="rarityHintColorClass(rarityOf(drop.card_id))">
                  {{ rarityHintLabel(rarityOf(drop.card_id)) }}
                </span>
              </div>
            </div>
          </div>

          <!-- Summary & Continuous Pack Opening Footer Bar -->
          <div class="mt-6 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-white/10 bg-white/[0.04] px-4 py-3 text-xs">
            <div class="flex flex-wrap items-center gap-3 text-slate-300">
              <span class="font-semibold text-white">
                {{ t('rewards.cards.packSummaryTotal', { count: items.length }) }}
              </span>
              <span v-if="summaryNewCount > 0" class="text-emerald-300">
                +{{ summaryNewCount }} NEW
              </span>
              <span v-if="summaryHoloCount > 0" class="text-amber-300">
                ✦ {{ summaryHoloCount }} HOLO
              </span>
              <span v-if="summaryShards > 0" class="font-mono text-amber-200">
                +{{ summaryShards }} 💎
              </span>
            </div>

            <div class="flex flex-wrap items-center gap-2">
              <template v-if="mode === 'pack' && canOpenNext">
                <button
                  type="button"
                  data-test="pack-open-next-btn"
                  class="inline-flex items-center gap-1.5 rounded-xl bg-gradient-to-r from-amber-400 via-amber-500 to-orange-500 px-3.5 py-1.5 font-extrabold text-slate-950 shadow-sm shadow-amber-500/25 transition-all hover:brightness-105 disabled:opacity-50"
                  :disabled="openingNext || slamCascadeActive"
                  @click="emit('open-next')"
                >
                  <span>📦 {{ t('rewards.cards.packNextBtn') }}</span>
                  <span v-if="nextPackCostLabel" class="rounded bg-black/15 px-1.5 py-0.5 font-mono text-[10px]">
                    {{ nextPackCostLabel }}
                  </span>
                </button>
                <button
                  type="button"
                  data-test="pack-quick-next-btn"
                  class="inline-flex items-center gap-1 rounded-xl border border-amber-400/45 bg-amber-500/15 px-3 py-1.5 font-bold text-amber-200 transition-colors hover:bg-amber-500/25 disabled:opacity-50"
                  :disabled="openingNext || slamCascadeActive"
                  @click="emit('open-next-fast')"
                >
                  <span>⚡ {{ t('rewards.cards.packQuickNextBtn') }}</span>
                </button>
                <button
                  v-if="packType === 'gift' && remainingGiftPacks >= 2"
                  type="button"
                  data-test="pack-open-all-gifts-btn"
                  class="inline-flex items-center gap-1 rounded-xl border border-fuchsia-400/50 bg-fuchsia-500/20 px-3 py-1.5 font-bold text-fuchsia-200 transition-colors hover:bg-fuchsia-500/30 disabled:opacity-50"
                  :disabled="openingNext || slamCascadeActive"
                  @click="emit('open-all-gifts')"
                >
                  <span>🔥 {{ t('rewards.cards.packOpenAllGiftsBtn', { count: Math.min(remainingGiftPacks, maxOpenQuantity) }) }}</span>
                </button>
              </template>
              <button
                v-if="mode === 'pack'"
                type="button"
                data-test="pack-open-another-btn"
                class="rounded-xl border border-white/15 bg-white/10 px-3 py-1.5 font-semibold text-slate-100 transition-colors hover:bg-white/20"
                @click="emit('open-shop')"
              >
                🎴 {{ canOpenNext ? t('rewards.cards.packSwitchShopBtn') : t('rewards.cards.packOpenMoreBtn') }}
              </button>
              <button
                type="button"
                class="rounded-xl bg-white px-4 py-1.5 font-bold text-slate-900 transition-colors hover:bg-slate-100"
                @click="emit('close')"
              >
                {{ t('rewards.cards.packBackToAlbumBtn') }}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Dedicated Borderless Floating -> Spatial Map-Into-Card Mythic Cutscene on First Pull -->
    <MythicCutsceneOverlay
      :open="Boolean(activeCutsceneCard)"
      :card="activeCutsceneCard"
      :assets-base-url="assetsBaseUrl"
      :run-key="cutsceneRunKey"
      :get-target-rect="getCutsceneTargetRect"
      @done="clearActiveCutscene"
      @error="clearActiveCutscene"
    />
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CollectibleCard from '@/components/rewards/CollectibleCard.vue'
import MythicCutsceneOverlay from '@/components/rewards/MythicCutsceneOverlay.vue'
import { hasCardIntroVideo } from '@/utils/cardAssets'
import { createPackFxEngine, playCardRevealSfx, playPackTearSfx, type PackFxEngine } from '@/utils/packFx'
import type { CardCatalogItem, CardDropResult, CardPackType, CardRarity } from '@/types/rewards'

const SFX_MUTE_STORAGE_KEY = 'sub2api:pack-sfx-muted'

function readSavedSfxMuted(): boolean {
  try {
    return typeof window !== 'undefined' && window.localStorage?.getItem(SFX_MUTE_STORAGE_KEY) === '1'
  } catch {
    return false
  }
}

export type PackRevealItem = Pick<
  CardDropResult,
  'event_id' | 'card_id' | 'is_new' | 'is_holo' | 'is_new_holo' | 'shards_awarded'
>

const RARITY_RANK: Record<CardRarity, number> = {
  common: 0,
  rare: 1,
  epic: 2,
  legendary: 3,
  mythic: 4,
}

const props = withDefaults(
  defineProps<{
    open: boolean
    mode?: 'pack' | 'replay'
    packType?: CardPackType
    seriesLabel?: string
    quantity?: number
    items: PackRevealItem[]
    catalogById: Record<string, CardCatalogItem>
    assetsBaseUrl?: string
    initialStage?: 'sealed' | 'reveal'
    initialAllRevealed?: boolean
    packSequence?: number
    fastOpen?: boolean
    canOpenNext?: boolean
    nextPackCostLabel?: string
    openingNext?: boolean
    remainingGiftPacks?: number
    maxOpenQuantity?: number
  }>(),
  {
    mode: 'pack',
    packType: 'all',
    seriesLabel: '',
    quantity: 1,
    assetsBaseUrl: '',
    initialStage: undefined,
    initialAllRevealed: false,
    packSequence: 0,
    fastOpen: false,
    canOpenNext: false,
    nextPackCostLabel: '',
    openingNext: false,
    remainingGiftPacks: 0,
    maxOpenQuantity: 10,
  },
)

const emit = defineEmits<{
  close: []
  inspect: [cardId: string]
  'open-shop': []
  'open-next': []
  'open-next-fast': []
  'open-all-gifts': []
}>()

const { t } = useI18n()

const shellRef = ref<HTMLElement | null>(null)
const fxCanvasRef = ref<HTMLCanvasElement | null>(null)
const packTriggerRef = ref<HTMLElement | null>(null)

const stage = ref<'sealed' | 'tearing' | 'reveal'>('sealed')
const tearPhase = ref<'idle' | 'cut' | 'surge' | 'burst'>('idle')
const revealStyle = ref<'flip' | 'slam' | 'burst-direct'>('flip')
const revealedIndices = ref<number[]>([])
const slammedIndices = ref<number[]>([])
const slamCascadeActive = ref(false)
const justBurstIndices = ref<number[]>([])
const activeCutsceneCard = ref<CardCatalogItem | null>(null)
const activeCutsceneIdx = ref(-1)
const cutsceneRunKey = ref(0)
const playedCutsceneCardIds = new Set<string>()

function clearActiveCutscene() {
  activeCutsceneCard.value = null
  activeCutsceneIdx.value = -1
}

function getCutsceneTargetRect(): DOMRect | null {
  if (activeCutsceneIdx.value < 0) return null
  const el = shellRef.value?.querySelector(`[data-test="pack-reveal-card-${activeCutsceneIdx.value}"]`) as HTMLElement | null
  if (!el) return null
  const artWrap = (el.querySelector('.cc-art-wrap') as HTMLElement | null) || el
  return artWrap.getBoundingClientRect()
}

const windowSlamming = ref(false)
const packSlamming = ref(false)
const tableImpactPulse = ref(false)
const stageShake = ref<'slam' | 'slam-sm' | 'epic' | 'legendary' | 'mythic' | ''>('')
const stageFlash = ref<'common' | 'rare' | 'epic' | 'legendary' | 'mythic' | ''>('')
const stagePillar = ref<'common' | 'rare' | 'epic' | 'legendary' | 'mythic' | ''>('')
const sfxMuted = ref<boolean>(readSavedSfxMuted())

// Interactive 3D Tilt & Scissor Drag-to-Cut State
const tiltX = ref(0)
const tiltY = ref(0)
const glareX = ref(50)
const glareY = ref(50)
const isDraggingSeal = ref(false)
const tearProgress = ref(0)
let dragStartX = 0
let lastSprayProgress = 0
let suppressNextPackClick = false

let fxEngine: PackFxEngine | null = null
let tearTimer: number | null = null
const activeTimers: number[] = []

const tearParticles = Array.from({ length: 18 }, (_, idx) => ({
  id: idx,
  angle: idx * 20 + (idx % 2 === 0 ? 5 : -5),
  dist: 130 + (idx % 3) * 48,
  size: 5 + (idx % 4) * 2.6,
  delay: (idx % 4) * 28,
}))

function toggleSfxMute() {
  sfxMuted.value = !sfxMuted.value
  try {
    window.localStorage?.setItem(SFX_MUTE_STORAGE_KEY, sfxMuted.value ? '1' : '0')
  } catch {
    // ignore storage quota/privacy failures
  }
}

function mountFxEngine() {
  if (fxEngine) {
    fxEngine.destroy()
    fxEngine = null
  }
  if (fxCanvasRef.value && !prefersReducedMotion()) {
    fxEngine = createPackFxEngine(fxCanvasRef.value)
  }
}

function destroyFxEngine() {
  if (fxEngine) {
    fxEngine.destroy()
    fxEngine = null
  }
}

function getShellCenter(targetEl?: HTMLElement | null): { x: number; y: number } {
  const shell = shellRef.value
  if (!shell) return { x: 420, y: 280 }
  const sRect = shell.getBoundingClientRect()
  if (targetEl) {
    // Walk layout offsets up to shell so in-flight CSS transform animations (e.g. drop-slam from Y=-240px)
    // never pull the Canvas shockwave/spark epicenter upward into mid-air!
    let x = targetEl.offsetWidth / 2
    let y = targetEl.offsetHeight / 2
    let cur: HTMLElement | null = targetEl
    let reachedShell = false
    while (cur && cur !== shell) {
      x += cur.offsetLeft - (cur.scrollLeft || 0)
      y += cur.offsetTop - (cur.scrollTop || 0)
      const next = cur.offsetParent as HTMLElement | null
      if (next === shell) {
        reachedShell = true
        break
      }
      cur = next
    }
    if (reachedShell && targetEl.offsetWidth > 0 && targetEl.offsetHeight > 0) {
      return { x, y }
    }
    const tRect = targetEl.getBoundingClientRect()
    if (tRect.width > 0 && tRect.height > 0) {
      return {
        x: tRect.left - sRect.left + tRect.width / 2,
        y: tRect.top - sRect.top + tRect.height / 2,
      }
    }
  }
  return { x: sRect.width / 2, y: sRect.height * 0.5 }
}

function trackTimer(id: number) {
  activeTimers.push(id)
}

function clearAllTimers() {
  if (tearTimer !== null) {
    window.clearTimeout(tearTimer)
    tearTimer = null
  }
  while (activeTimers.length > 0) {
    const id = activeTimers.pop()
    if (id !== undefined) window.clearTimeout(id)
  }
}

function triggerShake(level: 'slam' | 'slam-sm' | 'epic' | 'legendary' | 'mythic', durationMs: number) {
  if (prefersReducedMotion()) return
  stageShake.value = ''
  void nextTick(() => {
    stageShake.value = level
  })
  trackTimer(window.setTimeout(() => {
    if (stageShake.value === level) stageShake.value = ''
  }, durationMs))
}

function triggerPackDropSlam() {
  if (prefersReducedMotion()) return
  windowSlamming.value = false
  packSlamming.value = false
  tableImpactPulse.value = false
  void nextTick(() => {
    windowSlamming.value = true
    packSlamming.value = true
  })
  // Impact frame when heavy pack slams onto the center stage (~170ms)
  trackTimer(window.setTimeout(() => {
    if (stage.value !== 'sealed') return
    tableImpactPulse.value = true
    triggerShake('slam', 360)
    const center = getShellCenter(packTriggerRef.value)
    fxEngine?.slam(center.x, center.y + 34, 'pack')
  }, 170))
  trackTimer(window.setTimeout(() => {
    windowSlamming.value = false
    packSlamming.value = false
  }, 460))
  trackTimer(window.setTimeout(() => {
    tableImpactPulse.value = false
  }, 640))
}

function resetForOpen() {
  clearAllTimers()
  fxEngine?.clear()
  tiltX.value = 0
  tiltY.value = 0
  tearProgress.value = 0
  lastSprayProgress = 0
  tearPhase.value = 'idle'
  revealStyle.value = 'flip'
  slamCascadeActive.value = false
  slammedIndices.value = []
  isDraggingSeal.value = false
  justBurstIndices.value = []
  activeCutsceneCard.value = null
  playedCutsceneCardIds.clear()
  stageShake.value = ''
  stageFlash.value = ''
  stagePillar.value = ''
  windowSlamming.value = false
  packSlamming.value = false
  tableImpactPulse.value = false

  if (props.mode === 'pack' && props.fastOpen && !props.initialStage) {
    // Fast-open next pack: skip cutting and immediately slam cards one by one!
    stage.value = 'reveal'
    revealedIndices.value = []
    void nextTick(() => {
      if (props.open) {
        mountFxEngine()
        startCardSlamCascade()
      }
    })
    return
  }

  if (props.initialStage) {
    stage.value = props.initialStage
  } else {
    stage.value = props.mode === 'pack' ? 'sealed' : 'reveal'
  }
  if (props.initialAllRevealed || props.mode === 'replay') {
    revealedIndices.value = props.items.map((_, i) => i)
  } else {
    revealedIndices.value = []
  }

  void nextTick(() => {
    if (!props.open) return
    mountFxEngine()
    if (stage.value === 'sealed') {
      triggerPackDropSlam()
    }
  })
}

watch(
  () => [props.open, props.items, props.mode, props.initialStage, props.initialAllRevealed, props.packSequence, props.fastOpen] as const,
  ([isOpen]) => {
    if (isOpen) {
      resetForOpen()
    } else {
      clearAllTimers()
      destroyFxEngine()
      activeCutsceneCard.value = null
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearAllTimers()
  destroyFxEngine()
})

function rarityOf(cardId: string): CardRarity {
  return props.catalogById[cardId]?.rarity || 'common'
}

function isHighRarity(r: CardRarity): boolean {
  return r === 'epic' || r === 'legendary' || r === 'mythic'
}

function cardBurstParticles(r: CardRarity) {
  const count = r === 'mythic' ? 16 : r === 'legendary' ? 12 : r === 'epic' ? 8 : 6
  const step = 360 / count
  return Array.from({ length: count }, (_, i) => ({
    id: i,
    angle: Math.round(i * step),
    dist: (r === 'mythic' ? 108 : r === 'legendary' ? 96 : 68) + (i % 2) * 18,
    size: r === 'mythic' ? 7 : r === 'legendary' ? 6 : 4.5,
  }))
}

const highestRarity = computed<CardRarity>(() => {
  let best: CardRarity = 'common'
  for (const item of props.items) {
    const r = rarityOf(item.card_id)
    if (RARITY_RANK[r] > RARITY_RANK[best]) best = r
  }
  return best
})

const highestRevealedRarity = computed<CardRarity>(() => {
  let best: CardRarity = 'common'
  for (const idx of revealedIndices.value) {
    const item = props.items[idx]
    if (!item) continue
    const r = rarityOf(item.card_id)
    if (RARITY_RANK[r] > RARITY_RANK[best]) best = r
  }
  return best
})

// Anti-spoiler: pack rarity color ONLY bleeds out once the user begins cutting/slicing the seal!
const isColorRevealed = computed(() => stage.value === 'tearing' || tearProgress.value > 0.04)

const activeAmbientRarity = computed<'sealed' | CardRarity>(() => {
  if (stage.value === 'reveal') return revealedIndices.value.length > 0 ? highestRevealedRarity.value : 'sealed'
  return isColorRevealed.value ? highestRarity.value : 'sealed'
})

const sunburstOpacity = computed(() => {
  if (!isColorRevealed.value) return 0
  if (stage.value === 'tearing') {
    if (tearPhase.value === 'burst') return 1
    if (tearPhase.value === 'surge') return 0.92
    return 0.55
  }
  return Math.min(0.82, tearProgress.value * 1.15)
})

const backglowOpacity = computed(() => {
  if (!isColorRevealed.value) return 0
  if (stage.value === 'tearing') {
    if (tearPhase.value === 'surge' || tearPhase.value === 'burst') return 1
    return 0.72
  }
  return Math.min(0.88, tearProgress.value * 1.3)
})

const seamGlowOpacity = computed(() => {
  if (stage.value === 'tearing') return 1
  if (tearProgress.value > 0.02) return Math.min(1, 0.35 + tearProgress.value * 1.2)
  return 0.14
})

const seamScaleX = computed(() => {
  if (stage.value === 'tearing') {
    return tearPhase.value === 'cut' ? 1.05 : 1.32
  }
  return Math.max(0.08, tearProgress.value)
})

const packInteractiveStyle = computed(() => {
  if (stage.value === 'tearing') return undefined
  if (isDraggingSeal.value && tearProgress.value > 0) {
    // As you drag the scissors across, the pack subtly zooms closer toward the camera!
    const pullZoom = 1 + tearProgress.value * 0.14
    const tilt = -tearProgress.value * 4
    return {
      transform: `scale(${pullZoom.toFixed(3)}) rotateZ(${tilt.toFixed(1)}deg)`,
    }
  }
  return {
    transform: `rotateX(${tiltX.value.toFixed(1)}deg) rotateY(${tiltY.value.toFixed(1)}deg)`,
  }
})

const glareStyle = computed(() => ({
  background: `radial-gradient(circle at ${glareX.value}% ${glareY.value}%, rgba(255,255,255,0.26) 0%, transparent 56%)`,
}))

const scissorRunnerStyle = computed(() => {
  if (stage.value === 'tearing') return undefined
  const pct = Math.min(100, Math.max(0, tearProgress.value * 100))
  return {
    left: `${pct.toFixed(1)}%`,
  }
})

const capDragStyle = computed(() => {
  if (stage.value === 'tearing' || tearProgress.value <= 0) return undefined
  const px = tearProgress.value * 46
  const py = -tearProgress.value * 18
  const rot = tearProgress.value * 13
  return {
    transform: `translate(${px.toFixed(1)}px, ${py.toFixed(1)}px) rotate(${rot.toFixed(1)}deg)`,
    transition: isDraggingSeal.value ? 'none' : 'transform 0.28s cubic-bezier(0.22, 1, 0.36, 1)',
  }
})

function onPackPointerMove(e: PointerEvent) {
  if (stage.value !== 'sealed' || isDraggingSeal.value || prefersReducedMotion()) return
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  const rect = el.getBoundingClientRect()
  const nx = Math.max(-1, Math.min(1, ((e.clientX - rect.left) / rect.width) * 2 - 1))
  const ny = Math.max(-1, Math.min(1, ((e.clientY - rect.top) / rect.height) * 2 - 1))
  tiltY.value = nx * 9
  tiltX.value = -ny * 7
  glareX.value = Math.round(((nx + 1) / 2) * 100)
  glareY.value = Math.round(((ny + 1) / 2) * 100)
}

function onPackPointerLeave() {
  tiltX.value = 0
  tiltY.value = 0
  glareX.value = 50
  glareY.value = 50
}

function onSealPointerDown(e: PointerEvent) {
  if (stage.value !== 'sealed') return
  isDraggingSeal.value = true
  dragStartX = e.clientX
  lastSprayProgress = 0
  ;(e.currentTarget as HTMLElement | null)?.setPointerCapture?.(e.pointerId)
}

function onSealPointerMove(e: PointerEvent) {
  if (!isDraggingSeal.value || stage.value !== 'sealed') return
  const delta = Math.max(0, e.clientX - dragStartX)
  tearProgress.value = Math.min(1, delta / 160)
  if (tearProgress.value - lastSprayProgress >= 0.14 && !prefersReducedMotion()) {
    lastSprayProgress = tearProgress.value
    const center = getShellCenter(packTriggerRef.value)
    fxEngine?.seamSpray(center.x - 95 + tearProgress.value * 190, center.y - 122, 42, highestRarity.value, 0.8 + tearProgress.value)
  }
  if (tearProgress.value >= 0.56) {
    isDraggingSeal.value = false
    suppressNextPackClick = true
    triggerTear()
  }
}

function onSealPointerUp() {
  if (!isDraggingSeal.value) return
  isDraggingSeal.value = false
  if (tearProgress.value >= 0.42) {
    suppressNextPackClick = true
    triggerTear()
  } else {
    if (tearProgress.value > 0.08) {
      suppressNextPackClick = true
    }
    tearProgress.value = 0
    lastSprayProgress = 0
  }
}

function handlePackClick() {
  if (suppressNextPackClick) {
    suppressNextPackClick = false
    return
  }
  triggerTear()
}

const packSkinMeta = computed(() => {
  switch (props.packType) {
    case 'series':
      return {
        icon: '🧭',
        title: t('rewards.cards.packSeriesTitle'),
        tagline: t('rewards.cards.packSeriesDesc'),
        edition: 'SERIES EDITION',
      }
    case 'premium':
      return {
        icon: '👑',
        title: t('rewards.cards.packPremiumTitle'),
        tagline: t('rewards.cards.packPremiumDesc'),
        edition: 'SR+ GUARANTEED',
      }
    case 'gift':
      return {
        icon: '🎁',
        title: t('rewards.cards.packGiftTitle'),
        tagline: t('rewards.cards.packGiftDesc'),
        edition: 'GIFT EDITION',
      }
    default:
      return {
        icon: '✦',
        title: t('rewards.cards.packAllTitle'),
        tagline: t('rewards.cards.packAllDesc'),
        edition: 'STANDARD EDITION',
      }
  }
})

const headerTitle = computed(() => {
  if (props.mode === 'replay') return t('rewards.cards.revealReplayTitle')
  if (stage.value === 'sealed' || stage.value === 'tearing') {
    return `${packSkinMeta.value.title}${props.packType === 'series' && props.seriesLabel ? ` · ${props.seriesLabel}` : ''}`
  }
  return t('rewards.cards.revealTitle')
})

const headerSubtitle = computed(() => {
  if (stage.value === 'sealed' || stage.value === 'tearing') {
    return t('rewards.cards.packStageSealedSubtitle')
  }
  if (!allRevealed.value) {
    return t('rewards.cards.packStageFlipSubtitle', {
      revealed: revealedIndices.value.length,
      total: props.items.length,
    })
  }
  return t('rewards.cards.packStageDoneSubtitle')
})

const revealGridClass = computed(() => {
  const n = props.items.length
  if (n <= 1) return 'max-w-[240px] grid-cols-1'
  if (n === 2) return 'max-w-[490px] grid-cols-2'
  if (n === 3) return 'max-w-[720px] grid-cols-2 sm:grid-cols-3'
  if (n === 4) return 'max-w-[820px] grid-cols-2 sm:grid-cols-4'
  return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-5'
})

const allRevealed = computed(() => props.items.length > 0 && revealedIndices.value.length >= props.items.length)
const summaryNewCount = computed(() => props.items.filter((x) => x.is_new).length)
const summaryHoloCount = computed(() => props.items.filter((x) => x.is_holo || x.is_new_holo).length)
const summaryShards = computed(() => props.items.reduce((acc, x) => acc + (x.shards_awarded || 0), 0))

function isCardRevealed(idx: number): boolean {
  return revealedIndices.value.includes(idx)
}

function raritySymbol(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return '✦'
    case 'legendary':
      return '★'
    case 'epic':
      return '◆'
    case 'rare':
      return '◈'
    default:
      return '◇'
  }
}

function rarityHintLabel(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return t('rewards.cards.packAuraMythic')
    case 'legendary':
      return t('rewards.cards.packAuraLegendary')
    case 'epic':
      return t('rewards.cards.packAuraEpic')
    default:
      return t('rewards.cards.packTapToFlip')
  }
}

function rarityHintColorClass(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return 'font-bold text-fuchsia-300'
    case 'legendary':
      return 'font-bold text-amber-300'
    case 'epic':
      return 'font-semibold text-purple-300'
    case 'rare':
      return 'text-sky-300/90'
    default:
      return 'text-slate-400'
  }
}

function rarityBannerText(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return t('rewards.cards.packBannerMythic')
    case 'legendary':
      return t('rewards.cards.packBannerLegendary')
    case 'epic':
      return t('rewards.cards.packBannerEpic')
    default:
      return ''
  }
}

function maybeTriggerMythicCutscene(item: PackRevealItem, cardIdx: number, delayMs = 0) {
  if (prefersReducedMotion() || !item.is_new) return
  const card = props.catalogById[item.card_id]
  if (!card || !hasCardIntroVideo(card.image_key) || playedCutsceneCardIds.has(card.card_id)) return
  playedCutsceneCardIds.add(card.card_id)
  const trigger = () => {
    if (!props.open) return
    cutsceneRunKey.value += 1
    activeCutsceneIdx.value = cardIdx
    activeCutsceneCard.value = card
  }
  if (delayMs > 0) {
    trackTimer(window.setTimeout(trigger, delayMs))
  } else {
    trigger()
  }
}

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
}

function triggerStageImpact(r: CardRarity, withPillar = false) {
  if (prefersReducedMotion()) return
  stageFlash.value = ''
  void nextTick(() => {
    stageFlash.value = r
  })
  const flashMs = r === 'mythic' ? 760 : r === 'legendary' ? 680 : r === 'epic' ? 500 : 340
  trackTimer(window.setTimeout(() => {
    if (stageFlash.value === r) stageFlash.value = ''
  }, flashMs))

  if (r === 'mythic') {
    triggerShake('mythic', 620)
  } else if (r === 'legendary') {
    triggerShake('legendary', 480)
  } else if (r === 'epic') {
    triggerShake('epic', 320)
  } else {
    triggerShake('slam-sm', 220)
  }

  if (withPillar) {
    stagePillar.value = r
    trackTimer(window.setTimeout(() => {
      if (stagePillar.value === r) stagePillar.value = ''
    }, r === 'mythic' ? 1150 : r === 'legendary' ? 980 : 680))
  }
}

// R6 Alpha-Pack Style 4-Beat Seamless Sequence:
// 0ms -> 300ms: Scissor slices cleanly across seal & rarity color bleeds out
// 300ms -> 820ms: Camera surges inward — pack swells, shakes violently under pressure, leaks pressurized sparks
// 820ms -> 960ms: Foil cap rockets off, pack explodes with overexposure white-gold flash & sky pillar
// 960ms (under peak flash cover): Seamless transition straight to FACE-UP cards (zero awkward card-back flip!):
//   - Single card: emerges face-up directly out of the explosion flash with recoil & pillar!
//   - Multi-card (e.g. 5x / 10x): cascades straight into heavy face-up card slams one by one!
function triggerTear() {
  if (stage.value !== 'sealed') return
  const peakRarity = highestRarity.value
  playPackTearSfx(peakRarity, sfxMuted.value)
  if (prefersReducedMotion()) {
    stage.value = 'reveal'
    revealStyle.value = 'burst-direct'
    revealedIndices.value = props.items.map((_, i) => i)
    slammedIndices.value = props.items.map((_, i) => i)
    return
  }

  stage.value = 'tearing'
  tearPhase.value = 'cut'
  tearProgress.value = 1
  packSlamming.value = false
  windowSlamming.value = false

  // Beat 1: Scissor cut spraying pressurized rarity sparks along the seam
  ;[70, 165, 255].forEach((ms, i) => {
    trackTimer(window.setTimeout(() => {
      if (stage.value !== 'tearing') return
      const center = getShellCenter(packTriggerRef.value)
      fxEngine?.seamSpray(center.x - 85 + i * 85, center.y - 122, 48, peakRarity, 1 + i * 0.25)
    }, ms))
  })

  // Beat 2 (300ms): Camera zoom surge — pack pushes right up against the lens about to blow!
  trackTimer(window.setTimeout(() => {
    if (stage.value !== 'tearing') return
    tearPhase.value = 'surge'
    ;[60, 210, 370].forEach((ms, i) => {
      trackTimer(window.setTimeout(() => {
        if (stage.value !== 'tearing') return
        const center = getShellCenter(packTriggerRef.value)
        fxEngine?.seamSpray(center.x, center.y - 95, 190, peakRarity, 1.35 + i * 0.4)
      }, ms))
    })
  }, 300))

  // Beat 3 (820ms): Full Explosion Apex!
  trackTimer(window.setTimeout(() => {
    if (stage.value !== 'tearing') return
    tearPhase.value = 'burst'
    const center = getShellCenter(packTriggerRef.value)
    fxEngine?.burst(center.x, center.y - 26, peakRarity, 'tear')
    triggerStageImpact(peakRarity, true)
  }, 820))

  // Beat 4 (960ms): Under the peak explosion flash, swap seamlessly straight to FACE-UP cards!
  tearTimer = window.setTimeout(() => {
    tearPhase.value = 'idle'
    if (props.items.length <= 1) {
      stage.value = 'reveal'
      revealStyle.value = 'burst-direct'
      revealedIndices.value = props.items.length === 1 ? [0] : []
      slammedIndices.value = props.items.length === 1 ? [0] : []
      if (props.items.length === 1) {
        const dropItem = props.items[0]
        const r = rarityOf(dropItem.card_id)
        justBurstIndices.value = [0]
        playCardRevealSfx(r, sfxMuted.value)
        maybeTriggerMythicCutscene(dropItem, 0, 0)
        void nextTick(() => {
          const cardEl = shellRef.value?.querySelector('[data-test="pack-reveal-card-0"]') as HTMLElement | null
          const center = getShellCenter(cardEl)
          fxEngine?.slam(center.x, center.y, 'card', r)
          if (r === 'epic' || r === 'legendary' || r === 'mythic') {
            fxEngine?.burst(center.x, center.y, r, 'flip')
          }
        })
        trackTimer(window.setTimeout(() => {
          justBurstIndices.value = justBurstIndices.value.filter((x) => x !== 0)
        }, r === 'mythic' ? 1650 : r === 'legendary' ? 1400 : 950))
      }
    } else {
      // Multi-card pack: burst seamlessly transitions into heavy face-up slams one by one!
      startCardSlamCascade()
    }
  }, 960)
}

// Fast-Open / Skip-Tear Mode: Slam every card down onto the stage one by one with real physical weight!
function startCardSlamCascade() {
  clearAllTimers()
  stage.value = 'reveal'
  tearPhase.value = 'idle'
  revealStyle.value = 'slam'
  revealedIndices.value = []
  slammedIndices.value = []
  justBurstIndices.value = []

  if (props.items.length === 0) return

  if (prefersReducedMotion()) {
    revealedIndices.value = props.items.map((_, i) => i)
    slammedIndices.value = props.items.map((_, i) => i)
    slamCascadeActive.value = false
    return
  }

  slamCascadeActive.value = true
  // Order low -> high rarity so SSR Gold / MYTHIC lands last as a thunderous finale!
  const ordered = props.items
    .map((_, idx) => idx)
    .sort((a, b) => RARITY_RANK[rarityOf(props.items[a].card_id)] - RARITY_RANK[rarityOf(props.items[b].card_id)])

  let delayAcc = 90
  ordered.forEach((cardIdx, order) => {
    const item = props.items[cardIdx]
    const r = rarityOf(item.card_id)
    if (order > 0) {
      const isClimax = (r === 'legendary' || r === 'mythic') && order === ordered.length - 1 && ordered.length >= 2
      delayAcc += isClimax ? 360 : 210
    }
    const dropAt = delayAcc
    trackTimer(window.setTimeout(() => {
      if (!slammedIndices.value.includes(cardIdx)) {
        slammedIndices.value = [...slammedIndices.value, cardIdx]
      }
      if (!revealedIndices.value.includes(cardIdx)) {
        revealedIndices.value = [...revealedIndices.value, cardIdx]
      }
      playCardRevealSfx(r, sfxMuted.value)

      // Impact hit frame (~85ms after card drops from above)
      trackTimer(window.setTimeout(() => {
        justBurstIndices.value = [...justBurstIndices.value.filter((x) => x !== cardIdx), cardIdx]
        triggerStageImpact(r, false)
        const cardEl = shellRef.value?.querySelector(`[data-test="pack-reveal-card-${cardIdx}"]`) as HTMLElement | null
        const center = getShellCenter(cardEl)
        fxEngine?.slam(center.x, center.y, 'card', r)
        if (r === 'epic' || r === 'legendary' || r === 'mythic') {
          fxEngine?.burst(center.x, center.y, r, 'flip')
        }
        maybeTriggerMythicCutscene(item, cardIdx, 220)
        trackTimer(window.setTimeout(() => {
          justBurstIndices.value = justBurstIndices.value.filter((x) => x !== cardIdx)
        }, r === 'mythic' ? 1650 : r === 'legendary' ? 1400 : 880))
      }, 85))

      if (order === ordered.length - 1) {
        trackTimer(window.setTimeout(() => {
          slamCascadeActive.value = false
        }, 380))
      }
    }, dropAt))
  })
}

function revealSingleCard(idx: number) {
  if (revealedIndices.value.includes(idx)) return
  revealedIndices.value = [...revealedIndices.value, idx]
  const item = props.items[idx]
  if (!item) return
  const r = rarityOf(item.card_id)
  playCardRevealSfx(r, sfxMuted.value)
  if (!prefersReducedMotion()) {
    justBurstIndices.value = [...justBurstIndices.value.filter((x) => x !== idx), idx]
    triggerStageImpact(r, false)
    const cardEl = shellRef.value?.querySelector(`[data-test="pack-reveal-card-${idx}"]`) as HTMLElement | null
    const center = getShellCenter(cardEl)
    fxEngine?.slam(center.x, center.y, 'card', r)
    fxEngine?.burst(center.x, center.y, r, 'flip')
    trackTimer(window.setTimeout(() => {
      justBurstIndices.value = justBurstIndices.value.filter((x) => x !== idx)
    }, r === 'mythic' ? 1650 : r === 'legendary' ? 1400 : 950))
  }
}

function revealAllCards() {
  clearAllTimers()
  const unflipped: number[] = []
  props.items.forEach((_, idx) => {
    if (!revealedIndices.value.includes(idx)) unflipped.push(idx)
  })
  if (prefersReducedMotion() || unflipped.length <= 1) {
    unflipped.forEach((idx) => revealSingleCard(idx))
    return
  }
  const ordered = [...unflipped].sort((a, b) => {
    const ra = RARITY_RANK[rarityOf(props.items[a].card_id)]
    const rb = RARITY_RANK[rarityOf(props.items[b].card_id)]
    return ra - rb
  })
  let delayAcc = 0
  ordered.forEach((cardIdx, order) => {
    if (order > 0) {
      const r = rarityOf(props.items[cardIdx].card_id)
      const isClimaxLast = ordered.length >= 3 && order === ordered.length - 1 && (r === 'legendary' || r === 'mythic')
      delayAcc += isClimaxLast ? 310 : 135
    }
    const id = window.setTimeout(() => {
      revealSingleCard(cardIdx)
    }, delayAcc)
    trackTimer(id)
  })
}

function handleCardSlotClick(idx: number, cardId: string) {
  if (revealStyle.value === 'slam' && !slammedIndices.value.includes(idx)) return
  if (!isCardRevealed(idx)) {
    revealSingleCard(idx)
  } else {
    emit('inspect', cardId)
  }
}

function handleBackdropClose() {
  if (stage.value === 'tearing' || slamCascadeActive.value) return
  emit('close')
}
</script>

<style scoped>
/* ==================== HEAVY STAGE & WINDOW SLAM / SHAKE PHYSICS ==================== */
.cpos-shell.is-window-slam {
  animation: cpos-window-drop 0.34s cubic-bezier(0.16, 1, 0.3, 1);
}
.cpos-shell.is-shaking-slam {
  animation: cpos-shake-slam 0.34s cubic-bezier(0.22, 1, 0.36, 1);
}
.cpos-shell.is-shaking-slam-sm {
  animation: cpos-shake-slam-sm 0.22s cubic-bezier(0.22, 1, 0.36, 1);
}
.cpos-shell.is-shaking-epic {
  animation: cpos-shake-xs 0.3s cubic-bezier(0.36, 0.07, 0.19, 0.97);
}
.cpos-shell.is-shaking-legendary {
  animation: cpos-shake-sm 0.48s cubic-bezier(0.36, 0.07, 0.19, 0.97);
}
.cpos-shell.is-shaking-mythic {
  animation: cpos-shake-lg 0.62s cubic-bezier(0.36, 0.07, 0.19, 0.97);
}

/* ==================== AMBIENT & ANTI-SPOILER SEALED AURA ==================== */
.cpos-aura {
  position: absolute;
  inset: -20%;
  opacity: 0.48;
  background: radial-gradient(circle at 50% 42%, rgba(148, 163, 184, 0.14), transparent 62%);
  transition: background 0.35s ease, opacity 0.35s ease;
}
.cpos-aura.aura-sealed {
  opacity: 0.35;
  background: radial-gradient(circle at 50% 42%, rgba(100, 116, 139, 0.16), transparent 60%);
}
.cpos-aura.aura-common {
  opacity: 0.52;
  background: radial-gradient(circle at 50% 42%, rgba(241, 245, 249, 0.24), transparent 64%);
}
.cpos-aura.aura-rare {
  opacity: 0.62;
  background: radial-gradient(circle at 50% 42%, rgba(56, 189, 248, 0.34), transparent 64%);
}
.cpos-aura.aura-epic {
  opacity: 0.68;
  background: radial-gradient(circle at 50% 42%, rgba(168, 85, 247, 0.42), transparent 64%);
}
.cpos-aura.aura-legendary {
  opacity: 0.78;
  background: radial-gradient(circle at 50% 42%, rgba(245, 158, 11, 0.48), rgba(251, 146, 60, 0.18) 42%, transparent 68%);
}
.cpos-aura.aura-mythic {
  opacity: 0.84;
  background: radial-gradient(circle at 50% 42%, rgba(232, 121, 249, 0.46), rgba(56, 189, 248, 0.32) 38%, rgba(251, 191, 36, 0.18) 58%, transparent 72%);
}

/* Camera Surge Vignette (Darkens Corners While Pack Swells Toward Camera) */
.cpos-surge-vignette {
  position: absolute;
  inset: 0;
  z-index: 14;
  background: radial-gradient(circle at 50% 48%, transparent 26%, rgba(2, 6, 23, 0.68) 78%, rgba(2, 6, 23, 0.92) 100%);
  box-shadow: inset 0 0 90px var(--vig-color, rgba(226, 232, 240, 0.2));
  transition: box-shadow 0.28s ease;
}
.cpos-surge-vignette.is-peak {
  animation: cpos-vignette-pulse 0.24s ease-in-out infinite alternate;
}
.cpos-surge-vignette.vignette-common { --vig-color: rgba(248, 250, 252, 0.34); }
.cpos-surge-vignette.vignette-rare { --vig-color: rgba(56, 189, 248, 0.48); }
.cpos-surge-vignette.vignette-epic { --vig-color: rgba(192, 132, 252, 0.56); }
.cpos-surge-vignette.vignette-legendary { --vig-color: rgba(251, 191, 36, 0.68); }
.cpos-surge-vignette.vignette-mythic { --vig-color: rgba(232, 121, 249, 0.72); }

/* ==================== SKY-PIERCING STAGE LIGHT PILLAR ==================== */
.cpos-stage-pillar {
  position: absolute;
  inset: 0;
  z-index: 18;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  animation: cpos-pillar-life 0.96s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
.cpos-stage-pillar.pillar-common {
  --pillar-outer: rgba(226, 232, 240, 0.42);
  --pillar-mid: rgba(255, 255, 255, 0.75);
  animation-duration: 0.62s;
}
.cpos-stage-pillar.pillar-rare {
  --pillar-outer: rgba(56, 189, 248, 0.58);
  --pillar-mid: rgba(186, 230, 253, 0.88);
  animation-duration: 0.72s;
}
.cpos-stage-pillar.pillar-epic {
  --pillar-outer: rgba(168, 85, 247, 0.68);
  --pillar-mid: rgba(216, 180, 254, 0.9);
}
.cpos-stage-pillar.pillar-legendary {
  --pillar-outer: rgba(245, 158, 11, 0.82);
  --pillar-mid: rgba(254, 240, 138, 0.96);
}
.cpos-stage-pillar.pillar-mythic {
  --pillar-outer: rgba(232, 121, 249, 0.86);
  --pillar-mid: rgba(103, 232, 249, 0.96);
  animation-duration: 1.12s;
}

.cpos-pillar-beam {
  position: absolute;
  top: -10%;
  bottom: -10%;
  width: 240px;
  background: linear-gradient(
    90deg,
    transparent 0%,
    var(--pillar-outer) 26%,
    var(--pillar-mid) 50%,
    var(--pillar-outer) 74%,
    transparent 100%
  );
  filter: blur(14px);
  animation: cpos-pillar-expand 0.9s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

.cpos-pillar-core {
  position: absolute;
  top: -10%;
  bottom: -10%;
  width: 60px;
  background: linear-gradient(
    90deg,
    transparent 0%,
    rgba(255, 255, 255, 0.92) 44%,
    #ffffff 50%,
    rgba(255, 255, 255, 0.92) 56%,
    transparent 100%
  );
  filter: blur(4px);
  animation: cpos-pillar-core 0.84s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

.cpos-pillar-flare {
  position: absolute;
  width: 480px;
  height: 98px;
  border-radius: 9999px;
  background: radial-gradient(ellipse at center, #ffffff 0%, var(--pillar-mid) 36%, transparent 72%);
  filter: blur(10px);
  animation: cpos-flare-stretch 0.64s ease-out forwards;
}

.cpos-stage-flash {
  position: absolute;
  inset: 0;
  z-index: 30;
  animation: cpos-veil-flash 0.68s ease-out forwards;
}
.cpos-stage-flash.flash-common {
  background: radial-gradient(circle at 50% 45%, rgba(255, 255, 255, 0.3), transparent 68%);
  animation-duration: 0.35s;
}
.cpos-stage-flash.flash-rare {
  background: radial-gradient(circle at 50% 45%, rgba(125, 211, 252, 0.32), transparent 70%);
  animation-duration: 0.42s;
}
.cpos-stage-flash.flash-epic {
  background: radial-gradient(circle at 50% 45%, rgba(192, 132, 252, 0.34), transparent 72%);
}
.cpos-stage-flash.flash-legendary {
  background: radial-gradient(circle at 50% 45%, rgba(255, 251, 235, 0.56), rgba(251, 191, 36, 0.28) 44%, transparent 78%);
}
.cpos-stage-flash.flash-mythic {
  background: radial-gradient(circle at 50% 45%, rgba(255, 255, 255, 0.62), rgba(232, 121, 249, 0.34) 36%, rgba(56, 189, 248, 0.26) 58%, transparent 80%);
}

.cpos-tear-climax-banner {
  position: absolute;
  top: 28px;
  left: 50%;
  z-index: 32;
  transform: translateX(-50%);
  white-space: nowrap;
  border-radius: 9999px;
  padding: 6px 22px;
  font-size: 13.5px;
  font-weight: 900;
  letter-spacing: 0.14em;
  text-transform: uppercase;
  animation: cpos-climax-banner 0.85s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
.cpos-tear-climax-banner.climax-legendary {
  background: linear-gradient(90deg, #b45309, #fbbf24 35%, #fef08a 52%, #f59e0b 75%, #b45309);
  color: #1c1204;
  border: 1.5px solid #fffbeb;
  box-shadow: 0 0 38px rgba(251, 191, 36, 0.96), 0 8px 24px rgba(0, 0, 0, 0.45);
}
.cpos-tear-climax-banner.climax-mythic {
  background: linear-gradient(90deg, #ec4899, #8b5cf6 35%, #38bdf8 65%, #f59e0b);
  color: #ffffff;
  border: 1.5px solid rgba(255, 255, 255, 0.94);
  box-shadow: 0 0 44px rgba(232, 121, 249, 0.96), 0 0 26px rgba(56, 189, 248, 0.86);
}

/* ==================== STAGE 1: HEAVY PACK SLAM, SCISSOR CUT & CAMERA SURGE ==================== */
.cpos-table-impact {
  position: absolute;
  width: 340px;
  height: 110px;
  bottom: 118px;
  border-radius: 9999px;
  border: 2.5px solid rgba(248, 250, 252, 0.55);
  box-shadow: 0 0 36px rgba(251, 191, 36, 0.35), inset 0 0 22px rgba(255, 255, 255, 0.25);
  animation: cpos-table-impact-wave 0.58s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

.cpos-pack-perspective {
  position: relative;
  z-index: 16;
  perspective: 1100px;
  transition: transform 0.48s cubic-bezier(0.22, 1, 0.36, 1);
}
.cpos-pack-perspective.is-slamming-in {
  animation: cpos-pack-slam-in 0.42s cubic-bezier(0.18, 0.89, 0.32, 1.08) both;
}
.cpos-pack-perspective.is-camera-lean {
  transform: scale(1.08) translateY(-4px);
}
.cpos-pack-perspective.is-camera-surge {
  animation: cpos-camera-surge-push 0.52s cubic-bezier(0.28, 0.04, 0.72, 0.98) forwards;
}
.cpos-pack-perspective.is-camera-burst {
  transform: scale(1.52);
  opacity: 0;
  transition: transform 0.26s cubic-bezier(0.16, 1, 0.3, 1), opacity 0.24s ease-out;
}

.cpos-pack-sunburst {
  position: absolute;
  width: 560px;
  height: 560px;
  border-radius: 9999px;
  background: repeating-conic-gradient(
    from 0deg,
    var(--ray-color, rgba(226, 232, 240, 0.26)) 0deg 8deg,
    transparent 8deg 22deg
  );
  -webkit-mask-image: radial-gradient(circle, #000 18%, transparent 70%);
  mask-image: radial-gradient(circle, #000 18%, transparent 70%);
  animation: cpos-spin-slow 20s linear infinite;
  transition: opacity 0.22s ease, transform 0.42s ease;
}
.cpos-pack-sunburst.is-active {
  animation-duration: 9s;
  transform: scale(1.12);
}
.cpos-pack-sunburst.is-surging {
  animation-duration: 4.5s;
  transform: scale(1.36);
}
.cpos-pack-sunburst.is-supernova {
  animation-duration: 2.8s;
  transform: scale(1.65);
  filter: brightness(1.55);
}
.cpos-pack-sunburst.rays-common { --ray-color: rgba(248, 250, 252, 0.34); }
.cpos-pack-sunburst.rays-rare { --ray-color: rgba(56, 189, 248, 0.44); }
.cpos-pack-sunburst.rays-epic { --ray-color: rgba(192, 132, 252, 0.52); }
.cpos-pack-sunburst.rays-legendary { --ray-color: rgba(251, 191, 36, 0.62); }
.cpos-pack-sunburst.rays-mythic { --ray-color: rgba(244, 114, 182, 0.64); }

.cpos-pack-btn {
  position: relative;
  width: 244px;
  display: flex;
  flex-direction: column;
  align-items: stretch;
  border: none;
  background: transparent;
  padding: 0;
  cursor: pointer;
  transform-style: preserve-3d;
  animation: cpos-float 3.4s ease-in-out infinite;
  transition: transform 0.16s ease-out;
}
.cpos-pack-btn.is-dragging,
.cpos-pack-btn.is-tearing {
  animation: none;
}
.cpos-pack-btn.is-cutting {
  animation: cpos-cut-tremor 0.28s linear infinite;
}
.cpos-pack-btn.is-surging {
  animation: cpos-pack-surge-shake 0.11s linear infinite;
}

/* Pressurized Rarity Halo Behind The Pack (Only Visible Once Cut Starts!) */
.cpos-pack-backglow {
  position: absolute;
  inset: -24px;
  z-index: 0;
  border-radius: 26px;
  filter: blur(26px);
  transition: opacity 0.18s ease, transform 0.35s ease;
}
.cpos-pack-backglow.is-overdrive {
  transform: scale(1.26);
  filter: blur(32px);
}
.cpos-pack-backglow.backglow-common { background: radial-gradient(circle, rgba(255, 255, 255, 0.8), transparent 70%); }
.cpos-pack-backglow.backglow-rare { background: radial-gradient(circle, rgba(56, 189, 248, 0.9), transparent 70%); }
.cpos-pack-backglow.backglow-epic { background: radial-gradient(circle, rgba(192, 132, 252, 0.92), transparent 70%); }
.cpos-pack-backglow.backglow-legendary { background: radial-gradient(circle, rgba(251, 191, 36, 0.96), rgba(249, 115, 22, 0.4) 52%, transparent 74%); }
.cpos-pack-backglow.backglow-mythic { background: radial-gradient(circle, rgba(244, 114, 182, 0.95), rgba(56, 189, 248, 0.65) 48%, transparent 76%); }

/* Glowing Cut Slit Along The Tear Line */
.cpos-seam-glow {
  position: absolute;
  top: 40px;
  left: -20px;
  right: -20px;
  height: 11px;
  z-index: 14;
  border-radius: 9999px;
  background: linear-gradient(90deg, rgba(255, 255, 255, 0.85), #ffffff 42%, var(--seam-color, #e2e8f0) 64%, transparent 100%);
  filter: blur(3.5px);
  box-shadow: 0 0 18px var(--seam-color, rgba(255, 255, 255, 0.6));
  transform-origin: left center;
  transition: opacity 0.12s ease, height 0.22s ease;
}
.cpos-seam-glow.is-rupturing {
  height: 22px;
  filter: blur(5px);
  box-shadow: 0 0 40px var(--seam-color, #ffffff), 0 0 18px #ffffff;
}
.cpos-seam-glow.seam-neutral { --seam-color: #cbd5e1; }
.cpos-seam-glow.seam-common { --seam-color: #ffffff; }
.cpos-seam-glow.seam-rare { --seam-color: #38bdf8; height: 13px; }
.cpos-seam-glow.seam-epic { --seam-color: #c084fc; height: 14px; }
.cpos-seam-glow.seam-legendary { --seam-color: #fbbf24; height: 16px; }
.cpos-seam-glow.seam-mythic { --seam-color: #f472b6; height: 18px; }

/* Metallic Scissors Track Gliding Left-to-Right Across The Top Cut Seam */
.cpos-scissor-track {
  position: absolute;
  top: 31px;
  left: -10px;
  right: -10px;
  height: 28px;
  z-index: 16;
}
.cpos-scissor-runner {
  position: absolute;
  left: 0%;
  top: 0;
  width: 28px;
  height: 28px;
  border-radius: 9999px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 14px;
  color: #0f172a;
  background: linear-gradient(135deg, #ffffff 0%, #fde68a 52%, #f59e0b 100%);
  border: 1.5px solid #ffffff;
  box-shadow: 0 0 16px rgba(251, 191, 36, 0.85), 0 4px 10px rgba(0, 0, 0, 0.55);
  transform: translateX(-50%) rotate(-12deg);
  transition: left 0.08s linear;
}
.cpos-scissor-runner.is-snapping {
  transform: translateX(-50%) scale(1.18) rotate(8deg);
}
.cpos-scissor-track.is-auto-slicing .cpos-scissor-runner {
  animation: cpos-scissor-slice 0.3s cubic-bezier(0.22, 0.68, 0.35, 1) forwards;
}
.cpos-scissor-track.is-done {
  opacity: 0;
  transition: opacity 0.14s ease;
}

.cpos-pack-cap {
  position: relative;
  z-index: 6;
  height: 45px;
  border-top-left-radius: 10px;
  border-top-right-radius: 10px;
  background: var(--pack-bg);
  border: 1.5px solid var(--pack-border);
  border-bottom: 1.5px dashed rgba(255, 255, 255, 0.72);
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  overflow: hidden;
  cursor: grab;
  touch-action: none;
  box-shadow: 0 -2px 12px rgba(0, 0, 0, 0.35), inset 0 1px 0 rgba(255, 255, 255, 0.35);
  transition: transform 0.32s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.3s ease;
}
.cpos-pack-cap:active {
  cursor: grabbing;
}
.cpos-pack-btn.is-cutting .cpos-pack-cap {
  transform: translate(16px, -6px) rotate(5deg) !important;
}
.cpos-pack-btn.is-surging .cpos-pack-cap {
  transform: translate(48px, -30px) rotate(17deg) !important;
}
.cpos-pack-btn.is-bursting .cpos-pack-cap {
  transform: translate(140px, -110px) rotate(42deg) scale(0.86) !important;
  opacity: 0;
}

.cpos-pack-body {
  position: relative;
  z-index: 2;
  height: 298px;
  border-bottom-left-radius: 12px;
  border-bottom-right-radius: 12px;
  background: var(--pack-bg);
  border: 1.5px solid var(--pack-border);
  border-top: none;
  overflow: hidden;
  box-shadow:
    0 32px 62px -18px rgba(0, 0, 0, 0.85),
    0 0 38px -12px var(--pack-glow),
    inset 0 0 0 1px rgba(255, 255, 255, 0.14);
  transition: transform 0.28s ease, filter 0.28s ease, box-shadow 0.25s ease;
}
.cpos-pack-btn.is-surging .cpos-pack-body {
  filter: brightness(1.36) contrast(1.08);
}
.cpos-pack-btn.is-bursting .cpos-pack-body {
  filter: brightness(2.1);
}

/* Pressurized Inner Color Wash Flooding Pack Shell As It Prepares to Blow */
.cpos-inner-pressure {
  position: absolute;
  inset: 0;
  z-index: 1;
  opacity: 0.32;
  mix-blend-mode: screen;
  transition: opacity 0.26s ease;
}
.cpos-inner-pressure.is-max {
  opacity: 0.86;
}
.cpos-inner-pressure.pressure-common { background: linear-gradient(180deg, rgba(255, 255, 255, 0.85) 0%, rgba(226, 232, 240, 0.28) 55%, transparent 100%); }
.cpos-inner-pressure.pressure-rare { background: linear-gradient(180deg, rgba(125, 211, 252, 0.92) 0%, rgba(56, 189, 248, 0.36) 58%, transparent 100%); }
.cpos-inner-pressure.pressure-epic { background: linear-gradient(180deg, rgba(216, 180, 254, 0.94) 0%, rgba(168, 85, 247, 0.42) 60%, transparent 100%); }
.cpos-inner-pressure.pressure-legendary { background: linear-gradient(180deg, rgba(254, 240, 138, 0.98) 0%, rgba(245, 158, 11, 0.52) 62%, transparent 100%); }
.cpos-inner-pressure.pressure-mythic { background: linear-gradient(180deg, #ffffff 0%, rgba(232, 121, 249, 0.65) 35%, rgba(56, 189, 248, 0.5) 68%, transparent 100%); }

.cpos-crimp-top,
.cpos-crimp-bottom {
  height: 10px;
  width: 100%;
  background: repeating-linear-gradient(
    90deg,
    rgba(255, 255, 255, 0.24) 0px,
    rgba(255, 255, 255, 0.24) 3px,
    rgba(0, 0, 0, 0.22) 3px,
    rgba(0, 0, 0, 0.22) 6px
  );
  opacity: 0.74;
}
.cpos-crimp-bottom {
  position: absolute;
  bottom: 0;
  left: 0;
}

.cpos-tear-guide {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 12px 6px 26px;
}
.cpos-tear-line {
  flex: 1;
  height: 1px;
  background: rgba(255, 255, 255, 0.48);
}
.cpos-tear-chip {
  font-size: 9.5px;
  font-weight: 700;
  letter-spacing: 0.06em;
  color: rgba(255, 255, 255, 0.94);
  white-space: nowrap;
}

.cpos-foil-pattern {
  position: absolute;
  inset: 0;
  background-image:
    repeating-linear-gradient(135deg, rgba(255, 255, 255, 0.05) 0 12px, transparent 12px 24px),
    radial-gradient(circle at 50% 42%, rgba(255, 255, 255, 0.14), transparent 62%);
  pointer-events: none;
}
.cpos-foil-glare {
  position: absolute;
  inset: 0;
  pointer-events: none;
  mix-blend-mode: screen;
}
.cpos-foil-sheen {
  position: absolute;
  inset: -40%;
  background: linear-gradient(112deg, transparent 36%, rgba(255, 255, 255, 0.3) 50%, transparent 64%);
  transform: translateX(-120%) rotate(12deg);
  animation: cpos-sheen 4.2s ease-in-out infinite;
  pointer-events: none;
}

.cpos-pack-emblem {
  width: 72px;
  height: 72px;
  border-radius: 22px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(circle at 30% 25%, rgba(255, 255, 255, 0.28), rgba(15, 23, 42, 0.45));
  border: 1.5px solid rgba(255, 255, 255, 0.4);
  box-shadow: 0 10px 24px rgba(0, 0, 0, 0.42), inset 0 1px 0 rgba(255, 255, 255, 0.48);
}

/* Armored Metallic Foil Skins */
.pack-skin-all {
  --pack-bg: linear-gradient(155deg, #1b344d 0%, #0e1d30 50%, #1c445c 100%);
  --pack-border: rgba(148, 163, 184, 0.56);
  --pack-glow: rgba(56, 189, 248, 0.32);
}
.pack-skin-series {
  --pack-bg: linear-gradient(155deg, #2d2a6e 0%, #17153b 52%, #401b78 100%);
  --pack-border: rgba(165, 180, 252, 0.58);
  --pack-glow: rgba(129, 140, 248, 0.36);
}
.pack-skin-premium {
  --pack-bg: linear-gradient(155deg, #3c2f19 0%, #17120a 48%, #543e18 100%);
  --pack-border: rgba(246, 211, 117, 0.72);
  --pack-glow: rgba(245, 158, 11, 0.4);
}
.pack-skin-gift {
  --pack-bg: linear-gradient(155deg, #5d183f 0%, #2f0d24 52%, #72163b 100%);
  --pack-border: rgba(249, 168, 212, 0.62);
  --pack-glow: rgba(236, 72, 153, 0.36);
}

/* Tear Energy Burst + Flying Sparks */
.cpos-tear-burst {
  position: absolute;
  width: 390px;
  height: 390px;
  border-radius: 9999px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(circle, rgba(255, 255, 255, 0.96) 0%, rgba(186, 230, 253, 0.62) 36%, transparent 72%);
  animation: cpos-burst 0.52s ease-out forwards;
  z-index: 20;
  --spark-color: #e2e8f0;
}
.cpos-tear-burst.burst-rare {
  background: radial-gradient(circle, #ffffff 0%, rgba(56, 189, 248, 0.72) 40%, transparent 74%);
  --spark-color: #7dd3fc;
}
.cpos-tear-burst.burst-epic {
  background: radial-gradient(circle, rgba(255, 255, 255, 0.96) 0%, rgba(192, 132, 252, 0.76) 40%, transparent 74%);
  --spark-color: #d8b4fe;
}
.cpos-tear-burst.burst-legendary {
  background: radial-gradient(circle, #fffef0 0%, rgba(251, 191, 36, 0.88) 42%, rgba(249, 115, 22, 0.28) 62%, transparent 78%);
  --spark-color: #fde047;
}
.cpos-tear-burst.burst-mythic {
  background: radial-gradient(circle, #ffffff 0%, rgba(244, 114, 182, 0.86) 30%, rgba(56, 189, 248, 0.72) 52%, transparent 78%);
  --spark-color: #f0abfc;
}

.cpos-spark {
  position: absolute;
  width: var(--size);
  height: var(--size);
  border-radius: 9999px;
  background: var(--spark-color);
  box-shadow: 0 0 12px var(--spark-color);
  animation: cpos-spark-fly 0.52s cubic-bezier(0.16, 1, 0.3, 1) var(--delay) forwards;
}

/* ==================== STAGE 2: VELVET MAT FLIP & HEAVY SLAM CASCADE ==================== */
.cpos-card-slot {
  min-width: 0;
  animation: cpos-deal-in 0.36s cubic-bezier(0.22, 1, 0.36, 1) var(--deal-delay, 0ms) backwards;
}
.cpos-card-slot.is-slot-awaiting {
  animation: none;
  opacity: 0;
  transform: translateY(-120px) scale(1.65);
  pointer-events: none;
}
.cpos-card-slot.is-drop-slammed {
  animation: cpos-card-drop-slam 0.38s cubic-bezier(0.18, 0.89, 0.28, 1.12) both;
}
.cpos-card-slot.is-drop-slammed.is-drop-tier-legendary {
  animation: cpos-card-drop-slam-gold 0.52s cubic-bezier(0.18, 0.89, 0.28, 1.14) both;
}
.cpos-card-slot.is-drop-slammed.is-drop-tier-mythic {
  animation: cpos-card-drop-slam-mythic 0.58s cubic-bezier(0.18, 0.89, 0.28, 1.16) both;
}
.cpos-card-slot.is-burst-emerge {
  animation: cpos-card-burst-emerge 0.42s cubic-bezier(0.16, 1, 0.3, 1) both;
}
.cpos-card-slot.is-burst-emerge-legendary {
  animation: cpos-card-burst-emerge-gold 0.54s cubic-bezier(0.16, 1, 0.3, 1) both;
}
.cpos-card-slot.is-burst-emerge-mythic {
  animation: cpos-card-burst-emerge-mythic 0.62s cubic-bezier(0.16, 1, 0.3, 1) both;
}
.cpos-card-slot.is-slam-legendary {
  animation: cpos-card-slam-gold 0.52s cubic-bezier(0.16, 1, 0.3, 1);
}
.cpos-card-slot.is-slam-mythic {
  animation: cpos-card-slam-mythic 0.62s cubic-bezier(0.16, 1, 0.3, 1);
}

/* Per-Card Sky-Piercing Light Pillar on SSR Gold / MYTHIC Reveal */
.cpos-card-pillar {
  position: absolute;
  top: -180px;
  bottom: -140px;
  left: 50%;
  width: 96%;
  z-index: 4;
  transform: translateX(-50%);
  filter: blur(8px);
  animation: cpos-card-pillar-rise 1.25s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
.cpos-card-pillar.card-pillar-legendary {
  background: linear-gradient(
    90deg,
    transparent 0%,
    rgba(245, 158, 11, 0.45) 22%,
    rgba(254, 240, 138, 0.92) 48%,
    #ffffff 50%,
    rgba(254, 240, 138, 0.92) 52%,
    rgba(245, 158, 11, 0.45) 78%,
    transparent 100%
  );
}
.cpos-card-pillar.card-pillar-mythic {
  width: 112%;
  background: linear-gradient(
    90deg,
    transparent 0%,
    rgba(232, 121, 249, 0.55) 18%,
    rgba(56, 189, 248, 0.82) 38%,
    #ffffff 50%,
    rgba(254, 240, 138, 0.85) 62%,
    rgba(244, 114, 182, 0.55) 82%,
    transparent 100%
  );
  animation-duration: 1.48s;
}

.cpos-card-fx {
  position: absolute;
  inset: -16px;
  z-index: 25;
  display: flex;
  align-items: center;
  justify-content: center;
  --fx-color: rgba(148, 163, 184, 0.75);
}
.cpos-card-fx.fx-rare { --fx-color: #38bdf8; }
.cpos-card-fx.fx-epic { --fx-color: #c084fc; }
.cpos-card-fx.fx-legendary { --fx-color: #fbbf24; }
.cpos-card-fx.fx-mythic { --fx-color: #f472b6; }

.cpos-fx-ring {
  position: absolute;
  width: 78%;
  aspect-ratio: 1;
  border-radius: 9999px;
  border: 3px solid var(--fx-color);
  box-shadow: 0 0 24px var(--fx-color), inset 0 0 18px var(--fx-color);
  animation: cpos-ring-expand 0.72s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

.cpos-fx-rays {
  position: absolute;
  width: 240px;
  height: 240px;
  border-radius: 9999px;
  background: repeating-conic-gradient(
    from 0deg,
    var(--fx-color) 0deg 10deg,
    transparent 10deg 28deg
  );
  -webkit-mask-image: radial-gradient(circle, #000 10%, transparent 68%);
  mask-image: radial-gradient(circle, #000 10%, transparent 68%);
  animation: cpos-card-rays 1.15s ease-out forwards;
}

.cpos-fx-particle {
  position: absolute;
  width: var(--s);
  height: var(--s);
  border-radius: 9999px;
  background: var(--fx-color);
  box-shadow: 0 0 10px var(--fx-color);
  animation: cpos-particle-pop 0.85s cubic-bezier(0.12, 0.85, 0.22, 1) forwards;
}
.cpos-card-fx.fx-mythic .cpos-fx-particle:nth-child(odd) {
  background: #38bdf8;
  box-shadow: 0 0 12px #38bdf8;
}
.cpos-card-fx.fx-mythic .cpos-fx-particle:nth-child(3n) {
  background: #fde047;
  box-shadow: 0 0 12px #fde047;
}

.cpos-rarity-callout {
  position: absolute;
  top: -14px;
  left: 50%;
  z-index: 30;
  transform: translateX(-50%);
  white-space: nowrap;
  border-radius: 9999px;
  padding: 2px 10px;
  font-size: 10.5px;
  font-weight: 800;
  letter-spacing: 0.06em;
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.55);
  animation: cpos-callout-rise 1.2s cubic-bezier(0.22, 1, 0.36, 1) forwards;
}
.cpos-rarity-callout.callout-epic {
  background: linear-gradient(90deg, #7e22ce, #a855f7);
  color: #faf5ff;
  border: 1px solid rgba(233, 213, 255, 0.6);
}
.cpos-rarity-callout.callout-legendary {
  background: linear-gradient(90deg, #d97706, #fbbf24, #f59e0b);
  color: #1c1406;
  border: 1px solid #fef08a;
  box-shadow: 0 0 22px rgba(251, 191, 36, 0.78);
}
.cpos-rarity-callout.callout-mythic {
  background: linear-gradient(90deg, #ec4899, #8b5cf6, #06b6d4);
  color: #ffffff;
  border: 1px solid rgba(255, 255, 255, 0.85);
  box-shadow: 0 0 26px rgba(236, 72, 153, 0.82);
}

.cpos-flip-scene {
  position: relative;
  width: 100%;
  aspect-ratio: 3 / 4.25;
  perspective: 1100px;
  cursor: pointer;
  border-radius: 16px;
  transition: box-shadow 0.28s ease, transform 0.24s ease;
}

.cpos-flip-scene.rarity-aura-rare:not(.is-flipped):hover {
  box-shadow: 0 0 24px -2px rgba(56, 189, 248, 0.72);
}
.cpos-flip-scene.rarity-aura-epic:not(.is-flipped) {
  box-shadow: 0 0 22px -4px rgba(168, 85, 247, 0.65);
}
.cpos-flip-scene.rarity-aura-epic:not(.is-flipped):hover {
  box-shadow: 0 0 32px 0 rgba(192, 132, 252, 0.9);
}
.cpos-flip-scene.rarity-aura-legendary:not(.is-flipped) {
  box-shadow: 0 0 28px -2px rgba(245, 158, 11, 0.82);
  animation: cpos-legendary-breathe 2.2s ease-in-out infinite;
}
.cpos-flip-scene.rarity-aura-legendary:not(.is-flipped):hover {
  box-shadow: 0 0 40px 2px rgba(251, 191, 36, 0.96);
}
.cpos-flip-scene.rarity-aura-mythic:not(.is-flipped) {
  box-shadow: 0 0 30px -1px rgba(232, 121, 249, 0.85), 0 0 20px -2px rgba(56, 189, 248, 0.75);
  animation: cpos-mythic-breathe 2s ease-in-out infinite;
}
.cpos-flip-scene.rarity-aura-mythic:not(.is-flipped):hover {
  box-shadow: 0 0 44px 3px rgba(244, 114, 182, 0.95), 0 0 28px 2px rgba(56, 189, 248, 0.9);
}

.cpos-flip-scene.is-flipped.rarity-aura-legendary {
  box-shadow: 0 0 26px -4px rgba(245, 158, 11, 0.62);
}
.cpos-flip-scene.is-flipped.rarity-aura-mythic {
  box-shadow: 0 0 30px -4px rgba(232, 121, 249, 0.68), 0 0 18px -4px rgba(56, 189, 248, 0.55);
}

.cpos-flip-inner {
  position: relative;
  width: 100%;
  height: 100%;
  transform-style: preserve-3d;
  transition: transform 0.62s cubic-bezier(0.22, 1, 0.36, 1);
}
/* In Direct Slam Mode, card lands face-up immediately without flip delay */
.cpos-flip-scene.is-slam-mode .cpos-flip-inner {
  transition: none;
}
.cpos-flip-scene.is-flipped .cpos-flip-inner {
  transform: rotateY(180deg);
}

.cpos-face {
  position: absolute;
  inset: 0;
  backface-visibility: hidden;
  -webkit-backface-visibility: hidden;
  border-radius: 16px;
}

.cpos-face-back {
  z-index: 2;
  transform: rotateY(0deg);
  padding: 6px;
  background: linear-gradient(145deg, #2b2419 0%, #14192b 52%, #1d2640 100%);
  border: 1.5px solid rgba(235, 195, 112, 0.55);
  box-shadow: 0 14px 26px -14px rgba(0, 0, 0, 0.75);
  opacity: 1;
  overflow: hidden;
  transition: transform 0.22s ease, border-color 0.22s ease, opacity 0.16s ease 0.22s;
}
.cpos-flip-scene.is-slam-mode .cpos-face-back,
.cpos-flip-scene.is-slam-mode .cpos-face-front {
  transition: none;
}

.cpos-back-rim-glow {
  position: absolute;
  inset: -2px;
  border-radius: 16px;
  opacity: 0;
  transition: opacity 0.24s ease;
  pointer-events: none;
}
.cpos-flip-scene:hover:not(.is-flipped) .cpos-back-rim-glow {
  opacity: 1;
}
.cpos-back-rim-glow.rim-rare { box-shadow: inset 0 0 18px rgba(56, 189, 248, 0.55); }
.cpos-back-rim-glow.rim-epic { box-shadow: inset 0 0 22px rgba(192, 132, 252, 0.72); }
.cpos-back-rim-glow.rim-legendary { opacity: 0.65; box-shadow: inset 0 0 26px rgba(251, 191, 36, 0.85); }
.cpos-back-rim-glow.rim-mythic { opacity: 0.78; box-shadow: inset 0 0 28px rgba(244, 114, 182, 0.88), inset 0 0 14px rgba(56, 189, 248, 0.72); }

.cpos-flip-scene.is-flipped .cpos-face-back {
  opacity: 0;
  pointer-events: none;
}
.cpos-flip-scene:hover:not(.is-flipped) .cpos-face-back {
  transform: translateY(-4px) scale(1.015);
  border-color: rgba(251, 220, 146, 0.92);
}

.cpos-back-frame {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
  border-radius: 11px;
  border: 1px solid rgba(235, 195, 112, 0.3);
  background:
    radial-gradient(circle at 50% 42%, rgba(235, 195, 112, 0.14), transparent 64%),
    repeating-linear-gradient(45deg, rgba(255, 255, 255, 0.02) 0 8px, transparent 8px 16px);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 10px;
  text-align: center;
}

.cpos-back-orb {
  width: 48px;
  height: 48px;
  border-radius: 9999px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1.5px solid rgba(226, 232, 240, 0.45);
  background: rgba(30, 41, 59, 0.8);
  color: #e2e8f0;
}
.cpos-back-orb.orb-rare { border-color: rgba(56, 189, 248, 0.75); color: #7dd3fc; box-shadow: 0 0 12px rgba(56, 189, 248, 0.38); }
.cpos-back-orb.orb-epic { border-color: rgba(192, 132, 252, 0.85); color: #e9d5ff; box-shadow: 0 0 18px rgba(168, 85, 247, 0.55); }
.cpos-back-orb.orb-legendary { border-color: rgba(251, 191, 36, 0.95); color: #fef08a; box-shadow: 0 0 22px rgba(245, 158, 11, 0.75); }
.cpos-back-orb.orb-mythic {
  border-color: rgba(244, 114, 182, 0.95);
  color: #ffffff;
  background: linear-gradient(135deg, rgba(217, 70, 239, 0.62), rgba(56, 189, 248, 0.62));
  box-shadow: 0 0 26px rgba(232, 121, 249, 0.82);
}

.cpos-face-front {
  z-index: 3;
  transform: rotateY(180deg);
  opacity: 0;
  pointer-events: none;
  overflow: hidden;
  transition: opacity 0.16s ease 0.22s;
}
.cpos-flip-scene.is-flipped .cpos-face-front {
  opacity: 1;
  pointer-events: auto;
}

.cpos-holo-flash-sweep {
  position: absolute;
  inset: -40%;
  z-index: 10;
  background: linear-gradient(
    115deg,
    transparent 30%,
    rgba(255, 255, 255, 0.68) 46%,
    rgba(244, 114, 182, 0.45) 52%,
    rgba(56, 189, 248, 0.45) 58%,
    transparent 70%
  );
  animation: cpos-holo-sweep 0.95s ease-out 0.18s forwards;
}

/* ==================== KEYFRAMES ==================== */
@keyframes cpos-window-drop {
  0% { transform: translateY(-28px) scale(1.03); opacity: 0.72; }
  58% { transform: translateY(6px) scale(0.992); opacity: 1; }
  80% { transform: translateY(-2px) scale(1.003); }
  100% { transform: translateY(0) scale(1); }
}

@keyframes cpos-pack-slam-in {
  0% { transform: translateY(-240px) scale(1.78) rotateX(24deg); opacity: 0; filter: blur(4px); }
  45% { transform: translateY(14px) scale(0.92, 1.07) rotateX(-6deg); opacity: 1; filter: blur(0); }
  66% { transform: translateY(-9px) scale(1.04, 0.97) rotateX(2deg); }
  84% { transform: translateY(3px) scale(0.99); }
  100% { transform: translateY(0) scale(1) rotateX(0deg); }
}

@keyframes cpos-table-impact-wave {
  0% { transform: scale(0.35); opacity: 0.95; }
  100% { transform: scale(1.72); opacity: 0; }
}

@keyframes cpos-scissor-slice {
  0% { left: 0%; transform: translateX(-50%) scale(1.1) rotate(-14deg); }
  25% { transform: translateX(-50%) scale(1.22) rotate(10deg); }
  50% { transform: translateX(-50%) scale(1.12) rotate(-12deg); }
  75% { transform: translateX(-50%) scale(1.24) rotate(12deg); }
  100% { left: 102%; transform: translateX(-50%) scale(1.05) rotate(0deg); opacity: 0.8; }
}

@keyframes cpos-cut-tremor {
  0%, 100% { transform: translate3d(0, 0, 0); }
  25% { transform: translate3d(-2px, 1px, 0) rotate(-0.8deg); }
  75% { transform: translate3d(2px, -1px, 0) rotate(0.8deg); }
}

@keyframes cpos-camera-surge-push {
  0% { transform: scale(1.08) translateY(-4px); }
  65% { transform: scale(1.32) translateY(-10px); }
  100% { transform: scale(1.42) translateY(-14px); }
}

@keyframes cpos-pack-surge-shake {
  0% { transform: translate3d(0, 0, 0) rotate(0deg); }
  20% { transform: translate3d(-4px, 2px, 0) rotate(-1.9deg); }
  45% { transform: translate3d(4px, -3px, 0) rotate(2.1deg); }
  70% { transform: translate3d(-3px, -2px, 0) rotate(-1.6deg); }
  100% { transform: translate3d(3px, 2px, 0) rotate(1.5deg); }
}

@keyframes cpos-vignette-pulse {
  from { opacity: 0.85; }
  to { opacity: 1; }
}

@keyframes cpos-card-drop-slam {
  0% { opacity: 0; transform: translateY(-170px) scale(2.05) rotate(-6deg); filter: blur(3px); }
  48% { opacity: 1; transform: translateY(8px) scale(0.92, 1.06) rotate(1.2deg); filter: blur(0); }
  72% { transform: translateY(-4px) scale(1.03, 0.98) rotate(-0.5deg); }
  100% { opacity: 1; transform: translateY(0) scale(1) rotate(0deg); }
}

@keyframes cpos-card-drop-slam-gold {
  0% { opacity: 0; transform: translateY(-210px) scale(2.3) rotate(-8deg); filter: brightness(1.6) blur(3px); }
  44% { opacity: 1; transform: translateY(11px) scale(0.9, 1.09) rotate(1.8deg); filter: brightness(1.35) blur(0); }
  68% { transform: translateY(-6px) scale(1.06, 0.96) rotate(-0.8deg); filter: brightness(1.1); }
  100% { opacity: 1; transform: translateY(0) scale(1) rotate(0deg); filter: brightness(1); }
}

@keyframes cpos-card-drop-slam-mythic {
  0% { opacity: 0; transform: translateY(-240px) scale(2.5) rotate(-10deg); filter: brightness(2) blur(4px); }
  42% { opacity: 1; transform: translateY(13px) scale(0.88, 1.12) rotate(2.2deg); filter: brightness(1.5) blur(0); }
  66% { transform: translateY(-8px) scale(1.08, 0.95) rotate(-1deg); filter: brightness(1.15); }
  100% { opacity: 1; transform: translateY(0) scale(1) rotate(0deg); filter: brightness(1); }
}

@keyframes cpos-card-burst-emerge {
  0% { opacity: 0.7; transform: scale(1.32); filter: brightness(1.9); }
  45% { opacity: 1; transform: scale(0.96); filter: brightness(1.15); }
  75% { transform: scale(1.02); filter: brightness(1.03); }
  100% { opacity: 1; transform: scale(1); filter: brightness(1); }
}

@keyframes cpos-card-burst-emerge-gold {
  0% { opacity: 0.8; transform: scale(1.42); filter: brightness(2.2); }
  42% { opacity: 1; transform: scale(0.95); filter: brightness(1.3); }
  72% { transform: scale(1.04); filter: brightness(1.08); }
  100% { opacity: 1; transform: scale(1); filter: brightness(1); }
}

@keyframes cpos-card-burst-emerge-mythic {
  0% { opacity: 0.85; transform: scale(1.5); filter: brightness(2.5); }
  40% { opacity: 1; transform: scale(0.94); filter: brightness(1.4); }
  70% { transform: scale(1.06); filter: brightness(1.12); }
  100% { opacity: 1; transform: scale(1); filter: brightness(1); }
}

@keyframes cpos-float {
  0%, 100% { transform: translateY(0); }
  50% { transform: translateY(-6px); }
}

@keyframes cpos-spin-slow {
  to { transform: rotate(360deg); }
}

@keyframes cpos-sheen {
  0%, 58% { transform: translateX(-130%) rotate(12deg); }
  85%, 100% { transform: translateX(130%) rotate(12deg); }
}

@keyframes cpos-pillar-life {
  0% { opacity: 0; }
  12% { opacity: 1; }
  62% { opacity: 0.88; }
  100% { opacity: 0; }
}

@keyframes cpos-pillar-expand {
  0% { transform: scaleX(0.18); opacity: 0.4; }
  22% { transform: scaleX(1.38); opacity: 1; }
  100% { transform: scaleX(2.1); opacity: 0; }
}

@keyframes cpos-pillar-core {
  0% { transform: scaleX(0.35); opacity: 0.9; }
  25% { transform: scaleX(1.45); opacity: 1; }
  100% { transform: scaleX(0.12); opacity: 0; }
}

@keyframes cpos-flare-stretch {
  0% { transform: scaleX(0.25) scaleY(0.4); opacity: 0.98; }
  30% { transform: scaleX(1.5) scaleY(1.1); opacity: 0.95; }
  100% { transform: scaleX(2.2) scaleY(0.15); opacity: 0; }
}

@keyframes cpos-climax-banner {
  0% { opacity: 0; transform: translate(-50%, 16px) scale(0.72); }
  22% { opacity: 1; transform: translate(-50%, 0) scale(1.08); }
  78% { opacity: 1; transform: translate(-50%, -2px) scale(1); }
  100% { opacity: 0; transform: translate(-50%, -14px) scale(0.94); }
}

@keyframes cpos-card-pillar-rise {
  0% { opacity: 0; transform: translateX(-50%) scaleX(0.15) scaleY(0.35); }
  18% { opacity: 1; transform: translateX(-50%) scaleX(1.22) scaleY(1.06); }
  60% { opacity: 0.72; transform: translateX(-50%) scaleX(0.95) scaleY(1); }
  100% { opacity: 0; transform: translateX(-50%) scaleX(0.4) scaleY(1.08); }
}

@keyframes cpos-card-slam-gold {
  0% { transform: scale(1); }
  28% { transform: scale(1.09) translateY(-6px); }
  58% { transform: scale(0.97) translateY(2px); }
  80% { transform: scale(1.02); }
  100% { transform: scale(1); }
}

@keyframes cpos-card-slam-mythic {
  0% { transform: scale(1); }
  24% { transform: scale(1.13) translateY(-9px); }
  52% { transform: scale(0.96) translateY(3px); }
  78% { transform: scale(1.03) translateY(-2px); }
  100% { transform: scale(1); }
}

@keyframes cpos-burst {
  0% { transform: scale(0.2); opacity: 0.96; }
  65% { transform: scale(1.55); opacity: 0.74; }
  100% { transform: scale(2.3); opacity: 0; }
}

@keyframes cpos-spark-fly {
  0% { transform: rotate(var(--angle)) translateX(0) scale(1); opacity: 1; }
  100% { transform: rotate(var(--angle)) translateX(var(--dist)) scale(0.15); opacity: 0; }
}

@keyframes cpos-deal-in {
  from { opacity: 0; transform: translateY(22px) scale(0.9); }
  to { opacity: 1; transform: translateY(0) scale(1); }
}

@keyframes cpos-ring-expand {
  0% { transform: scale(0.35); opacity: 1; }
  100% { transform: scale(1.75); opacity: 0; }
}

@keyframes cpos-card-rays {
  0% { transform: rotate(0deg) scale(0.35); opacity: 0.92; }
  45% { opacity: 0.78; }
  100% { transform: rotate(75deg) scale(1.35); opacity: 0; }
}

@keyframes cpos-particle-pop {
  0% { transform: rotate(var(--a)) translateX(10px) scale(1.1); opacity: 1; }
  100% { transform: rotate(var(--a)) translateX(var(--d)) scale(0.1); opacity: 0; }
}

@keyframes cpos-callout-rise {
  0% { opacity: 0; transform: translate(-50%, 12px) scale(0.8); }
  20% { opacity: 1; transform: translate(-50%, -2px) scale(1.06); }
  72% { opacity: 1; transform: translate(-50%, -6px) scale(1); }
  100% { opacity: 0; transform: translate(-50%, -18px) scale(0.95); }
}

@keyframes cpos-legendary-breathe {
  0%, 100% { box-shadow: 0 0 24px -2px rgba(245, 158, 11, 0.72); }
  50% { box-shadow: 0 0 36px 2px rgba(251, 191, 36, 0.95); }
}

@keyframes cpos-mythic-breathe {
  0%, 100% { box-shadow: 0 0 26px -1px rgba(232, 121, 249, 0.78), 0 0 18px -2px rgba(56, 189, 248, 0.68); }
  50% { box-shadow: 0 0 40px 2px rgba(244, 114, 182, 0.96), 0 0 26px 1px rgba(56, 189, 248, 0.92); }
}

@keyframes cpos-holo-sweep {
  from { transform: translateX(-120%) rotate(15deg); opacity: 0.9; }
  to { transform: translateX(130%) rotate(15deg); opacity: 0; }
}

@keyframes cpos-shake-slam {
  0% { transform: translate3d(0, 0, 0); }
  18% { transform: translate3d(0, 10px, 0) scale(0.992); }
  42% { transform: translate3d(-3px, -4px, 0) scale(1.004); }
  68% { transform: translate3d(2px, 2px, 0); }
  100% { transform: translate3d(0, 0, 0); }
}

@keyframes cpos-shake-slam-sm {
  0% { transform: translate3d(0, 0, 0); }
  25% { transform: translate3d(0, 5px, 0); }
  62% { transform: translate3d(0, -2px, 0); }
  100% { transform: translate3d(0, 0, 0); }
}

@keyframes cpos-shake-xs {
  0%, 100% { transform: translate3d(0, 0, 0); }
  25% { transform: translate3d(-3px, 2px, 0); }
  55% { transform: translate3d(3px, -2px, 0); }
  80% { transform: translate3d(-1px, 1px, 0); }
}

@keyframes cpos-shake-sm {
  0%, 100% { transform: translate3d(0, 0, 0); }
  14% { transform: translate3d(-7px, 5px, 0) rotate(-0.35deg); }
  30% { transform: translate3d(7px, -4px, 0) rotate(0.35deg); }
  48% { transform: translate3d(-5px, -3px, 0) rotate(-0.2deg); }
  66% { transform: translate3d(4px, 3px, 0) rotate(0.2deg); }
  84% { transform: translate3d(-2px, -1px, 0); }
}

@keyframes cpos-shake-lg {
  0%, 100% { transform: translate3d(0, 0, 0); }
  12% { transform: translate3d(-10px, 6px, 0) rotate(-0.55deg); }
  26% { transform: translate3d(10px, -6px, 0) rotate(0.55deg); }
  42% { transform: translate3d(-8px, -4px, 0) rotate(-0.35deg); }
  58% { transform: translate3d(7px, 5px, 0) rotate(0.35deg); }
  74% { transform: translate3d(-4px, 2px, 0) rotate(-0.15deg); }
  88% { transform: translate3d(2px, -2px, 0); }
}

@keyframes cpos-veil-flash {
  0% { opacity: 0.94; }
  100% { opacity: 0; }
}

@media (prefers-reduced-motion: reduce) {
  .cpos-pack-btn,
  .cpos-pack-perspective,
  .cpos-pack-sunburst,
  .cpos-foil-sheen,
  .cpos-card-slot,
  .cpos-flip-scene,
  .cpos-shell,
  .cpos-stage-pillar,
  .cpos-card-pillar,
  .cpos-table-impact,
  .cpos-scissor-runner {
    animation: none !important;
  }
}
</style>
