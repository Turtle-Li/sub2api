package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"time"

	"entgo.io/ent/dialect"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/lib/pq"
)

// --- Dashboard & Analytics ---

func (s *PaymentService) GetDashboardStats(ctx context.Context, days int) (*DashboardStats, error) {
	if days <= 0 {
		days = 30
	}
	now := time.Now()
	since := now.AddDate(0, 0, -days)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	paidStatuses := []string{OrderStatusCompleted, OrderStatusPaid, OrderStatusRecharging}

	var st *DashboardStats
	var err error
	if paymentAuditDialect(s.entClient) == dialect.Postgres {
		st, err = s.postgresDashboardStats(ctx, since, todayStart, days, paidStatuses)
	} else {
		// SQLite fixtures do not support PostgreSQL grouping sets.
		var orders []*dbent.PaymentOrder
		orders, err = s.entClient.PaymentOrder.Query().
			Where(paymentorder.StatusIn(paidStatuses...), paymentorder.PaidAtGTE(since)).
			All(ctx)
		if err == nil {
			st = &DashboardStats{}
			computeBasicStats(st, orders, todayStart)
			st.DailySeries = buildDailySeries(orders, since, days)
			st.PaymentMethods = buildMethodDistribution(orders)
			st.TopUsers = buildTopUsers(orders)
		}
	}
	if err != nil {
		return nil, err
	}

	st.PendingOrders, err = s.entClient.PaymentOrder.Query().
		Where(paymentorder.StatusEQ(OrderStatusPending)).
		Count(ctx)
	if err != nil {
		return nil, err
	}
	return st, nil
}

// Match PaymentOrderCurrency: only strings, trimmed and uppercased, with
// exactly three ASCII letters. Use the same session time zone as Ent's
// timestamptz reads. The rolling first partial day counts towards totals but
// isn't a point in the fixed-length series. Fetch emails only for winners,
// using the first order ID for users who changed email during the window.
const dashboardStatsSQL = `
WITH paid AS (
	SELECT id, user_id, payment_type, pay_amount, paid_at,
	       to_char(paid_at, 'YYYY-MM-DD') AS day,
	       CASE WHEN code ~ '^[A-Z]{3}$' THEN code ELSE $4 END AS currency
	FROM payment_orders
	CROSS JOIN LATERAL (
		SELECT upper(translate(btrim(provider_snapshot->>'currency', $5), 'ıſ', 'is') COLLATE "C") AS code
	) normalized
	WHERE status = ANY($1) AND paid_at >= $2
), totals AS (
	SELECT currency, day, payment_type, user_id, min(id) AS first_order,
	       count(*) AS n, sum(pay_amount) AS amount,
	       count(*) FILTER (WHERE paid_at >= $3) AS today_n,
	       coalesce(sum(pay_amount) FILTER (WHERE paid_at >= $3), 0) AS today_amount
	FROM paid
	GROUP BY GROUPING SETS ((currency), (currency, day), (currency, payment_type), (currency, user_id))
), ranked AS (
	SELECT *, row_number() OVER (PARTITION BY currency ORDER BY amount DESC, user_id) AS rank
	FROM totals WHERE user_id IS NOT NULL
)
SELECT currency, day, payment_type, n, amount, today_n, today_amount, NULL::bigint AS uid, '' AS email
FROM totals WHERE user_id IS NULL
UNION ALL
SELECT r.currency, NULL, NULL, r.n, r.amount, 0, 0, r.user_id, o.user_email
FROM ranked r JOIN payment_orders o ON o.id = r.first_order
WHERE r.rank <= $6
ORDER BY currency, amount DESC, uid`

