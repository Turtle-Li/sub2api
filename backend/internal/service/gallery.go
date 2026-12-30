package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	errs "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var (
	ErrGalleryNotFound    = errs.NotFound("GALLERY_NOT_FOUND", "作品不存在或已不可见")
	ErrGallerySource      = errs.BadRequest("GALLERY_INVALID_SOURCE", "仅可发布本人已完成且可读取的生成作品")
	ErrGalleryInvalid     = errs.BadRequest("GALLERY_INVALID_REQUEST", "请检查画廊参数")
	ErrGalleryDuplicate   = errs.Conflict("GALLERY_ALREADY_PUBLISHED", "该作品已发布或正在处理")
	ErrGalleryBanned      = errs.Forbidden("GALLERY_BANNED", "当前账号不能发布作品")
	ErrGalleryGuidelines  = errs.BadRequest("GALLERY_GUIDELINES_REQUIRED", "请先同意画廊发布准则")
	ErrGalleryUnavailable = errs.ServiceUnavailable("GALLERY_UNAVAILABLE", "画廊暂不可用，请稍后再试")
)

type GalleryItem struct {
	PublicID     string    `json:"public_id"`
	UserID       int64     `json:"user_id,omitempty"`
	SourceType   string    `json:"source_type"`
	SourceID     string    `json:"source_id,omitempty"`
	Status       string    `json:"status"`
	Featured     bool      `json:"is_featured"`
	Title        string    `json:"title"`
	Subtitle     string    `json:"subtitle"`
	Channel      string    `json:"channel"`
	Tags         []string  `json:"tags"`
	Author       string    `json:"author_name"`
	Model        string    `json:"model"`
	Ratio        string    `json:"ratio"`
	DurationMS   int64     `json:"duration_ms"`
	PromptPublic bool      `json:"prompt_public"`
	Prompt       string    `json:"prompt,omitempty"`
	MediaType    string    `json:"media_type"`
	MediaURL     string    `json:"media_url"`
	PosterURL    string    `json:"poster_url"`
	Watermark    string    `json:"watermark_mode"`
	Likes        int64     `json:"like_count"`
	Remixes      int64     `json:"remix_count"`
	Reports      int64     `json:"report_count,omitempty"`
	Liked        bool      `json:"liked"`
	IsOwner      bool      `json:"is_owner"`
	CreatedAt    time.Time `json:"created_at"`
}

type GalleryPublish struct {
	SourceType   string   `json:"source_type"`
	SourceID     string   `json:"source_id"`
	Title        string   `json:"title"`
	Subtitle     string   `json:"subtitle"`
	Channel      string   `json:"channel"`
	Tags         []string `json:"tags"`
	PromptPublic bool     `json:"prompt_public"`
	Accept       bool     `json:"accept_guidelines"`
}

type GalleryStatus struct {
	Accepted  bool   `json:"guideline_accepted"`
	Version   string `json:"accepted_version"`
	Current   string `json:"current_version"`
	Banned    bool   `json:"banned"`
	Published int    `json:"published_count"`
}

type GalleryQuery struct {
	Channel, Tag, Ratio, Search, Sort, Status, PublicID string
	Owner, Viewer                                       int64
	Admin                                               bool
	Limit, Offset                                       int
}

type GalleryPage struct {
	Items   []GalleryItem `json:"items"`
	Total   int           `json:"total"`
	More    bool          `json:"has_more"`
	Version string        `json:"guideline_version"`
}

type GallerySource struct {
	Kind, Model, Ratio, Prompt, Key, CustomID, Author string
	DurationMS, APIKeyID                              int64
	ImageIndex                                        int
	// A promoted asset's editable spec alone never proves generation.
	OriginalID, OriginalDigest string
}

type GalleryMutation struct {
	Action, Status, Reason, Detail string
	Featured                       *bool
	Actor                          int64
	Threshold                      int
}

type GalleryStore interface {
	Seed(context.Context, []GalleryItem) error
	List(context.Context, GalleryQuery) ([]GalleryItem, int, error)
	Status(context.Context, int64) (GalleryStatus, error)
	Source(context.Context, int64, string, string) (GallerySource, error)
	Insert(context.Context, *GalleryItem, string, bool) error
	Mutate(context.Context, string, GalleryMutation) (GalleryItem, error)
	Ban(context.Context, int64, int64, string, bool) error
	ListSeedLikeCandidates(context.Context, GallerySeedLikeCandidateQuery) (GallerySeedLikeCandidatePage, error)
	ApplySeedLike(context.Context, string, GallerySeedLikeInput, GallerySeedLikeLimits) (GallerySeedLikeResult, error)
	ResetSeedLike(context.Context, string, string, string) (GallerySeedLikeResetResult, error)
	SeedLikeSummary(context.Context, int) (GallerySeedLikeSummary, error)
}

