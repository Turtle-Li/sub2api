package service

import "strings"

type batchImageProviderTrait struct {
	Platform                      string
	HasUpstreamBatchDiscount      bool
	UserBatchDiscountByDefault    bool
	OpenAIWalletPricing           bool
	UpscaleCapable                bool
	RequiresStrictOfficialAccount bool
}

func batchImageProviderTraits(provider string) batchImageProviderTrait {
	switch strings.TrimSpace(provider) {
	case BatchImageProviderGeminiAPI, BatchImageProviderVertex:
		return batchImageProviderTrait{Platform: PlatformGemini, HasUpstreamBatchDiscount: true, UserBatchDiscountByDefault: true, UpscaleCapable: true, RequiresStrictOfficialAccount: strings.TrimSpace(provider) == BatchImageProviderGeminiAPI}
	case BatchImageProviderOpenAIBatch:
		return batchImageProviderTrait{Platform: PlatformOpenAI, OpenAIWalletPricing: true, UpscaleCapable: true, HasUpstreamBatchDiscount: true, RequiresStrictOfficialAccount: true}
	case BatchImageProviderOpenAI:
		return batchImageProviderTrait{Platform: PlatformOpenAI, OpenAIWalletPricing: true, UpscaleCapable: true}
	case BatchImageProviderMuse, BatchImageProviderWorkBuddy, BatchImageProviderWan, BatchImageProviderSeedream:
		return batchImageProviderTrait{Platform: PlatformOpenAI, OpenAIWalletPricing: true}
	}
	return batchImageProviderTrait{}
}
