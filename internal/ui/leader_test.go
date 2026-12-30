package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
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
	a.key(key("overlay"))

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
