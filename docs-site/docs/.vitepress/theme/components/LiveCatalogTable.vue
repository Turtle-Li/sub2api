<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { RefreshCw, ExternalLink, Search, Sparkles } from 'lucide-vue-next'

type TabKey = 'chat' | 'image' | 'video' | 'digital_human' | 'tts' | 'bgm'

const props = withDefaults(
  defineProps<{
    category?: TabKey | 'all'
  }>(),
  {
    category: 'all',
  }
)

interface CatalogRow {
  id: string
  label: string
  vendor: string
  recommended?: boolean
  highlights: string
  priceText: string
  modeText: string
}

const tabs: Array<{ key: TabKey; label: string }> = [
  { key: 'chat', label: '对话与编程' },
  { key: 'image', label: '图像生成' },
  { key: 'video', label: '视频生成' },
  { key: 'digital_human', label: '数字人' },
  { key: 'tts', label: '配音与声纹' },
  { key: 'bgm', label: 'AI BGM' },
]

const activeTab = ref<TabKey>(props.category === 'all' ? 'chat' : props.category)
const keyword = ref('')
const loading = ref(true)
const sourceState = ref<'live' | 'fallback'>('fallback')
const catalogRevision = ref('')
const liveData = ref<Record<string, any> | null>(null)

// Curated authoritative fallback rows (never invent fake prices; point to Model Plaza for exact live rates)
const fallbackRows: Record<TabKey, CatalogRow[]> = {
  chat: [
    { id: 'gpt-6.3-astra / gpt-5.4', label: 'OpenAI GPT & Codex 系列', vendor: 'OpenAI', recommended: true, highlights: '支持 Responses & Chat、Codex 编码与长上下文', priceText: '按百万 Token · 见模型广场实时价', modeText: '按量 / 订阅' },
    { id: 'claude-sonnet / opus', label: 'Anthropic Claude 系列', vendor: 'Anthropic', recommended: true, highlights: '深度代码工程、Claude Code 原生适配与缓存计费', priceText: '按百万 Token · 见模型广场实时价', modeText: '按量 / 订阅' },
    { id: 'gemini-2.5 / 3', label: 'Google Gemini 系列', vendor: 'Google', highlights: '超长上下文与多模态理解、Gemini CLI 兼容', priceText: '按百万 Token · 见模型广场实时价', modeText: '按量 / 订阅' },
    { id: 'deepseek / kimi / glm / minimax', label: '国产主力模型矩阵', vendor: '国产模型', highlights: '高性价比推理与中文长文本处理', priceText: '按百万 Token · 见模型广场实时价', modeText: '按量 / 日卡' },
  ],
  image: [
    { id: 'gpt-image-2.6 / 2.5', label: 'GPT Image 系列', vendor: 'OpenAI', recommended: true, highlights: '高指令遵循、文字排版与多轮连续改图', priceText: '按张计费 · 见模型广场实时价', modeText: '余额 / 赠金' },
    { id: 'seedream-5.5', label: 'Seedream 系列', vendor: '火山引擎', recommended: true, highlights: '商业摄影质感、中文美学与多分辨率输出', priceText: '按张计费 · 见模型广场实时价', modeText: '余额 / 赠金' },
    { id: 'gemini-image', label: 'Gemini / Nano Banana 系列', vendor: 'Google', highlights: '支持批量生图、多图参考与快速迭代', priceText: '按张计费 · 见模型广场实时价', modeText: '余额 / 赠金' },
    { id: 'wanx / kling-image', label: '万相 / 可灵图像系列', vendor: '国产多模态', highlights: '写实人像、国风插画与电商场景适配', priceText: '按张计费 · 见模型广场实时价', modeText: '余额 / 赠金' },
  ],
  video: [
    { id: 'seedance-2.5 / 2.5-portrait / 2.5-flash', label: '即梦 Seedance 2.5 家族', vendor: 'Seedance', recommended: true, highlights: '按秒线性计费、支持真人人脸免审版、首尾帧与参考图互斥', priceText: '按秒线性计费 · 见模型广场', modeText: '仅永久余额' },
    { id: 'seedance-2.0 / 2.0-fast / 2.0-mini', label: '即梦 Seedance 2.0 家族', vendor: 'Seedance', highlights: '基础+步进计费，兼顾出片速度与成本', priceText: '基础+步进 · 见模型广场', modeText: '仅永久余额' },
    { id: 'kling-4.5 / kling-4.5-ref', label: '可灵 Kling 4.5 系列', vendor: 'Kling', recommended: true, highlights: '4–45s 长镜头，支持 480p/1080p 与多图参考', priceText: '按秒 / 起步+读秒 · 见模型广场', modeText: '仅永久余额' },
    { id: 'muse-video-2', label: 'Muse Video 2', vendor: 'Muse', highlights: '4–30s 时长、6 种画幅比例与多模式生成', priceText: '按次 / 按秒 · 见模型广场', modeText: '仅永久余额' },
  ],
  digital_human: [
    { id: 'dh-infinitetalk-fast', label: '数字人 · 灵动口播档', vendor: '数字人', recommended: true, highlights: '表情头部自然微动、支持视频底片与单图直出，5–180s 长口播', priceText: '按秒线性计费 · 超 60s 1.25x', modeText: '仅永久余额' },
    { id: 'dh-infinitetalk-pro', label: '数字人 · 旗舰精修档', vendor: '数字人', highlights: '高精度精修唇齿纹理、长段口播稳定无跳帧，多画幅标清/高清', priceText: '按秒线性计费 · 超 60s 1.25x', modeText: '仅永久余额' },
    { id: 'dh-latentsync-lite', label: '数字人 · 极速口型档', vendor: '数字人', highlights: '保留原视频清晰度与构图，仅重绘嘴部区域，速度最快（仅视频底片）', priceText: '按秒线性计费 · 超 60s 1.25x', modeText: '仅永久余额' },
  ],
  tts: [
    { id: 'qwen-tts', label: '千问语音合成（支持声纹克隆）', vendor: 'Alibaba', recommended: true, highlights: '按 qwen_han2_no_ssml 计费（每汉字 2 字符，不计 SSML）', priceText: '按万字符计费 · 见模型广场', modeText: '仅永久余额' },
    { id: 'gemini-tts', label: 'Gemini 语音合成', vendor: 'Google', highlights: '按 unicode_rune 计费（每个 Unicode 码点 1 字符）', priceText: '按万字符计费 · 见模型广场', modeText: '仅永久余额' },
    { id: 'voice-clone', label: '自定义声纹克隆（Voice Clone）', vendor: 'Alibaba', highlights: '上传人声样本创建个人或团队共享专属声纹，供千问 TTS 复刻调用', priceText: '按个计费 · 见模型广场实时价', modeText: '仅永久余额' },
  ],
  bgm: [
    { id: 'suno-v6-bgm', label: 'AI 纯音乐配乐（14 场景预设）', vendor: 'Audio Studio', recommended: true, highlights: '默认独享纯音乐、支持双版生成、画布旁白避让与高潮对齐', priceText: '按首统一价 · 见模型广场', modeText: '仅永久余额' },
  ],
}

