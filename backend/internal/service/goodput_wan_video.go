package service

import (
	"errors"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	GoodPutWanVideoModel      = "wan/wan3.0-video"
	GoodPutWanVideoPrimeModel = "wan/wan3.0-video-prime"
	GoodPutWan27T2VModel      = "wan/wan2.7-t2v"
	GoodPutWan27I2VModel      = "wan/wan2.7-i2v"
	GoodPutWan27R2VModel      = "wan/wan2.7-r2v"

	goodPutWanMinSeconds               = 2
	goodPutWanMaxSeconds               = 30
	goodPutWan27MaxSeconds             = 15
	goodPutWan27R2VWithVideoMaxSeconds = 10
	goodPutWanDefaultSeconds           = 5
	goodPutWanDefaultSize              = "1280x720"
)

type goodPutWanTierSpec struct {
	resolution   string
	ceilingCents int64
	sizes        [5]string
}

type goodPutWanModelSpec struct {
	id                string
	label             string
	minSeconds        int
	maxSeconds        int
	defaultSeconds    int
	defaultSize       string
	supportsAudio     bool
	supportsFrames    bool
	requireFirstFrame bool
	maxReferences     int
	requireReferences bool
	referenceKinds    []string
	tiers             []goodPutWanTierSpec
}

var (
	goodPutWan480Sizes  = [5]string{"832x480", "480x832", "480x480", "640x480", "480x640"}
	goodPutWan720Sizes  = [5]string{"1280x720", "720x1280", "720x720", "960x720", "720x960"}
	goodPutWan1080Sizes = [5]string{"1920x1080", "1080x1920", "1080x1080", "1440x1080", "1080x1440"}

	// Ceiling cents match GoodPut official list prices (CNY cents/second) so that
	// 50%-off promotional periods earn margin and reverting to list price neither
	// breaks dispatch nor loses money, while above-list surges still fail closed.
	goodPutWanVideoTiers = [...]goodPutWanTierSpec{
		{VideoBillingResolution720P, 60, goodPutWan720Sizes},
		{VideoBillingResolution480P, 30, goodPutWan480Sizes},
		{VideoBillingResolution1080P, 120, goodPutWan1080Sizes},
	}

	goodPutWanPrimeTiers = [...]goodPutWanTierSpec{
		{VideoBillingResolution720P, 90, goodPutWan720Sizes},
		{VideoBillingResolution480P, 45, goodPutWan480Sizes},
		{VideoBillingResolution1080P, 180, goodPutWan1080Sizes},
	}

	goodPutWan27Tiers = [...]goodPutWanTierSpec{
		{VideoBillingResolution720P, 60, goodPutWan720Sizes},
		{VideoBillingResolution1080P, 100, goodPutWan1080Sizes},
	}

	goodPutWanVideoModelSpecs = [...]goodPutWanModelSpec{
		{
			id: GoodPutWanVideoModel, label: "万相 3.0",
			minSeconds: goodPutWanMinSeconds, maxSeconds: goodPutWanMaxSeconds, defaultSeconds: goodPutWanDefaultSeconds,
			defaultSize: goodPutWanDefaultSize, supportsAudio: true, supportsFrames: true,
			referenceKinds: []string{"image"}, tiers: goodPutWanVideoTiers[:],
		},
		{
			id: GoodPutWanVideoPrimeModel, label: "万相 3.0 高速版",
			minSeconds: goodPutWanMinSeconds, maxSeconds: goodPutWanMaxSeconds, defaultSeconds: goodPutWanDefaultSeconds,
			defaultSize: goodPutWanDefaultSize, supportsAudio: true, supportsFrames: true,
			referenceKinds: []string{"image"}, tiers: goodPutWanPrimeTiers[:],
		},
		{
			id: GoodPutWan27T2VModel, label: "万相 2.7 文生",
			minSeconds: goodPutWanMinSeconds, maxSeconds: goodPutWan27MaxSeconds, defaultSeconds: goodPutWanDefaultSeconds,
			defaultSize: goodPutWanDefaultSize, tiers: goodPutWan27Tiers[:],
		},
		{
			id: GoodPutWan27I2VModel, label: "万相 2.7 图生",
			minSeconds: goodPutWanMinSeconds, maxSeconds: goodPutWan27MaxSeconds, defaultSeconds: goodPutWanDefaultSeconds,
			defaultSize: goodPutWanDefaultSize, supportsFrames: true, requireFirstFrame: true,
			referenceKinds: []string{"image"}, tiers: goodPutWan27Tiers[:],
		},
		{
			id: GoodPutWan27R2VModel, label: "万相 2.7 参考生",
			minSeconds: goodPutWanMinSeconds, maxSeconds: goodPutWan27MaxSeconds, defaultSeconds: goodPutWanDefaultSeconds,
			defaultSize: goodPutWanDefaultSize, maxReferences: 5, requireReferences: true,
			referenceKinds: []string{"image", "video"}, tiers: goodPutWan27Tiers[:],
		},
	}
)

func GoodPutWanVideoModels() []string {
	out := make([]string, len(goodPutWanVideoModelSpecs))
	for i, spec := range goodPutWanVideoModelSpecs {
		out[i] = spec.id
	}
	return out
}

func goodPutWanSpec(model string) (goodPutWanModelSpec, bool) {
	for _, spec := range goodPutWanVideoModelSpecs {
		if spec.id == model {
			return spec, true
		}
	}
	return goodPutWanModelSpec{}, false
}

func IsGoodPutWanVideoModel(model string) bool {
	_, ok := goodPutWanSpec(model)
	return ok
}

