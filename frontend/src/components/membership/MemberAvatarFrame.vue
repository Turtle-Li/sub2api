<template>
  <div
    class="maf-root"
    :class="[
      `maf-${size}`,
      variant === 'subtle' && 'maf-subtle',
      tierLevel !== undefined && `maf-tier-${tierLevel}`,
      tierLevel !== undefined && tierLevel >= 1 && 'maf-framed',
      variant !== 'subtle' && tierLevel !== undefined && tierLevel >= 2 && 'maf-winged',
      interactive && 'maf-interactive',
    ]"
    :style="frameStyle"
    data-test="member-avatar-frame"
  >
    <!-- Ambient soft glow behind higher tiers (full showcase variant only) -->
    <span v-if="variant !== 'subtle' && tierLevel !== undefined && tierLevel >= 2" class="maf-halo" aria-hidden="true" />

    <!-- Outward-Protruding Sculpted Angular Wings & Crests (Back Layer, showcase variant only) -->
    <svg
      v-if="variant !== 'subtle' && tierLevel !== undefined && tierLevel >= 1"
      class="maf-crest-svg maf-crest-back"
      viewBox="-34 -24 168 148"
      fill="none"
      aria-hidden="true"
    >
      <defs>
        <linearGradient :id="`mafWingSilver-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#f8fbff" />
          <stop offset="50%" stop-color="#9cb2c9" />
          <stop offset="100%" stop-color="#53687e" />
        </linearGradient>
        <linearGradient :id="`mafWingGold-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#fff4cc" />
          <stop offset="48%" stop-color="#e5b04d" />
          <stop offset="100%" stop-color="#9a6019" />
        </linearGradient>
        <linearGradient :id="`mafWingJade-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#ecfff9" />
          <stop offset="46%" stop-color="#5cccb3" />
          <stop offset="100%" stop-color="#22685e" />
        </linearGradient>
        <linearGradient :id="`mafWingBlue-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#eff5ff" />
          <stop offset="45%" stop-color="#769ef7" />
          <stop offset="100%" stop-color="#2146a8" />
        </linearGradient>
        <linearGradient :id="`mafWingViolet-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#faf0ff" />
          <stop offset="45%" stop-color="#b48cf0" />
          <stop offset="100%" stop-color="#57368c" />
        </linearGradient>
        <linearGradient :id="`mafWingKingGold-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#fff5cc" />
          <stop offset="42%" stop-color="#e2b95d" />
          <stop offset="78%" stop-color="#b4852d" />
          <stop offset="100%" stop-color="#6b4b14" />
        </linearGradient>
        <linearGradient :id="`mafWingKingObsidian-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#514637" />
          <stop offset="55%" stop-color="#2b241c" />
          <stop offset="100%" stop-color="#191510" />
        </linearGradient>
      </defs>

      <!-- Lv.1 Silver: Outward Chamfered Titanium Corner Blades -->
      <g v-if="tierLevel === 1">
        <path d="M-2 30 L-12 42 L-6 50 L-12 58 L-2 70 Z" :fill="`url(#mafWingSilver-${uid})`" stroke="#51667c" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M102 30 L112 42 L106 50 L112 58 L102 70 Z" :fill="`url(#mafWingSilver-${uid})`" stroke="#51667c" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M36 -1 L50 -9 L64 -1 L50 3 Z" :fill="`url(#mafWingSilver-${uid})`" stroke="#51667c" stroke-width="1.4" stroke-linejoin="round" />
      </g>

      <!-- Lv.2 Gold: Outward Gilded Angular Mini-Wings -->
      <g v-else-if="tierLevel === 2">
        <path d="M1 27 L-17 18 L-10 38 L-19 49 L-8 61 L1 72 Z" :fill="`url(#mafWingGold-${uid})`" stroke="#8b5516" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M-1 37 L-12 31 L-6 48 L-1 57 Z" fill="#fff7da" opacity="0.58" />
        <path d="M99 27 L117 18 L110 38 L119 49 L108 61 L99 72 Z" :fill="`url(#mafWingGold-${uid})`" stroke="#8b5516" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M101 37 L112 31 L106 48 L101 57 Z" fill="#fff7da" opacity="0.58" />
        <path d="M38 -1 L50 -11 L62 -1 L50 4 Z" :fill="`url(#mafWingGold-${uid})`" stroke="#8b5516" stroke-width="1.5" stroke-linejoin="round" />
        <path d="M41 101 L50 109 L59 101 Z" :fill="`url(#mafWingGold-${uid})`" stroke="#8b5516" stroke-width="1.3" stroke-linejoin="round" />
      </g>

      <!-- Lv.3 Platinum: Outward Swept Emerald-Platinum Crystal Fins -->
      <g v-else-if="tierLevel === 3">
        <path d="M1 26 L-21 12 L-13 33 L-23 44 L-12 56 L-17 69 L1 74 Z" :fill="`url(#mafWingJade-${uid})`" stroke="#1e5f56" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M0 32 L-14 23 L-8 44 L-14 55 L0 63 Z" fill="#e6fff8" opacity="0.52" />
        <path d="M99 26 L121 12 L113 33 L123 44 L112 56 L117 69 L99 74 Z" :fill="`url(#mafWingJade-${uid})`" stroke="#1e5f56" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M100 32 L114 23 L108 44 L114 55 L100 63 Z" fill="#e6fff8" opacity="0.52" />
        <path d="M36 0 L50 -13 L64 0 L50 5 Z" :fill="`url(#mafWingJade-${uid})`" stroke="#1e5f56" stroke-width="1.5" stroke-linejoin="round" />
        <path d="M40 101 L50 111 L60 101 Z" :fill="`url(#mafWingJade-${uid})`" stroke="#1e5f56" stroke-width="1.4" stroke-linejoin="round" />
      </g>

      <!-- Lv.4 Diamond: Outward Faceted Sapphire Tri-Blade Wings -->
      <g v-else-if="tierLevel === 4">
        <!-- Left Wing -->
        <path d="M2 24 L-26 6 L-15 30 L-28 42 L-15 54 L-22 70 L2 76 Z" :fill="`url(#mafWingBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.7" stroke-linejoin="round" />
        <path d="M0 30 L-19 16 L-10 38 L-19 48 L-9 60 L0 66 Z" fill="#e5efff" opacity="0.55" />
        <!-- Right Wing -->
        <path d="M98 24 L126 6 L115 30 L128 42 L115 54 L122 70 L98 76 Z" :fill="`url(#mafWingBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.7" stroke-linejoin="round" />
        <path d="M100 30 L119 16 L110 38 L119 48 L109 60 L100 66 Z" fill="#e5efff" opacity="0.55" />
        <!-- Top Diamond Crest & Bottom Spear -->
        <path d="M34 0 L43 -9 L50 -16 L57 -9 L66 0 L50 6 Z" :fill="`url(#mafWingBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M45 -8 L50 -14 L55 -8 L50 -2 Z" fill="#ffffff" opacity="0.72" />
        <path d="M38 100 L50 113 L62 100 Z" :fill="`url(#mafWingBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.5" stroke-linejoin="round" />
      </g>

      <!-- Lv.5 Starlight: Outward Dual-Tier Nebula Swept Wings + Star Spikes -->
      <g v-else-if="tierLevel === 5">
        <!-- Left Outer & Inner Wing -->
        <path d="M2 23 L-29 2 L-16 28 L-30 40 L-16 53 L-25 71 L2 77 Z" :fill="`url(#mafWingViolet-${uid})`" stroke="#4c2c7d" stroke-width="1.7" stroke-linejoin="round" />
        <path d="M1 31 L-21 15 L-11 37 L-21 47 L-10 61 L1 68 Z" fill="#f6e9ff" opacity="0.58" />
        <!-- Right Outer & Inner Wing -->
        <path d="M98 23 L129 2 L116 28 L130 40 L116 53 L125 71 L98 77 Z" :fill="`url(#mafWingViolet-${uid})`" stroke="#4c2c7d" stroke-width="1.7" stroke-linejoin="round" />
        <path d="M99 31 L121 15 L111 37 L121 47 L110 61 L99 68 Z" fill="#f6e9ff" opacity="0.58" />
        <!-- Top Star Crest -->
        <path d="M32 0 L42 -11 L50 -18 L58 -11 L68 0 L50 6 Z" :fill="`url(#mafWingViolet-${uid})`" stroke="#4c2c7d" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M50 -16 L52.8 -8.2 L60.5 -5.5 L52.8 -2.8 L50 5 L47.2 -2.8 L39.5 -5.5 L47.2 -8.2 Z" fill="#fff7ff" />
        <!-- Lower Star Tip -->
        <path d="M37 100 L50 114 L63 100 Z" :fill="`url(#mafWingViolet-${uid})`" stroke="#4c2c7d" stroke-width="1.5" stroke-linejoin="round" />
      </g>

      <!-- Lv.6 King: Outward Sculpted Dual-Layer Obsidian & 24K Gold Royal Wings -->
      <g v-else-if="tierLevel === 6">
        <!-- Left Wing: Outer Gold Feathers + Inner Obsidian Armor Plate -->
        <path d="M3 20 L-31 -1 L-17 25 L-32 38 L-17 51 L-27 69 L-8 77 L3 80 Z" :fill="`url(#mafWingKingGold-${uid})`" stroke="#4a3512" stroke-width="1.7" stroke-linejoin="round" />
        <path d="M2 28 L-21 12 L-12 34 L-23 44 L-11 58 L-16 68 L2 71 Z" :fill="`url(#mafWingKingObsidian-${uid})`" stroke="#e5bf62" stroke-width="1.35" stroke-linejoin="round" />
        <path d="M-2 36 L-13 27 L-7 45 L-13 54 L-2 60 Z" fill="#fae299" opacity="0.68" />

        <!-- Right Wing: Outer Gold Feathers + Inner Obsidian Armor Plate -->
        <path d="M97 20 L131 -1 L117 25 L132 38 L117 51 L127 69 L108 77 L97 80 Z" :fill="`url(#mafWingKingGold-${uid})`" stroke="#4a3512" stroke-width="1.7" stroke-linejoin="round" />
        <path d="M98 28 L121 12 L112 34 L123 44 L111 58 L116 68 L98 71 Z" :fill="`url(#mafWingKingObsidian-${uid})`" stroke="#e5bf62" stroke-width="1.35" stroke-linejoin="round" />
        <path d="M102 36 L113 27 L107 45 L113 54 L102 60 Z" fill="#fae299" opacity="0.68" />

        <!-- Lower Royal Shield Tip -->
        <path d="M34 100 L50 116 L66 100 L50 105 Z" :fill="`url(#mafWingKingObsidian-${uid})`" stroke="#e2b95d" stroke-width="1.6" stroke-linejoin="round" />
        <path d="M44 103 L50 111 L56 103 Z" fill="#f7da83" />
      </g>
    </svg>

    <!-- Front Crown Overlay for Lv.6 King (showcase variant only) -->
    <svg
      v-if="variant !== 'subtle' && tierLevel === 6"
      class="maf-crest-svg maf-crest-front maf-crown"
      viewBox="-34 -24 168 148"
      fill="none"
      aria-hidden="true"
    >
      <defs>
        <linearGradient :id="`mafKingCrown-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#fff8dc" />
          <stop offset="48%" stop-color="#e5be62" />
          <stop offset="100%" stop-color="#9e6d1c" />
        </linearGradient>
      </defs>
      <path
        d="M29 1 L35 -14 L44 -5 L50 -20 L56 -5 L65 -14 L71 1 L50 5 Z"
        :fill="`url(#mafKingCrown-${uid})`"
        stroke="#2f2518"
        stroke-width="1.8"
        stroke-linejoin="round"
      />
      <path d="M46 -4 L50 -12 L54 -4 L50 1 Z" fill="#2b241b" stroke="#fff3c4" stroke-width="1.1" />
    </svg>

    <!-- Subtle Micro-Ornament Crest for Header Compact Mode (Lv.1~Lv.6 refined, tight +3px trim) -->
    <svg
      v-if="variant === 'subtle' && tierLevel !== undefined && tierLevel >= 1"
      class="maf-subtle-crest"
      viewBox="-14 -12 128 124"
      fill="none"
      aria-hidden="true"
    >
      <defs>
        <linearGradient :id="`mafSubSilver-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#f8fbff" />
          <stop offset="52%" stop-color="#9cb2c9" />
          <stop offset="100%" stop-color="#53687e" />
        </linearGradient>
        <linearGradient :id="`mafSubGold-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#fff4cc" />
          <stop offset="48%" stop-color="#e5b04d" />
          <stop offset="100%" stop-color="#9a6019" />
        </linearGradient>
        <linearGradient :id="`mafSubJade-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#ecfff9" />
          <stop offset="48%" stop-color="#5cccb3" />
          <stop offset="100%" stop-color="#1e6258" />
        </linearGradient>
        <linearGradient :id="`mafSubBlue-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#f0f6ff" />
          <stop offset="48%" stop-color="#6b96f6" />
          <stop offset="100%" stop-color="#2146a8" />
        </linearGradient>
        <linearGradient :id="`mafSubViolet-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#faf0ff" />
          <stop offset="48%" stop-color="#b48cf0" />
          <stop offset="100%" stop-color="#57368c" />
        </linearGradient>
        <linearGradient :id="`mafSubKing-${uid}`" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#fff6d1" />
          <stop offset="46%" stop-color="#e2b95d" />
          <stop offset="100%" stop-color="#7c5516" />
        </linearGradient>
      </defs>

      <!-- Lv.1 Silver: Subtle brushed titanium side notches -->
      <g v-if="tierLevel === 1">
        <path d="M1 38 L-5 50 L1 62 Z" :fill="`url(#mafSubSilver-${uid})`" stroke="#51667c" stroke-width="1.3" stroke-linejoin="round" />
        <path d="M99 38 L105 50 L99 62 Z" :fill="`url(#mafSubSilver-${uid})`" stroke="#51667c" stroke-width="1.3" stroke-linejoin="round" />
      </g>

      <!-- Lv.2 Gold: Delicate gilded side chevron clasps + top accent -->
      <g v-else-if="tierLevel === 2">
        <path d="M1 34 L-7 45 L-4 50 L-7 55 L1 66 Z" :fill="`url(#mafSubGold-${uid})`" stroke="#8b5516" stroke-width="1.3" stroke-linejoin="round" />
        <path d="M99 34 L107 45 L104 50 L107 55 L99 66 Z" :fill="`url(#mafSubGold-${uid})`" stroke="#8b5516" stroke-width="1.3" stroke-linejoin="round" />
        <path d="M41 0 L50 -6 L59 0 L50 3 Z" :fill="`url(#mafSubGold-${uid})`" stroke="#8b5516" stroke-width="1.2" stroke-linejoin="round" />
      </g>

      <!-- Lv.3 Platinum: Sculpted jade-platinum micro fins + top gem tip -->
      <g v-else-if="tierLevel === 3">
        <path d="M1 30 L-9 39 L-5 50 L-9 61 L1 70 Z" :fill="`url(#mafSubJade-${uid})`" stroke="#1e5f56" stroke-width="1.3" stroke-linejoin="round" />
        <path d="M99 30 L109 39 L105 50 L109 61 L99 70 Z" :fill="`url(#mafSubJade-${uid})`" stroke="#1e5f56" stroke-width="1.3" stroke-linejoin="round" />
        <path d="M39 0 L50 -7.5 L61 0 L50 3.5 Z" :fill="`url(#mafSubJade-${uid})`" stroke="#1e5f56" stroke-width="1.25" stroke-linejoin="round" />
        <path d="M44 100 L50 105.5 L56 100 Z" :fill="`url(#mafSubJade-${uid})`" stroke="#1e5f56" stroke-width="1.15" stroke-linejoin="round" />
      </g>

      <!-- Lv.4 Diamond: Faceted sapphire micro-wings + delicate top diamond facet -->
      <g v-else-if="tierLevel === 4">
        <path d="M2 27 L-10 34 L-6 46 L-11 53 L-5 63 L2 72 Z" :fill="`url(#mafSubBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.35" stroke-linejoin="round" />
        <path d="M0 36 L-6 43 L-3 54 L0 61 Z" fill="#e8f1ff" opacity="0.65" />
        <path d="M98 27 L110 34 L106 46 L111 53 L105 63 L98 72 Z" :fill="`url(#mafSubBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.35" stroke-linejoin="round" />
        <path d="M100 36 L106 43 L103 54 L100 61 Z" fill="#e8f1ff" opacity="0.65" />
        <path d="M39 0 L50 -9 L61 0 L50 4 Z" :fill="`url(#mafSubBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.3" stroke-linejoin="round" />
        <path d="M46 -3.5 L50 -7.5 L54 -3.5 L50 0 Z" fill="#ffffff" opacity="0.82" />
        <path d="M43 100 L50 106.5 L57 100 Z" :fill="`url(#mafSubBlue-${uid})`" stroke="#1d3f9c" stroke-width="1.2" stroke-linejoin="round" />
      </g>

      <!-- Lv.5 Starlight: Swept amethyst-starlight micro wings + 4-point star crest -->
      <g v-else-if="tierLevel === 5">
        <path d="M2 24 L-11 29 L-6 44 L-12 52 L-5 64 L2 74 Z" :fill="`url(#mafSubViolet-${uid})`" stroke="#4c2c7d" stroke-width="1.35" stroke-linejoin="round" />
        <path d="M0 34 L-7 41 L-3 55 L0 63 Z" fill="#f7ebff" opacity="0.68" />
        <path d="M98 24 L111 29 L106 44 L112 52 L105 64 L98 74 Z" :fill="`url(#mafSubViolet-${uid})`" stroke="#4c2c7d" stroke-width="1.35" stroke-linejoin="round" />
        <path d="M100 34 L107 41 L103 55 L100 63 Z" fill="#f7ebff" opacity="0.68" />
        <path d="M50 -10.5 L52.6 -3.8 L59.5 -1.2 L52.6 1.4 L50 5.5 L47.4 1.4 L40.5 -1.2 L47.4 -3.8 Z" fill="#fff7ff" stroke="#57368c" stroke-width="1.2" stroke-linejoin="round" />
        <path d="M42 100 L50 107 L58 100 Z" :fill="`url(#mafSubViolet-${uid})`" stroke="#4c2c7d" stroke-width="1.2" stroke-linejoin="round" />
      </g>

      <!-- Lv.6 King: Sculpted obsidian-gold layered micro wings + crisp mini royal crown -->
      <g v-else-if="tierLevel === 6">
        <path d="M2 23 L-12 27 L-7 42 L-13 51 L-6 64 L2 76 Z" :fill="`url(#mafSubKing-${uid})`" stroke="#3d2c11" stroke-width="1.4" stroke-linejoin="round" />
        <path d="M1 32 L-7 38 L-4 52 L-7 60 L1 66 Z" fill="#272017" stroke="#f0cd74" stroke-width="1" stroke-linejoin="round" />
        <path d="M98 23 L112 27 L107 42 L113 51 L106 64 L98 76 Z" :fill="`url(#mafSubKing-${uid})`" stroke="#3d2c11" stroke-width="1.4" stroke-linejoin="round" />
        <path d="M99 32 L107 38 L104 52 L107 60 L99 66 Z" fill="#272017" stroke="#f0cd74" stroke-width="1" stroke-linejoin="round" />
        <path d="M34 1 L39 -8.5 L45 -2.5 L50 -10.5 L55 -2.5 L61 -8.5 L66 1 L50 3.5 Z" :fill="`url(#mafSubKing-${uid})`" stroke="#2f2518" stroke-width="1.35" stroke-linejoin="round" />
        <path d="M41 100 L50 107.5 L59 100 Z" fill="#272017" stroke="#e2b95d" stroke-width="1.25" stroke-linejoin="round" />
      </g>
    </svg>

    <!-- Layered Metallic / Jewel Bezel Ring -->
    <div class="maf-bezel">
      <!-- Subtle specular sheen sweep on high tiers (showcase variant only) -->
      <span v-if="variant !== 'subtle' && tierLevel !== undefined && tierLevel >= 4" class="maf-sheen" aria-hidden="true" />

      <!-- Recessed separation groove so the frame never clashes with photo pixels -->
      <div class="maf-groove">
        <div
          class="maf-avatar"
          :class="avatarClass"
          :data-tier="avatarDataTest && tierLevel !== undefined && tierLevel >= 1 ? tierLevel : undefined"
          :data-test="avatarDataTest"
        >
          <img
            v-if="avatarUrl"
            :src="avatarUrl"
            :alt="alt"
            :data-testid="imgDataTest"
            class="h-full w-full object-cover"
          />
          <span
            v-else
            class="maf-initials"
            :data-test="initialsDataTest"
          >
            {{ initials }}
          </span>
        </div>
      </div>
    </div>

    <!-- Medallion-Seated Enamel Tier Emblem -->
    <span
      v-if="showBadge && tierLevel !== undefined"
      class="maf-badge-seat"
      aria-hidden="true"
    >
      <MembershipBadge
        :level="tierLevel"
        class="maf-badge-svg pointer-events-none select-none"
        :data-test="badgeDataTest"
      />
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed, useId } from 'vue'
import type { MembershipLevel } from '@/types/membership'
import MembershipBadge from './MembershipBadge.vue'
import { tierVars } from './tierArt'

