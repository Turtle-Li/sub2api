package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGoodPutWanCatalogPricingListCeilings(t *testing.T) {
	makeCatalog := func(model string, tiers map[string]string) string {
		var tierParts, meterParts []string
		for res, price := range tiers {
			tierParts = append(tierParts, fmt.Sprintf(`"%s":"%s"`, res, price))
			meterParts = append(meterParts, fmt.Sprintf(`{"meter":"video_seconds_%s","unit":"second","price_per_unit":"%s"}`, res, price))
		}
		return fmt.Sprintf(`{"models":[{"public_model":"%s","price":{"mode":"meter","currency":"CNY","per_video_second_tiers":{%s},"meter_prices":[%s]}}]}`,
			model, strings.Join(tierParts, ","), strings.Join(meterParts, ","))
	}

	cases := []struct {
		name  string
		model string
		tiers map[string]string
		want  bool
	}{
		{
			name:  "wan3.0 promo 50pct allowed",
			model: GoodPutWanVideoModel,
			tiers: map[string]string{"480p": "0.15", "720p": "0.30", "1080p": "0.60"},
			want:  true,
		},
		{
			name:  "wan3.0 list price allowed",
			model: GoodPutWanVideoModel,
			tiers: map[string]string{"480p": "0.30", "720p": "0.60", "1080p": "1.20"},
			want:  true,
		},
		{
			name:  "wan3.0 above list price rejected",
			model: GoodPutWanVideoModel,
			tiers: map[string]string{"480p": "0.31", "720p": "0.60", "1080p": "1.20"},
			want:  false,
		},
		{
			name:  "wan3.0 prime promo 50pct allowed",
			model: GoodPutWanVideoPrimeModel,
			tiers: map[string]string{"480p": "0.225", "720p": "0.45", "1080p": "0.90"},
			want:  true,
		},
		{
			name:  "wan3.0 prime list price allowed",
			model: GoodPutWanVideoPrimeModel,
			tiers: map[string]string{"480p": "0.45", "720p": "0.90", "1080p": "1.80"},
			want:  true,
		},
		{
			name:  "wan3.0 prime above list price rejected",
			model: GoodPutWanVideoPrimeModel,
			tiers: map[string]string{"480p": "0.45", "720p": "0.91", "1080p": "1.80"},
			want:  false,
		},
		{
			name:  "wan2.7-t2v promo 50pct allowed",
			model: GoodPutWan27T2VModel,
			tiers: map[string]string{"720p": "0.30", "1080p": "0.50"},
			want:  true,
		},
		{
			name:  "wan2.7-i2v list price allowed",
			model: GoodPutWan27I2VModel,
			tiers: map[string]string{"720p": "0.60", "1080p": "1.00"},
			want:  true,
		},
		{
			name:  "wan2.7-r2v above list price rejected",
			model: GoodPutWan27R2VModel,
			tiers: map[string]string{"720p": "0.60", "1080p": "1.01"},
			want:  false,
		},
		{
			name:  "wan2.7 unexpected 480p tier rejected",
			model: GoodPutWan27T2VModel,
			tiers: map[string]string{"480p": "0.15", "720p": "0.30", "1080p": "0.50"},
			want:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := goodPutVideoCatalogAllows(strings.NewReader(makeCatalog(tc.model, tc.tiers)), tc.model)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestParseGoodPutWanVideoModels(t *testing.T) {
	t.Run("wan3.0 prime supports 480p 30s audio and frames", func(t *testing.T) {
		body := `{"model":"wan/wan3.0-video-prime","prompt":"ocean wave","size":"832x480","seconds":30,"audio":true,"media":[{"type":"first_frame","url":"https://example.com/a.png"}]}`
		req, err := ParseGoodPutVideoRequest("application/json", []byte(body))
		require.NoError(t, err)
		require.Equal(t, GoodPutWanVideoPrimeModel, req.Info().Model)
		require.Equal(t, VideoBillingResolution480P, req.Info().Resolution)
		require.Equal(t, 30, req.Info().DurationSeconds)
	})

	t.Run("wan2.7-t2v rejects media audio 480p and >15s", func(t *testing.T) {
		okBody := `{"model":"wan/wan2.7-t2v","prompt":"sunset","size":"1280x720","seconds":15,"prompt_extend":false}`
		req, err := ParseGoodPutVideoRequest("application/json", []byte(okBody))
		require.NoError(t, err)
		require.Equal(t, VideoBillingResolution720P, req.Info().Resolution)
		require.Equal(t, 15, req.Info().DurationSeconds)

		for _, bad := range []string{
			`{"model":"wan/wan2.7-t2v","prompt":"sunset","size":"832x480","seconds":5}`,
			`{"model":"wan/wan2.7-t2v","prompt":"sunset","size":"1280x720","seconds":16}`,
			`{"model":"wan/wan2.7-t2v","prompt":"sunset","size":"1280x720","seconds":5,"audio":true}`,
			`{"model":"wan/wan2.7-t2v","prompt":"sunset","size":"1280x720","seconds":5,"input_reference":"https://example.com/a.png"}`,
		} {
			_, err := ParseGoodPutVideoRequest("application/json", []byte(bad))
			require.Error(t, err, bad)
		}
	})

	t.Run("wan2.7-i2v requires first frame and supports 1080p", func(t *testing.T) {
		_, err := ParseGoodPutVideoRequest("application/json", []byte(`{"model":"wan/wan2.7-i2v","prompt":"zoom","size":"1920x1080","seconds":5}`))
		require.Error(t, err)

		req, err := ParseGoodPutVideoRequest("application/json", []byte(`{"model":"wan/wan2.7-i2v","prompt":"zoom","size":"1920x1080","seconds":5,"input_reference":"https://example.com/first.png"}`))
		require.NoError(t, err)
		require.Equal(t, VideoBillingResolution1080P, req.Info().Resolution)
	})

	t.Run("wan2.7-r2v requires media references and rejects input_reference", func(t *testing.T) {
		_, err := ParseGoodPutVideoRequest("application/json", []byte(`{"model":"wan/wan2.7-r2v","prompt":"walk","size":"1280x720","seconds":5}`))
		require.Error(t, err)

		_, err = ParseGoodPutVideoRequest("application/json", []byte(`{"model":"wan/wan2.7-r2v","prompt":"walk","size":"1280x720","seconds":5,"input_reference":"https://example.com/char.png"}`))
		require.Error(t, err)

		req, err := ParseGoodPutVideoRequest("application/json", []byte(`{"model":"wan/wan2.7-r2v","prompt":"walk","size":"1280x720","seconds":8,"media":[{"type":"reference_image","url":"https://example.com/char.png"}]}`))
		require.NoError(t, err)
		require.Equal(t, VideoBillingResolution720P, req.Info().Resolution)
		require.Equal(t, 8, req.Info().DurationSeconds)
	})
}
