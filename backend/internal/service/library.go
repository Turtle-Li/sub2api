package service

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/config"
	apperrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

const (
	libraryShowcaseThumbLimit     = 512 << 10
	libraryShowcaseMaxAssets      = 64
	libraryShowcaseThumbPrefix    = "/api/v1/library/showcase-thumb/"
	libraryPreviewStaleMinTTL     = 30 * time.Minute
	libraryShowcaseThumbMinTTL    = 10 * time.Minute
	libraryShowcaseWarmupTimeout  = 25 * time.Second
	libraryShowcaseWarmupParallel = 4
)

var (
	libraryID                = regexp.MustCompile(`^(skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}$`)
	libraryShowcaseToken     = regexp.MustCompile(`^[0-9a-f]{16}\.(jpg|jpeg|png|webp|avif|gif)$`)
	libraryTabs              = map[string]string{"skill": "skills", "ad": "ads", "aso": "aso", "guide": "playbooks", "dir": "directions"}
	libraryTabNames          = slices.Collect(maps.Values(libraryTabs))
	errLibraryUnavailable    = apperrors.ServiceUnavailable("LIBRARY_UNAVAILABLE", "暂时无法读取灵感与实测库")
	errLibraryThumbNotFound  = apperrors.NotFound("LIBRARY_THUMB_NOT_FOUND", "未找到预览缩略图")
	libraryShowcaseImageExts = map[string]string{
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".png":  "image/png",
		".webp": "image/webp",
		".avif": "image/avif",
		".gif":  "image/gif",
	}
	libraryShowcaseAllowedMimes = map[string]bool{
		"image/jpeg": true,
		"image/png":  true,
		"image/webp": true,
		"image/avif": true,
		"image/gif":  true,
	}
)

type LibraryQuery struct {
	Tab, Q, Cat, Tier, Badge, Tag, Kind string
	Platform, Track, Tone, Sort         string
	Stack, CardTier, ExcludeFlag        string
	ABOnly, HasVideo                    bool
	Page, PageSize                      int
}

type LibraryAISearchMeta struct {
	Available           bool   `json:"available"`
	Model               string `json:"model,omitempty"`
	Currency            string `json:"currency,omitempty"`
	FundingSource       string `json:"funding_source,omitempty"`
	BonusBalanceAllowed bool   `json:"bonus_balance_allowed"`
}

type LibraryCardsMeta struct {
	SkillsEnriched int `json:"skills_enriched"`
	ExcludedCount  int `json:"excluded_count"`
}

