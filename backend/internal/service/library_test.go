package service

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func libraryFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, data := range map[string]string{
		"_curated/catalog_index.json":      `{"profile_name":"demo","generated_at":"today","counts":{"skills":2}}`,
		"_curated/catalog_skills.json":     `{"items":[{"id":"skill:one","cat":"UI","tier":"T1","name":"Design Kit","badge":"值得装","has_ab_video":true,"domain_tags":["App"],"install_cmd":"npx skills add demo/design --skill one","zero_install_prompt":"零安装","workbench_targets":["cli-skill"],"media":{"thumb":"skills-site/a b.jpg","on_img":"../escape.png","off_img":"https://bad.invalid/a","preview_images":["/root.png","ok.webp","%2e%2e/file.jpg","HTTP://bad.invalid","x\\y"]}},{"id":"skill:two","has_ab_image":false,"cat":"UI"}]}`,
		"_curated/catalog_ads.json":        `{"items":[{"id":"ad:one","app":"Run","verdict":"worth","kind":"video","style_tier":"talking","media":{"report_md":"ads/report.md"}}]}`,
		"_curated/catalog_aso.json":        `{"items":[{"id":"aso:1","one":"开场"}]}`,
		"_curated/catalog_playbooks.json":  `{"items":[{"id":"guide:one","category":"教程","fit_tag":"direct","media":{"md":"guide.md"}}]}`,
		"_curated/catalog_directions.json": `{"items":[{"id":"dir:1","grade":"A"}]}`,
		"content/ads/report.md":            "广告报告", "content/guide.md": "指南",
	} {
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0700))
		require.NoError(t, os.WriteFile(file, []byte(data), 0600))
	}
	return root
}

func TestLibraryLocalCatalog(t *testing.T) {
	ctx := t.Context()
	root := libraryFixture(t)
	s := NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: root}})
	m, err := s.Meta(ctx)
	require.NoError(t, err)
	require.True(t, m.Enabled)
	require.Equal(t, "demo", m.ProfileName)
	require.Equal(t, 2, m.Counts["skills"])
	require.Equal(t, []string{"UI"}, m.Facets["skills"]["categories"])
	require.Equal(t, []string{"App"}, m.Facets["skills"]["domain_tags"])
	require.Equal(t, []string{"教程"}, m.Facets["playbooks"]["categories"])
	require.Equal(t, []string{"A"}, m.Facets["directions"]["grades"])
	for _, q := range []LibraryQuery{
		{Q: "KIT", Cat: "UI", Tier: "T1", Badge: "值得装", Tag: "App", ABOnly: true}, {Q: "app"},
		{Tab: "ads", Q: "run", Badge: "worth", Kind: "talking", ABOnly: true}, {Tab: "ads", Kind: "video"},
		{Tab: "playbooks", Cat: "教程", Tag: "direct"}, {Tab: "aso", Q: "开场"},
	} {
		p, err := s.ListItems(ctx, q)
		require.NoError(t, err)
		require.Equal(t, 1, p.Total, "%+v", q)
		require.Equal(t, 24, p.PageSize)
	}
	p, err := s.ListItems(ctx, LibraryQuery{PageSize: 1})
	require.NoError(t, err)
	require.True(t, p.HasMore)
	require.Equal(t, 2, p.Total)
	require.Equal(t, map[string]any{"thumb": "/api/v1/library/media/skills-site/a%20b.jpg", "preview_images": []string{"/api/v1/library/media/ok.webp"}}, p.Items[0]["media_urls"])
	p, err = s.ListItems(ctx, LibraryQuery{Page: math.MaxInt, PageSize: 101})
	require.NoError(t, err)
	require.Equal(t, 100, p.PageSize)
	require.Empty(t, p.Items)
	require.False(t, p.HasMore)
	_, err = s.ListItems(ctx, LibraryQuery{Tab: "../skills"})
	require.ErrorContains(t, err, "INVALID_LIBRARY_TAB")
	d, err := s.GetItem(ctx, "skill:one")
	require.NoError(t, err)
	require.Equal(t, "npx skills add demo/design --skill one", d.Handoff.UpstreamInstall)
	require.Equal(t, "零安装", d.Handoff.ZeroInstallPrompt)
	require.Equal(t, []string{"cli-skill"}, d.Handoff.WorkbenchTargets)
	require.Contains(t, d.Handoff.AIPrompt, "[skill:one]")
	require.Equal(t, "ttapi library install skill:one --host auto", d.Handoff.CLIInstall)
	for id, text := range map[string]string{"ad:one": "广告报告", "guide:one": "指南"} {
		d, err := s.GetItem(ctx, id)
		require.NoError(t, err)
		require.Equal(t, text, d.ContentMarkdown)
		require.Empty(t, d.Handoff.CLIInstall)
	}
	for _, id := range []string{"ad:../one", "dir:", "other:one", "aso:" + strings.Repeat("a", 129)} {
		_, err := s.GetItem(ctx, id)
		require.ErrorContains(t, err, "INVALID_LIBRARY_ID")
	}
	if os.Symlink(filepath.Join(root, "_curated", "catalog_index.json"), filepath.Join(root, "content", "escape")) == nil {
		_, err = s.OpenMedia("escape")
		require.Error(t, err)
	}
}