function formatCurrency(cur?: string): string {
  if (!cur) return '¥'
  return cur.toUpperCase() === 'USD' ? '$' : '¥'
}

function formatNum(val?: number | null): string {
  if (val == null || Number.isNaN(Number(val))) return '—'
  const n = Number(val)
  if (n >= 10) return n.toFixed(2).replace(/\.?0+$/, '')
  if (n >= 0.1) return n.toFixed(3).replace(/\.?0+$/, '')
  return n.toFixed(4).replace(/\.?0+$/, '')
}

function buildLiveRows(tab: TabKey, data: Record<string, any>): CatalogRow[] {
  if (tab === 'chat') {
    const models = data?.chat?.models ?? []
    return models.map((m: any) => {
      const sym = formatCurrency(m.best_currency || data.currency)
      const inp = formatNum(m.best_input_per_million)
      const out = formatNum(m.best_output_per_million)
      const modes: string[] = []
      if (m.has_payg) modes.push('按量')
      if (m.has_subscription) modes.push('订阅')
      return {
        id: m.id,
        label: m.label || m.id,
        vendor: m.vendor || 'Other',
        highlights: `${(m.channels || []).length} 个公开分组 · 最低倍率 ${m.min_rate_multiplier ?? 1}x`,
        priceText: m.best_input_per_million != null ? `输入 ${sym}${inp} / 输出 ${sym}${out} (每百万)` : '见模型广场',
        modeText: modes.join(' / ') || '公开可用',
      }
    })
  }

  if (tab === 'image') {
    const models = data?.image?.models ?? []
    return models.map((m: any) => {
      const sym = formatCurrency(m.currency || data.currency)
      const tiers = (m.tiers || []).map((t: any) => `${t.label} ${sym}${formatNum(t.min)}`).slice(0, 2).join(' · ')
      return {
        id: m.id,
        label: m.label || m.id,
        vendor: m.vendor || 'Image',
        recommended: !!m.recommended,
        highlights: m.best_for || (m.tags || []).slice(0, 3).join(' · ') || '多尺寸文生图/改图',
        priceText: tiers || (m.min_price != null ? `${sym}${formatNum(m.min_price)} 起/张` : '见模型广场'),
        modeText: '余额 / 赠金',
      }
    })
  }

  if (tab === 'video' || tab === 'digital_human') {
    const isDH = (m: any) =>
      m?.category === 'digital_human' ||
      String(m?.vendor || '').toLowerCase() === 'digital_human' ||
      String(m?.id || '').toLowerCase().startsWith('dh-')
    const models = (data?.video?.models ?? []).filter((m: any) => (tab === 'digital_human' ? isDH(m) : !isDH(m)))
    return models.map((m: any) => {
      const sym = formatCurrency(m.currency || data.currency)
      const firstTier = (m.tiers || [])[0]
      let priceText = '见模型广场'
      if (firstTier) {
        if (firstTier.price_per_second != null) {
          priceText = `${firstTier.label} ${sym}${formatNum(firstTier.price_per_second)} / 秒`
        } else if (firstTier.base_price != null) {
          priceText = `${firstTier.label} 起步 ${sym}${formatNum(firstTier.base_price)}`
        } else if (firstTier.price_per_video != null) {
          priceText = `${firstTier.label} ${sym}${formatNum(firstTier.price_per_video)} / 次`
        }
      }
      const range = m.min_seconds && m.max_seconds ? `${m.min_seconds}–${m.max_seconds}s` : ''
      const extras = [
        range,
        m.supports_plate_video ? '视频底片' : '',
        m.supports_portrait_image ? '单图直出' : '',
        m.supports_frames ? '首尾帧' : '',
        m.supports_audio ? '含音频' : '',
      ]
        .filter(Boolean)
        .join(' · ')
      return {
        id: m.id,
        label: m.label || m.id,
        vendor: isDH(m) ? '数字人' : m.vendor || 'Video',
        recommended: !!m.recommended,
        highlights: m.best_for || extras || (tab === 'digital_human' ? '5–180s 数字人口播' : '文生/图生视频'),
        priceText,
        modeText: '仅永久余额',
      }
    })
  }

  if (tab === 'tts') {
    const models = data?.tts?.models ?? []
    const rows: CatalogRow[] = models.map((m: any) => {
      const sym = formatCurrency(m.currency || data.currency)
      return {
        id: m.id,
        label: m.label || m.id,
        vendor: m.vendor || 'TTS',
        recommended: !!m.recommended,
        highlights: m.best_for || (m.char_counting_rule ? `计费规则：${m.char_counting_rule}` : '自然语音合成'),
        priceText: `${sym}${formatNum(m.price_per_10k_chars)} / 万字符`,
        modeText: '仅永久余额',
      }
    })
    const vc = data?.tts?.voice_clone
    if (vc?.enabled) {
      const sym = formatCurrency(vc.currency || data.currency)
      const priceVal = Number(vc.price_per_voice ?? 0)
      const supportedModels = Array.isArray(vc.models) && vc.models.length > 0 ? `支持模型：${vc.models.join('、')}` : '上传人声样本创建个人或团队共享专属声纹'
      rows.push({
        id: 'voice-clone',
        label: '自定义声纹克隆（Voice Clone）',
        vendor: 'Alibaba',
        highlights: supportedModels,
        priceText: priceVal > 0 ? `${sym}${formatNum(priceVal)} / 个` : '免费',
        modeText: '仅永久余额',
      })
    }
    return rows
  }

  const models = data?.bgm?.models ?? []
  return models.map((m: any) => {
    const sym = formatCurrency(m.currency || data.currency)
    return {
      id: m.id,
      label: m.label || m.id,
      vendor: m.vendor || 'BGM',
      recommended: !!m.recommended,
      highlights: m.best_for || '独享纯音乐配乐，适配无限画布旁白避让',
      priceText: `${sym}${formatNum(m.price_per_track)} / 首`,
      modeText: '仅永久余额',
    }
  })
}

