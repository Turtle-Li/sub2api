package kernel

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

var shanghai = time.FixedZone("Asia/Shanghai", 8*60*60)

func dailyAuditSummary(date string, r videocc.AuditReport) string {
	if len(r.Findings) == 0 && len(r.Warnings) == 0 {
		return fmt.Sprintf("✅ 每日价格审核通过（%s）：共巡检 %d 个视频模型，毛利底线、分辨率阶梯、长片缓坡与按次梯度均正常。", date, r.CheckedModels)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "每日价格审核（%s）：巡检 %d 个视频模型，发现 %d 项异常。", date, r.CheckedModels, len(r.Findings))
	for _, f := range r.Findings {
		label := "人工核查"
		switch {
		case f.Actionable:
			label = "L2 审批修复"
		case f.Locked:
			label = "锁定卡，仅提醒"
		case f.Owner != "dispatch":
			label = "人工卡，仅提醒"
		}
		fmt.Fprintf(&b, "\n【%s】%s · 分组 #%d %s：%s", label, f.Model, f.GroupID, f.Resolution, f.Summary)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(&b, "\n【待核查】%s", warning)
	}
	return b.String()
}

func (k *Kernel) runDailyAudit(ctx context.Context, now time.Time) error {
	if !k.DailyAuditEnabled || !k.Ready() {
		return nil
	}
	src := k.Sources["video.cc"]
	auditor, ok := src.(interface {
		AuditCatalog(plugin.UpstreamSnapshot) (videocc.AuditReport, error)
	})
	if !ok {
		return nil
	}
	local := now.In(shanghai)
	date := local.Format(time.DateOnly)
	force, err := k.DB.Meta("daily_price_audit:force")
	if err != nil {
		return err
	}
	if force != "1" {
		if local.Hour() < k.DailyAuditHour {
			return nil
		}
		last, err := k.DB.Meta("daily_price_audit:last_date")
		if err != nil || last == date {
			return err
		}
	}
	c, err := k.pollCatalog(ctx)
	if err != nil {
		return err
	}
	if !k.Ready() {
		return mainclient.ErrPaused
	}
	snap, err := k.pollSnapshot(ctx, src, c)
	if err != nil {
		return err
	}
	report, err := auditor.AuditCatalog(snap)
	if err != nil {
		return err
	}
	if !k.Ready() {
		return mainclient.ErrPaused
	}
	summary := dailyAuditSummary(date, report)
	id, err := k.DB.RecordDailyAudit(date, summary, force == "1", report.AuditObs, now)
	if err != nil {
		return err
	}
	// Delivery failures are retried from the durable outbox independently of approvals.
	notifyErr := k.deliverAlerts(ctx, []string{id}, summary)
	if len(report.AuditObs) > 0 {
		if err := k.drain(ctx, src); err != nil {
			return err
		}
		if err := k.flush(ctx); err != nil {
			return err
		}
	}
	return notifyErr
}
