package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageAdminListCursor(t *testing.T) {
	const ts = "2026-12-28T12:34:56.123456789Z"
	before, err := time.Parse(time.RFC3339Nano, ts)
	require.NoError(t, err)
	for _, tc := range []struct {
		query  string
		sortBy string
		paired bool
	}{
		{"before_id=42", "id", false},
		{"sort_by=&before_id=42", "", false},
		{"sort_by=id&sort_order=DESC&before_id=42", "id", false},
		{"sort_by=created_at&before_id=42&before_created_at=" + ts, "created_at", true},
		{"before_id=42&before_created_at=" + ts, "created_at", true},
	} {
		t.Run(tc.query, func(t *testing.T) {
			repo := &adminUsageRepoCapture{
				listRecords: []service.UsageLog{{ID: 41, CreatedAt: before}, {ID: 40, CreatedAt: before}},
				listResult:  &pagination.PaginationResult{Total: 3, TotalIsLowerBound: true},
			}
			router := newAdminUsageRequestTypeTestRouter(repo)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/usage?page=1&page_size=2&"+tc.query, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, tc.sortBy, repo.listParams.SortBy)
			require.Equal(t, int64(42), repo.listFilters.BeforeID)
			var body struct {
				Data struct {
					NextCursor json.RawMessage `json:"next_cursor"`
					LowerBound bool            `json:"total_is_lower_bound"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.True(t, body.Data.LowerBound)
			if tc.paired {
				require.Equal(t, &before, repo.listFilters.BeforeCreatedAt)
				require.JSONEq(t, `{"before_id":40,"before_created_at":"`+ts+`"}`, string(body.Data.NextCursor))
			} else {
				require.Nil(t, repo.listFilters.BeforeCreatedAt)
				require.JSONEq(t, `{"before_id":40}`, string(body.Data.NextCursor))
			}
		})
	}
}

func TestUsageAdminListRejectsInvalidCursors(t *testing.T) {
	const ts = "2026-12-28T12:34:56Z"
	for _, query := range []string{
		"before_id=", "before_id=0", "before_id=-1", "before_id=x", "before_id=9223372036854775808",
		"before_id=1&page=2", "before_id=1&sort_order=asc", "before_id=1&sort_by=model",
		"before_id=1&sort_by=other", "before_id=1&sort_order=other",
		"before_id=1&sort_by=id&before_created_at=" + ts,
		"before_id=1&sort_by=&before_created_at=" + ts,
		"sort_by=created_at&before_id=1",
		"sort_by=created_at&before_created_at=" + ts,
		"sort_by=created_at&before_id=1&before_created_at=",
		"sort_by=created_at&before_id=1&before_created_at=2026-12-28",
		"sort_by=created_at&before_id=1&before_created_at=" + ts + "&page=2",
		"sort_by=created_at&before_id=1&before_created_at=" + ts + "&sort_order=ASC",
	} {
		t.Run(query, func(t *testing.T) {
			repo := &adminUsageRepoCapture{}
			router := newAdminUsageRequestTypeTestRouter(repo)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/usage?"+query, nil))
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Zero(t, repo.listParams, "invalid cursor must not reach the repository")
		})
	}
}

func TestUsageAdminListNumberedPaginationAndCursorOmission(t *testing.T) {
	ts := time.Date(2026, 12, 28, 12, 34, 56, 0, time.UTC)
	for _, tc := range []struct {
		query string
		total int64
		next  string
	}{
		{"exact_total=true", 2, `{"before_id":41,"before_created_at":"2026-12-28T12:34:56Z"}`},
		{"sort_by=id", 2, `{"before_id":41}`},
		{"sort_by=model", 2, ""},
		{"sort_order=asc", 2, ""},
		{"page=2", 2, ""},
		{"", 1, ""},
		{"before_id=42", 1, ""},
		{"sort_by=created_at&before_id=42&before_created_at=2026-12-28T12:34:56Z", 1, ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			repo := &adminUsageRepoCapture{
				listRecords: []service.UsageLog{{ID: 41, CreatedAt: ts}},
				listResult:  &pagination.PaginationResult{Total: tc.total},
			}
			router := newAdminUsageRequestTypeTestRouter(repo)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/usage?page_size=1&"+tc.query, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var body struct {
				Data map[string]json.RawMessage `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			data := body.Data
			require.NotContains(t, data, "total_is_lower_bound")
			if tc.next == "" {
				require.NotContains(t, data, "next_cursor")
			} else {
				require.JSONEq(t, tc.next, string(data["next_cursor"]))
			}
			if tc.query == "page=2" {
				require.Equal(t, "created_at", repo.listParams.SortBy)
				require.Equal(t, "desc", repo.listParams.SortOrder)
				require.Zero(t, repo.listFilters.BeforeID)
				require.Nil(t, repo.listFilters.BeforeCreatedAt)
				require.Equal(t, "2", string(data["page"]))
				require.Equal(t, "1", string(data["page_size"]))
				require.Equal(t, "2", string(data["pages"]))
				require.Equal(t, "2", string(data["total"]))
				require.Contains(t, data, "items")
			}
		})
	}
}
