package handler

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *CreativeCanvasHandler) DirectorCapabilities(c *gin.Context) {
	userID := h.user(c)
	if userID == 0 {
		return
	}
	playgroundEnabled := h.cfg.Gateway.PlaygroundEnabled
	walletEnabled := false
	defaultModel := ""
	var rateMultiplier float64
	currency := ""
	if h.directorSettings != nil && h.directorGateway != nil && h.directorKeys != nil {
		ctx := c.Request.Context()
		if wCfg, err := h.directorSettings.CanvasDirectorWalletConfig(ctx); err == nil && wCfg.Enabled {
			var user *service.User
			if u, uErr := h.directorKeys.GetActiveUserByID(ctx, userID); uErr == nil {
				user = u
			}
			if wallet, rErr := h.directorGateway.ResolveDirectorWallet(ctx, h.directorKeys, wCfg, user); rErr == nil && wallet != nil && len(wallet.Models) > 0 {
				walletEnabled = true
				defaultModel = wallet.DefaultModel
				rateMultiplier = wallet.EffectiveRateMultiplier
				currency = wallet.Currency
			}
		}
	}
	fundingSource := "group_key"
	if walletEnabled {
		fundingSource = "permanent_balance_only"
	}
	response.Success(c, gin.H{
		"enabled":               h.cfg.Gateway.CreativeCanvasEnabled && (walletEnabled || playgroundEnabled),
		"playground_enabled":    playgroundEnabled,
		"wallet_enabled":        walletEnabled,
		"funding_source":        fundingSource,
		"bonus_balance_allowed": !walletEnabled,
		"default_model":         defaultModel,
		"rate_multiplier":       rateMultiplier,
		"currency":              currency,
		"max_shots":             service.CanvasStoryboardMaxShots,
		"min_shots":             service.CanvasStoryboardMinShots,
		"max_anchors":           service.CanvasStoryboardMaxAnchors,
		"max_nodes_per_board":   service.CanvasMaxNodes,
		"max_edges_per_board":   service.CanvasMaxEdges,
		"presets":               service.DirectorPresets(),
	})
}

func (h *CreativeCanvasHandler) ApplyStoryboard(c *gin.Context) {
	u := h.user(c)
	if u == 0 {
		return
	}
	var q service.CanvasStoryboardApplyRequest
	if !canvasDecode(c, &q) {
		return
	}
	old, ok := h.loadCanvasDirectorEdit(c, u, q.Revision)
	if !ok {
		return
	}
	compiled, err := q.Compile(old.Document)
	if err != nil {
		canvasErr(c, err)
		return
	}
	if b, ok := h.saveCanvasDirectorEdit(c, u, old, compiled.Document, compiled.Lineage); ok {
		response.Success(c, gin.H{"canvas": b, "created": compiled.Created})
	}
}

func (h *CreativeCanvasHandler) loadCanvasDirectorEdit(c *gin.Context, u int64, revision int64) (service.CreativeCanvas, bool) {
	if revision < 1 {
		canvasErr(c, service.ErrCanvasInvalid)
		return service.CreativeCanvas{}, false
	}
	old, err := h.store.Get(c.Request.Context(), u, c.Param("id"))
	if err != nil {
		canvasErr(c, err)
		return service.CreativeCanvas{}, false
	}
	if old.Revision != revision {
		canvasErr(c, service.ErrCanvasConflict)
		return service.CreativeCanvas{}, false
	}
	return old, true
}

func (h *CreativeCanvasHandler) saveCanvasDirectorEdit(c *gin.Context, u int64, old service.CreativeCanvas, doc service.CanvasDocument, lineage service.CanvasLineage) (service.CreativeCanvas, bool) {
	return h.saveCanvasDirectorEditForBoard(c, u, c.Param("id"), old, doc, lineage)
}

func (h *CreativeCanvasHandler) saveCanvasDirectorEditForBoard(c *gin.Context, u int64, boardID string, old service.CreativeCanvas, doc service.CanvasDocument, lineage service.CanvasLineage) (service.CreativeCanvas, bool) {
	oldLineage, err := old.Document.Lineage()
	if err != nil {
		canvasErr(c, err)
		return service.CreativeCanvas{}, false
	}
	// Save also enforces the recorded bindings under its lock, including attempts bound concurrently.
	for _, attempt := range old.Attempts {
		node := attempt.NodeID
		if !oldLineage.DraftInput(node).Equal(lineage.DraftInput(node)) ||
			!slices.Equal(oldLineage.Incoming[node], lineage.Incoming[node]) {
			canvasErr(c, service.ErrCanvasBoundSource)
			return service.CreativeCanvas{}, false
		}
	}
	if err = h.verifyInputs(c, u, canvasChangedInputs(doc, lineage, old.Document, oldLineage)); err != nil {
		canvasErr(c, err)
		return service.CreativeCanvas{}, false
	}
	saveVersion := max(service.CanvasExtensionVersion, doc.RequiredGraphVersion())
	update := service.CanvasUpdate{GraphVersion: saveVersion, Title: old.Title, Revision: old.Revision, Document: doc}
	// Size the next ordinary PUT, whose revision can gain a digit after Save.
	next := update
	next.Revision++
	body, err := json.Marshal(next)
	if err != nil {
		canvasErr(c, err)
		return service.CreativeCanvas{}, false
	}
	if len(body) > service.CanvasBodyLimit {
		response.Error(c, http.StatusRequestEntityTooLarge, "画布过大")
		return service.CreativeCanvas{}, false
	}
	if err = h.store.Save(c.Request.Context(), u, boardID, update); err != nil {
		canvasErr(c, err)
		return service.CreativeCanvas{}, false
	}
	// A reread could pair our edit receipt with another writer's revision.
	b := old
	b.Revision = next.Revision
	b.UpdatedAt = time.Now().UTC()
	b.Document = doc
	b.SetDocumentSummary(doc)
	b.Attempts = slices.Clone(old.Attempts)
	b.Assets, b.Inputs = nil, nil
	h.resolveCreated(c, u, &b)
	return b, true
}
