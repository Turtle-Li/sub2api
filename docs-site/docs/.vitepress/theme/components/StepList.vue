<script setup lang="ts">
export interface StepItem {
  title: string
  desc: string
  href?: string
  linkLabel?: string
}

defineProps<{
  steps: StepItem[]
}>()
</script>

<template>
  <ol class="tt-steps">
    <li v-for="(step, idx) in steps" :key="step.title" class="tt-step">
      <div class="tt-step-num">{{ String(idx + 1).padStart(2, '0') }}</div>
      <div class="tt-step-body">
        <div class="tt-step-title">{{ step.title }}</div>
        <p class="tt-step-desc">{{ step.desc }}</p>
        <a v-if="step.href" :href="step.href" class="tt-step-link">
          {{ step.linkLabel || '查看详细说明 →' }}
        </a>
      </div>
    </li>
  </ol>
</template>

<style scoped>
.tt-steps {
  list-style: none !important;
  padding: 0 !important;
  margin: 22px 0 !important;
  display: grid;
  gap: 14px;
}

.tt-step {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  padding: 16px 18px;
  border-radius: 16px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  margin: 0 !important;
}

.tt-step-num {
  flex-shrink: 0;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-family: var(--vp-font-family-mono);
  font-size: 13px;
  font-weight: 700;
  color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
  border: 1px solid rgba(56, 189, 248, 0.25);
}

.tt-step-title {
  font-size: 15.5px;
  font-weight: 700;
  color: var(--tt-text-primary);
}

.tt-step-desc {
  margin: 6px 0 0 !important;
  font-size: 14px !important;
  line-height: 1.65 !important;
  color: var(--tt-text-secondary);
}

.tt-step-link {
  display: inline-block;
  margin-top: 8px;
  font-size: 13px;
  font-weight: 600;
  color: var(--vp-c-brand-1);
  text-decoration: none;
}

.tt-step-link:hover {
  text-decoration: underline;
}
</style>
