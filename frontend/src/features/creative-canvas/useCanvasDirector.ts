import { computed, getCurrentScope, onScopeDispose, ref, shallowRef } from 'vue'
import {
  ensurePlaygroundKey,
  getPlaygroundCatalog,
  getPlaygroundUsage,
  streamPlaygroundInvocation,
} from '@/api/playground'
import { buildProtocolRequest } from '@/features/playground/protocols'
import type {
  PlaygroundCatalogGroup,
  PlaygroundCatalogModel,
  PlaygroundCatalogResponse,
  PlaygroundKeySummary,
  PlaygroundNormalizedError,
  PlaygroundParams,
  PlaygroundRunStatus,
} from '@/features/playground/types'
import { useAuthStore } from '@/stores/auth'
import {
  creativeCanvasApi,
  getApiErrorMessage,
  getApiErrorStatus,
  type CanvasDirectorCapabilities,
  type CanvasDirectorCatalogResponse,
  type CanvasDirectorPatchAppliedSummary,
  type CanvasDirectorPatchRequest,
  type CanvasStoryboardApplyRequest,
  type CanvasStoryboardCreatedSummary,
} from './api'
import {
  buildCanvasPatchSystemPrompt,
  parseCanvasPatchPlan,
  serializeCanvasGraphContext,
  validateAndBuildDirectorPatchRequest,
  type CanvasGraphContext,
  type CanvasPatchPlan,
} from './canvasGraphContext'
import {
  buildAssistantSystemPrompt,
  buildScriptBreakdownSystemPrompt,
  parseScriptBreakdownOutput,
  sanitizeCanvasTextForLlm,
  type ScriptBreakdownOutput,
  buildStoryboardDirectorSystemPrompt,
  collectCanvasSecretTokens,
  DEFAULT_DIRECTOR_PRESETS,
  enforceCanonicalCastOnBlueprint,
  parseStoryboardBlueprint,
  QUICK_POLISH_ACTIONS,
  toStoryboardApplyRequest,
  type DirectorCastCharacter,
  type DirectorMode,
  type DirectorStyleOption,
  type PolishActionId,
  type StoryboardBlueprint,
} from './directorProtocol'
import { buildCharacterShortAnchor } from '@/features/character-cards/handoff'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { createCanvasUuid } from './document'
import type { CanvasCharacterRef, CanvasDocument, CanvasEdgeRole, CanvasNodeDoc, CanvasNodeKind, CreativeCanvas } from './types'

export interface DirectorModelOption {
  readonly id: string
  readonly groupId: number
  readonly groupName: string
  readonly modelName: string
  readonly group: PlaygroundCatalogGroup
  readonly model: PlaygroundCatalogModel
}

export interface DirectorModelGroupOption {
  readonly groupId: number
  readonly groupName: string
  readonly platform: string
  readonly rateMultiplier: number
  readonly options: readonly DirectorModelOption[]
}

export interface DirectorUsageSummary {
  readonly inputTokens: number
  readonly outputTokens: number
  readonly costLabel: string
  readonly durationMs: number | null
}

export interface BoundNodeSnapshot {
  readonly id: string
  readonly title: string
  readonly kind: CanvasNodeKind
  readonly boardId?: string
}

export interface BoundStoryboardSourceSnapshot extends BoundNodeSnapshot {
  readonly edgeRole: Extract<CanvasEdgeRole, 'first_frame' | 'reference'>
}

export type EditorApplyStoryboardResult =
  | { readonly ok: true; readonly created: CanvasStoryboardCreatedSummary }
  | { readonly ok: false; readonly error: string; readonly conflict?: boolean; readonly unconfirmed?: boolean }

export type EditorApplyPatchResult =
  | { readonly ok: true; readonly applied: CanvasDirectorPatchAppliedSummary }
  | { readonly ok: false; readonly error: string; readonly conflict?: boolean; readonly unconfirmed?: boolean }

export interface UseCanvasDirectorDeps {
  readonly getBoard: () => CreativeCanvas | null
  readonly getDoc?: () => CanvasDocument
  readonly getNotes: () => readonly CanvasNodeDoc[]
  readonly applyStoryboard: (
    buildPayload: (currentBoard: CreativeCanvas) => CanvasStoryboardApplyRequest | null,
  ) => Promise<EditorApplyStoryboardResult>
  readonly applyDirectorPatch?: (
    buildPayload: (currentBoard: CreativeCanvas) => CanvasDirectorPatchRequest | null,
  ) => Promise<EditorApplyPatchResult>
  readonly onApplied?: (created: CanvasStoryboardCreatedSummary, blueprint: StoryboardBlueprint) => void
  readonly onPatchApplied?: (applied: CanvasDirectorPatchAppliedSummary, plan: CanvasPatchPlan) => void
}

const MODEL_PREF_PREFIX = 'sub2:canvas-director:model:'

function normalizeDirectorModelName(raw: string): string {
  let name = raw.trim().toLowerCase()
  if (name.startsWith('models/')) name = name.slice('models/'.length)
  const slash = name.lastIndexOf('/')
  if (slash >= 0) name = name.slice(slash + 1).trim()
  return name
}

function isGptDirectorModel(raw: string): boolean {
  const name = normalizeDirectorModelName(raw)
  return name.startsWith('gpt-') && !name.startsWith('gpt-oss')
}

function parseGptGeneration(raw: string): readonly [number, number] {
  const name = normalizeDirectorModelName(raw)
  const match = /^gpt-(\d{1,2})(?:[.-](\d{1,2})(?=$|[-_.:]))?/.exec(name)
  if (!match) return [0, 0]
  return [Number(match[1]) || 0, Number(match[2]) || 0]
}

function gptVariantRank(raw: string): number {
  const name = normalizeDirectorModelName(raw)
  if (name.includes('-astra')) return 10
  if (name.includes('-sol')) return 15
  if (name.includes('-pro')) return 20
  if (name.includes('-terra')) return 25
  if (name.includes('-luna')) return 30
  if (name.includes('-mini')) return 45
  if (name.includes('-nano')) return 55
  if (name.includes('codex')) return 60
  return 12
}

function directorGroupSortPriority(platform: string, hasGpt: boolean): number {
  const p = platform.trim().toLowerCase()
  if (p === 'openai' && hasGpt) return 0
  if (hasGpt) return 1
  if (p === 'openai') return 2
  switch (p) {
    case 'anthropic':
      return 10
    case 'gemini':
      return 20
    case 'antigravity':
      return 25
    case 'grok':
      return 30
    case 'deepseek':
      return 40
    case 'zhipu':
      return 50
    case 'kimi':
      return 60
    case 'minimax':
      return 70
    default:
      return 80
  }
}

function compareGptOptions(a: DirectorModelOption, b: DirectorModelOption): number {
  const [aMaj, aMin] = parseGptGeneration(a.modelName)
  const [bMaj, bMin] = parseGptGeneration(b.modelName)
  if (aMaj !== bMaj) return bMaj - aMaj
  if (aMin !== bMin) return bMin - aMin
  const rankDiff = gptVariantRank(a.modelName) - gptVariantRank(b.modelName)
  if (rankDiff !== 0) return rankDiff
  return normalizeDirectorModelName(a.modelName).localeCompare(normalizeDirectorModelName(b.modelName))
}

