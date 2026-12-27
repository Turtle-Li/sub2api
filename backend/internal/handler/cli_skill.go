package handler

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

//go:embed cli_skill.md
var cliSkillMarkdown string

//go:embed cli_skill_revisions.json
var cliSkillRevisionsJSON []byte

//go:embed cli_skill_topics/*.md
var cliSkillTopicsFS embed.FS

var cliSkillTopics = []string{"director", "media", "digital_human", "audio", "canvas", "tools", "library", "breakdown", "characters"}

type cliSkillRevision struct {
	Revision       int    `json:"revision"`
	TemplateSHA256 string `json:"template_sha256"`
	Summary        string `json:"summary"`
	Breaking       bool   `json:"breaking"`
}

type cliSkillLedger struct {
	MinRevision int                `json:"min_revision"`
	Revisions   []cliSkillRevision `json:"revisions"`
}

var cliSkillHistory = func() cliSkillLedger {
	var ledger cliSkillLedger
	if err := json.Unmarshal(cliSkillRevisionsJSON, &ledger); err != nil || len(ledger.Revisions) == 0 {
		panic("invalid embedded CLI skill revision ledger")
	}
	return ledger
}()

var latestCLISkill = cliSkillHistory.Revisions[len(cliSkillHistory.Revisions)-1]

const (
	defaultCLISkillCacheTTL      = 30 * time.Second
	defaultCLISkillErrorRetryTTL = 5 * time.Second
)

type cliSkillSite struct {
	baseURL string
	brand   string
}

type cliSkillSnapshot struct {
	site        cliSkillSite
	cfgFrontend string
	mainBody    []byte
	mainDigest  string
	mainVersion string
}

type cliSkillSiteCache struct {
	mu         sync.Mutex
	ttl        time.Duration
	valid      bool
	expiresAt  time.Time
	snap       cliSkillSnapshot
	refreshing bool
	waitCh     chan struct{}
}

func (h *CLIOAuthHandler) invalidateSkillCache() {
	h.skillCache.mu.Lock()
	h.skillCache.valid = false
	h.skillCache.expiresAt = time.Time{}
	h.skillCache.snap = cliSkillSnapshot{}
	h.skillCache.mu.Unlock()
}

func (h *CLIOAuthHandler) resolveSkillSnapshot(ctx context.Context) (cliSkillSnapshot, error) {
	cfgFrontend := ""
	if h.cfg != nil {
		cfgFrontend = h.cfg.Server.FrontendURL
	}
	for {
		now := time.Now()
		h.skillCache.mu.Lock()
		ttl := h.skillCache.ttl
		if ttl <= 0 {
			ttl = defaultCLISkillCacheTTL
		}
		if h.skillCache.valid && h.skillCache.snap.cfgFrontend == cfgFrontend && (h.settings == nil || now.Before(h.skillCache.expiresAt)) {
			snap := h.skillCache.snap
			h.skillCache.mu.Unlock()
			return snap, nil
		}
		if h.skillCache.refreshing {
			wait := h.skillCache.waitCh
			hasLastGood := h.skillCache.valid
			lastGood := h.skillCache.snap
			h.skillCache.mu.Unlock()
			if hasLastGood {
				return lastGood, nil
			}
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return cliSkillSnapshot{}, ctx.Err()
			}
		}
		h.skillCache.refreshing = true
		wait := make(chan struct{})
		h.skillCache.waitCh = wait
		h.skillCache.mu.Unlock()

		var (
			site cliSkillSite
			err  error
			snap cliSkillSnapshot
		)
		completed := false
		func() {
			defer func() {
				if !completed {
					h.skillCache.mu.Lock()
					h.skillCache.refreshing = false
					close(wait)
					h.skillCache.waitCh = nil
					h.skillCache.mu.Unlock()
				}
			}()
			site, err = h.loadSkillSite(ctx, cfgFrontend)
			if err == nil {
				body, digest := site.render(cliSkillMarkdown)
				snap = cliSkillSnapshot{
					site:        site,
					cfgFrontend: cfgFrontend,
					mainBody:    body,
					mainDigest:  digest,
					mainVersion: digest[:12],
				}
			}
			h.skillCache.mu.Lock()
			h.skillCache.refreshing = false
			close(wait)
			h.skillCache.waitCh = nil
			completed = true
			if err == nil {
				h.skillCache.valid = true
				h.skillCache.snap = snap
				h.skillCache.expiresAt = time.Now().Add(ttl)
			} else if h.skillCache.valid {
				snap = h.skillCache.snap
				h.skillCache.expiresAt = time.Now().Add(defaultCLISkillErrorRetryTTL)
				err = nil
			}
			h.skillCache.mu.Unlock()
		}()
		if err == nil {
			return snap, nil
		}
		return cliSkillSnapshot{}, err
	}
}