type GalleryService struct {
	cfg     config.GalleryConfig
	render  config.CanvasExportConfig
	repo    GalleryStore
	images  *BatchImageDownloadService
	media   *MediaCloudService
	exports CanvasExportBlobStore
	factory BackupObjectStoreFactory
	slots   chan struct{}
	seedMu  sync.Mutex
	seeded  bool
}

func NewGalleryService(cfg *config.Config, repo GalleryStore, images *BatchImageDownloadService, media *MediaCloudService, exports CanvasExportBlobStore, factory BackupObjectStoreFactory) *GalleryService {
	return &GalleryService{
		cfg: cfg.Gallery, render: cfg.Gateway.CanvasExport, repo: repo,
		images: images, media: media, exports: exports, factory: factory,
		slots: make(chan struct{}, max(1, cfg.Gateway.CanvasExport.MaxConcurrency)),
	}
}

func (s *GalleryService) Enabled() bool { return s != nil && s.cfg.Enabled }

func (s *GalleryService) ensureSeeds(ctx context.Context) error {
	if !s.Enabled() {
		return ErrGalleryNotFound
	}
	s.seedMu.Lock()
	defer s.seedMu.Unlock()
	if s.seeded {
		return nil
	}
	if err := s.repo.Seed(ctx, gallerySeeds(s.cfg.PublicBaseURL)); err != nil {
		return err
	}
	s.seeded = true
	return nil
}

func galleryChannel(c string) bool {
	switch c {
	case "video", "image", "drama", "digital_human", "canvas":
		return true
	}
	return false
}

func (s *GalleryService) List(ctx context.Context, q GalleryQuery) (GalleryPage, error) {
	var p GalleryPage
	if q.Channel != "" && q.Channel != "featured" && q.Channel != "all" && !galleryChannel(q.Channel) {
		return p, ErrGalleryInvalid
	}
	switch q.Sort {
	case "", "featured", "latest", "popular":
	default:
		return p, ErrGalleryInvalid
	}
	if q.Offset < 0 || q.Limit < 0 || len(q.Search) > 512 || utf8.RuneCountInString(q.Tag) > 16 {
		return p, ErrGalleryInvalid
	}
	if q.Limit == 0 {
		q.Limit = 24
	}
	q.Limit = min(q.Limit, 60)
	if !q.Admin && q.Owner == 0 {
		q.Status = "published"
	}
	if err := s.ensureSeeds(ctx); err != nil {
		return p, err
	}
	items, total, err := s.repo.List(ctx, q)
	if err != nil {
		return p, err
	}
	for i := range items {
		items[i].IsOwner = q.Viewer > 0 && items[i].UserID == q.Viewer
		if !items[i].PromptPublic {
			items[i].Prompt = ""
		}
		if !q.Admin {
			items[i].UserID = 0
			items[i].Reports = 0
			if q.Owner == 0 {
				items[i].SourceID = ""
			}
		}
	}
	return GalleryPage{items, total, q.Offset+len(items) < total, s.cfg.GuidelineVersion}, nil
}

func (s *GalleryService) Detail(ctx context.Context, id string, viewer int64) (GalleryItem, error) {
	if id == "" {
		return GalleryItem{}, ErrGalleryNotFound
	}
	p, err := s.List(ctx, GalleryQuery{PublicID: id, Viewer: viewer, Limit: 1})
	if err != nil {
		return GalleryItem{}, err
	}
	if len(p.Items) == 0 {
		return GalleryItem{}, ErrGalleryNotFound
	}
	return p.Items[0], nil
}

func (s *GalleryService) Status(ctx context.Context, user int64) (GalleryStatus, error) {
	if !s.Enabled() || user <= 0 {
		return GalleryStatus{}, ErrGalleryNotFound
	}
	st, err := s.repo.Status(ctx, user)
	st.Current = s.cfg.GuidelineVersion
	st.Accepted = st.Version != "" && st.Version == st.Current
	return st, err
}

func galleryAuthor(raw string) string {
	prefix, _, _ := strings.Cut(strings.TrimSpace(raw), "@")
	r := []rune(strings.TrimSpace(prefix))
	if len(r) == 0 {
		return "创作者"
	}
	return string(r[:min(2, len(r))]) + "***"
}

func (p *GalleryPublish) validate() error {
	p.Title = strings.TrimSpace(p.Title)
	p.SourceID = strings.TrimSpace(p.SourceID)
	switch p.SourceType {
	case "video_job", "image_job", "canvas_export", "digital_asset":
	default:
		return ErrGallerySource
	}
	if p.SourceID == "" || len(p.SourceID) > 128 || p.Title == "" || utf8.RuneCountInString(p.Title) > 160 || utf8.RuneCountInString(p.Subtitle) > 500 || !galleryChannel(p.Channel) || len(p.Tags) > 3 {
		return ErrGalleryInvalid
	}
	if p.Tags == nil {
		p.Tags = []string{}
	}
	for i, t := range p.Tags {
		t = strings.TrimSpace(t)
		if t == "" || utf8.RuneCountInString(t) > 16 {
			return ErrGalleryInvalid
		}
		p.Tags[i] = t
	}
	return nil
}

