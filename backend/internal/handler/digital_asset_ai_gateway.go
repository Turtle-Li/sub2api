package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	assetURIPrefix                  = "asset://"
	maxInlineAssetBytes             = 15 << 20 // 15 MiB inline base64 data URL cap
	maxAssetRefsPerRequest          = 20
	resolvedAssetAudioDurationMSKey = "resolved_asset_audio_duration_ms"
)

// resolveCallerUserIDForAssets extracts the authenticated principal ID across JWT, CLI OAuth, and API Key flows.
func resolveCallerUserIDForAssets(c *gin.Context) (int64, bool) {
	if p := middleware.GetCLIPrincipal(c); p != nil && p.User != nil && p.User.ID > 0 {
		return p.User.ID, true
	}
	if subject, ok := middleware.GetAuthSubjectFromContext(c); ok && subject.UserID > 0 {
		return subject.UserID, true
	}
	if apiKey, ok := middleware.GetAPIKeyFromContext(c); ok && apiKey != nil && apiKey.UserID > 0 {
		return apiKey.UserID, true
	}
	return 0, false
}

func buildAIDigitalAssetSummary(a service.DigitalAsset) service.AIDigitalAssetSummary {
	summary := service.AIDigitalAssetSummary{
		AssetID:       a.PublicID,
		AssetType:     a.AssetType,
		OwnerSpace:    a.OwnerSpace,
		AccessScope:   a.AccessScope,
		RetentionTier: service.DigitalAssetRetentionPersistent,
		Name:          a.Name,
		Description:   a.Description,
		Tags:          a.Tags,
		Status:        a.Status,
		OwnerName:     a.OwnerUserName,
		TeamName:      a.OwnerTeamName,
		Spec:          a.Spec,
		CreatedAt:     a.CreatedAt,
	}
	if summary.TeamName == "" {
		summary.TeamName = a.SharedTeamName
	}
	if a.AssetType == service.DigitalAssetTypeVoice && strings.TrimSpace(a.SourceRefID) != "" {
		summary.VoiceID = a.SourceRefID
	} else if a.AssetType == service.DigitalAssetTypeCharacterCard {
		if b := a.CharacterCard; b != nil {
			summary.Character = &service.CharacterSummary{Handle: b.Handle, MentionToken: b.MentionToken, Completeness: b.Completeness}
		} else if handle, ok := a.Spec["handle"].(string); ok {
			summary.Character = &service.CharacterSummary{Handle: handle, MentionToken: "@" + handle}
		}
		voiceID, _ := a.Spec["bound_voice_id"].(string)
		summary.VoiceID = strings.TrimSpace(voiceID)
	}
	slots := make([]service.AIDigitalAssetSlotRef, 0, len(a.Items))
	for _, it := range a.Items {
		uri := fmt.Sprintf("asset://%s#%s", a.PublicID, it.Slot)
		slots = append(slots, service.AIDigitalAssetSlotRef{
			ItemID:     it.ID,
			Slot:       it.Slot,
			AssetURI:   uri,
			MimeType:   it.MimeType,
			ByteSize:   it.ByteSize,
			Width:      it.Width,
			Height:     it.Height,
			DurationMS: it.DurationMS,
		})
	}
	summary.Slots = slots
	if b := a.CharacterCard; b != nil {
		if b.CoverMedia != nil {
			slot := b.CoverMedia.Slot
			if slot == "portrait_image" || slot == "cover_frame" {
				slot = "portrait"
			}
			summary.DefaultURI = "asset://" + a.PublicID + "#" + slot
		} else if b.PlateVideo != nil {
			summary.DefaultURI = "asset://" + a.PublicID + "#plate_video"
		}
		if summary.DefaultURI != "" {
			return summary
		}
	}
	if len(slots) > 0 {
		summary.DefaultURI = slots[0].AssetURI
		// Prefer canonical primary slot for convenience.
		for _, pref := range digitalAssetSlotPriority {
			for _, s := range slots {
				if s.Slot == pref {
					summary.DefaultURI = s.AssetURI
					break
				}
			}
			if strings.HasSuffix(summary.DefaultURI, "#"+pref) {
				break
			}
		}
	}
	return summary
}

