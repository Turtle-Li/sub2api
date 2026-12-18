package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type canvasTitleRequest struct {
	Title string `json:"title"`
}

type canvasKeys interface {
	GetByID(context.Context, int64) (*service.APIKey, error)
	VideoStudioReadWalletGrants(context.Context, int64, []int64, map[int64]bool) ([]*service.APIKey, error)
}
type canvasMedia interface {
	StudioModelGroup(*service.Group, string) bool
	MarkVideoStudioPosters(context.Context, []service.VideoStudioJob)
}
type CreativeCanvasHandler struct {
	store            service.CreativeCanvasStore
	keys             canvasKeys
	media            canvasMedia
	subs             *service.SubscriptionService
	cfg              *config.Config
	directorSettings *service.SettingService
	directorGateway  *service.OpenAIGatewayService
	directorKeys     *service.APIKeyService
}

func NewCreativeCanvasHandler(store service.CreativeCanvasStore, keys *service.APIKeyService, media *service.OpenAIGatewayService, subs *service.SubscriptionService, cfg *config.Config) *CreativeCanvasHandler {
	return &CreativeCanvasHandler{
		store:           store,
		keys:            keys,
		media:           media,
		subs:            subs,
		cfg:             cfg,
		directorGateway: media,
		directorKeys:    keys,
	}
}

func (h *CreativeCanvasHandler) SetDirectorWalletSettings(settings *service.SettingService) {
	if h != nil {
		h.directorSettings = settings
	}
}
func canvasErr(c *gin.Context, err error) {
	status := 503
	msg := "画布暂时不可用"
	switch {
	case errors.Is(err, service.ErrCanvasNotFound):
		status = 404
	case errors.Is(err, service.ErrCanvasConflict):
		status = 409
		if middleware.GetCLIPrincipal(c) != nil {
			code := "CANVAS_REVISION_CONFLICT"
			switch {
			case errors.Is(err, service.ErrCanvasRequestAlreadySubmitted):
				code = "CANVAS_REQUEST_ALREADY_SUBMITTED"
			case errors.Is(err, service.ErrCanvasRequestAlreadyBound):
				code = "CANVAS_REQUEST_ALREADY_BOUND"
			case errors.Is(err, service.ErrCanvasBoundSource):
				code = "CANVAS_BOUND_SOURCE_CONFLICT"
			case errors.Is(err, service.ErrCanvasBindRace):
				code = "CANVAS_BIND_RACE"
			}
			response.ErrorWithDetails(c, status, err.Error(), code, nil)
			return
		}
	case errors.Is(err, service.ErrCanvasLimit):
		status = 422
	case errors.Is(err, service.ErrCanvasAsset):
		status = 422
	case errors.Is(err, service.ErrCanvasInvalid):
		status = 400
	}
	if status != 503 {
		msg = err.Error()
	}
	response.Error(c, status, msg)
}
func (h *CreativeCanvasHandler) user(c *gin.Context) int64 {
	c.Header("Cache-Control", "private, no-store")
	s, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || s.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return 0
	}
	if h == nil || h.cfg == nil || !h.cfg.Gateway.CreativeCanvasEnabled || c.Param("id") != "" && !service.CanvasID(c.Param("id")) {
		canvasErr(c, service.ErrCanvasNotFound)
		return 0
	}
	return s.UserID
}
func canvasDecode(c *gin.Context, v any) bool {
	return canvasDecodeBody(c, v, false)
}

func canvasDecodeBody(c *gin.Context, v any, optional bool) bool {
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, service.CanvasBodyLimit))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if optional && errors.Is(err, io.EOF) {
		return true
	}
	if err == nil {
		var extra any
		err = d.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		response.Error(c, http.StatusRequestEntityTooLarge, "画布过大")
	} else if err != nil {
		msg := strings.TrimSpace(err.Error())
		if strings.HasPrefix(msg, "json: ") {
			canvasErr(c, fmt.Errorf("%w: %s", service.ErrCanvasInvalid, msg))
		} else {
			canvasErr(c, fmt.Errorf("%w: 请求体不是合法的 JSON 对象", service.ErrCanvasInvalid))
		}
	} else {
		canvasErr(c, fmt.Errorf("%w: 请求体包含多余内容", service.ErrCanvasInvalid))
	}
	return false
}
func (h *CreativeCanvasHandler) List(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	items, e := h.store.List(c.Request.Context(), u)
	if e != nil {
		canvasErr(c, e)
		return
	}
	response.Success(c, gin.H{"items": items})
}
func (h *CreativeCanvasHandler) Create(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	var q service.CanvasCreate
	if !canvasDecode(c, &q) {
		return
	}
	if !service.CanvasTitle(q.Title) {
		canvasErr(c, service.ErrCanvasInvalid)
		return
	}
	q.Title = strings.TrimSpace(q.Title)
	if q.Document != nil {
		lineage, err := q.ValidatedLineage()
		if err != nil {
			canvasErr(c, err)
			return
		}
		check := canvasChangedInputs(*q.Document, lineage, service.CanvasDocument{}, service.CanvasLineage{})
		if err := h.verifyInputs(c, u, check); err != nil {
			canvasErr(c, err)
			return
		}
	}
	b, e := h.store.Create(c.Request.Context(), u, q)
	if e != nil {
		canvasErr(c, e)
		return
	}
	if q.Document != nil {
		h.resolveCreated(c, u, &b)
	}
	response.Success(c, b)
}

