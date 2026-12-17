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
	const placeholder = "<TTAI_BASE_URL>"
	base := placeholder
	if resolved, ok := h.cliPublicBaseURL(c.Request.Context()); ok {
		base = resolved
	}
	rendered := strings.ReplaceAll(cliSkillMarkdown, placeholder, base)
	if brand := h.cliBrandName(c.Request.Context()); brand != "" && brand != defaultCLIBrandName {
		rendered = strings.Replace(rendered, "# TTAI Creative CLI Agent Skill", "# "+brand+" Creative CLI Agent Skill", 1)
		rendered = strings.Replace(rendered, "登录 TTAI 创作工作台", "登录 "+brand+" 创作工作台", 1)
	}
	c.Header("Cache-Control", "public, max-age=300")
	setCLIVersionResponseHeaders(c, h.latestCLIVersion(), "", CLISkillVersion())
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(rendered))
}
