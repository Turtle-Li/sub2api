package handler

import (
	"errors"
	"io"
	"path"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *MediaPublishHandler) HandleDispatch(c *gin.Context) {
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	data, err := h.Dispatch.Execute(c.Request.Context(), path.Base(c.FullPath()), c.Request.URL.Query(), raw)
	if err != nil {
		var e *service.DispatchError
		if !errors.As(err, &e) {
			e = &service.DispatchError{Status: 500, Reason: "DISPATCH_INTERNAL_ERROR"}
		}
		c.AbortWithStatusJSON(e.Status, gin.H{"code": e.Status, "reason": e.Reason, "message": e.Reason, "details": e.Details})
		return
	}
	response.Success(c, data)
}
