package service

import (
	"fmt"
	"slices"
	"strings"
)

type CanvasCharacterRef struct {
	CharacterID string   `json:"character_id"`
	Handle      string   `json:"handle,omitempty"`
	Name        string   `json:"name,omitempty"`
	Slots       []string `json:"slots,omitempty"`
	VoiceID     string   `json:"voice_id,omitempty"`
	Revision    string   `json:"revision,omitempty"`
}

func validCharacterID(id string) bool {
	return strings.HasPrefix(id, "da_cc_") && len(id) > 6 && len(id) <= 128 && !strings.ContainsAny(id, " /?#\r\n\t")
}
func validCanvasCharacters(v []CanvasCharacterRef) bool {
	if len(v) > 4 {
		return false
	}
	for _, c := range v {
		if !validCharacterID(c.CharacterID) || !canvasText(c.Handle, 32) || !canvasText(c.Name, 120) || !canvasText(c.VoiceID, 256) || !canvasText(c.Revision, 128) || len(c.Slots) > 6 {
			return false
		}
		for _, s := range c.Slots {
			if !isCharacterCardSlot(s) {
				return false
			}
		}
	}
	return true
}
func cloneCanvasCharacters(v []CanvasCharacterRef) []CanvasCharacterRef {
	out := slices.Clone(v)
	for i := range out {
		out[i].Slots = slices.Clone(out[i].Slots)
	}
	return out
}
func equalCanvasCharacter(a, b CanvasCharacterRef) bool {
	return a.CharacterID == b.CharacterID && a.Handle == b.Handle && a.Name == b.Name && a.VoiceID == b.VoiceID && a.Revision == b.Revision && slices.Equal(a.Slots, b.Slots)
}

// Attach only server-resolved identities. Never trust IDs from a generated blueprint.
func (q *CanvasStoryboardApplyRequest) AttachCharacters(p *CharacterPlan) {
	q.Characters = nil
	for i := range q.Anchors {
		q.Anchors[i].CharacterID = ""
	}
	for i := range q.Shots {
		q.Shots[i].Characters = nil
	}
	if p == nil || len(p.Characters) == 0 {
		return
	}
	q.GraphVersion = CanvasCharacterVersion
	if len(q.Anchors)+len(p.Characters) > CanvasStoryboardMaxAnchors {
		q.Anchors = q.Anchors[:CanvasStoryboardMaxAnchors-len(p.Characters)]
	}
	for i, c := range p.Characters {
		ref := CanvasCharacterRef{CharacterID: c.AssetID, Name: c.Name, Handle: c.Handle, Revision: p.CharacterRevision}
		if c.Voice.Accessible {
			ref.VoiceID = c.Voice.VoiceID
		}
		for _, r := range c.AllottedRefs {
			ref.Slots = append(ref.Slots, r.Slot)
		}
		q.Characters = append(q.Characters, ref)
		key := fmt.Sprintf("character_%d", i+1)
		for slices.ContainsFunc(q.Anchors, func(a CanvasStoryboardAnchor) bool { return a.Key == key }) {
			key += "_"
		}
		content := c.Prompt.Full
		if content == "" {
			content = c.MentionToken
		}
		q.Anchors = append(q.Anchors, CanvasStoryboardAnchor{Key: key, Title: c.Name, Content: content, CharacterID: c.AssetID})
		for j := range q.Shots {
			q.Shots[j].AnchorKeys = append(q.Shots[j].AnchorKeys, key)
		}
	}
	for i := range q.Shots {
		refs := cloneCanvasCharacters(q.Characters)
		q.Shots[i].Characters = &refs
	}
}