const displayedRows = computed<CatalogRow[]>(() => {
  const rows = liveData.value
    ? buildLiveRows(activeTab.value, liveData.value)
    : fallbackRows[activeTab.value]

  const q = keyword.value.trim().toLowerCase()
  if (!q) return rows
  return rows.filter(
    (r) =>
      r.id.toLowerCase().includes(q) ||
      r.label.toLowerCase().includes(q) ||
      r.vendor.toLowerCase().includes(q) ||
      r.highlights.toLowerCase().includes(q)
  )
})

async function fetchCatalog() {
  loading.value = true
  try {
    const resp = await fetch('/live-api/catalog', { headers: { accept: 'application/json' } })
    if (!resp.ok) throw new Error(`HTTP ${resp.status}`)
    const json = await resp.json()
    if (json && json.chat && json.video) {
      liveData.value = json
      catalogRevision.value = json.revision || ''
      sourceState.value = 'live'
    } else {
      sourceState.value = 'fallback'
    }
  } catch {
    sourceState.value = 'fallback'
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void fetchCatalog()
})
</script>

<template>
  <div class="tt-live-catalog">
    <div class="tt-live-head">
      <div v-if="category === 'all'" class="tt-live-tabs" role="tablist">
        <button
          v-for="tab in tabs"
          :key="tab.key"
          type="button"
          role="tab"
          class="tt-live-tab"
          :class="{ 'is-active': activeTab === tab.key }"
          @click="activeTab = tab.key"
        >
          {{ tab.label }}
        </button>
      </div>
      <div v-else class="tt-live-title">
        <Sparkles :size="15" style="color:var(--tt-accent-mint)" />
        <span>{{ tabs.find((t) => t.key === activeTab)?.label }} · 目录速览</span>
      </div>

      <div class="tt-live-tools">
        <label class="tt-live-search">
          <Search :size="14" />
          <input v-model="keyword" type="search" placeholder="筛选模型或厂商…" />
        </label>
        <button type="button" class="tt-live-refresh" :disabled="loading" @click="fetchCatalog">
          <RefreshCw :size="13" :class="{ 'tt-spin': loading }" />
        </button>
      </div>
    </div>

    <div class="tt-live-status">
      <span class="tt-status-badge" :class="sourceState === 'live' ? 'is-live' : 'is-fallback'">
        <i class="tt-status-dot"></i>
        {{ sourceState === 'live' ? '已实时同步线上公开目录' : '展示文档内置核心摘要（部署至 docs.ttapi.cloud 后自动实时拉取价格）' }}
      </span>
      <a href="https://ttapi.cloud/model-plaza" target="_blank" rel="noopener" class="tt-live-ext">
        前往模型广场核对完整倍率与试算 <ExternalLink :size="12" />
      </a>
    </div>

    <div class="tt-live-table-wrap">
      <table class="tt-live-table">
        <thead>
          <tr>
            <th>模型 / 标识符</th>
            <th>厂商</th>
            <th>核心特性与规格</th>
            <th>参考计费</th>
            <th>资金模式</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in displayedRows" :key="row.id + row.label">
            <td>
              <div class="tt-model-name">
                <strong>{{ row.label }}</strong>
                <span v-if="row.recommended" class="tt-rec-tag">推荐</span>
              </div>
              <code class="tt-model-id">{{ row.id }}</code>
            </td>
            <td><span class="tt-vendor-pill">{{ row.vendor }}</span></td>
            <td class="tt-muted-cell">{{ row.highlights }}</td>
            <td class="tt-price-cell">{{ row.priceText }}</td>
            <td><span class="tt-mode-pill">{{ row.modeText }}</span></td>
          </tr>
          <tr v-if="displayedRows.length === 0">
            <td colspan="5" style="text-align:center;padding:22px;color:var(--tt-text-muted);">
              未匹配到相关模型，请清空筛选词或直接前往模型广场查看。
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<style scoped>
.tt-live-catalog {
  margin: 22px 0 28px;
  border-radius: 18px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  overflow: hidden;
  box-shadow: var(--tt-shadow-card);
}

