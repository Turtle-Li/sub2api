package plugin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// Only trusted, configured public sources may call this helper. No credentials or redirects.
func Fetch(ctx context.Context, c *http.Client, endpoint string) ([]byte, error) {
	for i := 0; i < 3; i++ {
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
		if resp.StatusCode < 500 && resp.StatusCode != 429 {
			break
		}
	}
	return nil, errors.New("public directory unavailable")
}
