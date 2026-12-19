//go:build unit

package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMediaStudioPolicyChangeRequiresExplicitBooleanAndNoExtraFields(t *testing.T) {
	base := `{"expected_revision":"` + strings.Repeat("0", 64) + `","kind":"video","model":"wan/wan3.0-video","policy":%s}`
	for _, tc := range []struct {
		name, policy, tail string
		valid              bool
	}{
		{"allow a deliberate clear", `{"disabled":false,"official_prices":{}}`, "", true},
		{"video notice", `{"disabled":false,"official_prices":{},"plaza_status":"delisted","replacement_model":"seedance-2.6","plaza_notice_until":"2027-03-01"}`, "", true},
		{"require an explicit choice", `{"official_prices":{}}`, "", false},
		{"do not implicitly clear references", `{"disabled":false}`, "", false},
		{"reject null references", `{"disabled":false,"official_prices":null}`, "", false},
		{"reject unrelated routing fields", `{"disabled":false,"official_prices":{},"group_id":46}`, "", false},
		{"reject trailing values", `{"disabled":false,"official_prices":{}}`, `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("PUT", "/model-policy", strings.NewReader(strings.Replace(base, "%s", tc.policy, 1)+tc.tail))
			change, ok := decodeMediaStudioPolicyChange(c)
			require.Equal(t, tc.valid, ok)
			if tc.valid {
				require.Equal(t, service.GoodPutWanVideoModel, change.Model)
				require.False(t, change.Policy.Disabled)
				require.NotNil(t, change.Policy.OfficialPrices)
				if tc.name == "video notice" {
					require.True(t, change.Policy.IsPaused())
					require.Equal(t, "seedance-2.6", change.Policy.ReplacementModel)
					require.Equal(t, "2027-03-01", change.Policy.PlazaNoticeUntil)
				}
			}
		})
	}
}
