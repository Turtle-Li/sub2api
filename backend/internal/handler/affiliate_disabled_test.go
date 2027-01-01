package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAffiliateTransferDisabled(t *testing.T) {
	r := gin.New()
	r.POST("/api/v1/user/aff/transfer", (&UserHandler{}).TransferAffiliateQuota)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/user/aff/transfer", nil))
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "AFFILIATE_TRANSFER_DISABLED")
}
