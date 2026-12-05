export type RewardActionType = 'checkin' | 'lottery' | 'farm_exchange' | 'minigame_claim'
export type MinigameKey = 'turtle_run' | '2048' | 'minesweeper'
export type RewardPrizeType = 'bonus_credit' | 'farm_coins' | 'water_drops' | 'rare_seed'
export type FarmExchangeTargetType = 'bonus_credit' | 'lottery_ticket' | 'water_drops'
export type CheckinBonusItemType = 'water_drops' | 'farm_coins' | 'card_shards' | 'lottery_ticket'
export type CheckinBonusMode = 'disabled' | 'fixed_all' | 'random_one'

export interface CheckinBonusItemPublic {
  id: string
  name: string
  type: CheckinBonusItemType
  amount: number
}

export interface CheckinBonusItemConfig extends CheckinBonusItemPublic {
  weight: number
  enabled: boolean
}

export interface BonusBalanceBucket {
  id: number
  bucket_key: string
  granted_amount: number
  consumed_amount?: number
  expired_amount?: number
  revoked_amount?: number
  remaining_amount: number
  expires_at: string
  status?: 'active' | 'consumed' | 'expired' | 'revoked'
}

export interface CaptchaSubmission {
  challenge_id?: string
  turnstile_token?: string
  tencent_captcha_ticket?: string
  tencent_captcha_randstr?: string
  aliyun_captcha_param?: string
}

export interface RewardChallengeResponse {
  challenge_id: string
  expires_in_seconds: number
  min_delay_ms: number
}

export interface RewardEligibility {
  eligible: boolean
  reason: string
  current_recharged: number
  min_total_recharged: number
  current_level: number
  min_membership_level: number
  match_mode: 'or' | 'and'
}

export interface RewardMembershipSummary {
  level: number
  display_name: string
  multiplier_bps: number
  multiplier_percent: number
  unlocked_plots: number
  monthly_makeup_limit: number
  monthly_makeup_used: number
}

export interface RewardBonusBalanceSummary {
  total_remaining: number
  max_active_limit: number
  expire_weeks_after_bucket: number
  ledger_retention_days?: number
  current_bucket_key: string
  current_bucket_expires_at: string
  active_buckets: BonusBalanceBucket[]
}

export interface CheckinRecordSummary {
  checkin_date: string
  cycle_day: number
  final_credit: number
  streak_bonus_credit: number
  bonus_lottery_tickets: number
  bonus_water_drops: number
  bonus_extra_items?: CheckinBonusItemPublic[]
  multiplier_bps: number
  used_makeup_protection: boolean
}

export interface RewardCheckinSummary {
  today_date: string
  checked_in_today: boolean
  cycle_day: number
  cycle_days: number
  current_streak: number
  longest_streak: number
  total_checkins: number
  reward_mode: 'fixed' | 'random_range'
  estimated_min_credit: number
  estimated_max_credit: number
  streak_bonus_credit: number
  streak_bonus_lottery_tickets: number
  daily_water_drops: number
  daily_bonus_mode?: CheckinBonusMode | string
  daily_bonus_items?: CheckinBonusItemPublic[]
  recent_records: CheckinRecordSummary[]
}

export interface RewardWallet {
  lottery_tickets: number
  farm_coins: number
  water_drops: number
  seed_inventory: Record<string, number>
}

export interface RewardCaptchaRequirement {
  required: boolean
  provider_configured: boolean
}

export interface RewardsOverview {
  enabled: boolean
  checkin_enabled: boolean
  lottery_enabled: boolean
  farm_enabled: boolean
  minigames_enabled: boolean
  timezone: string
  eligibility: RewardEligibility
  membership: RewardMembershipSummary
  bonus_balance: RewardBonusBalanceSummary
  checkin: RewardCheckinSummary
  wallet: RewardWallet
  captcha: RewardCaptchaRequirement
  minigame_daily_claimed: boolean
}

export interface CheckinResult {
  checkin_date: string
  cycle_day: number
  current_streak: number
  base_credit: number
  multiplier_bps: number
  final_credit: number
  streak_bonus_credit: number
  bonus_lottery_tickets: number
  bonus_water_drops: number
  bonus_farm_coins?: number
  bonus_card_shards?: number
  bonus_extra_items?: CheckinBonusItemPublic[]
  used_makeup_protection: boolean
  balance_capped: boolean
  bucket_key: string
  expires_at: string
  total_bonus_balance: number
  card_drops?: CardDropResult[]
}

export interface BonusCreditLedgerItem {
  id: number
  bucket_id: number
  bucket_key: string
  event_type: 'grant' | 'expired' | 'revoked' | string
  source_type: string
  source_ref: string
  amount: number
  expires_at: string
  notes: string
  created_at: string
}

