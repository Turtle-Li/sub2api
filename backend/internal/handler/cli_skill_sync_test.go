package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func skillDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func checkSkillFrontmatter(t *testing.T, body string) string {
	t.Helper()
	require.True(t, strings.HasPrefix(body, "---\n"))
	header, _, ok := strings.Cut(body[4:], "\n---\n")
	require.True(t, ok)
	var fm struct {
		Name        string
		Description string
		Metadata    map[string]any
	}
	require.NoError(t, yaml.Unmarshal([]byte(header), &fm))
	require.Equal(t, "ttapi-creative", fm.Name)
	require.Equal(t, strconv.Itoa(latestCLISkill.Revision), fm.Metadata["skill_revision"])
	require.Equal(t, "2.2.3", fm.Metadata["min_cli_version"])
	return fm.Description
}

func TestCLISkillRevisionLedger(t *testing.T) {
	require.NotEmpty(t, cliSkillHistory.Revisions)
	require.Positive(t, cliSkillHistory.MinRevision)
	require.LessOrEqual(t, cliSkillHistory.MinRevision, latestCLISkill.Revision)
	prev := 0
	for _, entry := range cliSkillHistory.Revisions {
		require.Greater(t, entry.Revision, prev)
		require.Regexp(t, `^[a-f0-9]{64}$`, entry.TemplateSHA256)
		require.NotEmpty(t, strings.TrimSpace(entry.Summary))
		prev = entry.Revision
	}
	require.Equal(t, 1, cliSkillHistory.Revisions[0].Revision)
	require.Equal(t, "b7fae0a644316e97d458a266d171d38ad89ca2ba992c00733f21b02dd3e4b650", cliSkillHistory.Revisions[0].TemplateSHA256)
	require.Equal(t, 2, cliSkillHistory.Revisions[1].Revision)
	require.Equal(t, "569324de93357b794e189a513bd2396c61ca15005eea710bc4db8b0f24f13212", cliSkillHistory.Revisions[1].TemplateSHA256)
	body, err := os.ReadFile("cli_skill.md")
	require.NoError(t, err)
	require.Equal(t, cliSkillMarkdown, string(body))
	require.Equal(t, skillDigest(body), latestCLISkill.TemplateSHA256)
	require.Contains(t, checkSkillFrontmatter(t, cliSkillMarkdown), "登录 TTAPI 创作工作台")
	lines := len(strings.Split(strings.TrimSuffix(cliSkillMarkdown, "\n"), "\n"))
	require.GreaterOrEqual(t, lines, 80)
	require.LessOrEqual(t, lines, 120)
	require.NotContains(t, strings.ToLower(cliSkillMarkdown), "sub2")
	require.Equal(t, []string{"director", "media", "digital_human", "audio", "canvas", "tools", "library", "breakdown", "characters"}, cliSkillTopics)
	entries, err := cliSkillTopicsFS.ReadDir("cli_skill_topics")
	require.NoError(t, err)
	require.Len(t, entries, len(cliSkillTopics))
	for _, topic := range cliSkillTopics {
		doc, err := cliSkillTopicsFS.ReadFile("cli_skill_topics/" + topic + ".md")
		require.NoError(t, err)
		require.NotEmpty(t, doc)
		require.NotContains(t, strings.ToLower(string(doc)), "sub2", topic)
		if topic == "canvas" {
			blocks := strings.Split(string(doc), "```json\n")
			require.Len(t, blocks, 3)
			for _, block := range blocks[1:] {
				template, _, found := strings.Cut(block, "\n```")
				require.True(t, found && json.Valid([]byte(template)), template)
			}
		}
	}
}