func (s *PaymentService) postgresDashboardStats(ctx context.Context, since, todayStart time.Time, days int, statuses []string) (*DashboardStats, error) {
	// strings.TrimSpace uses the Unicode White_Space property.
	const spaces = "\t\n\v\f\r \u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"
	rows, err := s.entClient.QueryContext(ctx, dashboardStatsSQL, pq.Array(statuses), since, todayStart, payment.DefaultPaymentCurrency, spaces, topUsersLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	st := &DashboardStats{
		TotalAmount: make(CurrencyAmounts), TodayAmount: make(CurrencyAmounts), AvgAmount: make(CurrencyAmounts),
		DailySeries: buildDailySeries(nil, since, days), PaymentMethods: []PaymentMethodStat{}, TopUsers: make(TopUsersByCurrency),
	}
	daily := make(map[string]*DailyStats, days)
	for i := range st.DailySeries {
		daily[st.DailySeries[i].Date] = &st.DailySeries[i]
	}
	methods := make(map[string]*PaymentMethodStat)
	for rows.Next() {
		var currency, email string
		var day, method sql.NullString
		var n, todayN int
		var amount, todayAmount float64
		var userID sql.NullInt64
		if err := rows.Scan(&currency, &day, &method, &n, &amount, &todayN, &todayAmount, &userID, &email); err != nil {
			return nil, err
		}
		switch {
		case day.Valid:
			if d := daily[day.String]; d != nil {
				d.Count += n
				d.Amount[currency] = roundAmount(amount)
			}
		case method.Valid:
			m := methods[method.String]
			if m == nil {
				m = &PaymentMethodStat{Type: method.String, Amount: make(CurrencyAmounts)}
				methods[method.String] = m
			}
			m.Amount[currency] = roundAmount(amount)
			m.Count += n
		case userID.Valid:
			st.TopUsers[currency] = append(st.TopUsers[currency], TopUserStat{UserID: userID.Int64, Email: email, Amount: roundAmount(amount)})
		default:
			st.TotalCount += n
			st.TotalAmount[currency] = roundAmount(amount)
			st.AvgAmount[currency] = roundAmount(amount / float64(n))
			if todayN > 0 {
				st.TodayCount += todayN
				st.TodayAmount[currency] = roundAmount(todayAmount)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, m := range methods {
		st.PaymentMethods = append(st.PaymentMethods, *m)
	}
	sort.Slice(st.PaymentMethods, func(i, j int) bool { return st.PaymentMethods[i].Type < st.PaymentMethods[j].Type })
	return st, nil
}

func computeBasicStats(st *DashboardStats, orders []*dbent.PaymentOrder, todayStart time.Time) {
	st.TotalAmount = make(CurrencyAmounts)
	st.TodayAmount = make(CurrencyAmounts)
	st.AvgAmount = make(CurrencyAmounts)
	currencyCounts := make(map[string]int)
	var todayCount int
	for _, o := range orders {
		currency := PaymentOrderCurrency(o)
		st.TotalAmount[currency] += o.PayAmount
		currencyCounts[currency]++
		if o.PaidAt != nil && !o.PaidAt.Before(todayStart) {
			st.TodayAmount[currency] += o.PayAmount
			todayCount++
		}
	}
	st.TotalCount = len(orders)
	st.TodayCount = todayCount
	for currency, totalAmount := range st.TotalAmount {
		st.AvgAmount[currency] = roundAmount(totalAmount / float64(currencyCounts[currency]))
	}
	roundCurrencyAmounts(st.TotalAmount)
	roundCurrencyAmounts(st.TodayAmount)
}

func buildDailySeries(orders []*dbent.PaymentOrder, since time.Time, days int) []DailyStats {
	dailyMap := make(map[string]*DailyStats)
	for _, o := range orders {
		if o.PaidAt == nil {
			continue
		}
		date := o.PaidAt.Format("2006-01-02")
		ds, ok := dailyMap[date]
		if !ok {
			ds = &DailyStats{Date: date, Amount: make(CurrencyAmounts)}
			dailyMap[date] = ds
		}
		ds.Amount[PaymentOrderCurrency(o)] += o.PayAmount
		ds.Count++
	}
	series := make([]DailyStats, 0, days)
	for i := 0; i < days; i++ {
		date := since.AddDate(0, 0, i+1).Format("2006-01-02")
		if ds, ok := dailyMap[date]; ok {
			roundCurrencyAmounts(ds.Amount)
			series = append(series, *ds)
		} else {
			series = append(series, DailyStats{Date: date, Amount: make(CurrencyAmounts)})
		}
	}
	return series
}

func buildMethodDistribution(orders []*dbent.PaymentOrder) []PaymentMethodStat {
	methodMap := make(map[string]*PaymentMethodStat)
	for _, o := range orders {
		ms, ok := methodMap[o.PaymentType]
		if !ok {
			ms = &PaymentMethodStat{Type: o.PaymentType, Amount: make(CurrencyAmounts)}
			methodMap[o.PaymentType] = ms
		}
		ms.Amount[PaymentOrderCurrency(o)] += o.PayAmount
		ms.Count++
	}
	methods := make([]PaymentMethodStat, 0, len(methodMap))
	for _, ms := range methodMap {
		roundCurrencyAmounts(ms.Amount)
		methods = append(methods, *ms)
	}
	sort.Slice(methods, func(i, j int) bool {
		return methods[i].Type < methods[j].Type
	})
	return methods
}

func buildTopUsers(orders []*dbent.PaymentOrder) TopUsersByCurrency {
	userMap := make(map[string]map[int64]*TopUserStat)
	for _, o := range orders {
		currency := PaymentOrderCurrency(o)
		users, ok := userMap[currency]
		if !ok {
			users = make(map[int64]*TopUserStat)
			userMap[currency] = users
		}
		us, ok := users[o.UserID]
		if !ok {
			us = &TopUserStat{UserID: o.UserID, Email: o.UserEmail}
			users[o.UserID] = us
		}
		us.Amount += o.PayAmount
	}
	result := make(TopUsersByCurrency, len(userMap))
	for currency, users := range userMap {
		userList := make([]*TopUserStat, 0, len(users))
		for _, us := range users {
			us.Amount = roundAmount(us.Amount)
			userList = append(userList, us)
		}
		sort.Slice(userList, func(i, j int) bool {
			return userList[i].Amount > userList[j].Amount
		})
		limit := topUsersLimit
		if len(userList) < limit {
			limit = len(userList)
		}
		result[currency] = make([]TopUserStat, 0, limit)
		for i := 0; i < limit; i++ {
			result[currency] = append(result[currency], *userList[i])
		}
	}
	return result
}

func roundCurrencyAmounts(amounts CurrencyAmounts) {
	for currency, amount := range amounts {
		amounts[currency] = roundAmount(amount)
	}
}

func roundAmount(amount float64) float64 {
	return math.Round(amount*100) / 100
}

// --- Audit Logs ---

func (s *PaymentService) writeAuditLog(ctx context.Context, oid int64, action, op string, detail map[string]any) {
	dj, _ := json.Marshal(detail)
	_, err := s.entClient.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(oid, 10)).SetAction(action).SetDetail(string(dj)).SetOperator(op).Save(ctx)
	if err != nil {
		slog.Error("audit log failed", "orderID", oid, "action", action, "error", err)
	}
}

func (s *PaymentService) GetOrderAuditLogs(ctx context.Context, oid int64) ([]*dbent.PaymentAuditLog, error) {
	return s.entClient.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(oid, 10))).Order(paymentauditlog.ByCreatedAt()).All(ctx)
}