const uid = useId()

const props = withDefaults(
  defineProps<{
    level?: MembershipLevel | null
    avatarUrl?: string
    initials?: string
    alt?: string
    size?: 'xs' | 'sm' | 'md' | 'lg'
    variant?: 'default' | 'subtle'
    showBadge?: boolean
    interactive?: boolean
    avatarDataTest?: string
    imgDataTest?: string
    initialsDataTest?: string
    badgeDataTest?: string
    avatarClass?: string
  }>(),
  {
    level: null,
    avatarUrl: '',
    initials: 'U',
    alt: '',
    size: 'sm',
    variant: 'default',
    showBadge: true,
    interactive: false,
    avatarDataTest: undefined,
    imgDataTest: undefined,
    initialsDataTest: undefined,
    badgeDataTest: undefined,
    avatarClass: '',
  },
)

const tierLevel = computed<MembershipLevel | undefined>(() =>
  props.level !== null && props.level !== undefined ? props.level : undefined,
)

const frameStyle = computed(() =>
  tierLevel.value !== undefined ? tierVars(tierLevel.value) : undefined,
)
</script>

<style scoped>
.maf-root {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  isolation: isolate;
  overflow: visible;
}

/* Size Scales */
.maf-xs { width: 32px; height: 32px; --maf-radius: 10px; --maf-bezel-pad: 1.8px; --maf-groove-pad: 1px; --maf-font: 0.72rem; }
.maf-sm { width: 36px; height: 36px; --maf-radius: 12px; --maf-bezel-pad: 2px; --maf-groove-pad: 1.3px; --maf-font: 0.76rem; }
.maf-md { width: 48px; height: 48px; --maf-radius: 15px; --maf-bezel-pad: 2.6px; --maf-groove-pad: 2px; --maf-font: 0.95rem; }
.maf-lg { width: 80px; height: 80px; --maf-radius: 22px; --maf-bezel-pad: 3.5px; --maf-groove-pad: 2.5px; --maf-font: 1.5rem; }

