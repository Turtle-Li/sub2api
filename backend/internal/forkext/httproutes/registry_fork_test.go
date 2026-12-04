package httproutes

import (
	"slices"
	"testing"
)

func TestRegistryApplyPreservesScopeAndOrder(t *testing.T) {
	var calls []string
	var empty Registry[string]
	empty.Apply("unused")
	r := Registry[string]{
		{Name: "first", Register: func(s string) { calls = append(calls, "first:"+s) }},
		{Name: "second", Register: func(s string) { calls = append(calls, "second:"+s) }},
	}
	r.Apply("user")
	if !slices.Equal(calls, []string{"first:user", "second:user"}) {
		t.Fatalf("unexpected contribution order: %v", calls)
	}
}
