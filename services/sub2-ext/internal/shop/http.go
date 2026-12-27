package shop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"github.com/gin-gonic/gin"
)

const ProxyScope = "shop:proxy"
const WebhookScope = "shop:operate"
const maxInputBody = 800 << 10
const maxProductBody = 256 << 10
const maxSmallBody = 4 << 10

func respond(c *gin.Context, data any, err error, internal bool) {
	if err == nil {
		if internal {
			c.JSON(http.StatusOK, data)
		} else {
			c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
		}
		return
	}
	var e *infraerrors.Error
	if !errors.As(err, &e) {
		e = &infraerrors.Error{Status: 500, Code: "INTERNAL_ERROR", Message: "服务器内部错误"}
	}
	if internal {
		c.JSON(e.Status, gin.H{"error": gin.H{"code": e.Code, "message": e.Message}})
		return
	}
	payload := gin.H{"code": e.Status, "message": e.Message}
	if e.Code != "" {
		payload["reason"] = e.Code
	}
	c.JSON(e.Status, payload)
}
func decodeRequest[T any](c *gin.Context, limit int64, internal bool) (T, error) {
	var out T
	body := http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	defer body.Close()
	d := json.NewDecoder(body)
	d.DisallowUnknownFields()
	var value *T
	if err := d.Decode(&value); err != nil || value == nil {
		var large *http.MaxBytesError
		if internal && errors.As(err, &large) {
			return out, &infraerrors.Error{Status: 413, Code: "PAYLOAD_TOO_LARGE", Message: "请求内容超出大小限制"}
		}
		if internal {
			return out, invalidRequest()
		}
		return out, infraerrors.BadRequest("", "请求内容无效或超出大小限制")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		if internal {
			return out, invalidRequest()
		}
		return out, infraerrors.BadRequest("", "请求内容无效")
	}
	return *value, nil
}
func orderParam(c *gin.Context, internal bool) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err == nil && id > 0 {
		return id, nil
	}
	if internal {
		return 0, invalidRequest()
	}
	return 0, infraerrors.BadRequest("", "无效的编号")
}

type requestContext struct {
	*gin.Context
	ctx   context.Context
	actor assertion.ExtAssertion
	id    int64
}
type shopRoute func(requestContext) (any, error)

