<script setup lang="ts">
import { ArrowRight, ExternalLink } from 'lucide-vue-next'

export interface DocCardItem {
  title: string
  desc: string
  href: string
  badge?: string
  external?: boolean
}

defineProps<{
  items: DocCardItem[]
  columns?: 2 | 3
}>()
</script>

<template>
  <div class="tt-card-grid" :class="columns === 3 ? 'tt-card-grid--3' : 'tt-card-grid--2'">
    <a
      v-for="item in items"
      :key="item.href + item.title"
      :href="item.href"
      :target="item.external ? '_blank' : undefined"
      :rel="item.external ? 'noopener noreferrer' : undefined"
      class="tt-doc-card"
    >
      <div class="tt-doc-card-top">
        <span class="tt-doc-card-title">{{ item.title }}</span>
        <span v-if="item.badge" class="tt-doc-card-badge">{{ item.badge }}</span>
      </div>
      <p class="tt-doc-card-desc">{{ item.desc }}</p>
      <span class="tt-doc-card-cta">
        <span>{{ item.external ? '打开链接' : '阅读文档' }}</span>
        <ExternalLink v-if="item.external" :size="13" />
        <ArrowRight v-else :size="13" />
      </span>
    </a>
  </div>
</template>

<style scoped>
.tt-card-grid {
  display: grid;
  gap: 14px;
  margin: 20px 0 26px;
}

.tt-card-grid--2 {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.tt-card-grid--3 {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.tt-doc-card {
  display: flex;
  flex-direction: column;
  padding: 18px;
  border-radius: 16px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  text-decoration: none !important;
  transition: transform 0.18s ease, border-color 0.18s ease, box-shadow 0.18s ease;
}

.tt-doc-card:hover {
  transform: translateY(-2px);
  border-color: var(--vp-c-brand-1);
  box-shadow: var(--tt-shadow-hover);
}

.tt-doc-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.tt-doc-card-title {
  font-size: 15.5px;
  font-weight: 700;
  color: var(--tt-text-primary);
}

.tt-doc-card-badge {
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
}

.tt-doc-card-desc {
  margin: 8px 0 14px !important;
  font-size: 13.5px !important;
  line-height: 1.6 !important;
  color: var(--tt-text-secondary);
}

.tt-doc-card-cta {
  margin-top: auto;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12.8px;
  font-weight: 600;
  color: var(--vp-c-brand-1);
}

@media (max-width: 720px) {
  .tt-card-grid--2,
  .tt-card-grid--3 {
    grid-template-columns: 1fr;
  }
}
</style>
