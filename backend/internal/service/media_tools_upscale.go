package service

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"time"
)

var ErrMediaToolsUpscaleSize = &MediaToolsError{400, "media_tools_image_too_large_for_upscale", "高清修复原图最长边不能超过 2048 像素，且总像素不能超过 2,097,152，请先缩小图片"}

type mediaToolsUpscaler interface {
	Active() bool
	Upscale(context.Context, []byte, int) (*ImageUpscaleResult, error)
}

type MediaToolsUpscaleQuota struct {
	MediaToolsAllowance
	Enabled      bool  `json:"enabled"`
	Available    bool  `json:"available"`
	MaxDimension int   `json:"max_dimension"`
	MaxPixels    int   `json:"max_pixels"`
	Scales       []int `json:"scales"`
}

func (s *MediaToolsService) upscale(ctx context.Context, in MediaToolsInput) (*MediaToolsResult, error) {
	const model = "Real-ESRGAN"
	if !s.safeModel(model) {
		return nil, ErrMediaToolsUnavailable
	}
	started := time.Now()
	result, err := s.upscaler.Upscale(ctx, in.Image, in.Scale)
	ms := time.Since(started).Milliseconds()
	if err != nil || result == nil {
		return nil, ErrMediaToolsUnavailable
	}
	// Bound decoded memory before decoding, and never follow or expose a provider URL.
	w, h, _, err := decodeUpscaleImageConfig(result.Data)
	if err != nil || w > imageUpscaleMaxSourceDimension*in.Scale || h > imageUpscaleMaxSourceDimension*in.Scale || w*h > imageUpscaleMaxSourcePixels*in.Scale*in.Scale {
		return nil, ErrMediaToolsUnavailable
	}
	im, _, err := image.Decode(bytes.NewReader(result.Data))
	if err != nil {
		return nil, ErrMediaToolsUnavailable
	}
	var out bytes.Buffer
	if err = png.Encode(&out, im); err != nil {
		return nil, ErrMediaToolsUnavailable
	}
	return &MediaToolsResult{PNG: out.Bytes(), Model: model, InferMS: strconv.FormatInt(ms, 10), OutputSize: fmt.Sprintf("%dx%d", w, h)}, nil
}