func filterDigitalAssetsByAccessScope(items []service.DigitalAsset, scope string) []service.DigitalAsset {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" || scope == "all" {
		return items
	}
	out := make([]service.DigitalAsset, 0, len(items))
	for _, item := range items {
		if string(item.AccessScope) == scope {
			out = append(out, item)
		}
	}
	return out
}

// GatewayListDigitalAssets handles GET /v1/digital-assets (API Key auth) so Codex / AI agents
// can discover personal, team-owned, and team-shared assets with ready-to-use asset:// URIs.
func (h *TeamWorkspaceHandler) GatewayListDigitalAssets(c *gin.Context) {
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Unauthorized"}})
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "service_unavailable", "message": "Digital assets unavailable"}})
		return
	}
	items, err := store.ListUsableDigitalAssets(c.Request.Context(), actor, parseDigitalAssetFilter(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "server_error", "message": "Failed to list digital assets"}})
		return
	}
	items = filterDigitalAssetsByAccessScope(items, c.Query("scope"))
	summaries := make([]service.AIDigitalAssetSummary, 0, len(items))
	for _, a := range items {
		summaries = append(summaries, buildAIDigitalAssetSummary(a))
	}
	c.JSON(http.StatusOK, gin.H{
		"object":      "list",
		"data":        summaries,
		"usage_guide": "Pass any slot's asset_uri (e.g. asset://da_dh_xxx#plate_video or asset://da_ct_xxx#front) directly into video/image reference URL fields; the server authenticates and fetches the private object automatically without re-uploading. For voice assets, pass voice_id into TTS requests.",
	})
}

// GatewayGetDigitalAsset handles GET /v1/digital-assets/:public_id (API Key auth).
func (h *TeamWorkspaceHandler) GatewayGetDigitalAsset(c *gin.Context) {
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Unauthorized"}})
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "service_unavailable", "message": "Digital assets unavailable"}})
		return
	}
	asset, err := store.GetDigitalAssetForUser(c.Request.Context(), actor, c.Param("public_id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Digital asset not found or inaccessible"}})
		return
	}
	c.JSON(http.StatusOK, buildAIDigitalAssetSummary(*asset))
}

// GatewayResolveDigitalAsset handles POST /v1/digital-assets/:public_id/resolve (API Key auth).
func (h *TeamWorkspaceHandler) GatewayResolveDigitalAsset(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "Unauthorized"}})
		return
	}
	var body digitalAssetResolveBody
	_ = c.ShouldBindJSON(&body)
	ttl := 5 * time.Minute
	if body.TTLSeconds > 0 {
		ttl = time.Duration(body.TTLSeconds) * time.Second
	}
	payload, err := h.ResolveDigitalAssetForUser(c.Request.Context(), actor, c.Param("public_id"), body.Slot, ttl)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Digital asset not found or inaccessible"}})
		return
	}
	c.JSON(http.StatusOK, payload)
}

