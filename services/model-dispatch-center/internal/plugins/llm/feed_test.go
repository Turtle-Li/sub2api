package llm

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestBrokerAndPublicFeeds(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/admin/dispatch/upstream-models" || r.URL.Query().Get("account_ref") != "opaque" || r.Header.Get("X-Dispatch-Signature") == "" {
			t.Error("not signed broker call")
		}
		io.WriteString(w, `{"code":0,"data":{"domain":"llm","account_ref":"opaque","models":[{"id":"family-2","owned_by":"owner"}]}}`)
	}))
	defer broker.Close()
	cl := mainclient.New(broker.URL, "dummy", "dummy", "", 30*time.Second, nil)
	public := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("x-api-key") != "" {
			t.Error("exposed credentials")
		}
		var text string
		switch r.URL.Host {
		case "models.dev":
			text = `{"owner":{"models":{"family-2":{"id":"family-2","cost":{"input":2,"output":4},"source_url":"https://reference.example/price"}}}}`
		case "openrouter.ai":
			text = `{"data":[{"id":"owner/family-2","pricing":{"prompt":"0.000002","completion":"0.000004"},"source_url":"https://pricing.reference.example"}]}`
		case "owner.example":
			text = `[{"model":"family-2","input_price_per_mtok":2,"output_price_per_mtok":4}]`
		default:
			t.Fatal("unexpected destination")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text))}, nil
	})}
	l := Plugin{HTTP: public, Main: cl, Ref: "opaque", Vendors: map[string]string{"owner": "https://owner.example/pricing"}}
	s, e := l.Fetch(t.Context(), plugin.MainCatalog{Defaults: []byte("[]")})
	if e != nil || len(s.Evidence) != 3 {
		t.Fatal(e, len(s.Evidence))
	}
	obs, e := l.Normalize(s)
	if e != nil || len(obs) != 1 || obs[0].Risk != plugin.L2 {
		t.Fatal(obs, e)
	}
}
