package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const digitalAssetUploadMaxBodyBytes int64 = service.DigitalAssetMaxVideoBytes + (5 << 20)

func parseDigitalAssetFilter(c *gin.Context) service.DigitalAssetListFilter {
	rawType := strings.ToLower(strings.TrimSpace(c.Query("type")))
	if rawType == "" {
		rawType = strings.ToLower(strings.TrimSpace(c.Query("asset_type")))
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(c.Query("offset")))
	return service.DigitalAssetListFilter{
		AssetType: service.DigitalAssetType(rawType),
		Query:     strings.TrimSpace(c.Query("q")),
		Limit:     limit,
		Offset:    offset,
	}
}

func (h *TeamWorkspaceHandler) ListDigitalAssetTypes(c *gin.Context) {
	response.Success(c, gin.H{
		"types":           service.DigitalAssetTypeRegistry(),
		"storage_enabled": h.mediaCloud != nil && h.mediaCloud.DigitalAssetObjectStoreEnabled(),
	})
}

func (h *TeamWorkspaceHandler) GetPersonalStorageQuota(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	q, err := store.GetPersonalStorageQuota(c.Request.Context(), actor)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if q != nil && (h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled()) {
		q.StorageEnabled = false
	}
	response.Success(c, q)
}

func (h *TeamWorkspaceHandler) GetTeamStorageQuota(c *gin.Context) {
	teamID, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	// Verify caller is an active member of this team before exposing storage usage.
	if _, err := store.ListTeamDigitalAssets(c.Request.Context(), teamID, actor, service.DigitalAssetListFilter{Limit: 1}); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	q, err := store.GetTeamStorageQuota(c.Request.Context(), teamID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if q != nil && (h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled()) {
		q.StorageEnabled = false
	}
	response.Success(c, q)
}

func (h *TeamWorkspaceHandler) ListPersonalDigitalAssets(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	view, err := store.ListPersonalDigitalAssets(c.Request.Context(), actor, parseDigitalAssetFilter(c))
	if err == nil && view != nil && view.StorageQuota != nil && (h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled()) {
		view.StorageQuota.StorageEnabled = false
	}
	teamResult(c, view, err, false)
}

func (h *TeamWorkspaceHandler) CreatePersonalDigitalAsset(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.DigitalAssetCreate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.CreatePersonalDigitalAsset(c.Request.Context(), actor, in)
	teamResult(c, rec, err, true)
}

func (h *TeamWorkspaceHandler) ListUsableDigitalAssets(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	items, err := store.ListUsableDigitalAssets(c.Request.Context(), actor, parseDigitalAssetFilter(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *TeamWorkspaceHandler) GetDigitalAsset(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.GetDigitalAssetForUser(c.Request.Context(), actor, c.Param("public_id"))
	teamResult(c, rec, err, false)
}

type digitalAssetPatchBody struct {
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	Tags        *[]string      `json:"tags"`
	Spec        map[string]any `json:"spec"`
}

func (h *TeamWorkspaceHandler) UpdateDigitalAsset(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	body, ok := teamBody[digitalAssetPatchBody](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	in := service.DigitalAssetUpdate{
		Name:        body.Name,
		Description: body.Description,
		Spec:        body.Spec,
	}
	if body.Tags != nil {
		in.Tags = *body.Tags
		in.TagsSet = true
	}
	if body.Spec != nil {
		existing, getErr := store.GetDigitalAssetForUser(c.Request.Context(), actor, c.Param("public_id"))
		if getErr != nil {
			response.ErrorFrom(c, getErr)
			return
		}
		if existing.AssetType == service.DigitalAssetTypeCharacterCard {
			targetName := existing.Name
			if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
				targetName = strings.TrimSpace(*in.Name)
			}
			spec, specErr := service.NormalizeCharacterCardSpec(targetName, body.Spec)
			if specErr != nil {
				response.ErrorFrom(c, specErr)
				return
			}
			visible, bindErr := loadCharacterBindings(c.Request.Context(), store, actor, spec.BindingIDs(), true)
			if bindErr != nil {
				response.ErrorFrom(c, bindErr)
				return
			}
			if verifyErr := visible.Verify(&spec); verifyErr != nil {
				response.ErrorFrom(c, verifyErr)
				return
			}
			in.Spec = spec.Map()
		}
	}
	rec, err := store.UpdateDigitalAsset(c.Request.Context(), actor, c.Param("public_id"), in)
	teamResult(c, rec, err, false)
}

func (h *TeamWorkspaceHandler) DeleteDigitalAsset(c *gin.Context) {
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	keys, err := store.DeleteDigitalAssetWithKeys(c.Request.Context(), actor, c.Param("public_id"))
	if err == nil && len(keys) > 0 && h.mediaCloud != nil {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 10*time.Second)
		_ = h.mediaCloud.DeleteDigitalAssetObjects(cleanCtx, keys)
		cancel()
	}
	teamMutationResult(c, err)
}

type digitalAssetShareBody struct {
	TeamID int64 `json:"team_id"`
}

func (h *TeamWorkspaceHandler) SharePersonalAssetToTeam(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	body, ok := teamBody[digitalAssetShareBody](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	share, err := store.SharePersonalAssetToTeam(c.Request.Context(), actor, c.Param("public_id"), body.TeamID)
	teamResult(c, share, err, true)
}

func (h *TeamWorkspaceHandler) UnsharePersonalAssetFromTeam(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	teamID, ok := teamParam(c, "team_id")
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	err := store.UnsharePersonalAssetFromTeam(c.Request.Context(), actor, c.Param("public_id"), teamID)
	teamMutationResult(c, err)
}

func (h *TeamWorkspaceHandler) ListTeamDigitalAssets(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	view, err := store.ListTeamDigitalAssets(c.Request.Context(), team, actor, parseDigitalAssetFilter(c))
	if err == nil && view != nil && view.StorageQuota != nil && (h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled()) {
		view.StorageQuota.StorageEnabled = false
	}
	teamResult(c, view, err, false)
}

func (h *TeamWorkspaceHandler) CreateTeamDigitalAsset(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.DigitalAssetCreate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.CreateTeamDigitalAsset(c.Request.Context(), team, actor, in)
	teamResult(c, rec, err, true)
}

// detectDigitalAssetMIME inspects actual file header magic bytes (not trusting client filename or headers).
func detectDigitalAssetMIME(head []byte, fallbackHeaderCT string) string {
	if len(head) >= 12 {
		// MP4 / QuickTime ISO BMFF container: bytes 4..8 == "ftyp"
		if string(head[4:8]) == "ftyp" {
			brand := strings.ToLower(string(head[8:12]))
			if brand == "qt  " {
				return "video/quicktime"
			}
			if brand == "m4a " {
				return "audio/mp4"
			}
			return "video/mp4"
		}
		// WebM / Matroska EBML header
		if bytes.HasPrefix(head, []byte{0x1A, 0x45, 0xDF, 0xA3}) {
			return "video/webm"
		}
		// RIFF WAVE / WEBP
		if string(head[0:4]) == "RIFF" {
			if string(head[8:12]) == "WEBP" {
				return "image/webp"
			}
			if string(head[8:12]) == "WAVE" {
				return "audio/wav"
			}
		}
		// FLAC
		if string(head[0:4]) == "fLaC" {
			return "audio/flac"
		}
		// OGG
		if string(head[0:4]) == "OggS" {
			return "audio/ogg"
		}
		// MP3 (ID3 tag or MPEG frame sync)
		if string(head[0:3]) == "ID3" || (head[0] == 0xFF && (head[1]&0xE0) == 0xE0) {
			return "audio/mpeg"
		}
	}
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(head), ";")[0]))
	if detected != "" && detected != "application/octet-stream" {
		return detected
	}
	return strings.ToLower(strings.TrimSpace(strings.Split(fallbackHeaderCT, ";")[0]))
}

