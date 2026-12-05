package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *TeamWorkspaceHandler) ListKeys(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	after, limit, ok := teamPagination(c, "after")
	if !ok {
		return
	}
	keys, err := h.repo.Keys(c.Request.Context(), team, actor, after, limit)
	teamListResult(c, keys, err)
}

func (h *TeamWorkspaceHandler) GetKey(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	id, ok := teamParam(c, "key_id")
	if !ok {
		return
	}
	key, err := h.repo.Key(c.Request.Context(), team, actor, id)
	teamResult(c, key, err, false)
}

func (h *TeamWorkspaceHandler) WriteKey(action service.TeamKeyAction) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		var id int64
		var input service.TeamKeyInput
		create := action == service.TeamKeyCreate
		if !create {
			id, ok = teamParam(c, "key_id")
			if !ok {
				return
			}
		}
		if create || action == service.TeamKeyUpdate {
			input, ok = teamBody[service.TeamKeyInput](c)
			if !ok {
				return
			}
		} else if c.Request.ContentLength != 0 {
			if _, ok = teamBody[struct{}](c); !ok {
				return
			}
		}
		out, err := h.repo.WriteKey(c.Request.Context(), team, actor, id, action, input)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		teamResult(c, out, nil, create)
	}
}
