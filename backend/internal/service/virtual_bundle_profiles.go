package service

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	BundleOpenAIList    = "openai_list"
	BundleCodexManifest = "codex_manifest"
)

var (
	ErrBundleProfile              = infraerrors.BadRequest("BUNDLE_CLIENT_PROFILE_INVALID", "A client rule needs a specific, non-empty matcher and a valid filter policy")
	ErrBundleBuiltinProfileDelete = infraerrors.BadRequest("BUILTIN_PROFILE_CANNOT_DELETE", "Built-in profiles can be reset, not deleted")
	ErrBundleProfileNotFound      = infraerrors.NotFound("BUNDLE_CLIENT_PROFILE_NOT_FOUND", "Client profile was not found")
	bundleProfileCode             = regexp.MustCompile(`^[a-z][a-z0-9_\-]{0,63}$`)
	bundleHeaderToken             = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)
)

type BundleProfileMatch struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type BundleMatchRules struct {
	Paths       []string             `json:"paths"`
	Query       []BundleProfileMatch `json:"query_params"`
	UserAgents  []string             `json:"user_agent_prefixes"`
	Originators []string             `json:"originator_values"`
	Headers     []BundleProfileMatch `json:"header_equals"`
}

type BundleFilterPolicy struct {
	Capabilities []string `json:"allowed_capabilities"`
	Protocols    []string `json:"allowed_protocols"`
	Include      []string `json:"model_include_patterns"`
	Exclude      []string `json:"model_exclude_patterns"`
	Format       string   `json:"response_format"`
}