// CLIListDigitalAssets handles GET /api/v1/cli/v1/assets (CLI OAuth auth).
func (h *TeamWorkspaceHandler) CLIListDigitalAssets(c *gin.Context) {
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
	items, err := store.ListUsableDigitalAssets(c.Request.Context(), actor, parseDigitalAssetFilter(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	items = filterDigitalAssetsByAccessScope(items, c.Query("scope"))
	summaries := make([]service.AIDigitalAssetSummary, 0, len(items))
	for _, a := range items {
		summaries = append(summaries, buildAIDigitalAssetSummary(a))
	}
	response.Success(c, gin.H{
		"items":       summaries,
		"usage_guide": "Pass slot asset_uri (asset://<id>#<slot>) directly to --ref / --ref-image / --ref-video / --first-frame; the server fetches the private object storage file automatically.",
	})
}

// CLIGetDigitalAsset handles GET /api/v1/cli/v1/assets/:public_id (CLI OAuth auth).
func (h *TeamWorkspaceHandler) CLIGetDigitalAsset(c *gin.Context) {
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
	asset, err := store.GetDigitalAssetForUser(c.Request.Context(), actor, c.Param("public_id"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, buildAIDigitalAssetSummary(*asset))
}

// CLIResolveDigitalAsset handles POST /api/v1/cli/v1/assets/:public_id/resolve (CLI OAuth auth).
func (h *TeamWorkspaceHandler) CLIResolveDigitalAsset(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		response.Unauthorized(c, "Unauthorized")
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

type cliCreateDigitalAssetBody struct {
	Scope       string                   `json:"scope"`   // "personal" (default) | "team"
	TeamID      int64                    `json:"team_id"` // required when scope == "team"
	AssetType   service.DigitalAssetType `json:"asset_type"`
	Name        string                   `json:"name"`
	Description string                   `json:"description"`
	Tags        []string                 `json:"tags"`
	Spec        map[string]any           `json:"spec"`
}

// CLICreateDigitalAsset handles POST /api/v1/cli/v1/assets.
func (h *TeamWorkspaceHandler) CLICreateDigitalAsset(c *gin.Context) {
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	body, ok := teamBody[cliCreateDigitalAssetBody](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	createIn := service.DigitalAssetCreate{
		AssetType:   body.AssetType,
		Name:        body.Name,
		Description: body.Description,
		Tags:        body.Tags,
		Spec:        body.Spec,
	}
	var (
		created *service.DigitalAsset
		err     error
	)
	if strings.EqualFold(strings.TrimSpace(body.Scope), "team") {
		if body.TeamID <= 0 {
			response.BadRequest(c, "scope=team 时请通过 --team-id 指定目标团队 ID")
			return
		}
		created, err = store.CreateTeamDigitalAsset(c.Request.Context(), body.TeamID, actor, createIn)
	} else {
		created, err = store.CreatePersonalDigitalAsset(c.Request.Context(), actor, createIn)
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Created(c, buildAIDigitalAssetSummary(*created))
}

// ParseDigitalAssetURI parses asset://<public_id>[#<slot>] into publicID and optional slot.
func ParseDigitalAssetURI(raw string) (publicID, slot string, ok bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, assetURIPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(raw, assetURIPrefix)
	if rest == "" || strings.ContainsAny(rest, " \t\r\n/\\?") {
		return "", "", false
	}
	if idx := strings.IndexByte(rest, '#'); idx >= 0 {
		publicID = strings.TrimSpace(rest[:idx])
		slot = strings.ToLower(strings.TrimSpace(rest[idx+1:]))
	} else {
		publicID = strings.TrimSpace(rest)
	}
	if publicID == "" || strings.Contains(publicID, "..") {
		return "", "", false
	}
	return publicID, slot, true
}

var digitalAssetSlotPriority = []string{"portrait", "plate_video", "reference_video", "front", "portrait_image", "reference_image", "audio_file"}

func selectDigitalAssetItemForContext(items []service.DigitalAssetItem, requestedSlot, preferredMediaKind string) *service.DigitalAssetItem {
	if len(items) == 0 {
		return nil
	}
	if requestedSlot != "" {
		for i := range items {
			if strings.EqualFold(items[i].Slot, requestedSlot) {
				return &items[i]
			}
		}
		return nil
	}
	if preferredMediaKind != "" {
		prefix := preferredMediaKind + "/"
		for i := range items {
			if strings.HasPrefix(strings.ToLower(items[i].MimeType), prefix) {
				return &items[i]
			}
		}
	}
	for _, pref := range digitalAssetSlotPriority {
		for i := range items {
			if items[i].Slot == pref {
				return &items[i]
			}
		}
	}
	return &items[0]
}

// resolveAssetURIToUpstreamInput authenticates the caller, verifies space-prefix containment,
// and materializes a private object-storage digital asset into an upstream-consumable reference
// (short-lived signed HTTPS URL for large videos or inline data:<mime>;base64,... for images/small files).
func (h *TeamWorkspaceHandler) resolveAssetURIToUpstreamInput(
	ctx context.Context,
	actorUserID int64,
	rawURI string,
	preferredMediaKind string,
	quoteOnly bool,
) (string, int, error) {
	publicID, requestedSlot, ok := ParseDigitalAssetURI(rawURI)
	if !ok {
		return "", 0, service.ErrDigitalAssetInvalid
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		return "", 0, service.ErrTeamDisabled
	}
	asset, err := store.GetDigitalAssetForUser(ctx, actorUserID, publicID)
	if err != nil {
		return "", 0, err
	}
	card := asset
	item := selectDigitalAssetItemForContext(asset.Items, requestedSlot, preferredMediaKind)
	if asset.AssetType == service.DigitalAssetTypeCharacterCard {
		selected, err := selectCharacterMedia(ctx, store, actorUserID, asset, requestedSlot, preferredMediaKind, false)
		if err != nil {
			return "", 0, err
		}
		if len(selected) == 0 {
			return "", 0, service.ErrDigitalAssetItemNotFound
		}
		asset, item = selected[0].source, selected[0].item
	}
	if item == nil || strings.TrimSpace(item.StorageKey) == "" {
		return "", 0, service.ErrDigitalAssetItemNotFound
	}
	if h.mediaCloud == nil || !h.mediaCloud.DigitalAssetObjectStoreEnabled() {
		return "", 0, service.ErrMediaCloudUnavailable
	}
	ownerID := digitalAssetOwnerID(asset)
	if !h.mediaCloud.ValidateDigitalAssetObjectKey(item.StorageKey, asset.OwnerSpace, ownerID, asset.PublicID) {
		return "", 0, service.ErrDigitalAssetNotFound
	}

	recordAssetIdentity(ctx, rawURI, preferredMediaKind, card, asset, item)
	mimeType := strings.ToLower(strings.TrimSpace(item.MimeType))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	audioDurationMS := 0
	if strings.HasPrefix(mimeType, "audio/") && item.DurationMS > 0 {
		audioDurationMS = item.DurationMS
	}

	// For dry-run quote requests, avoid streaming multi-megabyte files into memory;
	// return a signed URL if available or a tiny MIME-accurate placeholder data URL for accurate tier pricing.
	if quoteOnly {
		if strings.HasPrefix(mimeType, "image/") {
			// 1x1 images keep quote validation identical to the real media type.
			var data string
			switch mimeType {
			case "image/jpeg", "image/jpg":
				data = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/2wBDAQkJCQwLDBgNDRgyIRwhMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjL/wAARCAABAAEDASIAAhEBAxEB/8QAFQABAQAAAAAAAAAAAAAAAAAAAAj/xAAUEAEAAAAAAAAAAAAAAAAAAAAA/8QAFAEBAAAAAAAAAAAAAAAAAAAAAP/EABQRAQAAAAAAAAAAAAAAAAAAAAD/2gAMAwEAAhEDEQA/AJ/AB//Z"
			case "image/png":
				data = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR42mNgYGAAAAAEAAHI6uv5AAAAAElFTkSuQmCC"
			case "image/webp":
				data = "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAUAmJaQAA3AA/v02aAA="
			default:
				return "", 0, service.ErrDigitalAssetInvalid
			}
			return "data:" + mimeType + ";base64," + data, 0, nil
		}
		if signed, err := h.mediaCloud.PresignDigitalAssetObject(ctx, item.StorageKey, item.Title, 5*time.Minute); err == nil && signed != "" {
			if kinds, _ := ctx.Value(studioAssetKindsKey{}).(map[string]string); kinds != nil {
				kinds[signed] = mimeType
			}
			return signed, audioDurationMS, nil
		}
		return fmt.Sprintf("data:%s;base64,AA==", mimeType), audioDurationMS, nil
	}

	// For videos (e.g., universal digital human plates), prefer short-lived signed HTTPS URLs
	// so upstream video models fetch directly from private object storage without blowing RAM.
	if strings.HasPrefix(mimeType, "video/") {
		if signed, err := h.mediaCloud.PresignDigitalAssetObject(ctx, item.StorageKey, item.Title, 15*time.Minute); err == nil && signed != "" {
			if kinds, _ := ctx.Value(studioAssetKindsKey{}).(map[string]string); kinds != nil {
				kinds[signed] = mimeType
			}
			return signed, audioDurationMS, nil
		}
		if item.ByteSize > maxInlineAssetBytes {
			return "", 0, service.ErrDigitalAssetFileTooLarge
		}
	}

	// For images/audio (or fallback when presign is unavailable and size <= 15 MiB),
	// read directly from private object storage and emit standard data:<mime>;base64,... for upstream upload.
	if item.ByteSize > maxInlineAssetBytes {
		if signed, err := h.mediaCloud.PresignDigitalAssetObject(ctx, item.StorageKey, item.Title, 15*time.Minute); err == nil && signed != "" {
			if kinds, _ := ctx.Value(studioAssetKindsKey{}).(map[string]string); kinds != nil {
				kinds[signed] = mimeType
			}
			return signed, audioDurationMS, nil
		}
		return "", 0, service.ErrDigitalAssetFileTooLarge
	}

	rc, _, detectedCT, err := h.mediaCloud.OpenDigitalAssetObject(ctx, item.StorageKey)
	if err != nil {
		return "", 0, service.ErrDigitalAssetItemNotFound
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(io.LimitReader(rc, maxInlineAssetBytes+1))
	if err != nil {
		return "", 0, err
	}
	if int64(len(data)) > maxInlineAssetBytes {
		return "", 0, service.ErrDigitalAssetFileTooLarge
	}
	if ct := strings.ToLower(strings.TrimSpace(strings.Split(detectedCT, ";")[0])); ct != "" && ct != "application/octet-stream" {
		mimeType = ct
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data), audioDurationMS, nil
}

func inferPreferredMediaKind(parentKey string, siblingType string) string {
	t := strings.ToLower(strings.TrimSpace(siblingType))
	if strings.Contains(t, "video") {
		return "video"
	}
	if strings.Contains(t, "audio") || strings.Contains(t, "voice") {
		return "audio"
	}
	if strings.Contains(t, "image") || strings.Contains(t, "frame") {
		return "image"
	}
	k := strings.ToLower(strings.TrimSpace(parentKey))
	if strings.Contains(k, "video") {
		return "video"
	}
	if strings.Contains(k, "audio") {
		return "audio"
	}
	if strings.Contains(k, "image") || strings.Contains(k, "frame") {
		return "image"
	}
	return ""
}

// ResolveAssetReferenceMiddleware transparently resolves asset://<public_id>[#<slot>] references
// inside JSON image/video generation payloads by authenticating the caller and fetching the
// referenced file directly from private object storage.
// Zero-overhead fast path: requests without "asset://" in the body pass through untouched.
func ResolveAssetReferenceMiddleware(h *TeamWorkspaceHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		if h == nil || c.Request == nil || c.Request.Body == nil {
			c.Next()
			return
		}
		ct := strings.ToLower(strings.TrimSpace(c.ContentType()))
		if !strings.HasPrefix(ct, "application/json") {
			c.Next()
			return
		}
		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.Request.Body = io.NopCloser(bytes.NewReader(raw))
			c.Next()
			return
		}
		if !bytes.Contains(raw, []byte(assetURIPrefix)) {
			c.Request.Body = io.NopCloser(bytes.NewReader(raw))
			c.Request.ContentLength = int64(len(raw))
			c.Next()
			return
		}

		actor, ok := resolveCallerUserIDForAssets(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": gin.H{"type": "authentication_error", "message": "Authentication required to resolve digital asset references"},
			})
			return
		}

		var root any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&root); err != nil || !json.Valid(raw) {
			c.Request.Body = io.NopCloser(bytes.NewReader(raw))
			c.Request.ContentLength = int64(len(raw))
			c.Next()
			return
		}

		quoteOnly := strings.HasSuffix(c.FullPath(), "/quote") || c.Query("dry_run") == "true"
		resolvedCount := 0
		resolvedAudioDurMS := 0
		cache := make(map[string]string)
		uris := map[string]string{}
		identities := map[string]string{}
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), assetIdentityKey{}, identities))
		assetCtx := context.WithValue(c.Request.Context(), studioAssetKindsKey{}, map[string]string{})
		c.Request = c.Request.WithContext(context.WithValue(assetCtx, studioAssetURIsKey{}, uris))

		var walk func(node any, parentKey, siblingType string) (any, error)
		walk = func(node any, parentKey, siblingType string) (any, error) {
			switch v := node.(type) {
			case string:
				if !strings.HasPrefix(strings.TrimSpace(v), assetURIPrefix) {
					return v, nil
				}
				resolvedCount++
				if resolvedCount > maxAssetRefsPerRequest {
					return nil, service.ErrDigitalAssetInvalid
				}
				prefKind := inferPreferredMediaKind(parentKey, siblingType)
				cacheKey := v + "|" + prefKind
				if cached, hit := cache[cacheKey]; hit {
					return cached, nil
				}
				materialized, audioDurMS, err := h.resolveAssetURIToUpstreamInput(c.Request.Context(), actor, v, prefKind, quoteOnly)
				if err != nil {
					return nil, err
				}
				if audioDurMS > resolvedAudioDurMS {
					resolvedAudioDurMS = audioDurMS
				}
				uris[materialized] = identities[cacheKey]
				cache[cacheKey] = materialized
				return materialized, nil
			case []any:
				for i := range v {
					next, err := walk(v[i], parentKey, siblingType)
					if err != nil {
						return nil, err
					}
					v[i] = next
				}
				return v, nil
			case map[string]any:
				// Special handling for BatchImageReferenceInput objects: { "mime_type": ..., "data": "asset://..." }
				// Materialize into exact mime_type + raw base64 data expected by BatchImageSubmitRequest.
				if rawData, hasData := v["data"].(string); hasData && strings.HasPrefix(strings.TrimSpace(rawData), assetURIPrefix) {
					resolvedCount++
					if resolvedCount > maxAssetRefsPerRequest {
						return nil, service.ErrDigitalAssetInvalid
					}
					materialized, _, err := h.resolveAssetURIToUpstreamInput(c.Request.Context(), actor, rawData, "image", quoteOnly)
					if err != nil {
						return nil, err
					}
					if strings.HasPrefix(materialized, "data:") {
						if comma := strings.IndexByte(materialized, ','); comma > 5 {
							header := materialized[5:comma]
							mimePart := strings.Split(header, ";")[0]
							if mimePart != "" {
								v["mime_type"] = mimePart
							}
							v["data"] = materialized[comma+1:]
						}
					} else {
						return nil, service.ErrDigitalAssetFileTooLarge
					}
				}
				localType, _ := v["type"].(string)
				for k, val := range v {
					if k == "data" {
						continue
					}
					next, err := walk(val, k, localType)
					if err != nil {
						return nil, err
					}
					v[k] = next
				}
				return v, nil
			default:
				return node, nil
			}
		}

		updated, err := walk(root, "", "")
		if err != nil {
			response.ErrorFrom(c, err)
			c.Abort()
			return
		}
		rewritten, err := json.Marshal(updated)
		if err != nil {
			response.InternalError(c, "Failed to encode resolved digital asset payload")
			c.Abort()
			return
		}
		if resolvedAudioDurMS > 0 {
			c.Set(resolvedAssetAudioDurationMSKey, resolvedAudioDurMS)
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(rewritten))
		c.Request.ContentLength = int64(len(rewritten))
		c.Next()
	}
}