export interface BonusCreditLedgerPage {
  items: BonusCreditLedgerItem[]
  total: number
  page: number
  page_size: number
  retention_days?: number
}

export interface LotteryPrizePublic {
  id: string
  name: string
  type: RewardPrizeType
  item_key?: string
  amount?: number
  probability_percent?: number
}

export interface LotteryDrawRecord {
  id: number
  prize_id: string
  prize_name: string
  prize_type: RewardPrizeType
  amount: number
  bucket_key?: string
  expires_at?: string
  created_at: string
}

export interface LotteryOverview {
  enabled: boolean
  tickets: number
  daily_draws_used: number
  daily_draw_limit: number
  prizes: LotteryPrizePublic[]
  recent_records: LotteryDrawRecord[]
}

export interface LotteryDrawResult {
  prize: {
    id: string
    name: string
    type: RewardPrizeType
    item_key?: string
    amount: number
  }
  remaining_tickets: number
  bucket_key?: string
  expires_at?: string
  balance_capped: boolean
  wallet: RewardWallet
  card_drops?: CardDropResult[]
}

export interface FarmPlot {
  plot_index: number
  unlocked: boolean
  crop_key: string
  planted_at?: string | null
  mature_at?: string | null
  watered: boolean
  pest_active: boolean
  ready: boolean
}

export interface FarmCrop {
  key: string
  name: string
  seed_cost: number
  grow_minutes: number
  harvest_coins: number
  bonus_lottery_tickets?: number
  rare_only: boolean
  enabled: boolean
}

export interface FarmExchangeItem {
  id: string
  name: string
  target_type: FarmExchangeTargetType
  cost_coins: number
  reward_amount: number
  weekly_limit: number
  enabled: boolean
  used_this_week?: number
  remaining_this_week?: number
}

export interface FarmOverview {
  enabled: boolean
  eligible: boolean
  unlocked_plots: number
  water_speedup_percent: number
  daily_pest_clears_used: number
  daily_pest_clear_limit: number
  pest_clear_coins: number
  server_time: string
  plots: FarmPlot[]
  crops: FarmCrop[]
  exchange_items: Array<FarmExchangeItem & { used_this_week: number; remaining_this_week: number }>
  wallet: RewardWallet
}

export interface FarmPlantResult {
  plots: FarmPlot[]
  wallet: RewardWallet
  planted_count: number
  cost_coins: number
}

export interface FarmWaterResult {
  plot: FarmPlot
  wallet: RewardWallet
}

export interface FarmHarvestResult {
  harvested_count: number
  coins_gained: number
  tickets_gained: number
  plots: FarmPlot[]
  wallet: RewardWallet
  card_drops?: CardDropResult[]
}

export interface FarmClearPestResult {
  coins_gained: number
  daily_pest_clears_used: number
  daily_pest_clear_limit: number
  plot: FarmPlot
  wallet: RewardWallet
}

export interface FarmExchangeResult {
  item_id: string
  target_type: FarmExchangeTargetType
  reward_amount: number
  bucket_key?: string
  expires_at?: string
  balance_capped: boolean
  wallet: RewardWallet
  used_this_week: number
  remaining_this_week: number
}

export interface MinigameRecord {
  game_key: MinigameKey
  best_score: number
  best_meta: Record<string, unknown>
  play_count: number
  last_played_at: string
}

export interface MinigamesOverview {
  enabled: boolean
  daily_claim_enabled: boolean
  daily_claimed_today: boolean
  daily_reward_coins: number
  daily_reward_water_drops: number
  daily_reward_bonus_credit: number
  thresholds: Record<MinigameKey, number>
  records: MinigameRecord[]
}

export interface MinigameScoreResult {
  game_key: MinigameKey
  best_score: number
  is_new_record: boolean
  play_count: number
}

export interface MinigameClaimResult {
  coins_gained: number
  water_drops_gained: number
  bonus_credit_gained: number
  bucket_key?: string
  expires_at?: string
  wallet: RewardWallet
  daily_claimed_today: boolean
  card_drops?: CardDropResult[]
}

// ==================== Admin Config & Monitoring ====================

export interface RewardLotteryPrizeConfig {
  id: string
  name: string
  type: RewardPrizeType
  item_key?: string
  amount: number
  weight: number
  enabled: boolean
}

