package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type libraryCommunityRepository struct{ db *sql.DB }

func NewLibraryCommunityRepository(db *sql.DB) service.LibraryCommunityRepository {
	return &libraryCommunityRepository{db}
}

func libraryDBError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrLibraryCommunityMissing
	}
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "23505" {
		switch pg.Constraint {
		case "uq_library_community_skills_active_github_repo":
			return service.ErrLibraryCommunityDuplicate
		case "library_community_skill_files_skill_id_rel_path_key":
			return service.ErrLibraryCommunityChanged
		}
	}
	return err
}
func libraryAffected(res sql.Result, err error) error {
	if err != nil {
		return libraryDBError(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return service.ErrLibraryCommunityMissing
	}
	return nil
}
func (r *libraryCommunityRepository) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return libraryDBError(err)
	}
	return libraryDBError(tx.Commit())
}

// Serialize quota decisions for the same account even when it has no previous rows.
func lockLibraryOwner(ctx context.Context, tx *sql.Tx, uid int64) error {
	return tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=$1 FOR UPDATE", uid).Scan(&uid)
}
func (r *libraryCommunityRepository) Favorites(ctx context.Context, uid int64) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT item_id FROM library_user_favorites WHERE user_id=$1 ORDER BY created_at DESC,item_id`, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (r *libraryCommunityRepository) UpdateFavorites(ctx context.Context, uid int64, ids []string, remove bool) error {
	return r.transaction(ctx, func(tx *sql.Tx) error {
		if err := lockLibraryOwner(ctx, tx, uid); err != nil {
			return err
		}
		if remove {
			_, err := tx.ExecContext(ctx, `DELETE FROM library_user_favorites WHERE user_id=$1 AND item_id=ANY($2::text[])`, uid, pq.Array(ids))
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO library_user_favorites(user_id,item_id)
 SELECT $1, item FROM unnest($2::text[]) WITH ORDINALITY AS t(item,ord) ORDER BY ord DESC ON CONFLICT DO NOTHING`, uid, pq.Array(ids))
		if err != nil {
			return err
		}
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM library_user_favorites WHERE user_id=$1", uid).Scan(&count); err != nil {
			return err
		}
		if count > service.LibraryMaxFavorites {
			return service.ErrLibraryFavoritesFull
		}
		return nil
	})
}

const collectionColumns = `id,title,description,visibility,share_code`

