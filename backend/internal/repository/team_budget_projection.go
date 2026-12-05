package repository

// Caller provides an in-scope teams alias t. The wallet's scheduled time-zone
// changes use the same effective instant/period keys as gateway settlement.
const teamBudgetLocalNow = `(NOW() AT TIME ZONE CASE WHEN t.timezone_effective_at<=NOW() THEN t.pending_billing_timezone ELSE t.billing_timezone END)`

func teamBudgetProjection(scope, ownerExpr string) string {
	return `COALESCE((SELECT jsonb_build_object('daily_spent',COALESCE(MAX(c.spent_amount) FILTER (WHERE c.period_type='daily'),0),
		'monthly_spent',COALESCE(MAX(c.spent_amount) FILTER (WHERE c.period_type='monthly'),0))
		FROM team_budget_counters c WHERE c.team_id=t.id AND c.scope_type='` + scope + `' AND c.scope_id=` + ownerExpr + `
		AND ((c.period_type='daily' AND c.period_key=to_char(` + teamBudgetLocalNow + `,'YYYY-MM-DD'))
		  OR (c.period_type='monthly' AND c.period_key=to_char(` + teamBudgetLocalNow + `,'YYYY-MM')))), '{}'::jsonb)`
}
