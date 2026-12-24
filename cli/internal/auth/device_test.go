package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestDetectLoginEnvironmentPriority(t *testing.T) {
	noFiles := func(string) bool { return false }
	noRead := func(string) string { return "" }
	hasOpener := func(string) bool { return true }
	noOpener := func(string) bool { return false }

	cases := []struct {
		name     string
		goos     string
		env      map[string]string
		exists   func(string) bool
		opener   func(string) bool
		wantMode string
		wantWhy  string
	}{
		{
			name:     "darwin always loopback",
			goos:     "darwin",
			env:      map[string]string{"SSH_CONNECTION": "1 2 3 4"},
			exists:   noFiles,
			opener:   hasOpener,
			wantMode: "loopback",
			wantWhy:  "desktop_non_linux",
		},
		{
			name:     "linux SSH beats DISPLAY",
			goos:     "linux",
			env:      map[string]string{"SSH_CONNECTION": "1.2.3.4 22 5.6.7.8 22", "DISPLAY": ":0"},
			exists:   noFiles,
			opener:   hasOpener,
			wantMode: "device",
			wantWhy:  "linux_ssh_session",
		},
		{
			name:     "linux docker container",
			goos:     "linux",
			env:      map[string]string{"DISPLAY": ":0"},
			exists:   func(p string) bool { return p == "/.dockerenv" },
			opener:   hasOpener,
			wantMode: "device",
			wantWhy:  "linux_container",
		},
		{
			name:     "linux WSL defaults to device",
			goos:     "linux",
			env:      map[string]string{"WSL_DISTRO_NAME": "Ubuntu", "DISPLAY": ":0"},
			exists:   noFiles,
			opener:   hasOpener,
			wantMode: "device",
			wantWhy:  "linux_wsl",
		},
		{
			name:     "linux headless without display",
			goos:     "linux",
			env:      map[string]string{},
			exists:   noFiles,
			opener:   hasOpener,
			wantMode: "device",
			wantWhy:  "linux_no_display",
		},
		{
			name:     "linux display without xdg-open",
			goos:     "linux",
			env:      map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			exists:   noFiles,
			opener:   noOpener,
			wantMode: "device",
			wantWhy:  "linux_no_browser_opener",
		},
		{
			name:     "linux local desktop with xdg-open",
			goos:     "linux",
			env:      map[string]string{"DISPLAY": ":0"},
			exists:   noFiles,
			opener:   hasOpener,
			wantMode: "loopback",
			wantWhy:  "linux_local_desktop",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectLoginEnvironmentWith(tc.goos, "amd64", func(k string) string { return tc.env[k] }, tc.exists, tc.opener, noRead)
			if got.RecommendedMode != tc.wantMode || got.Reason != tc.wantWhy {
				t.Fatalf("got (%s, %s), want (%s, %s)", got.RecommendedMode, got.Reason, tc.wantMode, tc.wantWhy)
			}
		})
	}
}

func TestRefreshUncertainPreventsReplay(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "credentials.json"))

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// Drop connection mid-response to simulate transport uncertainty.
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", 500)
			return
		}
		conn, _, err := hj.Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer srv.Close()

	now := time.Now().UTC()
	if err := store.Save(DefaultProfile, ProfileCredentials{
		BaseURL:         srv.URL,
		ClientID:        DefaultClient,
		Resource:        CLIResourceURN,
		AccessToken:     "s2cli_at_expired",
		RefreshToken:    "s2cli_rt_once",
		AccessExpiresAt: now.Add(-time.Minute),
		Scopes:          []string{"account:read"},
	}); err != nil {
		t.Fatalf("save seed creds: %v", err)
	}

	a := NewAuthenticator(store)
	a.HTTPClient = srv.Client()

	for i := 1; i <= 3; i++ {
		if _, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false); err == nil || err == ErrRefreshUncertain {
			t.Fatalf("expected dropped connection on attempt %d, got %v", i, err)
		}
		c, err := store.Load(DefaultProfile)
		if err != nil || c.RefreshInFlight || c.RefreshUncertain != (i == 3) {
			t.Fatalf("unexpected refresh state after attempt %d: %v", i, err)
		}
		if i == 3 && (c.RefreshAttemptID != "" || c.RefreshAttemptCount != 0 || !c.RefreshStartedAt.IsZero()) {
			t.Fatal("exhausted attempt not cleared")
		}
	}

	// Once exhausted, no further request may reach the server.
	_, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false)
	if err != ErrRefreshUncertain {
		t.Fatalf("expected ErrRefreshUncertain on retry, got %v", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("must not replay old refresh token; server calls=%d", calls.Load())
	}
}

