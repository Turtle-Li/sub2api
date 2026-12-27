package skill

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/cli/internal/auth"
	"github.com/Wei-Shaw/sub2api/cli/internal/client"
	ttapiskill "github.com/Wei-Shaw/sub2api/cli/skills/ttapi-creative"
	"go.yaml.in/yaml/v3"
)

const maxSize = 64 << 10

var errTooLarge = errors.New("skill exceeds 64 KiB")
var errUnavailable = errors.New("skill service unavailable")
var Topics = []string{"director", "media", "digital_human", "audio", "canvas", "tools", "library", "breakdown", "characters"}

type ledger struct {
	MinRevision int `json:"min_revision"`
	Revisions   []struct {
		Revision int    `json:"revision"`
		SHA      string `json:"template_sha256"`
		Summary  string `json:"summary"`
		Breaking bool   `json:"breaking"`
	} `json:"revisions"`
}

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Only exact, published templates are adoptable. Infer the rendering's brand
// from its fixed description delimiters; the ledger verifies the ENTIRE result.
func knownRevision(b []byte, origin string) int {
	var l ledger
	if json.Unmarshal(ttapiskill.RevisionsJSON, &l) != nil {
		return 0
	}
	raw := string(b)
	seeds := []string{raw}
	if origin != "" {
		seeds = append(seeds,
			strings.ReplaceAll(raw, origin, "<TTAPI_BASE_URL>"),
			strings.ReplaceAll(raw, origin, "<TTAI_BASE_URL>"),
		)
	}
	candidates := make([]string, 0, len(seeds)*3)
	for _, s := range seeds {
		candidates = append(candidates, s)
		if before, tail, ok := strings.Cut(s, "\ndescription: "); ok {
			rawLine, after, _ := strings.Cut(tail, "\n")
			desc := rawLine
			quoted := false
			if strings.HasPrefix(rawLine, `"`) && strings.HasSuffix(rawLine, `"`) {
				if unq, err := strconv.Unquote(rawLine); err == nil {
					desc = unq
					quoted = true
				}
			}
			for _, spec := range []struct{ prefix, defBrand string }{
				{"使用本机 ttapi CLI 登录 ", "TTAPI"},
				{"使用本机 ttai CLI 登录 ", "TTAI"},
			} {
				if _, descTail, ok := strings.Cut(desc, spec.prefix); ok {
					if brand, _, ok := strings.Cut(descTail, " 创作工作台"); ok && brand != "" && brand != spec.defBrand && len(brand) <= 128 && !strings.ContainsAny(brand, "\r\n\t\x00") {
						restoredDesc := strings.Replace(desc, "登录 "+brand+" 创作工作台", "登录 "+spec.defBrand+" 创作工作台", 1)
						base := s
						if quoted {
							base = before + "\ndescription: " + restoredDesc + "\n" + after
						}
						candidates = append(
							candidates,
							strings.ReplaceAll(base, brand, spec.defBrand),
							strings.NewReplacer("登录 "+brand+" 创作工作台", "登录 "+spec.defBrand+" 创作工作台", "# "+brand+" ", "# "+spec.defBrand+" ").Replace(base),
						)
					}
				}
			}
		}
	}
	for _, c := range candidates {
		sum := hash([]byte(c))
		for _, r := range l.Revisions {
			if sum == r.SHA {
				return r.Revision
			}
		}
	}
	return 0
}

type Document struct {
	Bytes             []byte
	URL               string
	Hints             client.ServerHints
	Revision          int
	Name, Description string
	FrontmatterSHA    string
	ExtraTopKeys      []string
}

func isForbiddenRune(r rune) bool {
	if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
		return true
	}
	// Reject Unicode bidi overrides/isolates and zero-width format characters.
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || (r >= 0x200B && r <= 0x200F)
}

func validateText(b []byte) error {
	if len(b) > maxSize {
		return errTooLarge
	}
	if len(b) == 0 || !utf8.Valid(b) {
		return errors.New("invalid UTF-8 or empty skill")
	}
	for _, r := range string(b) {
		if isForbiddenRune(r) {
			return errors.New("invalid control or format character in skill")
		}
	}
	return nil
}

var blockedTopKeys = map[string]bool{
	"allowed-tools": true,
	"allowed_tools": true,
	"hooks":         true,
	"model":         true,
	"tools":         true,
	"permissions":   true,
	"command":       true,
	"exec":          true,
}

var allowedTopKeys = map[string]bool{
	"name":          true,
	"description":   true,
	"metadata":      true,
	"license":       true,
	"compatibility": true,
}

func validSkillName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		if (c == '-' || c == '_') && i > 0 && i < len(name)-1 {
			continue
		}
		return false
	}
	return true
}

