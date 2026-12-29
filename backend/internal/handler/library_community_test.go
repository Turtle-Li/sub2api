package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type libraryHandlerRepo struct {
	service.LibraryCommunityRepository
	contentType string
}

func (r libraryHandlerRepo) File(_ context.Context, _ string, id int64, a service.LibraryCommunityAccess) (*service.LibraryCommunityFile, error) {
	if a.Token != "token" || id != 12 || a.Admin || a.Owner != 0 {
		return nil, service.ErrLibraryCommunityMissing
	}
	return &service.LibraryCommunityFile{Content: []byte("file"), RelPath: "a.txt", ContentType: r.contentType}, nil
}
func (r libraryHandlerRepo) Duplicate(context.Context, string, string, string) (string, error) {
	return "cskill:gh-abcdef", nil
}
func TestLibraryCommunityFileSecurity(t *testing.T) {
	for typ, disposition := range map[string]string{"image/png": "inline", "text/plain; charset=utf-8": "attachment"} {
		h := NewLibraryCommunityHandler(service.NewLibraryCommunityService(libraryHandlerRepo{contentType: typ}, nil))
		e := gin.New()
		e.GET("/:token/files/:fileId", h.PreviewFile)
		for path, status := range map[string]int{"/token/files/12": 200, "/bad/files/12": 404, "/token/files/abc": 400} {
			w := httptest.NewRecorder()
			e.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			require.Equal(t, status, w.Code)
			if status == 200 {
				require.Equal(t, "file", w.Body.String())
				require.Equal(t, "sandbox; default-src 'none'", w.Header().Get("Content-Security-Policy"))
				require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
				require.Contains(t, w.Header().Get("Content-Disposition"), disposition)
			}
		}
	}
}
func TestLibraryCommunityConflict(t *testing.T) {
	h := NewLibraryCommunityHandler(service.NewLibraryCommunityService(libraryHandlerRepo{}, nil))
	e := gin.New()
	e.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) })
	e.POST("/check", h.CheckDuplicate)
	e.POST("/submit", h.SaveSkill)
	for path, status := range map[string]int{"/check": 200, "/submit": 409} {
		w := httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(`{"source_type":"github","repo":"a/b","title":"Example"}`)))
		require.Equal(t, status, w.Code)
		require.Contains(t, w.Body.String(), `"duplicate":true`)
		require.Contains(t, w.Body.String(), `"source":"community"`)
		require.Contains(t, w.Body.String(), `"existing_id":"cskill:gh-abcdef"`)
	}
}
