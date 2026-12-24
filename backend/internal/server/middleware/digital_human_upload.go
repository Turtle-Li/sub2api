package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type dhTicketKey struct{}

func DigitalHumanTicket(ctx context.Context) string {
	v, _ := ctx.Value(dhTicketKey{}).(string)
	return v
}

// Strip bearer material before Gin access logging, error reporting or redirects.
// Only this exact PUT route has its own streaming limit.
func DigitalHumanBodyLimit(next http.Handler, limit int64) http.Handler {
	normal := next
	if limit > 0 {
		normal = http.MaxBytesHandler(next, limit)
	}
	upload := http.MaxBytesHandler(next, service.DigitalHumanUploadMaxBytes+1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ticket, matched := strings.CutPrefix(r.URL.Path, service.DigitalHumanUploadPrefix)
		if !matched {
			normal.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodPut || ticket == "" || strings.Contains(ticket, "/") || len(ticket) > 4096 || r.URL.RawQuery != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		r = r.Clone(context.WithValue(r.Context(), dhTicketKey{}, ticket))
		r.URL.Path = service.DigitalHumanUploadPrefix + "redacted"
		r.URL.RawPath = ""
		r.RequestURI = r.URL.Path
		upload.ServeHTTP(w, r)
	})
}
