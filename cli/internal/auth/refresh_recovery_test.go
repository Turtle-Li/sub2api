package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func refreshFixture(t *testing.T, store *Store, c ProfileCredentials) *Authenticator {
	t.Helper()
	if err := store.Save(DefaultProfile, c); err != nil {
		t.Fatal(err)
	}
	return NewAuthenticator(store)
}

func TestRefreshUndeliveredAndRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	for _, pending := range []bool{false, true} {
		seed := ProfileCredentials{BaseURL: srv.URL, RefreshToken: "old-rt"}
		if pending {
			seed.RefreshAttemptID = "0123456789abcdef"
			seed.RefreshAttemptCount = 2
			seed.RefreshStartedAt = time.Now().UTC().Add(-time.Minute)
		}
		a := refreshFixture(t, NewStore(filepath.Join(t.TempDir(), "credentials.json")), seed)
		noNetwork := errors.New("dial failed before write")
		a.HTTPClient = &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, noNetwork }}}
		for _, failure := range []string{"dial", "429"} {
			if failure == "429" {
				a.HTTPClient = srv.Client()
			}
			_, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false)
			var oe *OAuthError
			if failure == "dial" && !errors.Is(err, noNetwork) || failure == "429" && (!errors.As(err, &oe) || oe.StatusCode != 429) {
				t.Fatalf("%s: unexpected error: %v", failure, err)
			}
			c, err := a.Store.Load(DefaultProfile)
			if err != nil || c.RefreshInFlight || c.RefreshUncertain || c.RefreshAttemptCount != seed.RefreshAttemptCount || c.RefreshAttemptID != seed.RefreshAttemptID || !c.RefreshStartedAt.Equal(seed.RefreshStartedAt) {
				t.Fatalf("%s changed recovery state (pending=%t): %v", failure, pending, err)
			}
		}
	}
}

func TestRefreshRecoverySurvivesInterruptedRequest(t *testing.T) {
	for _, mode := range []string{"disconnect", "non-JSON", "crash"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now().UTC()
			store := NewStore(filepath.Join(t.TempDir(), "credentials.json"))
			var calls atomic.Int32
			var firstID atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := store.Load(DefaultProfile)
				id := r.PostFormValue("refresh_attempt_id")
				if err != nil || !c.RefreshInFlight || c.RefreshAttemptID != id || len(id) != 32 || r.PostFormValue("refresh_token") != "old-rt" {
					t.Errorf("request not bound to durable in-flight state: %v", err)
				}
				if calls.Add(1) == 1 && mode != "crash" {
					firstID.Store(id)
					if mode == "disconnect" {
						panic(http.ErrAbortHandler)
					}
					_, _ = w.Write([]byte("<html>proxy timeout</html>"))
					return
				}
				if mode == "crash" && id != "0123456789abcdef0123456789abcdef" || mode != "crash" && firstID.Load() != id {
					t.Error("retry sent a different attempt ID")
				}
				if c.RefreshAttemptCount != 2 || !c.RefreshStartedAt.Equal(now) {
					t.Error("retry reset the attempt counter or window")
				}
				_ = json.NewEncoder(w).Encode(TokenResponse{AccessToken: "new-at", RefreshToken: "new-rt", ExpiresIn: 43200})
			}))
			defer srv.Close()
			seed := ProfileCredentials{BaseURL: srv.URL, AccessToken: "old-at", AccessExpiresAt: now.Add(5 * time.Minute), RefreshToken: "old-rt"}
			if mode == "crash" {
				seed.RefreshInFlight, seed.RefreshStartedAt = true, now
				seed.RefreshAttemptCount, seed.RefreshAttemptID = 1, "0123456789abcdef0123456789abcdef"
				seed.AccessExpiresAt = now.Add(time.Hour) // interrupted forced refresh
			}
			a := refreshFixture(t, store, seed)
			a.Now = func() time.Time { return now }
			if mode != "crash" {
				if _, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false); err == nil {
					t.Fatal("expected interrupted response at the five-minute refresh boundary")
				}
			}
			pending, err := store.Load(DefaultProfile)
			if err != nil || !pending.RefreshRecoveryPending(now) || pending.RefreshAttemptCount != 1 || pending.RefreshInFlight != (mode == "crash") {
				t.Fatalf("attempt not recoverable: %v", err)
			}
			next := NewAuthenticator(NewStore(store.Path()))
			next.Now = func() time.Time { return now.Add(time.Minute) }
			if _, err := next.EnsureAccessToken(context.Background(), DefaultProfile, false); err != nil {
				t.Fatal(err)
			}
			c, err := store.Load(DefaultProfile)
			if err != nil || c.RefreshToken != "new-rt" || c.AccessToken != "new-at" || !c.AccessExpiresAt.Equal(next.now().Add(12*time.Hour)) || c.RefreshInFlight || c.RefreshUncertain || c.RefreshAttemptID != "" || c.RefreshAttemptCount != 0 || !c.RefreshStartedAt.IsZero() {
				t.Fatalf("recovery did not commit clean credentials: %v", err)
			}
		})
	}
}

