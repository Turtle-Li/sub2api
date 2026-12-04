package outbox

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/gin-gonic/gin"
)

const AdminScope = "outbox:admin"

func (s *Store) RegisterAdmin(r gin.IRoutes, verify hmacauth.Verifier) {
	signed := verify.Authenticate(hmacauth.Policy{Service: config.BridgeService, Scope: AdminScope, RequireAssertion: true})
	for _, action := range []string{"replay", "compensate"} {
		r.POST("/ext-internal/v1/outbox/:id/"+action, signed, assertion.RequireFullAdmin(), func(c *gin.Context) {
			var input struct {
				LedgerChecked bool `json:"ledger_checked"`
			}
			id, err := strconv.ParseInt(c.Param("id"), 10, 64)
			if err != nil || id <= 0 || c.ShouldBindJSON(&input) != nil || !input.LedgerChecked {
				c.AbortWithStatusJSON(400, gin.H{"error": gin.H{"code": "LEDGER_CONFIRMATION_REQUIRED"}})
				return
			}
			if action == "replay" {
				err = s.Replay(c.Request.Context(), id)
			} else {
				err = s.Compensate(c.Request.Context(), id)
			}
			switch {
			case err == nil:
				c.Status(http.StatusNoContent)
			case errors.Is(err, ErrNotDeadLetter):
				c.AbortWithStatusJSON(409, gin.H{"error": gin.H{"code": "NOT_DEAD_LETTER"}})
			case errors.Is(err, ErrNoCompensator):
				c.AbortWithStatusJSON(409, gin.H{"error": gin.H{"code": "COMPENSATION_NOT_CONFIGURED"}})
			default:
				c.AbortWithStatusJSON(503, gin.H{"error": gin.H{"code": "OUTBOX_UNAVAILABLE"}})
			}
		})
	}
}
