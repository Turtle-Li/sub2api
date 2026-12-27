package service

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var videoIdentity = regexp.MustCompile(`^(seedance-|kling-|happywan-|wan/wan)([0-9]+(?:\.[0-9]+)*)(?:-(.+))?$`)

type videoOrderKey struct {
	group   int
	version []string
	variant int
	id      string
}

func videoVariantRank(s string) int {
	switch s {
	case "":
		return 0
	case "prime", "pro":
		return 1
	case "flash":
		return 2
	case "portrait":
		return 3
	case "jm":
		return 4
	case "ref":
		return 5
	case "fast":
		return 6
	case "mini", "lite":
		return 7
	default:
		return 8
	}
}

func videoKey(id string, r *registrySnapshot) videoOrderKey {
	k := videoOrderKey{id: id}
	switch {
	case strings.HasPrefix(id, "seedance-"):
		k.group = 0
	case strings.HasPrefix(id, "kling-") && id != KlingVideoModel:
		k.group = 1
	case id == GoodPutH3Model:
		k.group = 2
	case id == MuseVideoModel:
		k.group = 3
	case id == KlingVideoModel:
		k.group = 4
	case strings.HasPrefix(id, "happywan-"):
		// HappyWan has its own version line starting at 1.0.
		k.group = 5
	case strings.HasPrefix(id, "wan/"):
		k.group = 6
	case IsDigitalHumanVideoModel(id):
		k.group = 8
		k.variant = slices.Index(digitalHumanModelOrder, CanonicalDigitalHumanModel(id))
	default:
		k.group = 7
		if r != nil {
			k.variant = r.models[id].DisplayPriority
		}
	}
	if m := videoIdentity.FindStringSubmatch(id); m != nil {
		k.version = strings.Split(m[2], ".")
		for i, part := range k.version {
			k.version[i] = strings.TrimLeft(part, "0")
		}
		for len(k.version) > 1 && k.version[len(k.version)-1] == "" {
			k.version = k.version[:len(k.version)-1]
		}
		suffix := m[3]
		if m[1] == "wan/wan" {
			suffix = strings.TrimPrefix(strings.TrimPrefix(suffix, "video"), "-")
		}
		k.variant = videoVariantRank(suffix)
	}
	return k
}

func (k videoOrderKey) flagship() bool {
	return k.group == 0 && len(k.version) != 0 && k.variant == 0
}

func compareVideoKeys(a, b videoOrderKey) int {
	if a.group != b.group {
		return cmp.Compare(a.group, b.group)
	}
	// Compare normalized decimal segments without converting unbounded IDs to int.
	version := slices.CompareFunc(b.version, a.version, func(x, y string) int {
		return cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y))
	})
	return cmp.Or(version, cmp.Compare(a.variant, b.variant), strings.Compare(a.id, b.id))
}

func sortVideoModels[T any](models []T, r *registrySnapshot, id func(*T) string) {
	keys := make(map[string]videoOrderKey, len(models))
	for i := range models {
		name := id(&models[i])
		keys[name] = videoKey(name, r)
	}
	sort.SliceStable(models, func(i, j int) bool {
		return compareVideoKeys(keys[id(&models[i])], keys[id(&models[j])]) < 0
	})
}

func latestSeedanceFlagship(r *registrySnapshot) string {
	var best videoOrderKey
	if r != nil {
		for id, spec := range r.models {
			if !spec.orderable() || !strings.HasPrefix(id, "seedance-") {
				continue
			}
			k := videoKey(id, r)
			if k.flagship() && (best.id == "" || compareVideoKeys(k, best) < 0) {
				best = k
			}
		}
	}
	if best.id == "" {
		return CCVideoModel
	}
	return best.id
}

// Apply after visibility and pricing filters. Notices may be displayed but cannot win.
func applyLatestSeedanceRecommendation[T any](models []T, fields func(*T) (string, *bool, bool)) {
	var best videoOrderKey
	var winner *bool
	for i := range models {
		id, recommended, available := fields(&models[i])
		if !strings.HasPrefix(id, "seedance-") {
			continue
		}
		*recommended = false
		k := videoKey(id, nil)
		if available && k.flagship() && (winner == nil || compareVideoKeys(k, best) < 0) {
			best, winner = k, recommended
		}
	}
	if winner != nil {
		*winner = true
	}
}
