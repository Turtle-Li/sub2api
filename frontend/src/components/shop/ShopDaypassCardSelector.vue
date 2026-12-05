<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import type { ShopDaypassCard, ShopDaypassCards } from '@/types/shop'
import { daypassDateTime } from './daypassCheckout'

const props = withDefaults(defineProps<{
  inventory?: ShopDaypassCards
  loading?: boolean
  error?: boolean
  disabled: boolean
}>(), {
  inventory: undefined,
  loading: false,
  error: false,
})
const emit = defineEmits<{ retry: [] }>()
const mode = defineModel<'renew' | 'new'>('mode', { required: true })
const cardId = defineModel<number | null>('cardId', { required: true })

const labels: Record<ShopDaypassCard['status'], string> = {
  active: '使用中',
  scheduled: '待生效',
  expired: '已过期',
}
const plans: Record<ShopDaypassCard['last_duration_days'], string> = { 0: '旧卡', 1: '日卡', 7: '周卡' }

const isLoading = computed(() => props.loading || (!props.error && !props.inventory))
const isReady = computed(() => !isLoading.value && !props.error && !!props.inventory)
const cards = computed(() => props.inventory?.cards ?? [])
const hasCards = computed(() => cards.value.length > 0)
const allExpired = computed(() => cards.value.length > 1 && cards.value.every(card => card.status === 'expired'))
const showCards = computed(() => isReady.value && mode.value === 'renew' && hasCards.value)
const cardHint = computed(() => {
  if (allExpired.value) return '这些卡已过期，选一张恢复使用。'
  if (cards.value.length === 1) return '已默认选中你的历史卡，付款后沿用原 Key。'
  return '选择要续费的卡，付款后沿用原 Key。'
})
</script>