type LibraryMeta struct {
	CardsMeta    *LibraryCardsMeta                    `json:"cards_meta,omitempty"`
	AISearch     *LibraryAISearchMeta                 `json:"ai_search,omitempty"`
	Enabled      bool                                 `json:"enabled"`
	ProfileName  string                               `json:"profile_name,omitempty"`
	GeneratedAt  string                               `json:"generated_at,omitempty"`
	MediaBaseURL string                               `json:"media_base_url,omitempty"`
	Counts       map[string]int                       `json:"counts"`
	Facets       map[string]map[string][]string       `json:"facets,omitempty"`
	FacetCounts  map[string]map[string]map[string]int `json:"facet_counts,omitempty"`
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

type LibraryBatchItem struct {
	Tab  string      `json:"tab"`
	Item LibraryItem `json:"item"`
}

type LibraryBatchResult struct {
	Enabled      bool               `json:"enabled"`
	MediaBaseURL string             `json:"media_base_url"`
	Items        []LibraryBatchItem `json:"items"`
	NotFoundIDs  []string           `json:"not_found_ids"`
}

type LibraryExcludedSkill struct {
	Slug                string   `json:"slug"`
	Name                string   `json:"name"`
	Stars               string   `json:"stars"`
	Category            string   `json:"category"`
	Repo                string   `json:"repo"`
	ExcludeReason       string   `json:"exclude_reason"`
	Verdict             string   `json:"verdict"`
	AlternativeGuidance string   `json:"alternative_guidance"`
	AlternativeSlugs    []string `json:"alternative_slugs"`
}

type LibraryPublicPreview struct {
	Enabled bool                            `json:"enabled"`
	Counts  map[string]int                  `json:"counts"`
	Tabs    map[string][]LibraryPreviewCard `json:"tabs"`
}

// Keep the guest response independent of LibraryItem, including nested media.
type LibraryPreviewCard struct {
	ID            string         `json:"id"`
	Tab           string         `json:"tab"`
	Name          string         `json:"name,omitempty"`
	Title         string         `json:"title,omitempty"`
	Category      string         `json:"category,omitempty"`
	Badge         string         `json:"badge,omitempty"`
	Stars         any            `json:"stars,omitempty"`
	Plays         any            `json:"plays,omitempty"`
	Days          any            `json:"days,omitempty"`
	Rev           any            `json:"rev,omitempty"`
	Rat           any            `json:"rat,omitempty"`
	Platform      string         `json:"platform,omitempty"`
	StyleTier     string         `json:"style_tier,omitempty"`
	Tone          string         `json:"tone,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	MediaURLs     map[string]any `json:"media_urls,omitempty"`
	SafeThumbURL  string         `json:"safe_thumb_url,omitempty"`
	SafeThumbURLs []string       `json:"safe_thumb_urls,omitempty"`
}

type libraryShowcaseAsset struct {
	upstreamURL string
	data        []byte
	contentType string
	loadedUntil time.Time
}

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
	recommendLimit    libraryRecommendLimit
	cfg               config.LibraryConfig
	client            *http.Client
	flight            singleflight.Group
	mu                sync.Mutex
	cache             map[string]libraryCacheEntry
	previewMu         sync.Mutex
	previewSnap       *LibraryPublicPreview
	previewFreshUntil time.Time
	previewStaleUntil time.Time
	previewRefreshing bool
	previewAssets     map[string]*libraryShowcaseAsset
	previewWarmOnce   sync.Once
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
	return &LibraryService{
		cfg:           c,
		cache:         make(map[string]libraryCacheEntry),
		previewAssets: make(map[string]*libraryShowcaseAsset),
		client: &http.Client{
			Timeout:       time.Duration(c.HTTPTimeoutSec) * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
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
		if _, exists := s.cache[key]; !exists && len(s.cache) >= 64+len(libraryTabs)+3 {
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
			if resp.StatusCode == http.StatusNotFound {
				return nil, fs.ErrNotExist
			}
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

func (s *LibraryService) Enabled() bool {
	return s != nil && s.cfg.Enabled
}

func (s *LibraryService) ExcludedSkills(ctx context.Context) ([]LibraryExcludedSkill, error) {
	if !s.Enabled() {
		return []LibraryExcludedSkill{}, nil
	}
	return libraryCached(ctx, s, "excluded", func(ctx context.Context) ([]LibraryExcludedSkill, error) {
		b, err := s.read(ctx, "catalog_skills_excluded.json", true)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && len(bytes.TrimSpace(b)) == 0) {
			return []LibraryExcludedSkill{}, nil
		}
		if err != nil {
			return nil, err
		}
		var data struct {
			Items []LibraryExcludedSkill `json:"items"`
		}
		if err := json.Unmarshal(b, &data); err != nil {
			return nil, err
		}
		if data.Items == nil {
			return []LibraryExcludedSkill{}, nil
		}
		return data.Items, nil
	})
}

func librarySkillKey(value string) string {
	key := strings.ToLower(strings.TrimSpace(value))
	key = strings.TrimPrefix(key, "skill:")
	key = strings.TrimPrefix(key, "https://github.com/")
	return strings.TrimSuffix(strings.TrimRight(key, "/"), ".git")
}

func (s *LibraryService) LookupExcludedSkill(ctx context.Context, query string) (*LibraryExcludedSkill, error) {
	key := librarySkillKey(query)
	if key == "" {
		return nil, nil
	}
	items, err := s.ExcludedSkills(ctx)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if key == librarySkillKey(item.Slug) || key == librarySkillKey(item.Repo) {
			item.AlternativeSlugs = slices.Clone(item.AlternativeSlugs)
			return &item, nil
		}
	}
	return nil, nil
}

func (s *LibraryService) FindOfficialSkillByRepoOrSlug(ctx context.Context, repoOrSlug string) (LibraryItem, bool, error) {
	key := librarySkillKey(repoOrSlug)
	if key == "" || !s.Enabled() {
		return nil, false, nil
	}
	items, err := s.catalog(ctx, "skills")
	if err != nil {
		return nil, false, err
	}
	for _, item := range items {
		if key == librarySkillKey(item.text("slug", "id")) || key == librarySkillKey(item.text("repo", "repo_url")) {
			return item.withMedia(s.mediaBase()), true, nil
		}
	}
	return nil, false, nil
}

func (s *LibraryService) GetItemsByIDs(ctx context.Context, ids []string) (*LibraryBatchResult, error) {
	if len(ids) == 0 || len(ids) > 12 {
		return nil, apperrors.BadRequest("INVALID_LIBRARY_IDS", "请提供 1 到 12 个条目编号")
	}
	var tabs, ordered []string
	wanted := make(map[string]LibraryBatchItem, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if !libraryID.MatchString(id) {
			return nil, apperrors.BadRequest("INVALID_LIBRARY_ID", "无效的实测库条目编号")
		}
		if _, ok := wanted[id]; ok {
			continue
		}
		wanted[id] = LibraryBatchItem{}
		ordered = append(ordered, id)
		prefix, _, _ := strings.Cut(id, ":")
		if tab := libraryTabs[prefix]; !slices.Contains(tabs, tab) {
			tabs = append(tabs, tab)
		}
	}
	result := &LibraryBatchResult{Enabled: s.Enabled(), Items: []LibraryBatchItem{}, NotFoundIDs: []string{}}
	if !result.Enabled {
		return result, nil
	}
	result.MediaBaseURL = s.mediaBase()
	catalogs, err := s.catalogs(ctx, tabs)
	if err != nil {
		return nil, err
	}
	for i, items := range catalogs {
		for _, item := range items {
			id := item.text("id")
			if _, ok := wanted[id]; ok {
				wanted[id] = LibraryBatchItem{Tab: tabs[i], Item: item.withMedia(result.MediaBaseURL)}
			}
		}
	}
	for _, id := range ordered {
		if match := wanted[id]; match.Item != nil {
			result.Items = append(result.Items, match)
		} else {
			result.NotFoundIDs = append(result.NotFoundIDs, id)
		}
	}
	return result, nil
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
	switch v := value.(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []string:
		return slices.Clone(v)
	}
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

func (s *LibraryService) catalogs(ctx context.Context, tabs []string) ([][]LibraryItem, error) {
	catalogs := make([][]LibraryItem, len(tabs))
	var group errgroup.Group
	for index, tab := range tabs {
		group.Go(func() error {
			items, err := s.catalog(ctx, tab)
			catalogs[index] = items
			return err
		})
	}
	err := group.Wait()
	return catalogs, err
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
		// Availability belongs to the authenticated request, never the catalog.
		m.AISearch = nil
		m.Enabled, m.MediaBaseURL, m.Facets = true, s.mediaBase(), map[string]map[string][]string{}
		m.FacetCounts = make(map[string]map[string]map[string]int)
		// The index has counts but no facets. Load the fixed set of tabs in
		// parallel, sharing each cold read with list and detail requests.
		catalogs, err := s.catalogs(ctx, libraryTabNames)
		if err != nil {
			return nil, err
		}
		for index, tab := range libraryTabNames {
			m.Facets[tab], m.FacetCounts[tab] = libraryFacets(catalogs[index])
			m.Counts[tab] = len(catalogs[index])
		}
		return &m, nil
	})
}

func libraryExcerpt(text string, limit int) string {
	text = strings.TrimSpace(text)
	for pos := range text {
		if limit == 0 {
			return text[:pos]
		}
		limit--
	}
	return text
}

func (i LibraryItem) summary(limit int) string {
	for _, key := range []string{"one", "oneliner", "summary", "verdict_note", "description", "sub", "best_for", "verdict"} {
		value := libraryExcerpt(i.text(key), limit)
		switch strings.ToLower(value) {
		case "", "worth", "skip", "maybe", "optional":
			continue
		}
		return value
	}
	return ""
}

func libraryStat(v any) any {
	switch v.(type) {
	case float64, int, string:
		return v
	}
	return nil
}

func (i LibraryItem) previewMedia(tab, base string) map[string]any {
	if base == "" {
		return nil
	}
	media, _ := i["media"].(map[string]any)
	urls := make(map[string]any)
	previewURL := func(rel string) string {
		if strings.Contains(rel, "api/v1/library/media/") {
			return ""
		}
		switch strings.ToLower(filepath.Ext(rel)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".avif", ".gif", ".mp4", ".webm", ".mov", ".m4v":
			return libraryURL(base, rel)
		}
		return ""
	}
	previewImageURL := func(rel string) string {
		if strings.Contains(rel, "api/v1/library/media/") {
			return ""
		}
		if _, ok := libraryShowcaseImageExts[strings.ToLower(filepath.Ext(rel))]; !ok {
			return ""
		}
		return libraryURL(base, rel)
	}
	for _, key := range []string{"thumb", "loop", "video", "icon"} {
		if u := previewURL(LibraryItem(media).text(key)); u != "" {
			urls[key] = u
		}
	}
	if tab == "ads" {
		if _, hasThumb := urls["thumb"]; !hasThumb {
			if u := previewImageURL(LibraryItem(media).text("cover")); u != "" {
				urls["thumb"] = u
			} else {
				for _, rel := range libraryStrings(media["slides"]) {
					if u := previewImageURL(rel); u != "" {
						urls["thumb"] = u
						break
					}
				}
			}
		}
	}
	var thumbs []string
	for _, rel := range libraryStrings(media["thumbs"]) {
		if u := previewURL(rel); u != "" {
			thumbs = append(thumbs, u)
		}
		if len(thumbs) == 3 {
			break
		}
	}
	if len(thumbs) > 0 {
		urls["thumbs"] = thumbs
	}
	return urls
}

func libraryShowcaseImageToken(tab, cardID, rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(u.Path))
	if _, ok := libraryShowcaseImageExts[ext]; !ok {
		return "", false
	}
	sum := sha256.Sum256([]byte(tab + "|" + cardID + "|" + rawURL))
	return hex.EncodeToString(sum[:8]) + ext, true
}

func registerShowcaseAsset(assets map[string]*libraryShowcaseAsset, tab, cardID, rawURL string) string {
	token, ok := libraryShowcaseImageToken(tab, cardID, rawURL)
	if !ok {
		return ""
	}
	if _, exists := assets[token]; !exists {
		assets[token] = &libraryShowcaseAsset{upstreamURL: rawURL}
	}
	return libraryShowcaseThumbPrefix + token
}

func (i LibraryItem) previewRank(tab string) (int, float64, float64) {
	media, _ := i["media"].(map[string]any)
	var rank int
	if tab == "aso" {
		if len(libraryStrings(media["thumbs"])) > 0 || len(libraryStrings(media["shots"])) > 0 {
			rank = 1
		}
		return rank, libraryNumber(i["rev"]), libraryNumber(i["rat"])
	}
	if i.hasVideo(tab, true) {
		rank = 1
	}
	hasPoster := LibraryItem(media).text("thumb") != "" || (tab == "ads" && (LibraryItem(media).text("cover") != "" || len(libraryStrings(media["slides"])) > 0))
	if hasPoster && ((tab == "skills" && LibraryItem(media).text("loop") != "") || (tab == "ads" && rank == 1)) {
		rank = 2
	}
	if tab == "ads" {
		return rank, libraryNumber(i["plays"]), libraryNumber(i["days"])
	}
	return rank, libraryNumber(i["stars"]), 0
}

func libraryPreviewCards(tab, base string, items []LibraryItem, assets map[string]*libraryShowcaseAsset) []LibraryPreviewCard {
	type candidate struct {
		item               LibraryItem
		rank               int
		primary, secondary float64
	}
	ranked := make([]candidate, 0, len(items))
	for _, item := range items {
		rank, primary, secondary := item.previewRank(tab)
		ranked = append(ranked, candidate{item, rank, primary, secondary})
	}
	slices.SortStableFunc(ranked, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(b.rank, a.rank), cmp.Compare(b.primary, a.primary), cmp.Compare(b.secondary, a.secondary))
	})
	cards := make([]LibraryPreviewCard, 0, 4)
	for _, row := range ranked[:min(4, len(ranked))] {
		i := row.item
		cardID := i.text("id")
		mediaURLs := i.previewMedia(tab, base)
		card := LibraryPreviewCard{
			ID: cardID, Tab: tab, Name: i.text("name", "app"), Title: i.text("title"), Category: i.text("cat", "category"),
			Badge: i.text("badge", "verdict"), Stars: libraryStat(i["stars"]), Plays: libraryStat(i["plays"]), Days: libraryStat(i["days"]),
			Rev: libraryStat(i["rev"]), Rat: libraryStat(i["rat"]), Platform: i.text("platform"), StyleTier: i.text("style_tier"),
			Tone: i.text("tone"), Summary: i.summary(140), MediaURLs: mediaURLs,
		}
		if base != "" && assets != nil && len(mediaURLs) > 0 {
			if thumb, _ := mediaURLs["thumb"].(string); thumb != "" {
				card.SafeThumbURL = registerShowcaseAsset(assets, tab, cardID, thumb)
			}
			if thumbs, ok := mediaURLs["thumbs"].([]string); ok && len(thumbs) > 0 {
				safeList := make([]string, 0, len(thumbs))
				for _, u := range thumbs {
					if safe := registerShowcaseAsset(assets, tab, cardID, u); safe != "" {
						safeList = append(safeList, safe)
					}
				}
				if len(safeList) > 0 {
					card.SafeThumbURLs = safeList
					if card.SafeThumbURL == "" {
						card.SafeThumbURL = safeList[0]
					}
				}
			}
			if card.SafeThumbURL == "" {
				if icon, _ := mediaURLs["icon"].(string); icon != "" {
					card.SafeThumbURL = registerShowcaseAsset(assets, tab, cardID, icon)
				}
			}
		}
		cards = append(cards, card)
	}
	return cards
}

func libraryMaxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func (s *LibraryService) buildPublicPreview(ctx context.Context) (*LibraryPublicPreview, []string, error) {
	tabs := []string{"skills", "ads", "aso"}
	catalogs, err := s.catalogs(ctx, tabs)
	if err != nil {
		return nil, nil, err
	}
	base := s.cfg.MediaBaseURL // Never use the local, authenticated media fallback.
	if u, err := url.Parse(base); err != nil || strings.Contains(u.Path, "/api/v1/library/media") {
		base = ""
	}
	p := &LibraryPublicPreview{
		Enabled: true,
		Counts:  make(map[string]int, len(tabs)),
		Tabs:    make(map[string][]LibraryPreviewCard, len(tabs)),
	}
	nextAssets := make(map[string]*libraryShowcaseAsset, 24)
	for n, tab := range tabs {
		p.Counts[tab] = len(catalogs[n])
		p.Tabs[tab] = libraryPreviewCards(tab, base, catalogs[n], nextAssets)
	}
	now := time.Now()
	ttl := time.Duration(s.cfg.CacheTTLSeconds) * time.Second
	staleTTL := libraryMaxDuration(ttl*6, libraryPreviewStaleMinTTL)

	s.previewMu.Lock()
	merged := make(map[string]*libraryShowcaseAsset, min(libraryShowcaseMaxAssets, len(nextAssets)+len(s.previewAssets)))
	tokens := make([]string, 0, len(nextAssets))
	for tok, asset := range nextAssets {
		tokens = append(tokens, tok)
		if prev, ok := s.previewAssets[tok]; ok && prev.upstreamURL == asset.upstreamURL {
			merged[tok] = prev
		} else {
			merged[tok] = asset
		}
	}
	// Retain previous generation tokens up to cap so in-flight page loads never 404 across refresh boundaries.
	for tok, prev := range s.previewAssets {
		if len(merged) >= libraryShowcaseMaxAssets {
			break
		}
		if _, exists := merged[tok]; !exists {
			merged[tok] = prev
		}
	}
	s.previewAssets = merged
	s.previewSnap = p
	s.previewFreshUntil = now.Add(ttl)
	s.previewStaleUntil = now.Add(staleTTL)
	s.previewMu.Unlock()

	return p, tokens, nil
}

func (s *LibraryService) warmShowcaseTokens(ctx context.Context, tokens []string) {
	if len(tokens) == 0 || s.LocalMode() || s.cfg.MediaBaseURL == "" {
		return
	}
	var group errgroup.Group
	group.SetLimit(libraryShowcaseWarmupParallel)
	for _, token := range tokens {
		tok := token
		group.Go(func() error {
			_, _, _ = s.ShowcaseThumb(ctx, tok)
			return nil
		})
	}
	_ = group.Wait()
}

// WarmupPublicPreview asynchronously primes the public homepage preview and its
// allowlisted showcase thumbnails once at server startup in remote mode.
func (s *LibraryService) WarmupPublicPreview() {
	if s == nil || !s.cfg.Enabled || s.LocalMode() || s.cfg.CatalogBaseURL == "" {
		return
	}
	s.previewWarmOnce.Do(func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), libraryShowcaseWarmupTimeout)
			defer cancel()
			_, tokens, err := s.buildPublicPreview(ctx)
			if err != nil {
				return
			}
			s.warmShowcaseTokens(ctx, tokens)
		}()
	})
}

func (s *LibraryService) triggerBackgroundPreviewRefresh() {
	s.previewMu.Lock()
	if s.previewRefreshing {
		s.previewMu.Unlock()
		return
	}
	s.previewRefreshing = true
	s.previewMu.Unlock()

	go func() {
		defer func() {
			s.previewMu.Lock()
			s.previewRefreshing = false
			s.previewMu.Unlock()
		}()
		timeout := libraryMaxDuration(time.Duration(s.cfg.HTTPTimeoutSec)*2*time.Second, libraryShowcaseWarmupTimeout)
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_, tokens, err := s.buildPublicPreview(ctx)
		if err != nil {
			return
		}
		s.warmShowcaseTokens(ctx, tokens)
	}()
}

func (s *LibraryService) PublicPreview(ctx context.Context) (*LibraryPublicPreview, error) {
	p := &LibraryPublicPreview{Counts: map[string]int{}, Tabs: map[string][]LibraryPreviewCard{}}
	if s == nil || !s.cfg.Enabled {
		return p, nil
	}
	now := time.Now()
	s.previewMu.Lock()
	snap := s.previewSnap
	fresh := snap != nil && now.Before(s.previewFreshUntil)
	stale := snap != nil && now.Before(s.previewStaleUntil)
	s.previewMu.Unlock()

	if fresh {
		return snap, nil
	}
	if stale {
		s.triggerBackgroundPreviewRefresh()
		return snap, nil
	}

	ch := s.flight.DoChan("public_preview", func() (any, error) {
		built, _, err := s.buildPublicPreview(context.WithoutCancel(ctx))
		if err != nil {
			return nil, err
		}
		return built, nil
	})
	select {
	case <-ctx.Done():
		if snap != nil {
			return snap, nil
		}
		return nil, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			if snap != nil {
				return snap, nil
			}
			return nil, errLibraryUnavailable
		}
		typed, ok := result.Val.(*LibraryPublicPreview)
		if !ok {
			if snap != nil {
				return snap, nil
			}
			return nil, errLibraryUnavailable
		}
		return typed, nil
	}
}

func validateShowcaseImageContentType(headerCT, token string, data []byte) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	if headerCT != "" {
		if mediaType, _, err := mime.ParseMediaType(headerCT); err == nil {
			mediaType = strings.ToLower(strings.TrimSpace(mediaType))
			if libraryShowcaseAllowedMimes[mediaType] {
				return mediaType, true
			}
		}
	}
	detected := strings.ToLower(strings.TrimSpace(http.DetectContentType(data)))
	if mediaType, _, err := mime.ParseMediaType(detected); err == nil && libraryShowcaseAllowedMimes[mediaType] {
		return mediaType, true
	}
	// Go's DetectContentType does not recognize AVIF containers; verify ISOBMFF ftyp box.
	if strings.HasSuffix(token, ".avif") && len(data) >= 12 && string(data[4:8]) == "ftyp" {
		brand := string(data[8:12])
		if brand == "avif" || brand == "avis" || brand == "mif1" {
			return "image/avif", true
		}
	}
	return "", false
}

// ShowcaseThumb serves strictly allowlisted public homepage preview thumbnails
// over a same-origin, ad-blocker-safe path backed by bounded in-memory caching.
func (s *LibraryService) ShowcaseThumb(ctx context.Context, token string) ([]byte, string, error) {
	if s == nil || !s.cfg.Enabled || !libraryShowcaseToken.MatchString(token) {
		return nil, "", errLibraryThumbNotFound
	}
	s.previewMu.Lock()
	hasSnap := s.previewSnap != nil
	entry := s.previewAssets[token]
	var cachedData []byte
	var cachedCT string
	if entry != nil && len(entry.data) > 0 && time.Now().Before(entry.loadedUntil) {
		cachedData = entry.data
		cachedCT = entry.contentType
	}
	s.previewMu.Unlock()

	if len(cachedData) > 0 {
		return cachedData, cachedCT, nil
	}
	if !hasSnap {
		_, _ = s.PublicPreview(ctx)
		s.previewMu.Lock()
		entry = s.previewAssets[token]
		if entry != nil && len(entry.data) > 0 && time.Now().Before(entry.loadedUntil) {
			cachedData = entry.data
			cachedCT = entry.contentType
		}
		s.previewMu.Unlock()
		if len(cachedData) > 0 {
			return cachedData, cachedCT, nil
		}
	}
	if entry == nil || entry.upstreamURL == "" {
		return nil, "", errLibraryThumbNotFound
	}
	upstreamURL := entry.upstreamURL

	type thumbPayload struct {
		data        []byte
		contentType string
	}
	ch := s.flight.DoChan("thumb:"+token, func() (any, error) {
		reqCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(s.cfg.HTTPTimeoutSec)*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, upstreamURL, nil)
		if err != nil || req.URL.Host == "" || req.URL.User != nil || (req.URL.Scheme != "https" && req.URL.Scheme != "http") {
			return nil, errLibraryUnavailable
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return nil, errLibraryUnavailable
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, errLibraryUnavailable
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, libraryShowcaseThumbLimit+1))
		if err != nil || len(b) == 0 || int64(len(b)) > libraryShowcaseThumbLimit {
			return nil, errLibraryUnavailable
		}
		ct, ok := validateShowcaseImageContentType(resp.Header.Get("Content-Type"), token, b)
		if !ok {
			return nil, errLibraryUnavailable
		}
		ttl := libraryMaxDuration(time.Duration(s.cfg.CacheTTLSeconds)*2*time.Second, libraryShowcaseThumbMinTTL)
		s.previewMu.Lock()
		if current := s.previewAssets[token]; current != nil && current.upstreamURL == upstreamURL {
			current.data = b
			current.contentType = ct
			current.loadedUntil = time.Now().Add(ttl)
		}
		s.previewMu.Unlock()
		return thumbPayload{data: b, contentType: ct}, nil
	})
	select {
	case <-ctx.Done():
		return nil, "", ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return nil, "", result.Err
		}
		typed, ok := result.Val.(thumbPayload)
		if !ok || len(typed.data) == 0 {
			return nil, "", errLibraryUnavailable
		}
		return typed.data, typed.contentType, nil
	}
}

func libraryFacets(items []LibraryItem) (map[string][]string, map[string]map[string]int) {
	counts := make(map[string]map[string]int)
	add := func(key, value string) {
		if value == "" {
			return
		}
		if counts[key] == nil {
			counts[key] = make(map[string]int)
		}
		counts[key][value]++
	}
	for _, item := range items {
		add("categories", item.text("cat", "category"))
		add("badges", item.text("badge"))
		add("verdicts", item.text("verdict"))
		add("tiers", item.text("tier"))
		add("kinds", item.text("kind"))
		add("style_tiers", item.text("style_tier"))
		add("platforms", item.text("platform"))
		add("tracks", item.text("track"))
		add("tones", item.text("tone"))
		add("fit_tags", item.text("fit_tag"))
		add("grades", item.text("grade"))
		// Count each item once per value, even when a catalog repeats a tag.
		for _, key := range []string{"domain_tags", "card_tier", "stack", "flags"} {
			values := libraryStrings(item[key])
			slices.Sort(values)
			for _, value := range slices.Compact(values) {
				add(key, value)
			}
		}
	}
	facets := make(map[string][]string, len(counts))
	for key, byValue := range counts {
		values := slices.Collect(maps.Keys(byValue))
		slices.SortFunc(values, func(a, b string) int {
			return cmp.Or(cmp.Compare(byValue[b], byValue[a]), strings.Compare(a, b))
		})
		facets[key] = values
	}
	return facets, counts
}

// Video filtering also accepts clip-only skills and ads marked as video;
// video_first promotes only items with a dynamic preview.
func (i LibraryItem) hasVideo(tab string, previewOnly bool) bool {
	media, _ := i["media"].(map[string]any)
	switch tab {
	case "skills":
		return i["has_ab_video"] == true || LibraryItem(media).text("loop") != "" ||
			(!previewOnly && LibraryItem(media).text("on_clip") != "")
	case "ads":
		return LibraryItem(media).text("video") != "" || (!previewOnly && i.text("kind") == "video")
	default:
		return !previewOnly
	}
}

func (i LibraryItem) searchText(keys ...string) string {
	var b strings.Builder
	for _, key := range keys {
		switch value := i[key].(type) {
		case string:
			_, _ = b.WriteString(value)
			_ = b.WriteByte('\n')
		case []string:
			_, _ = b.WriteString(strings.Join(value, "\n"))
			_ = b.WriteByte('\n')
		case []any:
			for _, elem := range value {
				if text, ok := elem.(string); ok {
					_, _ = b.WriteString(text)
					_ = b.WriteByte('\n')
				}
			}
		}
	}
	return strings.ToLower(b.String())
}

func libraryCompactLower(values ...string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.Join(values, " "))), "")
}

func libraryMatchesExcludeFlag(item LibraryItem, avoidCompact, target string) bool {
	flag := strings.ToLower(strings.TrimSpace(target))
	if flag == "" {
		return false
	}
	flags := libraryStrings(item["flags"])
	for _, f := range flags {
		if strings.EqualFold(strings.TrimSpace(f), flag) {
			return true
		}
		for _, part := range strings.FieldsFunc(f, func(r rune) bool { return r == '、' || r == ',' || r == '，' }) {
			if strings.EqualFold(strings.TrimSpace(part), flag) {
				return true
			}
		}
	}
	flagsCompact := libraryCompactLower(flags...)
	stack := libraryStrings(item["stack"])
	if avoidCompact == "" {
		avoidCompact = libraryCompactLower(item.searchText("card_avoid", "avoid_when"))
	}
	hasAny := func(haystack string, needles ...string) bool {
		for _, n := range needles {
			if strings.Contains(haystack, n) {
				return true
			}
		}
		return false
	}
	switch flag {
	case "paid-api", "api-key", "paid_api", "apikey", "需自备api", "需付费":
		if hasAny(flagsCompact, "paid-api", "paidapi", "api-key", "apikey", "需自备api", "自备api", "需付费", "付费api", "付费生成", "api密钥") {
			return true
		}
		if slices.ContainsFunc(stack, func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "image-gen-api") }) {
			return true
		}
		return hasAny(avoidCompact, "付费api", "paidapi", "paid-api", "apikey", "api-key", "api密钥", "免key", "无key", "没有key", "没有密钥", "免费本地", "需自备api")
	case "gpu", "blender", "需gpu", "本地gpu":
		if hasAny(flagsCompact, "gpu", "显卡", "cuda", "blender") {
			return true
		}
		return hasAny(avoidCompact, "gpu", "显卡", "cuda")
	case "macos-only", "macos", "mac-only", "限macos":
		if hasAny(flagsCompact, "macos-only", "macosonly", "mac-only", "限macos", "仅mac", "只支持mac") {
			return true
		}
		return hasAny(avoidCompact, "仅mac", "macosonly", "macos-only", "只支持mac", "windows用户", "windows环境", "限macos")
	case "non-commercial", "非商用":
		return hasAny(flagsCompact, "非商用", "non-commercial", "需授权")
	default:
		return strings.Contains(flagsCompact, libraryCompactLower(flag))
	}
}

func (i LibraryItem) matches(q LibraryQuery) bool {
	contains := func(key, value string) bool {
		return slices.ContainsFunc(libraryStrings(i[key]), func(s string) bool { return strings.EqualFold(s, strings.TrimSpace(value)) })
	}
	if q.Stack != "" && !contains("stack", q.Stack) || q.CardTier != "" && !contains("card_tier", q.CardTier) || q.ExcludeFlag != "" && libraryMatchesExcludeFlag(i, "", q.ExcludeFlag) {
		return false
	}
	if (q.Cat != "" && i.text("cat", "category") != q.Cat) || (q.Tier != "" && i.text("tier") != q.Tier) ||
		(q.Badge != "" && i.text("badge", "verdict") != q.Badge) || (q.Kind != "" && i.text("kind") != q.Kind && i.text("style_tier") != q.Kind) ||
		(q.Platform != "" && i.text("platform") != q.Platform) || (q.Track != "" && i.text("track") != q.Track) ||
		(q.Tone != "" && i.text("tone") != q.Tone) || (q.HasVideo && !i.hasVideo(q.Tab, false)) ||
		(q.ABOnly && q.Tab == "skills" && i["has_ab_image"] != true && i["has_ab_video"] != true) {
		return false
	}
	if q.Tag == "" && q.Q == "" {
		return true
	}
	if q.Tag != "" && i.text("fit_tag") != q.Tag && !slices.Contains(libraryStrings(i["domain_tags"]), q.Tag) {
		return false
	}
	if q.Q == "" {
		return true
	}
	text := i.searchText("id", "slug", "title", "name", "native_name", "app", "brand", "dev", "cat", "category", "track", "platform", "badge", "verdict", "verdict_note", "one", "oneliner", "description", "sub", "style_tier", "tone", "repo", "domain_tags", "visual_vibe", "best_for", "card_tier", "card_category", "stack", "flags", "keywords", "card_summary", "card_best_for", "card_avoid", "avoid_when", "license")
	if strings.Contains(text, q.Q) {
		return true
	}
	terms := strings.FieldsFunc(q.Q, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
	if len(terms) < 2 || libraryID.MatchString(q.Q) {
		return false
	}
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

func libraryNumber(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case string:
		clean := strings.Map(func(r rune) rune {
			switch {
			case r == '−':
				return '-'
			case r == ',', r == '%', unicode.IsSpace(r), unicode.IsSymbol(r) && r != '+':
				return -1
			}
			return r
		}, v)
		if n, err := strconv.ParseFloat(clean, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n
		}
	}
	return 0
}

func (q LibraryQuery) sortKey() func(LibraryItem) float64 {
	switch q.Sort {
	case "stars", "plays", "days", "rev", "dl", "rat":
		return func(item LibraryItem) float64 { return libraryNumber(item[q.Sort]) }
	case "video_first":
		return func(item LibraryItem) float64 {
			if item.hasVideo(q.Tab, true) {
				return 1
			}
			return 0
		}
	default:
		return nil
	}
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
	// The catalog is shared across requests. Rank only matching items in a
	// private slice, computing each key once; default queries still stream.
	type rankedItem struct {
		item LibraryItem
		key  float64
	}
	var ranked []rankedItem
	key := q.sortKey()
	for _, item := range items {
		if !item.matches(q) {
			continue
		}
		// Compare page numbers rather than multiplying an untrusted page by size.
		page := p.Total/q.PageSize + 1
		if key != nil {
			ranked = append(ranked, rankedItem{item, key(item)})
		} else if page == q.Page {
			p.Items = append(p.Items, item.withMedia(p.MediaBaseURL))
		}
		if page > q.Page {
			p.HasMore = true
		}
		p.Total++
	}
	if len(ranked) > 0 && q.Page-1 <= (len(ranked)-1)/q.PageSize {
		slices.SortStableFunc(ranked, func(a, b rankedItem) int { return cmp.Compare(b.key, a.key) })
		start := (q.Page - 1) * q.PageSize
		for _, match := range ranked[start:min(start+q.PageSize, len(ranked))] {
			p.Items = append(p.Items, match.item.withMedia(p.MediaBaseURL))
		}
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