.tt-live-head {
  padding: 14px 16px;
  border-bottom: 1px solid var(--tt-border-subtle);
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.tt-live-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tt-live-tab {
  padding: 6px 12px;
  border-radius: 999px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--tt-text-secondary);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.16s ease;
}

.tt-live-tab:hover {
  color: var(--tt-text-primary);
  background: var(--vp-c-bg-soft);
}

.tt-live-tab.is-active {
  color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
  border-color: rgba(56, 189, 248, 0.28);
}

.tt-live-title {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 14px;
  font-weight: 700;
  color: var(--tt-text-primary);
}

.tt-live-tools {
  display: flex;
  align-items: center;
  gap: 8px;
}

.tt-live-search {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 5px 11px;
  border-radius: 999px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-soft);
  color: var(--tt-text-muted);
}

.tt-live-search input {
  border: none;
  outline: none;
  background: transparent;
  font-size: 12.5px;
  color: var(--tt-text-primary);
  width: 145px;
}

.tt-live-refresh {
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-soft);
  color: var(--tt-text-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.tt-live-status {
  padding: 9px 16px;
  background: var(--vp-c-bg-soft);
  border-bottom: 1px solid var(--tt-border-subtle);
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  font-size: 12px;
}

.tt-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--tt-text-secondary);
}

