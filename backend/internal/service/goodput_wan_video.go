package service

import (
	"errors"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	GoodPutWanVideoModel     = "wan/wan3.0-video"
	goodPutWanMinSeconds     = 2
	goodPutWanMaxSeconds     = 30
	goodPutWanDefaultSeconds = 5
	goodPutWanDefaultSize    = "1280x720"
)

var goodPutWanVideoTiers = [...]struct {
	resolution   string
	ceilingCents int64
	sizes        [5]string
}{
	{VideoBillingResolution720P, 30, [5]string{"1280x720", "720x1280", "720x720", "960x720", "720x960"}},
	{VideoBillingResolution480P, 15, [5]string{"832x480", "480x832", "480x480", "640x480", "480x640"}},
	{VideoBillingResolution1080P, 60, [5]string{"1920x1080", "1080x1920", "1080x1080", "1440x1080", "1080x1440"}},
}

func IsGoodPutWanVideoGroup(group *Group) bool {
	return isGoodPutWalletGroup(group) && group.SubscriptionType == SubscriptionTypeStandard && len(group.ModelAllowlist.Models) == 1 &&
		group.ModelAllowlist.Models[0] == GoodPutWanVideoModel
}

func isConfiguredGoodPutWanVideoGroup(cfg *config.Config, group *Group) bool {
	if cfg == nil || group == nil || group.ID <= 0 {
		return false
	}
	if isConfiguredUnifiedVideoGroup(cfg, group) {
		return group.ModelAllowlist.Allows(GoodPutWanVideoModel)
	}
	return IsGoodPutWanVideoGroup(group) && cfg.Gateway.GoodPutVideoWanGroupID == group.ID
}

func goodPutWanVideoResolution(size string) string {
	for _, tier := range goodPutWanVideoTiers {
		if slices.Contains(tier.sizes[:], size) {
			return tier.resolution
		}
	}
	return ""
}

func goodPutWanHasConfiguredPrice(group *Group, resolution string) bool {
	if !IsGoodPutWanVideoGroup(group) && !(isVideoStudioModelOnly(group) && group.ModelAllowlist.Allows(GoodPutWanVideoModel)) {
		return false
	}
	price := LookupVideoModelPrice(group.VideoModelPrices, GoodPutWanVideoModel, resolution)
	return price != nil && finitePositiveVideoCost(*price)
}

func parseGoodPutWanVideo(req goodPutVideoPayload) (*GoodPutVideoRequest, error) {
	seconds, err := req.Seconds.Int64()
	if err != nil || seconds < goodPutWanMinSeconds || seconds > goodPutWanMaxSeconds {
		return nil, errors.New("seconds for Wan 3.0 must be an integer from 2 to 30")
	}
	if req.Size == "" {
		req.Size = goodPutWanDefaultSize
	} else {
		req.Size = strings.NewReplacer("*", "x", "×", "x").Replace(req.Size)
	}
	resolution := goodPutWanVideoResolution(req.Size)
	if resolution == "" {
		return nil, errors.New("size must match a supported Wan 3.0 canvas at 480p, 720p, or 1080p")
	}
	if req.Seed != nil && (*req.Seed < 0 || *req.Seed > 1<<31-1) {
		return nil, errors.New("seed for Wan 3.0 must be an integer from 0 to 2147483647")
	}
	for _, media := range req.Media {
		if media.Type != "first_frame" && media.Type != "last_frame" {
			return nil, errors.New("only text and first/last frames are enabled for Wan 3.0")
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
