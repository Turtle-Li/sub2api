package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *TeamWorkspaceHandler) ListEphemeralCloudMedia(c *gin.Context) {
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
	kind := strings.TrimSpace(c.Query("kind"))
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	view, err := store.ListEphemeralCloudMedia(c.Request.Context(), actor, kind, limit)
	teamResult(c, view, err, false)
}

// PromoteEphemeralToDigitalAsset handles POST /api/v1/assets/ephemeral/promote (and CLI equivalent).
// Copies an authorized temporary generated work (Image Studio item, Video Studio video, or Audio Studio TTS/BGM)
// server-side into private Digital Assets storage as a persistent asset (or appends a new slot onto an existing
// persistent asset via target_asset_id without consuming an extra persistent asset count slot).
func (h *TeamWorkspaceHandler) PromoteEphemeralToDigitalAsset(audioStudio *AudioStudioHandler, batchImage *BatchImageHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := resolveCallerUserIDForAssets(c)
		if !ok {
			response.Unauthorized(c, "Unauthorized")
			return
		}
		req, ok := teamBody[service.PromoteEphemeralAssetRequest](c)
		if !ok {
			return
		}
		store, ok := h.repo.(service.DigitalAssetStore)
		if !ok {
			response.ErrorFrom(c, service.ErrTeamDisabled)
			return
		}
		if h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled() {
			response.Error(c, http.StatusServiceUnavailable, "云对象存储暂未开启，暂无法转存为长期数字资产")
			return
		}

		// 1. Verify ownership of the ephemeral source artifact.
		src, err := store.LookupEphemeralSourceForPromote(c.Request.Context(), actor, req.SourceKind, req.SourceID, req.ItemID, req.ImageIndex)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}

		// 2. Open source bytes from private storage (never trusting client URLs).
		var (
			rc       io.ReadCloser
			openSize int64
			openMIME string
		)
		switch {
		case src.IsBatchImage:
			if batchImage == nil {
				response.Error(c, http.StatusServiceUnavailable, "生图存储服务暂不可用")
				return
			}
			stream, bErr := batchImage.OpenItemContentForUser(c.Request.Context(), actor, src.SourceID, src.ItemID, src.ImageIndex)
			if bErr != nil || stream == nil || stream.Reader == nil {
				response.Error(c, http.StatusNotFound, "未找到原始生成图片，可能已过期清理")
				return
			}
			rc = stream.Reader
			if stream.ContentLength != nil {
				openSize = *stream.ContentLength
			}
			openMIME = stream.ContentType
		case src.IsAudioFS:
			if audioStudio == nil {
				response.Error(c, http.StatusServiceUnavailable, "音频存储服务暂不可用")
				return
			}
			_, rc, openSize, openMIME, err = audioStudio.OpenAssetContentForUser(c.Request.Context(), actor, src.SourceID)
		default:
			rc, openSize, openMIME, err = h.mediaCloud.OpenArchivedVideo(c.Request.Context(), src.StorageKey)
		}
		if err != nil {
			response.Error(c, http.StatusNotFound, "未找到原始临时文件，可能已过期清理")
			return
		}
		defer func() { _ = rc.Close() }()

		tmpFile, err := os.CreateTemp("", "sub2-da-promote-*")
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
		headN, readErr := io.ReadFull(rc, headBuf[:])
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			response.InternalError(c, "读取临时媒体内容失败")
			return
		}
		if headN == 0 {
			response.BadRequest(c, "原始临时文件为空")
			return
		}
		if _, err := tmpFile.Write(headBuf[:headN]); err != nil {
			response.InternalError(c, "写入缓冲文件失败")
			return
		}
		_, _ = hasher.Write(headBuf[:headN])
		copied, err := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(rc, service.DigitalAssetMaxVideoBytes-int64(headN)+1))
		if err != nil {
			response.InternalError(c, "拷贝临时媒体内容失败")
			return
		}
		totalSize := int64(headN) + copied
		if openSize > 0 && totalSize == 0 {
			totalSize = openSize
		}

		fallbackMIME := openMIME
		if fallbackMIME == "" {
			fallbackMIME = src.MimeType
		}
		detectedMIME := detectDigitalAssetMIME(headBuf[:headN], fallbackMIME)

		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = strings.TrimSpace(src.Title)
		}
		if name == "" {
			name = "转存数字资产"
		}

		// 3. Determine whether appending into an existing persistent asset or creating a new one.
		targetAssetID := strings.TrimSpace(req.TargetAssetID)
		slot := strings.ToLower(strings.TrimSpace(req.Slot))
		if targetAssetID != "" {
			// Append slot to an existing persistent asset (does NOT consume another persistent asset count slot).
			existing, getErr := store.GetDigitalAssetForUser(c.Request.Context(), actor, targetAssetID)
			if getErr != nil {
				response.ErrorFrom(c, getErr)
				return
			}
			if !existing.CanManage {
				response.ErrorFrom(c, service.ErrDigitalAssetForbidden)
				return
			}
			if slot == "" {
				slot = defaultPromoteSlotFor(existing.AssetType, src.SourceKind)
			}
			ext, normalizedMIME, valErr := service.ValidateDigitalAssetUpload(existing.AssetType, slot, detectedMIME, totalSize)
			if valErr != nil {
				response.ErrorFrom(c, valErr)
				return
			}
			target, prepErr := store.PrepareDigitalAssetUpload(c.Request.Context(), actor, existing.PublicID, slot, totalSize)
			if prepErr != nil {
				response.ErrorFrom(c, prepErr)
				return
			}
			objectKey, keyErr := h.mediaCloud.BuildDigitalAssetObjectKey(target.OwnerSpace, target.OwnerID, target.PublicID, slot, ext)
			if keyErr != nil {
				response.ErrorFrom(c, keyErr)
				return
			}
			if _, seekErr := tmpFile.Seek(0, io.SeekStart); seekErr != nil {
				response.InternalError(c, "准备转存流失败")
				return
			}
			if putErr := h.mediaCloud.PutDigitalAssetObject(c.Request.Context(), objectKey, normalizedMIME, tmpFile, totalSize); putErr != nil {
				response.Error(c, http.StatusBadGateway, "转存至私有对象存储失败")
				return
			}
			if _, commitErr := store.CommitDigitalAssetItem(c.Request.Context(), actor, target.PublicID, service.DigitalAssetItemInput{
				Slot:       slot,
				Title:      name,
				MimeType:   normalizedMIME,
				ByteSize:   totalSize,
				DurationMS: src.DurationMS,
				StorageKey: objectKey,
				SHA256:     hex.EncodeToString(hasher.Sum(nil)),
			}); commitErr != nil {
				cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 8*time.Second)
				_ = h.mediaCloud.DeleteDigitalAssetObjects(cleanCtx, []string{objectKey})
				cancel()
				response.ErrorFrom(c, commitErr)
				return
			}
			finalAsset, err := store.GetDigitalAssetForUser(c.Request.Context(), actor, target.PublicID)
			if err != nil {
				teamResult(c, existing, nil, false)
				return
			}
			teamResult(c, finalAsset, nil, false)
			return
		}

		// 4. Resolve default target asset type and slot when creating a brand-new persistent asset.
		targetType := service.DigitalAssetType(strings.ToLower(strings.TrimSpace(string(req.TargetAssetType))))
		if targetType == "" {
			switch src.SourceKind {
			case "batch_image":
				targetType = service.DigitalAssetTypeCharacterTurnaround
			case "video_studio":
				targetType = service.DigitalAssetTypeDigitalHumanPlate
			case "canvas_audio":
				targetType = service.DigitalAssetTypeAudioAsset
			default:
				targetType = service.DigitalAssetTypeReferenceMedia
			}
		}
		if slot == "" {
			slot = defaultPromoteSlotFor(targetType, src.SourceKind)
		}
		ext, normalizedMIME, err := service.ValidateDigitalAssetUpload(targetType, slot, detectedMIME, totalSize)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}

		// 5. Create the persistent asset shell in personal or team space (enforcing disable & persistent count caps).
		createIn := service.DigitalAssetCreate{
			AssetType:   targetType,
			Name:        name,
			Description: strings.TrimSpace(req.Description),
			Tags:        req.Tags,
			Spec: map[string]any{
				"promoted_from":    src.SourceKind,
				"promoted_item_id": src.SourceID,
			},
		}
		if src.ItemID != "" {
			createIn.Spec["promoted_custom_id"] = src.ItemID
		}
		var (
			created    *service.DigitalAsset
			ownerSpace service.DigitalAssetSpace
			ownerID    int64
		)
		if strings.EqualFold(strings.TrimSpace(req.TargetSpace), "team") {
			if req.TeamID <= 0 {
				response.BadRequest(c, "转存到团队空间时需指定有效的 team_id")
				return
			}
			ownerSpace = service.DigitalAssetSpaceTeam
			ownerID = req.TeamID
			created, err = store.CreateTeamDigitalAsset(c.Request.Context(), req.TeamID, actor, createIn)
		} else {
			ownerSpace = service.DigitalAssetSpacePersonal
			ownerID = actor
			created, err = store.CreatePersonalDigitalAsset(c.Request.Context(), actor, createIn)
		}
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}

		cleanupAsset := func() {
			cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 8*time.Second)
			_ = store.DeleteDigitalAsset(cleanCtx, actor, created.PublicID)
			cancel()
		}

		// 6. Verify storage quota & upload to isolated digital-assets object prefix.
		if _, err := store.PrepareDigitalAssetUpload(c.Request.Context(), actor, created.PublicID, slot, totalSize); err != nil {
			cleanupAsset()
			response.ErrorFrom(c, err)
			return
		}
		objectKey, err := h.mediaCloud.BuildDigitalAssetObjectKey(ownerSpace, ownerID, created.PublicID, slot, ext)
		if err != nil {
			cleanupAsset()
			response.ErrorFrom(c, err)
			return
		}
		if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
			cleanupAsset()
			response.InternalError(c, "准备转存流失败")
			return
		}
		if err := h.mediaCloud.PutDigitalAssetObject(c.Request.Context(), objectKey, normalizedMIME, tmpFile, totalSize); err != nil {
			cleanupAsset()
			response.Error(c, http.StatusBadGateway, "转存至私有对象存储失败")
			return
		}

		if _, err := store.CommitDigitalAssetItem(c.Request.Context(), actor, created.PublicID, service.DigitalAssetItemInput{
			Slot:       slot,
			Title:      name,
			MimeType:   normalizedMIME,
			ByteSize:   totalSize,
			DurationMS: src.DurationMS,
			StorageKey: objectKey,
			SHA256:     hex.EncodeToString(hasher.Sum(nil)),
		}); err != nil {
			cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 8*time.Second)
			_ = h.mediaCloud.DeleteDigitalAssetObjects(cleanCtx, []string{objectKey})
			cancel()
			cleanupAsset()
			response.ErrorFrom(c, err)
			return
		}

		finalAsset, err := store.GetDigitalAssetForUser(c.Request.Context(), actor, created.PublicID)
		if err != nil {
			teamResult(c, created, nil, true)
			return
		}
		teamResult(c, finalAsset, nil, true)
	}
}