func route(admin, internal, withID bool, f shopRoute) gin.HandlerFunc {
	return func(c *gin.Context) {
		a, _ := assertion.Get(c)
		if !internal {
			if !a.Authed || a.UserID <= 0 {
				respond(c, nil, &infraerrors.Error{Status: 401, Code: "AUTH_REQUIRED", Message: "请先登录"}, false)
				return
			}
			if admin && (a.Role != "admin" || a.RestrictedAdmin) {
				respond(c, nil, infraerrors.Forbidden("FULL_ADMIN_REQUIRED", "需要管理员权限"), false)
				return
			}
		}
		var id int64
		if withID {
			var err error
			id, err = orderParam(c, internal)
			if err != nil {
				respond(c, nil, err, internal)
				return
			}
		}
		out, err := f(requestContext{c, c.Request.Context(), a, id})
		respond(c, out, err, internal)
	}
}
func apiBody[T any](s *ShopService, admin, hasID, mutates bool, limit int64, f func(requestContext, T) (any, error)) gin.HandlerFunc {
	return route(admin, false, hasID, func(r requestContext) (any, error) {
		var in T
		var err error
		if mutates && s.paused {
			r.Header("Retry-After", "30")
			return nil, infraerrors.ServiceUnavailable("MAINTENANCE_WINDOW", "服务正在维护切换中，请稍后重试")
		}
		if in, err = decodeRequest[T](r.Context, limit, false); err != nil {
			return nil, err
		}
		return f(r, in)
	})
}
func internalBody[T any](s *ShopService, mutates bool, limit int64, f func(requestContext, T) (any, error)) gin.HandlerFunc {
	return route(false, true, false, func(r requestContext) (any, error) {
		if mutates && s.paused {
			r.Header("Retry-After", "30")
			return nil, infraerrors.ServiceUnavailable("MAINTENANCE_WINDOW", "服务正在维护切换中，请稍后重试")
		}
		in, err := decodeRequest[T](r.Context, limit, true)
		if err != nil {
			return nil, err
		}
		return f(r, in)
	})
}
func (s *ShopService) Register(r *gin.Engine, verify hmacauth.Verifier) {
	if !s.cfg.Enabled {
		return
	}
	signed := verify.Authenticate(hmacauth.Policy{Service: config.BridgeService, Scope: ProxyScope, RequireAssertion: true, PublicError: true})
	user := r.Group("/api/v1/shop", signed)
	admin := r.Group("/api/v1/admin/shop", signed)
	user.GET("/products", route(false, false, false, func(r requestContext) (any, error) { return s.ProductsForUser(r.ctx, r.actor.UserID, false) }))
	user.GET("/products/:id", route(false, false, true, func(r requestContext) (any, error) { return s.ProductForUser(r.ctx, r.id, r.actor.UserID, false) }))
	user.GET("/products/:id/daypass-cards", route(false, false, true, func(r requestContext) (any, error) { return s.BuyerDaypassCards(r.ctx, r.actor.UserID, r.id) }))
	user.GET("/orders/:id", route(false, false, true, func(r requestContext) (any, error) { return s.Order(r.ctx, r.id, r.actor.UserID, false) }))
	type input struct {
		Content  string `json:"content"`
		Revision int    `json:"revision"`
	}
	user.POST("/orders/:id/input", apiBody(s, false, true, true, maxInputBody, func(r requestContext, in input) (any, error) {
		return s.SubmitInput(r.ctx, r.id, r.actor.UserID, in.Revision, in.Content)
	}))
	user.POST("/orders/:id/input/check", apiBody(s, false, true, false, maxInputBody, func(r requestContext, in input) (any, error) {
		return s.CheckInput(r.ctx, r.id, r.actor.UserID, in.Revision, in.Content)
	}))
	admin.GET("/products", route(true, false, false, func(r requestContext) (any, error) { return s.Products(r.ctx, true) }))
	admin.GET("/action-integrations", route(true, false, false, func(r requestContext) (any, error) { return s.ActionIntegrations(), nil }))
	save := func(r requestContext, in ShopProduct) (any, error) { return s.SaveProduct(r.ctx, r.id, in) }
	admin.POST("/products", apiBody(s, true, false, true, maxProductBody, save))
	admin.PUT("/products/:id", apiBody(s, true, true, true, maxProductBody, save))
	admin.GET("/orders", route(true, false, false, func(r requestContext) (any, error) {
		p, _ := strconv.Atoi(r.DefaultQuery("page", "1"))
		z, _ := strconv.Atoi(r.DefaultQuery("page_size", "20"))
		return s.Orders(r.ctx, p, z, r.Query("status"))
	}))
	admin.GET("/orders/:id", route(true, false, true, func(r requestContext) (any, error) { return s.Order(r.ctx, r.id, r.actor.UserID, true) }))
	type reveal struct {
		Revision int `json:"revision"`
	}
	admin.POST("/orders/:id/input/reveal", apiBody(s, true, true, true, maxSmallBody, func(r requestContext, in reveal) (any, error) {
		content, revision, err := s.RevealInput(r.ctx, r.id, r.actor.UserID, in.Revision)
		return gin.H{"content": content, "input_revision": revision}, err
	}))
	admin.POST("/orders/:id/action", apiBody(s, true, true, true, maxProductBody, func(r requestContext, in ShopActionInput) (any, error) {
		return s.Action(r.ctx, r.id, r.actor.UserID, in)
	}))
	admin.POST("/orders/:id/automation", apiBody(s, true, true, true, maxSmallBody, func(r requestContext, in ShopAutomationInput) (any, error) {
		return s.ManageAutomation(r.ctx, r.id, r.actor.UserID, in)
	}))
	type retry struct {
		Channel string `json:"channel"`
	}
	admin.POST("/orders/:id/notifications/retry", apiBody(s, true, true, true, maxSmallBody, func(r requestContext, in retry) (any, error) { return s.RetryNotification(r.ctx, r.id, in.Channel) }))
	webhook := r.Group("/ext-internal/v1/shop", verify.Authenticate(hmacauth.Policy{Service: config.WebhookService, Scope: WebhookScope, ForbidActor: true, ErrorMessage: true}))
	webhook.POST("/checkout/prepare", internalBody(s, true, maxSmallBody, func(r requestContext, in PrepareRequest) (any, error) { return s.Prepare(r.ctx, in) }))
	webhook.POST("/checkout/bind", internalBody(s, true, maxSmallBody, func(r requestContext, in BindRequest) (any, error) { return s.Bind(r.ctx, in) }))
	type notify struct {
		ID int64 `json:"order_id"`
	}
	webhook.POST("/orders/notify", func(c *gin.Context) {
		in, err := decodeRequest[notify](c, maxSmallBody, true)
		if err == nil && in.ID <= 0 {
			err = invalidRequest()
		}
		if err != nil {
			respond(c, nil, err, true)
			return
		}
		s.Notify(in.ID)
		c.JSON(http.StatusAccepted, gin.H{"accepted": true})
	})
	type availability struct {
		IDs []int64 `json:"order_ids"`
	}
	webhook.POST("/orders/fulfillment-availability", internalBody(s, false, 32<<10, func(r requestContext, in availability) (any, error) {
		if in.IDs == nil || len(in.IDs) > 1000 {
			return nil, invalidRequest()
		}
		out, err := s.FulfillmentAvailability(r.ctx, in.IDs)
		return gin.H{"available": out}, err
	}))
	webhook.GET("/orders/:id/refund-review", route(false, true, true, func(r requestContext) (any, error) {
		review, err := s.RefundReview(r.ctx, r.id)
		return gin.H{"revoke_required": review}, err
	}))
}
func (s *ShopService) FulfillmentAvailability(ctx context.Context, ids []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, invalidRequest()
		}
		out[id] = false
	}
	rows, err := s.db.Query(ctx, `SELECT `+fulfillmentColumns+` FROM shop_fulfillments f WHERE f.order_id=ANY($1) AND f.status IN ('QUEUED','PROCESSING') AND (f.input_ciphertext<>'' OR f.product_snapshot->>'fulfillment_mode'='account_delivery')`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f fulfillment
		if err = rows.Scan(f.scanArgs()...); err != nil {
			return nil, err
		}
		if p, err := shopSnapshot(&f); err == nil && !shopAutomaticFulfillment(p) {
			out[f.OrderID] = true
		}
	}
	return out, rows.Err()
}
