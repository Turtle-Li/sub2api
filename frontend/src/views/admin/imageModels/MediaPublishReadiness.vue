<template>
  <div class="mt-2 space-y-1.5" data-testid="media-publish-readiness">
    <!-- 5 readiness lights -->
    <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
      <span
        v-for="light in lights"
        :key="light.key"
        class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 font-medium"
        :class="toneClass(light.tone)"
        :title="light.detail"
        :data-testid="`readiness-light-${light.key}`"
      >
        <span class="h-1.5 w-1.5 rounded-full" :class="dotClass(light.tone)"></span>
        <span>{{ light.label }}</span>
      </span>

      <span
        v-if="item.checks.margin.status === 'warn' || item.checks.margin.status === 'blocker'"
        class="inline-flex items-center gap-1 rounded-md border border-amber-300 bg-amber-50 px-2 py-0.5 font-medium text-amber-800 dark:border-amber-500/40 dark:bg-amber-500/15 dark:text-amber-300"
        data-testid="readiness-margin-warn"
      >
        负毛利告警
        <template v-if="item.checks.margin.worst">
          ({{ item.checks.margin.worst.tier }} {{ item.checks.margin.worst.seconds }}s: ¥{{ item.checks.margin.worst.user }} &lt; ¥{{ item.checks.margin.worst.upstream_max }})
        </template>
      </span>
    </div>

    <!-- 5-surface reachability chips -->
    <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
      <span class="text-gray-400 dark:text-gray-500">可达面：</span>
      <span
        v-for="surface in primarySurfaces"
        :key="surface.key"
        class="inline-flex items-center rounded px-1.5 py-0.5 font-mono"
        :class="surface.ok ? surfaceOkClass : surfaceOffClass"
        :data-testid="`surface-${surface.key}`"
      >
        {{ surface.ok ? '✓' : '·' }} {{ surface.label }}
      </span>
      <span
        v-for="bundle in item.checks.surfaces.bundles"
        :key="bundle.id"
        class="inline-flex items-center rounded px-1.5 py-0.5 font-mono"
        :class="bundle.reachable ? surfaceOkClass : surfaceOffClass"
        :title="bundle.reason ? `不可达原因: ${bundle.reason}` : '聚合分组可达'"
        :data-testid="`surface-bundle-${bundle.id}`"
      >
        {{ bundle.reachable ? '✓' : '·' }} Bundle #{{ bundle.id }}
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { MediaPublishReadinessItem } from '@/api/admin/mediaPublish'

type LightTone = 'ok' | 'warn' | 'error'

const props = defineProps<{
  item: MediaPublishReadinessItem
}>()

const surfaceOkClass =
  'bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-200 dark:bg-emerald-500/15 dark:text-emerald-300 dark:ring-emerald-500/30'
const surfaceOffClass =
  'bg-gray-100 text-gray-500 dark:bg-dark-700/70 dark:text-gray-400'

const lights = computed<Array<{ key: string; label: string; tone: LightTone; detail: string }>>(() => {
  const c = props.item.checks
  const missingSkus = c.upstream.accounts.reduce((sum, a) => sum + a.missing_skus.length, 0)
  return [
    {
      key: 'code',
      label: c.code.status === 'ok' ? '代码/DB 就绪' : '代码/迁移缺失',
      tone: c.code.status === 'ok' ? 'ok' : 'error',
      detail: `spec=${c.code.spec} catalogue=${c.code.catalogue} db=${c.code.db_constraint}`,
    },
    {
      key: 'pricing',
      label: c.pricing.status === 'ok' ? '价格有效' : c.pricing.status === 'invalid' ? '价格异常' : '价格缺失',
      tone: c.pricing.status === 'ok' ? 'ok' : 'error',
      detail: c.pricing.invalid.length > 0 ? c.pricing.invalid.join(', ') : c.pricing.present.join(', '),
    },
    {
      key: 'allowlist',
      label: c.allowlist.in_allowlist ? '白名单已放行' : '未入白名单',
      tone: c.allowlist.in_allowlist ? 'ok' : 'warn',
      detail: `形态: ${c.allowlist.group_shape_after}`,
    },
    {
      key: 'upstream',
      label:
        c.upstream.status === 'ok'
          ? '上游就绪'
          : c.upstream.status === 'partial'
            ? `上游缺 ${missingSkus} SKU`
            : '上游不可调度',
      tone: c.upstream.status === 'ok' ? 'ok' : c.upstream.status === 'partial' ? 'warn' : 'error',
      detail: `账号数: ${c.upstream.accounts.length}`,
    },
    {
      key: 'policy',
      label: c.policy.disabled ? '策略暂停' : '策略开启',
      tone: c.policy.disabled ? 'warn' : 'ok',
      detail: c.policy.disabled ? '当前对 Studio / CLI / 广场暂停' : '正常开放',
    },
  ]
})

const primarySurfaces = computed(() => {
  const s = props.item.checks.surfaces
  return [
    { key: 'api', label: 'API', ok: s.api_gateway },
    { key: 'web', label: 'Web', ok: s.web_studio },
    { key: 'cli', label: 'CLI', ok: s.cli },
    { key: 'plaza', label: '广场', ok: s.model_plaza },
  ]
})

function toneClass(tone: LightTone): string {
  switch (tone) {
    case 'ok':
      return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300'
    case 'warn':
      return 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300'
    default:
      return 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300'
  }
}

function dotClass(tone: LightTone): string {
  switch (tone) {
    case 'ok':
      return 'bg-emerald-500'
    case 'warn':
      return 'bg-amber-500'
    default:
      return 'bg-red-500'
  }
}
</script>