/* Breathing margins so outward wings sit cleanly next to text */
.maf-sm.maf-winged { margin: 0 7px; }
.maf-md.maf-winged { margin: 0 9px; }
.maf-lg.maf-winged { margin: 4px 16px; }

/* Subtle low-profile header frame: compact sculpted trim (+3~4px max), refined per tier */
.maf-subtle {
  margin: 0 3px;
}
.maf-subtle.maf-tier-0 {
  margin: 0;
}
.maf-subtle-crest {
  position: absolute;
  left: -14%;
  top: -12%;
  width: 128%;
  height: 124%;
  z-index: 3;
  pointer-events: none;
  overflow: visible;
  filter: drop-shadow(0 1px 2px rgba(15, 23, 42, 0.2));
  transition: transform 0.22s cubic-bezier(0.22, 1, 0.36, 1);
}
.dark .maf-subtle-crest {
  filter: drop-shadow(0 1.5px 3px rgba(0, 0, 0, 0.55));
}
.maf-subtle.maf-interactive:hover .maf-subtle-crest {
  transform: scale(1.04);
}
.maf-subtle .maf-bezel {
  box-shadow:
    0 1.5px 4px rgba(15, 23, 42, 0.14),
    inset 0 0.5px 0 rgba(255, 255, 255, 0.65);
}
.dark .maf-subtle .maf-bezel {
  box-shadow:
    0 2px 6px rgba(0, 0, 0, 0.42),
    inset 0 0.5px 0 rgba(255, 255, 255, 0.14);
}
.maf-subtle[class*='maf-tier-'] .maf-bezel {
  background: conic-gradient(
    from 130deg,
    color-mix(in srgb, var(--tier-light) 92%, #ffffff) 0deg,
    color-mix(in srgb, var(--tier-core) 82%, #94a3b8) 72deg,
    color-mix(in srgb, var(--tier-ink) 74%, #64748b) 150deg,
    color-mix(in srgb, var(--tier-light) 85%, #ffffff) 230deg,
    color-mix(in srgb, var(--tier-core) 86%, #64748b) 310deg,
    color-mix(in srgb, var(--tier-light) 92%, #ffffff) 360deg
  );
}
.dark .maf-subtle[class*='maf-tier-'] .maf-bezel {
  background: conic-gradient(
    from 130deg,
    color-mix(in srgb, var(--tier-glow) 82%, #e2e8f0) 0deg,
    color-mix(in srgb, var(--tier-core) 78%, #1e293b) 75deg,
    color-mix(in srgb, var(--tier-ink) 75%, #0f172a) 155deg,
    color-mix(in srgb, var(--tier-glow) 72%, #cbd5e1) 235deg,
    color-mix(in srgb, var(--tier-core) 76%, #1e293b) 310deg,
    color-mix(in srgb, var(--tier-glow) 82%, #e2e8f0) 360deg
  );
}
.maf-subtle.maf-tier-0 .maf-bezel {
  background: linear-gradient(140deg, #e2e8f0 0%, #cbd5e1 100%);
}
.dark .maf-subtle.maf-tier-0 .maf-bezel {
  background: linear-gradient(140deg, #475569 0%, #334155 100%);
}
.maf-subtle.maf-tier-6 .maf-bezel {
  background: conic-gradient(from 120deg, #fff5cc 0deg, #dfba62 55deg, #3a3022 120deg, #f7dd8b 200deg, #463928 275deg, #cf9f3d 330deg, #fff5cc 360deg);
}
.maf-subtle.maf-interactive:hover .maf-bezel {
  transform: none;
}

/* Outward Sculpted SVG Wing & Crest Overlay */
.maf-crest-svg {
  position: absolute;
  left: -34%;
  top: -24%;
  width: 168%;
  height: 148%;
  pointer-events: none;
  overflow: visible;
  transition: transform 0.24s cubic-bezier(0.22, 1, 0.36, 1), filter 0.24s ease;
}

.maf-crest-back {
  z-index: 0;
  filter: drop-shadow(0 2px 4px rgba(15, 23, 42, 0.18));
}

.dark .maf-crest-back {
  filter: drop-shadow(0 3px 6px rgba(0, 0, 0, 0.55));
}

.maf-crest-front {
  z-index: 6;
  filter: drop-shadow(0 2px 3px rgba(24, 18, 10, 0.32));
}

.maf-interactive:hover .maf-crest-back {
  transform: scale(1.045);
}

.maf-interactive:hover .maf-crest-front {
  transform: translateY(-1px) scale(1.04);
}

/* Ambient Halo */
.maf-halo {
  position: absolute;
  inset: -6px;
  z-index: -1;
  border-radius: calc(var(--maf-radius) + 6px);
  background: radial-gradient(circle, color-mix(in srgb, var(--tier-glow) 28%, transparent) 0%, transparent 72%);
  opacity: 0.68;
  pointer-events: none;
  transition: opacity 0.25s ease, transform 0.25s ease;
}

.maf-interactive:hover .maf-halo {
  opacity: 0.95;
  transform: scale(1.08);
}

/* Bezel Ring */
.maf-bezel {
  position: relative;
  z-index: 2;
  width: 100%;
  height: 100%;
  border-radius: var(--maf-radius);
  padding: var(--maf-bezel-pad);
  background: linear-gradient(145deg, rgba(148, 163, 184, 0.42), rgba(226, 232, 240, 0.72), rgba(148, 163, 184, 0.35));
  box-shadow:
    0 2px 8px -2px rgba(15, 23, 42, 0.14),
    inset 0 1px 0 rgba(255, 255, 255, 0.65);
  overflow: hidden;
  transition: transform 0.22s ease, box-shadow 0.22s ease;
}

.dark .maf-bezel {
  background: linear-gradient(145deg, rgba(100, 116, 139, 0.45), rgba(148, 163, 184, 0.25), rgba(51, 65, 85, 0.6));
  box-shadow:
    0 4px 12px -3px rgba(0, 0, 0, 0.5),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
}

.maf-interactive:hover .maf-bezel {
  transform: translateY(-0.5px);
}

/* Specular Diagonal Sheen Sweep (Lv.4+) */
.maf-sheen {
  position: absolute;
  inset: -40%;
  background: linear-gradient(
    115deg,
    transparent 35%,
    rgba(255, 255, 255, 0.62) 50%,
    transparent 65%
  );
  transform: translateX(-120%) rotate(15deg);
  animation: maf-sweep 5.5s ease-in-out infinite;
  pointer-events: none;
}

/* Groove Separating Bezel and Avatar Content */
.maf-groove {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
  border-radius: calc(var(--maf-radius) - var(--maf-bezel-pad));
  padding: var(--maf-groove-pad);
  background: #ffffff;
}

.dark .maf-groove {
  background: #0f172a;
}

.maf-avatar {
  width: 100%;
  height: 100%;
  border-radius: calc(var(--maf-radius) - var(--maf-bezel-pad) - var(--maf-groove-pad));
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, #149689 0%, #0ea5e9 100%);
  color: #ffffff;
  font-weight: 700;
  font-size: var(--maf-font);
  letter-spacing: 0.02em;
  box-shadow: inset 0 1px 2px rgba(255, 255, 255, 0.3);
}

.maf-initials {
  line-height: 1;
  user-select: none;
}

/* ==================== 7-TIER LUXURY MATERIALS (LIGHT-FRIENDLY & LUMINOUS) ==================== */

/* Lv.0 Standard: Clean Frosted Glass */
.maf-tier-0 .maf-bezel {
  background: linear-gradient(145deg, #cbd5e1 0%, #f1f5f9 50%, #94a3b8 100%);
}
.dark .maf-tier-0 .maf-bezel {
  background: linear-gradient(145deg, #475569 0%, #94a3b8 50%, #334155 100%);
}

/* Lv.1 Silver: Brushed Titanium */
.maf-tier-1 .maf-bezel {
  background: conic-gradient(from 135deg, #f1f6fb 0deg, #a6bacf 70deg, #6b7f96 145deg, #e5eff8 225deg, #8399b0 300deg, #f1f6fb 360deg);
  box-shadow:
    0 3px 10px -2px rgba(71, 85, 105, 0.28),
    inset 0 1px 1px rgba(255, 255, 255, 0.88);
}
.maf-tier-1 .maf-avatar {
  background: linear-gradient(135deg, #5d7690 0%, #7f97af 55%, #4b6279 100%);
}

/* Lv.2 Gold: Satin Champagne Gold */
.maf-tier-2 .maf-bezel {
  background: conic-gradient(from 120deg, #fff6d1 0deg, #ebb958 65deg, #a86b21 150deg, #fde999 230deg, #cb862e 305deg, #fff6d1 360deg);
  box-shadow:
    0 4px 12px -3px rgba(180, 108, 35, 0.36),
    0 0 0 1px rgba(245, 212, 144, 0.5);
}
.maf-tier-2 .maf-avatar {
  background: linear-gradient(135deg, #c67c22 0%, #e09c3b 55%, #9f5d15 100%);
}

/* Lv.3 Platinum: Emerald-Platinum Dual Sheen */
.maf-tier-3 .maf-bezel {
  background: conic-gradient(from 130deg, #ebfffa 0deg, #66d4bc 65deg, #2b7167 150deg, #cdfaef 235deg, #419b8c 300deg, #ebfffa 360deg);
  box-shadow:
    0 4px 12px -3px rgba(48, 114, 103, 0.36),
    0 0 0 1px rgba(159, 230, 212, 0.48);
}
.maf-tier-3 .maf-avatar {
  background: linear-gradient(135deg, #1b8a7d 0%, #2ab7a6 58%, #156e65 100%);
}

/* Lv.4 Diamond: Royal Sapphire Prism */
.maf-tier-4 .maf-bezel {
  background: conic-gradient(from 125deg, #f2f6ff 0deg, #82a7f9 55deg, #2a52b5 135deg, #d1e0ff 215deg, #4677e6 290deg, #f2f6ff 360deg);
  box-shadow:
    0 4px 14px -3px rgba(59, 109, 224, 0.42),
    0 0 0 1px rgba(169, 196, 255, 0.56);
}
.maf-tier-4 .maf-avatar {
  background: linear-gradient(135deg, #2f64d6 0%, #5288f6 55%, #2349a6 100%);
}

/* Lv.5 Starlight: Nebula Amethyst Aurora */
.maf-tier-5 .maf-bezel {
  background: conic-gradient(from 120deg, #f7eeff 0deg, #bb95f4 55deg, #654399 135deg, #f2d2ff 210deg, #9568f6 285deg, #f7eeff 360deg);
  box-shadow:
    0 5px 15px -3px rgba(124, 58, 237, 0.4),
    0 0 0 1px rgba(213, 196, 238, 0.58);
}
.maf-tier-5 .maf-avatar {
  background: linear-gradient(135deg, #7747c7 0%, #9b6ee6 55%, #5c379e 100%);
}

/* Lv.6 King: Satin Bronze-Obsidian & 24K Gold (Light-Balanced) */
.maf-tier-6 .maf-bezel {
  background: conic-gradient(from 110deg, #fff5cc 0deg, #dfba62 44deg, #3c3326 105deg, #f7dd8b 180deg, #4a3e2e 255deg, #cf9f3d 320deg, #fff5cc 360deg);
  box-shadow:
    0 5px 16px -4px rgba(58, 45, 22, 0.46),
    0 0 0 1px rgba(212, 175, 90, 0.68),
    inset 0 0 5px rgba(248, 222, 146, 0.42);
}
.maf-tier-6 .maf-groove {
  background: #f8f2e4;
}
.maf-tier-6 .maf-avatar {
  background: linear-gradient(145deg, #4b4030 0%, #2f281e 65%, #52432d 100%);
  color: #fbe5a2;
}
.dark .maf-tier-6 .maf-bezel {
  background: conic-gradient(from 110deg, #fff1be 0deg, #d4af5a 40deg, #1c1813 105deg, #f6d57a 180deg, #241e17 255deg, #c99d3b 320deg, #fff1be 360deg);
  box-shadow:
    0 6px 20px -4px rgba(12, 9, 5, 0.78),
    0 0 0 1px rgba(212, 175, 90, 0.7),
    inset 0 0 6px rgba(242, 210, 124, 0.35);
}
.dark .maf-tier-6 .maf-groove {
  background: #14110d;
}
.dark .maf-tier-6 .maf-avatar {
  background: linear-gradient(145deg, #29231a 0%, #16130f 65%, #342a1b 100%);
  color: #f6d57a;
}

/* Frameless Emblem Anchor (Transparent, no solid white circle halo) */
.maf-badge-seat {
  position: absolute;
  z-index: 7;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: transparent;
  box-shadow: none;
  pointer-events: none;
}

.maf-xs .maf-badge-seat { right: -3px; bottom: -3px; width: 13px; height: 13px; }
.maf-sm .maf-badge-seat { right: -3px; bottom: -3px; width: 15px; height: 15px; }
.maf-md .maf-badge-seat { right: -4px; bottom: -4px; width: 20px; height: 20px; }
.maf-lg .maf-badge-seat { right: -5px; bottom: -5px; width: 28px; height: 28px; }

.maf-badge-svg {
  width: 100%;
  height: 100%;
  filter: drop-shadow(0 1.5px 2.5px rgba(15, 23, 42, 0.34));
}

.dark .maf-badge-svg {
  filter: drop-shadow(0 1.5px 3.5px rgba(0, 0, 0, 0.72));
}

@keyframes maf-sweep {
  0%, 62% {
    transform: translateX(-130%) rotate(15deg);
  }
  84% {
    transform: translateX(130%) rotate(15deg);
  }
  100% {
    transform: translateX(130%) rotate(15deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .maf-sheen {
    animation: none;
    display: none;
  }
}
</style>
