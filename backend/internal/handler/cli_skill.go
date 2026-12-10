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
	front, api, err := h.configuredURLs(c.Request.Context())
	if api == "" {
		api = front
	}
	// A publicly cacheable command must not vary with request headers. Restrict
	// the authority to characters safe inside the example's shell quotes.
	if u, ok := cliBase(api); err == nil && ok && strings.Trim(u.Host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-:[]") == "" {
		base = u.Scheme + "://" + u.Host
	}
	c.Header("Cache-Control", "public, max-age=300")
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(strings.ReplaceAll(cliSkillMarkdown, placeholder, base)))
}