func skillTestRouterWithHandler(t *testing.T, repo service.SettingRepository) (*gin.Engine, *CLIOAuthHandler) {
	t.Helper()
	t.Setenv("TTAPI_CLI_DIST_DIR", t.TempDir())
	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://studio.example.com"
	settings := service.NewSettingService(repo, cfg)
	caps := service.NewCreativeCapabilityService(settings, nil, nil, nil, cfg, nil)
	h := NewCLIOAuthHandler(nil, caps, settings, cfg)
	r := gin.New()
	r.GET("/cli/skill.md", h.Skill)
	r.GET("/api/v1/cli/skill.md", h.Skill)
	r.GET("/cli/manifest.json", h.Manifest)
	g := r.Group("/api/v1/cli/v1", h.CLIVersionHeaders())
	g.GET("/probe", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	g.GET("/capabilities", func(c *gin.Context) {
		c.Set("cli_oauth_principal", &service.CLIPrincipal{User: &service.User{ID: 42}})
		h.Capabilities(c)
	})
	return r, h
}

func skillTestRouter(t *testing.T, values map[string]string) *gin.Engine {
	r, _ := skillTestRouterWithHandler(t, &cliBrandingSettingRepoStub{values: values})
	return r
}

func skillRequest(r http.Handler, path string, tags ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, tag := range tags {
		req.Header.Add("If-None-Match", tag)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func checkSkillHeaders(t *testing.T, w *httptest.ResponseRecorder, version string) {
	t.Helper()
	require.Equal(t, CLILatestVersionFallback, w.Header().Get("X-TTAPI-CLI-Latest"))
	require.Equal(t, version, w.Header().Get("X-TTAPI-Skill-Version"))
	require.Equal(t, "16", w.Header().Get("X-TTAPI-Skill-Revision"))
	require.Equal(t, "1", w.Header().Get("X-TTAPI-Skill-Min-Revision"))
	require.Empty(t, w.Header().Get("X-TTAI-Skill-Version"))
	require.Empty(t, w.Header().Get("X-Sub2-Skill-Version"))
	require.Empty(t, w.Header().Get("X-Sub2-CLI-Latest"))
}

func TestCLISkillRenderedVersionAcrossEndpoints(t *testing.T) {
	values := map[string]string{}
	r, h := skillTestRouterWithHandler(t, &cliBrandingSettingRepoStub{values: values})
	var lastETag, lastVersion string
	for _, tc := range []struct{ brand, base string }{
		{"TTAPI", "https://studio.example.com"},
		{"Studio: #1", "https://studio.example.com"},
		{"Studio: #1", "https://api.example.com"},
	} {
		values[service.SettingKeySiteName] = tc.brand
		values[service.SettingKeyAPIBaseURL] = tc.base + "/v1"
		h.invalidateSkillCache()
		main := skillRequest(r, "/cli/skill.md", lastETag)
		require.Equal(t, http.StatusOK, main.Code)
		require.Contains(t, main.Body.String(), "# "+tc.brand+" Creative CLI Agent Skill")
		require.Contains(t, checkSkillFrontmatter(t, main.Body.String()), "登录 "+tc.brand+" 创作工作台")
		require.Contains(t, main.Body.String(), tc.base+"/cli/install.sh")
		require.NotContains(t, main.Body.String(), "<TTAPI_BASE_URL>")
		digest := skillDigest(main.Body.Bytes())
		version := digest[:12]
		require.NotEqual(t, lastVersion, version)
		require.Equal(t, strconv.Quote(digest), main.Header().Get("ETag"))
		lastETag, lastVersion = main.Header().Get("ETag"), version
		checkSkillHeaders(t, main, version)

		manifest := skillRequest(r, "/cli/manifest.json")
		require.Equal(t, http.StatusOK, manifest.Code)
		checkSkillHeaders(t, manifest, version)
		var m cliPublicManifest
		require.NoError(t, json.Unmarshal(manifest.Body.Bytes(), &m))
		require.Equal(t, version, m.SkillVersion)
		require.Equal(t, 16, m.SkillRevision)
		require.Equal(t, 1, m.SkillMinRevision)
		require.Equal(t, latestCLISkill.Summary, m.SkillSummary)
		require.Equal(t, cliSkillTopics, m.SkillTopics)
		require.Equal(t, tc.base+"/cli/skill.md", m.SkillURL)

		probe := skillRequest(r, "/api/v1/cli/v1/probe")
		require.Equal(t, http.StatusNoContent, probe.Code)
		checkSkillHeaders(t, probe, version)
		require.Equal(t, "2.2.3", probe.Header().Get("X-TTAPI-CLI-Min-Version"))
		caps := skillRequest(r, "/api/v1/cli/v1/capabilities?module=canvas&detail=compact")
		require.Equal(t, http.StatusOK, caps.Code, caps.Body.String())
		checkSkillHeaders(t, caps, version)
		var envelope struct {
			Data struct {
				Skill struct {
					Version, Summary, URL string
					Revision              int
					MinRevision           int    `json:"min_revision"`
					GuideCommand          string `json:"guide_command"`
					Topics                []string
					AgentPolicy           struct {
						Revision int
						Rules    []string
					} `json:"agent_policy"`
					Notices []any
				}
			}
		}
		require.NoError(t, json.Unmarshal(caps.Body.Bytes(), &envelope))
		s := envelope.Data.Skill
		require.Equal(t, version, s.Version)
		require.Equal(t, m.SkillRevision, s.Revision)
		require.Equal(t, m.SkillMinRevision, s.MinRevision)
		require.Equal(t, m.SkillSummary, s.Summary)
		require.Equal(t, m.SkillURL, s.URL)
		require.Equal(t, "ttapi guide", s.GuideCommand)
		require.Equal(t, cliSkillTopics, s.Topics)
		require.Equal(t, s.Revision, s.AgentPolicy.Revision)
		require.NotEmpty(t, s.AgentPolicy.Rules)
		require.LessOrEqual(t, len(s.AgentPolicy.Rules), 8)
		require.Contains(t, s.AgentPolicy.Rules[0], "ttapi update --json")
		require.Contains(t, s.AgentPolicy.Rules[0], "CLI_UPDATE_REQUIRED")
		require.Contains(t, strings.Join(s.AgentPolicy.Rules, "\n"), "ttapi guide --topic digital_human")
		require.Equal(t, []any{}, s.Notices)
	}
}

func TestCLISkillTopicAndConditionalGET(t *testing.T) {
	r := skillTestRouter(t, map[string]string{service.SettingKeySiteName: "My Studio"})
	main := skillRequest(r, "/cli/skill.md")
	version := skillDigest(main.Body.Bytes())[:12]
	for _, topic := range []string{"", "director", "media", "digital_human", "audio", "canvas", "tools", "library", "breakdown"} {
		t.Run("topic="+topic, func(t *testing.T) {
			path := "/api/v1/cli/skill.md?topic=" + topic
			w := skillRequest(r, path, `"stale,*,tag"`)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, "text/markdown; charset=utf-8", w.Header().Get("Content-Type"))
			if topic == "" {
				require.Equal(t, main.Body.String(), w.Body.String())
			} else {
				template, err := cliSkillTopicsFS.ReadFile("cli_skill_topics/" + topic + ".md")
				require.NoError(t, err)
				require.Equal(t, strings.Replace(string(template), "# TTAPI ", "# My Studio ", 1), w.Body.String())
				require.NotEqual(t, main.Header().Get("ETag"), w.Header().Get("ETag"))
			}
			etag := strconv.Quote(skillDigest(w.Body.Bytes()))
			check := func(w *httptest.ResponseRecorder) {
				t.Helper()
				checkSkillHeaders(t, w, version)
				require.Equal(t, etag, w.Header().Get("ETag"))
				require.Equal(t, "public, max-age=60", w.Header().Get("Cache-Control"))
				require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
			}
			check(w)
			for _, tags := range [][]string{{etag}, {"W/" + etag}, {`"old", W/` + etag + `, "other"`}, {`"old"`, etag}, {"*"}} {
				cached := skillRequest(r, path, tags...)
				require.Equal(t, http.StatusNotModified, cached.Code, tags)
				require.Empty(t, cached.Body.Bytes())
				check(cached)
			}
		})
	}
	for _, topic := range []string{"unknown", "Media", "..%2Fdirector", "canvas.md", "%20", "%zz", "media&topic=audio"} {
		w := skillRequest(r, "/cli/skill.md?topic="+topic, "*")
		require.Equal(t, http.StatusBadRequest, w.Code)
		var payload map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, "INVALID_SKILL_TOPIC", payload["error"])
		require.NotEmpty(t, payload["message"])
	}
	req := httptest.NewRequest(http.MethodGet, "/cli/skill.md", nil)
	req.Header.Set("X-Sub2-CLI-Version", "1.0.0")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, version, w.Header().Get("X-Sub2-Skill-Version"))
	require.Equal(t, CLILatestVersionFallback, w.Header().Get("X-Sub2-CLI-Latest"))
}