export interface RewardSystemConfig {
  enabled: boolean
  checkin_enabled: boolean
  lottery_enabled: boolean
  farm_enabled: boolean
  minigames_enabled: boolean
  timezone: string
  eligibility: {
    min_total_recharged: number
    min_membership_level: number
    match_mode: 'or' | 'and'
  }
  anti_abuse: {
    require_captcha: boolean
    min_challenge_delay_ms: number
    max_checkins_per_ip_daily: number
    max_active_bonus_balance: number
    daily_global_credit_budget: number
  }
  bonus_policy: {
    expire_weeks_after_bucket: number
    ledger_retention_days?: number
  }
  checkin: {
    reward_mode: 'fixed' | 'random_range'
    fixed_credit: number
    min_credit: number
    max_credit: number
    cycle_days: number
    streak_bonus_credit: number
    streak_bonus_lottery_tickets: number
    daily_water_drops: number
    daily_bonus_mode?: CheckinBonusMode | ''
    daily_bonus_items?: CheckinBonusItemConfig[]
    level_multipliers_bps: number[]
    monthly_makeup_protection_by_level: number[]
  }
  lottery: {
    daily_draw_limit: number
    prizes: RewardLotteryPrizeConfig[]
  }
  farm: {
    plots_by_level: number[]
    water_speedup_percent: number
    daily_pest_clear_limit: number
    pest_clear_coins: number
    crops: FarmCrop[]
    exchange_items: Array<Omit<FarmExchangeItem, 'used_this_week' | 'remaining_this_week'>>
  }
  minigames: {
    daily_claim_enabled: boolean
    daily_reward_coins: number
    daily_reward_water_drops: number
    daily_reward_bonus_credit: number
    thresholds: Record<MinigameKey, number>
  }
  cards?: CardConfig
}

// ==================== Card Collection ====================

export type CardRarity = 'common' | 'rare' | 'epic' | 'legendary' | 'mythic'
export type CardPopoutMode = 'none' | 'top' | 'right'
export type CardSource =
  | 'api_usage'
  | 'image_usage'
  | 'farm_harvest'
  | 'checkin'
  | 'lottery'
  | 'minigame'
  | 'pack_all'
  | 'pack_series'
  | 'pack_premium'
  | 'pack_gift'
  | 'admin_grant'

export type CardPackType = 'all' | 'series' | 'premium' | 'gift'

export interface CardCatalogItem {
  card_id: string
  series_key: string
  code: string
  name: string
  rarity: CardRarity
  lore: string
  sources: CardSource[]
  image_key: string
  image_version: number
  popout_mode: CardPopoutMode
  has_popout: boolean
  sort_order: number
  enabled: boolean
}

export interface OwnedCard {
  count: number
  total_obtained: number
  is_holo: boolean
  holo_obtained_at: string | null
  first_obtained_at: string
  first_source: CardSource
  first_source_detail: string
  last_obtained_at: string
}

export interface CardDropResult {
  event_id: number
  card_id: string
  rarity: CardRarity
  series_key: string
  source: CardSource
  is_new: boolean
  is_holo: boolean
  is_new_holo: boolean
  is_duplicate: boolean
  shards_awarded: number
  count_after: number
}

export interface RecentCardDrop {
  event_id: number
  card_id: string
  source: CardSource
  source_detail: string
  is_new: boolean
  is_holo: boolean
  is_new_holo: boolean
  is_duplicate: boolean
  shards_awarded: number
  is_unread: boolean
  created_at: string
}

export interface CardWalletView {
  shards: number
  unopened_packs: number
  salvageable_copies: number
  salvage_value: number
  salvage_by_rarity: Record<CardRarity, { copies: number; shards: number }>
}

export interface CardSeriesProgress {
  series_key: string
  name: string
  sort_order: number
  enabled: boolean
  owned: number
  total: number
  holo_owned: number
  percent: number
}

export interface CardsOverview {
  enabled: boolean
  catalog_revision: number
  card_assets_base_url: string
  server_time: string
  progress: {
    owned: number
    total: number
    percent: number
    holo_owned: number
    holo_percent: number
    by_rarity: Record<CardRarity, { owned: number; total: number }>
  }
  series: CardSeriesProgress[]
  wallet: CardWalletView
  owned: Record<string, OwnedCard>
  recent_drops: RecentCardDrop[]
  unread_count: number
  last_seen_drop_id: number
  showcase_card_ids: string[]
  pricing: {
    packs: {
      all: { enabled: boolean; cost_shards: number }
      series: { enabled: boolean; cost_shards: number }
      premium: { enabled: boolean; cost_shards: number }
    }
    max_open_quantity: number
    holo_upgrade_shards: Record<CardRarity, number>
    salvage_shards: Record<CardRarity, number>
  }
  odds: {
    holo_chance: number
    rarity: Record<CardRarity, number>
    premium_rarity: Partial<Record<CardRarity, number>>
    sources: Array<{ source: CardSource; description: string }>
  }
  catalog?: CardCatalogItem[]
}

export interface CardMarkSeenResponse {
  last_seen_drop_id: number
  unread_count: number
}

