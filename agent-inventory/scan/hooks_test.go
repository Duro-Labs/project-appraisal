package scan

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestScriptsRunFromElsewhereAreHookItems(t *testing.T) {
	root := t.TempDir()
	claude, scripts := filepath.Join(root, "claude"), filepath.Join(root, "tools", "guards")
	guard := filepath.Join(scripts, "guard.sh")
	write(t, guard, "#!/bin/sh\n")
	write(t, filepath.Join(claude, "settings.json"), `{"hooks":{"PreToolUse":[{"hooks":[{"command":"bash `+guard+` --strict"}]}]}}`)
	items, err := List(Config{ClaudeHome: claude})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Path == guard {
			if item.Kind != "hook" || !item.Global || !slices.Equal(item.RunBy, []string{"Claude"}) || item.Off != "" {
				t.Fatalf("guard = %+v", item)
			}
			return
		}
	}
	t.Fatalf("guard script not listed: %+v", items)
}

func TestNonScriptCommandsAddNoHookItems(t *testing.T) {
	root := t.TempDir()
	claude := filepath.Join(root, "claude")
	write(t, filepath.Join(claude, "settings.json"), `{"hooks":{"PreToolUse":[{"hooks":[{"command":"/usr/bin/env bash /nonexistent/gone.sh"}]}]}}`)
	items, err := List(Config{ClaudeHome: claude})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Name != "settings.json" {
			t.Fatalf("unexpected item %+v", item)
		}
	}
}

func TestHookProviderIsFirstToolInFixedOrder(t *testing.T) {
	root := t.TempDir()
	claude, codex := filepath.Join(root, "claude"), filepath.Join(root, "codex")
	guard := filepath.Join(root, "tools", "guard.sh")
	write(t, guard, "#!/bin/sh\n")
	cmd := `{"hooks":{"PreToolUse":[{"hooks":[{"command":"` + guard + `"}]}]}}`
	write(t, filepath.Join(claude, "settings.json"), cmd)
	write(t, filepath.Join(codex, "hooks.json"), cmd)
	for range 20 {
		items, err := List(Config{ClaudeHome: claude, CodexHome: codex})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Path == guard && (item.Provider != "Claude" || !slices.Equal(item.RunBy, []string{"Claude", "Codex"})) {
				t.Fatalf("guard = %+v", item)
			}
		}
	}
}
