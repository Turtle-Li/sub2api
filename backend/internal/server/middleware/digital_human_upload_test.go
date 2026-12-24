package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDigitalHumanBodyLimitAndRedaction(t *testing.T) {
	prefix := service.DigitalHumanUploadPrefix
	handler := DigitalHumanBodyLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if r.URL.Path == "/normal" {
			require.Error(t, err)
			require.Empty(t, DigitalHumanTicket(r.Context()))
			return
		}
		require.NoError(t, err)
		require.Equal(t, "signed.ticket", DigitalHumanTicket(r.Context()))
		require.Equal(t, prefix+"redacted", r.RequestURI)
		require.Equal(t, r.RequestURI, r.URL.String())
	}), 3)
	for _, tc := range []struct {
		method, path string
		want         int
	}{{"PUT", prefix + "signed.ticket", 200}, {"PUT", "/normal", 200}, {"GET", prefix + "signed.ticket", 404}, {"PUT", prefix + "signed.ticket?trace=1", 404}, {"PUT", prefix + "a/b", 404}} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader("payload")))
		require.Equal(t, tc.want, w.Code)
	}
}
