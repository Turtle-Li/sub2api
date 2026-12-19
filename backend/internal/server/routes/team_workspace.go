package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func registerTeamUserRoutes(v1 *gin.RouterGroup, h *handler.TeamWorkspaceHandler, gw *handler.OpenAIGatewayHandler, stepUp middleware.StepUpAuthMiddleware) {
	if h == nil {
		return
	}
	// Unified pending-approval reminders feed (team voice approvals, admin invoice requests, etc.).
	// Registered outside h.Guard so non-team reminders remain available even if team workspace is disabled.
	v1.GET("/reminders/summary", h.PendingRemindersSummary)

	teams := v1.Group("/teams", h.Guard)
	teams.GET("", h.List(false))
	teams.POST("", h.Create)
	v1.POST("/teams/redeem/preview", handler.TeamRedeemNoStore, h.Guard, h.TeamRedeemGuard, h.TeamRedeemPreview)
	v1.POST("/teams/redeem/create-team", handler.TeamRedeemNoStore, h.Guard, h.TeamRedeemGuard, h.TeamRedeemCreateTeam)
	teams.POST("/invitations/preview", h.InviteToken(false))
	teams.POST("/invitations/accept", h.InviteToken(true))
	t := teams.Group("/:team_id")
	t.GET("", h.Get(false))
	t.PATCH("", h.Update)
	t.DELETE("", h.Delete(false))
	t.POST("/transfer-owner", h.TransferOwner)
	t.POST("/archive", h.Status(false))
	t.GET("/subscription", h.TeamSubscriptionView(false))
	t.GET("/subscription/ledger", h.TeamSubscriptionLedger)
	v1.POST("/teams/:team_id/subscription/redeem", handler.TeamRedeemNoStore, h.Guard, h.TeamRedeemGuard, h.TeamRedeemExisting)
	t.PATCH("/subscription/policy", handler.TeamSubscriptionInteractiveSession, h.TeamSubscriptionPolicy(stepUp))
	t.POST("/subscription/seats/:seat_id/assign", handler.TeamSubscriptionInteractiveSession, h.TeamSubscriptionAssignSeat)
	t.GET("/groups", h.AvailableGroups)
	t.GET("/members", h.ListMembers)
	t.GET("/my-preferences", h.GetMyPreferences)
	t.PATCH("/my-preferences", h.UpdateMyPreferences)
	t.GET("/voices", h.GetTeamVoices)
	t.POST("/voice-quota-requests", h.CreateTeamVoiceQuotaRequest)
	t.POST("/voice-quota-requests/:request_id/review", h.ReviewTeamVoiceQuotaRequest)
	t.POST("/voice-quota-requests/:request_id/revoke", h.RevokeTeamVoiceQuotaRequest)
	t.DELETE("/voices/:voice_id", h.DeleteTeamVoice(gw))
	t.POST("/voices/:voice_id/retry-upstream-delete", h.RetryTeamVoiceUpstreamDelete(gw))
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
	codes := admin.Group("/team-redeem-codes", handler.TeamSiteAdminSession)
	codes.GET("", h.TeamRedeemCodeList)
	codes.POST("", handler.TeamRedeemNoStore, gin.HandlerFunc(stepUp), h.TeamRedeemCodeCreate)
	codes.PATCH(":id", gin.HandlerFunc(stepUp), h.TeamRedeemCodePatch)
	codes.DELETE(":id", gin.HandlerFunc(stepUp), h.TeamRedeemCodeDelete)
	t := admin.Group("/teams", handler.TeamSiteAdminSession)
	t.GET("/:team_id/subscription", h.TeamSubscriptionView(true))
	t.POST("/:team_id/subscription/grant", gin.HandlerFunc(stepUp), h.TeamSubscriptionAdminGrant)
	t.POST("/:team_id/subscription/cycles/:cycle_id/revoke", gin.HandlerFunc(stepUp), h.TeamSubscriptionAdminRevoke)
	t.GET("", h.List(true))
	t.GET("/:team_id", h.Get(true))
	t.DELETE("/:team_id", gin.HandlerFunc(stepUp), h.Delete(true))
	t.PATCH("/:team_id/status", gin.HandlerFunc(stepUp), h.Status(true))
	t.PATCH("/:team_id/billing-mode", gin.HandlerFunc(stepUp), h.SetBillingMode)
	t.PATCH("/:team_id/quotas", gin.HandlerFunc(stepUp), h.AdminUpdateQuotas)
	t.GET("/:team_id/wallet", h.Wallet(true))
	t.GET("/:team_id/wallet/ledger", h.WalletLedger(true))
	t.POST("/:team_id/wallet/adjust", gin.HandlerFunc(stepUp), h.MutateWallet(true))
	t.PUT("/:team_id/allowed-groups", gin.HandlerFunc(stepUp), h.SetGroups)
}