func scanCollection(row rowScanner) (service.LibraryCollection, error) {
	var c service.LibraryCollection
	err := row.Scan(&c.ID, &c.Title, &c.Description, &c.Visibility, &c.ShareCode)
	return c, libraryDBError(err)
}
func (r *libraryCommunityRepository) Collections(ctx context.Context, uid int64) ([]service.LibraryCollection, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+collectionColumns+" FROM library_collections WHERE user_id=$1 ORDER BY updated_at DESC,id DESC", uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.LibraryCollection{}
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (r *libraryCommunityRepository) Collection(ctx context.Context, uid, id int64, code string) (*service.LibraryCollection, error) {
	var c service.LibraryCollection
	err := r.transaction(ctx, func(tx *sql.Tx) error {
		var err error
		c, err = scanCollection(tx.QueryRowContext(ctx, `SELECT `+collectionColumns+` FROM library_collections WHERE
 (user_id=$1 AND id=$2) OR (share_code=$3 AND $3<>'' AND visibility IN ('public','unlisted')) FOR SHARE`, uid, id, code))
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT i.item_id,i.note,COALESCE(s.title,'') FROM library_collection_items i
 LEFT JOIN library_community_skills s ON s.public_id=i.item_id AND s.status='approved'
 WHERE i.collection_id=$1 ORDER BY i.position,i.item_id`, c.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var item service.LibraryCollectionItem
			if err := rows.Scan(&item.ItemID, &item.Note, &item.Title); err != nil {
				return err
			}
			c.Items = append(c.Items, item)
		}
		return rows.Err()
	})
	return &c, err
}
func (r *libraryCommunityRepository) SaveCollection(ctx context.Context, uid, id int64, p service.LibraryCollectionPatch, code string) (int64, error) {
	var err error
	if id == 0 {
		err = r.db.QueryRowContext(ctx, `INSERT INTO library_collections(user_id,title,description,visibility,share_code)
 VALUES($1,$2,COALESCE($3,''),COALESCE($4,'private'),$5) RETURNING id`, uid, p.Title, p.Description, p.Visibility, code).Scan(&id)
	} else {
		err = libraryAffected(r.db.ExecContext(ctx, `UPDATE library_collections SET title=COALESCE($3,title),description=COALESCE($4,description),
 visibility=COALESCE($5,visibility),updated_at=now(),
 share_code=CASE WHEN $5='private' AND visibility<>'private' THEN $6 ELSE share_code END
 WHERE user_id=$1 AND id=$2`, uid, id, p.Title, p.Description, p.Visibility, code))
	}
	return id, err
}
func (r *libraryCommunityRepository) DeleteCollection(ctx context.Context, uid, id int64) error {
	return libraryAffected(r.db.ExecContext(ctx, `DELETE FROM library_collections WHERE user_id=$1 AND id=$2`, uid, id))
}
func (r *libraryCommunityRepository) ChangeItems(ctx context.Context, uid, id int64, item *service.LibraryCollectionItem, remove bool, order []string) error {
	return r.transaction(ctx, func(tx *sql.Tx) error {
		if err := libraryAffected(tx.ExecContext(ctx, `UPDATE library_collections SET updated_at=now() WHERE user_id=$1 AND id=$2`, uid, id)); err != nil {
			return err
		}
		if item == nil {
			var count int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM library_collection_items WHERE collection_id=$1`, id).Scan(&count); err != nil {
				return err
			}
			if count != len(order) {
				return service.ErrLibraryCommunityChanged
			}
			res, err := tx.ExecContext(ctx, `UPDATE library_collection_items SET position=t.ord FROM unnest($2::text[]) WITH ORDINALITY AS t(item,ord)
 WHERE collection_id=$1 AND item_id=t.item`, id, pq.Array(order))
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != int64(count) {
				return service.ErrLibraryCommunityChanged
			}
			return nil
		}
		if remove {
			return libraryAffected(tx.ExecContext(ctx, "DELETE FROM library_collection_items WHERE collection_id=$1 AND item_id=$2", id, item.ItemID))
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO library_collection_items(collection_id,item_id,note,position)
 VALUES($1,$2,$3,(SELECT COALESCE(max(position),0)+1 FROM library_collection_items WHERE collection_id=$1))
 ON CONFLICT(collection_id,item_id) DO UPDATE SET note=excluded.note`, id, item.ItemID, item.Note)
		return err
	})
}
func (r *libraryCommunityRepository) CloneCollection(ctx context.Context, uid int64, code, newCode string) (int64, error) {
	var id int64
	err := r.transaction(ctx, func(tx *sql.Tx) error {
		var source int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM library_collections WHERE share_code=$1 AND visibility IN ('public','unlisted') FOR SHARE`, code).Scan(&source); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `INSERT INTO library_collections(user_id,title,description,share_code)
 SELECT $1,title,description,$2 FROM library_collections WHERE id=$3 RETURNING id`, uid, newCode, source).Scan(&id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO library_collection_items(collection_id,item_id,note,position)
 SELECT $1,item_id,note,position FROM library_collection_items WHERE collection_id=$2`, id, source)
		return err
	})
	return id, err
}

func (r *libraryCommunityRepository) Duplicate(ctx context.Context, repo, key, exclude string) (string, error) {
	var id string
	err := r.db.QueryRowContext(ctx, `SELECT public_id FROM library_community_skills
 WHERE source_type='github' AND canonical_repo=$1 AND canonical_skill_key=$2 AND public_id<>$3 AND status IN ('pending_review','approved')`, repo, key, exclude).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

const skillColumns = `public_id,user_id,source_type,title,description,canonical_repo,canonical_skill_key,install_cmd,total_attachment_bytes,status,preview_token,review_note,revision`

func scanCommunitySkill(row rowScanner, extra ...any) (service.LibraryCommunitySkill, error) {
	var s service.LibraryCommunitySkill
	fields := []any{&s.PublicID, &s.UserID, &s.SourceType, &s.Title, &s.Description, &s.Repo, &s.SkillKey, &s.InstallCmd, &s.TotalAttachmentBytes, &s.Status, &s.PreviewToken, &s.ReviewNote, &s.Revision}
	err := row.Scan(append(fields, extra...)...)
	return s, libraryDBError(err)
}
func (r *libraryCommunityRepository) Skills(ctx context.Context, mine int64, status string, page int) (*service.LibraryCommunityList, error) {
	const size = 30
	result := &service.LibraryCommunityList{Items: []service.LibraryCommunitySkill{}}
	if mine > 0 {
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE source_type='github'),count(*) FILTER (WHERE source_type='original')
 FROM library_community_skills WHERE user_id=$1 AND status IN ('pending_review','approved')`, mine).Scan(&result.GitHubUsed, &result.OriginalUsed); err != nil {
			return nil, err
		}
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+skillColumns+` FROM library_community_skills WHERE status<>'deleted'
 AND ($1::bigint=0 OR user_id=$1) AND ($2='' OR status=$2) ORDER BY updated_at DESC,id DESC LIMIT $3 OFFSET $4`, mine, status, size+1, (page-1)*size)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if len(result.Items) == size {
			result.HasMore = true
			break
		}
		s, err := scanCommunitySkill(rows)
		if err != nil {
			return nil, err
		}
		if mine == 0 {
			s.PreviewToken = ""
			s.ReviewNote = ""
			s.UserID = 0
		}
		result.Items = append(result.Items, s)
	}
	return result, rows.Err()
}

