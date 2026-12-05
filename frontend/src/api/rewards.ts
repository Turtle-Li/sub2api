import { createEventHook } from '@vueuse/core'
import { apiClient } from './client'
import type {
  AdminBonusBucketItem,
  AdminBonusBucketsPage,
  AdminBonusCostLedgerResponse,
  AdminCardCatalogResponse,
  AdminCardStatsResponse,
  AdminRewardsConfigResponse,
  AdminRewardsStats,
  BonusCreditLedgerPage,
  CaptchaSubmission,
  CardCatalogItem,
  CardHoloUpgradeResponse,
  CardMarkSeenResponse,
  CardPackOpenResponse,
  CardPackType,
  CardRarity,
  CardSalvageResponse,
  CardShowcaseResponse,
  CardsOverview,
  CheckinResult,
  FarmClearPestResult,
  FarmExchangeResult,
  FarmHarvestResult,
  FarmOverview,
  FarmPlantResult,
  FarmWaterResult,
  LotteryDrawResult,
  LotteryOverview,
  MinigameClaimResult,
  MinigameKey,
  MinigameScoreResult,
  MinigamesOverview,
  RewardActionType,
  RewardChallengeResponse,
  RewardsOverview,
  RewardSystemConfig,
} from '@/types/rewards'

export function generateRequestId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  const bytes = new Uint8Array(16)
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes)
  } else {
    for (let i = 0; i < 16; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256)
    }
  }
  // RFC 4122 UUID v4
  bytes[6] = (bytes[6] & 0x0f) | 0x40
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

const rewardsChangedHook = createEventHook<string>()
export const onRewardsChanged = rewardsChangedHook.on
export const notifyRewardsChanged = (reason: string) => {
  void rewardsChangedHook.trigger(reason)
}

