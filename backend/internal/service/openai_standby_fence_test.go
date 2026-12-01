package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// No implementation for global reconcile, publication or cleanup: any such
// call panics on the embedded nil interface instead of silently passing.
type observingStandbyCache struct {
	ConcurrencyCache
	UserConcurrencyAuthorizationFenceCache
	ready  []bool
	match  bool
	strict bool
}

func (c *observingStandbyCache) EnableUserConcurrencyAuthorizationFence() { c.strict = true }
func (c *observingStandbyCache) UserConcurrencyAuthorizationFenceReady(context.Context) (bool, error) {
	if len(c.ready) == 0 {
		return false, errors.New("unexpected ready read")
	}
	v := c.ready[0]
	c.ready = c.ready[1:]
	return v, nil
}
func (c *observingStandbyCache) MatchUserConcurrencyProjections(context.Context, map[int64]UserConcurrencyAuthorizationFenceProjection) (bool, error) {
	return c.match, nil
}

func TestOpenAIStandbyObserveFence(t *testing.T) {
	for _, tc := range []struct {
		name               string
		ready              []bool
		match, changed, ok bool
	}{
		{"same", []bool{true, true}, true, false, true}, {"primary unavailable", []bool{false}, true, false, false},
		{"wrong projection", []bool{true}, false, false, false}, {"changed database", []bool{true}, true, true, false},
		{"lost ready", []bool{true, false}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &observingStandbyCache{ready: tc.ready, match: tc.match}
			cfg := &config.Config{}
			cfg.Gateway.OpenAIStandby.Enabled = true
			s := ProvideConcurrencyService(c, nil, cfg)
			reads := 0
			snap := func(context.Context) (map[int64]UserConcurrencyAuthorizationFenceProjection, error) {
				reads++
				rev := int64(3)
				if tc.changed && reads > 1 {
					rev++
				}
				return map[int64]UserConcurrencyAuthorizationFenceProjection{1: {Revision: rev, Ceiling: 2}}, nil
			}
			err := s.ConfigureUserConcurrencyAuthorizationFence(snap, func(context.Context, int64) (UserConcurrencyAuthorizationFenceProjection, bool, error) {
				return UserConcurrencyAuthorizationFenceProjection{}, false, nil
			})
			require.True(t, c.strict)
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrUserConcurrencyAuthorizationFenceNotReady)
			}
			require.Empty(t, c.ready)
		})
	}
}
