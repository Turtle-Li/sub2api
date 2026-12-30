package plugin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

type singleFetchAttempt struct{}

// WithSingleFetchAttempt lets the poller own backoff without multiplying HTTP attempts.
func WithSingleFetchAttempt(ctx context.Context) context.Context {
	return context.WithValue(ctx, singleFetchAttempt{}, true)
}

var ErrPublicRejected = errors.New("public directory rejected request")

// Only trusted, configured public sources may call this helper. No credentials or redirects.
func Fetch(ctx context.Context, c *http.Client, endpoint string) ([]byte, error) {
	attempts := 3
	if ctx.Value(singleFetchAttempt{}) == true {
		attempts = 1
	}
	for i := range attempts {
		if i != 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(i) * time.Second):
			}
		}
		req, e := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
		if e != nil {
			return nil, e
		}
		resp, e := c.Do(req)
		if e != nil {
			continue
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
		resp.Body.Close()
		if e == nil && resp.StatusCode == 200 && len(b) <= 32<<20 {
			return b, nil
		}
		if resp.StatusCode < 500 && resp.StatusCode != 429 && resp.StatusCode != 408 && e == nil {
			return nil, ErrPublicRejected
		}
	}
	return nil, errors.New("public directory unavailable")
}
