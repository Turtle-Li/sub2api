//go:build unit

package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type membershipSpy struct {
	readID, writeID, actor int64
	level                  *int
	reason                 string
	catalog                service.MembershipCatalog
	snapshot               service.Membership
}

func (s *membershipSpy) Catalog(context.Context) (*service.MembershipCatalog, error) {
	return &s.catalog, nil
}
func (s *membershipSpy) PublishCatalog(_ context.Context, c service.MembershipCatalog) (*service.MembershipCatalog, error) {
	if c.Revision != s.catalog.Revision {
		return nil, service.ErrMembershipCatalogConflict
	}
	c.Revision++
	s.catalog = c
	return &s.catalog, nil
}

func (s *membershipSpy) Get(_ context.Context, id int64) (*service.Membership, error) {
	s.readID = id
	return &s.snapshot, nil
}
func (s *membershipSpy) SetOverride(_ context.Context, id, actor int64, level *int, reason string) (*service.Membership, error) {
	s.writeID, s.actor, s.level, s.reason = id, actor, level, reason
	return &service.Membership{}, nil
}

func TestMembershipHTTPBoundaries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	note := "private operator note"
	store := &membershipSpy{snapshot: service.Membership{AssignmentReason: &note}}
	h := &handler.Handlers{Admin: &handler.AdminHandlers{}, Membership: handler.NewMembershipHandler(store)}
	r := gin.New()
	role := ""
	var restricted bool
	// Stand in for authentication only; register the actual user/admin paths and use real handlers.
	identity := func(c *gin.Context) {
		if role != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
			c.Set(string(middleware.ContextKeyUserRole), role)
		}
		if restricted {
			c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
		}
		c.Next()
	}
	v1 := r.Group("/api/v1")
	registerUserAuthenticatedRoutes(v1, h, identity, func(c *gin.Context) { c.Next() }, nil, nil)
	registerUserManagementRoutes(v1.Group("/admin", identity), h)
	request := func(method, path, body string, status int) string {
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
		return w.Body.String()
	}
	const own, target = "/user/membership", "/admin/users/7/membership"
	const payload = `{"level":0,"reason":"  self-test  "}`
	request("GET", own, "", 401)
	request("PUT", target, payload, 401)
	role = service.RoleUser
	mine := request("GET", own+"?id=99", "", 200)
	require.NotContains(t, mine, "private operator note")
	require.NotContains(t, mine, "assignment_reason")
	require.EqualValues(t, 7, store.readID)
	var tiers []service.MembershipTier
	for level, amount := range []float64{0, 200, 500, 2000, 5000, 20000, 50000} {
		tier := service.MembershipTier{Level: level, DisplayName: fmt.Sprintf("tier-%d", level), BenefitNote: fmt.Sprintf("note-%d", level)}
		if level != 0 {
			tier.RequiredRecharge = &amount
		}
		tiers = append(tiers, tier)
	}
	store.snapshot.Tiers = tiers
	zero := 0
	for _, tc := range []struct {
		name        string
		level, auto int
		manual      *int
		total       float64
		next        *service.MembershipUpgrade
		visible     []int
	}{
		{"standard", 0, 0, nil, 0, &service.MembershipUpgrade{Level: 1, Target: 200, Remaining: 200}, []int{0, 1}},
		{"silver", 1, 1, nil, 460, &service.MembershipUpgrade{Level: 2, Target: 500, Remaining: 40}, []int{1, 2}},
		{"just reached gold", 2, 2, nil, 500, &service.MembershipUpgrade{Level: 3, Target: 2000, Remaining: 1500}, []int{2, 3}},
		{"manual standard", 0, 5, &zero, 25000, nil, []int{0}},
		{"highest", 6, 6, nil, 50000, nil, []int{6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := store.snapshot
			t.Cleanup(func() { store.snapshot = original })
			store.snapshot = service.Membership{Level: tc.level, AutomaticLevel: tc.auto, ManualLevel: tc.manual, TotalRecharged: tc.total, NextUpgrade: tc.next, Tiers: tiers, AccountConcurrency: 9, AssignmentReason: &note}
			raw := request("GET", own+"?id=123&level=6", "", 200)
			var envelope struct {
				Data struct {
					Tiers     []map[string]any           `json:"tiers"`
					Next      *service.MembershipUpgrade `json:"next_upgrade"`
					Actual    int                        `json:"account_concurrency"`
					Effective int                        `json:"effective_concurrency"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal([]byte(raw), &envelope))
			require.Equal(t, tc.next, envelope.Data.Next)
			require.Equal(t, 9, envelope.Data.Actual)
			require.Equal(t, 9, envelope.Data.Effective)
			require.Len(t, envelope.Data.Tiers, len(tc.visible))
			for i, level := range tc.visible {
				require.Equal(t, float64(level), envelope.Data.Tiers[i]["level"])
				require.Equal(t, tiers[level].DisplayName, envelope.Data.Tiers[i]["display_name"])
			}
			for _, key := range []string{"required_recharge", "automatic_level", "assignment_reason", note} {
				require.NotContains(t, raw, key)
			}
		})
	}
	request("PUT", own, payload, 404)
	request("DELETE", own, "", 404)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		request(method, target, payload, 403)
	}
	role, restricted = service.RoleAdmin, true
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		request(method, target, payload, 403)
		p := adminaccess.Policy{GlobalPermissions: []string{"users.read", "users.balance.read", "users.balance.write"}}
		require.False(t, adminaccess.RouteAllowed(p, method, "/api/v1/admin/users/:id/membership"))
	}
	restricted = false
	details := request("GET", "/admin/users/20/membership", "", 200)
	require.Contains(t, details, `"assignment_reason":"private operator note"`)
	require.Contains(t, details, `"required_recharge":50000`)
	require.EqualValues(t, 20, store.readID)
	for _, bad := range []string{`{}`, `{"level":null}`, `{"level":7,"reason":"test"}`, `{"level":-1,"reason":"test"}`, `{"level":1,"reason":" "}`, `{"level":"1","reason":"test"}`} {
		request("PUT", target, bad, 400)
	}
	request("PUT", "/admin/users/0/membership", payload, 400)
	require.Zero(t, store.writeID)
	request("PUT", target, payload, 200)
	require.EqualValues(t, 7, store.writeID)
	require.Equal(t, store.writeID, store.actor)
	require.NotNil(t, store.level)
	require.Zero(t, *store.level)
	require.Equal(t, "self-test", store.reason)
	request("DELETE", "/admin/users/20/membership", "", 200)
	require.EqualValues(t, 20, store.writeID)
	require.EqualValues(t, 7, store.actor)
	require.Nil(t, store.level)
	const catalogPath = "/admin/membership/tiers"
	store.catalog.Revision = 1
	for l := 0; l <= 6; l++ {
		store.catalog.Tiers = append(store.catalog.Tiers, service.MembershipTier{Level: l})
	}
	b, err := json.Marshal(store.catalog)
	require.NoError(t, err)
	body := string(b)
	for _, method := range []string{"GET", "PUT"} {
		role = ""
		request(method, catalogPath, body, 401)
		role = service.RoleUser
		request(method, catalogPath, body, 403)
		role, restricted = service.RoleAdmin, true
		request(method, catalogPath, body, 403)
		require.False(t, adminaccess.RouteAllowed(adminaccess.Policy{GlobalPermissions: []string{"users.read", "users.balance.write"}}, method, "/api/v1"+catalogPath))
		restricted = false
	}
	request("GET", catalogPath, "", 200)
	for _, bad := range []string{`{}`, strings.Replace(body, `"level":0,`, "", 1), strings.Replace(body, `"level":2`, `"level":1`, 1), strings.Replace(body, `"reference_concurrency":null,`, "", 1), strings.Replace(body, `"reference_concurrency":null`, `"reference_concurrency":0`, 1), strings.Replace(body, `"required_recharge":null`, `"required_recharge":10`, 1)} {
		request("PUT", catalogPath, bad, 400)
	}
	require.Contains(t, request("PUT", catalogPath, body, 200), `"revision":2`)
	request("PUT", catalogPath, body, 409)
	// Legacy editors omit the new field; explicit JSON null restores the default.
	current := func() string { b, e := json.Marshal(store.catalog); require.NoError(t, e); return string(b) }
	request("PUT", catalogPath, strings.Replace(current(), `"max_custom_voices":null`, `"max_custom_voices":0`, 1), 200)
	request("PUT", catalogPath, strings.Replace(current(), `,"max_custom_voices":0`, "", 1), 200)
	require.Equal(t, &zero, store.catalog.Tiers[0].MaxCustomVoices)
	request("PUT", catalogPath, strings.Replace(current(), `"max_custom_voices":0`, `"max_custom_voices":null`, 1), 200)
	require.Nil(t, store.catalog.Tiers[0].MaxCustomVoices)
}
