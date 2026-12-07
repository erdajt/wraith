package ui

import (
	"slices"
	"testing"
)

// TestEachNativeCommandHasOneName keeps removed duplicates out of dispatch, suggestions and actions.
func TestEachNativeCommandHasOneName(t *testing.T) {
	a := fixture(t)
	actions := PluginActions()
	for _, name := range []string{"models", "providers", "chats", "sessions", "memory", "new"} {
		a.notice, a.popup = "", nil
		if cmd := a.runCommand(name); cmd != nil || a.popup != nil || a.editing || a.notice != "unknown command · /help" {
			t.Fatalf("removed command %q still runs: %s", name, a.notice)
		}
		if matches := matchingCommands(name); len(matches) != 0 && matches[0].Name == name {
			t.Fatalf("removed command %q is still suggested", name)
		}
		if slices.Contains(actions, "command."+name) {
			t.Fatalf("removed command %q is still an action", name)
		}
	}

	seen := map[string]string{}
	for _, spec := range commandSpecs {
		if other, ok := seen[spec.Description]; ok {
			t.Fatalf("commands %q and %q share one description", other, spec.Name)
		}
		seen[spec.Description] = spec.Name
	}

	if a.runCommand("resume"); a.popup == nil || a.popup.Kind != "sessions" {
		t.Fatalf("resume did not open the saved chats: %s", a.notice)
	}
	a.popup = nil
	if a.runCommand("provider"); a.popup == nil || a.popup.Kind != "providers" {
		t.Fatalf("provider did not open the picker: %s", a.notice)
	}
}
