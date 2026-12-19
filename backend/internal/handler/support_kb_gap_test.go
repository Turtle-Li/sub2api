package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type supportKBGapStoreStub struct {
	service.TeamWorkspaceStore

	nextID int64
	items  map[int64]*service.SupportKBGap
}

func newSupportKBGapStoreStub() *supportKBGapStoreStub {
	return &supportKBGapStoreStub{nextID: 1, items: map[int64]*service.SupportKBGap{}}
}

func (s *supportKBGapStoreStub) IngestSupportKBGap(_ context.Context, raw service.SupportKBGapIngestInput) (*service.SupportKBGap, bool, error) {
	in, err := service.SanitizeSupportGapIngest(raw)
	if err != nil {
		return nil, false, err
	}
	hash := service.NormalizeSupportGapHash(in.UserQuery)
	for _, existing := range s.items {
		if existing.KBID == in.KBID && existing.Status == service.SupportGapStatusPending && existing.NormalizedHash == hash {
			existing.HitCount++
			existing.UpdatedAt = time.Now()
			return existing, false, nil
		}
	}
	now := time.Now()
	id := s.nextID
	s.nextID++
	gap := &service.SupportKBGap{
		ID:              id,
		KBID:            in.KBID,
		GapType:         in.GapType,
		Status:          service.SupportGapStatusPending,
		NormalizedHash:  hash,
		UserQuery:       in.UserQuery,
		AssistantReply:  in.AssistantReply,
		FeedbackReason:  in.FeedbackReason,
		RetrievalSource: in.RetrievalSource,
		TopScore:        in.TopScore,
		Citations:       in.Citations,
		HitCount:        1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	s.items[id] = gap
	return gap, true, nil
}

func (s *supportKBGapStoreStub) ListSupportKBGaps(_ context.Context, _ service.SupportKBGapListFilter) (*service.SupportKBGapListResult, error) {
	res := &service.SupportKBGapListResult{Items: []service.SupportKBGap{}, Page: 1, PageSize: 20}
	for _, it := range s.items {
		res.Items = append(res.Items, *it)
		res.Total++
		res.Counts.Total++
		switch it.Status {
		case service.SupportGapStatusPending:
			res.Counts.Pending++
		case service.SupportGapStatusApproved:
			res.Counts.Approved++
		case service.SupportGapStatusResolved:
			res.Counts.Resolved++
		case service.SupportGapStatusIgnored:
			res.Counts.Ignored++
		}
	}
	return res, nil
}

func (s *supportKBGapStoreStub) ReviewSupportKBGap(_ context.Context, id int64, actorID int64, in service.SupportKBGapReviewInput) (*service.SupportKBGap, error) {
	gap, ok := s.items[id]
	if !ok {
		return nil, service.ErrSupportGapNotFound
	}
	if in.Status != "" {
		if !service.IsValidSupportGapStatus(in.Status) {
			return nil, service.ErrSupportGapInvalid
		}
		gap.Status = in.Status
		now := time.Now()
		gap.ReviewedBy = &actorID
		gap.ReviewedAt = &now
	}
	if in.SuggestedDocPath != nil {
		gap.SuggestedDocPath = *in.SuggestedDocPath
	}
	if in.SuggestedPatch != nil {
		gap.SuggestedPatch = *in.SuggestedPatch
	}
	if in.AdminNote != nil {
		gap.AdminNote = *in.AdminNote
	}
	return gap, nil
}

func (s *supportKBGapStoreStub) DeleteSupportKBGap(_ context.Context, id int64) error {
	if _, ok := s.items[id]; !ok {
		return service.ErrSupportGapNotFound
	}
	delete(s.items, id)
	return nil
}

func TestSupportKBGapHandlersLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stub := newSupportKBGapStoreStub()
	h := NewTeamWorkspaceHandler(stub, nil, nil, nil)

	r := gin.New()
	r.POST("/api/v1/support/kb-gaps/ingest", h.IngestSupportKBGap)
	admin := r.Group("/api/v1/admin/support-kb/gaps", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Next()
	})
	admin.GET("", h.AdminListSupportKBGaps)
	admin.POST("", h.AdminCreateSupportKBGap)
	admin.PATCH("/:id", h.AdminReviewSupportKBGap)
	admin.DELETE("/:id", h.AdminDeleteSupportKBGap)

	// 1. Unconfigured token fails closed (503)
	t.Setenv(supportGapIngestTokenEnv, "")
	t.Setenv(supportGapIngestTokenFileEnv, filepath.Join(t.TempDir(), "missing-token"))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/support/kb-gaps/ingest", bytes.NewBufferString(`{"user_query":"团队钱包能转个人吗"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)

	// 2. Wrong token returns 401
	t.Setenv(supportGapIngestTokenEnv, "secret-ingest-token")
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/support/kb-gaps/ingest", bytes.NewBufferString(`{"user_query":"团队钱包能转个人吗"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Support-Ingest-Token", "wrong")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// 3. Valid ingest twice deduplicates pending item and increments hit_count
	for i := 0; i < 2; i++ {
		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/v1/support/kb-gaps/ingest", bytes.NewBufferString(`{"kb_id":"ttapi","gap_type":"unanswered_gap","user_query":"团队钱包余额能转个人吗？"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Support-Ingest-Token", "secret-ingest-token")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
	}
	require.Len(t, stub.items, 1)
	require.Equal(t, 2, stub.items[1].HitCount)

	// 4. Admin review transitions status pending -> resolved
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/support-kb/gaps/1", bytes.NewBufferString(`{"status":"resolved","suggested_doc_path":"docs/account/wallet-routing.md","admin_note":"已补充说明"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var reviewResp struct {
		Code int                   `json:"code"`
		Data *service.SupportKBGap `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reviewResp))
	require.Equal(t, service.SupportGapStatusResolved, reviewResp.Data.Status)
	require.Equal(t, "docs/account/wallet-routing.md", reviewResp.Data.SuggestedDocPath)

	// 5. Admin list reflects resolved count and 0 pending
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/support-kb/gaps", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"pending":0`)
	require.Contains(t, w.Body.String(), `"resolved":1`)

	// 6. Admin delete works
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/support-kb/gaps/1", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Empty(t, stub.items)
}

func TestSupportKBGapIngestTokenFileFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stub := newSupportKBGapStoreStub()
	h := NewTeamWorkspaceHandler(stub, nil, nil, nil)
	r := gin.New()
	r.POST("/api/v1/support/kb-gaps/ingest", h.IngestSupportKBGap)

	postWithToken := func(token string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/support/kb-gaps/ingest", bytes.NewBufferString(`{"kb_id":"ttapi","user_query":"文件令牌兜底测试"}`))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("X-Support-Ingest-Token", token)
		}
		r.ServeHTTP(w, req)
		return w
	}

	tmpDir := t.TempDir()
	tokenFile := filepath.Join(tmpDir, "support-kb-ingest-token")

	// Empty / missing token file fails closed (503)
	t.Setenv(supportGapIngestTokenEnv, "")
	t.Setenv(supportGapIngestTokenFileEnv, tokenFile)
	require.Equal(t, http.StatusServiceUnavailable, postWithToken("file-secret").Code)

	require.NoError(t, os.WriteFile(tokenFile, []byte("   \n"), 0o600))
	require.Equal(t, http.StatusServiceUnavailable, postWithToken("file-secret").Code)

	// Valid file-backed token (with trailing newline) succeeds, wrong token returns 401
	require.NoError(t, os.WriteFile(tokenFile, []byte("file-secret-token\n"), 0o600))
	require.Equal(t, http.StatusUnauthorized, postWithToken("wrong-token").Code)
	require.Equal(t, http.StatusOK, postWithToken("file-secret-token").Code)

	// Env token takes precedence over file token when both are configured
	t.Setenv(supportGapIngestTokenEnv, "env-secret-token")
	require.Equal(t, http.StatusUnauthorized, postWithToken("file-secret-token").Code)
	require.Equal(t, http.StatusOK, postWithToken("env-secret-token").Code)
}
