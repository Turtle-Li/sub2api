<template>
  <div class="relative aspect-[16/9] w-full overflow-hidden rounded-t-2xl select-none">
    <!-- Compute Farm Artwork -->
    <svg
      v-if="game === 'farm'"
      viewBox="0 0 480 270"
      class="h-full w-full"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id="farm-sky" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="#0f766e" />
          <stop offset="55%" stop-color="#14b8a6" />
          <stop offset="100%" stop-color="#99f6e4" />
        </linearGradient>
        <linearGradient id="farm-meadow" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#15803d" />
          <stop offset="100%" stop-color="#065f46" />
        </linearGradient>
      </defs>
      <rect width="480" height="270" fill="url(#farm-sky)" />
      <!-- Sun & Soft Clouds -->
      <circle cx="395" cy="54" r="24" fill="#fef08a" opacity="0.92" />
      <circle cx="395" cy="54" r="36" fill="#fef08a" opacity="0.22" />
      <g fill="#ffffff" opacity="0.3">
        <rect x="44" y="34" width="68" height="16" rx="8" />
        <rect x="64" y="26" width="40" height="16" rx="8" />
        <rect x="210" y="48" width="58" height="13" rx="6.5" />
      </g>
      <!-- Rolling hills -->
      <path d="M0 148 Q120 112 248 142 T480 132 L480 270 L0 270 Z" fill="url(#farm-meadow)" />
      <!-- Isometric 3x2 Farm Plots -->
      <g transform="translate(88 126)">
        <g v-for="(plot, idx) in farmCells" :key="idx" :transform="`translate(${plot.x} ${plot.y})`">
          <rect width="88" height="46" rx="10" fill="#78350f" stroke="#b45309" stroke-width="2" />
          <rect x="6" y="6" width="76" height="34" rx="6" fill="#92400e" />
          <!-- Furrows -->
          <line x1="14" y1="18" x2="74" y2="18" stroke="#78350f" stroke-width="2" stroke-linecap="round" />
          <line x1="14" y1="28" x2="74" y2="28" stroke="#78350f" stroke-width="2" stroke-linecap="round" />
          <!-- Crop visual -->
          <g v-if="plot.kind === 'sprout'" transform="translate(44 16)">
            <path d="M0 8 L0 -4" stroke="#4ade80" stroke-width="3" stroke-linecap="round" />
            <ellipse cx="-7" cy="-4" rx="7" ry="4" transform="rotate(-24 -7 -4)" fill="#86efac" />
            <ellipse cx="7" cy="-5" rx="7" ry="4" transform="rotate(24 7 -5)" fill="#4ade80" />
          </g>
          <g v-else-if="plot.kind === 'berry'" transform="translate(44 16)">
            <circle cx="-10" cy="1" r="6" fill="#38bdf8" />
            <circle cx="0" cy="-4" r="7" fill="#0ea5e9" />
            <circle cx="10" cy="1" r="6" fill="#38bdf8" />
            <circle cx="0" cy="-7" r="2.2" fill="#e0f2fe" />
          </g>
          <g v-else-if="plot.kind === 'melon'" transform="translate(44 14)">
            <ellipse cx="0" cy="2" rx="14" ry="11" fill="#f59e0b" stroke="#fef08a" stroke-width="1.6" />
            <path d="M-5 -8 Q0 2 -5 12 M5 -8 Q0 2 5 12" fill="none" stroke="#d97706" stroke-width="1.5" />
            <circle cx="-15" cy="-10" r="3" fill="#fef08a" />
          </g>
          <g v-else-if="plot.kind === 'lotus'" transform="translate(44 14)">
            <ellipse cx="0" cy="6" rx="15" ry="6" fill="#10b981" />
            <path d="M0 -10 C6 -2 10 2 0 7 C-10 2 -6 -2 0 -10 Z" fill="#f472b6" />
            <path d="M-11 -4 C-3 -2 0 2 -4 7 C-12 5 -13 0 -11 -4 Z" fill="#f9a8d4" />
            <path d="M11 -4 C3 -2 0 2 4 7 C12 5 13 0 11 -4 Z" fill="#f9a8d4" />
          </g>
        </g>
      </g>
      <!-- Floating Coin Chip -->
      <g transform="translate(24 22)">
        <rect width="128" height="30" rx="15" fill="#0f172a" opacity="0.58" />
        <circle cx="18" cy="15" r="7" fill="#fbbf24" />
        <text x="32" y="19" fill="#f8fafc" font-size="11.5" font-weight="600" font-family="ui-monospace, monospace">COMPUTE FARM</text>
      </g>
    </svg>

    <!-- Turtle Jump 429 Artwork -->
    <svg
      v-else-if="game === 'turtle_run'"
      viewBox="0 0 480 270"
      class="h-full w-full"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id="run-bg" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#0f172a" />
          <stop offset="60%" stop-color="#1e293b" />
          <stop offset="100%" stop-color="#0f766e" />
        </linearGradient>
      </defs>
      <rect width="480" height="270" fill="url(#run-bg)" />
      <!-- Subtle Speed Grid -->
      <g stroke="#334155" stroke-width="1" opacity="0.45">
        <line x1="0" y1="210" x2="480" y2="210" stroke="#14b8a6" stroke-width="2" />
        <line x1="36" y1="70" x2="120" y2="70" stroke-dasharray="6 6" />
        <line x1="250" y1="54" x2="360" y2="54" stroke-dasharray="6 6" />
      </g>
      <!-- Jumping Turtle -->
      <g transform="translate(106 112)">
        <!-- Motion trail -->
        <path d="M-36 32 Q-16 28 -4 18" stroke="#2dd4bf" stroke-width="3" stroke-linecap="round" opacity="0.55" fill="none" />
        <path d="M-28 44 Q-12 40 2 32" stroke="#2dd4bf" stroke-width="2" stroke-linecap="round" opacity="0.35" fill="none" />
        <!-- Shell -->
        <path d="M8 28 C8 4 56 4 56 28 Z" fill="#10b981" stroke="#a7f3d0" stroke-width="2" />
        <path d="M20 26 L26 13 L38 13 L44 26" fill="none" stroke="#065f46" stroke-width="2" />
        <!-- Body & Head -->
        <rect x="4" y="27" width="56" height="9" rx="4.5" fill="#6ee7b7" />
        <circle cx="64" cy="24" r="9" fill="#6ee7b7" />
        <circle cx="67" cy="22" r="2.2" fill="#0f172a" />
        <!-- Legs -->
        <rect x="14" y="34" width="9" height="8" rx="3" fill="#34d399" />
        <rect x="42" y="34" width="9" height="8" rx="3" fill="#34d399" />
      </g>
      <!-- 429 & 503 Obstacles -->
      <g transform="translate(248 164)">
        <rect width="62" height="46" rx="8" fill="#ef4444" stroke="#fca5a5" stroke-width="2" />
        <text x="31" y="29" text-anchor="middle" fill="#ffffff" font-size="16" font-weight="800" font-family="ui-monospace, monospace">429</text>
      </g>
      <g transform="translate(366 174)">
        <rect width="56" height="36" rx="8" fill="#f97316" stroke="#fdba74" stroke-width="2" />
        <text x="28" y="24" text-anchor="middle" fill="#ffffff" font-size="14" font-weight="800" font-family="ui-monospace, monospace">503</text>
      </g>
      <!-- Cache Hit Orb -->
      <g transform="translate(314 96)">
        <circle cx="0" cy="0" r="18" fill="#38bdf8" opacity="0.22" />
        <circle cx="0" cy="0" r="11" fill="#38bdf8" stroke="#e0f2fe" stroke-width="1.8" />
        <text x="0" y="4" text-anchor="middle" fill="#0f172a" font-size="9" font-weight="800" font-family="ui-monospace, monospace">HIT</text>
      </g>
      <g transform="translate(24 22)">
        <rect width="126" height="30" rx="15" fill="#020617" opacity="0.6" />
        <text x="16" y="19" fill="#5eead4" font-size="11.5" font-weight="700" font-family="ui-monospace, monospace">TURTLE RUN 429</text>
      </g>
    </svg>

    <!-- 2048 Artwork -->
    <svg
      v-else-if="game === '2048'"
      viewBox="0 0 480 270"
      class="h-full w-full"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id="g2048-bg" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#fef3c7" />
          <stop offset="100%" stop-color="#fde68a" />
        </linearGradient>
      </defs>
      <rect width="480" height="270" fill="url(#g2048-bg)" />
      <!-- Centered 4x4 Mini Board -->
      <g transform="translate(136 28)">
        <rect width="208" height="214" rx="18" fill="#b45309" opacity="0.18" />
        <rect x="6" y="6" width="196" height="202" rx="14" fill="#d6c5b3" />
        <g v-for="tile in tiles2048" :key="`${tile.r}-${tile.c}`" :transform="`translate(${14 + tile.c * 46} ${14 + tile.r * 48})`">
          <rect width="40" height="42" rx="8" :fill="tile.bg" />
          <text
            v-if="tile.label"
            x="20"
            y="26"
            text-anchor="middle"
            :fill="tile.fg"
            :font-size="tile.label.length >= 4 ? 11 : 13"
            font-weight="800"
            font-family="ui-sans-serif, system-ui, sans-serif"
          >
            {{ tile.label }}
          </text>
        </g>
      </g>
      <g transform="translate(24 22)">
        <rect width="84" height="30" rx="15" fill="#78350f" opacity="0.82" />
        <text x="42" y="19" text-anchor="middle" fill="#fef3c7" font-size="12" font-weight="700" font-family="ui-monospace, monospace">2048</text>
      </g>
    </svg>

    <!-- Minesweeper Artwork -->
    <svg
      v-else
      viewBox="0 0 480 270"
      class="h-full w-full"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id="mine-bg" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="#1e293b" />
          <stop offset="100%" stop-color="#312e81" />
        </linearGradient>
      </defs>
      <rect width="480" height="270" fill="url(#mine-bg)" />
      <!-- Centered Grid -->
      <g transform="translate(124 38)">
        <rect width="232" height="194" rx="16" fill="#0f172a" stroke="#475569" stroke-width="1.5" />
        <g v-for="cell in mineCells" :key="`${cell.r}-${cell.c}`" :transform="`translate(${16 + cell.c * 40} ${17 + cell.r * 40})`">
          <rect
            width="34"
            height="34"
            rx="7"
            :fill="cell.open ? '#1e293b' : '#334155'"
            :stroke="cell.open ? '#334155' : '#64748b'"
            stroke-width="1.2"
          />
          <text
            v-if="cell.num"
            x="17"
            y="23"
            text-anchor="middle"
            :fill="cell.color"
            font-size="16"
            font-weight="800"
            font-family="ui-monospace, monospace"
          >
            {{ cell.num }}
          </text>
          <!-- Flag -->
          <g v-else-if="cell.flag" transform="translate(11 8)">
            <line x1="4" y1="2" x2="4" y2="18" stroke="#e2e8f0" stroke-width="2" stroke-linecap="round" />
            <path d="M5 2 L16 6.5 L5 11 Z" fill="#f43f5e" />
          </g>
        </g>
      </g>
      <g transform="translate(24 22)">
        <rect width="122" height="30" rx="15" fill="#020617" opacity="0.65" />
        <text x="16" y="19" fill="#c7d2fe" font-size="11.5" font-weight="700" font-family="ui-monospace, monospace">MINESWEEPER</text>
      </g>
    </svg>
  </div>