// UploadDigitalAssetItem handles POST /api/v1/assets/:public_id/items (multipart/form-data).
// Enforces owner/team-manager write permission, slot & magic-byte media validation,
// space-isolated object storage keys, and transactional storage quota enforcement.
func (h *TeamWorkspaceHandler) UploadDigitalAssetItem(c *gin.Context) {
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	if h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled() {
		response.Error(c, http.StatusServiceUnavailable, "云对象存储暂未开启，无法上传数字资产文件")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, digitalAssetUploadMaxBodyBytes)
	if err := c.Request.ParseMultipartForm(8 << 20); err != nil {
		response.Error(c, http.StatusRequestEntityTooLarge, "上传请求体过大或表单格式无效")
		return
	}
	if c.Request.MultipartForm != nil {
		defer func() { _ = c.Request.MultipartForm.RemoveAll() }()
	}

	publicID := strings.TrimSpace(c.Param("public_id"))
	slot := strings.ToLower(strings.TrimSpace(c.PostForm("slot")))
	title := strings.TrimSpace(c.PostForm("title"))
	width, _ := strconv.Atoi(strings.TrimSpace(c.PostForm("width")))
	height, _ := strconv.Atoi(strings.TrimSpace(c.PostForm("height")))
	durationMS, _ := strconv.Atoi(strings.TrimSpace(c.PostForm("duration_ms")))

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		response.BadRequest(c, "请选择要上传的媒体文件")
		return
	}
	defer func() { _ = file.Close() }()

	if title == "" && header != nil {
		title = strings.TrimSpace(path.Base(header.Filename))
	}

	// Stage to a temporary file while probing magic bytes, exact size, and SHA256.
	tmpFile, err := os.CreateTemp("", "sub2-da-upload-*")
	if err != nil {
		response.InternalError(c, "临时文件创建失败")
		return
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	hasher := sha256.New()
	var headBuf [512]byte
	headN, readErr := io.ReadFull(file, headBuf[:])
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		response.BadRequest(c, "读取上传文件失败")
		return
	}
	if headN == 0 {
		response.BadRequest(c, "上传文件不能为空")
		return
	}
	if _, err := tmpFile.Write(headBuf[:headN]); err != nil {
		response.InternalError(c, "写入临时文件失败")
		return
	}
	_, _ = hasher.Write(headBuf[:headN])

	limitRemaining := service.DigitalAssetMaxVideoBytes - int64(headN) + 1
	copied, err := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(file, limitRemaining))
	if err != nil {
		response.BadRequest(c, "读取上传文件失败")
		return
	}
	totalSize := int64(headN) + copied
	if totalSize > service.DigitalAssetMaxVideoBytes {
		response.ErrorFrom(c, service.ErrDigitalAssetFileTooLarge)
		return
	}

	// Verify write permission & pre-check space storage quota BEFORE uploading to object storage.
	target, err := store.PrepareDigitalAssetUpload(c.Request.Context(), actor, publicID, slot, totalSize)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	fallbackCT := ""
	if header != nil {
		fallbackCT = header.Header.Get("Content-Type")
	}
	detectedMIME := detectDigitalAssetMIME(headBuf[:headN], fallbackCT)
	ext, normalizedMIME, err := service.ValidateDigitalAssetUpload(target.AssetType, slot, detectedMIME, totalSize)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	objectKey, err := h.mediaCloud.BuildDigitalAssetObjectKey(target.OwnerSpace, target.OwnerID, target.PublicID, slot, ext)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		response.InternalError(c, "准备上传流失败")
		return
	}
	if err := h.mediaCloud.PutDigitalAssetObject(c.Request.Context(), objectKey, normalizedMIME, tmpFile, totalSize); err != nil {
		response.Error(c, http.StatusBadGateway, "上传至私有对象存储失败，请稍后重试")
		return
	}

	item, err := store.CommitDigitalAssetItem(c.Request.Context(), actor, publicID, service.DigitalAssetItemInput{
		Slot:       slot,
		Title:      title,
		MimeType:   normalizedMIME,
		ByteSize:   totalSize,
		Width:      width,
		Height:     height,
		DurationMS: durationMS,
		StorageKey: objectKey,
		SHA256:     hex.EncodeToString(hasher.Sum(nil)),
	})
	if err != nil {
		// Atomic cleanup of orphan object if transactional quota re-check or commit failed.
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 8*time.Second)
		_ = h.mediaCloud.DeleteDigitalAssetObjects(cleanCtx, []string{objectKey})
		cancel()
		response.ErrorFrom(c, err)
		return
	}
	teamResult(c, item, nil, true)
}

