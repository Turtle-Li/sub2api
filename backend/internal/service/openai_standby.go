package service

import "slices"

func (s *OpenAIGatewayService) openAIStandbyEnabled() bool {
	return s != nil && s.cfg != nil && s.cfg.Gateway.OpenAIStandby.Enabled
}

func (s *OpenAIGatewayService) openAIStandbyAllowsID(id int64) bool {
	return !s.openAIStandbyEnabled() || slices.Contains(s.cfg.Gateway.OpenAIStandby.AccountIDs, id)
}

func (s *OpenAIGatewayService) openAIStandbyAllows(a *Account) bool {
	return !s.openAIStandbyEnabled() || (a != nil && s.openAIStandbyAllowsID(a.ID) && a.IsOpenAIApiKey() && !a.IsPaidFallback())
}
