package service

import (
	"context"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	ShopSessionTopup    = "session_topup"
	ShopAccountDelivery = "account_delivery"

	ShopDaypassNewCard   = "new"
	ShopDaypassRenewCard = "renew"
)

// ShopProduct holds the narrow public checkout snapshot returned by sub2-ext
// when creating or replaying a manual_shop payment order in Core.
type ShopProduct struct {
	ID              int64   `json:"id"`
	Revision        int     `json:"revision"`
	Name            string  `json:"name"`
	Summary         string  `json:"summary"`
	Price           float64 `json:"price"`
	Currency        string  `json:"currency"`
	DurationValue   int     `json:"duration_value"`
	DurationUnit    string  `json:"duration_unit"`
	FulfillmentMode string  `json:"fulfillment_mode"`
	Enabled         bool    `json:"enabled"`
	Concurrency     int     `json:"concurrency,omitempty"`
}

// ShopSKUSelection captures buyer-selected SKU options forwarded to sub2-ext.
type ShopSKUSelection struct {
	ID           string
	Concurrency  int
	DurationDays int
}

// ShopDaypassCardSelection captures the Daypass new/renew target forwarded to sub2-ext.
type ShopDaypassCardSelection struct {
	Action string `json:"action"`
	CardID int64  `json:"card_id,omitempty"`
}

func (s ShopDaypassCardSelection) Valid() bool {
	return s.Action == ShopDaypassNewCard && s.CardID == 0 || s.Action == ShopDaypassRenewCard && s.CardID > 0
}

type ShopService struct {
	client   *dbent.Client
	settings *SettingService
	email    ShopEmailSender
	feishu   FeishuPaymentTextSender
	extCfg   config.ExtBridgeConfig
	ext      *shopExtClient
}

type ShopEmailSender interface {
	SendEmail(context.Context, string, string, string) error
}

func NewShopService(client *dbent.Client, cfg *config.Config, settings *SettingService, email *EmailService) *ShopService {
	var mail ShopEmailSender
	if email != nil {
		mail = email
	}
	return NewShopServiceWithNotificationSenders(client, cfg, settings, mail, NewFeishuPaymentTextSender())
}

// NewShopServiceWithNotificationSenders accepts transport implementations for
// isolated Core instances while keeping order ownership and idempotency local.
func NewShopServiceWithNotificationSenders(client *dbent.Client, cfg *config.Config, settings *SettingService, email ShopEmailSender, feishu FeishuPaymentTextSender) *ShopService {
	s := &ShopService{client: client, settings: settings, email: email, feishu: feishu}
	if cfg != nil {
		s.extCfg = cfg.ExtBridge
		if s.ModuleState() == "ext" {
			s.ext = newShopExtClient(s.extCfg)
		}
	}
	return s
}

func (s *ShopService) ModuleState() string {
	if s == nil {
		return "core"
	}
	return s.extCfg.ModuleState("shop")
}

func shopConflict() error {
	return infraerrors.Conflict("SHOP_REVISION_CHANGED", "内容已更新，请刷新后重试")
}
