package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGeneratePKCE(t *testing.T) {
	pair, err := GeneratePKCE()
	if err != nil {
		t.Fatalf("GeneratePKCE failed: %v", err)
	}
	if len(pair.Verifier) != 43 || len(pair.Challenge) != 43 {
		t.Fatalf("expected 43-char base64url verifier and challenge, got %d and %d", len(pair.Verifier), len(pair.Challenge))
	}
	sum := sha256.Sum256([]byte(pair.Verifier))
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	if pair.Challenge != want {
		t.Fatalf("challenge mismatch: got %s, want %s", pair.Challenge, want)
	}
}

func TestLoopbackPKCELoginAndStorePermissions(t *testing.T) {
	var receivedChallenge string
	var receivedRedirect string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/cli/oauth/metadata":
			_ = json.NewEncoder(w).Encode(Metadata{
				Resource:              CLIResourceURN,
				ClientID:              DefaultClient,
				AuthorizationEndpoint: srv.URL + "/oauth/cli/authorize",
				TokenEndpoint:         srv.URL + "/api/v1/cli/oauth/token",
				RevocationEndpoint:    srv.URL + "/api/v1/cli/oauth/revoke",
				ScopesSupported:       []string{"account:read", "canvas:read"},
			})
		case "/api/v1/cli/oauth/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "code-123" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			if r.Form.Get("redirect_uri") != receivedRedirect {
				http.Error(w, `{"error":"invalid_grant","error_description":"redirect mismatch"}`, http.StatusBadRequest)
				return
			}
			verifier := r.Form.Get("code_verifier")
			sum := sha256.Sum256([]byte(verifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != receivedChallenge {
				http.Error(w, `{"error":"invalid_grant","error_description":"pkce mismatch"}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(TokenResponse{
				AccessToken:  "s2cli_at_test1",
				RefreshToken: "s2cli_rt_test1",
				TokenType:    "Bearer",
				ExpiresIn:    600,
				Scope:        "account:read canvas:read",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	storePath := filepath.Join(t.TempDir(), "credentials.json")
	store := NewStore(storePath)
	authenticator := NewAuthenticator(store)

	res, err := authenticator.Login(context.Background(), LoginOptions{
		BaseURL:    srv.URL,
		Profile:    "work",
		DeviceName: "Test-Mac",
		Timeout:    10 * time.Second,
		OpenBrowser: func(authURL string) error {
			u, parseErr := url.Parse(authURL)
			if parseErr != nil {
				return parseErr
			}
			q := u.Query()
			receivedChallenge = q.Get("code_challenge")
			receivedRedirect = q.Get("redirect_uri")
			cbURL := receivedRedirect + "?code=code-123&state=" + url.QueryEscape(q.Get("state"))
			go func() {
				resp, getErr := http.Get(cbURL)
				if getErr == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if res.Profile != "work" || len(res.Scopes) != 2 {
		t.Fatalf("unexpected login result: %+v", res)
	}

	info, err := os.Stat(storePath)
	if err != nil {
		t.Fatalf("stat credentials: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 credentials file mode, got %04o", perm)
	}

	saved, err := store.Load("work")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if saved.AccessToken != "s2cli_at_test1" || saved.RefreshToken != "s2cli_rt_test1" {
		t.Fatalf("unexpected saved credentials: %+v", saved)
	}
}

func TestConcurrentRefreshRotatesOnceWithoutReplay(t *testing.T) {
	var refreshCalls atomic.Int32
	var seenRefreshMu sync.Mutex
	consumed := map[string]bool{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/cli/oauth/token" {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		rt := r.Form.Get("refresh_token")
		seenRefreshMu.Lock()
		if consumed[rt] {
			seenRefreshMu.Unlock()
			http.Error(w, `{"error":"invalid_grant","error_description":"replay detected"}`, http.StatusBadRequest)
			return
		}
		consumed[rt] = true
		seenRefreshMu.Unlock()

		refreshCalls.Add(1)
		time.Sleep(40 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(TokenResponse{
			AccessToken:  "s2cli_at_rotated",
			RefreshToken: "s2cli_rt_rotated",
			TokenType:    "Bearer",
			ExpiresIn:    600,
			Scope:        "account:read",
		})
	}))
	defer srv.Close()

	store := NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	if err := store.Save(DefaultProfile, ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        DefaultClient,
		Resource:        CLIResourceURN,
		AccessToken:     "s2cli_at_expired",
		RefreshToken:    "s2cli_rt_initial",
		AccessExpiresAt: now.Add(-1 * time.Minute),
		Scopes:          []string{"account:read"},
	}); err != nil {
		t.Fatalf("Save initial creds failed: %v", err)
	}

	authenticator := NewAuthenticator(store)
	authenticator.Now = func() time.Time { return now }

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	tokens := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			creds, err := authenticator.EnsureAccessToken(context.Background(), DefaultProfile, false)
			if err != nil {
				errs <- err
				return
			}
			tokens <- creds.AccessToken
		}()
	}
	wg.Wait()
	close(errs)
	close(tokens)

	for err := range errs {
		t.Fatalf("concurrent refresh failed: %v", err)
	}
	for tok := range tokens {
		if tok != "s2cli_at_rotated" {
			t.Fatalf("expected rotated token, got %q", tok)
		}
	}
	if calls := refreshCalls.Load(); calls != 1 {
		t.Fatalf("expected exactly 1 refresh call under lock, got %d", calls)
	}
}

func TestLogoutRevokesAndDeletes(t *testing.T) {
	var revokedToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/cli/oauth/revoke" {
			_ = r.ParseForm()
			revokedToken = r.Form.Get("token")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	store := NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	_ = store.Save(DefaultProfile, ProfileCredentials{
		BaseURL:      srv.URL,
		ClientID:     DefaultClient,
		AccessToken:  "s2cli_at_1",
		RefreshToken: "s2cli_rt_1",
	})
	authenticator := NewAuthenticator(store)
	if err := authenticator.Logout(context.Background(), DefaultProfile); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	if revokedToken != "s2cli_rt_1" {
		t.Fatalf("expected refresh token revocation, got %q", revokedToken)
	}
	if _, err := store.Load(DefaultProfile); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("expected ErrNotLoggedIn after logout, got %v", err)
	}
}
