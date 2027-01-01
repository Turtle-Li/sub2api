package service

import "strings"

func (s *BatchImagePublicService) bridgeModel(model string) *bridgeModel {
	provider := imageBridgeProviderForModel(model)
	if provider == "" || s == nil || s.ProviderRegistry == nil {
		return nil
	}
	raw, ok := s.ProviderRegistry.Get(provider)
	if !ok {
		return nil
	}
	p, ok := raw.(*OpenAIImagesBatchProvider)
	if !ok || !p.SubmissionAvailable() {
		return nil
	}
	e, ok := p.executor.(*bridgeImageExecutor)
	if !ok {
		return nil
	}
	m, ok := e.models[model]
	if !ok {
		return nil
	}
	return &m
}
func (s *BatchImagePublicService) modelCapabilities(model string) *BatchImageModelCapabilities {
	if m := s.bridgeModel(model); m != nil {
		caps := m.BatchImageModelCapabilities
		return &caps
	}
	if isWorkBuddyImageModel(model) {
		return &BatchImageModelCapabilities{ImageSizes: []string{"1K"}, AspectRatios: []string{}, DefaultImageSize: "1K", MaxReferenceImages: workBuddyImageReferenceCount(model), ResponseMimeTypes: []string{"image/png"}}
	}
	if model == "muse-image" {
		return &BatchImageModelCapabilities{ImageSizes: []string{"1K"}, AspectRatios: []string{}, DefaultImageSize: "1K", DefaultAspectRatio: "", MaxReferenceImages: 1, ResponseMimeTypes: []string{"image/png"}}
	}
	return nil
}

// ModelCapabilities returns normalized capabilities for a supported batch image
// model, or nil if the model is not registered for batch image execution.
func (s *BatchImagePublicService) ModelCapabilities(model string) *BatchImageModelCapabilities {
	if s == nil {
		return nil
	}
	if caps := s.modelCapabilities(model); caps != nil {
		return caps
	}
	if _, ok := batchImageModelPlatform(model); !ok {
		return nil
	}
	if isGeminiCompatibleImageModel(model) {
		sizes := []string{"1K"}
		if s.Config != nil && s.Config.ImageUpscale.Active() {
			sizes = []string{"1K", "2K", "4K"}
		}
		return &BatchImageModelCapabilities{
			ImageSizes:         sizes,
			AspectRatios:       []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"},
			DefaultImageSize:   "1K",
			DefaultAspectRatio: "",
			MaxReferenceImages: maxBatchImageReferenceImagesForModel(model),
			ResponseMimeTypes:  []string{"image/png"},
		}
	}
	if IsGPTImageGenerationModel(model) {
		sizes := []string{"1K"}
		if s.Config != nil && s.Config.ImageUpscale.Active() {
			sizes = []string{"1K", "2K", "4K"}
		}
		return &BatchImageModelCapabilities{
			ImageSizes:         sizes,
			AspectRatios:       []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"},
			DefaultImageSize:   "1K",
			DefaultAspectRatio: "",
			MaxReferenceImages: maxBatchImageReferenceImagesForModel(model),
			ResponseMimeTypes:  batchImageOpenAIMimeTypes(model),
		}
	}
	return nil
}

// IsBatchImageModel reports whether model is recognized by the unified batch
// image router (Gemini, GPT Image, Wan, Seedream, Muse, WorkBuddy Hunyuan).
func IsBatchImageModel(model string) bool {
	_, ok := batchImageModelPlatform(model)
	return ok
}

// IsGeminiImageModel reports whether model is a Gemini-family image generation
// model (gemini-2.5-flash-image, gemini-3-pro-image, gemini-3.1-flash-image,
// gemini-3.1-flash-lite-image, etc.).
func IsGeminiImageModel(model string) bool {
	return isGeminiCompatibleImageModel(model)
}

// IsBatchImageBridgeOrCrossPlatformModel reports whether model should be served
// via the unified batch image engine when called through OpenAI /v1/images/* on
// the aggregated image group (i.e. non-OpenAI-direct models such as Gemini,
// Wan, Seedream, and WorkBuddy Hunyuan).
func IsBatchImageBridgeOrCrossPlatformModel(model string) bool {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" || IsGPTImageGenerationModel(trimmed) || strings.EqualFold(trimmed, MuseImageModel) {
		return false
	}
	return IsBatchImageModel(trimmed)
}
