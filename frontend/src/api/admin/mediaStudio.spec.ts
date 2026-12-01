import { beforeEach, describe, expect, it, vi } from 'vitest'
import { apiClient } from '../client'
import { getMediaStudioModelPolicy, updateMediaStudioModelPolicy } from './mediaStudio'

vi.mock('../client', () => ({ apiClient: { get: vi.fn(), put: vi.fn() } }))
beforeEach(() => vi.resetAllMocks())

const route = '/admin/media-studio/model-policy'
const model = 'wan/wan3.0-video'
const revision = 'a'.repeat(64)
const original = {
  amount: 0.3,
  currency: 'CNY',
  unit: 'second',
  source_name: 'Fixture source',
  source_url: 'https://pricing.example/wan',
  verified_on: '2026-11-22',
} as const

describe('admin media studio policy API', () => {
  it('reads both the snapshot and the unfiltered video candidates', async () => {
    const signal = new AbortController().signal
    const payload = {
      policy: {
        revision,
        models: { image: {}, video: { [model]: { disabled: true, official_prices: { '480p': original } } } },
      },
      video: {
        enabled: true,
        models: [{
          id: model, label: '万相 3.0', group_id: 0, dispatch_enabled: false,
          price_storage: 'video_model_prices', price_tiers: ['480p', '720p', '1080p'],
          official_price_tiers: ['480p', '720p', '1080p'],
        }],
      },
    }
    vi.mocked(apiClient.get).mockResolvedValueOnce({ data: payload })

    await expect(getMediaStudioModelPolicy(signal)).resolves.toEqual(payload)
    expect(apiClient.get).toHaveBeenCalledWith(route, { signal })
  })

  it('sends the saved revision and an explicit empty map when clearing references', async () => {
    const snapshot = { revision: 'b'.repeat(64), models: { image: {}, video: { [model]: { disabled: false, official_prices: {} } } } }
    vi.mocked(apiClient.put).mockResolvedValueOnce({ data: snapshot })

    await expect(updateMediaStudioModelPolicy({
      expected_revision: revision, kind: 'video', model,
      policy: { disabled: false, official_prices: {} },
    })).resolves.toEqual(snapshot)
    expect(apiClient.put).toHaveBeenCalledWith(route, {
      expected_revision: revision, kind: 'video', model,
      policy: { disabled: false, official_prices: {} },
    })
  })

  it('passes revision conflicts to the editor without retrying or clearing prices', async () => {
    const conflict = { status: 409, reason: 'MEDIA_STUDIO_POLICY_CHANGED' }
    const change = {
      expected_revision: revision, kind: 'video', model,
      policy: { disabled: true, official_prices: { '480p': original } },
    } as const
    vi.mocked(apiClient.put).mockRejectedValueOnce(conflict)

    await expect(updateMediaStudioModelPolicy(change)).rejects.toBe(conflict)
    expect(apiClient.put).toHaveBeenCalledWith(route, change)
    expect(apiClient.put).toHaveBeenCalledTimes(1)
  })
})