func TestRefreshCrashOutsideRecoveryBounds(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name     string
		inFlight bool
		seed     ProfileCredentials
	}{
		{name: "crash-no-id", inFlight: true, seed: ProfileCredentials{RefreshStartedAt: now}},
		{name: "crash-malformed-id", inFlight: true, seed: ProfileCredentials{RefreshAttemptID: "malformed", RefreshAttemptCount: 1, RefreshStartedAt: now}},
		{name: "crash-expired-window", inFlight: true, seed: ProfileCredentials{RefreshAttemptID: "0123456789abcdef", RefreshAttemptCount: 1, RefreshStartedAt: now.Add(-11 * time.Minute)}},
		{name: "crash-exhausted-count", inFlight: true, seed: ProfileCredentials{RefreshAttemptID: "0123456789abcdef", RefreshAttemptCount: 3, RefreshStartedAt: now}},
		{name: "pending-expired-window", inFlight: false, seed: ProfileCredentials{RefreshAttemptID: "0123456789abcdef", RefreshAttemptCount: 1, RefreshStartedAt: now.Add(-11 * time.Minute)}},
		{name: "pending-exhausted-count", inFlight: false, seed: ProfileCredentials{RefreshAttemptID: "0123456789abcdef", RefreshAttemptCount: 3, RefreshStartedAt: now}},
		{name: "pending-malformed-id", inFlight: false, seed: ProfileCredentials{RefreshAttemptID: "malformed", RefreshAttemptCount: 1, RefreshStartedAt: now}},
	}
	var serverHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seed := tc.seed
			seed.RefreshInFlight = tc.inFlight
			seed.BaseURL = srv.URL
			seed.RefreshToken = "old-rt"
			if !seed.IsRefreshUncertain(now) {
				t.Fatalf("expected IsRefreshUncertain=true for %s", tc.name)
			}
			a := refreshFixture(t, NewStore(filepath.Join(t.TempDir(), "credentials.json")), seed)
			a.Now = func() time.Time { return now }
			if _, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false); err != ErrRefreshUncertain {
				t.Fatalf("unexpected outcome: %v", err)
			}
			c, err := a.Store.Load(DefaultProfile)
			if err != nil || !c.RefreshUncertain || c.RefreshInFlight || c.RefreshAttemptID != "" {
				t.Fatalf("unsafe attempt not locked cleanly: %+v err=%v", c, err)
			}
		})
	}
	if serverHits.Load() != 0 {
		t.Fatalf("expired/invalid recovery state must not replay server; hits=%d", serverHits.Load())
	}
}

type failWriteConn struct {
	net.Conn
}

func (c failWriteConn) Write(p []byte) (int, error) {
	return len(p) / 2, errors.New("connection reset while writing request")
}

func TestRefreshPartialWritePreservesAttemptID(t *testing.T) {
	now := time.Now().UTC()
	store := NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	a := refreshFixture(t, store, ProfileCredentials{
		BaseURL:      "http://127.0.0.1:18080",
		RefreshToken: "old-rt",
	})
	a.Now = func() time.Time { return now }
	a.HTTPClient = &http.Client{
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				c1, c2 := net.Pipe()
				t.Cleanup(func() {
					_ = c1.Close()
					_ = c2.Close()
				})
				return failWriteConn{Conn: c1}, nil
			},
		},
	}
	if _, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false); err == nil {
		t.Fatal("expected error on partial request write")
	}
	c, err := store.Load(DefaultProfile)
	if err != nil {
		t.Fatal(err)
	}
	if c.RefreshInFlight || c.RefreshUncertain || !c.RefreshRecoveryPending(now) || c.RefreshAttemptCount != 1 {
		t.Fatalf("partial write must preserve attempt ID for safe recovery, got %+v", c)
	}
}

