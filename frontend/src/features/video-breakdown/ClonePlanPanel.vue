<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoBreakdownAPI as api, type ClonePlan, type CloneRequest } from '@/api/videoBreakdown'
import CharacterMentionPicker from '@/features/character-cards/CharacterMentionPicker.vue'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import BreakdownShotCard from './BreakdownShotCard.vue'
import BreakdownShotInspector from './BreakdownShotInspector.vue'

const props = defineProps<{
  jobId: string
  disabled: boolean
  sheet?: string
  totalShots?: number
}>()
const plan = defineModel<ClonePlan>()
const { t } = useI18n()
const styles = ['faithful', 'organic', 'paid'] as const
const fields = ['target_product', 'target_character', 'brand_tone'] as const
const form = reactive<CloneRequest>({ style: 'faithful', use_source_video_ref: false })
const selectedCharacter = ref<CharacterCardBundle | null>(null)
const busy = ref(false)
const failed = ref(false)
const activeIdx = ref(0)
const lifetime = new AbortController()
onBeforeUnmount(() => lifetime.abort())
watch(form, () => { plan.value = undefined; failed.value = false; activeIdx.value = 0 })
watch(plan, () => { activeIdx.value = 0 })

function selectCharacterCard(bundle: CharacterCardBundle) {
  selectedCharacter.value = bundle
  form.target_character_card_id = bundle.asset.id
}

function clearCharacterCard() {
  selectedCharacter.value = null
  form.target_character_card_id = undefined
}

const activeShot = computed(() => plan.value?.shots?.[activeIdx.value] ?? plan.value?.shots?.[0])

async function generate() {
  if (busy.value || props.disabled) return
  busy.value = true
  failed.value = false
  plan.value = undefined
  try {
    const result = await api.clonePlan(props.jobId, { ...form }, lifetime.signal)
    if (result.job_id !== props.jobId || !result.shots?.length) throw new Error('Invalid clone plan')
    if (!lifetime.signal.aborted) plan.value = result
  } catch { failed.value = true }
  finally { busy.value = false }
}
</script>

<template>
  <section class="vb-clone-stage">
    <form class="vb-panel vb-clone-composer" @submit.prevent="generate">
      <fieldset class="vb-stack" :disabled="busy || disabled">
        <legend class="vb-field-label">{{ t('videoBreakdown.style') }}</legend>

        <div class="vb-style-grid">
          <label
            v-for="style in styles"
            :key="style"
            class="vb-style-card"
            :class="{ 'is-selected': form.style === style }"
          >
            <input v-model="form.style" class="vb-sr-input" type="radio" :value="style" />
            <span class="vb-style-icon" aria-hidden="true">
              <svg v-if="style === 'faithful'" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                <rect x="4" y="4" width="11" height="11" rx="2" />
                <path d="M9 15v3a2 2 0 0 0 2 2h7a2 2 0 0 0 2-2v-7a2 2 0 0 0-2-2h-3" />
              </svg>
              <svg v-else-if="style === 'organic'" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                <path d="M12 3c-1.8 4.2-5 6.4-8 7.5 3 1.1 6.2 3.3 8 7.5 1.8-4.2 5-6.4 8-7.5-3-1.1-6.2-3.3-8-7.5z" />
              </svg>
              <svg v-else width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                <path d="M13 3 4 14h7l-1 7 9-11h-7z" />
              </svg>
            </span>
            <strong>{{ t(`videoBreakdown.${style}`) }}</strong>
          </label>
        </div>

        <div class="vb-char-cast-row" data-testid="breakdown-character-picker">
          <div class="vb-char-cast-copy">
            <span class="vb-micro-label">替换为我的 IP 角色卡（可选）</span>
            <small class="vb-char-cast-hint">自动注入角色外貌锚点、参考图与声纹，并在导入画布时自动生成角色锚点。</small>
          </div>
          <CharacterMentionPicker
            mode="breakdown"
            :disabled="busy || disabled"
            :active-character="selectedCharacter"
            @select="selectCharacterCard"
            @clear="clearCharacterCard"
          />
        </div>

        <div class="vb-fields">
          <label v-for="name in fields" :key="name" class="vb-slot-input">
            <span class="vb-micro-label">{{ t(`videoBreakdown.${name}`) }}</span>
            <span class="vb-input-wrap">
              <span class="vb-at-prefix" aria-hidden="true">@</span>
              <input v-model.trim="form[name]" type="text" :name="name" />
            </span>
          </label>
        </div>

        <div class="vb-clone-footer">
          <label class="vb-switch-inline">
            <span class="vb-switch" :class="{ 'is-on': form.use_source_video_ref }">
              <input v-model="form.use_source_video_ref" class="vb-sr-input" type="checkbox" />
              <span class="vb-switch-thumb" aria-hidden="true" />
            </span>
            <span>{{ t('videoBreakdown.useSource') }}</span>
          </label>
          <button type="submit" class="vb-primary">
            <svg v-if="!busy" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M12 3v3m0 12v3M3 12h3m12 0h3m-3.6-6.4-2.1 2.1m-6.6 6.6-2.1 2.1m0-10.8 2.1 2.1m6.6 6.6 2.1 2.1" />
            </svg>
            {{ t(busy ? 'videoBreakdown.generating' : 'videoBreakdown.generate') }}
          </button>
        </div>

        <p v-if="failed" class="vb-banner vb-banner-danger" role="alert">{{ t('videoBreakdown.planError') }}</p>
      </fieldset>
    </form>

    <template v-if="plan">
      <div class="vb-plan-summary">
        <span class="vb-chip vb-chip-accent">{{ t(`videoBreakdown.${plan.style}`) }}</span>
        <span v-if="plan.character_name || plan.character_card_id" class="vb-chip vb-chip-char">
          IP 主角：{{ plan.character_name || plan.character_card_id }}
        </span>
        <p>{{ plan.summary }}</p>
      </div>
      <div class="vb-master-detail">
        <div class="vb-shot-list">
          <BreakdownShotCard
            v-for="(shot, index) in plan.shots"
            :key="shot.shot_id"
            :shot="shot"
            :sheet="sheet"
            :shot-index="index"
            :total-shots="totalShots || plan.shots.length"
            :active="activeIdx === index"
            @select="activeIdx = index"
          />
        </div>
        <BreakdownShotInspector
          v-if="activeShot"
          :shot="activeShot"
          :sheet="sheet"
          :shot-index="activeIdx"
          :total-shots="totalShots || plan.shots.length"
        />
      </div>
    </template>
  </section>
</template>

<style scoped>
.vb-char-cast-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 10px 12px;
  border-radius: 12px;
  border: 1px solid rgba(139, 92, 246, 0.24);
  background: rgba(139, 92, 246, 0.06);
}
.vb-char-cast-copy {
  display: grid;
  gap: 2px;
}
.vb-char-cast-hint {
  font-size: 0.72rem;
  opacity: 0.72;
}
.vb-chip-char {
  border-color: rgba(139, 92, 246, 0.35);
  background: rgba(139, 92, 246, 0.14);
  color: #a78bfa;
}
</style>
