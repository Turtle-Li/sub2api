package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClassifyGalleryTags(t *testing.T) {
	t.Run("xianxia anime gets accurate canonical tags", func(t *testing.T) {
		tags := ClassifyGalleryTags(GalleryClassifyInput{
			Title:   "雨夜听剑：废柴剑修一剑破苍穹",
			Prompt:  "顶级国风3D玄幻漫剧史诗动作短片，银发白衣少年剑客凌空御剑破苍穹。",
			Channel: "drama",
		})
		require.NotEmpty(t, tags)
		require.LessOrEqual(t, len(tags), 2)
		require.Contains(t, tags, "国风仙侠")
		for _, tag := range tags {
			require.True(t, IsGalleryPresetTag(tag))
		}
	})

	t.Run("ecommerce product clip classifies cleanly", func(t *testing.T) {
		tags := ClassifyGalleryTags(GalleryClassifyInput{
			Title:   "冷萃抹茶拿铁微距广告",
			Prompt:  "顶级商业饮品高速摄影微距广告，抹茶粉落入白瓷茶碗与冰块碰撞。",
			Channel: "video",
		})
		require.Contains(t, tags, "电商产品")
	})

	t.Run("cyberpunk english prompt classifies as sci-fi", func(t *testing.T) {
		tags := ClassifyGalleryTags(GalleryClassifyInput{
			Title:   "Neon Samurai",
			Prompt:  "A futuristic cyberpunk mecha running across a neon city rooftop with holograms.",
			Channel: "video",
		})
		require.Contains(t, tags, "科幻赛博")
	})

	t.Run("generic test video returns empty slice instead of guessing", func(t *testing.T) {
		tags := ClassifyGalleryTags(GalleryClassifyInput{
			Title:   "测试一下视频效果",
			Prompt:  "一个人走在路上回头看了一眼，光线柔和。",
			Channel: "video",
		})
		require.Empty(t, tags)
	})
}