func TestRefreshPermanentErrorAndInvalidRotation(t *testing.T) {
	for _, code := range []string{"invalid_grant", "access_denied", "invalid_client", "unauthorized_client", "invalid_scope", "missing", "unchanged"} {
		t.Run(code, func(t *testing.T) {
			var revoked atomic.Bool
			badRotation := code == "missing" || code == "unchanged"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/cli/oauth/revoke" {
					revoked.Store(r.PostFormValue("token") == "new-at")
					return
				}
				if badRotation {
					resp := TokenResponse{AccessToken: "new-at", ExpiresIn: 43200}
					if code == "unchanged" {
						resp.RefreshToken = "old-rt"
					}
					_ = json.NewEncoder(w).Encode(resp)
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
			}))
			defer srv.Close()
			a := refreshFixture(t, NewStore(filepath.Join(t.TempDir(), "credentials.json")), ProfileCredentials{BaseURL: srv.URL, RefreshToken: "old-rt"})
			_, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false)
			var oe *OAuthError
			if badRotation && err != ErrRefreshUncertain || !badRotation && (!errors.As(err, &oe) || oe.Code != code) || revoked.Load() != badRotation {
				t.Fatalf("unexpected refresh failure: %v", err)
			}
			c, err := a.Store.Load(DefaultProfile)
			if err != nil || !c.RefreshUncertain || c.RefreshInFlight || c.RefreshAttemptID != "" || c.RefreshAttemptCount != 0 || !c.RefreshStartedAt.IsZero() {
				t.Fatalf("permanent error did not lock refresh: %v", err)
			}
		})
	}
}

func TestRefreshMigratesLegacyProfile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TokenResponse{AccessToken: "new-at", RefreshToken: "new-rt", ExpiresIn: 43200})
	}))
	defer srv.Close()
	root := t.TempDir()
	legacy := NewStore(filepath.Join(root, "sub2", "credentials.json"))
	if err := legacy.Save(DefaultProfile, ProfileCredentials{BaseURL: srv.URL, RefreshToken: "old-rt"}); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Save("other", ProfileCredentials{BaseURL: srv.URL, RefreshToken: "other-rt"}); err != nil {
		t.Fatal(err)
	}
	primary := NewStore(filepath.Join(root, "ttapi", "credentials.json"))
	if _, err := NewAuthenticator(primary).EnsureAccessToken(context.Background(), DefaultProfile, false); err != nil {
		t.Fatal(err)
	}
	if c, err := primary.Load(DefaultProfile); err != nil || c.RefreshToken != "new-rt" {
		t.Fatalf("primary not rotated: %v", err)
	}
	if _, err := legacy.Load(DefaultProfile); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("legacy profile not removed: %v", err)
	}
	if c, err := legacy.Load("other"); err != nil || c.RefreshToken != "other-rt" {
		t.Fatalf("unrelated profile changed: %v", err)
	}
}

func TestCleanupLegacyProfileRejectsUnsafeFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix mode and symlink checks")
	}
	root := t.TempDir()
	primary := NewStore(filepath.Join(root, "ttapi", "credentials.json"))
	legacy := NewStore(filepath.Join(root, "sub2", "credentials.json"))
	if err := legacy.Save(DefaultProfile, ProfileCredentials{BaseURL: "https://example.org", RefreshToken: "original"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "ttai"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "ttai", "credentials.json")
	if err := os.Symlink(legacy.Path(), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(legacy.Path(), 0644); err != nil {
		t.Fatal(err)
	}
	primary.CleanupLegacyProfile(DefaultProfile)
	if _, err := os.Readlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(legacy.Path(), 0600); err != nil {
		t.Fatal(err)
	}
	if c, err := legacy.Load(DefaultProfile); err != nil || c.RefreshToken != "original" {
		t.Fatalf("unsafe legacy profile modified: %v", err)
	}
}