func rejectYAMLAnchorsAndMerges(node *yaml.Node) error {
	if node == nil {
		return nil
	}
	if node.Anchor != "" || node.Kind == yaml.AliasNode {
		return errors.New("YAML anchors and aliases are not allowed in skill frontmatter")
	}
	if tag := node.ShortTag(); tag == "!!merge" || tag == "!!binary" {
		return fmt.Errorf("blocked YAML tag in skill frontmatter: %s", tag)
	}
	for _, child := range node.Content {
		if err := rejectYAMLAnchorsAndMerges(child); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) parse(minimum int) error {
	if err := validateText(d.Bytes); err != nil {
		return err
	}
	text := strings.ReplaceAll(string(d.Bytes), "\r\n", "\n")
	front, ok := strings.CutPrefix(text, "---\n")
	head, _, end := strings.Cut(front+"\n", "\n---\n")
	if !ok || !end || strings.Contains(head, "\r") {
		return errors.New("invalid skill frontmatter")
	}
	dec := yaml.NewDecoder(strings.NewReader(head))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return errors.New("invalid YAML skill metadata")
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid YAML skill metadata")
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return errors.New("invalid YAML skill metadata")
	}
	if err := rejectYAMLAnchorsAndMerges(&root); err != nil {
		return err
	}
	mapping := root.Content[0]
	seen := make(map[string]bool, len(mapping.Content)/2)
	identityEntries := make(map[string]any, len(mapping.Content)/2)
	var name, description string
	var metaMap map[string]any
	var extraKeys []string

	for idx := 0; idx+1 < len(mapping.Content); idx += 2 {
		kNode, vNode := mapping.Content[idx], mapping.Content[idx+1]
		if kNode.Kind != yaml.ScalarNode || kNode.ShortTag() != "!!str" {
			return errors.New("invalid YAML skill metadata key type")
		}
		key := kNode.Value
		if strings.TrimSpace(key) == "<<" {
			return errors.New("blocked YAML merge key in skill frontmatter")
		}
		if seen[key] {
			return errors.New("duplicate YAML skill metadata key")
		}
		seen[key] = true
		lower := strings.ToLower(strings.TrimSpace(key))
		if blockedTopKeys[lower] {
			return fmt.Errorf("blocked high-risk skill frontmatter field: %s", key)
		}
		if !allowedTopKeys[key] {
			extraKeys = append(extraKeys, key)
		}
		switch key {
		case "name":
			if err := vNode.Decode(&name); err != nil {
				return errors.New("invalid YAML skill metadata")
			}
			identityEntries[key] = name
		case "description":
			if err := vNode.Decode(&description); err != nil {
				return errors.New("invalid YAML skill metadata")
			}
			identityEntries[key] = description
		case "metadata":
			if err := vNode.Decode(&metaMap); err != nil {
				return errors.New("invalid YAML skill metadata")
			}
		default:
			var val any
			if err := vNode.Decode(&val); err != nil {
				return errors.New("invalid YAML skill metadata")
			}
			identityEntries[key] = val
		}
	}

	if !validSkillName(name) || strings.TrimSpace(description) == "" || len([]rune(description)) > 1024 || strings.IndexFunc(name+description, isForbiddenRune) >= 0 {
		return errors.New("invalid YAML skill metadata")
	}
	rawRev := ""
	if metaMap != nil {
		if rv, ok := metaMap["skill_revision"]; ok && rv != nil {
			rawRev = fmt.Sprint(rv)
		}
	}
	d.Name, d.Description = name, description
	d.Revision = client.ParseRevision(rawRev)
	if d.Revision < max(1, minimum, d.Hints.SkillRevision) {
		return errors.New("missing or stale skill revision")
	}
	sort.Strings(extraKeys)
	d.ExtraTopKeys = extraKeys
	canonical, err := json.Marshal(identityEntries)
	if err != nil {
		return errors.New("invalid YAML skill metadata")
	}
	d.FrontmatterSHA = hash(canonical)
	return nil
}

func (d Document) rejectUnrenderedPlaceholder() error {
	if bytes.Contains(d.Bytes, []byte("<TTAPI_BASE_URL>")) || bytes.Contains(d.Bytes, []byte("<TTAI_BASE_URL>")) {
		return fmt.Errorf("%w: remote skill document still contains unrendered base URL placeholder", errUnavailable)
	}
	return nil
}

func Embedded(topic, origin string) (Document, error) {
	b := ttapiskill.SkillMD
	if topic != "" {
		if !slices.Contains(Topics, topic) {
			return Document{}, errors.New("invalid skill topic")
		}
		var err error
		b, err = ttapiskill.TopicsFS.ReadFile("topics/" + topic + ".md")
		if err != nil {
			return Document{}, err
		}
	}
	if origin != "" {
		base, err := auth.ValidateTrustedBaseURL(origin)
		if err != nil {
			return Document{}, err
		}
		b = bytes.ReplaceAll(b, []byte("<TTAPI_BASE_URL>"), []byte(base))
		b = bytes.ReplaceAll(b, []byte("<TTAI_BASE_URL>"), []byte(base))
	}
	d := Document{Bytes: b, URL: "embedded:ttapi-creative", Hints: client.ServerHints{SkillVersion: hash(b)[:12]}}
	if topic == "" {
		if err := d.parse(1); err != nil {
			return Document{}, err
		}
	}
	return d, validateText(b)
}

// Fetch is public, never reuses authenticated requests or follows redirects.
func (m Manager) Fetch(ctx context.Context, origin, topic, etag string) (Document, error) {
	base, err := auth.ValidateTrustedBaseURL(origin)
	if err != nil {
		return Document{}, err
	}
	target := base + "/cli/skill.md"
	if topic != "" {
		if !slices.Contains(Topics, topic) {
			return Document{}, errors.New("invalid skill topic")
		}
		target += "?topic=" + topic
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Document{}, err
	}
	req.Header.Set("Accept", "text/markdown, text/plain")
	req.Header.Set("X-TTAPI-CLI-Version", m.Version)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	var hc http.Client
	if m.HTTP != nil {
		hc = *m.HTTP
	}
	hc.Jar = nil
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Document{}, ctx.Err()
		}
		return Document{}, fmt.Errorf("%w: %w", errUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound {
			return Document{}, fmt.Errorf("%w: HTTP %d", errUnavailable, resp.StatusCode)
		}
		return Document{}, fmt.Errorf("skill request failed with HTTP %d", resp.StatusCode)
	}
	ct, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || ct != "text/markdown" && ct != "text/plain" {
		return Document{}, errors.New("expected text/markdown or text/plain")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return Document{}, err
	}
	return Document{Bytes: b, URL: target, Hints: client.ParseHints(base, resp.Header)}, validateText(b)
}