func (h *CreativeCanvasHandler) Duplicate(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	q := &canvasTitleRequest{}
	if !canvasDecodeBody(c, &q, true) {
		return
	}
	if q == nil {
		canvasErr(c, service.ErrCanvasInvalid)
		return
	}
	b, err := h.store.Duplicate(c.Request.Context(), u, c.Param("id"), q.Title)
	if err != nil {
		canvasErr(c, err)
		return
	}
	h.resolveCreated(c, u, &b)
	response.Created(c, b)
}

func (h *CreativeCanvasHandler) resolveCreated(c *gin.Context, u int64, b *service.CreativeCanvas) {
	if err := h.resolve(c, u, b); err != nil {
		// The board is already committed. A later GET can resolve media without replaying POST.
		slog.WarnContext(c.Request.Context(), "creative canvas media resolution failed after commit", "error", err)
		b.Assets = map[string]service.CanvasAsset{}
		b.Inputs = nil
	}
}

func (h *CreativeCanvasHandler) read(c *gin.Context, u int64) {
	b, e := h.store.Get(c.Request.Context(), u, c.Param("id"))
	if e == nil {
		e = h.resolve(c, u, &b)
	}
	if e != nil {
		canvasErr(c, e)
		return
	}
	response.Success(c, b)
}
func (h *CreativeCanvasHandler) Get(c *gin.Context) {
	if u := h.user(c); u > 0 {
		h.read(c, u)
	}
}
func (h *CreativeCanvasHandler) Put(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	var q service.CanvasUpdate
	if !canvasDecode(c, &q) {
		return
	}
	if q.Revision < 1 {
		canvasErr(c, fmt.Errorf("%w: revision 必须为 >= 1 的正整数", service.ErrCanvasInvalid))
		return
	}
	if !service.CanvasTitle(q.Title) {
		canvasErr(c, fmt.Errorf("%w: title 不能为空且不超过 %d 字符", service.ErrCanvasInvalid, service.CanvasMaxTitleRunes))
		return
	}
	lineage, e := q.Document.ValidatedLineage()
	if e != nil {
		canvasErr(c, e)
		return
	}
	q.Title = strings.TrimSpace(q.Title)
	ctx := c.Request.Context()
	old, e := h.store.Get(ctx, u, c.Param("id"))
	if e != nil {
		canvasErr(c, e)
		return
	}
	if old.Revision != q.Revision {
		canvasErr(c, service.ErrCanvasConflict)
		return
	}
	required := max(old.Document.RequiredGraphVersion(), q.Document.RequiredGraphVersion())
	if e := service.CheckCanvasGraphVersion(q.GraphVersion, required); e != nil {
		canvasErr(c, e)
		return
	}
	oldLineage, e := old.Document.Lineage()
	if e != nil {
		canvasErr(c, e)
		return
	}
	if e = h.verifyInputs(c, u, canvasChangedInputs(q.Document, lineage, old.Document, oldLineage)); e != nil {
		canvasErr(c, e)
		return
	}
	if e = h.store.Save(ctx, u, c.Param("id"), q); e != nil {
		canvasErr(c, e)
		return
	}
	h.read(c, u)
}

func canvasChangedInputs(doc service.CanvasDocument, lineage service.CanvasLineage, old service.CanvasDocument, oldLineage service.CanvasLineage) []service.CanvasInput {
	// Already-persisted references keep their positions after revocation/expiry. Never accept a new foreign reference as a placeholder.
	prev := map[string]service.CanvasNode{}
	for _, n := range old.Nodes {
		prev[n.ID] = n
	}
	var check []service.CanvasInput
	for _, n := range doc.Nodes {
		p := prev[n.ID]
		if n.Image != nil && (p.Image == nil || *p.Image != *n.Image) || n.VideoID != "" && p.VideoID != n.VideoID {
			check = append(check, service.CanvasInput{Image: n.Image, VideoID: n.VideoID})
		}
		for _, edge := range lineage.Incoming[n.ID] {
			in := lineage.EdgeInput(edge)
			if in.HasMedia() && (!slices.Contains(oldLineage.Incoming[n.ID], edge) || !in.Equal(oldLineage.EdgeInput(edge))) {
				check = append(check, in)
			}
		}
	}
	return check
}

