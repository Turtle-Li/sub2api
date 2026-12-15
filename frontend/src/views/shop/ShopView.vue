<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { shopAPI } from '@/api/shop'
import { shopDuration, type ShopProduct } from '@/types/shop'
import { shopPriceRange } from '@/utils/shopSku'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
const products = ref<ShopProduct[]>([])
const category = ref('')
const loading = ref(true)
const error = ref('')

const categories = computed(() => [...new Set(products.value.map(p => p.category).filter(Boolean))])
const visibleProducts = computed(() => products.value.filter(p => !category.value || p.category === category.value))

const coverStyles = [
  'bg-[radial-gradient(circle_at_80%_20%,rgba(139,92,246,0.44),transparent_58%),linear-gradient(155deg,#2a234c_0%,#1b202e_100%)]',
  'bg-[radial-gradient(circle_at_80%_20%,rgba(14,165,233,0.38),transparent_58%),linear-gradient(155deg,#18344b_0%,#1b202e_100%)]',
  'bg-[radial-gradient(circle_at_80%_20%,rgba(244,63,94,0.36),transparent_58%),linear-gradient(155deg,#3b2038_0%,#1b202e_100%)]',
]

function fulfillmentLabel(product: ShopProduct): string {
  return product.fulfillment_mode === 'session_topup' ? '自动加密交付' : '专属规格履约'
}

function skuMetaLabel(product: ShopProduct): string {
  const count = product.skus?.length ?? 0
  if (count > 1) return `${count} SKU 可选`
  return product.category || '现货直发'
}

async function load() {
  loading.value = true
  error.value = ''
  try { products.value = (await shopAPI.products()).data }
  catch { error.value = '商城加载失败，请重试。' }
  finally { loading.value = false }
}
onMounted(load)
</script>

