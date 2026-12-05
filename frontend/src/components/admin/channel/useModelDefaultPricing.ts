import { onScopeDispose, ref } from 'vue'
import channelsAPI from '@/api/admin/channels'
import settingsAPI, { type ModelPricingLookupResult } from '@/api/admin/settings'
import { extractApiErrorMessage } from '@/utils/apiError'
import { normalizePricingCurrency, perTokenToMTok, type PricingFormEntry } from './types'

const priceFields = [
  'input_price', 'output_price', 'cache_write_price', 'cache_write_1h_price', 'cache_write_12h_price',
  'cache_read_price', 'image_input_price', 'image_output_price',
] as const

export function useModelDefaultPricing(
  entry: () => PricingFormEntry,
  update: (entry: PricingFormEntry) => void,
  platform?: () => string | undefined,
) {
  const state = ref('')
  const failure = ref('')
  const onlineLoading = ref(false)
  const onlineError = ref('')
  const onlineResult = ref<ModelPricingLookupResult | null>(null)
  const saveOnlineToGlobal = ref(true)
  const applyingOnline = ref(false)

  let revision = 0
  onScopeDispose(() => { revision++ })

  async function fillDefaultPrices(models = entry().models) {
    const model = models[0]
    if (models.length !== 1 || !model || entry().billing_mode !== 'token') return
    const request = ++revision
    const currency = normalizePricingCurrency(entry().currency)
    const prices = JSON.stringify(priceFields.map(field => entry()[field]))
    state.value = 'admin.channels.form.defaultPricingLoading'
    try {
      const result = await channelsAPI.getModelDefaultPricing(model, currency)
      if (request !== revision) return
      if (entry().models.length !== 1 || entry().models[0] !== model ||
          entry().billing_mode !== 'token' || normalizePricingCurrency(entry().currency) !== currency ||
          JSON.stringify(priceFields.map(field => entry()[field])) !== prices) {
        state.value = ''
        return
      }
      if (!result.found) {
        state.value = 'admin.channels.form.defaultPricingMissing'
        return
      }
      if ((result.currency ?? 'USD') !== currency) {
        state.value = 'admin.channels.form.defaultPricingError'
        return
      }
      const next = { ...entry(), models }
      for (const field of priceFields) {
        next[field] = entry()[field] ?? perTokenToMTok(result[field] ?? null)
      }
      next.reasoning_effort_multipliers = entry().reasoning_effort_multipliers ?? result.reasoning_effort_multipliers ?? null
      update(next)
      state.value = 'admin.channels.form.defaultPricingFilled'
    } catch (error) {
      if (request === revision) {
        state.value = 'admin.channels.form.defaultPricingError'
        failure.value = extractApiErrorMessage(error, '')
      }
    }
  }

  async function lookupOnlinePrices() {
    const models = entry().models
    const model = models[0]
    if (models.length !== 1 || !model || entry().billing_mode !== 'token' || onlineLoading.value) return
    const request = ++revision
    const currency = normalizePricingCurrency(entry().currency)
    onlineLoading.value = true
    onlineError.value = ''
    onlineResult.value = null
    try {
      const resp = await channelsAPI.lookupModelPricing({
        models: [model],
        platform: platform?.() || undefined,
        currency,
        skip_local: true,
      })
      if (request !== revision) return
      const item = resp.results?.[0]
      if (!item) {
        onlineError.value = 'No lookup response returned'
        return
      }
      onlineResult.value = item
      if (!item.found && item.error) {
        onlineError.value = item.error
      }
    } catch (error) {
      if (request === revision) {
        onlineError.value = extractApiErrorMessage(error, '')
      }
    } finally {
      if (request === revision) {
        onlineLoading.value = false
      }
    }
  }

  async function applyOnlineResult() {
    const item = onlineResult.value
    if (!item || !item.found || applyingOnline.value) return
    const current = entry()
    const currency = normalizePricingCurrency(item.currency ?? current.currency)
    applyingOnline.value = true
    onlineError.value = ''
    try {
      if (saveOnlineToGlobal.value && (item.input_price || item.output_price)) {
        await settingsAPI.upsertCustomModelPricingDefaults([{
          model: item.model,
          platform: platform?.() || item.platform || '',
          currency,
          input_price: item.input_price ?? 0,
          output_price: item.output_price ?? 0,
          cache_write_price: item.cache_write_price ?? 0,
          cache_write_1h_price: item.cache_write_1h_price ?? 0,
          cache_read_price: item.cache_read_price ?? 0,
          image_input_price: item.image_input_price ?? 0,
          image_output_price: item.image_output_price ?? 0,
          source: item.source || 'online_lookup',
          source_url: item.source_url || '',
          notes: item.notes || '',
        }])
      }
      const next: PricingFormEntry = {
        ...current,
        currency,
        input_price: item.input_price != null ? perTokenToMTok(item.input_price) : current.input_price,
        output_price: item.output_price != null ? perTokenToMTok(item.output_price) : current.output_price,
        cache_write_price: item.cache_write_price != null ? perTokenToMTok(item.cache_write_price) : current.cache_write_price,
        cache_write_1h_price: item.cache_write_1h_price != null ? perTokenToMTok(item.cache_write_1h_price) : current.cache_write_1h_price,
        cache_read_price: item.cache_read_price != null ? perTokenToMTok(item.cache_read_price) : current.cache_read_price,
        image_input_price: item.image_input_price != null ? perTokenToMTok(item.image_input_price) : current.image_input_price,
        image_output_price: item.image_output_price != null ? perTokenToMTok(item.image_output_price) : current.image_output_price,
      }
      update(next)
      onlineResult.value = null
      state.value = 'admin.channels.form.defaultPricingFilled'
    } catch (error) {
      onlineError.value = extractApiErrorMessage(error, '')
    } finally {
      applyingOnline.value = false
    }
  }

  function clearOnlineResult() {
    onlineResult.value = null
    onlineError.value = ''
  }

  function onModelsUpdate(models: string[]) {
    const previous = entry()
    revision++
    state.value = ''
    failure.value = ''
    onlineResult.value = null
    onlineError.value = ''
    update({ ...previous, models })
    const hasPrice = priceFields.some(field => previous[field] != null) || previous.per_request_price != null
    if (previous.models.length === 0 && models.length === 1 && !hasPrice) {
      void fillDefaultPrices(models)
    }
  }

  return {
    state,
    failure,
    fillDefaultPrices,
    onModelsUpdate,
    onlineLoading,
    onlineError,
    onlineResult,
    saveOnlineToGlobal,
    applyingOnline,
    lookupOnlinePrices,
    applyOnlineResult,
    clearOnlineResult,
  }
}
