package handler

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func extShopSyncQuery(raw string) (service.ExtShopSyncQuery, bool) {
	q := service.ExtShopSyncQuery{Limit: 100}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, false
	}
	for name, v := range values {
		if len(v) != 1 || v[0] == "" {
			return q, false
		}
		switch name {
		case "updated_after":
			var t time.Time
			t, err = time.Parse(time.RFC3339Nano, v[0])
			if t.IsZero() {
				return q, false
			}
			q.UpdatedAfter = &t
		case "limit":
			q.Limit, err = strconv.Atoi(v[0])
		case "after_id":
			q.AfterID, err = strconv.ParseInt(v[0], 10, 64)
		default:
			return q, false
		}
		if err != nil {
			return q, false
		}
	}
	return q, q.AfterID >= 0 && q.Limit >= 1 && q.Limit <= 200
}

func (h *ShopHandler) InternalSyncOrders(c *gin.Context) {
	q, ok := extShopSyncQuery(c.Request.URL.RawQuery)
	if !ok {
		middleware.AbortInternalOperationError(c, 400, "INVALID_REQUEST", "Invalid shop sync query")
		return
	}
	out, err := h.shop.SyncExtShopOrders(c.Request.Context(), q)
	internalOperationResponse(c, out, err)
}

func internalShopOrderID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		middleware.AbortInternalOperationError(c, http.StatusBadRequest, "INVALID_REQUEST", "Expected a positive order ID")
		return 0, false
	}
	return id, true
}

func (h *ShopHandler) InternalOrderState(c *gin.Context) {
	id, ok := internalShopOrderID(c)
	if !ok {
		return
	}
	out, err := h.shop.ExtShopOrderState(c.Request.Context(), id)
	internalOperationResponse(c, out, err)
}

func internalShopWrite[T, R any](c *gin.Context, max int64, apply func(context.Context, string, T) (R, error)) {
	caller, ok := middleware.GetInternalCaller(c)
	if !ok {
		middleware.AbortInternalOperationError(c, http.StatusUnauthorized, "INTERNAL_AUTH_FAILED", "Internal authentication failed")
		return
	}
	var input T
	if !bindInternalOperationJSON(c, &input, max, "Request exceeds the shop operation body limit", true) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	out, err := apply(ctx, caller.Service, input)
	internalOperationResponse(c, out, err)
}

func (h *ShopHandler) InternalCompleteOrder(c *gin.Context) {
	id, ok := internalShopOrderID(c)
	if !ok {
		return
	}
	internalShopWrite(c, 64<<10, func(ctx context.Context, caller string, req service.ExtShopCompleteRequest) (service.ExtShopCompleteReceipt, error) {
		return h.shop.CompleteExtShopOrder(ctx, caller, id, req)
	})
}

func (h *ShopHandler) InternalAuditOrder(c *gin.Context) {
	id, ok := internalShopOrderID(c)
	if !ok {
		return
	}
	internalShopWrite(c, 64<<10, func(ctx context.Context, caller string, req service.ExtShopAuditRequest) (service.ExtShopAuditReceipt, error) {
		return h.shop.AuditExtShopOrder(ctx, caller, id, req)
	})
}

func (h *ShopHandler) InternalEmail(c *gin.Context) {
	internalShopWrite(c, (1<<20)-1, h.shop.SendExtShopEmail)
}

func (h *ShopHandler) InternalFeishu(c *gin.Context) {
	internalShopWrite(c, 32<<10, h.shop.SendExtShopFeishu)
}