const skillAccess = `s.status<>'deleted' AND (
 ($2<>'' AND s.preview_token=$2) OR
 ($2='' AND s.public_id=$1 AND (s.user_id=$3 OR s.status='approved' OR $4::boolean)))`

func (r *libraryCommunityRepository) Skill(ctx context.Context, id string, a service.LibraryCommunityAccess) (*service.LibraryCommunitySkill, error) {
	var skill service.LibraryCommunitySkill
	err := r.transaction(ctx, func(tx *sql.Tx) error {
		var pk int64
		var md string
		var err error
		skill, err = scanCommunitySkill(tx.QueryRowContext(ctx, `SELECT `+skillColumns+`,id,skill_markdown FROM library_community_skills s WHERE `+skillAccess+` FOR SHARE`, id, a.Token, a.Owner, a.Admin), &pk, &md)
		if err != nil {
			return err
		}
		skill.Markdown = md
		rows, err := tx.QueryContext(ctx, `SELECT id,rel_path,content_type,octet_length(content) FROM library_community_skill_files WHERE skill_id=$1 ORDER BY id`, pk)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var f service.LibraryCommunityFile
			if err := rows.Scan(&f.ID, &f.RelPath, &f.ContentType, &f.Size); err != nil {
				return err
			}
			skill.Files = append(skill.Files, f)
		}
		return rows.Err()
	})
	return &skill, err
}
func (r *libraryCommunityRepository) File(ctx context.Context, id string, fid int64, a service.LibraryCommunityAccess) (*service.LibraryCommunityFile, error) {
	var f service.LibraryCommunityFile
	err := r.db.QueryRowContext(ctx, `SELECT f.rel_path,f.content_type,f.content FROM library_community_skill_files f
 JOIN library_community_skills s ON f.skill_id=s.id WHERE `+skillAccess+` AND f.id=$5`, id, a.Token, a.Owner, a.Admin, fid).Scan(&f.RelPath, &f.ContentType, &f.Content)
	return &f, libraryDBError(err)
}
func checkLibraryFiles(ctx context.Context, tx *sql.Tx, pk int64, markdownBytes int, files []service.LibraryCommunityFile) (int, error) {
	var count, total int
	if pk != 0 {
		if err := tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(octet_length(content)),0) FROM library_community_skill_files WHERE skill_id=$1`, pk).Scan(&count, &total); err != nil {
			return 0, err
		}
	}
	for _, f := range files {
		total += len(f.Content)
	}
	if count+len(files) > service.LibraryCommunityMaxAttachmentsPerSkill || markdownBytes+total > service.LibraryCommunityMaxOriginalBytes {
		return 0, service.ErrLibraryCommunitySize
	}
	return total, nil
}
func insertLibraryFile(ctx context.Context, tx *sql.Tx, pk int64, f service.LibraryCommunityFile) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO library_community_skill_files(skill_id,rel_path,content_type,content) VALUES($1,$2,$3,$4)`, pk, f.RelPath, f.ContentType, f.Content)
	return err
}
func (r *libraryCommunityRepository) SaveSkill(ctx context.Context, uid int64, s *service.LibraryCommunitySkill, create bool) error {
	return r.transaction(ctx, func(tx *sql.Tx) error {
		if err := lockLibraryOwner(ctx, tx, uid); err != nil {
			return err
		}
		var pk int64
		if !create {
			if err := tx.QueryRowContext(ctx, `SELECT id FROM library_community_skills WHERE user_id=$1 AND public_id=$2 AND source_type=$3 AND status<>'deleted' FOR UPDATE`, uid, s.PublicID, s.SourceType).Scan(&pk); err != nil {
				return err
			}
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM library_community_skills WHERE user_id=$1 AND source_type=$2 AND status IN ('pending_review','approved') AND id<>$3`, uid, s.SourceType, pk).Scan(&count); err != nil {
			return err
		}
		limit := service.LibraryCommunityMaxOriginalSkills
		if s.SourceType == "github" {
			limit = service.LibraryCommunityMaxGitHubSkills
		}
		if count >= limit {
			return service.ErrLibraryCommunityQuota
		}
		total, err := checkLibraryFiles(ctx, tx, pk, len(s.Markdown), s.Files)
		if err != nil {
			return err
		}
		if create {
			err = tx.QueryRowContext(ctx, `INSERT INTO library_community_skills
 (user_id,public_id,source_type,title,description,canonical_repo,canonical_skill_key,install_cmd,skill_markdown,total_attachment_bytes,preview_token)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`, uid, s.PublicID, s.SourceType, s.Title, s.Description, s.Repo, s.SkillKey, s.InstallCmd, s.Markdown, total, s.PreviewToken).Scan(&pk)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE library_community_skills SET title=$2,description=$3,canonical_repo=$4,canonical_skill_key=$5,install_cmd=$6,
 skill_markdown=$7,total_attachment_bytes=$8,status='pending_review',review_note='',revision=revision+1,updated_at=now() WHERE id=$1`, pk, s.Title, s.Description, s.Repo, s.SkillKey, s.InstallCmd, s.Markdown, total)
		}
		if err != nil {
			return err
		}
		for _, f := range s.Files {
			if err := insertLibraryFile(ctx, tx, pk, f); err != nil {
				return err
			}
		}
		return nil
	})
}
func (r *libraryCommunityRepository) DeleteSkill(ctx context.Context, uid int64, id string) error {
	return libraryAffected(r.db.ExecContext(ctx, `UPDATE library_community_skills SET status='deleted',updated_at=now(),revision=revision+1 WHERE user_id=$1 AND public_id=$2 AND status<>'deleted'`, uid, id))
}
func (r *libraryCommunityRepository) ChangeFile(ctx context.Context, uid int64, id string, file *service.LibraryCommunityFile, remove int64) error {
	return r.transaction(ctx, func(tx *sql.Tx) error {
		var pk int64
		var md int
		if err := tx.QueryRowContext(ctx, `SELECT id,octet_length(skill_markdown) FROM library_community_skills
 WHERE user_id=$1 AND public_id=$2 AND source_type='original' AND status<>'deleted' FOR UPDATE`, uid, id).Scan(&pk, &md); err != nil {
			return err
		}
		var add []service.LibraryCommunityFile
		if file == nil {
			if err := libraryAffected(tx.ExecContext(ctx, "DELETE FROM library_community_skill_files WHERE skill_id=$1 AND id=$2", pk, remove)); err != nil {
				return err
			}
		} else {
			add = append(add, *file)
		}
		total, err := checkLibraryFiles(ctx, tx, pk, md, add)
		if err != nil {
			return err
		}
		if file != nil {
			if err := insertLibraryFile(ctx, tx, pk, *file); err != nil {
				return err
			}
		}
		// Never publish unreviewed changes or reactivate a rejected entry outside the quota transaction.
		_, err = tx.ExecContext(ctx, `UPDATE library_community_skills SET total_attachment_bytes=$2,revision=revision+1,updated_at=now(),
 status=CASE WHEN status='approved' THEN 'pending_review' ELSE status END,
 review_note=CASE WHEN status='approved' THEN '' ELSE review_note END WHERE id=$1`, pk, total)
		return err
	})
}
func (r *libraryCommunityRepository) Moderate(ctx context.Context, id, status, note string, revision int64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE library_community_skills SET status=$2,review_note=$3,revision=revision+1,updated_at=now()
 WHERE public_id=$1 AND status='pending_review' AND ($4::bigint=0 OR revision=$4)`, id, status, note, revision)
	if err != nil {
		return libraryDBError(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return service.ErrLibraryCommunityChanged
	}
	return nil
}
