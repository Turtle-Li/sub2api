package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Unimplemented repo methods deliberately panic: a full settings read is not part of this contract.
type entryRepo struct {
	service.SettingRepository
	values        map[string]string
	writes, reads int
	fail          bool
}

func (r *entryRepo) SetMultiple(_ context.Context, pairs map[string]string) error {
	r.writes++
	if r.fail {
		return errors.New("write failed")
	}
	for k, v := range pairs {
		r.values[k] = v
	}
	return nil
}
func (r *entryRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	r.reads++
	out := map[string]string{}
	for _, k := range keys {
		out[k] = r.values[k]
	}
	return out, nil
}

func TestPurchaseEntriesReadWriteBoundary(t *testing.T) {
	r := &entryRepo{values: map[string]string{"payment_enabled": "false"}}
	for i := range 10000 {
		r.values[fmt.Sprintf("notice_%d", i)] = "history"
	}
	h := &SettingHandler{paymentConfigService: service.NewPaymentConfigService(nil, r, nil), settingService: service.NewSettingService(r, nil)}
	var invalidations int
	h.settingService.SetOnPublicDisplayChange(func() { invalidations++ })
	h.settingService.SetOnUpdateCallback(func() { t.Fatal("unrelated settings invalidation") })
	call := func(method, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/purchase-entries", strings.NewReader(body))
		if method == "GET" {
			h.GetPurchaseEntries(c)
		} else {
			h.UpdatePurchaseEntries(c)
		}
		return w
	}
	read := call("GET", "")
	require.Equal(t, 200, read.Code)
	require.Contains(t, read.Body.String(), `"shop_entry_enabled":true`)
	for _, body := range []string{`{}`, `null`, `{"step_up_enabled":false}`, `{"shop_entry_enabled":null}`, `{"payment_entry_enabled":"false"}`, `{"shop_entry_enabled":true} {}`} {
		require.Equal(t, 400, call("PATCH", body).Code, body)
	}
	require.Zero(t, r.writes)
	w := call("PATCH", `{"shop_entry_enabled":false,"payment_entry_enabled":false}`)
	require.Equal(t, 200, w.Code)
	require.Equal(t, 1, r.writes)
	require.Equal(t, 1, r.reads)
	w = call("PATCH", `{"payment_entry_enabled":true}`)
	require.Equal(t, 200, w.Code)
	require.NotContains(t, w.Body.String(), "shop_entry_enabled")
	require.Equal(t, "false", r.values["shop_entry_enabled"])
	require.Equal(t, "false", r.values["payment_enabled"])
	r.fail = true
	require.Equal(t, 500, call("PATCH", `{"shop_entry_enabled":true}`).Code)
	require.Equal(t, 2, invalidations)
	require.Equal(t, 1, r.reads)
}
