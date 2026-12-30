package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	lua "github.com/yuin/gopher-lua"
)

func TestLuaValuesRejectCyclesAndMixedTables(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)
	for _, source := range []string{`v = {}; v.self = v`, `v = {[1] = "one", label = "mixed"}`, `v = {[2] = "missing"}`} {
		if err := L.DoString(source); err != nil {
			t.Fatal(err)
		}
		if _, err := decodeValue(L.GetGlobal("v")); err == nil {
			t.Fatalf("accepted invalid value from %s", source)
		}
	}
}

func TestConfigChangesValidateWithoutMutatingOriginal(t *testing.T) {
	original := config.Default()
	next, err := changeConfig(original, "appearance.background", "inherit")
	if err != nil || next.Appearance.Background != "inherit" || original.Appearance.Background != "theme" {
		t.Fatalf("nested update: %+v, %v", next.Appearance, err)
	}
	for _, tc := range []struct {
		path  string
		value any
	}{{"context", -1}, {"appearance.typo", true}, {"appearance", map[string]any{"unknown": true}}, {"editor", "nvim"}} {
		if _, err := changeConfig(original, tc.path, tc.value); err == nil {
			t.Errorf("accepted %s = %v", tc.path, tc.value)
		}
	}
	if next, err := changeConfig(original, "keymaps", map[string]any{}); err != nil || len(next.Keymaps) != 0 {
		t.Fatalf("empty array: %v", err)
	}
}

// TestAProviderThatIsGoneStaysUntilAnotherIsChosen follows a retired profile through the runtime that wraith starts
// with: the user is told once, and a setting changed by lua never moves the conversation to another provider.
func TestAProviderThatIsGoneStaysUntilAnotherIsChosen(t *testing.T) {
	saved := config.Default()
	saved.Provider, saved.Model = "codex", "default"
	saved.Modernize()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(`wraith.config.set("theme", "nord")`), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime, err := OpenWithOptions(t.Context(), directory, saved, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if loaded := runtime.Manifest().Config; loaded.Provider != "chatgpt" || loaded.Theme != "nord" || loaded.Retired == "" {
		t.Fatalf("loaded %s with theme %s and the notice %q", loaded.Provider, loaded.Theme, loaded.Retired)
	}

	open := config.Default()
	open.Provider = "codex"
	if _, err := changeConfig(open, "theme", "nord"); err == nil || !strings.Contains(err.Error(), "choose another with /provider") {
		t.Fatalf("a setting was changed without a provider: %v", err)
	}
	if next, err := changeConfig(open, "provider", "ollama"); err != nil || next.Provider != "ollama" {
		t.Fatalf("lua could not choose another provider: %v", err)
	}
	whole := configValue(open)
	whole["provider"] = "ollama"
	if next, err := changeConfig(open, "", whole); err != nil || next.Provider != "ollama" {
		t.Fatalf("lua could not choose another provider with its other settings: %v", err)
	}
}
