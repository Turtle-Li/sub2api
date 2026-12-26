package service

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	apperrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

var (
	libraryID             = regexp.MustCompile(`^(skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}$`)
	libraryTabs           = map[string]string{"skill": "skills", "ad": "ads", "aso": "aso", "guide": "playbooks", "dir": "directions"}
	libraryTabNames       = slices.Collect(maps.Values(libraryTabs))
	errLibraryUnavailable = apperrors.ServiceUnavailable("LIBRARY_UNAVAILABLE", "暂时无法读取灵感与实测库")
)

type LibraryQuery struct {
	Tab, Q, Cat, Tier, Badge, Tag, Kind string
	ABOnly                              bool
	Page, PageSize                      int
}

type LibraryMeta struct {
	Enabled      bool                           `json:"enabled"`
	ProfileName  string                         `json:"profile_name,omitempty"`
	GeneratedAt  string                         `json:"generated_at,omitempty"`
	MediaBaseURL string                         `json:"media_base_url,omitempty"`
	Counts       map[string]int                 `json:"counts"`
	Facets       map[string]map[string][]string `json:"facets,omitempty"`
}

type LibraryPage struct {
	Enabled      bool          `json:"enabled"`
	Tab          string        `json:"tab"`
	MediaBaseURL string        `json:"media_base_url"`
	Total        int           `json:"total"`
	Page         int           `json:"page"`
	PageSize     int           `json:"page_size"`
	HasMore      bool          `json:"has_more"`
	Items        []LibraryItem `json:"items"`
}

type LibraryItem map[string]any

type LibraryDetail struct {
	Enabled         bool           `json:"enabled"`
	Tab             string         `json:"tab"`
	MediaBaseURL    string         `json:"media_base_url"`
	Item            LibraryItem    `json:"item"`
	ContentMarkdown string         `json:"content_markdown"`
	Handoff         LibraryHandoff `json:"handoff"`
}

type LibraryHandoff struct {
	RefID             string   `json:"ref_id"`
	AIPrompt          string   `json:"ai_prompt"`
	CLIShow           string   `json:"cli_show"`
	CLIInstall        string   `json:"cli_install"`
	CLIFetch          string   `json:"cli_fetch"`
	UpstreamInstall   string   `json:"upstream_install"`
	ZeroInstallPrompt string   `json:"zero_install_prompt"`
	WorkbenchTargets  []string `json:"workbench_targets"`
}

type libraryCacheEntry struct {
	value any
	until time.Time
}

type LibraryService struct {
	cfg    config.LibraryConfig
	client *http.Client
	flight singleflight.Group
	mu     sync.Mutex
	cache  map[string]libraryCacheEntry
}