function isUsableKey(key: PlaygroundKeySummary): boolean {
  if (key.status !== 'active') return false
  if (key.expires_at) {
    const expiresMs = Date.parse(key.expires_at)
    if (Number.isFinite(expiresMs) && expiresMs <= Date.now()) return false
  }
  return true
}

function hasRemainingQuota(key: PlaygroundKeySummary): boolean {
  return key.quota <= 0 || key.quota_used < key.quota
}

function scoreKeyCandidate(key: PlaygroundKeySummary, blockedKeyIds: ReadonlySet<number>): number {
  let score = 0
  if (!blockedKeyIds.has(key.id)) score += 100
  if (!key.has_ip_restriction) score += 20
  if (hasRemainingQuota(key)) score += 10
  return score
}

function formatUsageCost(cost: number, currency?: string): string {
  if (!Number.isFinite(cost) || cost <= 0) return ''
  const symbol = currency === 'CNY' ? '¥' : '$'
  if (cost < 0.0001) return `<${symbol}0.0001`
  if (cost < 0.01) return `${symbol}${cost.toFixed(4)}`
  return `${symbol}${cost.toFixed(3)}`
}

function pickInitialModelId(
  options: readonly DirectorModelOption[],
  savedId: string | null,
): string {
  if (!options.length) return ''
  if (savedId) {
    if (options.some(o => o.id === savedId)) return savedId
    const sep = savedId.indexOf('::')
    if (sep >= 0) {
      const savedModelName = savedId.slice(sep + 2).trim().toLowerCase()
      if (savedModelName) {
        const sameName = options.find(o => o.modelName.toLowerCase() === savedModelName)
        if (sameName) return sameName.id
      }
    }
  }
  const preferredGpt = options.find(o => isGptDirectorModel(o.modelName))
  if (preferredGpt) return preferredGpt.id
  return options[0].id
}

function isAbortLike(err: unknown): boolean {
  if (err instanceof DOMException && err.name === 'AbortError') return true
  if (err && typeof err === 'object' && 'name' in err && (err as { name?: string }).name === 'AbortError') {
    return true
  }
  return false
}

const NORMAL_FINISH_REASONS = new Set([
  'stop',
  'end_turn',
  'stop_sequence',
  'tool_calls',
  'tool_use',
  'function_call',
  'complete',
  'completed',
  'finished',
])

function isLengthFinishReason(reason: string | undefined): boolean {
  if (!reason) return false
  const normalized = reason.trim().toLowerCase()
  return normalized === 'length' || normalized === 'max_tokens' || normalized === 'max_output_tokens'
}

// Fail-closed: any non-empty finishReason that is neither a normal stop nor a length truncation
// (e.g. content_filter, safety, recitation, blocklist, other, refusal, or unknown policy codes)
// is treated as blocked and cannot be applied to the canvas.
function isSafetyBlockedFinishReason(reason: string | undefined): boolean {
  if (!reason) return false
  const normalized = reason.trim().toLowerCase()
  if (!normalized) return false
  if (NORMAL_FINISH_REASONS.has(normalized) || isLengthFinishReason(normalized)) {
    return false
  }
  return true
}

function findLinkedNotesForNode(
  doc: CanvasDocument | null,
  nodeId: string | null | undefined,
): CanvasNodeDoc[] {
  if (!doc || !nodeId) return []
  const linkedNoteIds = new Set<string>()
  for (const edge of doc.edges) {
    if (edge.target === nodeId) linkedNoteIds.add(edge.source)
    else if (edge.source === nodeId) linkedNoteIds.add(edge.target)
  }
  if (!linkedNoteIds.size) return []
  return doc.nodes.filter(n => n.kind === 'note' && n.id !== nodeId && linkedNoteIds.has(n.id))
}

