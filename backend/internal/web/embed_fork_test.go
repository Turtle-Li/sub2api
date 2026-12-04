//go:build embed

package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedFrontendDoesNotServeSPAForBareInternal(t *testing.T) {
	frontend, err := NewFrontendServer(&mockSettingsProvider{})
	require.NoError(t, err)
	for name, handler := range map[string]gin.HandlerFunc{"settings injection": frontend.Middleware(), "legacy": ServeEmbeddedFrontend()} {
		t.Run(name, func(t *testing.T) {
			r := gin.New()
			r.Use(handler)
			for _, path := range []string{"/internal", "/internal/v1", "/internal/v1/auth/introspect"} {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
				require.Equal(t, http.StatusNotFound, w.Code, path)
				require.NotContains(t, w.Body.String(), "<!doctype html>")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/internal-help", nil))
			require.Equal(t, http.StatusOK, w.Code)
		})
	}
}
