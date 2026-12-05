package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func registerTeamUserRoutes(v1 *gin.RouterGroup, h *handler.TeamWorkspaceHandler) {
	if h == nil {
		return
	}
	teams := v1.Group("/teams", h.Guard)
	teams.GET("", h.List(false))
	teams.POST("", h.Create)
	teams.POST("/invitations/preview", h.InviteToken(false))
	teams.POST("/invitations/accept", h.InviteToken(true))
	t := teams.Group("/:team_id")
	t.GET("", h.Get(false))
	t.PATCH("", h.Update)
	t.DELETE("", h.Delete(false))
	t.POST("/transfer-owner", h.TransferOwner)
	t.POST("/archive", h.Status(false))
	t.GET("/groups", h.AvailableGroups)
	t.GET("/members", h.ListMembers)
	t.PATCH("/members/:user_id", h.UpdateMember)
	t.POST("/members/:user_id/freeze", h.MemberStatus("suspended"))
	t.POST("/members/:user_id/unfreeze", h.MemberStatus("active"))
	t.DELETE("/members/:user_id", h.MemberStatus("removed"))
	t.GET("/invitations", h.ListInvites)
	t.POST("/invitations", h.CreateInvite)
	t.DELETE("/invitations/:invitation_id", h.RevokeInvite)
	t.GET("/wallet", h.Wallet(false))
	t.GET("/wallet/ledger", h.WalletLedger(false))
	t.POST("/wallet/transfer-in", h.MutateWallet(false))
	t.POST("/wallet/recharge-orders", h.RechargeOrder)
	t.GET("/wallet/recharge-orders", h.ListRechargeOrders)
	t.GET("/api-keys", h.ListKeys)
	t.POST("/api-keys", h.WriteKey(service.TeamKeyCreate))
	t.GET("/api-keys/:key_id", h.GetKey)
	t.PATCH("/api-keys/:key_id", h.WriteKey(service.TeamKeyUpdate))
	t.POST("/api-keys/:key_id/rotate", h.WriteKey(service.TeamKeyRotate))
	t.DELETE("/api-keys/:key_id", h.WriteKey(service.TeamKeyRevoke))
	t.GET("/projects", h.ListProjects)
	t.POST("/projects", h.Project(true, false))
	t.PATCH("/projects/:project_id", h.Project(false, false))
	t.DELETE("/projects/:project_id", h.Project(false, true))
	t.GET("/audit-logs", h.ListAudit)
	t.GET("/reports/overview", h.Report("overview"))
	t.GET("/reports/breakdown", h.Report("breakdown"))
	t.GET("/reports/trend", h.Report("trend"))
	t.GET("/reports/export", h.Report("export"))
}

func registerTeamAdminRoutes(admin *gin.RouterGroup, h *handler.TeamWorkspaceHandler, stepUp middleware.StepUpAuthMiddleware) {
	if h == nil {
		return
	}
	t := admin.Group("/teams", handler.TeamSiteAdminSession)
	t.GET("", h.List(true))
	t.GET("/:team_id", h.Get(true))
	t.DELETE("/:team_id", gin.HandlerFunc(stepUp), h.Delete(true))
	t.PATCH("/:team_id/status", gin.HandlerFunc(stepUp), h.Status(true))
	t.GET("/:team_id/wallet", h.Wallet(true))
	t.GET("/:team_id/wallet/ledger", h.WalletLedger(true))
	t.POST("/:team_id/wallet/adjust", gin.HandlerFunc(stepUp), h.MutateWallet(true))
	t.PUT("/:team_id/allowed-groups", gin.HandlerFunc(stepUp), h.SetGroups)
}