func TestTwoPhaseDeviceLoginLifecycle(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "credentials.json"))

	var approved atomic.Bool
	var pollCount atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/cli/oauth/metadata":
			_ = json.NewEncoder(w).Encode(Metadata{
				Resource:                    CLIResourceURN,
				ClientID:                    DefaultClient,
				AuthorizationEndpoint:       srvURL + "/oauth/cli/authorize",
				DeviceAuthorizationEndpoint: srvURL + "/api/v1/cli/oauth/device",
				TokenEndpoint:               srvURL + "/api/v1/cli/oauth/token",
				RevocationEndpoint:          srvURL + "/api/v1/cli/oauth/revoke",
				GrantTypesSupported:         []string{"authorization_code", "refresh_token", DeviceGrantType},
				ScopesSupported:             []string{"account:read", "canvas:read", "media:image:create", "canvas:delete"},
			})
		case "/api/v1/cli/oauth/device":
			_ = r.ParseForm()
			if r.PostForm.Get("scope") != "account:read canvas:read media:image:create" {
				t.Errorf("unexpected default create scope: %q", r.PostForm.Get("scope"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "s2cli_dc_secret_value_1234567890",
				"user_code":        "ABCDE-FGHJK",
				"verification_uri": srvURL + "/oauth/cli/device",
				"expires_in":       600,
				"interval":         5,
			})
		case "/api/v1/cli/oauth/token":
			n := pollCount.Add(1)
			if !approved.Load() {
				w.WriteHeader(http.StatusBadRequest)
				if n == 1 {
					_ = json.NewEncoder(w).Encode(map[string]string{"error": "slow_down"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(TokenResponse{
				AccessToken:  "s2cli_at_new_token",
				RefreshToken: "s2cli_rt_new_token",
				TokenType:    "Bearer",
				ExpiresIn:    600,
				Scope:        "account:read media:image:create",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	fakeNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	a := NewAuthenticator(store)
	a.HTTPClient = srv.Client()
	a.Now = func() time.Time { return fakeNow }

	// Phase 1: start device login (balanced default create preset excludes canvas:delete).
	pending, err := a.StartDeviceLogin(context.Background(), DeviceLoginOptions{
		BaseURL: srv.URL,
		Profile: DefaultProfile,
		Preset:  "create",
	})
	if err != nil {
		t.Fatalf("StartDeviceLogin: %v", err)
	}
	if pending.UserCode != "ABCDE-FGHJK" || pending.Status != "authorization_pending" || pending.LoginID == "" {
		t.Fatalf("unexpected pending result: %+v", pending)
	}

	// Early complete before interval must not contact server.
	res, err := a.CompleteDeviceLogin(context.Background(), DeviceCompleteOptions{
		Profile: DefaultProfile,
		LoginID: pending.LoginID,
		Wait:    false,
	})
	if err != nil {
		t.Fatalf("early complete: %v", err)
	}
	if res.Status != "authorization_pending" || res.RetryAfter <= 0 || pollCount.Load() != 0 {
		t.Fatalf("expected local pacing without network call, got res=%+v polls=%d", res, pollCount.Load())
	}

	// Advance past interval -> server returns slow_down -> interval increments to 10s.
	fakeNow = fakeNow.Add(6 * time.Second)
	res, err = a.CompleteDeviceLogin(context.Background(), DeviceCompleteOptions{
		Profile: DefaultProfile,
		LoginID: pending.LoginID,
		Wait:    false,
	})
	if err != nil {
		t.Fatalf("slow_down complete: %v", err)
	}
	if res.Status != "authorization_pending" || res.Interval != 10 {
		t.Fatalf("expected interval 10 after slow_down, got %+v", res)
	}

	// Approve on server and advance 11s -> completes cleanly and deletes pending.
	approved.Store(true)
	fakeNow = fakeNow.Add(11 * time.Second)
	res, err = a.CompleteDeviceLogin(context.Background(), DeviceCompleteOptions{
		Profile: DefaultProfile,
		LoginID: pending.LoginID,
		Wait:    false,
	})
	if err != nil {
		t.Fatalf("approved complete: %v", err)
	}
	if res.Status != "authenticated" {
		t.Fatalf("expected authenticated, got %+v", res)
	}
	if _, err := store.LoadPending(DefaultProfile); err != ErrNoPendingLogin {
		t.Fatalf("expected pending deleted after completion, got %v", err)
	}
	creds, err := store.Load(DefaultProfile)
	if err != nil || creds.AccessToken != "s2cli_at_new_token" || creds.CompletedLoginID != pending.LoginID || creds.SessionID == "" {
		t.Fatalf("unexpected saved credentials: %+v err=%v", creds, err)
	}
}

func TestCLI2ReviewRegressions(t *testing.T) {
	// P2-01: Empty preset intersection must fail, never widen scopes.
	if got, err := PresetScopes("read", []string{"media:image:create", "canvas:delete"}); err == nil {
		t.Fatalf("expected error on empty read preset intersection, got %v", got)
	}

	// PresetScopes("create") includes canvas:director while excluding delete scopes; "full" includes deletes.
	allSupported := []string{"account:read", "canvas:read", "canvas:write", "canvas:director", "canvas:delete", "voice:read", "voice:enroll", "voice:delete"}
	createScopes, err := PresetScopes("create", allSupported)
	if err != nil {
		t.Fatalf("PresetScopes(create): %v", err)
	}
	if !slices.Contains(createScopes, "canvas:director") {
		t.Fatalf("create preset must include canvas:director, got %v", createScopes)
	}
	if slices.Contains(createScopes, "canvas:delete") || slices.Contains(createScopes, "voice:delete") {
		t.Fatalf("create preset must exclude delete scopes, got %v", createScopes)
	}
	fullScopes, err := PresetScopes("full", allSupported)
	if err != nil {
		t.Fatalf("PresetScopes(full): %v", err)
	}
	if !slices.Contains(fullScopes, "canvas:delete") || !slices.Contains(fullScopes, "voice:delete") || !slices.Contains(fullScopes, "canvas:director") {
		t.Fatalf("full preset must include delete and director scopes, got %v", fullScopes)
	}

	// P2-09: Server echoing device_code in error_description must be scrubbed.
	errObj := parseOAuthError(400, []byte(`{"error":"custom_err","error_description":"bad code s2cli_dc_leaked12345 and custom_secret_xyz"}`), "custom_secret_xyz")
	if errObj == nil || len(errObj.Error()) == 0 {
		t.Fatal("expected non-empty error")
	}
	for _, secret := range []string{"s2cli_dc_leaked12345", "custom_secret_xyz"} {
		if containsSubstr(errObj.Error(), secret) {
			t.Fatalf("secret %q leaked in OAuth error: %s", secret, errObj.Error())
		}
	}

	// P1-04: Empty profile starts device login A -> another login creates creds B -> complete A must NOT overwrite B.
	t.Run("P1-04 empty-to-populated credentials conflict", func(t *testing.T) {
		dir := t.TempDir()
		store := NewStore(filepath.Join(dir, "credentials.json"))
		var srvURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/cli/oauth/metadata":
				_ = json.NewEncoder(w).Encode(Metadata{
					Resource:                    CLIResourceURN,
					ClientID:                    DefaultClient,
					AuthorizationEndpoint:       srvURL + "/oauth/cli/authorize",
					DeviceAuthorizationEndpoint: srvURL + "/api/v1/cli/oauth/device",
					TokenEndpoint:               srvURL + "/api/v1/cli/oauth/token",
					GrantTypesSupported:         []string{"authorization_code", "refresh_token", DeviceGrantType},
					ScopesSupported:             []string{"account:read"},
				})
			case "/api/v1/cli/oauth/device":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"device_code":      "s2cli_dc_a_1234567890",
					"user_code":        "AAAAA-BBBBB",
					"verification_uri": srvURL + "/oauth/cli/device",
					"expires_in":       600,
					"interval":         5,
				})
			case "/api/v1/cli/oauth/token":
				_ = json.NewEncoder(w).Encode(TokenResponse{
					AccessToken: "s2cli_at_from_A", RefreshToken: "s2cli_rt_from_A", TokenType: "Bearer", ExpiresIn: 600, Scope: "account:read",
				})
			}
		}))
		defer srv.Close()
		srvURL = srv.URL

		fakeNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		a := NewAuthenticator(store)
		a.HTTPClient = srv.Client()
		a.Now = func() time.Time { return fakeNow }

		pending, err := a.StartDeviceLogin(context.Background(), DeviceLoginOptions{BaseURL: srv.URL, Profile: DefaultProfile, Preset: "read"})
		if err != nil {
			t.Fatalf("start A: %v", err)
		}
		// Another terminal logs in as Account B while profile was empty.
		if err := store.Save(DefaultProfile, ProfileCredentials{
			BaseURL: srv.URL, ClientID: DefaultClient, Resource: CLIResourceURN,
			AccessToken: "s2cli_at_account_B", RefreshToken: "s2cli_rt_account_B",
			AccessExpiresAt: fakeNow.Add(10 * time.Minute), Scopes: []string{"account:read"}, SessionID: "sess-B",
		}); err != nil {
			t.Fatalf("save B: %v", err)
		}
		fakeNow = fakeNow.Add(6 * time.Second)
		if _, err := a.CompleteDeviceLogin(context.Background(), DeviceCompleteOptions{Profile: DefaultProfile, LoginID: pending.LoginID}); err == nil {
			t.Fatal("expected conflict error when empty profile gained credentials before device completion")
		}
		got, err := store.Load(DefaultProfile)
		if err != nil || got.AccessToken != "s2cli_at_account_B" {
			t.Fatalf("account B credentials were overwritten! got=%+v err=%v", got, err)
		}
	})

	// P1-03: Concurrent StartDeviceLogin + Cancel mid-flight must not overwrite or resurrect cancelled state.
	t.Run("P1-03 concurrent start CAS against cancel", func(t *testing.T) {
		dir := t.TempDir()
		store := NewStore(filepath.Join(dir, "credentials.json"))
		enteredDevice := make(chan struct{})
		releaseDevice := make(chan struct{})
		var srvURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/cli/oauth/metadata":
				_ = json.NewEncoder(w).Encode(Metadata{
					Resource: CLIResourceURN, ClientID: DefaultClient,
					AuthorizationEndpoint:       srvURL + "/oauth/cli/authorize",
					DeviceAuthorizationEndpoint: srvURL + "/api/v1/cli/oauth/device",
					TokenEndpoint:               srvURL + "/api/v1/cli/oauth/token",
					GrantTypesSupported:         []string{DeviceGrantType}, ScopesSupported: []string{"account:read"},
				})
			case "/api/v1/cli/oauth/device":
				close(enteredDevice)
				<-releaseDevice
				_ = json.NewEncoder(w).Encode(map[string]any{
					"device_code": "s2cli_dc_raced", "user_code": "CCCCC-DDDDD",
					"verification_uri": srvURL + "/oauth/cli/device", "expires_in": 600, "interval": 5,
				})
			}
		}))
		defer srv.Close()
		srvURL = srv.URL

		a := NewAuthenticator(store)
		a.HTTPClient = srv.Client()

		errCh := make(chan error, 1)
		go func() {
			_, err := a.StartDeviceLogin(context.Background(), DeviceLoginOptions{BaseURL: srv.URL, Profile: DefaultProfile, Preset: "read"})
			errCh <- err
		}()
		<-enteredDevice
		if _, err := a.CancelDeviceLogin(context.Background(), DefaultProfile); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		close(releaseDevice)
		if err := <-errCh; err != ErrLoginConflict {
			t.Fatalf("expected ErrLoginConflict when cancelled mid-start, got %v", err)
		}
		if _, err := store.LoadPending(DefaultProfile); err != ErrNoPendingLogin {
			t.Fatalf("cancelled pending must not be resurrected, got err=%v", err)
		}
	})

	// P1-05: 401 retry must refuse cross-session / cross-server credential swap.
	t.Run("P1-05 refuse cross-session 401 retry", func(t *testing.T) {
		dir := t.TempDir()
		store := NewStore(filepath.Join(dir, "credentials.json"))
		now := time.Now().UTC()
		_ = store.Save(DefaultProfile, ProfileCredentials{
			BaseURL: "https://server-b.example", ClientID: DefaultClient, Resource: CLIResourceURN,
			AccessToken: "s2cli_at_B", RefreshToken: "s2cli_rt_B", AccessExpiresAt: now.Add(10 * time.Minute),
			Scopes: []string{"account:read"}, SessionID: "session-B",
		})
		a := NewAuthenticator(store)
		if _, err := a.EnsureAccessTokenForFailed(context.Background(), DefaultProfile, "https://server-a.example", "session-A", "s2cli_at_A"); err != ErrProfileChanged {
			t.Fatalf("expected ErrProfileChanged, got %v", err)
		}
	})

	// P1-06 + P2-02: bounded proxy recovery and concurrent waiters.
	t.Run("P1-06 proxy 503 and P2-02 concurrent waiter", func(t *testing.T) {
		dir := t.TempDir()
		store := NewStore(filepath.Join(dir, "credentials.json"))
		now := time.Now().UTC()

		// First test P2-02: concurrent normal refresh while RefreshInFlight=true.
		inRefresh := make(chan struct{})
		finishRefresh := make(chan struct{})
		var refreshHits atomic.Int32
		srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			refreshHits.Add(1)
			close(inRefresh)
			<-finishRefresh
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TokenResponse{
				AccessToken: "s2cli_at_rotated", RefreshToken: "s2cli_rt_rotated", TokenType: "Bearer", ExpiresIn: 600, Scope: "account:read",
			})
		}))
		defer srvOK.Close()

		_ = store.Save(DefaultProfile, ProfileCredentials{
			BaseURL: srvOK.URL, ClientID: DefaultClient, Resource: CLIResourceURN,
			AccessToken: "s2cli_at_old", RefreshToken: "s2cli_rt_old", AccessExpiresAt: now.Add(-time.Minute),
			Scopes: []string{"account:read"}, SessionID: "sess-1",
		})
		a := NewAuthenticator(store)
		a.HTTPClient = srvOK.Client()

		done1 := make(chan error, 1)
		go func() {
			_, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false)
			done1 <- err
		}()
		<-inRefresh
		done2 := make(chan ProfileCredentials, 1)
		err2 := make(chan error, 1)
		go func() {
			c, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false)
			done2 <- c
			err2 <- err
		}()
		time.Sleep(40 * time.Millisecond)
		close(finishRefresh)
		if err := <-done1; err != nil {
			t.Fatalf("refresh 1 failed: %v", err)
		}
		if err := <-err2; err != nil {
			t.Fatalf("concurrent waiter should NOT fail on RefreshInFlight; got %v", err)
		}
		if c := <-done2; c.AccessToken != "s2cli_at_rotated" {
			t.Fatalf("concurrent waiter got wrong token: %+v", c)
		}
		if refreshHits.Load() != 1 {
			t.Fatalf("expected strictly 1 refresh hit, got %d", refreshHits.Load())
		}

		// A proxy 503 preserves the same attempt for the next command only.
		var srv503Hits atomic.Int32
		attempts := make(chan string, 2)
		srv503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts <- r.PostFormValue("refresh_attempt_id")
			if srv503Hits.Add(1) == 2 {
				_ = json.NewEncoder(w).Encode(TokenResponse{AccessToken: "at-new", RefreshToken: "rt-new", ExpiresIn: 43200})
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("upstream timeout"))
		}))
		defer srv503.Close()
		_ = store.Save(DefaultProfile, ProfileCredentials{
			BaseURL: srv503.URL, ClientID: DefaultClient, Resource: CLIResourceURN,
			AccessToken: "s2cli_at_exp", RefreshToken: "s2cli_rt_503", AccessExpiresAt: now.Add(-time.Minute),
			Scopes: []string{"account:read"}, SessionID: "sess-2",
		})
		a.HTTPClient = srv503.Client()
		if _, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false); err == nil {
			t.Fatal("expected error on 503")
		}
		if srv503Hits.Load() != 1 {
			t.Fatal("must not retry within the same command")
		}
		if c, err := a.EnsureAccessToken(context.Background(), DefaultProfile, false); err != nil || c.RefreshToken != "rt-new" || c.RefreshAttemptID != "" {
			t.Fatalf("expected recovery after proxy 503, got %v", err)
		}
		if srv503Hits.Load() != 2 || len(attempts) != 2 {
			t.Fatalf("expected two requests, got %d", srv503Hits.Load())
		}
		if id := <-attempts; len(id) != 32 || id != <-attempts {
			t.Fatal("recovery did not reuse refresh_attempt_id")
		}
	})
}