</template>

<script setup lang="ts">
defineProps<{
  game: 'farm' | 'turtle_run' | '2048' | 'minesweeper'
}>()

const farmCells = [
  { x: 0, y: 0, kind: 'sprout' },
  { x: 108, y: 0, kind: 'berry' },
  { x: 216, y: 0, kind: 'melon' },
  { x: 0, y: 60, kind: 'melon' },
  { x: 108, y: 60, kind: 'lotus' },
  { x: 216, y: 60, kind: 'sprout' },
]

const tiles2048 = [
  { r: 0, c: 0, label: '2', bg: '#eee4da', fg: '#776e65' },
  { r: 0, c: 1, label: '8', bg: '#f2b179', fg: '#ffffff' },
  { r: 0, c: 2, label: '64', bg: '#f65e3b', fg: '#ffffff' },
  { r: 0, c: 3, label: '', bg: '#cdc1b4', fg: '#776e65' },
  { r: 1, c: 0, label: '4', bg: '#ede0c8', fg: '#776e65' },
  { r: 1, c: 1, label: '32', bg: '#f67c5f', fg: '#ffffff' },
  { r: 1, c: 2, label: '256', bg: '#edcc61', fg: '#ffffff' },
  { r: 1, c: 3, label: '16', bg: '#f59563', fg: '#ffffff' },
  { r: 2, c: 0, label: '', bg: '#cdc1b4', fg: '#776e65' },
  { r: 2, c: 1, label: '128', bg: '#edcf72', fg: '#ffffff' },
  { r: 2, c: 2, label: '2048', bg: '#eab308', fg: '#ffffff' },
  { r: 2, c: 3, label: '512', bg: '#edc850', fg: '#ffffff' },
  { r: 3, c: 0, label: '2', bg: '#eee4da', fg: '#776e65' },
  { r: 3, c: 1, label: '16', bg: '#f59563', fg: '#ffffff' },
  { r: 3, c: 2, label: '64', bg: '#f65e3b', fg: '#ffffff' },
  { r: 3, c: 3, label: '4', bg: '#ede0c8', fg: '#776e65' },
]

