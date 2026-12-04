package admin

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// ListFinanceLedger reads previously aggregated snapshots, never source or
// billing state, and never schedules a rebuild from the request path.
func (h *OpsHandler) ListFinanceLedger(c *gin.Context) {
	filter, err := parseFinanceLedgerFilter(c, time.Now())
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	page, err := h.opsService.ListFinanceLedger(c.Request.Context(), filter)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, page)
}

func parseFinanceLedgerFilter(c *gin.Context, now time.Time) (service.FinanceLedgerFilter, error) {
	f := service.FinanceLedgerFilter{
		Currency: strings.ToUpper(strings.TrimSpace(c.Query("currency"))),
		Platform: strings.ToLower(strings.TrimSpace(c.Query("platform"))),
		Limit:    100,
	}
	if f.Currency != "" && !service.FinanceLedgerCurrency(f.Currency) {
		return f, fmt.Errorf("currency must be USD or CNY")
	}
	if len(f.Platform) > 64 || strings.IndexFunc(f.Platform, func(r rune) bool {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			return false
		default:
			return true
		}
	}) >= 0 {
		return f, fmt.Errorf("invalid platform")
	}
	if group := c.Query("group_id"); group != "" {
		id, err := strconv.ParseInt(group, 10, 64)
		if err != nil || id <= 0 {
			return f, fmt.Errorf("group_id must be a positive integer")
		}
		f.GroupID = id
	}
	for _, param := range []struct {
		name     string
		min, max int
		dst      *int
	}{
		{"limit", 1, 500, &f.Limit}, {"offset", 0, 100000, &f.Offset},
	} {
		if raw := c.Query(param.name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < param.min || n > param.max {
				return f, fmt.Errorf("%s must be between %d and %d", param.name, param.min, param.max)
			}
			*param.dst = n
		}
	}
	const layout = service.FinanceLedgerDateLayout
	today := service.FinanceLedgerToday(now)
	f.To = c.DefaultQuery("to", service.FinanceLedgerLatestCompletedDay(now).Format(layout))
	to, err := time.ParseInLocation(layout, f.To, today.Location())
	if err != nil || f.To != to.Format(layout) || !to.Before(today) {
		return f, fmt.Errorf("to must be a past Shanghai date (YYYY-MM-DD)")
	}
	f.From = c.DefaultQuery("from", to.AddDate(0, 0, -6).Format(layout))
	from, err := time.ParseInLocation(layout, f.From, today.Location())
	if err != nil || f.From != from.Format(layout) || from.After(to) || from.AddDate(0, 0, 30).Before(to) {
		return f, fmt.Errorf("from and to must be an inclusive range of at most 31 days")
	}
	return f, nil
}