// Resolve the public rendering inputs in one settings read, independent of request headers.
func (h *CLIOAuthHandler) loadSkillSite(ctx context.Context, cfgFrontend string) (cliSkillSite, error) {
	site := cliSkillSite{baseURL: cfgFrontend, brand: defaultCLIBrandName}
	if h.settings != nil {
		values, err := h.settings.GetSettingsValues(ctx, []string{service.SettingKeyFrontendURL, service.SettingKeyAPIBaseURL, service.SettingKeySiteName})
		if err != nil {
			return cliSkillSite{}, err
		}
		if api := values[service.SettingKeyAPIBaseURL]; api != "" {
			site.baseURL = api
		} else if front := strings.TrimSpace(values[service.SettingKeyFrontendURL]); front != "" {
			site.baseURL = front
		}
		if name := cliSiteName(values[service.SettingKeySiteName]); name != "" && !strings.ContainsAny(name, "\r\n\t\x00") {
			site.brand = name
		}
	}
	site.baseURL, _ = cliPublicOrigin(site.baseURL)
	return site, nil
}

func (site cliSkillSite) render(template string) ([]byte, string) {
	if site.baseURL != "" {
		template = strings.ReplaceAll(template, "<TTAPI_BASE_URL>", site.baseURL)
		template = strings.ReplaceAll(template, "<TTAI_BASE_URL>", site.baseURL)
	}
	if site.brand != defaultCLIBrandName {
		template = strings.Replace(template, "# TTAPI ", "# "+site.brand+" ", 1)
		if before, rest, ok := strings.Cut(template, "\ndescription: "); ok {
			desc, after, _ := strings.Cut(rest, "\n")
			desc = strings.Replace(desc, "登录 TTAPI 创作工作台", "登录 "+site.brand+" 创作工作台", 1)
			// A colon or comment in a site name must not change the YAML structure.
			if strings.Contains(desc, ": ") || strings.Contains(desc, " #") {
				desc = strconv.Quote(desc)
			}
			template = before + "\ndescription: " + desc + "\n" + after
		}
	}
	body := []byte(template)
	sum := sha256.Sum256(body)
	return body, hex.EncodeToString(sum[:])
}

func (h *CLIOAuthHandler) Skill(c *gin.Context) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	topic := query.Get("topic")
	if err != nil || len(query["topic"]) > 1 || (topic != "" && !slices.Contains(cliSkillTopics, topic)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "INVALID_SKILL_TOPIC", "message": "Expected one of: " + strings.Join(cliSkillTopics, ", ")})
		return
	}
	snap, err := h.resolveSkillSnapshot(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "CLI_SKILL_UNAVAILABLE", "message": "CLI skill document is temporarily unavailable"})
		return
	}
	body, digest := snap.mainBody, snap.mainDigest
	if topic != "" {
		raw, err := cliSkillTopicsFS.ReadFile("cli_skill_topics/" + topic + ".md")
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		body, digest = snap.site.render(string(raw))
	}
	etag := `"` + digest + `"`
	c.Header("ETag", etag)
	c.Header("Cache-Control", "public, max-age=60")
	c.Header("X-Content-Type-Options", "nosniff")
	setCLIVersionResponseHeaders(c, h.latestCLIVersion(), "", snap.mainVersion)
	for _, line := range c.Request.Header.Values("If-None-Match") {
		if strings.TrimSpace(line) == "*" {
			c.Status(http.StatusNotModified)
			return
		}
		for candidate := range strings.SplitSeq(line, ",") {
			if strings.TrimPrefix(strings.TrimSpace(candidate), "W/") == etag {
				c.Status(http.StatusNotModified)
				return
			}
		}
	}
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", body)
}
