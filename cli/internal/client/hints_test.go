package client

import (
	"net/http"
	"strings"
	"testing"
)

func TestHintsAndLegacyNoticeWriter(t *testing.T) {
	h := http.Header{}
	for k, v := range map[string]string{"X-TTAI-CLI-Latest": "3.1.0", "X-TTAI-CLI-Min-Version": "3.0.0", "X-TTAI-Skill-Version": "abcdef123456", "X-TTAI-Skill-Revision": "12", "X-TTAI-Skill-Min-Revision": "7"} {
		h.Set(k, v)
	}
	if got := ParseHints("https://example.com", h); got != (ServerHints{"https://example.com", "3.1.0", "3.0.0", "abcdef123456", 12, 7}) {
		t.Fatal(got)
	}
	for _, bad := range []string{"+4", "-1", "1.0", "1e2", "３", " 3", "3 ", "999999999999999999999999999", ""} {
		h.Set("X-TTAI-Skill-Revision", bad)
		if ParseHints("", h).SkillRevision != 0 {
			t.Fatal(bad)
		}
	}
	var out strings.Builder
	c := Client{ClientVersion: "2.2.0", NoticeOut: &out}
	c.maybePrintVersionNotice(h)
	c.maybePrintVersionNotice(h)
	if strings.Count(out.String(), "ttai update") != 1 || !strings.Contains(out.String(), "below server minimum") {
		t.Fatal(out.String())
	}
	h.Del("X-TTAI-CLI-Min-Version")
	h.Del("X-TTAI-CLI-Latest")
	h.Set("X-Sub2-CLI-Latest", "4.1.0")
	out.Reset()
	c = Client{ClientVersion: "2.2.0", NoticeOut: &out}
	c.maybePrintVersionNotice(h)
	if ParseHints("", h).Latest != "4.1.0" || !strings.Contains(out.String(), "newer ttai CLI") {
		t.Fatal(out.String())
	}
}