func TestDeviceCompleteResultJSONOmitsZeroTimes(t *testing.T) {
	now := time.Date(2026, 12, 17, 8, 26, 14, 0, time.UTC)
	authenticated := DeviceCompleteResult{
		Profile:         DefaultProfile,
		Status:          "authenticated",
		BaseURL:         "https://api.example.com",
		AccessExpiresAt: now,
	}
	rawAuth, err := json.Marshal(authenticated)
	if err != nil {
		t.Fatalf("marshal authenticated: %v", err)
	}
	if containsSubstr(string(rawAuth), `"expires_at"`) || containsSubstr(string(rawAuth), "0001-01-01") {
		t.Fatalf("authenticated result must omit zero expires_at, got %s", rawAuth)
	}

	pending := DeviceCompleteResult{
		Profile:   DefaultProfile,
		Status:    "authorization_pending",
		BaseURL:   "https://api.example.com",
		ExpiresAt: now,
	}
	rawPending, err := json.Marshal(pending)
	if err != nil {
		t.Fatalf("marshal pending: %v", err)
	}
	if containsSubstr(string(rawPending), `"access_expires_at"`) || containsSubstr(string(rawPending), "0001-01-01") {
		t.Fatalf("pending result must omit zero access_expires_at, got %s", rawPending)
	}
}

func containsSubstr(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
