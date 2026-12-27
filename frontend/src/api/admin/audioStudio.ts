import { apiClient } from '../client'

export interface AudioStudioWalletConfig {
  group_id: number
  account_ids: number[]
  voice_enrollment_price: number
  voice_enrollment_currency: 'USD' | 'CNY'
  max_voices_per_user: number
  account_voice_soft_limit: number
  bgm_allowed_models?: string[]
}

export type AudioSlotStatusLevel = 'normal' | 'warning' | 'critical' | 'full'

export interface AudioAccountVoiceSlot {
  account_id: number
  account_name: string
  platform: string
  status: string
  schedulable: boolean
  in_wallet_pool: boolean
  used_slots: number
  soft_limit: number
  hard_limit: number
  status_level: AudioSlotStatusLevel
}

export interface AudioVoiceSlotsSummary {
  total_accounts: number
  total_used_slots: number
  total_hard_limit: number
  soft_limit: number
  warning_accounts: number
  full_accounts: number
}

export interface AudioStudioWalletSnapshot {
  config: AudioStudioWalletConfig
  account_voice_counts: Record<string, number>
  account_slots?: AudioAccountVoiceSlot[]
  summary?: AudioVoiceSlotsSummary
}

export const audioStudioAdminAPI = {
  async getWallet(): Promise<AudioStudioWalletSnapshot> {
    const { data } = await apiClient.get<AudioStudioWalletSnapshot>('/admin/audio-studio/wallet')
    return data
  },
  async updateWallet(
    expected: AudioStudioWalletConfig,
    config: AudioStudioWalletConfig
  ): Promise<AudioStudioWalletSnapshot> {
    const { data } = await apiClient.put<AudioStudioWalletSnapshot>('/admin/audio-studio/wallet', {
      expected,
      config
    })
    return data
  }
}