func NewLibraryService(cfg *config.Config) *LibraryService {
	c := cfg.Library
	c.CatalogBaseURL = strings.TrimRight(strings.TrimSpace(c.CatalogBaseURL), "/")
	c.MediaBaseURL = strings.TrimRight(strings.TrimSpace(c.MediaBaseURL), "/")
	// Public DTOs must never expose credentials or signed query strings from a
	// misconfigured media origin. Local previews may use the authenticated path.
	if u, err := url.Parse(c.MediaBaseURL); err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		c.MediaBaseURL = ""
	}
	if c.CacheTTLSeconds <= 0 {
		c.CacheTTLSeconds = 300
	}
	if c.HTTPTimeoutSec <= 0 {
		c.HTTPTimeoutSec = 15
	}
	return &LibraryService{cfg: c, cache: make(map[string]libraryCacheEntry), client: &http.Client{
		Timeout:       time.Duration(c.HTTPTimeoutSec) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (s *LibraryService) LocalMode() bool {
	return s.cfg.Enabled && s.cfg.CatalogBaseURL == "" && s.cfg.LocalDir != ""
}

func (s *LibraryService) mediaBase() string {
	if s.LocalMode() && s.cfg.MediaBaseURL == "" {
		return "/api/v1/library/media"
	}
	return s.cfg.MediaBaseURL
}

// Cached values are immutable after publication. A caller may leave without
// canceling a shared miss for the other callers; HTTP requests have a timeout.
func libraryCached[T any](ctx context.Context, s *LibraryService, key string, load func(context.Context) (T, error)) (T, error) {
	get := func() (any, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		e, ok := s.cache[key]
		return e.value, ok && time.Now().Before(e.until)
	}
	var zero T
	if v, ok := get(); ok {
		if typed, ok := v.(T); ok {
			return typed, nil
		}
		return zero, errLibraryUnavailable
	}
	ch := s.flight.DoChan(key, func() (any, error) {
		if v, ok := get(); ok {
			return v, nil
		}
		v, err := load(context.WithoutCancel(ctx))
		if err != nil {
			return nil, errLibraryUnavailable
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		// Bound retained report data even if every item is requested in one TTL.
		if _, exists := s.cache[key]; !exists && len(s.cache) >= 64+len(libraryTabs)+1 {
			var oldest string
			for k, e := range s.cache {
				if strings.HasPrefix(k, "report:") && (oldest == "" || e.until.Before(s.cache[oldest].until)) {
					oldest = k
				}
			}
			delete(s.cache, oldest)
		}
		s.cache[key] = libraryCacheEntry{v, time.Now().Add(time.Duration(s.cfg.CacheTTLSeconds) * time.Second)}
		return v, nil
	})
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return zero, result.Err
		}
		typed, ok := result.Val.(T)
		if !ok {
			return zero, errLibraryUnavailable
		}
		return typed, nil
	}
}

func libraryRelative(rel string) bool {
	return rel != "." && fs.ValidPath(rel) && !strings.HasPrefix(strings.ToLower(rel), "http") &&
		!strings.Contains(rel, "..") && !strings.ContainsAny(rel, ":\\%?#\x00\r\n")
}

func libraryURL(base, rel string) string {
	if base == "" || !libraryRelative(rel) {
		return ""
	}
	return base + "/" + (&url.URL{Path: rel}).EscapedPath()
}

func (s *LibraryService) OpenMedia(rel string) (*os.File, error) {
	if !s.LocalMode() || !libraryRelative(rel) {
		return nil, fs.ErrNotExist
	}
	return os.OpenInRoot(filepath.Join(s.cfg.LocalDir, "content"), rel)
}

func (s *LibraryService) read(ctx context.Context, rel string, catalog bool) ([]byte, error) {
	limit, base := int64(1<<20), s.cfg.MediaBaseURL
	if catalog {
		limit, base = 16<<20, s.cfg.CatalogBaseURL
	}
	var body io.ReadCloser
	if s.LocalMode() {
		var f *os.File
		var err error
		if catalog {
			f, err = os.OpenInRoot(filepath.Join(s.cfg.LocalDir, "_curated"), rel)
		} else {
			f, err = s.OpenMedia(rel)
		}
		if err != nil {
			return nil, err
		}
		body = f
	} else {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, libraryURL(base, rel), nil)
		if err != nil || req.URL.Host == "" || req.URL.User != nil || (req.URL.Scheme != "https" && req.URL.Scheme != "http") {
			return nil, errLibraryUnavailable
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return nil, errLibraryUnavailable
		}
		body = resp.Body
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errLibraryUnavailable
	}
	return b, nil
}

func (s *LibraryService) catalog(ctx context.Context, tab string) ([]LibraryItem, error) {
	return libraryCached(ctx, s, tab, func(ctx context.Context) ([]LibraryItem, error) {
		b, err := s.read(ctx, "catalog_"+tab+".json", true)
		if err != nil {
			return nil, err
		}
		var catalog struct {
			Items []LibraryItem `json:"items"`
		}
		if json.Unmarshal(b, &catalog) != nil || catalog.Items == nil {
			return nil, errLibraryUnavailable
		}
		for _, item := range catalog.Items {
			id := item.text("id")
			prefix, _, _ := strings.Cut(id, ":")
			if !libraryID.MatchString(id) || libraryTabs[prefix] != tab {
				return nil, errLibraryUnavailable
			}
		}
		return catalog.Items, nil
	})
}

