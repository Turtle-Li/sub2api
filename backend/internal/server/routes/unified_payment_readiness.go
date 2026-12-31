package routes

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	"github.com/gin-gonic/gin"
)

type unifiedPaymentProbe interface {
	UnifiedPaymentReadiness(context.Context) (bool, unifiedpay.RuntimeStatus)
}

func directUnifiedPaymentProbe(r *http.Request) bool {
	host, port, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return false
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return false
	}
	for name := range r.Header {
		switch strings.ToLower(name) {
		case "x-forwarded-for", "x-forwarded-host", "x-real-ip", "forwarded", "cf-connecting-ip", "true-client-ip":
			return false
		}
	}
	return true
}

func RegisterUnifiedPaymentReadiness(r *gin.Engine, probe unifiedPaymentProbe) {
	r.GET("/internal/unified-payment-readiness", func(c *gin.Context) {
		if !directUnifiedPaymentProbe(c.Request) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		enabled, status := probe.UnifiedPaymentReadiness(ctx)
		c.JSON(http.StatusOK, struct {
			Enabled bool                    `json:"enabled"`
			Ready   bool                    `json:"ready"`
			State   unifiedpay.RuntimeState `json:"state"`
			Reason  string                  `json:"reason,omitempty"`
		}{enabled, enabled && status.State == unifiedpay.RuntimeStateReady, status.State, status.Reason})
	})
}