func TestCLIDistManifestCache(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	stamp := time.Unix(1700000000, 0)
	write := func(dir, body string, when time.Time) {
		t.Helper()
		path := filepath.Join(dir, "manifest.json")
		require.NoError(t, os.WriteFile(path, []byte(body), 0600))
		require.NoError(t, os.Chtimes(path, when, when))
	}
	write(dir, `{"version":"1"}`, stamp)
	a := readCLIDistManifest(dir)
	require.NotNil(t, a)
	require.Equal(t, "1", a.Version)
	require.Same(t, a, readCLIDistManifest(dir))
	write(dir, `{"version":"2"}`, stamp.Add(time.Second))
	require.Equal(t, "2", readCLIDistManifest(dir).Version)
	write(dir, `{"version":"33"}`, stamp.Add(time.Second))
	require.Equal(t, "33", readCLIDistManifest(dir).Version)
	write(other, `{"version":"44"}`, stamp.Add(time.Second))
	var wg sync.WaitGroup
	for path, want := range map[string]string{dir: "33", other: "44"} {
		wg.Go(func() {
			for range 10 {
				if got := readCLIDistManifest(path); got == nil || got.Version != want {
					t.Errorf("manifest for %s: got %+v, want version %s", path, got, want)
				}
			}
		})
	}
	wg.Wait()
	write(dir, "{", stamp)
	require.Nil(t, readCLIDistManifest(dir))
	require.NoError(t, os.Remove(filepath.Join(dir, "manifest.json")))
	require.Nil(t, readCLIDistManifest(dir))
}