func (i LibraryItem) text(keys ...string) string {
	for _, key := range keys {
		if v, _ := i[key].(string); v != "" {
			return v
		}
	}
	return ""
}

func libraryStrings(value any) []string {
	list, _ := value.([]any)
	values := make([]string, 0, len(list))
	for _, v := range list {
		if str, ok := v.(string); ok && str != "" {
			values = append(values, str)
		}
	}
	return values
}

func (i LibraryItem) withMedia(base string) LibraryItem {
	item := maps.Clone(i)
	urls := make(map[string]any)
	media, _ := i["media"].(map[string]any)
	for k, v := range media {
		switch value := v.(type) {
		case string:
			if u := libraryURL(base, value); u != "" {
				urls[k] = u
			}
		case []any:
			list := []string{}
			for _, p := range libraryStrings(value) {
				if u := libraryURL(base, p); u != "" {
					list = append(list, u)
				}
			}
			urls[k] = list
		}
	}
	item["media_urls"] = urls
	return item
}

func (s *LibraryService) Meta(ctx context.Context) (*LibraryMeta, error) {
	if !s.cfg.Enabled {
		return &LibraryMeta{Counts: map[string]int{}}, nil
	}
	return libraryCached(ctx, s, "index", func(ctx context.Context) (*LibraryMeta, error) {
		b, err := s.read(ctx, "catalog_index.json", true)
		if err != nil {
			return nil, err
		}
		var m LibraryMeta
		if json.Unmarshal(b, &m) != nil || m.Counts == nil {
			return nil, errLibraryUnavailable
		}
		m.Enabled, m.MediaBaseURL, m.Facets = true, s.mediaBase(), map[string]map[string][]string{}
		// The index has counts but no facets. Load the fixed set of tabs in
		// parallel, sharing each cold read with list and detail requests.
		catalogs := make([][]LibraryItem, len(libraryTabNames))
		var group errgroup.Group
		for index, tab := range libraryTabNames {
			group.Go(func() error {
				items, err := s.catalog(ctx, tab)
				catalogs[index] = items
				return err
			})
		}
		if err := group.Wait(); err != nil {
			return nil, err
		}
		for index, tab := range libraryTabNames {
			m.Facets[tab] = libraryFacets(catalogs[index])
			m.Counts[tab] = len(catalogs[index])
		}
		return &m, nil
	})
}

func libraryFacets(items []LibraryItem) map[string][]string {
	fields := map[string]string{"cat": "categories", "category": "categories", "badge": "badges", "kind": "kinds", "style_tier": "style_tiers", "fit_tag": "fit_tags", "grade": "grades"}
	facets := map[string][]string{}
	for _, item := range items {
		for field, key := range fields {
			if value := item.text(field); value != "" {
				facets[key] = append(facets[key], value)
			}
		}
		if tags := libraryStrings(item["domain_tags"]); len(tags) > 0 {
			facets["domain_tags"] = append(facets["domain_tags"], tags...)
		}
	}
	for key, values := range facets {
		slices.Sort(values)
		facets[key] = slices.Compact(values)
	}
	return facets
}

func (i LibraryItem) matches(q LibraryQuery) bool {
	if (q.Cat != "" && i.text("cat", "category") != q.Cat) || (q.Tier != "" && i.text("tier") != q.Tier) ||
		(q.Badge != "" && i.text("badge", "verdict") != q.Badge) || (q.Kind != "" && i.text("kind") != q.Kind && i.text("style_tier") != q.Kind) ||
		(q.ABOnly && q.Tab == "skills" && i["has_ab_image"] != true && i["has_ab_video"] != true) {
		return false
	}
	if q.Tag == "" && q.Q == "" {
		return true
	}
	tags := libraryStrings(i["domain_tags"])
	if q.Tag != "" && i.text("fit_tag") != q.Tag && !slices.Contains(tags, q.Tag) {
		return false
	}
	if q.Q == "" {
		return true
	}
	for _, key := range []string{"id", "title", "name", "oneliner", "one", "cat", "category", "app"} {
		if strings.Contains(strings.ToLower(i.text(key)), q.Q) {
			return true
		}
	}
	return slices.ContainsFunc(tags, func(tag string) bool { return strings.Contains(strings.ToLower(tag), q.Q) })
}

