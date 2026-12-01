package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpsHandler) ResolveWorkBuddyVideoReview(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	role, _ := middleware.GetUserRoleFromContext(c)
	if !ok || subject.UserID <= 0 || role != service.RoleAdmin || c.GetString("auth_method") != service.AuditAuthMethodJWT {
		response.Error(c, http.StatusForbidden, "An interactive administrator session is required")
		return
	}
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	var evidence service.WorkBuddyVideoReviewEvidence
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&evidence); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		response.ErrorFrom(c, service.ErrWorkBuddyVideoReviewInvalid)
		return
	}
	result, err := h.opsService.ResolveWorkBuddyVideoReview(c.Request.Context(), service.WorkBuddyVideoReviewCommand{
		JobID: c.Param("id"), AdminID: subject.UserID, WorkBuddyVideoReviewEvidence: evidence,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, result)
}