const mineCells = [
  { r: 0, c: 0, open: true, num: '1', color: '#38bdf8' },
  { r: 0, c: 1, open: false, flag: true },
  { r: 0, c: 2, open: true, num: '2', color: '#4ade80' },
  { r: 0, c: 3, open: true, num: '1', color: '#38bdf8' },
  { r: 0, c: 4, open: false },
  { r: 1, c: 0, open: true, num: '1', color: '#38bdf8' },
  { r: 1, c: 1, open: true, num: '2', color: '#4ade80' },
  { r: 1, c: 2, open: false, flag: true },
  { r: 1, c: 3, open: true, num: '2', color: '#4ade80' },
  { r: 1, c: 4, open: false },
  { r: 2, c: 0, open: true },
  { r: 2, c: 1, open: true, num: '1', color: '#38bdf8' },
  { r: 2, c: 2, open: true, num: '3', color: '#fb7185' },
  { r: 2, c: 3, open: false, flag: true },
  { r: 2, c: 4, open: false },
  { r: 3, c: 0, open: true },
  { r: 3, c: 1, open: true },
  { r: 3, c: 2, open: true, num: '2', color: '#4ade80' },
  { r: 3, c: 3, open: true, num: '2', color: '#4ade80' },
  { r: 3, c: 4, open: false },
]
</script>
