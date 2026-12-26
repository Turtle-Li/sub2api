package handler

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func libraryRequest(cfg config.LibraryConfig, path string) *httptest.ResponseRecorder {
	h := NewLibraryHandler(service.NewLibraryService(&config.Config{Library: cfg}))
	r := gin.New()
	r.GET("/meta", h.Meta)
	r.GET("/items", h.ListItems)
	r.GET("/items/:id", h.GetItem)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestLibraryDisabled(t *testing.T) {
	w := libraryRequest(config.LibraryConfig{}, "/meta")
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"enabled":false,"counts":{}}}`, w.Body.String())
	w = libraryRequest(config.LibraryConfig{}, "/items")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"items":[]`)
	require.Contains(t, w.Body.String(), `"enabled":false`)
	w = libraryRequest(config.LibraryConfig{}, "/items/skill:test")
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), "LIBRARY_DISABLED")
}

func TestLibraryFiltersAndErrors(t *testing.T) {
	root := t.TempDir()
	cfg := config.LibraryConfig{Enabled: true, LocalDir: root, MediaBaseURL: "https://example.org/assets/"}
	require.NoError(t, os.Mkdir(filepath.Join(root, "_curated"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "_curated", "catalog_skills.json"), []byte(`{"items":[{"id":"skill:one","has_ab_image":true,"media":{"thumb":"a.png"}},{"id":"skill:two"}]}`), 0600))
	w := libraryRequest(cfg, "/items?ab_only=true&page_size=500")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"page_size":100`)
	require.Contains(t, w.Body.String(), `"total":1`)
	require.Contains(t, w.Body.String(), "https://example.org/assets/a.png")
	for _, tc := range []struct {
		path   string
		code   int
		reason string
	}{
		{"/items?tab=../bad", 400, "INVALID_LIBRARY_TAB"},
		{"/items/invalid", 400, "INVALID_LIBRARY_ID"},
		{"/items/skill:missing", 404, "LIBRARY_ITEM_NOT_FOUND"},
		{"/items/ad:missing", 503, "LIBRARY_UNAVAILABLE"},
	} {
		w = libraryRequest(cfg, tc.path)
		require.Equal(t, tc.code, w.Code)
		require.Contains(t, w.Body.String(), tc.reason)
		require.NotContains(t, w.Body.String(), root)
	}
}
