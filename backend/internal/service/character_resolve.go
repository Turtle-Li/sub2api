package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrCharacterNotFound        = infraerrors.NotFound("CHARACTER_NOT_FOUND", "角色不存在或无权使用")
	ErrCharacterHandleAmbiguous = infraerrors.Conflict("CHARACTER_HANDLE_AMBIGUOUS", "多个角色使用相同标识，请指定资产 ID")
	ErrCharacterChanged         = infraerrors.Conflict("CHARACTER_CHANGED", "角色已变更，请重新报价")
)

type CharacterCandidate struct {
	AssetID     string                  `json:"asset_id"`
	Name        string                  `json:"name"`
	Handle      string                  `json:"handle"`
	AccessScope DigitalAssetAccessScope `json:"access_scope"`
	TeamName    string                  `json:"team_name"`
}
type CharacterSummary struct {
	Handle       string                    `json:"handle"`
	MentionToken string                    `json:"mention_token"`
	Completeness CharacterCardCompleteness `json:"completeness"`
}
type CharacterResolveRequest struct {
	Target            string   `json:"target"`
	Model             string   `json:"model"`
	Characters        []string `json:"characters"`
	Slots             []string `json:"slots"`
	CharacterSlots    []string `json:"character_slots"`
	CharacterMode     string   `json:"character_mode"`
	NoCharacterPrompt bool     `json:"no_character_prompt"`
	CharacterRevision string   `json:"character_revision"`
	PromptLimitBytes  int      `json:"prompt_limit_bytes"`
	MaxReferences     int      `json:"max_references"`
}
type CharacterAccess struct {
	Scope    DigitalAssetAccessScope `json:"scope"`
	Editable bool                    `json:"editable"`
}
type CharacterReady struct {
	ImageRef          bool `json:"image_ref"`
	VideoRef          bool `json:"video_ref"`
	DigitalHumanVideo bool `json:"digital_human_video"`
	DigitalHumanImage bool `json:"digital_human_image"`
	TTS               bool `json:"tts"`
}
type CharacterBlocking struct {
	Code    string   `json:"code"`
	Affects []string `json:"affects"`
	Message string   `json:"message"`
	Fix     string   `json:"fix"`
}
type CharacterPrompt struct {
	Short    string `json:"short"`
	Full     string `json:"full"`
	Negative string `json:"negative"`
	Lang     string `json:"lang"`
}
type CharacterReference struct {
	URI           string `json:"uri"`
	SourceURI     string `json:"source_uri"`
	SourceAssetID string `json:"source_asset_id"`
	ItemID        int64  `json:"item_id"`
	Slot          string `json:"slot"`
	MimeType      string `json:"mime_type"`
	MediaKind     string `json:"media_kind"`
	ImageIndex    int    `json:"image_index"`
}
type CharacterPlate struct {
	URI           string `json:"uri"`
	SourceURI     string `json:"source_uri"`
	SourceAssetID string `json:"source_asset_id"`
	ItemID        int64  `json:"item_id"`
	Slot          string `json:"slot"`
	MimeType      string `json:"mime_type"`
	DurationMS    int    `json:"duration_ms"`
}
type CharacterVoice struct {
	VoiceID          string `json:"voice_id"`
	VoiceName        string `json:"voice_name"`
	StyleInstruction string `json:"style_instruction"`
	Source           string `json:"source"`
	Accessible       bool   `json:"accessible"`
}
type ResolvedCharacter struct {
	AssetID      string               `json:"asset_id"`
	Handle       string               `json:"handle"`
	MentionToken string               `json:"mention_token"`
	Name         string               `json:"name"`
	Access       CharacterAccess      `json:"access"`
	ReadyFor     CharacterReady       `json:"ready_for"`
	Blocking     []CharacterBlocking  `json:"blocking"`
	Prompt       CharacterPrompt      `json:"prompt"`
	AllottedRefs []CharacterReference `json:"allotted_refs"`
	PlateVideo   *CharacterPlate      `json:"plate_video,omitempty"`
	Voice        CharacterVoice       `json:"voice"`
}
type MergedCharacterRef struct {
	URI         string `json:"uri"`
	SourceURI   string `json:"source_uri"`
	Slot        string `json:"slot"`
	MimeType    string `json:"mime_type"`
	MediaKind   string `json:"media_kind"`
	ImageIndex  int    `json:"image_index"`
	CharacterID string `json:"character_id"`
}
type DroppedCharacterRef struct {
	CharacterID string `json:"character_id"`
	URI         string `json:"uri"`
	Slot        string `json:"slot"`
	Reason      string `json:"reason"`
}
type CharacterMerged struct {
	PromptPrefix          string                `json:"prompt_prefix"`
	NegativePrompt        string                `json:"negative_prompt"`
	References            []MergedCharacterRef  `json:"references"`
	PlateVideoURI         string                `json:"plate_video_uri"`
	PlateVideoMimeType    string                `json:"plate_video_mime_type"`
	VoiceID               string                `json:"voice_id"`
	VoiceStyleInstruction string                `json:"voice_style_instruction"`
	Dropped               []DroppedCharacterRef `json:"dropped"`
	PromptBytes           int                   `json:"prompt_bytes"`
	PromptLimitBytes      int                   `json:"prompt_limit_bytes"`
	PromptTruncated       bool                  `json:"prompt_truncated"`
}
type CharacterPlan struct {
	Target            string              `json:"target"`
	Model             string              `json:"model"`
	CharacterRevision string              `json:"character_revision"`
	Characters        []ResolvedCharacter `json:"characters"`
	Merged            CharacterMerged     `json:"merged"`
	UsageHints        []string            `json:"usage_hints"`
}
type AmbiguousCharacterError struct{ Candidates []CharacterCandidate }

