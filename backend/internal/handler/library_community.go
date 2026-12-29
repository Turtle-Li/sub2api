package handler

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	app "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type LibraryCommunityHandler struct {
	svc *service.LibraryCommunityService
}

func NewLibraryCommunityHandler(svc *service.LibraryCommunityService) *LibraryCommunityHandler {
	return &LibraryCommunityHandler{svc}
}

func libraryReply(c *gin.Context, data any, err error) {
	c.Header("Cache-Control", "private, no-store")
	if err == nil {
		response.Success(c, data)
		return
	}
	var d *service.LibraryCommunityCheck
	if errors.As(err, &d) {
		c.JSON(http.StatusConflict, response.Response{Code: http.StatusConflict, Message: d.Message, Reason: "LIBRARY_DUPLICATE", Data: d, Metadata: map[string]string{"source": d.Source, "existing_id": d.ExistingID, "duplicate": "true"}})
		return
	}
	code, status := app.ToHTTP(err)
	if code >= 500 {
		response.Error(c, code, "灵感库暂时不可用，请稍后再试")
		return
	}
	response.ErrorWithDetails(c, code, status.Message, status.Reason, status.Metadata)
}
func libraryBody(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		response.BadRequest(c, "请求内容无效")
		return false
	}
	return true
}
func libraryNumber(c *gin.Context, key string) int64 {
	id, err := strconv.ParseInt(c.Param(key), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "编号无效")
		return 0
	}
	return id
}
func libraryOwner(c *gin.Context) int64 {
	a, _ := middleware.GetAuthSubjectFromContext(c)
	return a.UserID
}
func (h *LibraryCommunityHandler) Favorites(c *gin.Context) {
	ids, err := h.svc.Favorites(c.Request.Context(), libraryOwner(c))
	libraryReply(c, gin.H{"item_ids": ids}, err)
}
func (h *LibraryCommunityHandler) UpdateFavorites(c *gin.Context) {
	ids := []string{c.Param("itemId")}
	if c.Request.Method == http.MethodPost {
		var body struct {
			IDs []string `json:"item_ids"`
		}
		if !libraryBody(c, &body) {
			return
		}
		ids = body.IDs
	}
	libraryReply(c, true, h.svc.UpdateFavorites(c.Request.Context(), libraryOwner(c), ids, c.Request.Method == http.MethodDelete))
}
func (h *LibraryCommunityHandler) Collections(c *gin.Context) {
	data, err := h.svc.Collections(c.Request.Context(), libraryOwner(c))
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) Collection(c *gin.Context) {
	id := libraryNumber(c, "id")
	if id == 0 {
		return
	}
	data, err := h.svc.Collection(c.Request.Context(), libraryOwner(c), id)
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) SaveCollection(c *gin.Context) {
	var id int64
	if c.Request.Method == http.MethodPatch {
		id = libraryNumber(c, "id")
		if id == 0 {
			return
		}
	}
	var p service.LibraryCollectionPatch
	if !libraryBody(c, &p) {
		return
	}
	data, err := h.svc.SaveCollection(c.Request.Context(), libraryOwner(c), id, p)
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) DeleteCollection(c *gin.Context) {
	id := libraryNumber(c, "id")
	if id == 0 {
		return
	}
	libraryReply(c, true, h.svc.DeleteCollection(c.Request.Context(), libraryOwner(c), id))
}
func (h *LibraryCommunityHandler) ChangeItem(c *gin.Context) {
	id := libraryNumber(c, "id")
	if id == 0 {
		return
	}
	var item service.LibraryCollectionItem
	remove := c.Request.Method == http.MethodDelete
	if !remove && c.Request.ContentLength != 0 && !libraryBody(c, &item) {
		return
	}
	item.ItemID = c.Param("itemId")
	libraryReply(c, true, h.svc.ChangeItems(c.Request.Context(), libraryOwner(c), id, &item, remove, nil))
}
func (h *LibraryCommunityHandler) Reorder(c *gin.Context) {
	id := libraryNumber(c, "id")
	if id == 0 {
		return
	}
	var body struct {
		IDs []string `json:"item_ids"`
	}
	if !libraryBody(c, &body) {
		return
	}
	libraryReply(c, true, h.svc.ChangeItems(c.Request.Context(), libraryOwner(c), id, nil, false, body.IDs))
}
func (h *LibraryCommunityHandler) Share(c *gin.Context) {
	data, err := h.svc.Share(c.Request.Context(), c.Param("code"))
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) Clone(c *gin.Context) {
	data, err := h.svc.Clone(c.Request.Context(), libraryOwner(c), c.Param("code"))
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) list(c *gin.Context, mine int64, status string) {
	page, _ := strconv.Atoi(c.Query("page"))
	data, err := h.svc.Skills(c.Request.Context(), mine, status, page)
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) Approved(c *gin.Context) { h.list(c, 0, "approved") }
func (h *LibraryCommunityHandler) Mine(c *gin.Context)     { h.list(c, libraryOwner(c), "") }
func (h *LibraryCommunityHandler) AdminList(c *gin.Context) {
	h.list(c, 0, c.DefaultQuery("status", "pending_review"))
}
func (h *LibraryCommunityHandler) detail(c *gin.Context, a service.LibraryCommunityAccess) {
	data, err := h.svc.Skill(c.Request.Context(), c.Param("id"), a)
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) Skill(c *gin.Context) {
	h.detail(c, service.LibraryCommunityAccess{Owner: libraryOwner(c)})
}
func (h *LibraryCommunityHandler) AdminSkill(c *gin.Context) {
	h.detail(c, service.LibraryCommunityAccess{Admin: true})
}
func (h *LibraryCommunityHandler) Preview(c *gin.Context) {
	h.detail(c, service.LibraryCommunityAccess{Token: c.Param("token")})
}
func (h *LibraryCommunityHandler) CheckDuplicate(c *gin.Context) {
	var body struct {
		Repo string `json:"repo"`
		Key  string `json:"skill_key"`
		ID   string `json:"exclude_id"`
	}
	if !libraryBody(c, &body) {
		return
	}
	if body.ID != "" {
		s, err := h.svc.Skill(c.Request.Context(), body.ID, service.LibraryCommunityAccess{Owner: libraryOwner(c)})
		if err != nil || s.UserID != libraryOwner(c) {
			libraryReply(c, nil, service.ErrLibraryCommunityMissing)
			return
		}
	}
	data, err := h.svc.CheckDuplicate(c.Request.Context(), body.Repo, body.Key, body.ID)
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) SaveSkill(c *gin.Context) {
	var body service.LibraryCommunityInput
	id := c.Param("id")
	uid := libraryOwner(c)
	if id != "" {
		s, err := h.svc.Skill(c.Request.Context(), id, service.LibraryCommunityAccess{Owner: uid})
		if err != nil || s.UserID != uid {
			libraryReply(c, nil, service.ErrLibraryCommunityMissing)
			return
		}
		body = service.LibraryCommunityInput{SourceType: s.SourceType, Title: s.Title, Description: s.Description, Repo: s.Repo, SkillKey: s.SkillKey, Markdown: s.Markdown}
	}
	if !libraryBody(c, &body) {
		return
	}
	data, err := h.svc.SaveSkill(c.Request.Context(), uid, id, body)
	libraryReply(c, data, err)
}
func (h *LibraryCommunityHandler) DeleteSkill(c *gin.Context) {
	libraryReply(c, true, h.svc.DeleteSkill(c.Request.Context(), libraryOwner(c), c.Param("id")))
}
func (h *LibraryCommunityHandler) Upload(c *gin.Context) {
	// Read the bounded part directly, without multipart temporary files.
	reader, err := c.Request.MultipartReader()
	if err != nil {
		response.BadRequest(c, "请选择附件")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		response.BadRequest(c, "请选择附件")
		return
	}
	_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil {
		response.BadRequest(c, "文件名无效")
		return
	}
	content, err := io.ReadAll(io.LimitReader(part, service.LibraryCommunityMaxOriginalBytes+1))
	if err != nil {
		response.BadRequest(c, "无法读取附件")
		return
	}
	f := &service.LibraryCommunityFile{RelPath: params["filename"], Content: content}
	libraryReply(c, true, h.svc.ChangeFile(c.Request.Context(), libraryOwner(c), c.Param("id"), f, 0))
}
func (h *LibraryCommunityHandler) DeleteFile(c *gin.Context) {
	fid := libraryNumber(c, "fileId")
	if fid == 0 {
		return
	}
	libraryReply(c, true, h.svc.ChangeFile(c.Request.Context(), libraryOwner(c), c.Param("id"), nil, fid))
}
func (h *LibraryCommunityHandler) File(c *gin.Context) {
	role, _ := middleware.GetUserRoleFromContext(c)
	h.serveFile(c, service.LibraryCommunityAccess{Owner: libraryOwner(c), Admin: role == service.RoleAdmin})
}
func (h *LibraryCommunityHandler) PreviewFile(c *gin.Context) {
	h.serveFile(c, service.LibraryCommunityAccess{Token: c.Param("token")})
}
func (h *LibraryCommunityHandler) serveFile(c *gin.Context, a service.LibraryCommunityAccess) {
	fid := libraryNumber(c, "fileId")
	if fid == 0 {
		return
	}
	f, err := h.svc.File(c.Request.Context(), c.Param("id"), fid, a)
	if err != nil {
		libraryReply(c, nil, err)
		return
	}
	disposition := "attachment"
	switch f.ContentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		disposition = "inline"
	}
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.RelPath}))
	c.Data(http.StatusOK, f.ContentType, f.Content)
}
func (h *LibraryCommunityHandler) moderate(c *gin.Context, status string) {
	var body struct {
		Note     string `json:"review_note"`
		Revision int64  `json:"revision"`
	}
	if c.Request.ContentLength != 0 && !libraryBody(c, &body) {
		return
	}
	libraryReply(c, true, h.svc.Moderate(c.Request.Context(), c.Param("id"), status, body.Note, body.Revision))
}
func (h *LibraryCommunityHandler) Approve(c *gin.Context) { h.moderate(c, "approved") }
func (h *LibraryCommunityHandler) Reject(c *gin.Context)  { h.moderate(c, "rejected") }
