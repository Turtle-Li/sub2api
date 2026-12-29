package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	app "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	LibraryCommunityMaxOriginalSkills      = 5
	LibraryCommunityMaxGitHubSkills        = 10
	LibraryCommunityMaxOriginalBytes       = 5 << 20
	LibraryCommunityMaxAttachmentsPerSkill = 10
	LibraryMaxFavorites                    = 300
)

var (
	ErrLibraryCommunityDuplicate = app.Conflict("LIBRARY_DUPLICATE", "社区已有相同的 GitHub Skill")
	ErrLibraryCommunityMissing   = app.NotFound("LIBRARY_MISSING", "内容不存在或无权访问")
	ErrLibraryCommunityQuota     = app.Conflict("LIBRARY_QUOTA", "已达到当前类型的投稿配额")
	ErrLibraryCommunitySize      = app.BadRequest("LIBRARY_SIZE", "每个原创 Skill 最多 10 个附件，含正文合计不超过 5 MiB")
	ErrLibraryCommunityChanged   = app.Conflict("LIBRARY_CHANGED", "内容或审核状态已变更，请刷新后再试")
	ErrLibraryFavoritesFull      = app.Conflict("LIBRARY_FAVORITES_FULL", "收藏数量不能超过 300，请先整理收藏")
	communityID                  = regexp.MustCompile(`^cskill:(gh|orig)-[a-z0-9]{6,32}$`)
	githubPath                   = regexp.MustCompile(`^(?:(?i:https://github\.com/|github\.com/))?([A-Za-z0-9][A-Za-z0-9-]{0,38})/([A-Za-z0-9][A-Za-z0-9._-]{0,103})(?:/(?:tree|blob)/[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*)?/?$`)
	skillKey                     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	skillCommand                 = regexp.MustCompile(`^npx skills add [A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9][A-Za-z0-9._-]{0,99}( --skill [A-Za-z0-9][A-Za-z0-9._-]{0,127})?$`)
)

