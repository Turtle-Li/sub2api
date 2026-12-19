package handler

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func buildCLIMeBillingContext(
	ctx context.Context,
	teamStore service.CLITeamBillingStore,
	user *service.User,
	team *service.ActiveCLITeamProfile,
) gin.H {
	if team == nil || team.TeamID <= 0 {
		note := "当前使用个人钱包计费；对话与生图支持赠金，视频、配音、声纹、配乐与 AI 导演仅支持永久余额。"
		if user != nil && user.Balance <= 1e-8 {
			if user.BonusBalance > 1e-8 {
				note = "当前使用个人钱包计费，个人可用永久余额为 0（仅有赠金）；对话与生图可使用赠金，视频、配音、声纹、配乐与 AI 导演需充值永久余额。"
			} else {
				note = "当前使用个人钱包计费，个人可用永久余额为 0；付费创作前请先充值，或联系团队管理员加入团队。"
			}
		}
		return gin.H{
			"payer":                     "personal",
			"personal_balance_required": true,
			"note":                      note,
		}
	}

	status := service.PeekCLITeamWalletStatus(ctx, teamStore, team)
	teamLabel := "所属团队"
	if name := strings.TrimSpace(team.TeamName); name != "" {
		teamLabel = "团队「" + name + "」"
	}
	isManager := team.IsTeamManager()

	payer := "team"
	personalRequired := false
	var note string

	switch status.TeamWalletStatus {
	case service.CLITeamWalletStatusNotEligible:
		if team.PersonalFallback {
			payer = "personal"
			personalRequired = true
			note = fmt.Sprintf("当前归属%s，但团队为席位订阅模式且未开启钱包超额扣费；已开启个人余额自动回退，CLI 创作任务将使用您的个人钱包扣费。", teamLabel)
		} else if isManager {
			note = fmt.Sprintf("当前归属%s，团队为席位订阅模式且未开启钱包超额扣费，暂不支持由团队公账支付 CLI 创作费用。请前往「团队工作区」开启超额钱包策略，或开启个人余额自动回退。", teamLabel)
		} else {
			note = fmt.Sprintf("当前归属%s，团队为席位订阅模式且未开启钱包超额扣费，暂不支持由团队公账支付 CLI 创作费用。请联系团队管理员开启超额钱包策略，或在「团队工作区」开启个人余额自动回退。", teamLabel)
		}
	case service.CLITeamWalletStatusEmpty:
		if team.PersonalFallback {
			payer = "personal"
			personalRequired = true
			note = fmt.Sprintf("当前归属%s，团队公账当前无可用余额；已开启个人余额自动回退，CLI 创作任务将自动使用您的个人钱包余额。", teamLabel)
		} else if isManager {
			note = fmt.Sprintf("当前归属%s，团队公账当前无可用余额且未开启个人余额自动回退。请前往「团队工作区」为团队充值，或开启个人余额自动回退。", teamLabel)
		} else {
			note = fmt.Sprintf("当前归属%s，团队公账当前无可用余额且未开启个人余额自动回退。请联系团队管理员充值，或在「团队工作区」开启个人余额自动回退。", teamLabel)
		}
	case service.CLITeamWalletStatusAvailable:
		if status.MemberBudget != nil && status.MemberBudget.Exhausted {
			if team.PersonalFallback {
				payer = "personal"
				personalRequired = true
				note = fmt.Sprintf("当前归属%s，您的团队个人预算已用尽；已开启个人余额自动回退，CLI 创作任务将自动使用您的个人钱包余额。", teamLabel)
			} else if isManager {
				note = fmt.Sprintf("当前归属%s，您的成员个人日/月预算已达上限。请前往「团队工作区」调高成员预算，或开启个人余额自动回退。", teamLabel)
			} else {
				note = fmt.Sprintf("当前归属%s，您的成员个人日/月预算已达上限。请联系团队管理员调高预算，或在「团队工作区」开启个人余额自动回退。", teamLabel)
			}
		} else {
			note = fmt.Sprintf("当前已归属%s，CLI 创作任务优先使用团队公账支付，个人余额为 0 属正常现象；团队公账当前有可用余额，单笔任务是否足够支付请以 quote 报价结果为准。", teamLabel)
		}
	default:
		note = fmt.Sprintf("当前已归属%s，CLI 创作任务优先使用团队公账支付，个人余额为 0 属正常现象；单笔任务是否足够支付请以 quote 报价结果为准。", teamLabel)
	}

	ctxPayload := gin.H{
		"payer":                     payer,
		"personal_balance_required": personalRequired,
		"team_wallet_eligible":      status.TeamWalletEligible,
		"team_wallet_status":        status.TeamWalletStatus,
		"personal_fallback":         team.PersonalFallback,
		"note":                      note,
	}
	if status.MemberBudget != nil {
		ctxPayload["member_budget"] = status.MemberBudget
	}
	return ctxPayload
}