func defaultPromoteSlotFor(targetType service.DigitalAssetType, sourceKind string) string {
	switch targetType {
	case service.DigitalAssetTypeCharacterCard:
		if sourceKind == "video_studio" {
			return "plate_video"
		}
		return "portrait"
	case service.DigitalAssetTypeCharacterTurnaround:
		return "front"
	case service.DigitalAssetTypeDigitalHumanPlate:
		if sourceKind == "batch_image" {
			return "portrait_image"
		}
		return "plate_video"
	case service.DigitalAssetTypeAudioAsset:
		return "audio_file"
	case service.DigitalAssetTypeReferenceMedia:
		if sourceKind == "video_studio" {
			return "reference_video"
		}
		return "reference_image"
	default:
		return "reference_image"
	}
}

// ===== Admin Privacy-Preserving Cloud Space & Digital Assets Governance =====

func (h *TeamWorkspaceHandler) AdminDigitalAssetsOverview(c *gin.Context) {
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	overview, err := store.GetAdminDigitalAssetsOverview(c.Request.Context())
	teamResult(c, overview, err, false)
}

func (h *TeamWorkspaceHandler) AdminListUserDigitalAssetUsage(c *gin.Context) {
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	onlyRestricted := strings.EqualFold(strings.TrimSpace(c.Query("only_restricted")), "true") || c.Query("only_restricted") == "1"
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(c.Query("offset")))
	items, err := store.ListAdminUserDigitalAssetUsage(c.Request.Context(), q, onlyRestricted, limit, offset)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *TeamWorkspaceHandler) AdminUpdateUserDigitalAssetPolicy(c *gin.Context) {
	adminActor, ok := teamActor(c)
	if !ok {
		return
	}
	userID, ok := teamParam(c, "user_id")
	if !ok {
		return
	}
	in, ok := teamBody[service.AdminUserDigitalAssetPolicyUpdate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	updated, err := store.UpdateAdminUserDigitalAssetPolicy(c.Request.Context(), adminActor, userID, in)
	teamResult(c, updated, err, false)
}

func (h *TeamWorkspaceHandler) AdminListTeamDigitalAssetUsage(c *gin.Context) {
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	onlyRestricted := strings.EqualFold(strings.TrimSpace(c.Query("only_restricted")), "true") || c.Query("only_restricted") == "1"
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(c.Query("offset")))
	items, err := store.ListAdminTeamDigitalAssetUsage(c.Request.Context(), q, onlyRestricted, limit, offset)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *TeamWorkspaceHandler) AdminUpdateTeamDigitalAssetPolicy(c *gin.Context) {
	adminActor, ok := teamActor(c)
	if !ok {
		return
	}
	teamID, ok := teamParam(c, "team_id")
	if !ok {
		return
	}
	in, ok := teamBody[service.AdminTeamDigitalAssetPolicyUpdate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	updated, err := store.UpdateAdminTeamDigitalAssetPolicy(c.Request.Context(), adminActor, teamID, in)
	teamResult(c, updated, err, false)
}