func (h *CreativeCanvasHandler) Delete(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	rev, e := strconv.ParseInt(c.Query("revision"), 10, 64)
	if e != nil || rev < 1 {
		canvasErr(c, service.ErrCanvasInvalid)
		return
	}
	if e = h.store.Remove(c.Request.Context(), u, c.Param("id"), rev); e != nil {
		canvasErr(c, e)
		return
	}
	response.Success(c, gin.H{})
}
func (h *CreativeCanvasHandler) Bind(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	var q struct {
		ID           string `json:"request_id"`
		Revision     int64  `json:"revision"`
		GraphVersion int    `json:"graph_version,omitempty"`
	}
	if !canvasDecode(c, &q) {
		return
	}
	node := c.Param("node")
	if !service.CanvasID(node) || !service.CanvasID(q.ID) || q.Revision < 1 {
		canvasErr(c, service.ErrCanvasInvalid)
		return
	}
	ctx := c.Request.Context()
	board, err := h.store.Get(ctx, u, c.Param("id"))
	if err != nil {
		canvasErr(c, err)
		return
	}
	if !slices.ContainsFunc(board.Document.Nodes, func(n service.CanvasNode) bool { return n.ID == node && n.Kind == "video-draft" }) {
		canvasErr(c, service.ErrCanvasNotFound)
		return
	}
	if board.Revision != q.Revision {
		canvasErr(c, service.ErrCanvasConflict)
		return
	}
	lineage, err := board.Document.Lineage()
	if err != nil {
		canvasErr(c, err)
		return
	}
	if err := service.CheckCanvasGraphVersion(q.GraphVersion, lineage.RequiredGraphVersionForDraft(node)); err != nil {
		canvasErr(c, err)
		return
	}
	input := lineage.DraftInput(node)
	media := input.Media()
	if slices.ContainsFunc(media[1:], func(in service.CanvasInput) bool { return !in.HasMedia() }) {
		canvasErr(c, service.ErrCanvasAsset)
		return
	}
	if err = h.verifyInputs(c, u, media); err != nil {
		canvasErr(c, err)
		return
	}
	if e := h.store.Bind(ctx, u, c.Param("id"), node, q.ID, q.Revision, q.GraphVersion); e != nil {
		canvasErr(c, e)
		return
	}
	response.Success(c, gin.H{"request_id": q.ID})
}

func (h *CreativeCanvasHandler) verifyInputs(c *gin.Context, u int64, inputs []service.CanvasInput) error {
	lookup, err := h.resolveMedia(c, u, inputs, nil)
	if err != nil {
		return err
	}
	for _, in := range inputs {
		if in.HasMedia() && !lookup.available(in) {
			return service.ErrCanvasAsset
		}
	}
	return nil
}

func (h *CreativeCanvasHandler) resolve(c *gin.Context, u int64, b *service.CreativeCanvas) error {
	if b.Assets == nil {
		b.Assets = map[string]service.CanvasAsset{}
	}
	lineage, err := b.Document.Lineage()
	if err != nil {
		return err
	}
	inputs := make([]service.CanvasInput, 0, len(b.Document.Nodes))
	for _, n := range b.Document.Nodes {
		inputs = append(inputs, service.CanvasInput{Image: n.Image, VideoID: n.VideoID})
	}
	drafts := make(map[string]service.CanvasDraftInput, len(lineage.Continuation))
	for id := range lineage.Continuation {
		in := lineage.DraftInput(id)
		drafts[id] = in
		inputs = append(inputs, in.Media()...)
	}
	lookup, err := h.resolveMedia(c, u, inputs, b.Attempts)
	if err != nil {
		return err
	}
	if len(drafts) > 0 {
		b.Inputs = make(map[string]service.CanvasResolvedInput, len(drafts))
		for id, in := range drafts {
			resolved := service.CanvasResolvedInput{CanvasInput: in.CanvasInput, Available: !in.HasMedia() || lookup.available(in.CanvasInput)}
			if in.LastFrame != nil {
				resolved.LastFrame = &service.CanvasResolvedMedia{CanvasInput: *in.LastFrame, Available: lookup.available(*in.LastFrame)}
			}
			for _, ref := range in.References {
				resolved.References = append(resolved.References, service.CanvasResolvedMedia{CanvasInput: ref, Available: lookup.available(ref)})
			}
			b.Inputs[id] = resolved
		}
	}
	for _, n := range b.Document.Nodes {
		in := service.CanvasInput{Image: n.Image, VideoID: n.VideoID}
		if in.HasMedia() {
			b.Assets[n.ID] = service.CanvasAsset{Available: lookup.available(in), Job: lookup.jobs[n.VideoID]}
		}
	}
	for i := range b.Attempts {
		a := &b.Attempts[i]
		a.Job = lookup.jobs[a.RequestID]
		if a.Job == nil {
			a.Unavailable = lookup.denied[a.RequestID]
		}
	}
	return nil
}

