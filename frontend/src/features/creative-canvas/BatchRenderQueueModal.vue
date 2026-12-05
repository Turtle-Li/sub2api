<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="批量分镜生成队列"
      @click.self="emit('close')"
      @keydown.esc.stop.prevent="emit('close')"
    >
      <div class="cc-modal-card cc-batch-modal">
        <header class="cc-modal-head">
          <div>
            <h3>批量分镜生成队列</h3>
            <p class="cc-batch-guard-note">
              不会自动扣费：按顺序送往视频工作台核对实时报价并手动确认
            </p>
          </div>
          <button
            type="button"
            class="cc-btn is-sm"
            aria-label="关闭批量队列"
            @click="emit('close')"
          >
            关闭
          </button>
        </header>

        <div class="cc-batch-toolbar">
          <label class="cc-batch-check-all">
            <input
              type="checkbox"
              :checked="allSelected"
              :indeterminate.prop="someSelected && !allSelected"
              @change="toggleAll"
            />
            <span>全选（已选 {{ selectedIds.length }} / {{ shots.length }} 镜）</span>
          </label>
          <button
            type="button"
            class="cc-btn is-sm"
            :disabled="!selectedShots.length"
            @click="copySelectedPrompts"
          >
            {{ copied ? '已复制提示词' : '复制提示词去生图' }}
          </button>
        </div>

        <ul class="cc-batch-list">
          <li
            v-for="(shot, idx) in shots"
            :key="shot.id"
            class="cc-batch-item"
            :class="{
              'is-selected': selectedSet.has(shot.id),
              'is-blocked': Boolean(blockedReasons[shot.id]),
            }"
          >
            <label class="cc-batch-row">
              <input
                type="checkbox"
                :checked="selectedSet.has(shot.id)"
                @change="toggleShot(shot.id)"
              />
              <span class="cc-batch-index">{{ idx + 1 }}</span>
              <span class="cc-batch-copy">
                <strong>{{ shot.title || `分镜 ${idx + 1}` }}</strong>
                <small v-if="blockedReasons[shot.id]" class="cc-batch-blocked-reason">
                  {{ blockedReasons[shot.id] }}
                </small>
                <small v-else>{{ shot.prompt || '（暂无画面描述）' }}</small>
              </span>
              <span
                class="cc-pill"
                :class="blockedReasons[shot.id] ? 'is-warn' : completedMap[shot.id] ? 'is-ok' : 'is-draft'"
              >
                {{ blockedReasons[shot.id] ? '需手动带图' : completedMap[shot.id] ? '已有成片' : '待生成' }}
              </span>
            </label>
          </li>
        </ul>

        <div v-if="selectedBlockedCount > 0" class="cc-dir-alert is-warn" role="status">
          已跳过 {{ selectedBlockedCount }} 个含多输入/不可用来源的分镜（仍可复制其提示词，或断开参考图连线后再送入视频工作台）。
        </div>

        <footer class="cc-modal-foot cc-batch-foot">
          <button type="button" class="cc-btn" @click="emit('close')">
            取消
          </button>
          <button
            type="button"
            class="cc-btn is-primary"
            :disabled="!eligibleSelectedShots.length"
            @click="startQueue"
          >
            前往工作台确认第 1 镜（可入队 {{ eligibleSelectedShots.length }} 镜）
          </button>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { formatStoryboardPromptsForCopy } from './directorProtocol'
import type { CanvasNodeDoc } from './types'

const props = withDefaults(defineProps<{
  open: boolean
  shots: readonly CanvasNodeDoc[]
  completedMap: Readonly<Record<string, boolean>>
  blockedReasons?: Readonly<Record<string, string>>
}>(), {
  blockedReasons: () => ({}),
})

const emit = defineEmits<{
  close: []
  startQueue: [orderedShotIds: string[]]
}>()

const selectedIds = ref<string[]>([])
const copied = ref(false)

watch(
  () => [props.open, props.shots] as const,
  ([isOpen, shots]) => {
    if (!isOpen) return
    copied.value = false
    const eligiblePending = shots
      .filter(s => !props.completedMap[s.id] && !props.blockedReasons[s.id])
      .map(s => s.id)
    if (eligiblePending.length) {
      selectedIds.value = eligiblePending
      return
    }
    const eligibleAll = shots.filter(s => !props.blockedReasons[s.id]).map(s => s.id)
    selectedIds.value = eligibleAll.length ? eligibleAll : shots.map(s => s.id)
  },
  { immediate: true },
)

const selectedSet = computed(() => new Set(selectedIds.value))

const selectedShots = computed(() =>
  props.shots.filter(s => selectedSet.value.has(s.id)),
)

const eligibleSelectedShots = computed(() =>
  selectedShots.value.filter(s => !props.blockedReasons[s.id]),
)

const selectedBlockedCount = computed(
  () => selectedShots.value.length - eligibleSelectedShots.value.length,
)

const allSelected = computed(
  () => props.shots.length > 0 && selectedIds.value.length === props.shots.length,
)

const someSelected = computed(() => selectedIds.value.length > 0)

function toggleAll(): void {
  if (allSelected.value) {
    selectedIds.value = []
  } else {
    selectedIds.value = props.shots.map(s => s.id)
  }
}

function toggleShot(id: string): void {
  if (selectedSet.value.has(id)) {
    selectedIds.value = selectedIds.value.filter(item => item !== id)
  } else {
    selectedIds.value = [...selectedIds.value, id]
  }
}

async function copySelectedPrompts(): Promise<void> {
  if (!selectedShots.value.length) return
  try {
    await navigator.clipboard.writeText(formatStoryboardPromptsForCopy(selectedShots.value))
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 1800)
  } catch {
    // Ignore clipboard unavailability
  }
}

function startQueue(): void {
  const ordered = eligibleSelectedShots.value.map(s => s.id)
  if (!ordered.length) return
  emit('startQueue', ordered)
}
</script>
