package ui

import (
	"os"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
)

func TestLeaderSequencesAndSearch(t *testing.T) {
	a := fixture(t)
	a.Prompt.Mode = "normal"
	a.key(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})

	if a.popup == nil || a.popup.Kind != "leader" {
		t.Fatal("leader did not open")
	}

	a.key(key("c"))

	if a.popup.Prefix != "c" {
		t.Fatal("prefix not selected")
	}

	a.key(key("s"))

	if a.popup.Kind != "sessions" {
		t.Fatal("nested binding not invoked")
	}

	a.popup = nil
	a.Config.Leader = ","
	a.Config.Bindings = map[string]string{"x y": "settings", "b": "blocks"}
	a.key(key(",xy"))

	if a.popup == nil || a.popup.Kind != "settings" {
		t.Fatal("custom batched sequence failed")
	}

	a.settingsCategory("terminals")
	a.key(key("/"))
	a.key(key("ground"))

	if len(a.popup.Items) != 2 {
		t.Fatalf("search did not filter settings: %v", a.popup.Items)
	}

	a.key(tea.KeyMsg{Type: tea.KeyEsc})

	if len(a.popup.Items) <= 2 {
		t.Fatal("search reset did not restore settings")
	}
}

func TestLeaderDoesNotConsumeInsertSpaces(t *testing.T) {
	a := fixture(t)
	a.key(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})

	if a.popup != nil || a.Prompt.String() != " " {
		t.Fatal("leader consumed insert space")
	}
}

// TestALeaderKeyOfAPackageYieldsToTheUsers whether theirs is the same, begins it or goes on from it.
func TestALeaderKeyOfAPackageYieldsToTheUsers(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("one", function() end, "one", { leader = "b" })
wraith.commands.create("two", function() end, "two", { leader = "x y" })
assert(not pcall(wraith.commands.create, "three", function() end, "three", { leader = "/" }))
assert(not pcall(wraith.commands.create, "three", function() end, "three", { leader = true }))`)
	for name, c := range map[string]struct {
		bindings map[string]string
		one, two string
	}{
		"room":       {map[string]string{"s": "settings"}, "one", "two"},
		"same":       {map[string]string{"b": "settings"}, "settings", "two"},
		"goes on":    {map[string]string{"b b": "settings"}, "", "two"},
		"begins it":  {map[string]string{"x": "settings"}, "one", ""},
		"beside two": {map[string]string{"x z": "settings"}, "one", "two"},
	} {
		a.Config.Bindings = c.bindings
		if keys := a.leaderKeys(); keys["b"] != c.one || keys["x y"] != c.two {
			t.Errorf("%s: %v", name, keys)
		}
	}
}

// TestLeaderKeysAreAddedReplacedAndRemoved from init.lua and with /set, which writes no key of init.lua down.
func TestLeaderKeysAreAddedReplacedAndRemoved(t *testing.T) {
	for source, want := range map[string]map[string]string{
		`wraith.config.setup({ bindings = { b = "blocks", m = "provider", t = false } })`:            {"b": "blocks", "m": "provider", "t": "", "c c": "compact"},
		`wraith.config.setup({ bindings = { c = "compact" } })`:                                      {"c": "compact", "c c": "", "m": "model"},
		`wraith.config.set("bindings", { b = "blocks" })`:                                            {"b": "blocks", "m": "model"},
		`wraith.config.set("bindings.m", false)`:                                                     {"m": "", "s": "settings"},
		`wraith.config.setup({ default_bindings = false, bindings = { m = "model", b = "blocks" }})`: {"m": "model", "b": "blocks", "s": "", "c c": ""},
	} {
		if keys := pluginFixture(t, source).leaderKeys(); !keysRun(keys, want) {
			t.Errorf("%s: %v", source, keys)
		}
	}

	a := pluginFixture(t, `wraith.config.setup({ bindings = { x = "blocks" } })`)
	file := config.File(a.Paths.Config)
	if err := os.WriteFile(file, []byte("# mine\nbindings:\n  b: blocks # often\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.Config.Bindings["b"] = "blocks"
	for _, step := range []struct {
		key, value string
		want       map[string]string
		written    string
	}{
		{"bindings.m", "false", map[string]string{"m": "", "b": "blocks", "x": "blocks", "s": "settings"}, "# mine\nbindings:\n  b: blocks # often\n  m: false\n"},
		{"bindings.s", "provider", map[string]string{"m": "", "s": "provider"}, "# mine\nbindings:\n  b: blocks # often\n  m: false\n  s: provider\n"},
		{"default_bindings", "false", map[string]string{"b": "blocks", "s": "provider", "c c": ""}, "# mine\nbindings:\n  b: blocks # often\n  m: false\n  s: provider\ndefault_bindings: false\n"},
		{"default_bindings", "true", map[string]string{"b": "blocks", "s": "provider", "c c": "compact", "m": "model"}, "# mine\nbindings:\n  b: blocks # often\n  m: model\n  s: provider\ndefault_bindings: true\n"},
		{"bindings", `{"g": "help"}`, map[string]string{"g": "help", "s": "settings", "b": ""}, ""},
	} {
		a.set(step.key, step.value)
		if keys := a.leaderKeys(); !keysRun(keys, step.want) {
			t.Errorf("%s %s: %v; %s", step.key, step.value, keys, a.notice)
		}
		if saved, err := os.ReadFile(file); err != nil || step.written != "" && string(saved) != step.written {
			t.Errorf("%s %s wrote %s, %v", step.key, step.value, saved, err)
		}
	}
}

// keysRun reports whether sequences run what is wanted, and nothing where that is empty.
func keysRun(keys, want map[string]string) bool {
	for sequence, command := range want {
		if keys[sequence] != command {
			return false
		}
	}
	return true
}
