package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPreferChinese(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"zh-CN,zh;q=0.9,en;q=0.8", true},
		{"zh-Hans-CN", true},
		{"en-US,en;q=0.9,zh-CN;q=0.5", false},
		{"en-US,en;q=0.8,zh-CN;q=0.9", false},
		{"en-US;q=0.8,zh-CN;q=0.9", true},
		{"zh;q=0,en;q=0.8", false},
	}
	for _, tc := range cases {
		if got := preferChinese(tc.header); got != tc.want {
			t.Errorf("preferChinese(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestBuildManageDevicesURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://panel.example.com/oauth/cli/authorize", "https://panel.example.com/settings/cli"},
		{"https://panel.example.com/console/oauth/cli/authorize", "https://panel.example.com/console/settings/cli"},
		{"http://127.0.0.1:5173/oauth/cli/authorize?foo=1", "http://127.0.0.1:5173/settings/cli"},
		{"javascript:alert(1)", ""},
		{"https://user:pass@panel.example.com/oauth/cli/authorize", ""},
	}
	for _, tc := range cases {
		if got := buildManageDevicesURL(tc.in); got != tc.want {
			t.Errorf("buildManageDevicesURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSiteBrandingSanitization(t *testing.T) {
	if got := sanitizeSiteName("Sub2API"); got != "" {
		t.Fatalf("expected upstream Sub2API name stripped, got %q", got)
	}
	if got := sanitizeSiteName("My Studio"); got != "My Studio" {
		t.Fatalf("expected custom site name preserved, got %q", got)
	}
}

func TestRenderCallbackPageStatesSiteThemeAndNoSub2(t *testing.T) {
	rec := httptest.NewRecorder()
	writeCallbackPage(rec, http.StatusOK, callbackPageData{
		Kind:       callbackKindSuccess,
		Chinese:    true,
		SiteName:   "My Studio",
		DeviceName: `MacBook <script>alert("xss")</script>`,
		Profile:    "work",
		ServerHost: "studio.example.com",
		ManageURL:  "https://studio.example.com/settings/cli",
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("expected text/html content-type, got %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp != "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'" {
		t.Fatalf("expected strict CSP header, got %q", csp)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `lang="zh-CN"`) || !strings.Contains(body, "授权成功，已连接终端") {
		t.Fatalf("expected localized Chinese success heading")
	}
	if !strings.Contains(body, "My Studio") {
		t.Fatalf("expected configured site name")
	}
	if strings.Contains(body, "<img") {
		t.Fatalf("callback page should not render redundant decorative images")
	}
	if strings.Contains(strings.ToLower(body), "sub2") {
		t.Fatalf("callback success page must never leak upstream sub2 branding")
	}
	if strings.Contains(body, `<script>alert("xss")</script>`) {
		t.Fatalf("raw XSS payload leaked unescaped into HTML")
	}
	if !strings.Contains(body, `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`) {
		t.Fatalf("expected escaped device name in HTML")
	}
	if !strings.Contains(body, "https://studio.example.com/settings/cli") {
		t.Fatalf("expected manage devices link")
	}

	cancelled := renderCallbackPage(callbackPageData{
		Kind:       callbackKindCancelled,
		Chinese:    false,
		SiteName:   "Sub2API",
		ServerHost: "sub2.example.com",
		ErrorCode:  "access_denied",
	})
	if !strings.Contains(cancelled, "Authorization Cancelled") {
		t.Fatalf("expected English cancelled page")
	}
	if strings.Contains(strings.ToLower(cancelled), "sub2") {
		t.Fatalf("callback cancelled page must never leak upstream sub2 branding")
	}

	errHTML := renderCallbackPage(callbackPageData{
		Kind:       callbackKindError,
		Chinese:    true,
		SiteName:   "Sub2API",
		ErrorCode:  "state_mismatch",
		ErrorDesc:  `<img src=x onerror=alert(1)>`,
	})
	if !strings.Contains(errHTML, "授权校验未通过") || strings.Contains(errHTML, `<img src=x`) {
		t.Fatalf("expected escaped Chinese error page")
	}
	if strings.Contains(strings.ToLower(errHTML), "sub2") {
		t.Fatalf("callback error page must never leak upstream sub2 branding")
	}
}
