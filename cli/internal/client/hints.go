package client

import (
	"net/http"
	"strconv"
	"strings"
)

// ServerHints belong to the actual authenticated request, never the environment.
type ServerHints struct {
	Origin, Latest, MinVersion, SkillVersion string
	SkillRevision, SkillMinRevision          int
}

func ParseRevision(raw string) int {
	if raw == "" || strings.Trim(raw, "0123456789") != "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return n
}

func ParseHints(origin string, h http.Header) ServerHints {
	return ServerHints{
		Origin:           origin,
		Latest:           firstHeaderValue(h, "X-TTAI-CLI-Latest", "X-Sub2-CLI-Latest"),
		MinVersion:       firstHeaderValue(h, "X-TTAI-CLI-Min-Version", "X-Sub2-CLI-Min-Version"),
		SkillVersion:     firstHeaderValue(h, "X-TTAI-Skill-Version", "X-Sub2-Skill-Version"),
		SkillRevision:    ParseRevision(h.Get("X-TTAI-Skill-Revision")),
		SkillMinRevision: ParseRevision(h.Get("X-TTAI-Skill-Min-Revision")),
	}
}
