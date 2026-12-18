package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ccRetryAdmin struct {
	service.AdminService
	calls int
}

func (a *ccRetryAdmin) RequeueCCArchive(_ context.Context, uid int64, id string) error {
	a.calls++
	if uid != 42 || id != "01234567-1234-4234-abcd-123456789012" || a.calls > 1 {
		return service.ErrFrozenHoldConflict
	}
	return nil
}
func TestCCVideoRetryArchiveHandler(t *testing.T) {
	svc := &ccRetryAdmin{}
	h := &UserHandler{adminService: svc}
	r := gin.New()
	r.POST("/api/v1/admin/users/:id/frozen-holds/retry-archive", h.RetryCCArchive)
	for _, want := range []int{202, 409} {
		req := httptest.NewRequest("POST", "/api/v1/admin/users/42/frozen-holds/retry-archive", strings.NewReader(`{"source":"cc_video","record_id":"01234567-1234-4234-abcd-123456789012"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
	}
}
