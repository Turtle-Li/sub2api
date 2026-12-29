package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func RegisterLibraryCommunityUserRoutes(authenticated *gin.RouterGroup, h *handler.LibraryCommunityHandler) {
	if h == nil {
		return
	}
	library := authenticated.Group("/library", func(c *gin.Context) {
		if a, ok := middleware.GetAuthSubjectFromContext(c); !ok || a.UserID <= 0 {
			response.Unauthorized(c, "请先登录")
			c.Abort()
		}
	})
	small := middleware.RequestBodyLimit(128 << 10)
	library.GET("/favorites", h.Favorites)
	library.PUT("/favorites/:itemId", h.UpdateFavorites)
	library.DELETE("/favorites/:itemId", h.UpdateFavorites)
	library.POST("/favorites/import", small, h.UpdateFavorites)
	library.GET("/collections", h.Collections)
	library.POST("/collections", small, h.SaveCollection)
	library.GET("/collections/:id", h.Collection)
	library.PATCH("/collections/:id", small, h.SaveCollection)
	library.DELETE("/collections/:id", h.DeleteCollection)
	library.PUT("/collections/:id/items/:itemId", small, h.ChangeItem)
	library.DELETE("/collections/:id/items/:itemId", h.ChangeItem)
	library.PUT("/collections/:id/items/reorder", small, h.Reorder)
	library.POST("/collections/share/:code/clone", h.Clone)
	skills := library.Group("/community-skills")
	skills.GET("", h.Approved)
	skills.GET("/mine", h.Mine)
	skills.POST("/check-duplicate", small, h.CheckDuplicate)
	// JSON may encode each Markdown byte as a six-byte Unicode escape.
	skills.POST("", middleware.RequestBodyLimit(32<<20), h.SaveSkill)
	skills.GET("/:id", h.Skill)
	skills.PATCH("/:id", middleware.RequestBodyLimit(32<<20), h.SaveSkill)
	skills.DELETE("/:id", h.DeleteSkill)
	skills.POST("/:id/files", middleware.RequestBodyLimit(6<<20), h.Upload)
	skills.DELETE("/:id/files/:fileId", h.DeleteFile)
	skills.GET("/:id/files/:fileId", h.File)
}

func RegisterLibraryCommunityAdminRoutes(admin *gin.RouterGroup, h *handler.LibraryCommunityHandler) {
	if h == nil {
		return
	}
	skills := admin.Group("/library/community-skills")
	skills.GET("", h.AdminList)
	skills.GET("/:id", h.AdminSkill)
	skills.POST("/:id/approve", middleware.RequestBodyLimit(32<<10), h.Approve)
	skills.POST("/:id/reject", middleware.RequestBodyLimit(32<<10), h.Reject)
}