func groupAllowsAnyGoodPutWanModel(group *Group) bool {
	if group == nil {
		return false
	}
	for _, spec := range goodPutWanVideoModelSpecs {
		if group.ModelAllowlist.Allows(spec.id) {
			return true
		}
	}
	return false
}

func IsGoodPutWanVideoGroup(group *Group) bool {
	if !isGoodPutWalletGroup(group) || group.SubscriptionType != SubscriptionTypeStandard {
		return false
	}
	return onlyVideoFamily(group.ModelAllowlist.Models, "wan")
}

func isConfiguredGoodPutWanVideoGroup(cfg *config.Config, group *Group) bool {
	if cfg == nil || group == nil || group.ID <= 0 {
		return false
	}
	if isConfiguredUnifiedVideoGroup(cfg, group) {
		return groupAllowsAnyGoodPutWanModel(group)
	}
	return IsGoodPutWanVideoGroup(group) && cfg.Gateway.GoodPutVideoWanGroupID == group.ID
}

func goodPutWanVideoResolutionForModel(model, size string) string {
	spec, ok := goodPutWanSpec(model)
	if !ok {
		return ""
	}
	for _, tier := range spec.tiers {
		if slices.Contains(tier.sizes[:], size) {
			return tier.resolution
		}
	}
	return ""
}

func goodPutWanHasConfiguredPriceForModel(group *Group, model, resolution string) bool {
	if !IsGoodPutWanVideoModel(model) {
		return false
	}
	if !IsGoodPutWanVideoGroup(group) && (!isVideoStudioModelOnly(group) || !group.ModelAllowlist.Allows(model)) {
		return false
	}
	price := LookupVideoModelPrice(group.VideoModelPrices, model, resolution)
	return price != nil && finitePositiveVideoCost(*price)
}

func parseGoodPutWanVideo(req goodPutVideoPayload) (*GoodPutVideoRequest, error) {
	spec, ok := goodPutWanSpec(req.Model)
	if !ok {
		return nil, errors.New("unsupported GoodPut Wan video model")
	}
	seconds, err := req.Seconds.Int64()
	if req.Model == GoodPutWan27R2VModel && slices.ContainsFunc(req.Media, func(m goodPutVideoMedia) bool { return m.Type == "reference_video" }) && (err != nil || seconds < 2 || seconds > goodPutWan27R2VWithVideoMaxSeconds) {
		return nil, errors.New("seconds for wan/wan2.7-r2v with reference_video must be an integer from 2 to 10")
	}
	if err != nil || int(seconds) < spec.minSeconds || int(seconds) > spec.maxSeconds {
		if spec.maxSeconds == goodPutWanMaxSeconds {
			return nil, errors.New("seconds for Wan 3.0 must be an integer from 2 to 30")
		}
		return nil, errors.New("seconds for Wan 2.7 must be an integer from 2 to 15")
	}
	if req.Audio != nil && !spec.supportsAudio {
		return nil, errors.New("audio is supported only by Wan 3.0 models")
	}
	if req.Size == "" {
		req.Size = spec.defaultSize
	} else {
		req.Size = strings.NewReplacer("*", "x", "×", "x").Replace(req.Size)
	}
	resolution := goodPutWanVideoResolutionForModel(req.Model, req.Size)
	if resolution == "" {
		if len(spec.tiers) == 2 {
			return nil, errors.New("size must match a supported Wan 2.7 canvas at 720p or 1080p")
		}
		return nil, errors.New("size must match a supported Wan 3.0 canvas at 480p, 720p, or 1080p")
	}
	if req.Seed != nil && (*req.Seed < 0 || *req.Seed > 1<<31-1) {
		return nil, errors.New("seed for Wan video must be an integer from 0 to 2147483647")
	}
	switch {
	case !spec.supportsFrames && spec.maxReferences == 0:
		if req.InputReference != "" || len(req.Media) > 0 {
			return nil, errors.New("wan/wan2.7-t2v is text-to-video only and does not accept input_reference or media")
		}
	case spec.supportsFrames:
		hasFirst := req.InputReference != ""
		for _, media := range req.Media {
			if media.Type != "first_frame" && media.Type != "last_frame" {
				return nil, errors.New("only text and first/last frames are enabled for this Wan model")
			}
			if media.Type == "first_frame" {
				hasFirst = true
			}
		}
		if spec.requireFirstFrame && !hasFirst {
			return nil, errors.New("wan/wan2.7-i2v requires a first_frame or input_reference image")
		}
	case spec.maxReferences > 0:
		if req.InputReference != "" {
			return nil, errors.New("wan/wan2.7-r2v accepts reference assets via media, not input_reference")
		}
		if len(req.Media) == 0 && spec.requireReferences {
			return nil, errors.New("wan/wan2.7-r2v requires at least one reference image or video in media")
		}
		if len(req.Media) > spec.maxReferences {
			return nil, errors.New("wan/wan2.7-r2v accepts at most 5 reference items in media")
		}
		for _, media := range req.Media {
			if media.Type != "reference_image" && media.Type != "reference_video" {
				return nil, errors.New("wan/wan2.7-r2v only accepts reference_image and reference_video media items")
			}
		}
	}
	images, err := goodPutVideoReferenceImages(req)
	if err != nil {
		return nil, err
	}
	if req.InputReference != "" {
		req.Media = append([]goodPutVideoMedia{{Type: "first_frame", URL: req.InputReference}}, req.Media...)
		req.InputReference = ""
	}
	return &GoodPutVideoRequest{payload: req, info: GrokMediaRequestInfo{
		Model: req.Model, Prompt: req.Prompt, Size: req.Size, N: 1, InputImageURLs: images,
		Resolution: resolution, DurationSeconds: int(seconds),
	}}, nil
}
