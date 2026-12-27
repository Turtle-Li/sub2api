// Package redistest provides isolated Redis fixtures without importing the service layer.
package redistest

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	*miniredis.Miniredis
	Client *redis.Client
}

func New(t *testing.T) *Server {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &Server{Miniredis: mr, Client: client}
}
