package attachment_gateway

import (
	"strings"

	"github.com/tidwall/gjson"
)

// URLFallback owns only the published image tokens. In particular, it never
// references the plan, the original JSON, or an assembled inline request.
type URLFallback struct {
	images map[string]publishedImage
	count  int
}

type publishedImage struct {
	imageURLRewrite
	occurrences int
}

func newURLFallback(body []byte, tokens []imageURLToken, urls []imageURLRewrite, plan *RewritePlan) *URLFallback {
	f := &URLFallback{images: make(map[string]publishedImage)}
	for i, u := range urls {
		if !u.changed {
			continue
		}
		f.count++
		if image, ok := f.images[u.value]; ok {
			image.occurrences++
			f.images[u.value] = image
			continue
		}
		image := imageURLRewrite{changed: true}
		if plan != nil && i < len(plan.images) {
			image.webp = plan.images[i].Bytes
		}
		if image.webp == nil {
			raw, err := imageURLTokenValue(body, tokens[i])
			if err != nil {
				return nil
			}
			image.value = strings.Clone(raw)
		}
		f.images[u.value] = publishedImage{imageURLRewrite: image, occurrences: 1}
	}
	return f
}

// Restore operates on the actual mapped request, not a pre-policy snapshot.
// Mixed remote sources are ambiguous: neither replay nor blame storage. After
// downstream commit, DropImages leaves just enough evidence to count failures.
func (f *URLFallback) Restore(body []byte, maxBytes int64, replay bool) (inline []byte, attributable bool) {
	if f == nil || f.count == 0 {
		return nil, false
	}
	var tokens []imageURLToken
	var replacements []imageURLRewrite
	size := int64(len(body))
	ambiguous := false
	seen := make(map[string]int, len(f.images))
	_, err := scanAttachments(body, 0, false, func(v gjson.Result) {
		image, ok := f.images[v.Str]
		if !ok || seen[v.Str] >= image.occurrences {
			ambiguous = true
			return
		}
		seen[v.Str]++
		tokens = append(tokens, imageURLToken{start: v.Index, end: v.Index + len(v.Raw), validated: true})
		replacements = append(replacements, image.imageURLRewrite)
		n := len(image.value) + 2
		if image.webp != nil {
			n = webpJSONSize(len(image.webp))
		}
		size += int64(n - len(v.Raw))
		replay = replay && image.changed
	})
	if err != nil || ambiguous || len(tokens) != f.count {
		return nil, false
	}
	if !replay || (maxBytes > 0 && size > maxBytes) {
		return nil, true
	}
	inline, changed, err := rewriteImageURLTokens(body, tokens, replacements)
	if err != nil || !changed || (maxBytes > 0 && int64(len(inline)) > maxBytes) {
		return nil, true
	}
	return inline, true
}

func (f *URLFallback) DropImages() {
	for url, image := range f.images {
		f.images[url] = publishedImage{occurrences: image.occurrences}
	}
}