func (s *GalleryService) Publish(ctx context.Context, user int64, p GalleryPublish) (GalleryItem, error) {
	var empty GalleryItem
	if err := p.validate(); err != nil {
		return empty, err
	}
	status, err := s.Status(ctx, user)
	if err != nil {
		return empty, err
	}
	if status.Banned {
		return empty, ErrGalleryBanned
	}
	if !status.Accepted && !p.Accept {
		return empty, ErrGalleryGuidelines
	}
	src, err := s.repo.Source(ctx, user, p.SourceType, p.SourceID)
	if err != nil {
		return empty, err
	}
	item := GalleryItem{
		PublicID: "gal_" + uuid.NewString(), UserID: user, Status: "published",
		SourceType: p.SourceType, SourceID: p.SourceID, MediaType: src.Kind,
		Title: p.Title, Subtitle: p.Subtitle, Channel: p.Channel, Tags: p.Tags,
		PromptPublic: p.PromptPublic, Author: galleryAuthor(src.Author),
		Model: src.Model, Ratio: src.Ratio, DurationMS: src.DurationMS,
	}
	if p.PromptPublic {
		item.Prompt = src.Prompt
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return empty, ctx.Err()
	}
	if err = s.prepareMedia(ctx, &item, src); err != nil {
		if errors.Is(err, ErrGallerySource) {
			return empty, err
		}
		return empty, ErrGalleryUnavailable
	}
	if err = s.repo.Insert(ctx, &item, status.Current, p.Accept); err != nil {
		_ = s.removeMedia(context.WithoutCancel(ctx), item)
		return empty, err
	}
	item.IsOwner = true
	item.UserID = 0
	return item, nil
}

func (s *GalleryService) Mutate(ctx context.Context, id string, m GalleryMutation) (GalleryItem, error) {
	if m.Action != "remix" && m.Actor <= 0 {
		return GalleryItem{}, ErrGalleryInvalid
	}
	switch m.Action {
	case "report":
		m.Reason = strings.TrimSpace(m.Reason)
		if m.Reason == "" || utf8.RuneCountInString(m.Reason) > 100 || utf8.RuneCountInString(m.Detail) > 1000 {
			return GalleryItem{}, ErrGalleryInvalid
		}
		m.Threshold = s.cfg.ReportHideThreshold
		if m.Threshold < 1 {
			m.Threshold = 3
		}
	case "moderate":
		if m.Status == "" && m.Featured == nil || m.Status != "" && m.Status != "published" && m.Status != "removed" {
			return GalleryItem{}, ErrGalleryInvalid
		}
	case "like", "withdraw", "remix":
	default:
		return GalleryItem{}, ErrGalleryInvalid
	}
	if err := s.ensureSeeds(ctx); err != nil {
		return GalleryItem{}, err
	}
	item, err := s.repo.Mutate(ctx, id, m)
	if err != nil {
		return GalleryItem{}, err
	}
	if m.Action == "withdraw" || m.Status == "removed" {
		if err = s.removeMedia(context.WithoutCancel(ctx), item); err != nil {
			return GalleryItem{}, ErrGalleryUnavailable
		}
	}
	return item, nil
}

func (s *GalleryService) Ban(ctx context.Context, user, admin int64, reason string, ban bool) error {
	if !s.Enabled() || user <= 0 || admin <= 0 || len(reason) > 2000 {
		return ErrGalleryInvalid
	}
	return s.repo.Ban(ctx, user, admin, reason, ban)
}

func (s *GalleryService) openSource(ctx context.Context, item GalleryItem, src GallerySource) (io.ReadCloser, error) {
	switch item.SourceType {
	case "image_job":
		batchID := item.SourceID
		if src.OriginalID != "" {
			batchID = src.OriginalID
		}
		stream, err := s.images.OpenItemContent(ctx, BatchImageOwner{UserID: item.UserID, APIKeyID: src.APIKeyID}, batchID, src.CustomID, src.ImageIndex)
		if err != nil {
			return nil, err
		}
		return stream.Reader, nil
	case "video_job":
		rc, _, _, err := s.media.OpenArchivedVideo(ctx, src.Key)
		return rc, err
	case "digital_asset":
		rc, _, _, err := s.media.OpenDigitalAssetObject(ctx, src.Key)
		return rc, err
	case "canvas_export":
		rc, _, _, err := s.exports.Open(ctx, src.Key)
		return rc, err
	}
	return nil, ErrGallerySource
}
