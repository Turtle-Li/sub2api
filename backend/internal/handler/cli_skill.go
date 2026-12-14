package handler

import (
	_ "embed"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed cli_skill.md
var cliSkillMarkdown string

func (h *CLIOAuthHandler) Skill(c *gin.Context) {
	const placeholder = "<SUB2_BASE_URL>"
	base := placeholder
	if resolved, ok := h.cliPublicBaseURL(c.Request.Context()); ok {
		base = resolved
	}
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("X-Sub2-Skill-Version", CLISkillVersion())
	c.Header("X-Sub2-CLI-Latest", h.latestCLIVersion())
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(strings.ReplaceAll(cliSkillMarkdown, placeholder, base)))
}