func (s *LibraryService) ListItems(ctx context.Context, q LibraryQuery) (*LibraryPage, error) {
	if q.Tab == "" {
		q.Tab = "skills"
	}
	if q.PageSize <= 0 {
		q.PageSize = 24
	}
	q.PageSize = min(100, q.PageSize)
	q.Page = max(1, q.Page)
	q.Q = strings.ToLower(strings.TrimSpace(q.Q))
	p := &LibraryPage{Enabled: s.cfg.Enabled, Tab: q.Tab, Page: q.Page, PageSize: q.PageSize, Items: []LibraryItem{}}
	if !s.cfg.Enabled {
		return p, nil
	}
	if !slices.Contains(libraryTabNames, q.Tab) {
		return nil, apperrors.BadRequest("INVALID_LIBRARY_TAB", "无效的实测库分类")
	}
	items, err := s.catalog(ctx, q.Tab)
	if err != nil {
		return nil, err
	}
	p.MediaBaseURL = s.mediaBase()
	for _, item := range items {
		if !item.matches(q) {
			continue
		}
		// Compare page numbers rather than multiplying an untrusted page by size.
		page := p.Total/q.PageSize + 1
		if page == q.Page {
			p.Items = append(p.Items, item.withMedia(p.MediaBaseURL))
		}
		if page > q.Page {
			p.HasMore = true
		}
		p.Total++
	}
	return p, nil
}

func (s *LibraryService) GetItem(ctx context.Context, id string) (*LibraryDetail, error) {
	if !s.cfg.Enabled {
		return nil, apperrors.ServiceUnavailable("LIBRARY_DISABLED", "灵感与实测库未启用")
	}
	if !libraryID.MatchString(id) {
		return nil, apperrors.BadRequest("INVALID_LIBRARY_ID", "无效的实测库条目编号")
	}
	prefix, _, _ := strings.Cut(id, ":")
	tab := libraryTabs[prefix]
	items, err := s.catalog(ctx, tab)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.text("id") != id {
			continue
		}
		base := s.mediaBase()
		h := LibraryHandoff{
			RefID:            id,
			CLIShow:          "ttapi library show " + id + " --json",
			CLIFetch:         "ttapi library fetch " + id + " --out ./ref",
			AIPrompt:         "我想使用 TTAPI 实测库中的 [" + id + "]「" + item.text("title", "name") + "」作为参考，请提炼适用方法，并结合我的需求给出原创方案。",
			WorkbenchTargets: libraryStrings(item["workbench_targets"]),
		}
		if tab == "skills" {
			h.CLIInstall = "ttapi library install " + id + " --host auto"
			h.UpstreamInstall = item.text("install_cmd")
			h.ZeroInstallPrompt = item.text("zero_install_prompt")
			if raw, ok := item["handoff"].(map[string]any); ok && h.UpstreamInstall == "" {
				h.UpstreamInstall = LibraryItem(raw).text("upstream_install")
			}
		}
		d := &LibraryDetail{Enabled: true, Tab: tab, MediaBaseURL: base, Item: item.withMedia(base), Handoff: h}
		media, _ := item["media"].(map[string]any)
		if rel := LibraryItem(media).text("report_md", "md"); rel != "" {
			if !libraryRelative(rel) || !strings.HasSuffix(rel, ".md") {
				return nil, errLibraryUnavailable
			}
			d.ContentMarkdown, err = libraryCached(ctx, s, "report:"+rel, func(ctx context.Context) (string, error) {
				b, err := s.read(ctx, rel, false)
				return string(b), err
			})
			if err != nil {
				return nil, err
			}
		}
		return d, nil
	}
	return nil, apperrors.NotFound("LIBRARY_ITEM_NOT_FOUND", "未找到实测库条目")
}