<template>
  <div class="grid gap-3" data-testid="daypass-card-selector">
    <fieldset class="min-w-0" :disabled="disabled || !isReady">
      <legend class="text-sm font-semibold leading-5 text-gray-900 dark:text-gray-100">购买方式</legend>
      <div class="mt-1.5 grid grid-cols-2 gap-1 rounded-xl border border-gray-200 bg-gray-50 p-1 dark:border-gray-700 dark:bg-gray-800/70">
        <label class="mode-choice" :class="{ selected: isReady && mode === 'renew' }">
          <input type="radio" name="daypass-mode" value="renew" :checked="isReady && mode === 'renew'" :disabled="!isReady || !hasCards" @change="mode = 'renew'" />
          <span><strong>续费已有卡</strong><small>继续用原 Key</small></span>
        </label>
        <label class="mode-choice" :class="{ selected: isReady && mode === 'new' }">
          <input type="radio" name="daypass-mode" value="new" :checked="isReady && mode === 'new'" :disabled="!isReady" @change="mode = 'new'" />
          <span><strong>另购一张卡</strong><small>独立新 Key</small></span>
        </label>
      </div>
    </fieldset>

    <fieldset class="min-w-0" :disabled="disabled || isLoading">
      <legend class="sr-only">选择已有卡</legend>
      <div class="flex h-5 items-center justify-between gap-2">
        <span class="shrink-0 text-sm font-semibold leading-5 text-gray-900 dark:text-gray-100" aria-hidden="true">
          {{ isReady && mode === 'new' ? '新卡发放说明' : '续费哪张卡？' }}
        </span>
        <span v-if="isLoading" class="inline-flex items-center gap-1.5 truncate text-xs leading-4 text-gray-500 dark:text-gray-400" role="status">
          <span class="h-1.5 w-1.5 shrink-0 animate-pulse rounded-full bg-primary-500 motion-reduce:animate-none" aria-hidden="true"></span>
          正在读取你的卡…
        </span>
        <span v-else-if="error" class="truncate text-xs leading-4 text-red-600 dark:text-red-400">读取失败</span>
        <span v-else-if="showCards" class="truncate text-xs leading-4 tabular-nums text-gray-500 dark:text-gray-400">共 {{ cards.length }} 张</span>
        <span v-else-if="isReady && !hasCards" class="truncate text-xs leading-4 text-gray-500 dark:text-gray-400">暂无历史卡</span>
        <span v-else class="truncate text-xs leading-4 text-gray-500 dark:text-gray-400">独立新 Key</span>
      </div>

      <div class="card-slot mt-1.5" :aria-busy="isLoading ? 'true' : undefined" data-testid="daypass-card-slot">
        <template v-if="isLoading">
          <div class="mb-1.5 flex h-4 items-center" aria-hidden="true">
            <span class="h-3 w-40 animate-pulse rounded bg-gray-200 dark:bg-gray-700 motion-reduce:animate-none"></span>
          </div>
          <div class="grid flex-1 content-start gap-2 overflow-hidden" aria-hidden="true">
            <div v-for="n in 2" :key="n" class="card-choice card-choice--skeleton">
              <span class="h-4 w-4 shrink-0 rounded-full border border-gray-300 bg-gray-100 dark:border-gray-600 dark:bg-gray-800"></span>
              <span class="plan-mark plan-mark--skeleton">
                <span class="h-3 w-6 animate-pulse rounded bg-gray-200 dark:bg-gray-700 motion-reduce:animate-none"></span>
                <span class="h-0.5 w-full rounded-sm bg-gray-200 dark:bg-gray-700"></span>
              </span>
              <span class="card-meta">
                <span class="flex items-center gap-1.5">
                  <span class="h-3.5 w-14 animate-pulse rounded bg-gray-200 dark:bg-gray-700 motion-reduce:animate-none"></span>
                  <span class="h-3 w-16 animate-pulse rounded bg-gray-100 dark:bg-gray-800 motion-reduce:animate-none"></span>
                </span>
                <span class="h-4 w-11 animate-pulse rounded-full bg-gray-100 dark:bg-gray-800 motion-reduce:animate-none"></span>
                <span class="col-span-2 mt-0.5 h-3 w-28 animate-pulse rounded bg-gray-100 dark:bg-gray-800 motion-reduce:animate-none"></span>
              </span>
            </div>
          </div>
        </template>

        <div v-else-if="error" class="card-empty">
          <p class="flex items-center gap-1.5 text-sm text-gray-700 dark:text-gray-300" role="alert">
            <Icon name="exclamationCircle" class="h-4 w-4 shrink-0 text-red-500 dark:text-red-400" aria-hidden="true" />
            暂时无法读取你的卡。
          </p>
          <button
            type="button"
            class="inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-gray-200 bg-white px-4 text-sm font-medium text-primary-700 transition-colors hover:border-primary-300 hover:bg-primary-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-gray-700 dark:bg-gray-800 dark:text-primary-300 dark:hover:border-primary-700 dark:hover:bg-primary-950/40"
            @click="emit('retry')"
          >
            <Icon name="refresh" class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            重新读取
          </button>
        </div>

        <template v-else-if="showCards && inventory">
          <p class="mb-1.5 h-4 truncate text-xs leading-4 text-gray-600 dark:text-gray-400">
            {{ cardHint }}
          </p>
          <div class="grid flex-1 content-start gap-2 overflow-y-auto overscroll-contain pr-0.5">
            <label v-for="card in cards" :key="card.card_id" class="card-choice" :class="{ selected: cardId === card.card_id }">
              <input v-model="cardId" type="radio" name="daypass-card" :value="card.card_id" />
              <span class="plan-mark" :class="{ 'plan-mark--active': card.status === 'active' }">
                <span class="sr-only">上次套餐：</span>{{ plans[card.last_duration_days] }}
                <span v-if="card.last_duration_days" aria-hidden="true" class="plan-ticks" :class="{ 'plan-ticks--week': card.last_duration_days === 7 }"></span>
              </span>
              <span class="card-meta">
                <span class="card-id"><strong>卡 {{ card.card_id }}</strong><small>尾号 <span class="font-mono">{{ card.key_suffix }}</span></small></span>
                <span class="card-status" :class="{ 'card-status--active': card.status === 'active' }">{{ labels[card.status] }}</span>
                <span class="card-clock">
                  <Icon name="clock" class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                  <span class="sr-only">到期时间：</span>
                  <time :datetime="new Date(card.expires_at * 1000).toISOString()">{{ daypassDateTime(card.expires_at, inventory.server_time) }}</time>
                </span>
                <span v-if="card.next_starts_at" class="card-clock pl-[1.125rem]">生效 {{ daypassDateTime(card.next_starts_at, inventory.server_time) }}</span>
              </span>
            </label>
            <p v-if="cards.length === 1" class="flex min-h-[3.75rem] items-center rounded-lg border border-dashed border-gray-200/90 bg-white/50 px-3 text-xs leading-5 text-gray-500 dark:border-gray-700/70 dark:bg-gray-900/40 dark:text-gray-400">
              如需使用独立新 Key，可在上方切换「另购一张卡」。
            </p>
          </div>
        </template>

        <div v-else class="card-empty card-empty--info">
          <div class="flex items-start gap-2.5 text-left">
            <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-primary-50 text-primary-700 dark:bg-primary-900/40 dark:text-primary-300" aria-hidden="true">
              <Icon name="key" class="h-4 w-4" />
            </span>
            <div class="min-w-0">
              <p class="text-sm font-medium leading-5 text-gray-900 dark:text-gray-100">
                {{ hasCards ? '本次将发放独立新 Key' : '没有可续费的卡。另购会发放新 Key。' }}
              </p>
              <p class="mt-1 text-xs leading-5 text-gray-600 dark:text-gray-400">
                {{ hasCards ? '不影响已有卡的额度与到期时间，付款确认后立即开始计时。' : '付款确认后自动生成专属 DeepSeek API Key，后续可直接在此页续费。' }}
              </p>
            </div>
          </div>
        </div>
      </div>
    </fieldset>
  </div>