export function useCanvasDirector(deps: UseCanvasDirectorDeps) {
  const auth = useAuthStore()

  const capabilities = shallowRef<CanvasDirectorCapabilities | null>(null)
  const walletCatalog = shallowRef<CanvasDirectorCatalogResponse | null>(null)
  const catalog = shallowRef<PlaygroundCatalogResponse | null>(null)
  const loadingCatalog = ref(false)
  const catalogLoaded = ref(false)
  const catalogError = ref('')

  const isWalletMode = computed(
    () =>
      walletCatalog.value?.mode === 'wallet' &&
      walletCatalog.value.enabled === true &&
      Array.isArray(walletCatalog.value.models) &&
      walletCatalog.value.models.length > 0,
  )

  const mode = ref<DirectorMode>('storyboard')
  const selectedModelId = ref('')
  const shotCount = ref(4)
  const presetId = ref('cinematic')
  const includeNarration = ref(true)
  const sourceEdgeRole = ref<Extract<CanvasEdgeRole, 'first_frame' | 'reference'>>('first_frame')
  const thinkingEnabled = ref(false)

  const status = ref<PlaygroundRunStatus>('idle')
  const rawOutput = ref('')
  const thinkingText = ref('')
  const breakdown = shallowRef<ScriptBreakdownOutput | null>(null)
  const blueprint = shallowRef<StoryboardBlueprint | null>(null)
  const blueprintIncomplete = ref(false)
  const patchPlan = shallowRef<CanvasPatchPlan | null>(null)
  const patchIncomplete = ref(false)
  const patchScopeCount = ref(0)
  const assistantText = ref('')
  const runError = ref('')
  const usage = shallowRef<DirectorUsageSummary | null>(null)

  const boundBoardId = ref<string | null>(null)
  const boundAssistantTarget = shallowRef<BoundNodeSnapshot | null>(null)
  const boundStoryboardSource = shallowRef<BoundStoryboardSourceSnapshot | null>(null)

  const applying = ref(false)
  const storyboardApplyError = ref('')
  const storyboardApplyNeedsReload = ref(false)
  const storyboardApplyLocked = ref(false)
  const patchApplyError = ref('')
  const patchApplyNeedsReload = ref(false)
  const patchApplyLocked = ref(false)
  const lastCreated = shallowRef<CanvasStoryboardCreatedSummary | null>(null)
  const lastPatchApplied = shallowRef<CanvasDirectorPatchAppliedSummary | null>(null)
  const lastIdea = ref('')
  const lastOptimizeInstruction = ref('')

  const applyError = computed(() =>
    mode.value === 'optimize' ? patchApplyError.value : storyboardApplyError.value,
  )
  const applyNeedsReload = computed(() =>
    mode.value === 'optimize' ? patchApplyNeedsReload.value : storyboardApplyNeedsReload.value,
  )
  const applySubmissionLocked = computed(() =>
    mode.value === 'optimize'
      ? patchApplyLocked.value || Boolean(lastPatchApplied.value)
      : storyboardApplyLocked.value || Boolean(lastCreated.value),
  )

  let loadController: AbortController | null = null
  let runController: AbortController | null = null
  let activeRunToken = 0
  let blueprintGeneration = 0
  let patchGeneration = 0
  let runLock = false
  let disposed = false
  let sessionId = createCanvasUuid()
  let lastOwnerId: number | null = null
  let lastPatchGraphContext: CanvasGraphContext | null = null
  const blockedKeyIds = new Set<number>()

  const modelGroups = computed<DirectorModelGroupOption[]>(() => {
    if (isWalletMode.value && walletCatalog.value) {
      const rate = walletCatalog.value.rate_multiplier ?? 1
      const currency = walletCatalog.value.currency === 'CNY' ? 'CNY' : 'USD'
      const synthModels: PlaygroundCatalogModel[] = walletCatalog.value.models.map(m => ({
        name: m.id,
        platform: m.provider || 'openai',
        supported_protocols: ['openai_responses'],
        default_protocol: 'openai_responses',
        capabilities: {
          supports_thinking: Boolean(m.supports_thinking),
          thinking_mode: m.supports_thinking ? 'openai_effort' : 'none',
          allows_temperature: !m.supports_thinking,
          allows_top_p: !m.supports_thinking,
          forbid_temp_and_top_p_together: false,
          forbid_sampling_when_thinking: true,
          supports_prompt_cache: true,
          prompt_cache_mode: 'auto_observed',
          min_cache_tokens: 1024,
          is_coding_featured: false,
        },
        pricing: null,
        official_pricing: null,
      }))
      const synthGroup: PlaygroundCatalogGroup = {
        id: 0,
        name: 'AI 导演直连通道（永久余额）',
        description: '站内直连 OpenAI 官方通道（自动同步按量倍率，仅扣永久余额）',
        platform: 'openai',
        subscription_type: 'standard',
        rate_multiplier: rate,
        user_rate_multiplier: rate,
        peak_rate_enabled: false,
        peak_start: '',
        peak_end: '',
        peak_rate_multiplier: 1,
        is_exclusive: false,
        long_context_pricing_enabled: false,
        display_currency: currency,
        has_active_subscription: false,
        models: synthModels,
      }
      const options: DirectorModelOption[] = synthModels.map(model => ({
        id: `wallet::${model.name}`,
        groupId: 0,
        groupName: synthGroup.name,
        modelName: model.name,
        group: synthGroup,
        model,
      }))
      return [
        {
          groupId: 0,
          groupName: synthGroup.name,
          platform: 'openai',
          rateMultiplier: rate,
          options,
        },
      ]
    }

    const groups = catalog.value?.groups ?? []
    const entries: Array<{
      group: DirectorModelGroupOption
      priority: number
      order: number
    }> = []
    for (let idx = 0; idx < groups.length; idx++) {
      const group = groups[idx]
      if (group.subscription_type === 'subscription') continue
      if (group.claude_code_only && !group.has_fallback_group) continue
      if (!Array.isArray(group.models) || group.models.length === 0) continue
      const mapped: DirectorModelOption[] = group.models.map(model => ({
        id: `${group.id}::${model.name}`,
        groupId: group.id,
        groupName: group.name,
        modelName: model.name,
        group,
        model,
      }))
      const gptOptions = mapped.filter(o => isGptDirectorModel(o.modelName)).sort(compareGptOptions)
      const otherOptions = mapped.filter(o => !isGptDirectorModel(o.modelName))
      const options = [...gptOptions, ...otherOptions]
      entries.push({
        group: {
          groupId: group.id,
          groupName: group.name,
          platform: group.platform,
          rateMultiplier: group.user_rate_multiplier ?? group.rate_multiplier,
          options,
        },
        priority: directorGroupSortPriority(group.platform, gptOptions.length > 0),
        order: idx,
      })
    }
    entries.sort((a, b) => a.priority - b.priority || a.order - b.order)
    return entries.map(e => e.group)
  })

  const modelOptions = computed<DirectorModelOption[]>(() =>
    modelGroups.value.flatMap(g => g.options),
  )

  const selectedModel = computed<DirectorModelOption | null>(() => {
    if (!modelOptions.value.length) return null
    return modelOptions.value.find(o => o.id === selectedModelId.value) ?? modelOptions.value[0]
  })

  const presets = computed<readonly DirectorStyleOption[]>(() => {
    const serverPresets = capabilities.value?.presets
    if (!serverPresets?.length) return DEFAULT_DIRECTOR_PRESETS
    const drama = DEFAULT_DIRECTOR_PRESETS.filter(p =>
      (p.id === 'comic_drama' || p.id === 'short_drama') && !serverPresets.some(s => s.id === p.id),
    )
    return serverPresets.map(p => {
      const local = DEFAULT_DIRECTOR_PRESETS.find(d => d.id === p.id)
      return {
        id: p.id,
        label: p.label,
        defaultShots: p.default_shots || local?.defaultShots || 4,
        hint: local?.hint || p.hint || p.label,
      }
    }).concat(drama)
  })

  // Fail-closed: require explicit server capability confirmation before allowing text calls.
  const directorEnabled = computed(() =>
    Boolean(
      capabilities.value?.enabled === true &&
        (capabilities.value?.wallet_enabled === true || capabilities.value?.playground_enabled === true),
    ),
  )

  const isRunning = computed(
    () =>
      status.value === 'waiting_first_token' ||
      status.value === 'thinking' ||
      status.value === 'streaming',
  )

  function readSavedModelPref(userId: number): string | null {
    try {
      return localStorage.getItem(`${MODEL_PREF_PREFIX}${userId}`)
    } catch {
      return null
    }
  }

  function saveModelPref(userId: number, modelId: string): void {
    try {
      localStorage.setItem(`${MODEL_PREF_PREFIX}${userId}`, modelId)
    } catch {
      // Ignore private browsing storage failures
    }
  }

  function selectModel(modelId: string): void {
    selectedModelId.value = modelId
    const uid = auth.user?.id
    if (uid && modelId) saveModelPref(uid, modelId)
  }

  const castCharacters = ref<CharacterCardBundle[]>([])
  const boundCastSnapshot = shallowRef<DirectorCastCharacter[]>([])

  function toDirectorCastCharacter(bundle: CharacterCardBundle): DirectorCastCharacter {
    return {
      asset_id: bundle.asset.id,
      handle: bundle.handle || '',
      mention_token: bundle.mention_token || (bundle.handle ? `@${bundle.handle}` : bundle.asset.name),
      name: bundle.asset.name,
      short_anchor: buildCharacterShortAnchor(bundle, 120),
      full_anchor: (bundle.appearance_prompt || bundle.prompt_snippet || bundle.role_title || bundle.asset.name).trim(),
      voice_id: bundle.voice?.voice_id,
      voice_accessible: Boolean(bundle.voice?.accessible),
    }
  }

  function addCastCharacter(bundle: CharacterCardBundle): boolean {
    if (!bundle?.asset?.id) return false
    if (castCharacters.value.some(item => item.asset.id === bundle.asset.id)) return true
    if (castCharacters.value.length >= 4) return false
    castCharacters.value = [...castCharacters.value, bundle]
    return true
  }

  function removeCastCharacter(assetId: string): void {
    castCharacters.value = castCharacters.value.filter(item => item.asset.id !== assetId)
  }

  function clearCastCharacters(): void {
    castCharacters.value = []
  }

  function detachBoundStoryboardSource(): void {
    boundStoryboardSource.value = null
    storyboardApplyError.value = ''
  }

  function clearResult(): void {
    breakdown.value = null
    blueprintGeneration += 1
    patchGeneration += 1
    rawOutput.value = ''
    thinkingText.value = ''
    blueprint.value = null
    blueprintIncomplete.value = false
    patchPlan.value = null
    patchIncomplete.value = false
    patchScopeCount.value = 0
    lastPatchGraphContext = null
    assistantText.value = ''
    boundBoardId.value = null
    boundAssistantTarget.value = null
    boundStoryboardSource.value = null
    runError.value = ''
    storyboardApplyError.value = ''
    storyboardApplyNeedsReload.value = false
    storyboardApplyLocked.value = false
    patchApplyError.value = ''
    patchApplyNeedsReload.value = false
    patchApplyLocked.value = false
    usage.value = null
    lastCreated.value = null
    lastPatchApplied.value = null
    if (!isRunning.value) {
      status.value = 'idle'
    }
  }

  function abortRun(): void {
    activeRunToken += 1
    runLock = false
    if (runController) {
      runController.abort()
      runController = null
    }
    if (isRunning.value) {
      status.value = 'aborted'
      if (mode.value === 'storyboard' && blueprint.value && !blueprint.value.complete) {
        blueprintIncomplete.value = true
      }
      if (mode.value === 'optimize' && patchPlan.value && !patchPlan.value.complete) {
        patchIncomplete.value = true
      }
    }
  }

  function onBoardChanged(nextBoardId: string | null): void {
    if (boundBoardId.value === nextBoardId && !isRunning.value && !runLock) return
    abortRun()
    clearResult()
  }

  function onBoardReloaded(): void {
    abortRun()
    clearResult()
  }

  function resetForOwnerChange(): void {
    abortRun()
    loadController?.abort()
    loadController = null
    capabilities.value = null
    walletCatalog.value = null
    catalog.value = null
    catalogLoaded.value = false
    catalogError.value = ''
    selectedModelId.value = ''
    blockedKeyIds.clear()
    clearCastCharacters()
    clearResult()
    sessionId = createCanvasUuid()
  }

  async function ensureReady(force = false): Promise<boolean> {
    if (disposed) return false
    const uid = auth.user?.id
    if (!auth.isAuthenticated || !uid) {
      capabilities.value = null
      catalogError.value = '请先登录后使用 AI 导演。'
      return false
    }
    if (lastOwnerId !== null && lastOwnerId !== uid) {
      resetForOwnerChange()
    }
    lastOwnerId = uid

    if (catalogLoaded.value && !force && !catalogError.value) {
      return directorEnabled.value && modelOptions.value.length > 0
    }
    if (loadingCatalog.value) return false

    loadController?.abort()
    const controller = new AbortController()
    loadController = controller
    loadingCatalog.value = true
    catalogError.value = ''

    try {
      const caps = await creativeCanvasApi.getDirectorCapabilities(controller.signal)
      if (disposed || controller.signal.aborted) return false
      capabilities.value = caps
      if (!caps.enabled || (!caps.wallet_enabled && !caps.playground_enabled)) {
        walletCatalog.value = null
        catalog.value = null
        catalogLoaded.value = true
        catalogError.value = '当前站点尚未开启创作画布 AI 导演或文本模型服务。'
        return false
      }

      if (caps.wallet_enabled) {
        const wCat = await creativeCanvasApi.getDirectorCatalog(controller.signal)
        if (disposed || controller.signal.aborted) return false
        if (wCat.mode === 'wallet' && wCat.enabled && wCat.models.length > 0) {
          walletCatalog.value = wCat
          catalog.value = null
          catalogLoaded.value = true
          const saved = readSavedModelPref(uid)
          const defaultWalletOptionId = wCat.default_model ? `wallet::${wCat.default_model}` : ''
          const picked = pickInitialModelId(modelOptions.value, saved)
          selectedModelId.value =
            saved && modelOptions.value.some(o => o.id === picked)
              ? picked
              : defaultWalletOptionId && modelOptions.value.some(o => o.id === defaultWalletOptionId)
                ? defaultWalletOptionId
                : picked
          return true
        }
        walletCatalog.value = null
        if (!caps.playground_enabled) {
          catalog.value = null
          catalogLoaded.value = true
          catalogError.value = 'AI 导演内部钱包通道暂无可用模型，请联系管理员检查配置。'
          return false
        }
      }

      const cat = await getPlaygroundCatalog({
        signal: controller.signal,
        sessionUserId: uid,
        scope: 'director',
      })
      if (disposed || controller.signal.aborted) return false
      walletCatalog.value = null
      catalog.value = cat
      catalogLoaded.value = true
      selectedModelId.value = pickInitialModelId(modelOptions.value, readSavedModelPref(uid))
      if (!modelOptions.value.length) {
        catalogError.value = '当前账号暂无可用文本模型，请先检查分组或订阅权限。'
        return false
      }
      return true
    } catch (err) {
      if (disposed || isAbortLike(err)) return false
      capabilities.value = null
      walletCatalog.value = null
      catalog.value = null
      catalogLoaded.value = true
      const httpStatus = getApiErrorStatus(err)
      catalogError.value =
        httpStatus === 404
          ? '当前站点未开启创作画布 AI 导演功能。'
          : getApiErrorMessage(err, '检查 AI 导演能力或加载文本模型目录失败，请重试。')
      return false
    } finally {
      if (loadController === controller) {
        loadController = null
      }
      loadingCatalog.value = false
    }
  }

  async function resolveGroupKeyId(groupId: number, signal: AbortSignal): Promise<number> {
    const uid = auth.user?.id
    if (!uid) throw new Error('登录状态已失效，请重新登录。')

    const candidates = (catalog.value?.keys ?? [])
      .filter(k => k.group_id === groupId && isUsableKey(k))
      .sort((a, b) => scoreKeyCandidate(b, blockedKeyIds) - scoreKeyCandidate(a, blockedKeyIds))

    const best = candidates[0]
    if (best && !blockedKeyIds.has(best.id) && !best.has_ip_restriction && hasRemainingQuota(best)) {
      return best.id
    }

    if (!best || blockedKeyIds.has(best.id) || best.has_ip_restriction || !hasRemainingQuota(best)) {
      try {
        const ensured = await ensurePlaygroundKey(
          { group_id: groupId, force_create: Boolean(best && (blockedKeyIds.has(best.id) || best.has_ip_restriction)) },
          { signal, sessionUserId: uid },
        )
        if (catalog.value) {
          catalog.value = {
            ...catalog.value,
            keys: [ensured, ...catalog.value.keys.filter(k => k.id !== ensured.id)],
          }
        }
        return ensured.id
      } catch (err) {
        if (best && !blockedKeyIds.has(best.id) && hasRemainingQuota(best)) return best.id
        throw err
      }
    }

    return best.id
  }

  async function fetchUsageSummary(
    runToken: number,
    clientRequestId: string | undefined,
    responseId: string | undefined,
    fallbackTokens: { input: number; output: number },
    durationMs: number,
    uid: number,
  ): Promise<void> {
    if (disposed || runToken !== activeRunToken) return
    if (!clientRequestId) {
      if (fallbackTokens.input > 0 || fallbackTokens.output > 0) {
        usage.value = {
          inputTokens: fallbackTokens.input,
          outputTokens: fallbackTokens.output,
          costLabel: '',
          durationMs,
        }
      }
      return
    }
    for (let attempt = 0; attempt < 2; attempt++) {
      if (attempt > 0) {
        await new Promise(resolve => setTimeout(resolve, 450))
      }
      if (disposed || runToken !== activeRunToken) return
      try {
        const rec = isWalletMode.value
          ? await creativeCanvasApi.getDirectorUsage(clientRequestId, responseId)
          : await getPlaygroundUsage(clientRequestId, responseId, { sessionUserId: uid })
        if (disposed || runToken !== activeRunToken) return
        if (rec) {
          usage.value = {
            inputTokens: rec.input_tokens || fallbackTokens.input,
            outputTokens: rec.output_tokens || fallbackTokens.output,
            costLabel: formatUsageCost(rec.actual_cost, rec.currency),
            durationMs: rec.duration_ms ?? durationMs,
          }
          return
        }
      } catch {
        // Non-blocking usage fetch failure
      }
    }
    if (!disposed && runToken === activeRunToken && (fallbackTokens.input > 0 || fallbackTokens.output > 0)) {
      usage.value = {
        inputTokens: fallbackTokens.input,
        outputTokens: fallbackTokens.output,
        costLabel: '',
        durationMs,
      }
    }
  }

  async function runStream(input: {
    readonly kind: DirectorMode
    readonly systemPrompt: string
    readonly userPrompt: string
    readonly maxTokens: number
    readonly originBoardId: string | null
    readonly graphContext?: CanvasGraphContext | null
    readonly snapshotAssistantTarget?: BoundNodeSnapshot | null
    readonly snapshotStoryboardSource?: BoundStoryboardSourceSnapshot | null
    readonly snapshotCast?: readonly DirectorCastCharacter[]
  }): Promise<boolean> {
    if (disposed || runLock || isRunning.value || applying.value) return false
    runLock = true
    const myRunToken = ++activeRunToken

    const ready = await ensureReady()
    if (
      disposed ||
      myRunToken !== activeRunToken ||
      !ready ||
      (input.originBoardId !== null && deps.getBoard()?.id !== input.originBoardId)
    ) {
      if (myRunToken === activeRunToken) runLock = false
      return false
    }

    const option = selectedModel.value
    const uid = auth.user?.id
    if (!option || !uid || !directorEnabled.value) {
      if (myRunToken === activeRunToken) {
        runLock = false
        runError.value = '当前无法调用文本模型，请检查模型或功能开关。'
      }
      return false
    }

    const controller = new AbortController()
    runController = controller
    const startedAt = Date.now()

    status.value = 'waiting_first_token'
    rawOutput.value = ''
    thinkingText.value = ''
    runError.value = ''
    usage.value = null
    boundBoardId.value = input.originBoardId

    if (input.kind === 'script_breakdown') {
      breakdown.value = null
    } else if (input.kind === 'storyboard') {
      blueprintGeneration += 1
      blueprint.value = null
      blueprintIncomplete.value = false
      lastCreated.value = null
      storyboardApplyError.value = ''
      storyboardApplyNeedsReload.value = false
      storyboardApplyLocked.value = false
      boundStoryboardSource.value = input.snapshotStoryboardSource ?? null
      boundCastSnapshot.value = input.snapshotCast ? [...input.snapshotCast] : []
    } else if (input.kind === 'optimize') {
      patchGeneration += 1
      patchPlan.value = null
      patchIncomplete.value = false
      lastPatchApplied.value = null
      patchApplyError.value = ''
      patchApplyNeedsReload.value = false
      patchApplyLocked.value = false
      lastPatchGraphContext = input.graphContext ?? null
      patchScopeCount.value = input.graphContext?.nodes.length ?? 0
    } else {
      assistantText.value = ''
      boundAssistantTarget.value = input.snapshotAssistantTarget ?? null
    }

    const purgeSafetyBlockedOutput = () => {
      rawOutput.value = ''
      if (input.kind === 'script_breakdown') {
        breakdown.value = null
      } else if (input.kind === 'storyboard') {
        blueprintGeneration += 1
        blueprint.value = null
        blueprintIncomplete.value = false
        boundStoryboardSource.value = null
      } else if (input.kind === 'optimize') {
        patchGeneration += 1
        patchPlan.value = null
        patchIncomplete.value = false
        lastPatchGraphContext = null
      } else {
        assistantText.value = ''
        boundAssistantTarget.value = null
      }
    }

    let clientRequestId: string | undefined
    let responseId: string | undefined
    let sawTerminalDone = false
    let sawLengthTruncation = false
    let sawSafetyBlock = false
    let resolvedKeyId: number | null = null
    const tokenCounts = { input: 0, output: 0 }

    try {
      const usingWallet = isWalletMode.value
      const keyId = usingWallet ? 0 : await resolveGroupKeyId(option.groupId, controller.signal)
      resolvedKeyId = usingWallet ? null : keyId
      if (
        disposed ||
        myRunToken !== activeRunToken ||
        controller.signal.aborted ||
        (input.originBoardId !== null && deps.getBoard()?.id !== input.originBoardId)
      ) {
        return false
      }

      const params: PlaygroundParams = {
        systemPrompt: input.systemPrompt,
        temperature: input.kind === 'assistant' ? 0.7 : 0.6,
        topP: null,
        maxTokens: input.maxTokens,
        thinkingEnabled: thinkingEnabled.value && option.model.capabilities.supports_thinking,
        reasoningEffort: 'low',
        thinkingBudget: 2048,
        promptCachingEnabled: false,
        cacheTTL: '5m',
      }

      const built = buildProtocolRequest({
        keyId,
        model: option.model,
        protocol: usingWallet ? 'openai_responses' : option.model.default_protocol,
        sessionId,
        turns: [{ role: 'user', content: input.userPrompt }],
        params,
      })

      const streamMeta = await streamPlaygroundInvocation({
        path: usingWallet ? '/creative-canvases/director/invoke' : built.path,
        protocol: usingWallet ? 'openai_responses' : option.model.default_protocol,
        body: built.body,
        sessionUserId: uid,
        signal: controller.signal,
        onEvent: ev => {
          if (
            disposed ||
            myRunToken !== activeRunToken ||
            (input.originBoardId !== null && deps.getBoard()?.id !== input.originBoardId)
          ) {
            return
          }
          if (ev.type === 'meta') {
            if (ev.clientRequestId) clientRequestId = ev.clientRequestId
            if (ev.responseId) responseId = ev.responseId
            return
          }
          if (ev.type === 'thinking_delta') {
            status.value = 'thinking'
            thinkingText.value += ev.text
            return
          }
          if (ev.type === 'text_delta') {
            if (sawSafetyBlock) return
            status.value = 'streaming'
            rawOutput.value += ev.text
            if (input.kind === 'storyboard') {
              const parsed = parseStoryboardBlueprint(rawOutput.value)
              if (parsed) {
                blueprint.value = boundCastSnapshot.value.length
                  ? enforceCanonicalCastOnBlueprint(parsed, boundCastSnapshot.value)
                  : parsed
              }
            } else if (input.kind === 'optimize' && input.graphContext) {
              const parsed = parseCanvasPatchPlan(rawOutput.value, input.graphContext)
              if (parsed) patchPlan.value = parsed
            } else if (input.kind === 'assistant') {
              assistantText.value = rawOutput.value
            }
            return
          }
          if (ev.type === 'usage') {
            if (typeof ev.inputTokens === 'number') tokenCounts.input = ev.inputTokens
            if (typeof ev.outputTokens === 'number') tokenCounts.output = ev.outputTokens
            return
          }
          if (ev.type === 'done') {
            sawTerminalDone = true
            if (isSafetyBlockedFinishReason(ev.finishReason)) {
              sawSafetyBlock = true
              purgeSafetyBlockedOutput()
            }
            if (isLengthFinishReason(ev.finishReason)) {
              sawLengthTruncation = true
            }
            return
          }
          if (ev.type === 'error') {
            throw ev.error
          }
        },
      })

      if (
        disposed ||
        myRunToken !== activeRunToken ||
        (input.originBoardId !== null && deps.getBoard()?.id !== input.originBoardId)
      ) {
        return false
      }
      if (streamMeta.clientRequestId) clientRequestId = streamMeta.clientRequestId

      // Enforce moderation / safety finish reasons and require an explicit terminal done frame:
      // streams that close silently without any terminal event cannot leave actionable output behind.
      if (sawSafetyBlock) {
        purgeSafetyBlockedOutput()
        status.value = 'error'
        runError.value = '输出触发内容安全拦截，本次结果已自动清除且不可应用到画布，请调整描述后重试。'
        void fetchUsageSummary(myRunToken, clientRequestId, responseId, tokenCounts, Date.now() - startedAt, uid)
        return false
      }
      if (!sawTerminalDone) {
        purgeSafetyBlockedOutput()
        status.value = 'error'
        runError.value = '模型连接在返回结束状态前意外关闭，已清除未确认结果，请点击「重生成」重试。'
        void fetchUsageSummary(myRunToken, clientRequestId, responseId, tokenCounts, Date.now() - startedAt, uid)
        return false
      }

      if (input.kind === 'script_breakdown') {
        const parsed = !sawLengthTruncation && parseScriptBreakdownOutput(rawOutput.value)
        if (!parsed) {
          status.value = 'error'
          runError.value = '未收到完整的小说拆解，请缩短原文后重试。'
          void fetchUsageSummary(myRunToken, clientRequestId, responseId, tokenCounts, Date.now() - startedAt, uid)
          return false
        }
        breakdown.value = parsed
      } else if (input.kind === 'storyboard') {
        const rawParsed = parseStoryboardBlueprint(rawOutput.value)
        if (!rawParsed || rawParsed.shots.length === 0) {
          status.value = 'error'
          runError.value = '模型未返回可解析的分镜 JSON，请点击「重生成」或切换模型重试。'
          return false
        }
        const finalParsed = boundCastSnapshot.value.length
          ? enforceCanonicalCastOnBlueprint(rawParsed, boundCastSnapshot.value)
          : rawParsed
        blueprint.value = finalParsed
        if (!finalParsed.complete || sawLengthTruncation) {
          blueprintIncomplete.value = true
          status.value = 'error'
          runError.value = `模型输出因长度或格式提前结束（已解析 ${finalParsed.shots.length} 镜），建议「重生成」或谨慎应用已解析片段。`
          void fetchUsageSummary(myRunToken, clientRequestId, responseId, tokenCounts, Date.now() - startedAt, uid)
          return false
        }
      } else if (input.kind === 'optimize' && input.graphContext) {
        const finalPlan = parseCanvasPatchPlan(rawOutput.value, input.graphContext)
        if (!finalPlan) {
          status.value = 'error'
          runError.value = '模型未返回结构化调优建议 JSON，请点击「重生成」或切换模型重试。'
          return false
        }
        patchPlan.value = finalPlan
        if (!finalPlan.complete || sawLengthTruncation) {
          patchIncomplete.value = true
          status.value = 'error'
          runError.value = '模型输出因长度或格式提前截断，建议「重生成」或仅勾选确认已完整的建议项。'
          void fetchUsageSummary(myRunToken, clientRequestId, responseId, tokenCounts, Date.now() - startedAt, uid)
          return false
        }
      } else {
        assistantText.value = rawOutput.value.trim()
      }

      status.value = 'done'
      void fetchUsageSummary(myRunToken, clientRequestId, responseId, tokenCounts, Date.now() - startedAt, uid)
      return true
    } catch (err) {
      if (disposed || myRunToken !== activeRunToken) return false
      if (sawSafetyBlock) {
        purgeSafetyBlockedOutput()
        status.value = 'error'
        runError.value = '输出触发内容安全拦截，本次结果已自动清除且不可应用到画布，请调整描述后重试。'
        return false
      }
      if (isAbortLike(err) || controller.signal.aborted) {
        status.value = 'aborted'
        if (input.kind === 'storyboard' && blueprint.value && !blueprint.value.complete) {
          blueprintIncomplete.value = true
        }
        if (input.kind === 'optimize' && patchPlan.value && !patchPlan.value.complete) {
          patchIncomplete.value = true
        }
        return false
      }
      const normalized = err as Partial<PlaygroundNormalizedError>
      // Any server-side stream error (e.g. Responses response.failed / content_policy) must purge
      // partial unconfirmed output so failed/rejected streams can never remain applicable.
      purgeSafetyBlockedOutput()
      if (
        resolvedKeyId !== null &&
        (normalized?.status === 403 || normalized?.action === 'switch_key')
      ) {
        blockedKeyIds.add(resolvedKeyId)
      }
      status.value = 'error'
      runError.value =
        (typeof normalized?.message === 'string' && normalized.message.trim()) ||
        getApiErrorMessage(err, 'AI 生成失败，请稍后重试。')
      return false
    } finally {
      if (myRunToken === activeRunToken) {
        runLock = false
        if (runController === controller) {
          runController = null
        }
      }
    }
  }

  async function generateScriptBreakdown(script: string): Promise<boolean> {
    const text = script.trim()
    if (!text || runLock || isRunning.value || applying.value) return false
    if (Array.from(text).length > 12000) {
      runError.value = '原文最多 12000 字，请缩短后再拆解。'
      return false
    }
    mode.value = 'script_breakdown'
    const preset = DEFAULT_DIRECTOR_PRESETS.find(p => p.id === (presetId.value === 'short_drama' ? 'short_drama' : 'comic_drama'))!
    return runStream({
      kind: 'script_breakdown',
      systemPrompt: buildScriptBreakdownSystemPrompt(),
      userPrompt: `预设：${preset.label}（${preset.hint}）\n单场目标镜数：${shotCount.value}\n剧本原文：\n${sanitizeCanvasTextForLlm(text, 12000)}`,
      maxTokens: 7000,
      originBoardId: deps.getBoard()?.id ?? null,
    })
  }

  async function generateStoryboard(
    idea: string,
    sourceNode?: CanvasNodeDoc | null,
  ): Promise<boolean> {
    const trimmed = idea.trim()
    if (!trimmed || runLock || isRunning.value || applying.value) return false
    mode.value = 'storyboard'
    lastIdea.value = trimmed
    const originBoardId = deps.getBoard()?.id ?? null
    const preset = presets.value.find(p => p.id === presetId.value)
    const validSource =
      sourceNode &&
      (sourceNode.kind === 'image' ||
        sourceNode.kind === 'video' ||
        sourceNode.kind === 'video-draft')
        ? sourceNode
        : null
    const snapshotSource: BoundStoryboardSourceSnapshot | null = validSource
      ? {
          id: validSource.id,
          title: validSource.title?.trim() || validSource.kind,
          kind: validSource.kind,
          boardId: originBoardId ?? undefined,
          edgeRole: sourceEdgeRole.value,
        }
      : null

    const currentBoard = deps.getBoard()
    const currentDoc = deps.getDoc ? deps.getDoc() : currentBoard?.document ?? null
    const knownSecrets = currentDoc
      ? collectCanvasSecretTokens(currentDoc, currentDoc.edges, currentBoard?.attempts)
      : undefined
    const linkedNotes = validSource ? findLinkedNotesForNode(currentDoc, validSource.id) : []
    const activeCast = castCharacters.value.slice(0, 4).map(toDirectorCastCharacter)

    const systemPrompt = buildStoryboardDirectorSystemPrompt({
      shotCount: shotCount.value,
      presetId: presetId.value,
      presetLabel: preset?.label,
      includeNarration: includeNarration.value,
      sourceNode: validSource,
      sourceEdgeRole: snapshotSource?.edgeRole,
      existingNotes: linkedNotes,
      cast: activeCast,
      knownSecrets,
    })
    return runStream({
      kind: 'storyboard',
      systemPrompt,
      userPrompt: `创意需求：${trimmed}`,
      maxTokens: Math.min(4096, Math.max(1800, shotCount.value * 480)),
      originBoardId,
      snapshotStoryboardSource: snapshotSource,
      snapshotCast: activeCast,
    })
  }

  async function analyzeAndPlanPatch(
    instruction: string,
    selectedIds: readonly string[] = [],
  ): Promise<boolean> {
    const trimmed = instruction.trim()
    const currentBoard = deps.getBoard()
    if (!trimmed || !currentBoard || runLock || isRunning.value || applying.value) return false
    const currentDoc = deps.getDoc ? deps.getDoc() : currentBoard.document
    if (!currentDoc.nodes.length) {
      runError.value = '当前画布为空，请先切换「新建分镜」或手动创建几个节点后再分析调优。'
      return false
    }
    mode.value = 'optimize'
    lastOptimizeInstruction.value = trimmed
    const graphContext = serializeCanvasGraphContext(currentBoard, currentDoc, selectedIds)
    const systemPrompt = buildCanvasPatchSystemPrompt(graphContext)
    return runStream({
      kind: 'optimize',
      systemPrompt,
      userPrompt: `导演指令：${trimmed}`,
      maxTokens: 3200,
      originBoardId: currentBoard.id,
      graphContext,
    })
  }

  async function askAssistant(
    instruction: string,
    targetNode?: CanvasNodeDoc | null,
    action: PolishActionId = 'custom',
  ): Promise<boolean> {
    const trimmed = instruction.trim()
    if (!trimmed || runLock || isRunning.value || applying.value) return false
    mode.value = 'assistant'
    const originBoardId = deps.getBoard()?.id ?? null
    const validTarget =
      targetNode && (targetNode.kind === 'note' || targetNode.kind === 'video-draft')
        ? targetNode
        : null
    const snapshotTarget: BoundNodeSnapshot | null = validTarget
      ? {
          id: validTarget.id,
          title: validTarget.title?.trim() || (validTarget.kind === 'note' ? '设定便签' : '视频分镜'),
          kind: validTarget.kind,
          boardId: originBoardId ?? undefined,
        }
      : null

    const currentBoard = deps.getBoard()
    const currentDoc = deps.getDoc ? deps.getDoc() : currentBoard?.document ?? null
    const knownSecrets = currentDoc
      ? collectCanvasSecretTokens(currentDoc, currentDoc.edges, currentBoard?.attempts)
      : undefined
    const linkedNotes = validTarget ? findLinkedNotesForNode(currentDoc, validTarget.id) : []

    const systemPrompt = buildAssistantSystemPrompt({
      targetNode: validTarget,
      relatedNotes: linkedNotes,
      action,
      knownSecrets,
    })
    return runStream({
      kind: 'assistant',
      systemPrompt,
      userPrompt: trimmed,
      maxTokens: 1600,
      originBoardId,
      snapshotAssistantTarget: snapshotTarget,
    })
  }

  async function quickPolishNode(
    targetNode: CanvasNodeDoc,
    action: Exclude<PolishActionId, 'custom'>,
  ): Promise<boolean> {
    const preset = QUICK_POLISH_ACTIONS.find(item => item.id === action)
    if (!preset) return false
    return askAssistant(preset.instruction, targetNode, action)
  }

  function updateBlueprintShotPrompt(index: number, nextPrompt: string): void {
    const current = blueprint.value
    if (!current || index < 0 || index >= current.shots.length) return
    const shots = current.shots.map((s, idx) =>
      idx === index ? { ...s, prompt: nextPrompt } : s,
    )
    blueprint.value = { ...current, shots }
  }

  function updateBlueprintShotNarration(index: number, nextNarration: string): void {
    const current = blueprint.value
    if (!current || index < 0 || index >= current.shots.length) return
    const shots = current.shots.map((s, idx) =>
      idx === index ? { ...s, narration: nextNarration } : s,
    )
    blueprint.value = { ...current, shots }
  }

  function updateBlueprintTitle(nextTitle: string): void {
    const current = blueprint.value
    if (!current) return
    blueprint.value = { ...current, title: nextTitle }
  }

  async function applyBlueprintToCanvas(): Promise<CanvasStoryboardCreatedSummary | null> {
    const currentBlueprint = blueprint.value
    const currentBoard = deps.getBoard()
    if (!currentBlueprint || !currentBlueprint.shots.length || !currentBoard) return null
    if (applying.value || isRunning.value || runLock) return null

    if (lastCreated.value) {
      storyboardApplyError.value = '该分镜蓝图已落盘到画布，请勿重复提交；如需新一组请重新生成。'
      return null
    }
    if (storyboardApplyLocked.value) {
      storyboardApplyError.value = '上次落盘结果尚未确认，请先点击「重新加载画布」核对结果，避免重复追加。'
      storyboardApplyNeedsReload.value = true
      return null
    }

    if (!boundBoardId.value || boundBoardId.value !== currentBoard.id) {
      storyboardApplyError.value = '当前蓝图未绑定到此画布，请重新生成分镜后再应用。'
      return null
    }

    const boundSource = boundStoryboardSource.value
    if (boundSource) {
      const currentDoc = deps.getDoc ? deps.getDoc() : currentBoard.document
      const stillPresent = currentDoc.nodes.some(
        n =>
          n.id === boundSource.id &&
          (n.kind === 'image' || n.kind === 'video' || n.kind === 'video-draft'),
      )
      if (!stillPresent) {
        storyboardApplyError.value = `原绑定的素材「${boundSource.title}」已从画布移除。请先点击「解绑素材」转为纯文字分镜，或重新生成。`
        return null
      }
    }

    const myGen = blueprintGeneration
    applying.value = true
    storyboardApplyError.value = ''
    storyboardApplyNeedsReload.value = false

    try {
      const outcome = await deps.applyStoryboard(latestBoard => {
        if (boundBoardId.value && boundBoardId.value !== latestBoard.id) return null
        if (boundSource) {
          const existsNow = latestBoard.document.nodes.some(
            n =>
              n.id === boundSource.id &&
              (n.kind === 'image' || n.kind === 'video' || n.kind === 'video-draft'),
          )
          if (!existsNow) return null
        }
        const defaultCharacters: CanvasCharacterRef[] = boundCastSnapshot.value.map(member => ({
          character_id: member.asset_id,
          ...(member.handle ? { handle: member.handle } : {}),
          ...(member.name ? { name: member.name } : {}),
          ...(member.voice_accessible && member.voice_id ? { voice_id: member.voice_id } : {}),
        }))
        return toStoryboardApplyRequest(currentBlueprint, {
          revision: latestBoard.revision,
          sourceNodeId: boundSource?.id,
          sourceEdgeRole: boundSource?.edgeRole,
          ...(defaultCharacters.length ? { characters: defaultCharacters } : {}),
        })
      })

      if (disposed || myGen !== blueprintGeneration) return null

      if (!outcome.ok) {
        storyboardApplyError.value = outcome.error
        storyboardApplyNeedsReload.value = Boolean(outcome.conflict || outcome.unconfirmed)
        if (outcome.unconfirmed) {
          storyboardApplyLocked.value = true
        }
        return null
      }

      lastCreated.value = outcome.created
      blueprintIncomplete.value = false
      storyboardApplyLocked.value = true
      deps.onApplied?.(outcome.created, currentBlueprint)
      return outcome.created
    } finally {
      applying.value = false
    }
  }

  async function applyPatchPlanToCanvas(
    selectedItemIds: ReadonlySet<string>,
  ): Promise<CanvasDirectorPatchAppliedSummary | null> {
    const plan = patchPlan.value
    const currentBoard = deps.getBoard()
    if (!plan || !currentBoard || !deps.applyDirectorPatch) return null
    if (applying.value || isRunning.value || runLock) return null

    if (lastPatchApplied.value) {
      patchApplyError.value = '该调优方案已落盘到画布，请勿重复提交；如需进一步修改请重新分析。'
      return null
    }
    if (patchApplyLocked.value) {
      patchApplyError.value = '上次落盘结果尚未确认，请先点击「重新加载画布」核对结果，避免重复追加。'
      patchApplyNeedsReload.value = true
      return null
    }

    if (!boundBoardId.value || boundBoardId.value !== currentBoard.id) {
      patchApplyError.value = '当前调优方案未绑定到此画布，请重新分析后再应用。'
      return null
    }

    const currentDoc = deps.getDoc ? deps.getDoc() : currentBoard.document
    const precheck = validateAndBuildDirectorPatchRequest(
      plan,
      selectedItemIds,
      currentBoard,
      currentDoc,
      lastPatchGraphContext,
    )
    if (!precheck.ok) {
      patchApplyError.value = precheck.error
      return null
    }

    const myGen = patchGeneration
    applying.value = true
    patchApplyError.value = ''
    patchApplyNeedsReload.value = false
    let buildValidationError = ''

    try {
      const outcome = await deps.applyDirectorPatch(latestBoard => {
        if (!boundBoardId.value || boundBoardId.value !== latestBoard.id) return null
        const validated = validateAndBuildDirectorPatchRequest(
          plan,
          selectedItemIds,
          latestBoard,
          latestBoard.document,
          lastPatchGraphContext,
        )
        if (!validated.ok) {
          buildValidationError = validated.error
          return null
        }
        return validated.request
      })

      if (disposed || myGen !== patchGeneration) return null

      if (!outcome.ok) {
        patchApplyError.value = buildValidationError || outcome.error
        patchApplyNeedsReload.value = Boolean(outcome.conflict || outcome.unconfirmed)
        if (outcome.unconfirmed) {
          patchApplyLocked.value = true
        }
        return null
      }

      lastPatchApplied.value = outcome.applied
      patchIncomplete.value = false
      patchApplyLocked.value = true
      deps.onPatchApplied?.(outcome.applied, plan)
      return outcome.applied
    } finally {
      applying.value = false
    }
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      disposed = true
      abortRun()
      loadController?.abort()
    })
  }

  return {
    capabilities,
    walletCatalog,
    isWalletMode,
    loadingCatalog,
    catalogLoaded,
    catalogError,
    directorEnabled,
    modelGroups,
    modelOptions,
    selectedModelId,
    selectedModel,
    presets,
    mode,
    shotCount,
    presetId,
    includeNarration,
    sourceEdgeRole,
    thinkingEnabled,
    status,
    isRunning,
    rawOutput,
    thinkingText,
    blueprint,
    blueprintIncomplete,
    patchPlan,
    patchIncomplete,
    patchScopeCount,
    assistantText,
    boundBoardId,
    boundAssistantTarget,
    boundStoryboardSource,
    castCharacters,
    addCastCharacter,
    removeCastCharacter,
    clearCastCharacters,
    runError,
    usage,
    applying,
    applyError,
    applyNeedsReload,
    applySubmissionLocked,
    lastCreated,
    lastPatchApplied,
    lastIdea,
    lastOptimizeInstruction,
    ensureReady,
    selectModel,
    detachBoundStoryboardSource,
    onBoardChanged,
    onBoardReloaded,
    resetForOwnerChange,
    clearResult,
    abortRun,
    breakdown,
    generateScriptBreakdown,
    generateStoryboard,
    analyzeAndPlanPatch,
    askAssistant,
    quickPolishNode,
    updateBlueprintShotPrompt,
    updateBlueprintShotNarration,
    updateBlueprintTitle,
    applyBlueprintToCanvas,
    applyPatchPlanToCanvas,
    getLastPatchGraphContext: () => lastPatchGraphContext,
  }
}
