package forkext

import (
	"errors"
	"testing"
)

func TestKeyedRegistryDuplicateDoesNotReplace(t *testing.T) {
	var registry KeyedRegistry[string, int]
	if _, ok := registry.Lookup("order"); ok {
		t.Fatal("zero-value registry unexpectedly found a key")
	}
	if err := registry.Register("order", 1); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register("order", 2); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("duplicate result: %v", err)
	}
	if got, ok := registry.Lookup("order"); !ok || got != 1 {
		t.Fatalf("lookup = %v, %v", got, ok)
	}
}