type BundleClientProfile struct {
	ID          int64              `json:"id"`
	Code        string             `json:"code"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Enabled     bool               `json:"enabled"`
	Builtin     bool               `json:"is_builtin"`
	Priority    int                `json:"priority"`
	Match       BundleMatchRules   `json:"match_rules"`
	Filter      BundleFilterPolicy `json:"filter_policy"`
	Revision    int64              `json:"revision"`
}

func (p BundleClientProfile) Validate() error {
	if !bundleProfileCode.MatchString(p.Code) || strings.TrimSpace(p.Name) == "" || len(p.Name) > 128 || p.Priority < 0 || p.Priority > 100000 {
		return ErrBundleProfile
	}
	m := p.Match
	total := len(m.Paths) + len(m.Query) + len(m.UserAgents) + len(m.Originators) + len(m.Headers)
	if total == 0 || total > 64 {
		return ErrBundleProfile
	}
	for _, path := range m.Paths {
		if path != "/backend-api/codex/models" {
			return ErrBundleProfile
		} // The generic directory path is not a client identity.
	}
	for _, prefix := range m.UserAgents {
		if len(prefix) < 3 || len(prefix) > 256 || strings.TrimSpace(prefix) != prefix || strings.ContainsAny(prefix, "*\r\n") ||
			slices.Contains([]string{"mozilla", "mozilla/", "curl", "curl/", "python", "python/", "anthropic", "anthropic/", "openai", "openai/"}, strings.ToLower(prefix)) {
			return ErrBundleProfile
		}
	}
	for _, origin := range m.Originators {
		if !bundleHeaderToken.MatchString(origin) || len(origin) > 128 || strings.Contains(origin, "*") {
			return ErrBundleProfile
		}
	}
	for _, q := range m.Query {
		if slices.Contains([]string{"format", "scope", "capability", "client_profile"}, strings.ToLower(q.Key)) {
			return ErrBundleProfile
		}
		if !bundleHeaderToken.MatchString(q.Key) || strings.Contains(q.Key, "*") || strings.TrimSpace(q.Value) == "" || len(q.Value) > 256 {
			return ErrBundleProfile
		}
	}
	for _, h := range m.Headers {
		if !bundleHeaderToken.MatchString(h.Key) || strings.Contains(h.Key, "*") || strings.TrimSpace(h.Value) == "" || len(h.Value) > 256 {
			return ErrBundleProfile
		}
		// Matchers are OR-ed, so accepting these even alongside a strong
		// matcher would misclassify ordinary SDK traffic (or store a secret).
		switch strings.ToLower(h.Key) {
		case "anthropic-version", "anthropic-beta", "accept", "content-type", "authorization", "proxy-authorization", "x-api-key", "api-key", "cookie", "user-agent":
			return ErrBundleProfile
		}
	}
	f := p.Filter
	if f.Format != BundleOpenAIList && f.Format != BundleCodexManifest {
		return ErrBundleProfile
	}
	for _, c := range f.Capabilities {
		if !slices.Contains(bundleCapabilities, c) {
			return ErrBundleProfile
		}
	}
	for _, protocol := range f.Protocols {
		if _, ok := bundleEndpoints[protocol]; !ok && protocol != "audio_music" {
			return ErrBundleProfile
		}
	}
	if len(f.Include)+len(f.Exclude) > 100 {
		return ErrBundleProfile
	}
	for _, patterns := range [][]string{f.Include, f.Exclude} {
		for _, pattern := range patterns {
			if strings.TrimSpace(pattern) != pattern || pattern == "" || len(pattern) > 128 {
				return ErrBundleProfile
			}
		}
	}
	return nil
}

func DefaultBundleClientProfile(code string) (BundleClientProfile, bool) {
	p := BundleClientProfile{Code: code, Builtin: true, Enabled: true, Filter: BundleFilterPolicy{Capabilities: []string{"chat"}, Format: BundleOpenAIList}}
	switch code {
	case "codex":
		p.Name, p.Priority = "Codex CLI / IDE", 10
		p.Description = "自动识别官方 Codex 客户端及 /backend-api/codex/models，仅展示兼容 Responses 协议的对话与编程模型，隐藏媒体模型。"
		p.Match = BundleMatchRules{Paths: []string{"/backend-api/codex/models"}, UserAgents: []string{"codex_cli_rs/", "codex_vscode/", "codex-tui/", "codex/"}, Originators: []string{"codex_cli_rs", "codex_vscode"}}
		p.Filter.Protocols = []string{"responses"}
		p.Filter.Format = BundleCodexManifest
	case "claude_code":
		p.Name, p.Priority = "Claude Code", 20
		p.Description = "通过严格 claude-cli UA 识别 Claude Code 客户端，仅展示兼容 Anthropic Messages 协议的对话模型，不误伤普通 Anthropic SDK。"
		p.Match.UserAgents = []string{"claude-cli/"}
		p.Filter.Protocols = []string{"messages"}
	case "cursor_ide":
		p.Name, p.Priority, p.Enabled = "Cursor / 对话 IDE 示例", 40, false
		p.Description = "默认禁用的可扩展规则示例：启用后在 Cursor 中拉取模型仅展示对话模型，不影响通过 Skill 调媒体 API。"
		p.Match.UserAgents = []string{"Cursor/"}
		p.Filter.Protocols = []string{"chat_completions", "responses", "messages"}
	default:
		return BundleClientProfile{}, false
	}
	p.NormalizeArrays()
	return p, true
}

func (p *BundleClientProfile) NormalizeArrays() {
	for _, arr := range []*[]string{&p.Match.Paths, &p.Match.UserAgents, &p.Match.Originators, &p.Filter.Capabilities, &p.Filter.Protocols, &p.Filter.Include, &p.Filter.Exclude} {
		if *arr == nil {
			*arr = []string{}
		}
	}
	for _, arr := range []*[]BundleProfileMatch{&p.Match.Query, &p.Match.Headers} {
		if *arr == nil {
			*arr = []BundleProfileMatch{}
		}
	}
}

type BundleClientInput struct {
	Path       string
	Query      url.Values
	UserAgent  string
	Originator string
	Headers    http.Header
}

type BundleClientSelection struct {
	Matched      *BundleClientProfile `json:"matched_profile"`
	Code         string               `json:"matched_profile_code"`
	Name         string               `json:"matched_profile_name"`
	Reason       string               `json:"reason"`
	Format       string               `json:"response_format"`
	Scope        string               `json:"explicit_scope"`
	Capabilities []string             `json:"explicit_capabilities,omitempty"`
}

func SelectBundleClient(profiles []BundleClientProfile, in BundleClientInput) BundleClientSelection {
	s := BundleClientSelection{Format: BundleOpenAIList, Reason: "no_match"}
	profiles = slices.Clone(profiles)
	slices.SortFunc(profiles, func(a, b BundleClientProfile) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	requested := in.Query.Get("client_profile")
	if strings.EqualFold(in.Query.Get("scope"), "all") || strings.EqualFold(in.Headers.Get("X-Sub2-Client-Scope"), "all") {
		s.Scope, s.Reason = "all", "explicit_scope"
	} else if values, ok := in.Query["capability"]; ok {
		s.Scope, s.Reason, s.Capabilities = "capability", "explicit_capability", []string{}
		for _, val := range values {
			for _, c := range strings.Split(val, ",") {
				c = strings.TrimSpace(c)
				if slices.Contains(bundleCapabilities, c) && !slices.Contains(s.Capabilities, c) {
					s.Capabilities = append(s.Capabilities, c)
				}
			}
		}
		slices.Sort(s.Capabilities)
	} else {
		for _, p := range profiles {
			if !p.Enabled || p.Validate() != nil {
				continue
			}
			reason := ""
			if requested != "" {
				if p.Code == requested {
					reason = "explicit_client_profile"
				}
			} else {
				reason = p.Match.reason(in)
			}
			if reason != "" {
				s.Matched = &p
				s.Code, s.Name, s.Reason, s.Format = p.Code, p.Name, reason, p.Filter.Format
				break
			}
		}
	}
	switch {
	case in.Query.Get("format") == "openai" || in.Query.Get("format") == BundleOpenAIList:
		s.Format = BundleOpenAIList
	case in.Query.Get("format") == "codex" || in.Path == "/backend-api/codex/models":
		s.Format = BundleCodexManifest
	}
	return s
}

func (m BundleMatchRules) reason(in BundleClientInput) string {
	if slices.Contains(m.Paths, in.Path) {
		return "path"
	}
	for _, q := range m.Query {
		if in.Query.Get(q.Key) == q.Value {
			return "query_param"
		}
	}
	for _, prefix := range m.UserAgents {
		if strings.HasPrefix(in.UserAgent, prefix) {
			return "user_agent_prefix"
		}
	}
	if slices.Contains(m.Originators, in.Originator) {
		return "originator"
	}
	for _, h := range m.Headers {
		if in.Headers.Get(h.Key) == h.Value {
			return "header_equals"
		}
	}
	return ""
}

type BundleCatalogModel struct {
	ID           string   `json:"id"`
	Object       string   `json:"object"`
	OwnedBy      string   `json:"owned_by"`
	Capabilities []string `json:"capabilities"`
	Protocols    []string `json:"protocols"`
	Endpoints    []string `json:"endpoints"`
	Modalities   []string `json:"modalities"`
}

func FilterBundleCatalog(models []BundleCatalogModel, s BundleClientSelection) []BundleCatalogModel {
	out := make([]BundleCatalogModel, 0, len(models))
	for _, m := range models {
		if s.Scope == "capability" && !bundleIntersects(m.Capabilities, s.Capabilities) {
			continue
		}
		if p := s.Matched; p != nil && s.Scope == "" {
			f := p.Filter
			if len(f.Capabilities) > 0 && !bundleIntersects(m.Capabilities, f.Capabilities) || len(f.Protocols) > 0 && !bundleIntersects(m.Protocols, f.Protocols) ||
				len(f.Include) > 0 && !bundleModelMatches(f.Include, m.ID) || bundleModelMatches(f.Exclude, m.ID) {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

func bundleIntersects(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

func bundleModelMatches(patterns []string, id string) bool {
	for _, pattern := range patterns {
		// A star can span slashes in vendor/model identifiers, unlike path.Match.
		pieces := strings.Split(pattern, "*")
		if len(pieces) == 1 {
			if id == pattern {
				return true
			}
			continue
		}
		left, ok := strings.CutPrefix(id, pieces[0])
		if !ok {
			continue
		}
		left, ok = strings.CutSuffix(left, pieces[len(pieces)-1])
		if !ok {
			continue
		}
		for _, middle := range pieces[1 : len(pieces)-1] {
			i := strings.Index(left, middle)
			if i < 0 {
				ok = false
				break
			}
			left = left[i+len(middle):]
		}
		if ok {
			return true
		}
	}
	return false
}

// Serialize one typed envelope before hashing, rather than concatenating
// variable-length fields, so scopes and credentials cannot alias each other.
func BundleETag(entry, user, key int64, graphRevision, profileRevision, policyRevision string, scopes []string, team *APIKeyTeamSnapshot, selection BundleClientSelection, models []BundleCatalogModel, body []byte) string {
	encoded, _ := json.Marshal([]any{entry, user, key, graphRevision, profileRevision, policyRevision, scopes, team, selection, models, body})
	return fmt.Sprintf(`"%x"`, sha256.Sum256(encoded))
}
