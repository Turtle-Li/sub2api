package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCharacterCardRoutes(t *testing.T) {
	r := gin.New()
	registerTeamUserRoutes(r.Group("/api/v1"), handler.NewTeamWorkspaceHandler(nil, nil, nil, nil), nil, nil, nil, nil)
	for _, tc := range []struct{ method, path, name string }{
		{"GET", "/characters", "ListCharacterCards"},
		{"POST", "/characters/resolve", "ResolveCharacterCards"},
		{"POST", "/characters/assemble", "AssembleCharacterCard"},
		{"GET", "/da_cc_a/character-bundle", "GetCharacterCardBundle"},
		{"GET", "/da_cc_a", "GetDigitalAsset"},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, "/api/v1/assets"+tc.path, nil)
		// Match the production router including the static /characters sibling of /:public_id.
		ctx := gin.CreateTestContextOnly(w, r)
		ctx.Request = req
		r.HandleContext(ctx)
		require.Contains(t, ctx.HandlerName(), tc.name)
		require.Equal(t, http.StatusUnauthorized, w.Code)
	}
}