type countingSkillSettingRepoStub struct {
	*cliBrandingSettingRepoStub
	calls   atomic.Int32
	failErr atomic.Value
}

func (s *countingSkillSettingRepoStub) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	s.calls.Add(1)
	if v := s.failErr.Load(); v != nil {
		if err, ok := v.(error); ok && err != nil {
			return nil, err
		}
	}
	return s.cliBrandingSettingRepoStub.GetMultiple(ctx, keys)
}

func TestCLISkillSiteCacheAndDBFailure(t *testing.T) {
	t.Run("cold start DB error returns 503 and skips skill headers instead of placeholder", func(t *testing.T) {
		repo := &countingSkillSettingRepoStub{
			cliBrandingSettingRepoStub: &cliBrandingSettingRepoStub{values: map[string]string{}},
		}
		repo.failErr.Store(errors.New("db down"))
		r, _ := skillTestRouterWithHandler(t, repo)

		w := skillRequest(r, "/cli/skill.md")
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
		require.NotContains(t, w.Body.String(), "<TTAPI_BASE_URL>")

		probe := skillRequest(r, "/api/v1/cli/v1/probe")
		require.Equal(t, http.StatusNoContent, probe.Code)
		require.Equal(t, CLILatestVersionFallback, probe.Header().Get("X-TTAPI-CLI-Latest"))
		require.Empty(t, probe.Header().Get("X-TTAPI-Skill-Version"))
		require.Empty(t, probe.Header().Get("X-TTAPI-Skill-Revision"))
	})

	t.Run("caches settings within TTL and serves last-good snapshot on transient DB error", func(t *testing.T) {
		repo := &countingSkillSettingRepoStub{
			cliBrandingSettingRepoStub: &cliBrandingSettingRepoStub{values: map[string]string{
				service.SettingKeySiteName:   "Brand\t#TabRejected",
				service.SettingKeyAPIBaseURL: "https://brand.example.com",
			}},
		}
		r, h := skillTestRouterWithHandler(t, repo)

		w1 := skillRequest(r, "/cli/skill.md")
		require.Equal(t, http.StatusOK, w1.Code)
		require.Contains(t, w1.Body.String(), "# TTAPI Creative CLI Agent Skill")
		require.Contains(t, w1.Body.String(), "https://brand.example.com/cli/install.sh")
		require.Equal(t, int32(1), repo.calls.Load())

		// Multiple probes and skill requests within TTL must hit in-memory cache with zero extra DB reads.
		for range 5 {
			p := skillRequest(r, "/api/v1/cli/v1/probe")
			require.Equal(t, http.StatusNoContent, p.Code)
			require.Equal(t, w1.Header().Get("X-TTAPI-Skill-Version"), p.Header().Get("X-TTAPI-Skill-Version"))
		}
		require.Equal(t, int32(1), repo.calls.Load())

		// Expire cache and simulate DB outage: must keep serving last-good snapshot cleanly.
		h.skillCache.mu.Lock()
		h.skillCache.expiresAt = time.Now().Add(-time.Second)
		h.skillCache.mu.Unlock()
		repo.failErr.Store(errors.New("transient db timeout"))

		w2 := skillRequest(r, "/cli/skill.md")
		require.Equal(t, http.StatusOK, w2.Code)
		require.Equal(t, w1.Body.String(), w2.Body.String())
		require.Equal(t, int32(2), repo.calls.Load())
	})
}