<template>
  <AppLayout>
    <div class="space-y-6">
      <!-- Style A Header + Inline Category Pills (09-shop-orders.png) -->
      <header class="flex flex-wrap items-end justify-between gap-4">
        <div class="min-w-0">
          <div class="flex items-center gap-2.5">
            <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">{{ category || '精选商城' }}</h1>
            <span v-if="!loading && !error" class="rounded-full border border-gray-200 bg-gray-100 px-2.5 py-0.5 font-mono text-xs text-gray-500 dark:border-white/10 dark:bg-white/[0.05] dark:text-zinc-400">
              {{ visibleProducts.length }} 款
            </span>
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-zinc-400">
            独立商品 SKU 加密交付、自动核销与专属规格履约，订单状态实时同步。
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2.5">
          <div
            v-if="categories.length > 1"
            class="inline-flex flex-wrap items-center rounded-full border border-gray-200 bg-white p-1 dark:border-white/10 dark:bg-white/[0.04]"
            role="group"
            aria-label="商品分类"
          >
            <button
              type="button"
              class="rounded-full px-3.5 py-1.5 text-xs font-medium transition-colors"
              :class="category === '' ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              :aria-pressed="category === ''"
              @click="category = ''"
            >
              全部商品
            </button>
            <button
              v-for="item in categories"
              :key="item"
              type="button"
              class="rounded-full px-3.5 py-1.5 text-xs font-medium transition-colors"
              :class="category === item ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              :aria-pressed="category === item"
              @click="category = item"
            >
              {{ item }}
            </button>
          </div>

          <RouterLink
            class="btn btn-secondary rounded-full px-4 py-2 text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-violet-400"
            to="/orders"
          >
            我的订单
          </RouterLink>
          <RouterLink
            v-if="auth.isAdmin"
            class="btn btn-secondary rounded-full px-4 py-2 text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-violet-400"
            to="/admin/shop/products"
          >
            商品配置
          </RouterLink>
        </div>
      </header>

      <div v-if="loading" role="status" class="card flex items-center justify-center gap-2.5 py-16 text-sm text-gray-500 dark:text-zinc-400">
        <Icon name="clock" size="md" class="animate-spin text-violet-400" aria-hidden="true" />
        <span>正在加载商品…</span>
      </div>

      <div v-else-if="error" role="alert" class="card flex flex-col items-start justify-between gap-4 border-red-200/80 p-6 sm:flex-row sm:items-center dark:border-red-900/40">
        <p class="text-sm text-gray-700 dark:text-gray-200">{{ error }}</p>
        <button type="button" class="btn btn-secondary min-h-[44px] shrink-0 rounded-full px-5" @click="load">重试</button>
      </div>

      <div v-else-if="!visibleProducts.length" class="card px-6 py-12 text-center">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ category ? '该分类暂无商品' : '暂无上架商品' }}</h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-zinc-400">{{ category ? '可以选择其他分类查看。' : '商品上架后会显示在这里。' }}</p>
        <RouterLink v-if="auth.isAdmin && !category" to="/admin/shop/products" class="btn btn-secondary mt-5 min-h-[44px] rounded-full px-5">配置商品</RouterLink>
      </div>

      <!-- 3-Column Visual Cover Product Cards (09-shop-orders.png) -->
      <section v-else aria-label="商品列表" class="grid grid-cols-1 items-stretch gap-5 md:grid-cols-2 lg:grid-cols-3">
        <article
          v-for="(product, idx) in visibleProducts"
          :key="product.id"
          class="us-stat-tile group flex min-w-0 flex-col overflow-hidden transition-all duration-200 hover:-translate-y-0.5 hover:border-white/25"
        >
          <!-- Ambient Gradient Visual Cover -->
          <div
            class="relative flex min-h-[138px] flex-col justify-between border-b border-white/[0.08] p-5 text-white"
            :class="coverStyles[idx % coverStyles.length]"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="rounded-md border border-white/15 bg-black/30 px-2.5 py-0.5 text-[11px] font-medium text-white/90 backdrop-blur-sm">
                {{ fulfillmentLabel(product) }}
              </span>
              <span class="rounded-md border border-white/15 bg-white/10 px-2.5 py-0.5 font-mono text-[11px] text-white/85 backdrop-blur-sm">
                {{ skuMetaLabel(product) }}
              </span>
            </div>

            <div class="mt-6 flex items-center gap-3">
              <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-white/15 bg-white/10 backdrop-blur-sm" aria-hidden="true">
                <PlatformIcon v-if="product.name.toLowerCase().includes('chatgpt')" platform="openai" size="md" />
                <Icon v-else :name="product.fulfillment_mode === 'session_topup' ? 'key' : 'user'" size="sm" />
              </span>
              <h2 class="min-w-0 break-words text-base font-bold leading-snug tracking-tight text-white">
                {{ product.name }}
              </h2>
            </div>
          </div>

          <!-- Description & Price Action Bar -->
          <div class="flex flex-1 flex-col justify-between p-5">
            <p class="line-clamp-2 min-h-[42px] break-words text-[13px] leading-relaxed text-gray-600 dark:text-zinc-400">
              {{ product.summary }}
            </p>

            <div class="mt-5 flex items-end justify-between gap-3 pt-2">
              <div class="min-w-0">
                <div class="flex flex-wrap items-baseline gap-x-1.5 gap-y-1">
                  <strong class="font-mono text-2xl font-bold leading-none tabular-nums tracking-tight text-gray-900 dark:text-white">
                    ¥{{ shopPriceRange(product).price.toFixed(2) }}
                  </strong>
                  <span v-if="shopPriceRange(product).multiple" class="text-xs text-gray-500 dark:text-zinc-400">起</span>
                  <span v-else class="text-xs text-gray-500 dark:text-zinc-400">/ {{ shopDuration(product) }}</span>
                </div>
              </div>
              <RouterLink
                :to="`/shop/products/${product.id}`"
                :aria-label="'查看' + product.name + '详情'"
                class="inline-flex shrink-0 items-center gap-1 rounded-full px-4 py-2 text-xs font-semibold transition-all active:scale-[0.98]"
                :class="
                  idx === 0
                    ? 'bg-gray-900 text-white hover:bg-gray-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200'
                    : 'border border-gray-200 bg-white text-gray-800 hover:border-gray-300 hover:bg-gray-50 dark:border-white/15 dark:bg-white/[0.06] dark:text-white dark:hover:bg-white/[0.12]'
                "
              >
                <span>{{ idx === 0 ? '立即购买' : '查看规格' }}</span>
                <span aria-hidden="true">→</span>
              </RouterLink>
            </div>
          </div>
        </article>
      </section>
    </div>
  </AppLayout>
</template>