type LibraryCollectionItem struct {
	ItemID string `json:"item_id"`
	Note   string `json:"note"`
	Title  string `json:"title,omitempty"`
}
type LibraryCollection struct {
	ID          int64                   `json:"id"`
	Title       string                  `json:"title"`
	Description string                  `json:"description"`
	Visibility  string                  `json:"visibility"`
	ShareCode   string                  `json:"share_code"`
	Items       []LibraryCollectionItem `json:"items,omitempty"`
}
type LibraryCollectionPatch struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Visibility  *string `json:"visibility"`
}
type LibraryCommunityFile struct {
	ID          int64  `json:"id"`
	RelPath     string `json:"rel_path"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	Content     []byte `json:"content,omitempty"`
}
type LibraryCommunityInput struct {
	SourceType  string                 `json:"source_type"`
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Repo        string                 `json:"repo"`
	SkillKey    string                 `json:"skill_key"`
	Markdown    string                 `json:"skill_markdown"`
	Files       []LibraryCommunityFile `json:"files"`
}
type LibraryCommunitySkill struct {
	PublicID             string                 `json:"public_id"`
	UserID               int64                  `json:"user_id,omitempty"`
	SourceType           string                 `json:"source_type"`
	Title                string                 `json:"title"`
	Description          string                 `json:"description"`
	Repo                 string                 `json:"canonical_repo"`
	SkillKey             string                 `json:"canonical_skill_key"`
	InstallCmd           string                 `json:"install_cmd"`
	Markdown             string                 `json:"skill_markdown,omitempty"`
	TotalAttachmentBytes int                    `json:"total_attachment_bytes"`
	Status               string                 `json:"status"`
	PreviewToken         string                 `json:"preview_token,omitempty"`
	ReviewNote           string                 `json:"review_note,omitempty"`
	Revision             int64                  `json:"revision"`
	Files                []LibraryCommunityFile `json:"files,omitempty"`
}
type LibraryCommunityCheck struct {
	Repo       string `json:"canonical_repo"`
	SkillKey   string `json:"canonical_skill_key"`
	InstallCmd string `json:"install_cmd"`
	Duplicate  bool   `json:"duplicate"`
	Source     string `json:"source,omitempty"`
	ExistingID string `json:"existing_id,omitempty"`
	Message    string `json:"message,omitempty"`
}

func (d *LibraryCommunityCheck) Error() string { return d.Message }
func (d *LibraryCommunityCheck) Unwrap() error { return ErrLibraryCommunityDuplicate }

type LibraryCommunityAccess struct {
	Owner int64
	Admin bool
	Token string
}
type LibraryCommunityList struct {
	Items        []LibraryCommunitySkill `json:"items"`
	HasMore      bool                    `json:"has_more"`
	GitHubUsed   int                     `json:"github_used"`
	OriginalUsed int                     `json:"original_used"`
}
type LibraryCommunityRepository interface {
	Favorites(context.Context, int64) ([]string, error)
	UpdateFavorites(context.Context, int64, []string, bool) error
	Collections(context.Context, int64) ([]LibraryCollection, error)
	Collection(context.Context, int64, int64, string) (*LibraryCollection, error)
	SaveCollection(context.Context, int64, int64, LibraryCollectionPatch, string) (int64, error)
	DeleteCollection(context.Context, int64, int64) error
	ChangeItems(context.Context, int64, int64, *LibraryCollectionItem, bool, []string) error
	CloneCollection(context.Context, int64, string, string) (int64, error)
	Duplicate(context.Context, string, string, string) (string, error)
	Skills(context.Context, int64, string, int) (*LibraryCommunityList, error)
	Skill(context.Context, string, LibraryCommunityAccess) (*LibraryCommunitySkill, error)
	SaveSkill(context.Context, int64, *LibraryCommunitySkill, bool) error
	DeleteSkill(context.Context, int64, string) error
	ChangeFile(context.Context, int64, string, *LibraryCommunityFile, int64) error
	File(context.Context, string, int64, LibraryCommunityAccess) (*LibraryCommunityFile, error)
	Moderate(context.Context, string, string, string, int64) error
}

type LibraryCommunityService struct {
	repo     LibraryCommunityRepository
	official *LibraryService
	mu       sync.Mutex
	index    map[string]string
	expires  time.Time
	excluded func(context.Context, string, string) (string, error)
}

func NewLibraryCommunityService(repo LibraryCommunityRepository, official *LibraryService) *LibraryCommunityService {
	return &LibraryCommunityService{repo: repo, official: official}
}

// SetExcludedSkillLookup accepts a canonical repository and key and returns an official ID or "".
func (s *LibraryCommunityService) SetExcludedSkillLookup(fn func(context.Context, string, string) (string, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.excluded = fn
}
func invalidLibraryInput() error {
	return app.BadRequest("LIBRARY_INVALID", "请检查条目编号、标题或输入内容")
}
func validLibraryText(v string, n int) bool {
	return utf8.ValidString(v) && !strings.ContainsRune(v, 0) && utf8.RuneCountInString(v) <= n
}
func libraryToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func ValidLibraryFavoriteID(id string) bool {
	return libraryID.MatchString(id) || communityID.MatchString(id)
}

func NormalizeLibraryGitHub(raw, key string) (LibraryCommunityCheck, error) {
	raw = strings.TrimSpace(raw)
	key = strings.ToLower(strings.TrimSpace(key))
	bad := app.BadRequest("LIBRARY_INVALID_REPO", "请输入有效的 GitHub 仓库和 Skill 名称")
	m := githubPath.FindStringSubmatch(raw)
	if m == nil || strings.Contains(raw, "..") || strings.Contains(raw, "/./") || strings.HasSuffix(raw, "/.") || strings.Contains(key, "..") || key != "" && !skillKey.MatchString(key) {
		return LibraryCommunityCheck{}, bad
	}
	repo := strings.ToLower(m[1]) + "/" + strings.TrimSuffix(strings.ToLower(m[2]), ".git")
	cmd := "npx skills add " + repo
	if key != "" {
		cmd += " --skill " + key
	}
	if !skillCommand.MatchString(cmd) {
		return LibraryCommunityCheck{}, bad
	}
	return LibraryCommunityCheck{Repo: repo, SkillKey: key, InstallCmd: cmd}, nil
}

func ValidateLibraryCommunityFile(f *LibraryCommunityFile) error {
	bad := app.BadRequest("LIBRARY_INVALID_FILE", "附件名、扩展名或文件内容不符合要求")
	if len(f.Content) > LibraryCommunityMaxOriginalBytes {
		return ErrLibraryCommunitySize
	}
	if !validLibraryText(f.RelPath, 255) || strings.HasPrefix(f.RelPath, "/") || path.Clean(f.RelPath) != f.RelPath || strings.ContainsAny(f.RelPath, `\:%`) || strings.Contains(f.RelPath, "..") || strings.IndexFunc(f.RelPath, unicode.IsControl) >= 0 || strings.EqualFold(f.RelPath, "SKILL.md") {
		return bad
	}
	ext := strings.ToLower(path.Ext(f.RelPath))
	switch ext {
	case ".md", ".txt", ".json", ".yaml", ".yml":
		if !utf8.Valid(f.Content) || bytes.IndexByte(f.Content, 0) >= 0 {
			return bad
		}
		f.ContentType = "text/plain; charset=utf-8"
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		if ext == ".jpg" {
			ext = ".jpeg"
		}
		f.ContentType = http.DetectContentType(f.Content)
		if f.ContentType != "image/"+ext[1:] {
			return bad
		}
	default:
		return bad
	}
	f.Size = len(f.Content)
	return nil
}

func addOfficialSkill(index map[string]string, item LibraryItem) {
	id := item.text("id")
	if !strings.HasPrefix(id, "skill:") {
		return
	}
	cmd := item.text("install_cmd")
	if h, ok := item["handoff"].(map[string]any); ok && cmd == "" {
		cmd = LibraryItem(h).text("upstream_install")
	}
	fields := strings.Fields(cmd)
	repos := []string{item.text("repo"), item.text("repo_url")}
	keys := []string{item.text("slug"), strings.TrimPrefix(id, "skill:")}
	hasKey := false
	for i, arg := range fields {
		if i+1 >= len(fields) {
			break
		}
		if arg == "add" {
			repos = append(repos, fields[i+1])
		}
		if arg == "--skill" {
			keys = append(keys, fields[i+1])
			hasKey = true
		}
	}
	if !hasKey {
		keys = append(keys, "")
	}
	for _, repo := range repos {
		if repo == "" {
			continue
		}
		for _, key := range keys {
			if key == "" && hasKey {
				continue
			}
			if norm, err := NormalizeLibraryGitHub(repo, key); err == nil {
				index[norm.InstallCmd] = id
			}
		}
	}
}

func (s *LibraryCommunityService) officialMatch(ctx context.Context, check LibraryCommunityCheck) (id, source, message string, err error) {
	s.mu.Lock()
	needRefresh := s.official != nil && s.official.Enabled() && time.Now().After(s.expires)
	cachedIndex := s.index
	lookup := s.excluded
	s.mu.Unlock()

	if needRefresh {
		items, catErr := s.official.catalog(ctx, "skills")
		if catErr != nil {
			return "", "", "", catErr
		}
		index := make(map[string]string, len(items)*2)
		for _, item := range items {
			addOfficialSkill(index, item)
		}
		s.mu.Lock()
		s.index = index
		s.expires = time.Now().Add(time.Minute)
		cachedIndex = index
		s.mu.Unlock()
	}

	if existing := cachedIndex[check.InstallCmd]; existing != "" {
		return existing, "official", "官方实测库已收录该 Skill，请直接查看官方条目", nil
	}
	if lookup != nil {
		exID, exErr := lookup(ctx, check.Repo, check.SkillKey)
		if exErr != nil {
			return "", "", "", exErr
		}
		if exID != "" {
			return exID, "official_excluded", "官方实测排除清单已标记该 Skill，暂不接受社区重复投稿", nil
		}
	}
	if s.official != nil && s.official.Enabled() {
		ex, exErr := s.official.LookupExcludedSkill(ctx, check.Repo)
		if exErr == nil && ex == nil && check.SkillKey != "" {
			if candidate, candErr := s.official.LookupExcludedSkill(ctx, check.SkillKey); candErr == nil && candidate != nil {
				if candidate.Repo == "" || librarySkillKey(candidate.Repo) == check.Repo {
					ex = candidate
				}
			}
		}
		if ex != nil {
			msg := "官方实测已排除该仓库（" + ex.Slug + "）：" + ex.ExcludeReason
			if ex.AlternativeGuidance != "" {
				msg += "；替代建议：" + ex.AlternativeGuidance
			}
			return "excluded:" + ex.Slug, "official_excluded", msg, nil
		}
	}
	return "", "", "", nil
}
func (s *LibraryCommunityService) CheckDuplicate(ctx context.Context, raw, key, exclude string) (*LibraryCommunityCheck, error) {
	d, err := NormalizeLibraryGitHub(raw, key)
	if err != nil {
		return nil, err
	}
	id, source, message, err := s.officialMatch(ctx, d)
	if err != nil {
		return nil, err
	}
	if id != "" {
		d.Duplicate = true
		d.Source = source
		d.ExistingID = id
		d.Message = message
		return &d, nil
	}
	id, err = s.repo.Duplicate(ctx, d.Repo, d.SkillKey, exclude)
	if err != nil {
		return nil, err
	}
	if id != "" {
		d.Duplicate = true
		d.Source = "community"
		d.ExistingID = id
		d.Message = ErrLibraryCommunityDuplicate.Message
	}
	return &d, nil
}
func (s *LibraryCommunityService) Favorites(ctx context.Context, uid int64) ([]string, error) {
	return s.repo.Favorites(ctx, uid)
}
func (s *LibraryCommunityService) UpdateFavorites(ctx context.Context, uid int64, ids []string, remove bool) error {
	if len(ids) > LibraryMaxFavorites {
		return ErrLibraryFavoritesFull
	}
	for _, id := range ids {
		if !ValidLibraryFavoriteID(id) {
			return invalidLibraryInput()
		}
	}
	return s.repo.UpdateFavorites(ctx, uid, ids, remove)
}
func (s *LibraryCommunityService) Collections(ctx context.Context, uid int64) ([]LibraryCollection, error) {
	return s.repo.Collections(ctx, uid)
}
func (s *LibraryCommunityService) Collection(ctx context.Context, uid, id int64) (*LibraryCollection, error) {
	if uid <= 0 || id <= 0 {
		return nil, ErrLibraryCommunityMissing
	}
	return s.repo.Collection(ctx, uid, id, "")
}
func (s *LibraryCommunityService) Share(ctx context.Context, code string) (*LibraryCollection, error) {
	if code == "" {
		return nil, ErrLibraryCommunityMissing
	}
	collection, err := s.repo.Collection(ctx, 0, 0, code)
	if err != nil || s.official == nil || !s.official.cfg.Enabled {
		return collection, err
	}
	// Public shares expose titles only. Catalog outages must not hide the author's notes.
	byTab := make(map[string]map[string]*LibraryCollectionItem)
	for i := range collection.Items {
		item := &collection.Items[i]
		prefix, _, _ := strings.Cut(item.ItemID, ":")
		if tab := libraryTabs[prefix]; tab != "" {
			if byTab[tab] == nil {
				byTab[tab] = make(map[string]*LibraryCollectionItem)
			}
			byTab[tab][item.ItemID] = item
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for tab, wanted := range byTab {
		items, err := s.official.catalog(ctx, tab)
		if err != nil {
			continue
		}
		for _, item := range items {
			if target := wanted[item.text("id")]; target != nil {
				target.Title = item.text("title", "name", "app", "brand", "native_name")
			}
		}
	}
	return collection, nil
}
func (s *LibraryCommunityService) SaveCollection(ctx context.Context, uid, id int64, p LibraryCollectionPatch) (*LibraryCollection, error) {
	if p.Title != nil {
		t := strings.TrimSpace(*p.Title)
		if t == "" || !validLibraryText(t, 120) {
			return nil, invalidLibraryInput()
		}
		p.Title = &t
	}
	if id == 0 && p.Title == nil || p.Description != nil && !validLibraryText(*p.Description, 2000) {
		return nil, invalidLibraryInput()
	}
	if p.Visibility != nil && *p.Visibility != "private" && *p.Visibility != "unlisted" && *p.Visibility != "public" {
		return nil, invalidLibraryInput()
	}
	id, err := s.repo.SaveCollection(ctx, uid, id, p, libraryToken(16))
	if err != nil {
		return nil, err
	}
	return s.Collection(ctx, uid, id)
}
func (s *LibraryCommunityService) DeleteCollection(ctx context.Context, uid, id int64) error {
	return s.repo.DeleteCollection(ctx, uid, id)
}
func (s *LibraryCommunityService) ChangeItems(ctx context.Context, uid, id int64, item *LibraryCollectionItem, remove bool, order []string) error {
	if item != nil {
		if !ValidLibraryFavoriteID(item.ItemID) || !validLibraryText(item.Note, 2000) {
			return invalidLibraryInput()
		}
	} else {
		if order == nil {
			return invalidLibraryInput()
		}
		seen := map[string]bool{}
		for _, v := range order {
			if !ValidLibraryFavoriteID(v) || seen[v] {
				return invalidLibraryInput()
			}
			seen[v] = true
		}
	}
	return s.repo.ChangeItems(ctx, uid, id, item, remove, order)
}
func (s *LibraryCommunityService) Clone(ctx context.Context, uid int64, code string) (*LibraryCollection, error) {
	id, err := s.repo.CloneCollection(ctx, uid, code, libraryToken(16))
	if err != nil {
		return nil, err
	}
	return s.Collection(ctx, uid, id)
}

func (s *LibraryCommunityService) Skills(ctx context.Context, mine int64, status string, page int) (*LibraryCommunityList, error) {
	switch status {
	case "approved", "pending_review", "rejected", "":
	default:
		return nil, invalidLibraryInput()
	}
	return s.repo.Skills(ctx, mine, status, max(1, min(page, 1000000)))
}
func (s *LibraryCommunityService) Skill(ctx context.Context, id string, a LibraryCommunityAccess) (*LibraryCommunitySkill, error) {
	if !communityID.MatchString(id) && a.Token == "" {
		return nil, ErrLibraryCommunityMissing
	}
	skill, err := s.repo.Skill(ctx, id, a)
	if err != nil {
		return nil, err
	}
	if skill.UserID != a.Owner {
		skill.PreviewToken = ""
		if !a.Admin {
			skill.ReviewNote = ""
			skill.UserID = 0
		}
	}
	return skill, nil
}
func (s *LibraryCommunityService) SaveSkill(ctx context.Context, uid int64, id string, in LibraryCommunityInput) (*LibraryCommunitySkill, error) {
	create := id == ""
	if !create {
		old, err := s.Skill(ctx, id, LibraryCommunityAccess{Owner: uid})
		if err != nil {
			return nil, err
		}
		if old.UserID != uid {
			return nil, ErrLibraryCommunityMissing
		}
		if in.SourceType == "" {
			in.SourceType = old.SourceType
		}
		if in.SourceType != old.SourceType {
			return nil, invalidLibraryInput()
		}
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || !validLibraryText(in.Title, 120) || !validLibraryText(in.Description, 2000) {
		return nil, invalidLibraryInput()
	}
	skill := &LibraryCommunitySkill{PublicID: id, UserID: uid, SourceType: in.SourceType, Title: in.Title, Description: in.Description, PreviewToken: libraryToken(24)}
	switch in.SourceType {
	case "github":
		if len(in.Files) > 0 || in.Markdown != "" {
			return nil, invalidLibraryInput()
		}
		d, err := s.CheckDuplicate(ctx, in.Repo, in.SkillKey, id)
		if err != nil {
			return nil, err
		}
		if d.Duplicate {
			return nil, d
		}
		skill.Repo = d.Repo
		skill.SkillKey = d.SkillKey
		skill.InstallCmd = d.InstallCmd
		if create {
			skill.PublicID = "cskill:gh-" + libraryToken(5)
		}
	case "original":
		if strings.TrimSpace(in.Markdown) == "" || !utf8.ValidString(in.Markdown) || strings.ContainsRune(in.Markdown, 0) || in.Repo != "" || in.SkillKey != "" {
			return nil, invalidLibraryInput()
		}
		if len(in.Markdown) > LibraryCommunityMaxOriginalBytes || len(in.Files) > LibraryCommunityMaxAttachmentsPerSkill {
			return nil, ErrLibraryCommunitySize
		}
		if create {
			skill.PublicID = "cskill:orig-" + libraryToken(5)
		}
		skill.Markdown = in.Markdown
		skill.Files = in.Files
		for i := range skill.Files {
			f := &skill.Files[i]
			if err := ValidateLibraryCommunityFile(f); err != nil {
				return nil, err
			}
			skill.TotalAttachmentBytes += f.Size
			if len(skill.Markdown)+skill.TotalAttachmentBytes > LibraryCommunityMaxOriginalBytes {
				return nil, ErrLibraryCommunitySize
			}
		}
	default:
		return nil, invalidLibraryInput()
	}
	if err := s.repo.SaveSkill(ctx, uid, skill, create); err != nil {
		if errors.Is(err, ErrLibraryCommunityDuplicate) {
			existing, _ := s.repo.Duplicate(ctx, skill.Repo, skill.SkillKey, id)
			return nil, &LibraryCommunityCheck{Duplicate: true, Source: "community", ExistingID: existing, Message: ErrLibraryCommunityDuplicate.Message, Repo: skill.Repo, SkillKey: skill.SkillKey, InstallCmd: skill.InstallCmd}
		}
		return nil, err
	}
	return s.Skill(ctx, skill.PublicID, LibraryCommunityAccess{Owner: uid})
}
func (s *LibraryCommunityService) DeleteSkill(ctx context.Context, uid int64, id string) error {
	return s.repo.DeleteSkill(ctx, uid, id)
}
func (s *LibraryCommunityService) ChangeFile(ctx context.Context, uid int64, id string, file *LibraryCommunityFile, remove int64) error {
	if file != nil {
		if err := ValidateLibraryCommunityFile(file); err != nil {
			return err
		}
	} else if remove < 1 {
		return invalidLibraryInput()
	}
	return s.repo.ChangeFile(ctx, uid, id, file, remove)
}
func (s *LibraryCommunityService) File(ctx context.Context, id string, fid int64, a LibraryCommunityAccess) (*LibraryCommunityFile, error) {
	if fid <= 0 || !communityID.MatchString(id) && a.Token == "" {
		return nil, ErrLibraryCommunityMissing
	}
	return s.repo.File(ctx, id, fid, a)
}
func (s *LibraryCommunityService) Moderate(ctx context.Context, id, status, note string, revision int64) error {
	if !validLibraryText(note, 2000) || status != "approved" && status != "rejected" {
		return invalidLibraryInput()
	}
	if status == "approved" {
		skill, err := s.Skill(ctx, id, LibraryCommunityAccess{Admin: true})
		if err != nil {
			return err
		}
		if revision == 0 {
			revision = skill.Revision
		}
		if skill.SourceType == "github" {
			d, err := s.CheckDuplicate(ctx, skill.Repo, skill.SkillKey, id)
			if err != nil {
				return err
			}
			if d.Duplicate {
				return d
			}
		}
	}
	return s.repo.Moderate(ctx, id, status, note, revision)
}
