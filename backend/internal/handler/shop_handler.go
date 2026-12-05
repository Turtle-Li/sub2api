package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	ShopSmallBodyLimit = 4 << 10
	ShopLargeBodyLimit = 256 << 10
	ShopInputBodyLimit = 800 << 10
)

type ShopHandler struct {
	shop     *service.ShopService
	payment  *service.PaymentService
	totp     *service.TotpService
	users    *service.UserService
	settings *service.SettingService
}

func NewShopHandler(shop *service.ShopService, payment *service.PaymentService, totp *service.TotpService, users *service.UserService, settings *service.SettingService) *ShopHandler {
	return &ShopHandler{shop: shop, payment: payment, totp: totp, users: users, settings: settings}
}

func (h *ShopHandler) ShopModuleState() string { return h.shop.ModuleState() }

func (h *ShopHandler) ExtStepUp(c *gin.Context) {
	if middleware.EnforceStepUp(c, h.totp, h.users, h.settings) {
		c.Next()
	}
}

func decodeShopRequest(c *gin.Context, value any, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		response.BadRequest(c, "请求内容无效或超出大小限制")
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		response.BadRequest(c, "请求内容无效")
		return false
	}
	return true
}

func (h *ShopHandler) CreateOrder(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}
	var in struct {
		ProductID       int64                             `json:"product_id"`
		ProductRevision int                               `json:"product_revision"`
		PaymentType     string                            `json:"payment_type"`
		Concurrency     json.RawMessage                   `json:"concurrency"`
		DurationDays    json.RawMessage                   `json:"duration_days"`
		SKUID           string                            `json:"sku_id"`
		Daypass         *service.ShopDaypassCardSelection `json:"daypass"`
	}
	if !decodeShopRequest(c, &in, ShopSmallBodyLimit) {
		return
	}
	var card service.ShopDaypassCardSelection
	if in.Daypass != nil {
		card = *in.Daypass
		if !card.Valid() {
			response.BadRequest(c, "续费对象无效")
			return
		}
	}
	sku := service.ShopSKUSelection{ID: in.SKUID}
	if len(in.SKUID) > 80 {
		response.BadRequest(c, "SKU 编码无效")
		return
	}
	if len(in.Concurrency) != 0 && (json.Unmarshal(in.Concurrency, &sku.Concurrency) != nil || sku.Concurrency != 2 && sku.Concurrency != 3) {
		response.BadRequest(c, "并发必须是整数2或3")
		return
	}
	if len(in.DurationDays) != 0 && (json.Unmarshal(in.DurationDays, &sku.DurationDays) != nil || sku.DurationDays != 1 && sku.DurationDays != 7) {
		response.BadRequest(c, "有效期必须是整数1或7天")
		return
	}
	if len(c.Request.Header.Values("Idempotency-Key")) != 1 {
		response.BadRequest(c, "请提供唯一 Idempotency-Key")
		return
	}
	out, err := h.payment.CreateShopOrder(c.Request.Context(), in.ProductID, in.ProductRevision, service.CreateOrderRequest{UserID: subject.UserID, ShopSKU: sku, ShopDaypass: card, PaymentType: in.PaymentType, ClientIP: c.ClientIP(), SrcHost: c.Request.Host, SrcURL: c.Request.Referer(), IdempotencyKey: c.GetHeader("Idempotency-Key"), Locale: c.GetHeader("Accept-Language")})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, out)
}
