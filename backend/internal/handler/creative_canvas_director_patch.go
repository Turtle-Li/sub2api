package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *CreativeCanvasHandler) ApplyDirectorPatch(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	var q service.CanvasDirectorPatchRequest
	if !canvasDecode(c, &q) {
		return
	}
	old, ok := h.loadCanvasDirectorEdit(c, u, q.Revision)
	if !ok {
		return
	}
	compiled, err := q.Compile(old.Document)
	if err != nil {
		canvasErr(c, err)
		return
	}
	if b, ok := h.saveCanvasDirectorEdit(c, u, old, compiled.Document, compiled.Lineage); ok {
		response.Success(c, gin.H{"canvas": b, "applied": compiled.Applied})
	}
}
