package client

import (
	"net/http"
	"strings"
	"testing"
)

func TestHintsAndLegacyNoticeWriter(t *testing.T) {
	h := http.Header{}
	for k, v := range map[string]string{"X-TTAPI-CLI-Latest": "3.1.0", "X-TTAPI-CLI-Min-Version": "3.0.0", "X-TTAPI-Skill-Version": "abcdef123456", "X-TTAPI-Skill-Revision": "12", "X-TTAPI-Skill-Min-Revision": "7"} {
		h.Set(k, v)
	}
	if got := ParseHints("https://example.com", h); got != (ServerHints{"https://example.com", "3.1.0", "3.0.0", "abcdef123456", 12, 7}) {
		t.Fatal(got)
	}
	for _, bad := range []string{"+4", "-1", "1.0", "1e2", "３", " 3", "3 ", "999999999999999999999999999", ""} {
		h.Set("X-TTAPI-Skill-Revision", bad)
		if ParseHints("", h).SkillRevision != 0 {
			t.Fatal(bad)
		}
	}
	var out strings.Builder
	c := Client{ClientVersion: "2.2.0", NoticeOut: &out}
	c.maybePrintVersionNotice(h)
	c.maybePrintVersionNotice(h)
	if strings.Count(out.String(), "ttapi update") != 1 || !strings.Contains(out.String(), "below server minimum") {
		t.Fatal(out.String())
	}
	h.Del("X-TTAPI-CLI-Min-Version")
	h.Del("X-TTAPI-CLI-Latest")
	h.Set("X-TTAI-CLI-Latest", "4.0.0")
	if ParseHints("", h).Latest != "4.0.0" {
		t.Fatal("expected legacy X-TTAI-CLI-Latest fallback")
	}
	h.Del("X-TTAI-CLI-Latest")
	h.Set("X-Sub2-CLI-Latest", "4.1.0")
	out.Reset()
	c = Client{ClientVersion: "2.2.0", NoticeOut: &out}
	c.maybePrintVersionNotice(h)
	if ParseHints("", h).Latest != "4.1.0" || !strings.Contains(out.String(), "newer ttapi CLI") {
		t.Fatal(out.String())
	}
}
