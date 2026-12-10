package service

import "context"

const VoiceAccountHardLimit = 1000

type AudioAccountVoiceSlot struct {
	AccountID    int64  `json:"account_id"`
	AccountName  string `json:"account_name"`
	Platform     string `json:"platform"`
	Status       string `json:"status"`
	Schedulable  bool   `json:"schedulable"`
	InWalletPool bool   `json:"in_wallet_pool"`
	UsedSlots    int    `json:"used_slots"`
	SoftLimit    int    `json:"soft_limit"`
	HardLimit    int    `json:"hard_limit"`
	StatusLevel  string `json:"status_level"`
}

type AudioVoiceSlotsSummary struct {
	TotalAccounts   int `json:"total_accounts"`
	TotalUsedSlots  int `json:"total_used_slots"`
	TotalHardLimit  int `json:"total_hard_limit"`
	SoftLimit       int `json:"soft_limit"`
	WarningAccounts int `json:"warning_accounts"`
	FullAccounts    int `json:"full_accounts"`
}

type AudioVoiceSlotReader interface {
	AudioVoiceSlots(context.Context, []int64, []int64) ([]AudioAccountVoiceSlot, map[int64]int, error)
}

func SummarizeAudioVoiceSlots(slots []AudioAccountVoiceSlot, softLimit int) AudioVoiceSlotsSummary {
	s := AudioVoiceSlotsSummary{TotalAccounts: len(slots), TotalHardLimit: len(slots) * VoiceAccountHardLimit, SoftLimit: softLimit}
	for i := range slots {
		a := &slots[i]
		a.HardLimit, a.SoftLimit = VoiceAccountHardLimit, softLimit
		s.TotalUsedSlots += a.UsedSlots
		switch {
		case a.UsedSlots >= VoiceAccountHardLimit:
			a.StatusLevel = "full"
			s.FullAccounts++
		case a.UsedSlots >= 950:
			a.StatusLevel = "critical"
			s.WarningAccounts++
		case a.UsedSlots >= softLimit:
			a.StatusLevel = "warning"
			s.WarningAccounts++
		default:
			a.StatusLevel = "normal"
		}
	}
	return s
}