func (e *AmbiguousCharacterError) Error() string { return ErrCharacterHandleAmbiguous.Error() }
func (e *AmbiguousCharacterError) Unwrap() error { return ErrCharacterHandleAmbiguous }

type CharacterResolver struct{ Store DigitalAssetStore }
type characterFinder interface {
	FindCharacterCardsByHandle(context.Context, int64, string) ([]DigitalAsset, error)
}
type voiceChecker interface {
	CharacterVoiceAccessible(context.Context, int64, string) (bool, error)
}

func (r CharacterResolver) ResolveCharacterCardIdentity(ctx context.Context, actor int64, rawToken string) (*DigitalAsset, error) {
	token := strings.TrimSpace(rawToken)
	if actor <= 0 || token == "" || r.Store == nil {
		return nil, ErrCharacterNotFound
	}
	if !strings.HasPrefix(token, "da_cc_") {
		handle := characterHandle(token)
		if handle == "" || utf8.RuneCountInString(handle) > 32 {
			return nil, ErrCharacterNotFound
		}
		if f, ok := r.Store.(characterFinder); ok {
			rows, err := f.FindCharacterCardsByHandle(ctx, actor, handle)
			if err != nil {
				return nil, err
			}
			if len(rows) == 0 {
				return nil, ErrCharacterNotFound
			}
			if len(rows) > 1 {
				e := &AmbiguousCharacterError{}
				for _, a := range rows {
					team := a.OwnerTeamName
					if team == "" {
						team = a.SharedTeamName
					}
					name, _ := a.Spec["handle"].(string)
					e.Candidates = append(e.Candidates, CharacterCandidate{a.PublicID, a.Name, name, a.AccessScope, team})
				}
				return nil, e
			}
			token = rows[0].PublicID
		} else if !strings.HasPrefix(token, "da_") {
			return nil, ErrCharacterNotFound
		}
	}
	a, err := r.Store.GetDigitalAssetForUser(ctx, actor, token)
	if errors.Is(err, ErrDigitalAssetNotFound) || errors.Is(err, ErrDigitalAssetForbidden) || err == nil && a == nil {
		return nil, ErrCharacterNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.PublicID != token {
		return nil, ErrCharacterNotFound
	}
	if a.AssetType != DigitalAssetTypeCharacterCard {
		return nil, ErrDigitalAssetInvalid
	}
	return a, nil
}

// ResolveBundle uses the same one-hop visibility checks for stored and in-memory cards.
func (r CharacterResolver) ResolveBundle(ctx context.Context, actor int64, token string) (*CharacterCardBundle, error) {
	a, err := r.ResolveCharacterCardIdentity(ctx, actor, token)
	if err != nil {
		return nil, err
	}
	cards := []DigitalAsset{*a}
	err = HydrateCharacterCards(cards, func(ids []string) (CharacterCardBindings, error) {
		visible := CharacterCardBindings{}
		for _, id := range ids {
			src, e := r.Store.GetDigitalAssetForUser(ctx, actor, id)
			if errors.Is(e, ErrDigitalAssetNotFound) || errors.Is(e, ErrDigitalAssetForbidden) {
				continue
			}
			if e != nil {
				return nil, e
			}
			visible[id] = src
		}
		return visible, nil
	})
	if err != nil {
		return nil, err
	}
	b := *cards[0].CharacterCard
	if err = r.CheckVoice(ctx, actor, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

func (r CharacterResolver) CheckVoice(ctx context.Context, actor int64, b *CharacterCardBundle) error {
	if b.Voice == nil || !strings.HasPrefix(b.Voice.VoiceID, "cv_") {
		return nil
	}
	allowed := false
	if check, ok := r.Store.(voiceChecker); ok {
		var err error
		allowed, err = check.CharacterVoiceAccessible(ctx, actor, b.Voice.VoiceID)
		if err != nil {
			return err
		}
	}
	if !allowed {
		v := *b.Voice
		v.Accessible = false
		b.Voice = &v
		b.MissingBindings = append(slices.Clone(b.MissingBindings), "voice_inaccessible")
		if b.Completeness.HasVoice {
			b.Completeness.HasVoice = false
			b.Completeness.Score -= 20
		}
	}
	return nil
}

func (r CharacterResolver) ResolveCharacterCards(ctx context.Context, actor int64, q CharacterResolveRequest) (*CharacterPlan, error) {
	if len(q.Characters) < 1 || len(q.Characters) > 4 || q.PromptLimitBytes < 0 || q.MaxReferences < 0 {
		return nil, ErrDigitalAssetInvalid
	}
	switch q.CharacterMode {
	case "", "auto", "prompt", "refs":
	default:
		return nil, ErrDigitalAssetInvalid
	}
	if q.Target == "video" && IsDigitalHumanVideoModel(q.Model) {
		if len(q.Characters) != 1 {
			return nil, ErrDigitalAssetInvalid
		}
		if spec, ok := DigitalHumanModelSpecFor(q.Model); ok {
			if spec.SupportsPlateVideo && !spec.SupportsPortraitImage {
				q.CharacterSlots = []string{"plate_video"}
			} else if !spec.SupportsPlateVideo && spec.SupportsPortraitImage {
				q.CharacterSlots = []string{"portrait"}
			}
		}
	}
	if len(q.CharacterSlots) > 0 {
		q.Slots = q.CharacterSlots
	}
	for _, s := range q.Slots {
		if !isCharacterCardSlot(s) {
			return nil, ErrDigitalAssetInvalid
		}
	}
	cards := make([]*CharacterCardBundle, 0, len(q.Characters))
	for _, token := range q.Characters {
		b, err := r.ResolveBundle(ctx, actor, token)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(cards, func(prev *CharacterCardBundle) bool { return prev.Asset.PublicID == b.Asset.PublicID }) {
			return nil, ErrDigitalAssetInvalid
		}
		cards = append(cards, b)
	}
	p := buildCharacterPlan(q, cards)
	if q.CharacterRevision != "" && q.CharacterRevision != p.CharacterRevision {
		return nil, ErrCharacterChanged
	}
	return p, nil
}

func logicalCardSlot(slot string) string {
	if slot == "portrait_image" || slot == "cover_frame" {
		return "portrait"
	}
	return slot
}

func buildCharacterPlan(q CharacterResolveRequest, cards []*CharacterCardBundle) *CharacterPlan {
	if q.PromptLimitBytes == 0 {
		q.PromptLimitBytes = 8192
	}
	capacity := VideoStudioMaxReferences
	switch q.Target {
	case "image":
		if n := maxBatchImageReferenceImagesForModel(q.Model); n > 0 {
			capacity = n
		}
	case "video":
		if q.Model != "" {
			m := studioModel(q.Model)
			if m.MaxReferences > 0 {
				capacity = m.MaxReferences
			}
			if m.MaxReferenceImages > 0 {
				capacity = min(capacity, m.MaxReferenceImages)
			}
		}
	}
	if q.MaxReferences == 0 || q.MaxReferences > capacity {
		q.MaxReferences = capacity
	}
	p := &CharacterPlan{Target: q.Target, Model: q.Model, UsageHints: []string{"付费提交请携带 character_revision，数字人需显式提供驱动音频。"}}
	m := &p.Merged
	m.PromptLimitBytes = q.PromptLimitBytes
	m.References = []MergedCharacterRef{}
	m.Dropped = []DroppedCharacterRef{}
	var negatives []string
	for _, b := range cards {
		id := b.Asset.PublicID
		c := ResolvedCharacter{AssetID: id, Handle: b.Handle, MentionToken: b.MentionToken, Name: b.Asset.Name, Access: CharacterAccess{b.Asset.AccessScope, b.Asset.CanManage}, Blocking: []CharacterBlocking{}, AllottedRefs: []CharacterReference{}}
		text := []rune(b.PromptSnippet)
		c.Prompt = CharacterPrompt{string(text[:min(120, len(text))]), b.PromptSnippet, b.NegativePrompt, detectCharacterPromptLang(b.PromptSnippet)}
		if b.NegativePrompt != "" {
			negatives = append(negatives, b.NegativePrompt)
		}
		if v := b.Voice; v != nil {
			c.Voice = CharacterVoice{v.VoiceID, v.Name, v.StyleInstruction, v.Source, v.Accessible}
			if v.Accessible && len(cards) == 1 {
				m.VoiceID = v.VoiceID
				m.VoiceStyleInstruction = v.StyleInstruction
			}
		}
		c.ReadyFor.TTS = c.Voice.Accessible
		if b.Voice != nil && !b.Voice.Accessible && !slices.Contains(b.MissingBindings, "voice_inaccessible") {
			c.Blocking = append(c.Blocking, CharacterBlocking{"voice_inaccessible", []string{"tts"}, "声纹不可用", "请重新授权或选择其他声纹"})
		}
		for _, code := range b.MissingBindings {
			affects := []string{"image_ref", "video_ref"}
			switch code {
			case "voice_inaccessible":
				affects = []string{"tts"}
			case "plate_inaccessible":
				affects = append(affects, "digital_human_video", "digital_human_image")
			}
			c.Blocking = append(c.Blocking, CharacterBlocking{code, affects, "绑定素材不存在或无权使用", "请重新授权或更换绑定素材"})
		}
		if v := b.PlateVideo; v != nil {
			c.PlateVideo = &CharacterPlate{"asset://" + id + "#plate_video", v.AssetURI, v.SourceAssetID, v.ItemID, "plate_video", v.MimeType, v.DurationMS}
			c.ReadyFor.DigitalHumanVideo = true
			if len(cards) == 1 {
				m.PlateVideoURI = c.PlateVideo.URI
				m.PlateVideoMimeType = v.MimeType
			}
		}
		refs := b.ReferenceImages
		if len(q.Slots) > 0 {
			refs = nil
			for _, slot := range q.Slots {
				for _, v := range b.AllImages {
					if logicalCardSlot(v.Slot) == slot && !slices.Contains(refs, v) {
						refs = append(refs, v)
					}
				}
			}
		}
		c.ReadyFor.DigitalHumanImage = b.Completeness.HasPortrait
		c.ReadyFor.ImageRef = len(refs) > 0
		c.ReadyFor.VideoRef = len(refs) > 0 || c.PlateVideo != nil
		for _, v := range refs {
			slot := logicalCardSlot(v.Slot)
			c.AllottedRefs = append(c.AllottedRefs, CharacterReference{"asset://" + id + "#" + slot, v.AssetURI, v.SourceAssetID, v.ItemID, slot, v.MimeType, "image", 0})
		}
		p.Characters = append(p.Characters, c)
	}
	// Round robin ensures every character gets a first image before secondary views.
	for j := 0; j < len(characterCardSlots()); j++ {
		for i := range p.Characters {
			c := &p.Characters[i]
			if j >= len(c.AllottedRefs) {
				continue
			}
			v := &c.AllottedRefs[j]
			if len(m.References) >= q.MaxReferences || q.CharacterMode == "prompt" {
				reason := "reference_limit"
				if q.CharacterMode == "prompt" {
					reason = "prompt_only"
				}
				m.Dropped = append(m.Dropped, DroppedCharacterRef{c.AssetID, v.URI, v.Slot, reason})
				continue
			}
			v.ImageIndex = len(m.References) + 1
			m.References = append(m.References, MergedCharacterRef{v.URI, v.SourceURI, v.Slot, v.MimeType, v.MediaKind, v.ImageIndex, c.AssetID})
		}
	}
	var labels, descriptions []string
	for i := range p.Characters {
		c := &p.Characters[i]
		c.AllottedRefs = slices.DeleteFunc(c.AllottedRefs, func(v CharacterReference) bool { return v.ImageIndex == 0 })
		label := ""
		if len(cards) > 1 {
			label = "[" + c.MentionToken + "]"
			if len(c.AllottedRefs) > 0 {
				label += fmt.Sprintf("(图%d)", c.AllottedRefs[0].ImageIndex)
			}
		}
		labels = append(labels, label)
		descriptions = append(descriptions, c.Prompt.Full)
	}
	if !q.NoCharacterPrompt && q.CharacterMode != "refs" {
		m.NegativePrompt = strings.Join(negatives, "，")
		budget := q.PromptLimitBytes - len(strings.Join(labels, "\n"))
		for i, s := range descriptions {
			limit := max(0, budget/(len(labels)-i))
			cut := clipCharacterBytes(s, limit)
			if cut != s {
				m.PromptTruncated = true
			}
			labels[i] += cut
			budget -= len(cut)
		}
		joined := strings.Join(labels, "\n")
		m.PromptPrefix = clipCharacterBytes(joined, q.PromptLimitBytes)
		m.PromptTruncated = m.PromptTruncated || len(joined) > len(m.PromptPrefix)
		m.PromptBytes = len(m.PromptPrefix)
	}
	// Exclude presentation-only sharing lists. Include bound views outside the default slots.
	type revisionInput struct {
		ID, Name string
		Updated  int64
		Spec     map[string]any
		Images   []CharacterCardMediaRef
		Plate    *CharacterCardMediaRef
		Voice    *CharacterCardVoiceBinding
		Missing  []string
	}
	inputs := make([]revisionInput, 0, len(cards))
	for _, b := range cards {
		inputs = append(inputs, revisionInput{b.Asset.PublicID, b.Asset.Name, b.Asset.UpdatedAt.UnixNano(), b.Asset.Spec, b.AllImages, b.PlateVideo, b.Voice, b.MissingBindings})
	}
	raw, _ := json.Marshal(inputs)
	p.CharacterRevision = fmt.Sprintf("%x", sha256.Sum256(raw))
	return p
}

func detectCharacterPromptLang(s string) string {
	var hasHan, hasLatin bool
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			hasHan = true
		} else if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			hasLatin = true
		}
		if hasHan && hasLatin {
			return "mixed"
		}
	}
	if hasLatin && !hasHan {
		return "en"
	}
	return "zh"
}

func clipCharacterBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
