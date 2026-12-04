package main

import (
	"path/filepath"
	"testing"
)

func TestDataHomeFollowsTheXDGSpec(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	if got := dataHome("/h", env("/x/data")); got != "/x/data" {
		t.Fatalf("absolute: %s", got)
	}
	for _, v := range []string{"", "relative/data"} {
		if got := dataHome("/h", env(v)); got != filepath.Join("/h", ".local", "share") {
			t.Fatalf("%q: %s", v, got)
		}
	}
}
