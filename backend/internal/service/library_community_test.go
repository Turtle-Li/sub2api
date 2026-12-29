package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestLibraryCommunityGitHubAndIDs(t *testing.T) {
	for _, raw := range []string{"https://github.com/Owner/Repo", "https://github.com/Owner/Repo.git", "github.com/Owner/Repo/tree/main/a", "https://github.com/Owner/Repo/blob/main/x/SKILL.md", "Owner/Repo"} {
		d, err := NormalizeLibraryGitHub(raw, "Foo-1")
		require.NoError(t, err)
		require.Equal(t, "owner/repo", d.Repo)
		require.Equal(t, "npx skills add owner/repo --skill foo-1", d.InstallCmd)
	}
	for _, raw := range []string{"http://github.com/a/b", "https://user@github.com/a/b", "https://github.com.evil/a/b", "a/b/tree/../x", "a/b/blob/%2e%2e", "a/b?x", "a/b#x", "a/b;ls", "-a/b", "a/-b", "a/" + strings.Repeat("a", 101)} {
		_, err := NormalizeLibraryGitHub(raw, "")
		require.Error(t, err, raw)
	}
	for _, key := range []string{"../a", "--flag", "a b", "a;sh", "a\nb"} {
		_, err := NormalizeLibraryGitHub("a/b", key)
		require.Error(t, err)
	}
	for _, id := range []string{"skill:demo", "guide:abc", "ad:1", "aso:2", "dir:3", "cskill:gh-abcdef", "cskill:orig-1234567890"} {
		require.True(t, ValidLibraryFavoriteID(id))
	}
	for _, id := range []string{"cskill:gh-A123456", "cskill:abc", "cskill:orig-a", "skill:a/b", "user:42"} {
		require.False(t, ValidLibraryFavoriteID(id))
	}
}

func TestLibraryCommunityAttachments(t *testing.T) {
	for _, ext := range []string{".md", ".txt", ".json", ".yaml", ".yml"} {
		f := &LibraryCommunityFile{RelPath: "docs/测试" + ext, Content: []byte("示例")}
		require.NoError(t, ValidateLibraryCommunityFile(f))
		require.Equal(t, 6, f.Size)
	}
	for _, name := range []string{"a.sh", "a.js", "a.ts", "a.py", "a.html", "a.svg", "a.exe", "a.zip", "a.jpg", "a.png", "a.gif", "a.webp", "../a.md", "/a.md", "a\\b.txt", "SKILL.md", "x\n.txt"} {
		require.Error(t, ValidateLibraryCommunityFile(&LibraryCommunityFile{RelPath: name, Content: []byte("<script>")}), name)
	}
	for _, b := range [][]byte{{0}, {255}, make([]byte, LibraryCommunityMaxOriginalBytes+1)} {
		require.Error(t, ValidateLibraryCommunityFile(&LibraryCommunityFile{RelPath: "a.txt", Content: b}))
	}
	f := &LibraryCommunityFile{RelPath: "logo.PNG", Content: []byte("\x89PNG\r\n\x1a\n")}
	require.NoError(t, ValidateLibraryCommunityFile(f))
	require.Equal(t, "image/png", f.ContentType)
	s := NewLibraryCommunityService(nil, nil)
	_, err := s.SaveSkill(t.Context(), 1, "", LibraryCommunityInput{SourceType: "original", Title: "X", Markdown: strings.Repeat("x", 5<<20), Files: []LibraryCommunityFile{*f}})
	require.ErrorIs(t, err, ErrLibraryCommunitySize)
	_, err = s.SaveSkill(t.Context(), 1, "", LibraryCommunityInput{SourceType: "original", Title: "X", Markdown: "ok", Files: make([]LibraryCommunityFile, 11)})
	require.ErrorIs(t, err, ErrLibraryCommunitySize)
}

type libraryCheckRepo struct {
	LibraryCommunityRepository
	duplicate string
	conflict  bool
}

func (r libraryCheckRepo) Collection(_ context.Context, uid, id int64, code string) (*LibraryCollection, error) {
	if uid != 0 || id != 0 || code != "share" {
		return nil, ErrLibraryCommunityMissing
	}
	return &LibraryCollection{Items: []LibraryCollectionItem{
		{ItemID: "skill:one", Note: "公开备注"},
		{ItemID: "skill:missing", Note: "归档"},
		{ItemID: "cskill:orig-abcdef", Title: "原创"},
	}}, nil
}

func TestLibraryCommunityShareTitles(t *testing.T) {
	official := NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: libraryFixture(t)}})
	s := NewLibraryCommunityService(libraryCheckRepo{}, official)
	shared, err := s.Share(t.Context(), "share")
	require.NoError(t, err)
	require.Equal(t, "Design Kit", shared.Items[0].Title)
	require.Equal(t, "公开备注", shared.Items[0].Note)
	require.Equal(t, "归档", shared.Items[1].Note)
	require.Equal(t, "原创", shared.Items[2].Title)
	data, err := json.Marshal(shared)
	require.NoError(t, err)
	require.NotContains(t, string(data), "install_cmd")
	_, err = s.Share(t.Context(), "private")
	require.ErrorIs(t, err, ErrLibraryCommunityMissing)
}