func (h *TeamWorkspaceHandler) DeleteDigitalAssetItem(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	itemID, ok := teamParam(c, "item_id")
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	storageKey, err := store.DeleteDigitalAssetItem(c.Request.Context(), actor, c.Param("public_id"), itemID)
	if err == nil && storageKey != "" && h.mediaCloud != nil {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 8*time.Second)
		_ = h.mediaCloud.DeleteDigitalAssetObjects(cleanCtx, []string{storageKey})
		cancel()
	}
	teamMutationResult(c, err)
}

func digitalAssetOwnerID(asset *service.DigitalAsset) int64 {
	if asset == nil {
		return 0
	}
	if asset.OwnerSpace == service.DigitalAssetSpacePersonal && asset.OwnerUserID != nil {
		return *asset.OwnerUserID
	}
	if asset.OwnerSpace == service.DigitalAssetSpaceTeam && asset.OwnerTeamID != nil {
		return *asset.OwnerTeamID
	}
	return 0
}

// GetDigitalAssetItemContent handles GET /api/v1/assets/:public_id/items/:item_id/content.
// Strictly validates caller access via GetDigitalAssetForUser and verifies object key space prefix
// before streaming the private object (never exposing permanent public URLs).
func (h *TeamWorkspaceHandler) GetDigitalAssetItemContent(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	itemID, ok := teamParam(c, "item_id")
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	if h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled() {
		response.Error(c, http.StatusServiceUnavailable, "云对象存储暂未开启")
		return
	}

	asset, err := store.GetDigitalAssetForUser(c.Request.Context(), actor, c.Param("public_id"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	var matched *service.DigitalAssetItem
	for i := range asset.Items {
		if asset.Items[i].ID == itemID {
			matched = &asset.Items[i]
			break
		}
	}
	if matched == nil || strings.TrimSpace(matched.StorageKey) == "" {
		response.ErrorFrom(c, service.ErrDigitalAssetItemNotFound)
		return
	}
	// Defense-in-depth: verify stored key belongs strictly to this asset's owning space prefix.
	ownerID := digitalAssetOwnerID(asset)
	if !h.mediaCloud.ValidateDigitalAssetObjectKey(matched.StorageKey, asset.OwnerSpace, ownerID, asset.PublicID) {
		response.ErrorFrom(c, service.ErrDigitalAssetNotFound)
		return
	}

	reader, size, contentType, err := h.mediaCloud.OpenDigitalAssetObject(c.Request.Context(), matched.StorageKey)
	if err != nil {
		response.Error(c, http.StatusNotFound, "对象存储中未找到该资产文件")
		return
	}
	defer func() { _ = reader.Close() }()

	if strings.TrimSpace(contentType) == "" {
		contentType = matched.MimeType
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Content-Type", contentType)
	if size > 0 {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, reader)
}

type digitalAssetResolveBody struct {
	Slot       string `json:"slot"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// ResolveDigitalAssetForUser is the single-point authorized resolver for downstream studios,
// creative canvas, CLI, and digital-human pipelines to consume reference images/videos
// directly from private object storage without re-uploading.
func (h *TeamWorkspaceHandler) ResolveDigitalAssetForUser(ctx context.Context, actorUserID int64, publicID, slot string, ttl time.Duration) (*service.DigitalAssetResolvedPayload, error) {
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		return nil, service.ErrTeamDisabled
	}
	asset, err := store.GetDigitalAssetForUser(ctx, actorUserID, publicID)
	if err != nil {
		return nil, err
	}
	slotFilter := strings.ToLower(strings.TrimSpace(slot))
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if ttl > 15*time.Minute {
		ttl = 15 * time.Minute
	}
	var selected []assetSelection
	if asset.AssetType == service.DigitalAssetTypeCharacterCard {
		selected, err = selectCharacterMedia(ctx, store, actorUserID, asset, slotFilter, "", slotFilter == "")
		if err != nil {
			return nil, err
		}
	} else {
		for i := range asset.Items {
			if slotFilter == "" || strings.EqualFold(asset.Items[i].Slot, slotFilter) {
				selected = append(selected, assetSelection{asset, &asset.Items[i]})
			}
		}
	}
	resolvedItems := make([]service.DigitalAssetResolvedItem, 0, len(asset.Items))
	for _, sel := range selected {
		asset, it := sel.source, sel.item
		ownerID := digitalAssetOwnerID(asset)
		if strings.TrimSpace(it.StorageKey) == "" {
			continue
		}
		// Defense-in-depth: never resolve an object key outside this asset's space prefix.
		if h.mediaCloud != nil && !h.mediaCloud.ValidateDigitalAssetObjectKey(it.StorageKey, asset.OwnerSpace, ownerID, asset.PublicID) {
			continue
		}
		entry := service.DigitalAssetResolvedItem{
			ItemID:      it.ID,
			Slot:        it.Slot,
			Title:       it.Title,
			MimeType:    it.MimeType,
			ByteSize:    it.ByteSize,
			Width:       it.Width,
			Height:      it.Height,
			DurationMS:  it.DurationMS,
			SHA256:      it.SHA256,
			ContentPath: fmt.Sprintf("/api/v1/assets/%s/items/%d/content", asset.PublicID, it.ID),
		}
		if h.mediaCloud != nil && h.mediaCloud.DigitalAssetObjectStoreEnabled() {
			if signed, sErr := h.mediaCloud.PresignDigitalAssetObject(ctx, it.StorageKey, it.Title, ttl); sErr == nil && signed != "" {
				entry.SignedURL = signed
				entry.ExpiresInS = int(ttl.Seconds())
			}
		}
		resolvedItems = append(resolvedItems, entry)
	}
	return &service.DigitalAssetResolvedPayload{
		AssetID:     asset.PublicID,
		AssetType:   asset.AssetType,
		OwnerSpace:  asset.OwnerSpace,
		AccessScope: asset.AccessScope,
		Name:        asset.Name,
		Spec:        asset.Spec,
		Items:       resolvedItems,
	}, nil
}

// ResolveDigitalAsset handles POST /api/v1/assets/:public_id/resolve.
func (h *TeamWorkspaceHandler) ResolveDigitalAsset(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	var body digitalAssetResolveBody
	_ = c.ShouldBindJSON(&body)
	ttl := 5 * time.Minute
	if body.TTLSeconds > 0 {
		ttl = time.Duration(body.TTLSeconds) * time.Second
	}
	payload, err := h.ResolveDigitalAssetForUser(c.Request.Context(), actor, c.Param("public_id"), body.Slot, ttl)
	teamResult(c, payload, err, false)
}