export interface CardPackOpenResponse {
  request_id: string
  replayed: boolean
  pack_type: string
  cost_shards: number
  results: CardDropResult[]
  wallet: CardWalletView
}

export interface CardSalvageResponse {
  salvaged_cards: number
  salvaged_copies: number
  shards_gained: number
  by_rarity: Record<CardRarity, { copies: number; shards: number }>
  wallet: CardWalletView
}

export interface CardHoloUpgradeResponse {
  card_id: string
  cost_shards: number
  card: OwnedCard
  wallet: CardWalletView
}

export interface CardShowcaseResponse {
  showcase_card_ids: string[]
}

export interface CardSeriesConfig {
  key: string
  name: string
  code_prefix: string
  sort_order: number
  enabled: boolean
}

export interface CardUsageCurvePoint {
  amount: number
  chance: number
}

export interface CardConfig {
  enabled: boolean
  card_assets_base_url: string
  holo_chance: number
  max_copies_per_card: number
  recent_drops_limit: number
  drop_event_retention: number
  rarity_weights: Record<CardRarity, number>
  salvage_shards: Record<CardRarity, number>
  holo_upgrade_shards: Record<CardRarity, number>
  packs: {
    max_open_quantity: number
    all: { enabled: boolean; cost_shards: number }
    series: { enabled: boolean; cost_shards: number }
    premium: {
      enabled: boolean
      cost_shards: number
      rarity_weights: Partial<Record<CardRarity, number>>
    }
  }
  series: CardSeriesConfig[]
  sources: {
    api_usage: {
      enabled: boolean
      curve: CardUsageCurvePoint[]
      max_chance: number
      image_multiplier: number
      daily_soft_cap: number
      after_cap_multiplier: number
      series_weights: Record<string, number>
    }
    farm_harvest: {
      enabled: boolean
      crop_chances: Record<string, number>
      default_chance: number
      daily_soft_cap: number
      after_cap_multiplier: number
      series_weights: Record<string, number>
    }
    checkin: {
      enabled: boolean
      daily_chance: number
      streak_node_chance: number
      series_weights: Record<string, number>
    }
    lottery: {
      enabled: boolean
      chance: number
      series_weights: Record<string, number>
    }
    minigame: {
      enabled: boolean
      chance: number
      series_weights: Record<string, number>
    }
  }
}

export interface AdminCardCatalogItem extends CardCatalogItem {
  holders: number
}

export interface AdminCardCatalogResponse {
  revision: number
  items: AdminCardCatalogItem[]
}

export interface AdminCardStatsResponse {
  pipeline: {
    instance_id: string
    offered: number
    hits: number
    enqueued: number
    dropped_full: number
    dropped_closed: number
    dropped_breaker: number
    dropped_shutdown: number
    capped: number
    persisted_events: number
    skipped_idempotent: number
    failed_tx: number
    queue_len: number
    queue_cap: number
    breaker_open: boolean
    last_error_at?: string | null
    last_flush_ms: number
  }
  today: {
    drops_by_source: Record<string, number>
    packs_opened: number
    shards_spent: number
    holo_upgrades: number
  }
  collectors: {
    users_with_cards: number
    users_completed: number
    users_holo_completed: number
  }
}

export interface AdminRewardsConfigResponse {
  revision: number
  config: RewardSystemConfig
  updated_at: string
  captcha_status: {
    configured: boolean
    active_provider: string
  }
}

export interface AdminRewardsStats {
  today_date: string
  today_issued_credit: number
  daily_global_credit_budget: number
  active_bonus_pool_total: number
  active_bonus_user_count: number
  expired_last_7d_credit: number
  today_checkin_count: number
  today_lottery_draws: number
  today_farm_exchanges: number
  today_minigame_claims: number
}

export interface AdminBonusBucketItem {
  id: number
  user_id: number
  user_email: string
  username: string
  bucket_key: string
  granted_amount: number
  consumed_amount: number
  expired_amount: number
  revoked_amount: number
  remaining_amount: number
  expires_at: string
  status: 'active' | 'consumed' | 'expired' | 'revoked'
  created_at: string
  updated_at: string
}

export interface AdminBonusBucketsPage {
  items: AdminBonusBucketItem[]
  total: number
  page: number
  page_size: number
}

export interface AdminRewardGrantItem {
  date: string
  source_type: string
  granted_credits: string
}

export interface AdminBonusCostCurrencySummary {
  currency: string
  bonus_usage_credits: string
  bonus_upstream_cost: string
  bonus_upstream_cost_by_source: Record<string, string>
}

export interface AdminBonusCostLedgerResponse {
  global_reward_grants: AdminRewardGrantItem[]
  bonus_cost_summary: AdminBonusCostCurrencySummary[]
  completed_dates: string[]
}
