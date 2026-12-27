package service

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

type CharacterCardSpec struct {
	Handle                 string   `json:"handle"`
	RoleTitle              string   `json:"role_title,omitempty"`
	Gender                 string   `json:"gender,omitempty"`
	AgeRange               string   `json:"age_range,omitempty"`
	StyleTags              []string `json:"style_tags"`
	AppearancePrompt       string   `json:"appearance_prompt,omitempty"`
	NegativePrompt         string   `json:"negative_prompt,omitempty"`
	Personality            string   `json:"personality,omitempty"`
	VoiceStyleInstruction  string   `json:"voice_style_instruction,omitempty"`
	BoundVoiceID           string   `json:"bound_voice_id,omitempty"`
	BoundVoiceAssetID      string   `json:"bound_voice_asset_id,omitempty"`
	BoundVoiceName         string   `json:"bound_voice_name,omitempty"`
	BoundTurnaroundAssetID string   `json:"bound_turnaround_asset_id,omitempty"`
	BoundPlateAssetID      string   `json:"bound_plate_asset_id,omitempty"`
	DefaultReferenceSlots  []string `json:"default_reference_slots"`
}

type CharacterCardMediaRef struct {
	SourceAssetID string `json:"source_asset_id"`
	SourceKind    string `json:"source_kind"`
	ItemID        int64  `json:"item_id"`
	Slot          string `json:"slot"`
	Title         string `json:"title"`
	MimeType      string `json:"mime_type"`
	ByteSize      int64  `json:"byte_size"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	DurationMS    int    `json:"duration_ms"`
	AssetURI      string `json:"asset_uri"`
	ContentPath   string `json:"content_path"`
}

type CharacterCardVoiceBinding struct {
	VoiceID          string `json:"voice_id"`
	VoiceAssetID     string `json:"voice_asset_id"`
	Name             string `json:"name"`
	StyleInstruction string `json:"style_instruction"`
	Accessible       bool   `json:"accessible"`
	Source           string `json:"source"`
}

type CharacterCardCompleteness struct {
	HasPortrait   bool `json:"has_portrait"`
	HasTurnaround bool `json:"has_turnaround"`
	HasPlateVideo bool `json:"has_plate_video"`
	HasVoice      bool `json:"has_voice"`
	HasPrompt     bool `json:"has_prompt"`
	Score         int  `json:"score"`
}

type CharacterCardBundle struct {
	AllImages        []CharacterCardMediaRef    `json:"-"`
	Asset            DigitalAsset               `json:"asset"`
	Handle           string                     `json:"handle"`
	MentionToken     string                     `json:"mention_token"`
	RoleTitle        string                     `json:"role_title"`
	Gender           string                     `json:"gender"`
	AgeRange         string                     `json:"age_range"`
	StyleTags        []string                   `json:"style_tags"`
	AppearancePrompt string                     `json:"appearance_prompt"`
	NegativePrompt   string                     `json:"negative_prompt"`
	Personality      string                     `json:"personality"`
	PromptSnippet    string                     `json:"prompt_snippet"`
	CoverMedia       *CharacterCardMediaRef     `json:"cover_media"`
	ReferenceImages  []CharacterCardMediaRef    `json:"reference_images"`
	PlateVideo       *CharacterCardMediaRef     `json:"plate_video"`
	Voice            *CharacterCardVoiceBinding `json:"voice"`
	Completeness     CharacterCardCompleteness  `json:"completeness"`
	MissingBindings  []string                   `json:"missing_bindings,omitempty"`
}

type CharacterCardAssembleRequest struct {
	Space       DigitalAssetSpace `json:"space"`
	TeamID      int64             `json:"team_id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Spec        map[string]any    `json:"spec"`
}

const characterCardSpecLimit = 16 << 10

func characterCardSlots() []string {
	return []string{"portrait", "front", "sheet", "side", "back"}
}

func isCharacterCardSlot(slot string) bool {
	return slot == "plate_video" || slices.Contains(characterCardSlots(), slot)
}

func characterHandle(s string) string {
	return strings.TrimLeft(strings.Join(strings.Fields(s), ""), "@")
}