func TestLibraryRemoteConcurrentCache(t *testing.T) {
	var catalog, report atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog/catalog_ads.json":
			catalog.Add(1)
			fmt.Fprint(w, `{"items":[{"id":"ad:1","media":{"report_md":"reports/a.md","thumb":"a.jpg"}}]}`)
		case "/media/reports/a.md":
			report.Add(1)
			fmt.Fprint(w, "# Report")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, CatalogBaseURL: srv.URL + "/catalog/", MediaBaseURL: srv.URL + "/media/", LocalDir: t.TempDir(), HTTPTimeoutSec: 3, CacheTTLSeconds: 1}})
	require.Equal(t, 3*time.Second, s.client.Timeout)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			d, err := s.GetItem(t.Context(), "ad:1")
			if err != nil || d.ContentMarkdown != "# Report" {
				t.Errorf("detail: %v %v", d, err)
				return
			}
			mediaURLs, ok := d.Item["media_urls"].(map[string]any)
			if !ok || mediaURLs["thumb"] != srv.URL+"/media/a.jpg" {
				t.Errorf("detail media_urls: %v", d.Item["media_urls"])
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, catalog.Load())
	require.EqualValues(t, 1, report.Load())
	s.mu.Lock()
	for key, v := range s.cache {
		v.until = time.Now().Add(-time.Second)
		s.cache[key] = v
	}
	s.mu.Unlock()
	_, err := s.GetItem(t.Context(), "ad:1")
	require.NoError(t, err)
	require.EqualValues(t, 2, catalog.Load())
	require.EqualValues(t, 2, report.Load())
}

func TestLibraryRemoteLimitsAndRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog_ads.json":
			fmt.Fprint(w, `{"items":[{"id":"ad:1","media":{"report_md":"a.md"}}]}`)
		case "/a.md":
			fmt.Fprint(w, strings.Repeat("x", 1<<20+1))
		case "/catalog_skills.json":
			fmt.Fprint(w, `{"items":[]}`, strings.Repeat(" ", 16<<20))
		case "/catalog_aso.json":
			http.Redirect(w, r, "/catalog_ads.json", http.StatusFound)
		default:
			http.Error(w, "private diagnostic", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	s := NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, CatalogBaseURL: srv.URL, MediaBaseURL: srv.URL}})
	_, err := s.GetItem(t.Context(), "ad:1")
	require.ErrorIs(t, err, errLibraryUnavailable)
	for _, tab := range []string{"skills", "aso", "directions"} {
		_, err = s.ListItems(t.Context(), LibraryQuery{Tab: tab})
		require.ErrorIs(t, err, errLibraryUnavailable)
	}
}

func TestLibraryCuratedCatalog(t *testing.T) {
	root := os.Getenv("LIBRARY_TEST_FIXTURE_ROOT")
	if root == "" {
		t.Skip("optional external curated fixture")
	}
	s := NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: root}})
	meta, err := s.Meta(t.Context())
	require.NoError(t, err)
	for _, tab := range libraryTabs {
		p, err := s.ListItems(t.Context(), LibraryQuery{Tab: tab})
		require.NoError(t, err)
		require.NotEmpty(t, p.Items)
		require.Equal(t, meta.Counts[tab], p.Total)
		d, err := s.GetItem(t.Context(), p.Items[0].text("id"))
		require.NoError(t, err)
		if tab != "skills" {
			require.NotEmpty(t, d.ContentMarkdown)
		}
		t.Logf("%s: %d items, first report %d bytes", tab, p.Total, len(d.ContentMarkdown))
	}
}