type canvasMediaLookup struct {
	images map[service.CanvasImage]bool
	jobs   map[string]*service.VideoStudioJob
	denied map[string]bool
}

func (l canvasMediaLookup) available(in service.CanvasInput) bool {
	if in.Image != nil {
		return l.images[*in.Image]
	}
	j := l.jobs[in.VideoID]
	return j != nil && j.Status == "completed" && j.Receipt != ""
}

// Reuse the studio grant checks and private poster index. This reads only stored metadata, never media/URL/provider status.
func (h *CreativeCanvasHandler) resolveMedia(c *gin.Context, u int64, inputs []service.CanvasInput, attempts []service.CanvasAttempt) (canvasMediaLookup, error) {
	ctx := c.Request.Context()
	var result canvasMediaLookup
	var imgs []service.CanvasImage
	seenImages := make(map[service.CanvasImage]bool)
	ids := map[string]bool{}
	for _, in := range inputs {
		if in.Image != nil && !seenImages[*in.Image] {
			seenImages[*in.Image] = true
			imgs = append(imgs, *in.Image)
		}
		if in.VideoID != "" {
			ids[in.VideoID] = true
		}
	}
	for _, a := range attempts {
		ids[a.RequestID] = true
	}
	if len(ids)+len(imgs) == 0 {
		return result, nil
	}
	images, e := h.store.ResolveImages(ctx, u, imgs)
	if e != nil {
		return result, e
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	jobs, e := h.store.ReadJobs(ctx, u, list)
	if e != nil {
		return result, e
	}
	legacy := map[int64]*service.APIKey{}
	keyFor := func(id int64) (*service.APIKey, error) {
		if key, ok := legacy[id]; ok {
			return key, nil
		}
		key, err := h.keys.GetByID(ctx, id)
		if err != nil && !errors.Is(err, service.ErrAPIKeyNotFound) {
			return nil, err
		}
		if !middleware.StudioMetadataKeyAllowed(c, h.cfg, key, u) {
			key = nil
		}
		if key != nil && key.Group.IsSubscriptionType() {
			if h.subs == nil {
				key = nil
			} else if sub, err := h.subs.GetActiveSubscription(ctx, u, key.Group.ID); err != nil || sub == nil {
				key = nil
			}
		}
		legacy[id] = key
		return key, nil
	}
	result.images = make(map[service.CanvasImage]bool, len(images))
	for _, image := range imgs {
		ok := images[image]
		if ok && image.Route != service.ImageStudioWalletOwnerSlot {
			k, err := keyFor(image.Route)
			if err != nil {
				return result, err
			}
			ok = k != nil
		}
		result.images[image] = ok
	}
	groups := map[int64]bool{}
	for _, j := range jobs {
		if j.KeyID == service.VideoStudioWalletSlot && j.UserID == u {
			groups[j.GroupID] = groups[j.GroupID] || j.IsCCLane()
		}
	}
	wallet := map[int64]*service.APIKey{}
	if len(groups) > 0 {
		groupIDs := make([]int64, 0, len(groups))
		for id := range groups {
			groupIDs = append(groupIDs, id)
		}
		keys, err := h.keys.VideoStudioReadWalletGrants(ctx, u, groupIDs, groups)
		if err != nil {
			return result, err
		}
		for _, k := range keys {
			if k != nil && k.GroupID != nil {
				wallet[*k.GroupID] = k
			}
		}
	}
	visible := []service.VideoStudioJob{}
	for _, j := range jobs {
		if j.UserID != u {
			continue
		}
		var k *service.APIKey
		if j.KeyID == service.VideoStudioWalletSlot {
			k = wallet[j.GroupID]
			if k == nil || (!j.IsCCLane() && !h.media.StudioModelGroup(k.Group, j.Model)) {
				continue
			}
		} else {
			k, e = keyFor(j.KeyID)
			if e != nil {
				return result, e
			}
		}
		if matchesStudioReadGrant(k, j) {
			visible = append(visible, j.Visible(time.Now()))
		}
	}
	if len(visible) > 0 {
		h.media.MarkVideoStudioPosters(ctx, visible)
	}
	result.denied = make(map[string]bool, len(jobs))
	for _, j := range jobs {
		result.denied[j.ID] = true
	}
	result.jobs = make(map[string]*service.VideoStudioJob, len(visible))
	for i := range visible {
		result.jobs[visible[i].ID] = &visible[i]
		delete(result.denied, visible[i].ID)
	}
	return result, nil
}