.tt-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #f59e0b;
}

.tt-status-badge.is-live .tt-status-dot {
  background: #10b981;
}

.tt-live-ext {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--vp-c-brand-1);
  font-weight: 600;
  text-decoration: none;
}

.tt-live-table-wrap {
  overflow-x: auto;
}

.tt-live-table {
  width: 100%;
  margin: 0 !important;
  border: none !important;
  border-radius: 0 !important;
  font-size: 13.5px !important;
}

.tt-live-table td:first-child {
  min-width: 195px;
}

.tt-model-name {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.tt-model-id {
  display: inline-block;
  margin-top: 4px;
  font-size: 11.5px;
  color: var(--tt-text-muted);
  word-break: break-word;
}

.tt-rec-tag {
  flex-shrink: 0;
  white-space: nowrap;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 10.5px;
  font-weight: 650;
  line-height: 1.3;
  color: var(--tt-accent-mint);
  background: rgba(45, 212, 191, 0.14);
}

.tt-vendor-pill,
.tt-mode-pill {
  display: inline-block;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 550;
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--tt-border-subtle);
  white-space: nowrap;
}

.tt-price-cell {
  font-weight: 600;
  color: var(--tt-text-primary);
  white-space: nowrap;
}

.tt-muted-cell {
  color: var(--tt-text-secondary);
  min-width: 210px;
}

.tt-spin {
  animation: tt-rotate 0.8s linear infinite;
}

@keyframes tt-rotate {
  to {
    transform: rotate(360deg);
  }
}
</style>
