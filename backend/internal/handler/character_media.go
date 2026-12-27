package handler

import (
	"context"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"strings"
)

type assetIdentityKey struct{}
type assetSelection struct {
	source *service.DigitalAsset
	item   *service.DigitalAssetItem
}

// Recheck the source as the caller. A card is never a grant to its bindings.
func selectCharacterMedia(ctx context.Context, store service.DigitalAssetStore, actor int64, card *service.DigitalAsset, slot, kind string, all bool) ([]assetSelection, error) {
	cards := []service.DigitalAsset{*card}
	if err := hydrateCards(ctx, store, actor, cards); err != nil {
		return nil, err
	}
	b := cards[0].CharacterCard
	images := b.AllImages
	if slot == "" && !all {
		images = append(append([]service.CharacterCardMediaRef{}, b.ReferenceImages...), images...)
	}
	refs := images
	if b.PlateVideo != nil {
		refs = append(append([]service.CharacterCardMediaRef{}, images...), *b.PlateVideo)
	}
	sources := map[string]*service.DigitalAsset{card.PublicID: card}
	var out []assetSelection
	if all {
		// Explicit resolution without a slot preserves all original items, including repeated slots.
		for i := range card.Items {
			out = append(out, assetSelection{card, &card.Items[i]})
		}
	}
	for _, ref := range refs {
		if all && ref.SourceAssetID == card.PublicID {
			continue
		}
		logical := ref.Slot
		if logical == "portrait_image" || logical == "cover_frame" {
			logical = "portrait"
		}
		if slot != "" && !strings.EqualFold(slot, logical) || kind != "" && !strings.HasPrefix(ref.MimeType, kind+"/") {
			continue
		}
		src := sources[ref.SourceAssetID]
		if src == nil {
			var err error
			src, err = store.GetDigitalAssetForUser(ctx, actor, ref.SourceAssetID)
			if err != nil {
				return nil, err
			}
			validKind := (ref.SourceKind == "plate" && src != nil && src.AssetType == service.DigitalAssetTypeDigitalHumanPlate) ||
				(ref.SourceKind == "turnaround" && src != nil && src.AssetType == service.DigitalAssetTypeCharacterTurnaround)
			if src == nil || src.PublicID != ref.SourceAssetID || !validKind {
				return nil, service.ErrDigitalAssetNotFound
			}
			sources[src.PublicID] = src
		}
		for i := range src.Items {
			it := &src.Items[i]
			if it.ID != ref.ItemID || it.Slot != ref.Slot || it.MimeType != ref.MimeType || it.StorageKey == "" {
				continue
			}
			out = append(out, assetSelection{src, it})
			if !all {
				return out, nil
			}
			break
		}
	}
	return out, nil
}

func recordAssetIdentity(ctx context.Context, uri, kind string, card, src *service.DigitalAsset, it *service.DigitalAssetItem) {
	if ids, _ := ctx.Value(assetIdentityKey{}).(map[string]string); ids != nil {
		ids[uri+"|"+kind] = fmt.Sprintf("%s|%s|%d|%s|%d|%d|%s", card.PublicID, src.PublicID, it.ID, it.Slot, card.UpdatedAt.UnixNano(), src.UpdatedAt.UnixNano(), it.SHA256)
	}
}