</template>

<style scoped>
.mode-choice, .card-choice {
  @apply cursor-pointer rounded-lg border border-transparent text-sm text-gray-900 transition-colors dark:text-gray-100;
}
.mode-choice {
  @apply flex min-h-11 items-start gap-1.5 px-1.5 py-1.5 sm:px-2;
}
.mode-choice strong, .card-id strong { @apply block font-semibold; }
.mode-choice small, .card-id small { @apply block text-xs text-gray-600 dark:text-gray-400; }
.mode-choice input, .card-choice input { @apply shrink-0 accent-primary-700 dark:accent-primary-400; }
.mode-choice input { @apply mt-1; }
.mode-choice.selected {
  @apply border-primary-300 bg-white shadow-sm dark:border-primary-700 dark:bg-gray-900;
}
.mode-choice:has(input:disabled) { @apply cursor-not-allowed opacity-60; }
.mode-choice:has(input:focus-visible), .card-choice:has(input:focus-visible) {
  @apply ring-2 ring-primary-500 ring-offset-2 dark:ring-offset-gray-900;
}
.card-slot {
  @apply flex h-[11.5rem] flex-col rounded-xl border border-gray-200 bg-gray-50/70 p-2 dark:border-gray-700/80 dark:bg-gray-800/40;
}
.card-empty {
  @apply flex flex-1 flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-gray-200 bg-white/80 px-4 text-center dark:border-gray-700 dark:bg-gray-900/70;
}
.card-empty--info {
  @apply items-stretch px-3.5 py-3 text-left;
}
.card-choice {
  @apply grid min-h-16 grid-cols-[auto_2.625rem_minmax(0,1fr)] items-center gap-2 border-gray-200 bg-white p-2 dark:border-gray-700 dark:bg-gray-900;
}
.card-choice--skeleton {
  @apply cursor-default;
}
.card-choice.selected {
  @apply border-primary-600 bg-primary-50 ring-1 ring-inset ring-primary-600 dark:border-primary-400 dark:bg-primary-900/30 dark:ring-primary-400;
}
.plan-mark {
  @apply grid min-h-11 content-center justify-items-center gap-1 rounded-lg border border-dashed border-gray-300 bg-white px-1 text-xs font-semibold text-gray-600 dark:border-gray-600 dark:bg-gray-900 dark:text-gray-400;
}
.plan-mark--skeleton {
  @apply border-gray-200 bg-gray-50 dark:border-gray-700 dark:bg-gray-800/60;
}
.plan-mark--active {
  @apply border-solid border-primary-300 text-primary-700 dark:border-primary-700 dark:text-primary-300;
}
.plan-ticks { @apply h-0.5 w-full rounded-sm bg-current opacity-75; }
.plan-ticks--week {
  background: linear-gradient(90deg, currentColor calc(100% - 2px), transparent 0) 0 0 / calc((100% + 2px) / 7) 100% repeat-x;
}
.card-meta {
  @apply grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-x-1 gap-y-0.5;
}
.card-id { @apply flex min-w-0 flex-wrap items-baseline gap-x-1.5; }
.card-status {
  @apply inline-flex items-center gap-1 self-start whitespace-nowrap rounded-full bg-gray-100 px-1.5 py-0.5 text-xs text-gray-600 dark:bg-gray-800 dark:text-gray-300;
}
.card-status::before { @apply h-1.5 w-1.5 rounded-full border border-current; content: ''; }
.card-status--active {
  @apply bg-primary-50 text-primary-700 dark:bg-primary-900/60 dark:text-primary-300;
}
.card-status--active::before { @apply bg-current; }
.card-clock { @apply col-span-2 inline-flex min-w-0 items-center gap-1 text-xs tabular-nums text-gray-600 dark:text-gray-300; }
</style>