func (r libraryCheckRepo) Duplicate(context.Context, string, string, string) (string, error) {
	return r.duplicate, nil
}
func (r libraryCheckRepo) SaveSkill(context.Context, int64, *LibraryCommunitySkill, bool) error {
	if r.conflict {
		return ErrLibraryCommunityDuplicate
	}
	return nil
}
func (r libraryCheckRepo) Skill(context.Context, string, LibraryCommunityAccess) (*LibraryCommunitySkill, error) {
	return &LibraryCommunitySkill{UserID: 7, ReviewNote: "private", PreviewToken: "secret", Markdown: "readable"}, nil
}
func TestLibraryCommunityOfficialAndUniqueRace(t *testing.T) {
	root := libraryFixture(t)
	var items []LibraryItem
	for i := range 101 {
		items = append(items, LibraryItem{"id": fmt.Sprintf("skill:s%d", i), "repo": "org/mono", "slug": fmt.Sprintf("s%d", i), "install_cmd": fmt.Sprintf("npx skills add org/mono --skill key%d", i)})
	}
	items = append(items, LibraryItem{"id": "skill:extra", "repo_url": "https://github.com/EX/repo.git"})
	data, err := json.Marshal(map[string]any{"items": items})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "_curated", "catalog_skills.json"), data, 0600))
	s := NewLibraryCommunityService(libraryCheckRepo{}, NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: root}}))
	for _, key := range []string{"s100", "KEY100"} {
		d, err := s.CheckDuplicate(t.Context(), "ORG/mono", key, "")
		require.NoError(t, err)
		require.True(t, d.Duplicate)
		require.Equal(t, "official", d.Source)
		require.Equal(t, "skill:s100", d.ExistingID)
	}
	d, err := s.CheckDuplicate(t.Context(), "org/mono", "different", "")
	require.NoError(t, err)
	require.False(t, d.Duplicate)
	d, err = s.CheckDuplicate(t.Context(), "ex/repo", "", "")
	require.NoError(t, err)
	require.True(t, d.Duplicate)
	s.SetExcludedSkillLookup(func(_ context.Context, repo, key string) (string, error) {
		require.Equal(t, "other/repo", repo)
		return "skill:excluded", nil
	})
	d, err = s.CheckDuplicate(t.Context(), "other/Repo", "", "")
	require.NoError(t, err)
	require.Equal(t, "official_excluded", d.Source)
	require.Equal(t, "skill:excluded", d.ExistingID)

	// Built-in official catalog_skills_excluded.json integration check.
	exRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(exRoot, "_curated"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(exRoot, "_curated", "catalog_skills.json"), []byte(`{"items":[]}`), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(exRoot, "_curated", "catalog_skills_excluded.json"), []byte(`{"items":[{"slug":"superdesign","name":"superdesign","repo":"superdesigndev/superdesign","exclude_reason":"仓库已归档不再维护","alternative_guidance":"改用 impeccable"}]}`), 0600))
	officialWithEx := NewLibraryService(&config.Config{Library: config.LibraryConfig{Enabled: true, LocalDir: exRoot}})
	sEx := NewLibraryCommunityService(libraryCheckRepo{}, officialWithEx)
	d, err = sEx.CheckDuplicate(t.Context(), "https://github.com/superdesigndev/superdesign.git", "", "")
	require.NoError(t, err)
	require.True(t, d.Duplicate)
	require.Equal(t, "official_excluded", d.Source)
	require.Equal(t, "excluded:superdesign", d.ExistingID)
	require.Contains(t, d.Message, "仓库已归档不再维护")
	require.Contains(t, d.Message, "改用 impeccable")
	for _, repo := range []libraryCheckRepo{{duplicate: "cskill:gh-1234567890"}, {conflict: true}} {
		s = NewLibraryCommunityService(repo, nil)
		_, err = s.SaveSkill(t.Context(), 1, "", LibraryCommunityInput{SourceType: "github", Repo: "org/new", Title: "New"})
		var conflict *LibraryCommunityCheck
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, "community", conflict.Source)
		require.True(t, conflict.Duplicate)
	}
}
func TestLibraryCommunityPrivateFields(t *testing.T) {
	s := NewLibraryCommunityService(libraryCheckRepo{}, nil)
	for _, a := range []LibraryCommunityAccess{{Token: "secret"}, {Owner: 8}, {Admin: true}} {
		item, err := s.Skill(t.Context(), "cskill:orig-abcdef", a)
		require.NoError(t, err)
		require.Empty(t, item.PreviewToken)
		require.Equal(t, "readable", item.Markdown)
		if !a.Admin {
			require.Empty(t, item.ReviewNote)
			require.Zero(t, item.UserID)
		}
	}
	item, err := s.Skill(t.Context(), "cskill:orig-abcdef", LibraryCommunityAccess{Owner: 7})
	require.NoError(t, err)
	require.Equal(t, "secret", item.PreviewToken)
	require.Error(t, s.ChangeItems(t.Context(), 7, 1, nil, false, []string{"skill:a", "skill:a"}))
	require.ErrorIs(t, s.UpdateFavorites(t.Context(), 7, make([]string, 301), false), ErrLibraryFavoritesFull)
}