export const rewardsAPI = {
  async getOverview(): Promise<RewardsOverview> {
    const { data } = await apiClient.get<RewardsOverview>('/rewards/overview')
    return data
  },

  async createChallenge(action: RewardActionType): Promise<RewardChallengeResponse> {
    const { data } = await apiClient.post<RewardChallengeResponse>('/rewards/challenge', { action })
    return data
  },

  async checkin(payload: CaptchaSubmission): Promise<CheckinResult> {
    const { data } = await apiClient.post<CheckinResult>('/rewards/checkin', payload)
    notifyRewardsChanged('checkin')
    return data
  },

  async getCredits(params?: { page?: number; page_size?: number; event_type?: string }): Promise<BonusCreditLedgerPage> {
    const { data } = await apiClient.get<BonusCreditLedgerPage>('/rewards/credits', { params })
    return data
  },

  async getLottery(): Promise<LotteryOverview> {
    const { data } = await apiClient.get<LotteryOverview>('/rewards/lottery')
    return data
  },

  async drawLottery(challengeId?: string): Promise<LotteryDrawResult> {
    const { data } = await apiClient.post<LotteryDrawResult>('/rewards/lottery/draw', {
      challenge_id: challengeId || undefined,
    })
    notifyRewardsChanged('lottery')
    return data
  },

  async getFarm(): Promise<FarmOverview> {
    const { data } = await apiClient.get<FarmOverview>('/rewards/farm')
    return data
  },

  async plantFarm(plotIndexes: number[], cropKey: string): Promise<FarmPlantResult> {
    const { data } = await apiClient.post<FarmPlantResult>('/rewards/farm/plant', {
      plot_indexes: plotIndexes,
      crop_key: cropKey,
    })
    return data
  },

  async waterFarm(plotIndex: number): Promise<FarmWaterResult> {
    const { data } = await apiClient.post<FarmWaterResult>('/rewards/farm/water', {
      plot_index: plotIndex,
    })
    return data
  },

  async harvestFarm(plotIndexes?: number[]): Promise<FarmHarvestResult> {
    const { data } = await apiClient.post<FarmHarvestResult>('/rewards/farm/harvest', {
      plot_indexes: plotIndexes && plotIndexes.length > 0 ? plotIndexes : undefined,
    })
    notifyRewardsChanged('farm_harvest')
    return data
  },

  async clearFarmPest(plotIndex: number): Promise<FarmClearPestResult> {
    const { data } = await apiClient.post<FarmClearPestResult>('/rewards/farm/clear-pest', {
      plot_index: plotIndex,
    })
    return data
  },

  async exchangeFarm(itemId: string, proof?: CaptchaSubmission): Promise<FarmExchangeResult> {
    const { data } = await apiClient.post<FarmExchangeResult>('/rewards/farm/exchange', {
      item_id: itemId,
      ...(proof || {}),
    })
    notifyRewardsChanged('farm_exchange')
    return data
  },

  async getMinigames(): Promise<MinigamesOverview> {
    const { data } = await apiClient.get<MinigamesOverview>('/rewards/minigames')
    return data
  },

  async submitMinigameScore(
    gameKey: MinigameKey,
    score: number,
    meta?: Record<string, unknown>,
  ): Promise<MinigameScoreResult> {
    const { data } = await apiClient.post<MinigameScoreResult>('/rewards/minigames/score', {
      game_key: gameKey,
      score,
      meta: meta || {},
    })
    return data
  },

  async claimMinigameDaily(
    gameKey: MinigameKey,
    score: number,
    proof: CaptchaSubmission,
  ): Promise<MinigameClaimResult> {
    const { data } = await apiClient.post<MinigameClaimResult>('/rewards/minigames/claim', {
      game_key: gameKey,
      score,
      ...proof,
    })
    notifyRewardsChanged('minigame_claim')
    return data
  },

  // ==================== Admin ====================

  async getAdminConfig(): Promise<AdminRewardsConfigResponse> {
    const { data } = await apiClient.get<AdminRewardsConfigResponse>('/admin/rewards/config')
    return data
  },

  async publishAdminConfig(revision: number, config: RewardSystemConfig): Promise<AdminRewardsConfigResponse> {
    const { data } = await apiClient.put<AdminRewardsConfigResponse>('/admin/rewards/config', {
      revision,
      config,
    })
    notifyRewardsChanged('admin_config')
    return data
  },

  async getAdminStats(): Promise<AdminRewardsStats> {
    const { data } = await apiClient.get<AdminRewardsStats>('/admin/rewards/stats')
    return data
  },

  async getAdminBuckets(params?: {
    page?: number
    page_size?: number
    user_id?: number
    email?: string
    status?: string
    bucket_key?: string
  }): Promise<AdminBonusBucketsPage> {
    const { data } = await apiClient.get<AdminBonusBucketsPage>('/admin/rewards/buckets', { params })
    return data
  },

  async revokeAdminBucket(bucketId: number, reason: string): Promise<AdminBonusBucketItem> {
    const { data } = await apiClient.post<AdminBonusBucketItem>(`/admin/rewards/buckets/${bucketId}/revoke`, {
      reason,
    })
    notifyRewardsChanged('admin_revoke')
    return data
  },

  async grantAdminBonus(payload: { user_id: number; amount: number; notes: string; idempotency_key?: string }): Promise<AdminBonusBucketItem> {
    const { data } = await apiClient.post<AdminBonusBucketItem>('/admin/rewards/grants', {
      ...payload,
      idempotency_key: payload.idempotency_key || generateRequestId(),
    })
    notifyRewardsChanged('admin_grant')
    return data
  },

  // ==================== Card Collection (User) ====================

  async getCards(includeCatalog = true): Promise<CardsOverview> {
    const { data } = await apiClient.get<CardsOverview>('/rewards/cards', {
      params: { include_catalog: includeCatalog ? 1 : 0 },
    })
    return data
  },

  async markCardsSeen(
    payload?: number | { upToEventId?: number; eventIds?: number[]; cardId?: string },
  ): Promise<CardMarkSeenResponse> {
    const body =
      typeof payload === 'number' || payload === undefined
        ? { up_to_event_id: payload }
        : {
            up_to_event_id: payload.upToEventId,
            event_ids: payload.eventIds,
            card_id: payload.cardId,
          }
    const { data } = await apiClient.post<CardMarkSeenResponse>('/rewards/cards/mark-seen', body)
    return data
  },

  async openCardPack(payload: {
    pack_type: CardPackType
    series_key?: string
    quantity?: number
    request_id?: string
  }): Promise<CardPackOpenResponse> {
    const { data } = await apiClient.post<CardPackOpenResponse>('/rewards/cards/packs/open', {
      request_id: payload.request_id || generateRequestId(),
      pack_type: payload.pack_type,
      series_key: payload.series_key || undefined,
      quantity: payload.quantity ?? 1,
    })
    return data
  },

  async salvageCards(rarities?: CardRarity[]): Promise<CardSalvageResponse> {
    const { data } = await apiClient.post<CardSalvageResponse>('/rewards/cards/salvage', {
      rarities: rarities && rarities.length > 0 ? rarities : undefined,
    })
    return data
  },

  async upgradeCardHolo(cardId: string): Promise<CardHoloUpgradeResponse> {
    const { data } = await apiClient.post<CardHoloUpgradeResponse>('/rewards/cards/holo', {
      card_id: cardId,
    })
    return data
  },

  async updateCardShowcase(cardIds: string[]): Promise<CardShowcaseResponse> {
    const { data } = await apiClient.post<CardShowcaseResponse>('/rewards/cards/showcase', {
      card_ids: cardIds,
    })
    return data
  },

  // ==================== Card Collection (Admin) ====================

  async getAdminCardCatalog(): Promise<AdminCardCatalogResponse> {
    const { data } = await apiClient.get<AdminCardCatalogResponse>('/admin/rewards/cards/catalog')
    return data
  },

  async createAdminCard(revision: number, item: CardCatalogItem): Promise<{ revision: number; item: CardCatalogItem }> {
    const { data } = await apiClient.post<{ revision: number; item: CardCatalogItem }>('/admin/rewards/cards/catalog', {
      revision,
      item,
    })
    return data
  },

  async updateAdminCard(
    cardId: string,
    revision: number,
    item: CardCatalogItem,
  ): Promise<{ revision: number; item: CardCatalogItem }> {
    const { data } = await apiClient.put<{ revision: number; item: CardCatalogItem }>(
      `/admin/rewards/cards/catalog/${encodeURIComponent(cardId)}`,
      { revision, item },
    )
    return data
  },

  async getAdminCardStats(): Promise<AdminCardStatsResponse> {
    const { data } = await apiClient.get<AdminCardStatsResponse>('/admin/rewards/cards/stats')
    return data
  },

  async grantAdminCards(payload: {
    user_id: number
    card_id?: string
    is_holo?: boolean
    shards?: number
    packs?: number
    reason: string
    request_id?: string
  }): Promise<Record<string, unknown>> {
    const { data } = await apiClient.post<Record<string, unknown>>('/admin/rewards/cards/grants', {
      ...payload,
      request_id: payload.request_id || generateRequestId(),
    })
    return data
  },

  async getAdminBonusCostLedger(params?: {
    from?: string
    to?: string
  }): Promise<AdminBonusCostLedgerResponse> {
    const { data } = await apiClient.get<AdminBonusCostLedgerResponse>('/admin/finance/ledger', {
      params: { ...params, limit: 1 },
    })
    return data
  },
}