// Map returns a detached JSON object so per-viewer redaction never mutates stored fields.
func (s CharacterCardSpec) Map() map[string]any {
	b, _ := json.Marshal(s)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// NormalizeCharacterCardSpec accepts only the public fields, including on generic asset writes.
func NormalizeCharacterCardSpec(name string, raw map[string]any) (CharacterCardSpec, error) {
	var s CharacterCardSpec
	b, err := json.Marshal(raw)
	if err != nil || len(b) > characterCardSpecLimit {
		return s, ErrDigitalAssetInvalid
	}
	fields := map[string]struct {
		dst *string
		max int
	}{
		"handle": {&s.Handle, 32}, "role_title": {&s.RoleTitle, 80}, "gender": {&s.Gender, 7},
		"age_range": {&s.AgeRange, 40}, "appearance_prompt": {&s.AppearancePrompt, 1200},
		"negative_prompt": {&s.NegativePrompt, 600}, "personality": {&s.Personality, 500},
		"voice_style_instruction": {&s.VoiceStyleInstruction, 240}, "bound_voice_id": {&s.BoundVoiceID, 128},
		"bound_voice_asset_id": {&s.BoundVoiceAssetID, 96}, "bound_voice_name": {&s.BoundVoiceName, 160},
		"bound_turnaround_asset_id": {&s.BoundTurnaroundAssetID, 96}, "bound_plate_asset_id": {&s.BoundPlateAssetID, 96},
	}
	s.StyleTags = []string{}
	for key, value := range raw {
		if key == "style_tags" || key == "default_reference_slots" {
			values, ok := value.([]any)
			if list, typed := value.([]string); typed {
				ok = true
				for _, v := range list {
					values = append(values, v)
				}
			}
			if !ok {
				return s, ErrDigitalAssetInvalid
			}
			for _, entry := range values {
				v, ok := entry.(string)
				if !ok {
					return s, ErrDigitalAssetInvalid
				}
				v = strings.TrimSpace(v)
				if key == "style_tags" {
					if v == "" || slices.Contains(s.StyleTags, v) {
						continue
					}
					if len(s.StyleTags) >= 8 || strings.ContainsRune(v, 0) || utf8.RuneCountInString(v) > 24 {
						return s, ErrDigitalAssetInvalid
					}
					s.StyleTags = append(s.StyleTags, v)
				} else {
					if !slices.Contains(characterCardSlots(), v) {
						return s, ErrDigitalAssetInvalid
					}
					if !slices.Contains(s.DefaultReferenceSlots, v) {
						s.DefaultReferenceSlots = append(s.DefaultReferenceSlots, v)
					}
				}
			}
			continue
		}
		f, known := fields[key]
		v, ok := value.(string)
		if !known || !ok {
			return s, ErrDigitalAssetInvalid
		}
		v = strings.TrimSpace(v)
		if key == "handle" {
			v = characterHandle(v)
		}
		if strings.ContainsRune(v, 0) || utf8.RuneCountInString(v) > f.max {
			return s, ErrDigitalAssetInvalid
		}
		*f.dst = v
	}
	s.Gender = strings.ToLower(s.Gender)
	switch s.Gender {
	case "", "female", "male", "neutral", "other":
	default:
		return s, ErrDigitalAssetInvalid
	}
	if s.Handle == "" {
		runes := []rune(characterHandle(name))
		if len(runes) == 0 {
			return s, ErrDigitalAssetInvalid
		}
		s.Handle = string(runes[:min(32, len(runes))])
	}
	if len(s.DefaultReferenceSlots) == 0 {
		s.DefaultReferenceSlots = characterCardSlots()
	}
	if b, _ := json.Marshal(s); len(b) > characterCardSpecLimit {
		return s, ErrDigitalAssetInvalid
	}
	return s, nil
}

func (s CharacterCardSpec) VoiceReference() string {
	if s.BoundVoiceAssetID != "" {
		return s.BoundVoiceAssetID
	}
	if strings.HasPrefix(s.BoundVoiceID, "cv_") {
		return s.BoundVoiceID
	}
	return ""
}

func characterMediaRef(asset *DigitalAsset, kind string, it DigitalAssetItem) CharacterCardMediaRef {
	return CharacterCardMediaRef{
		SourceAssetID: asset.PublicID, SourceKind: kind, ItemID: it.ID, Slot: it.Slot, Title: it.Title,
		MimeType: it.MimeType, ByteSize: it.ByteSize, Width: it.Width, Height: it.Height, DurationMS: it.DurationMS,
		AssetURI:    fmt.Sprintf("asset://%s#%s", asset.PublicID, it.Slot),
		ContentPath: fmt.Sprintf("/api/v1/assets/%s/items/%d/content", asset.PublicID, it.ID),
	}
}

// CharacterCardBindings is scoped to one caller and one request. Assets never grant
// access transitively, including when a personal card is shared with a team.
type CharacterCardBindings map[string]*DigitalAsset

func (s CharacterCardSpec) BindingIDs() []string {
	return []string{s.BoundTurnaroundAssetID, s.BoundPlateAssetID, s.VoiceReference()}
}

func (visible CharacterCardBindings) lookup(id string, kind DigitalAssetType) *DigitalAsset {
	a := visible[id]
	if id == "" || a == nil || a.AssetType != kind {
		return nil
	}
	if a.PublicID != id && !(kind == DigitalAssetTypeVoice && a.SourceRefID == id) {
		return nil
	}
	if kind == DigitalAssetTypeVoice && !strings.HasPrefix(a.SourceRefID, "cv_") {
		return nil
	}
	return a
}

func (visible CharacterCardBindings) Verify(s *CharacterCardSpec) error {
	if s.BoundTurnaroundAssetID != "" && visible.lookup(s.BoundTurnaroundAssetID, DigitalAssetTypeCharacterTurnaround) == nil {
		return ErrDigitalAssetInvalid
	}
	if s.BoundPlateAssetID != "" && visible.lookup(s.BoundPlateAssetID, DigitalAssetTypeDigitalHumanPlate) == nil {
		return ErrDigitalAssetInvalid
	}
	if id := s.VoiceReference(); id != "" {
		voice := visible.lookup(id, DigitalAssetTypeVoice)
		if voice == nil {
			return ErrDigitalAssetInvalid
		}
		s.BoundVoiceID, s.BoundVoiceAssetID, s.BoundVoiceName = voice.SourceRefID, voice.PublicID, voice.Name
	}
	return nil
}

func (b *CharacterCardBundle) bindVoice(s *CharacterCardSpec, visible CharacterCardBindings) {
	v := &CharacterCardVoiceBinding{StyleInstruction: s.VoiceStyleInstruction, Source: "unverified"}
	if id := s.VoiceReference(); id != "" {
		if a := visible.lookup(id, DigitalAssetTypeVoice); a != nil {
			s.BoundVoiceID, s.BoundVoiceAssetID, s.BoundVoiceName = a.SourceRefID, a.PublicID, a.Name
			v.Source, v.Accessible = "custom_voice", true
		} else {
			b.MissingBindings = append(b.MissingBindings, "voice_inaccessible")
			s.BoundVoiceID, s.BoundVoiceAssetID, s.BoundVoiceName = "", "", ""
		}
	} else if s.BoundVoiceID != "" {
		for _, preset := range AudioStudioSystemVoices() {
			if strings.EqualFold(s.BoundVoiceID, preset.ID) {
				v.Source, v.Accessible = "system_preset", true
				if s.BoundVoiceName == "" {
					s.BoundVoiceName = preset.Name
				}
				break
			}
		}
	} else {
		return
	}
	v.VoiceID, v.VoiceAssetID, v.Name = s.BoundVoiceID, s.BoundVoiceAssetID, s.BoundVoiceName
	b.Voice = v
}

func BuildCharacterCardBundle(card DigitalAsset, s CharacterCardSpec, visible CharacterCardBindings) *CharacterCardBundle {
	b := &CharacterCardBundle{
		Handle: s.Handle, MentionToken: "@" + s.Handle, RoleTitle: s.RoleTitle, Gender: s.Gender, AgeRange: s.AgeRange,
		StyleTags: append([]string{}, s.StyleTags...), AppearancePrompt: s.AppearancePrompt, NegativePrompt: s.NegativePrompt,
		Personality: s.Personality, ReferenceImages: []CharacterCardMediaRef{},
	}
	var parts []string
	for _, v := range []string{s.AppearancePrompt, strings.Join(s.StyleTags, "、")} {
		if v != "" {
			parts = append(parts, v)
		}
	}
	b.PromptSnippet = strings.Join(parts, "，")
	turnaround := visible.lookup(s.BoundTurnaroundAssetID, DigitalAssetTypeCharacterTurnaround)
	if s.BoundTurnaroundAssetID != "" && turnaround == nil {
		b.MissingBindings = append(b.MissingBindings, "turnaround_inaccessible")
		s.BoundTurnaroundAssetID = ""
	}
	plate := visible.lookup(s.BoundPlateAssetID, DigitalAssetTypeDigitalHumanPlate)
	if s.BoundPlateAssetID != "" && plate == nil {
		b.MissingBindings = append(b.MissingBindings, "plate_inaccessible")
		s.BoundPlateAssetID = ""
	}
	b.bindVoice(&s, visible)
	// Keep the first item per logical slot, matching asset:// resolution order.
	images := make(map[string]CharacterCardMediaRef)
	collect := func(a *DigitalAsset, kind string) {
		if a == nil {
			return
		}
		for _, it := range a.Items {
			if it.ID <= 0 || it.StorageKey == "" {
				continue
			}
			slot := it.Slot
			if slot == "plate_video" && kind != "turnaround" && strings.HasPrefix(it.MimeType, "video/") && b.PlateVideo == nil {
				ref := characterMediaRef(a, kind, it)
				b.PlateVideo = &ref
				continue
			}
			if !strings.HasPrefix(it.MimeType, "image/") {
				continue
			}
			if kind == "plate" {
				if slot != "portrait_image" && slot != "cover_frame" {
					continue
				}
				slot = "portrait"
			} else if !slices.Contains(characterCardSlots(), slot) || (kind == "turnaround" && slot == "portrait") {
				continue
			}
			if _, taken := images[slot]; !taken || (kind == "plate" && it.Slot == "portrait_image" && images[slot].Slot == "cover_frame") {
				images[slot] = characterMediaRef(a, kind, it)
			}
		}
	}
	collect(&card, "self")
	collect(turnaround, "turnaround")
	collect(plate, "plate")
	for _, slot := range s.DefaultReferenceSlots {
		if ref, ok := images[slot]; ok {
			b.ReferenceImages = append(b.ReferenceImages, ref)
		}
	}
	for _, slot := range characterCardSlots() {
		if ref, ok := images[slot]; ok {
			b.AllImages = append(b.AllImages, ref)
			if b.CoverMedia == nil {
				b.CoverMedia = &ref
			}
		}
	}
	c := &b.Completeness
	_, c.HasPortrait = images["portrait"]
	c.HasTurnaround = images["sheet"].ItemID != 0 || (images["front"].ItemID != 0 && images["side"].ItemID != 0 && images["back"].ItemID != 0)
	c.HasPlateVideo = b.PlateVideo != nil
	c.HasVoice = b.Voice != nil && b.Voice.Accessible
	c.HasPrompt = s.AppearancePrompt != ""
	for _, ok := range []bool{c.HasPortrait, c.HasTurnaround, c.HasPlateVideo, c.HasVoice, c.HasPrompt} {
		if ok {
			c.Score += 20
		}
	}
	card.Spec = s.Map()
	card.CoverStorageKey = ""
	card.Items = slices.Clone(card.Items)
	for i := range card.Items {
		card.Items[i].StorageKey = ""
		card.Items[i].Metadata = nil
	}
	b.Asset = card
	return b
}

// HydrateCharacterCards resolves a page in one batch. Keep the original item keys
// for private content reads, but expose only authorized binding metadata to all APIs.
func HydrateCharacterCards(cards []DigitalAsset, load func([]string) (CharacterCardBindings, error)) error {
	specs := make(map[int]CharacterCardSpec)
	seen := make(map[string]bool)
	var ids []string
	for i := range cards {
		a := &cards[i]
		if a.AssetType != DigitalAssetTypeCharacterCard || a.CharacterCard != nil {
			continue
		}
		s, err := NormalizeCharacterCardSpec(a.Name, a.Spec)
		if err != nil {
			return err
		}
		specs[i] = s
		for _, id := range s.BindingIDs() {
			if id != "" && !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
	}
	var visible CharacterCardBindings
	if len(ids) > 0 {
		var err error
		visible, err = load(ids)
		if err != nil {
			return err
		}
	}
	for i, s := range specs {
		b := BuildCharacterCardBundle(cards[i], s, visible)
		cards[i].Spec = b.Asset.Spec
		cards[i].CharacterCard = b
	}
	return nil
}