func evaluateCLIQuoteFunding(
	ctx context.Context,
	store service.CLIPaidStore,
	userID int64,
	amount float64,
	allowBonusPersonal bool,
	model string,
) (service.CLIBillingEvaluation, error) {
	if store == nil || amount < 0 || math.IsInf(amount, 0) || math.IsNaN(amount) {
		return service.CLIBillingEvaluation{}, infraerrors.New(http.StatusServiceUnavailable, "CLI_QUOTE_UNAVAILABLE", "暂时无法确认报价与额度状态，请稍后重试。")
	}
	if teamStore, ok := store.(service.CLITeamBillingStore); ok {
		eval := service.EvaluateCLIBilling(ctx, teamStore, userID, amount, allowBonusPersonal, model)
		if eval.Err != nil && eval.HTTPStatus >= 500 {
			return eval, infraerrors.New(http.StatusServiceUnavailable, "CLI_FUNDING_UNAVAILABLE", eval.UserMessage)
		}
		return eval, nil
	}
	personal := service.CLITeamBillingDecision{ActorUserID: userID, BillingUserID: userID}
	if amount > 0 {
		ok, err := store.CanFundCLI(ctx, userID, amount, allowBonusPersonal)
		if err != nil {
			return service.CLIBillingEvaluation{}, infraerrors.New(http.StatusServiceUnavailable, "CLI_FUNDING_UNAVAILABLE", "暂时无法确认账户可用余额，请稍后重试。")
		}
		if !ok {
			msg := "当前个人可用永久余额不足（本功能仅支持永久余额，不支持赠金），请先充值后再试。"
			if allowBonusPersonal {
				msg = "当前个人可用余额（含赠金）不足，请先充值后再试。"
			}
			return service.CLIBillingEvaluation{
				Decision:     personal,
				Sufficient:   false,
				HTTPStatus:   http.StatusPaymentRequired,
				ReasonCode:   "INSUFFICIENT_BALANCE",
				DetailReason: "personal_insufficient",
				UserMessage:  msg,
				Err:          infraerrors.BadRequest("INSUFFICIENT_BALANCE", msg),
			}, nil
		}
	}
	return service.CLIBillingEvaluation{
		Decision:    personal,
		Sufficient:  true,
		UserMessage: "本次预计使用个人钱包支付，当前余额充足。",
	}, nil
}

func buildCLIQuoteBillingPayload(eval service.CLIBillingEvaluation, fundingSource string) gin.H {
	payer := "personal"
	fellBack := eval.Decision.FellBackToPersonal || eval.DetailReason == "personal_fallback_insufficient"
	if eval.Decision.IsTeam() {
		payer = "team"
	} else if !eval.Sufficient && eval.TeamID != nil && *eval.TeamID > 0 && !fellBack {
		payer = "team"
	}

	out := gin.H{
		"payer":                 payer,
		"sufficient":            eval.Sufficient,
		"funding_source":        fundingSource,
		"fell_back_to_personal": fellBack,
		"message":               eval.UserMessage,
	}
	if eval.TeamID != nil && *eval.TeamID > 0 {
		out["team_id"] = *eval.TeamID
		out["team_name"] = eval.TeamName
		out["personal_fallback_enabled"] = eval.PersonalFallback
	}
	if eval.FallbackReason != "" {
		out["fallback_reason"] = eval.FallbackReason
	}
	if !eval.Sufficient {
		if eval.ReasonCode != "" {
			out["insufficient_code"] = eval.ReasonCode
		}
		if eval.DetailReason != "" {
			out["insufficient_reason"] = eval.DetailReason
		}
	}
	return out
}

func abortCLIBillingEval(c *gin.Context, eval service.CLIBillingEvaluation) {
	status := eval.HTTPStatus
	if status < 400 || status >= 600 {
		status = http.StatusServiceUnavailable
	}
	code := eval.ReasonCode
	if code == "" {
		code = "CLI_FUNDING_UNAVAILABLE"
	}
	msg := strings.TrimSpace(eval.UserMessage)
	if msg == "" {
		msg = "暂时无法确认账户可用余额，请稍后重试。"
	}
	middleware.AbortWithError(c, status, code, msg)
}
