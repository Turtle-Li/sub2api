package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSchedulingWeightAdminContract(t *testing.T) {
	h := &AccountHandler{}
	for _, tc := range []struct {
		handler gin.HandlerFunc
		body    string
	}{
		{h.Create, `{"name":"a","platform":"openai","type":"apikey","credentials":{},"extra":{"scheduling_weight":-1}}`},
		{h.Update, `{"extra":{"scheduling_weight":1.5}}`},
		{h.BulkUpdate, `{"account_ids":[1,2],"extra":{"scheduling_weight":10001}}`},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: "1"}}
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
		tc.handler(c)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Contains(t, w.Body.String(), "scheduling_weight")
	}
	account := dto.AccountFromServiceShallow(&service.Account{Extra: map[string]any{service.AccountExtraSchedulingWeight: 300}})
	require.Equal(t, 300, account.Extra[service.AccountExtraSchedulingWeight])
	require.Equal(t, 300, dto.AccountListItemFromAccount(account).Extra[service.AccountExtraSchedulingWeight])
}
